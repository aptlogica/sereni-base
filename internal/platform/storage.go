// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	antivirus "github.com/aptlogica/sereni-base/internal/providers/antivirus/interfaces"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	storage "github.com/aptlogica/sereni-base/internal/providers/storage/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// The Storage API: files of a base in folders, /{bs}/storage/{folder}/{path}. The base's storage settings say
// what is on and how large a file may be; Roles & rules say who may read and write each folder, and whether
// all files or only their own. A secret key skips the rules, not the settings.

const (
	// MaxStorageFileMB is the largest file size a base may allow: what the antivirus service accepts
	MaxStorageFileMB = 32

	maxFilePathLength = 512
	defaultFileLimit  = 50
	maxFileLimit      = 200
	// fileTransferTimeout is how long sending or receiving one file may take
	fileTransferTimeout = 10 * time.Minute
	// maxDiscardBytes is how much of a refused upload is read and thrown away, so the client gets the answer
	maxDiscardBytes = 4 * MaxStorageFileMB << 20

	ctxStorage = "platform.storage"

	genericContentType = "application/octet-stream"
)

// FileAccess says which files of a folder the caller may use: all, or with OwnOnly those of UserID. UserID is
// empty for Anonymous.
type FileAccess struct {
	OwnOnly bool
	UserID  string
}

// WithStorage turns on the Storage API. Without it its routes answer 503. Call before Register.
func (a *API) WithStorage(files storage.StorageProvider, scanner antivirus.Provider) *API {
	a.files = files
	a.scanner = scanner
	return a
}

func (a *API) registerStorage(keyed *gin.RouterGroup) {
	files := keyed.Group("/storage/:folder", noStore())
	files.GET("", a.requireStorage(storageRead), a.listFiles)
	files.GET("/*path", a.requireStorage(storageRead), a.downloadFile)
	files.PUT("/*path", a.requireStorage(storageUpload), a.uploadFile)
	files.DELETE("/*path", a.requireStorage(storageDelete), a.deleteFile)
}

// isStorageRoute tells the routes whose bodies are files, which are never logged
func isStorageRoute(fullPath string) bool {
	return strings.Contains(fullPath, "/:bs/storage/") || strings.Contains(fullPath, "/:bs/files/")
}

type storageAction int

const (
	storageRead storageAction = iota
	storageUpload
	storageDelete
)

// storageContext is what a file request may do
type storageContext struct {
	folder   string
	path     string // empty for the folder itself
	public   bool   // anyone may load the folder's files, without a key (storage_links.go)
	maxBytes int64
	types    []string
	access   FileAccess
}

func currentStorage(c *gin.Context) storageContext {
	v, _ := c.Get(ctxStorage)
	s, _ := v.(storageContext)
	return s
}

// requireStorage checks the base's storage settings, that the folder exists, and the access rules, in that order
func (a *API) requireStorage(action storageAction) gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.files == nil {
			respondError(c, NewError(CodeUnavailable, "File storage is not available right now. Try again shortly."))
			return
		}
		who, ok := callerOf(c.Request.Context())
		if !ok {
			respondError(c, errAccessUnavailable)
			return
		}
		sc, err := a.storageSettings(c.Request.Context(), currentBase(c).ID, c.Param("folder"), action)
		if err != nil {
			respondError(c, err)
			return
		}
		if sc.path, err = filePath(c.Param("path"), action != storageRead); err != nil {
			respondError(c, err)
			return
		}
		if !who.Secret {
			// The rules see the folder, and a fixed word for the file
			route := "/storage/" + sc.folder
			if sc.path != "" {
				route += "/file"
			}
			if sc.access, err = a.access.AuthorizeFile(c.Request.Context(), a.schema, currentBase(c).ID, who.token, c.Request.Method, route); err != nil {
				noteRefusal(c, err, who.token, c.Request.Method, "the storage folder "+strconv.Quote(sc.folder))
				respondError(c, err)
				return
			}
			if !a.countUser(c, sc.access.UserID) {
				return
			}
			if sc.access.OwnOnly && sc.access.UserID == "" {
				respondError(c, NewError(CodeForbidden, "The access rules of this base don't allow this."))
				return
			}
		}
		c.Set(ctxStorage, sc)
		c.Next()
	}
}

func (a *API) storageSettings(ctx context.Context, baseID, folder string, action storageAction) (storageContext, error) {
	rows, err := a.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT s.enabled, s.allow_upload, s.allow_download, s.allow_delete, s.max_file_mb, s.allowed_types::text,
			f.name IS NOT NULL, COALESCE(f.public, false)
		 FROM %[1]s.base_storage s
		 LEFT JOIN %[1]s.base_storage_folder f ON f.base_id = s.base_id AND f.name = $2
		 WHERE s.base_id = $1`, a.schemaIdent()), baseID, folder)
	if err != nil {
		return storageContext{}, err
	}
	defer rows.Close()
	var enabled, upload, download, remove, folderExists, public bool
	var maxMB int64
	var types []byte
	if rows.Next() {
		if err := rows.Scan(&enabled, &upload, &download, &remove, &maxMB, &types, &folderExists, &public); err != nil {
			return storageContext{}, err
		}
	}
	if err := rows.Err(); err != nil {
		return storageContext{}, err
	}
	off := func(what string) error {
		return NewError(CodeFeatureDisabled, what+" is turned off for this base. The owner can turn it on in Developer > Storage API.")
	}
	switch {
	case !enabled:
		return storageContext{}, off("The Storage API")
	case action == storageUpload && !upload:
		return storageContext{}, off("Uploading files")
	case action == storageRead && !download:
		return storageContext{}, off("Downloading files")
	case action == storageDelete && !remove:
		return storageContext{}, off("Deleting files")
	case !folderExists:
		return storageContext{}, notFound(fmt.Sprintf("No storage folder %q on this base.", folder))
	}
	sc := storageContext{folder: folder, public: public, maxBytes: min(maxMB, MaxStorageFileMB) << 20}
	if err := json.Unmarshal(types, &sc.types); err != nil {
		return storageContext{}, fmt.Errorf("read allowed file types: %w", err)
	}
	return sc, nil
}

// filePath checks the path of a file within its folder. Empty means the folder itself, unless required.
func filePath(raw string, required bool) (string, error) {
	p := strings.TrimPrefix(raw, "/")
	if p == "" && !required {
		return "", nil
	}
	if p == "" || len(p) > maxFilePathLength {
		return "", badRequest(fmt.Sprintf("Put the file's path after the folder, 1 to %d characters.", maxFilePathLength))
	}
	if strings.ContainsFunc(p, func(r rune) bool { return unicode.IsControl(r) || r == '\\' || r == unicode.ReplacementChar }) {
		return "", badRequest("The file's path can't have control characters or backslashes.")
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return "", badRequest("The file's path can't have empty parts, . or .. in it.")
		}
	}
	return p, nil
}

// storedFile is a file as the API returns it
type storedFile struct {
	Folder      string  `json:"folder"`
	Path        string  `json:"path"`
	Size        int64   `json:"size"`
	ContentType string  `json:"content_type"`
	OwnerID     *string `json:"owner_id"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	// URL opens the file without a key: always there for a public folder, else when asked for with ?link=true
	URL          string `json:"url,omitempty"`
	URLExpiresAt string `json:"url_expires_at,omitempty"`
}

func (f *storedFile) times(created, updated time.Time) {
	f.CreatedAt, f.UpdatedAt = created.UTC().Format(time.RFC3339), updated.UTC().Format(time.RFC3339)
}

func (a *API) filesTable() string { return a.schemaIdent() + ".base_storage_file" }

func (a *API) deletionsTable() string { return a.schemaIdent() + ".base_storage_deletion" }

// GET /storage/{folder}
func (a *API) listFiles(c *gin.Context) {
	sc := currentStorage(c)
	link, err := a.wantsLink(c)
	if err != nil {
		respondError(c, err)
		return
	}
	limit := defaultFileLimit
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxFileLimit {
			respondError(c, badRequest(fmt.Sprintf("limit must be a whole number from 1 to %d.", maxFileLimit)))
			return
		}
		limit = n
	}
	// The cursor is the last path of the previous page
	after, err := base64.RawURLEncoding.DecodeString(c.Query("cursor"))
	if err != nil {
		respondError(c, badRequest("cursor is not valid. Send meta.next_cursor of the previous page."))
		return
	}
	rows, err := a.db.QueryContext(c.Request.Context(), fmt.Sprintf(
		`SELECT path, size, content_type, owner_id, created_time, last_modified_time, object_key FROM %s
		 WHERE base_id = $1 AND folder = $2 AND path COLLATE "C" > $3 AND starts_with(path, $4) AND ($5 = '' OR owner_id = $5)
		 ORDER BY path COLLATE "C" LIMIT $6`, a.filesTable()),
		currentBase(c).ID, sc.folder, string(after), c.Query("prefix"), ownerFilter(sc), limit+1)
	if err != nil {
		respondError(c, err)
		return
	}
	defer rows.Close()
	files := []storedFile{}
	for rows.Next() {
		f := storedFile{Folder: sc.folder}
		var created, updated time.Time
		var key string
		if err := rows.Scan(&f.Path, &f.Size, &f.ContentType, &f.OwnerID, &created, &updated, &key); err != nil {
			respondError(c, err)
			return
		}
		f.times(created, updated)
		a.addLink(c, sc, &f, key, link)
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		respondError(c, err)
		return
	}
	next := ""
	if len(files) > limit {
		files = files[:limit]
		next = base64.RawURLEncoding.EncodeToString([]byte(files[limit-1].Path))
	}
	respondList(c, files, next, limit, nil)
}

// ownerFilter is the owner whose files the caller is limited to, or ""
func ownerFilter(sc storageContext) string {
	if sc.access.OwnOnly {
		return sc.access.UserID
	}
	return ""
}

func errNoFile(sc storageContext) *Error {
	return notFound(fmt.Sprintf("No file %q in folder %q.", sc.path, sc.folder))
}

var errStorageDown = NewError(CodeUnavailable, "File storage is not available right now. Try again shortly.")

// foundFile is a stored file: its record, and where the storage holds it
type foundFile struct {
	storedFile
	key, contentType string
	size             int64
}

// findFile returns the file at sc's path, or not found; also for someone else's when limited to own files
func (a *API) findFile(ctx context.Context, baseID string, sc storageContext) (foundFile, error) {
	f := foundFile{storedFile: storedFile{Folder: sc.folder, Path: sc.path}}
	var created, updated time.Time
	rows, err := a.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT object_key, content_type, size, owner_id, created_time, last_modified_time FROM %s
		 WHERE base_id = $1 AND folder = $2 AND path = $3 AND ($4 = '' OR owner_id = $4)`, a.filesTable()),
		baseID, sc.folder, sc.path, ownerFilter(sc))
	if err != nil {
		return foundFile{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return foundFile{}, err
		}
		return foundFile{}, errNoFile(sc)
	}
	if err := rows.Scan(&f.key, &f.contentType, &f.size, &f.OwnerID, &created, &updated); err != nil {
		return foundFile{}, err
	}
	f.Size, f.ContentType = f.size, f.contentType
	f.times(created, updated)
	return f, nil
}

func asNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == CodeNotFound
}

// GET /storage/{folder}/{path}, or with ?link=true a link to the file. Someone else's file is 404 for a caller limited to their own files.
func (a *API) downloadFile(c *gin.Context) {
	sc := currentStorage(c)
	if sc.path == "" {
		a.listFiles(c)
		return
	}
	link, err := a.wantsLink(c)
	if err != nil {
		respondError(c, err)
		return
	}
	file, err := a.findFile(c.Request.Context(), currentBase(c).ID, sc)
	if err != nil {
		respondError(c, err)
		return
	}
	if link {
		a.addLink(c, sc, &file.storedFile, file.key, true)
		respond(c, http.StatusOK, file.storedFile)
		return
	}
	// Always a download: the file is an app user's, and must not run as a page of this server
	a.sendFile(c, sc, file, func() string { return "attachment" })
}

// sendFile answers with the file itself. disposition says whether a browser may show it; it is called when the
// file was found in the storage, so it can set the headers of a good answer.
func (a *API) sendFile(c *gin.Context, sc storageContext, file foundFile, disposition func() string) {
	key := file.key
	body, err := a.files.Download(c.Request.Context(), key)
	if err != nil {
		logger.Get().Error().Err(err).Str("object_key", key).Str("request_id", requestID(c)).Msg("could not read an app's file")
		if errors.Is(err, storage.ErrNotFound) {
			respondError(c, errNoFile(sc))
			return
		}
		respondError(c, errStorageDown)
		return
	}
	defer body.Close()
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(fileTransferTimeout))
	how := disposition()
	if named := mime.FormatMediaType(how, map[string]string{"filename": path.Base(sc.path)}); named != "" {
		how = named
	}
	c.Header("Content-Disposition", how)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", file.contentType)
	c.Header("Content-Length", strconv.FormatInt(file.size, 10))
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, body); err != nil {
		logger.Get().Warn().Err(err).Str("object_key", key).Str("request_id", requestID(c)).Msg("an app's file was not sent to the end")
	}
}

// PUT /storage/{folder}/{path}: the body is the file. It creates the file (201) or replaces it (200).
func (a *API) uploadFile(c *gin.Context) {
	sc := currentStorage(c)
	ctx := c.Request.Context()
	file, size, err := a.receiveFile(c, sc)
	if file != nil {
		defer func() {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}()
	}
	if err != nil {
		respondError(c, err)
		return
	}
	contentType, err := checkFileType(file, sc)
	if err != nil {
		respondError(c, err)
		return
	}
	if err := a.scanFile(ctx, file, sc.path); err != nil {
		respondError(c, err)
		return
	}

	base := currentBase(c)
	key := path.Join("apps", base.ID, sc.folder, uuid.NewString())
	// The new file is queued for deletion until its record is saved, so nothing is left behind when this fails
	if _, err := a.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (object_key, delete_after) VALUES ($1, now() + interval '1 hour')`, a.deletionsTable()), key); err != nil {
		respondError(c, err)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		respondError(c, err)
		return
	}
	if _, err := a.files.Upload(ctx, key, file, size, contentType); err != nil {
		logger.Get().Error().Err(err).Str("object_key", key).Str("request_id", requestID(c)).Msg("could not store an app's file")
		respondError(c, errStorageDown)
		return
	}
	out, created, err := a.saveFile(ctx, base.ID, sc, key, contentType, size)
	if err != nil {
		respondError(c, err)
		return
	}
	a.addLink(c, sc, &out, key, false)
	respond(c, statusFor(created), out)
}

// saveFile writes the record of an uploaded file and takes the file off the deletion queue, in one statement. A
// replaced file keeps its owner, and the one it replaces is queued by the table's trigger.
func (a *API) saveFile(ctx context.Context, baseID string, sc storageContext, key, contentType string, size int64) (storedFile, bool, error) {
	out := storedFile{Folder: sc.folder, Path: sc.path, Size: size, ContentType: contentType}
	var created bool
	var createdAt, updatedAt time.Time
	err := a.db.QueryRow(fmt.Sprintf(
		`WITH stored AS (DELETE FROM %[2]s WHERE object_key = $4)
		 INSERT INTO %[1]s AS f (base_id, folder, path, object_key, owner_id, content_type, size)
		 VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7)
		 ON CONFLICT (base_id, folder, path) DO UPDATE SET object_key = EXCLUDED.object_key,
			content_type = EXCLUDED.content_type, size = EXCLUDED.size, last_modified_time = now()
			WHERE $8 = '' OR f.owner_id = $8
		 RETURNING (xmax = 0), owner_id, created_time, last_modified_time`, a.filesTable(), a.deletionsTable()),
		baseID, sc.folder, sc.path, key, sc.access.UserID, contentType, size, ownerFilter(sc)).
		Scan(&created, &out.OwnerID, &createdAt, &updatedAt)
	var pqErr *pq.Error
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// The path is taken by someone else's file. The new file came off the queue: put it back
		if _, err := a.db.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %s (object_key) VALUES ($1) ON CONFLICT DO NOTHING`, a.deletionsTable()), key); err != nil {
			logger.Get().Error().Err(err).Str("object_key", key).Msg("could not queue a refused file for deletion")
		}
		return storedFile{}, false, NewError(CodeForbidden, "Another user's file has this path, and the access rules let you replace only your own files.")
	case errors.As(err, &pqErr) && pqErr.Code == "23503":
		return storedFile{}, false, notFound(fmt.Sprintf("No storage folder %q on this base.", sc.folder))
	case err != nil:
		return storedFile{}, false, err
	}
	out.times(createdAt, updatedAt)
	return out, created, nil
}

// receiveFile reads the body into a temp file, up to the size limit: it is read again for the scan and the
// upload. The caller removes the file, also when there is an error.
func (a *API) receiveFile(c *gin.Context, sc storageContext) (*os.File, int64, error) {
	tooLarge := NewError(CodePayloadTooLarge, fmt.Sprintf("The file is larger than %d MB, the most this base allows.", sc.maxBytes>>20))
	_ = http.NewResponseController(c.Writer).SetReadDeadline(time.Now().Add(fileTransferTimeout))
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(fileTransferTimeout + time.Minute))
	if c.Request.ContentLength > sc.maxBytes {
		discardBody(c.Request)
		return nil, 0, tooLarge
	}
	if strings.HasPrefix(strings.ToLower(c.GetHeader("Content-Type")), "multipart/") {
		discardBody(c.Request)
		return nil, 0, badRequest("Send the file itself as the request body, not a form.")
	}
	file, err := os.CreateTemp("", "sb-upload-*")
	if err != nil {
		return nil, 0, fmt.Errorf("make a temp file for an upload: %w", err)
	}
	size, err := io.Copy(file, http.MaxBytesReader(c.Writer, c.Request.Body, sc.maxBytes))
	var limit *http.MaxBytesError
	switch {
	case errors.As(err, &limit):
		discardBody(c.Request)
		return file, 0, tooLarge
	case err != nil:
		return file, 0, badRequest("The file was not received completely. Send it again.")
	case size == 0:
		return file, 0, badRequest("The request body is empty. Send the file as the request body.")
	}
	return file, size, nil
}

// discardBody reads what is left of a refused upload, up to a limit. Most clients send the whole file before
// they read the answer, and report a broken connection instead of the error when the server closes early.
func discardBody(r *http.Request) {
	if r.ContentLength > maxDiscardBytes || strings.EqualFold(r.Header.Get("Expect"), "100-continue") {
		return // too much to read, or the client waits for our answer before it sends the file
	}
	_, _ = io.CopyN(io.Discard, r.Body, maxDiscardBytes)
}

// checkFileType returns the content type to store, and refuses types the base doesn't allow. The type comes
// from the content; where that says little (text, zip, unknown) the file name decides.
func checkFileType(file io.ReadSeeker, sc storageContext) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	detected, _, _ := mime.ParseMediaType(http.DetectContentType(head[:n]))
	ext := strings.ToLower(path.Ext(sc.path))
	byName, _, _ := mime.ParseMediaType(mime.TypeByExtension(ext))

	contentType := detected
	switch detected {
	case genericContentType, "text/plain", "text/xml", "application/zip":
		if byName != "" {
			contentType = byName
		}
	}
	if len(sc.types) == 0 {
		return contentType, nil
	}
	for _, allowed := range sc.types {
		if major, ok := strings.CutSuffix(allowed, "/*"); ok {
			if strings.HasPrefix(contentType, major+"/") {
				return contentType, nil
			}
		} else if strings.Contains(allowed, "/") {
			if contentType == allowed {
				return contentType, nil
			}
		} else if ext != "" && strings.TrimPrefix(allowed, ".") == ext[1:] && (contentType != "text/html" || byName == "text/html") {
			// An extension alone doesn't let a web page in under another name
			return contentType, nil
		}
	}
	return "", NewError(CodeValidationFailed, fmt.Sprintf("Files of type %s are not allowed on this base. Allowed: %s.", contentType, strings.Join(sc.types, ", ")))
}

func (a *API) scanFile(ctx context.Context, file io.ReadSeeker, name string) error {
	if a.scanner == nil {
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := a.scanner.ScanReader(ctx, path.Base(name), file)
	if errors.Is(err, antivirus.ErrVirusDetected) {
		return NewError(CodeValidationFailed, "The virus scan found a threat in this file, so it was not stored.")
	}
	if err != nil {
		logger.Get().Error().Err(err).Msg("an app's file could not be scanned")
		return NewError(CodeUnavailable, "The file can't be checked for viruses right now. Try again shortly.")
	}
	return nil
}

// DELETE /storage/{folder}/{path}. The record goes now; the stored file follows through the deletion queue.
func (a *API) deleteFile(c *gin.Context) {
	sc := currentStorage(c)
	res, err := a.db.ExecContext(c.Request.Context(), fmt.Sprintf(
		`DELETE FROM %s WHERE base_id = $1 AND folder = $2 AND path = $3 AND ($4 = '' OR owner_id = $4)`, a.filesTable()),
		currentBase(c).ID, sc.folder, sc.path, ownerFilter(sc))
	if err != nil {
		respondError(c, err)
		return
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err == nil {
			err = errNoFile(sc)
		}
		respondError(c, err)
		return
	}
	respond(c, http.StatusOK, gin.H{"path": sc.path, "deleted": true})
}

// ---- Deletion queue ----

const deletionBatch = 100

// StartStorageCleanup deletes the stored files of removed records from the storage service, now and then every
// interval
func (a *API) StartStorageCleanup(ctx context.Context, interval time.Duration) {
	if a.files == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if err := a.DeleteQueuedFiles(ctx); err != nil && ctx.Err() == nil {
				logger.Get().Error().Err(err).Msg("could not delete removed files from the storage")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// DeleteQueuedFiles deletes every file that is due. One that can't be deleted is tried again after 5 minutes.
// More servers may do it at the same time: deleting a file twice does no harm.
func (a *API) DeleteQueuedFiles(ctx context.Context) error {
	for {
		keys, err := a.dueDeletions(ctx)
		if err != nil || len(keys) == 0 {
			return err
		}
		for _, key := range keys {
			done := fmt.Sprintf(`DELETE FROM %s WHERE object_key = $1 AND delete_after <= now()`, a.deletionsTable())
			if err := a.files.Delete(ctx, key); err != nil && !errors.Is(err, storage.ErrNotFound) {
				logger.Get().Warn().Err(err).Str("object_key", key).Msg("a removed file could not be deleted from the storage; it is tried again")
				done = fmt.Sprintf(`UPDATE %s SET delete_after = now() + interval '5 minutes' WHERE object_key = $1`, a.deletionsTable())
			}
			if _, err := a.db.ExecContext(ctx, done, key); err != nil {
				return err
			}
		}
	}
}

func (a *API) dueDeletions(ctx context.Context) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT object_key FROM %s WHERE delete_after <= now() ORDER BY delete_after LIMIT %d`, a.deletionsTable(), deletionBatch))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
