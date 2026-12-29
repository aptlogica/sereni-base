// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com
package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	storage "github.com/aptlogica/sereni-base/internal/providers/storage/interfaces"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Attachment fields. A write gives the whole list of the field's files: files already in the record by their id,
// and new ones by where they were uploaded in the Storage API. The record gets a copy of a new file, as when it
// is added in the app, so deleting or replacing the uploaded file later doesn't change the record.

const (
	// maxAttachments is how many files one field may hold after a write through the API
	maxAttachments = 50
	// maxNewAttachments is how many files one request may copy
	maxNewAttachments = 20

	attachmentIssue = `must be a list of uploaded files like "photos/cat.png" or {"folder": "photos", "path": "cat.png"}, and of files of this record like {"id": "..."}`
)

// folderPattern is what a storage folder can be called; anything else, like a web address, is not an upload
var folderPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

type attachmentWrite struct {
	field *field
	index int // of the record in a bulk request, or -1
	items []attachmentItem
}

// attachmentItem is a file the record has (id), or an uploaded one
type attachmentItem struct {
	id           string
	folder, path string
}

func (i attachmentItem) label() string {
	if i.id != "" {
		return i.id
	}
	return i.folder + "/" + i.path
}

// attachmentInput reads an attachment field's value. The objects the API returns, for files and for uploads, can
// be sent back as they are.
func attachmentInput(v interface{}) ([]attachmentItem, string) {
	list, ok := v.([]interface{})
	if !ok {
		return nil, attachmentIssue
	}
	if len(list) > maxAttachments {
		return nil, fmt.Sprintf("takes at most %d files", maxAttachments)
	}
	items := make([]attachmentItem, 0, len(list))
	for _, entry := range list {
		var item attachmentItem
		switch entry := entry.(type) {
		case string:
			item.folder, item.path, _ = strings.Cut(strings.TrimPrefix(entry, "/"), "/")
		case map[string]interface{}:
			item.id, _ = entry["id"].(string)
			item.folder, _ = entry["folder"].(string)
			item.path, _ = entry["path"].(string)
		}
		if item.id == "" {
			if !folderPattern.MatchString(item.folder) {
				return nil, attachmentIssue
			}
			if _, err := filePath(item.path, true); err != nil {
				return nil, attachmentIssue
			}
		}
		items = append(items, item)
	}
	return items, ""
}

// newAttachment is an uploaded file the caller may read, to be copied for a record
type newAttachment struct {
	name string
	file foundFile
}

// attachFiles sets the values of the attachment fields in writes. rowKeys are the records being changed; nil for
// new ones. When everything is right it copies the new files; undo removes the copies, for a write that fails.
func (a *API) attachFiles(ctx context.Context, tc *tableContext, writes []writeInput, rowKeys []string) (details []ErrorDetail, undo func(), err error) {
	undo = func() {}
	found := map[string]newAttachment{} // by label
	folders := map[string]storageContext{}
	current := map[int]map[string]interface{}{} // the records as they are
	added := 0
	for i, w := range writes {
		for _, aw := range w.files {
			for _, item := range aw.items {
				issue := ""
				if item.id != "" {
					if rowKeys == nil {
						issue = "a new record has no files yet: send the folder and path of an uploaded file"
					} else {
						if current[i] == nil {
							if current[i], err = a.readRecord(ctx, tc, rowKeys[i]); err != nil {
								return nil, undo, err
							}
						}
						if heldAttachment(current[i][aw.field.ColumnName], item.id) == nil {
							issue = "no file with this id in this field of the record"
						}
					}
				} else {
					added++
					if _, seen := found[item.label()]; !seen {
						file, err := a.attachable(ctx, tc.base, folders, item)
						var refused *Error
						switch {
						case errors.As(err, &refused) && refused.Code != CodeUnavailable && refused.Code != CodeRateLimited:
							issue = refused.Message
						case err != nil:
							return nil, undo, err
						default:
							found[item.label()] = file
						}
					}
				}
				if issue != "" {
					d := ErrorDetail{Field: aw.field.Name, ID: item.label(), Issue: issue}
					if aw.index >= 0 {
						index := aw.index
						d.Index = &index
					}
					details = append(details, d)
				}
			}
		}
	}
	if added > maxNewAttachments {
		return nil, undo, NewError(CodePayloadTooLarge, fmt.Sprintf("At most %d files can be attached per request; this one has %d.", maxNewAttachments, added))
	}
	if len(details) > 0 {
		return details, undo, nil
	}

	var copies []string // asset IDs
	undo = func() { a.removeCopies(context.WithoutCancel(ctx), copies) }
	for i, w := range writes {
		for _, aw := range w.files {
			cell := make(pq.StringArray, 0, len(aw.items))
			for _, item := range aw.items {
				var asset interface{}
				if item.id != "" {
					asset = heldAttachment(current[i][aw.field.ColumnName], item.id)
				} else {
					id := uuid.NewString()
					if asset, err = a.copyForRecord(ctx, id, found[item.label()]); err != nil {
						undo()
						return nil, func() {}, err
					}
					copies = append(copies, id)
				}
				raw, err := json.Marshal(asset)
				if err != nil {
					undo()
					return nil, func() {}, err
				}
				cell = append(cell, string(raw))
			}
			w.values[aw.field.ColumnName] = cell
		}
	}
	return nil, undo, nil
}

// heldAttachment returns the file with this id in a stored attachment cell, or nil
func heldAttachment(cell interface{}, id string) map[string]interface{} {
	for _, item := range stringList(cell) {
		if file, ok := item.(map[string]interface{}); ok && file["id"] == id {
			return file
		}
	}
	return nil
}

// attachable finds an uploaded file and checks that the caller may read it: attaching a file shows it to
// everyone who may read the record. folders remembers what the rules said about each folder.
func (a *API) attachable(ctx context.Context, base baseRef, folders map[string]storageContext, item attachmentItem) (newAttachment, error) {
	if a.files == nil {
		return newAttachment{}, errStorageDown
	}
	sc, known := folders[item.folder]
	if !known {
		who, ok := callerOf(ctx)
		if !ok {
			return newAttachment{}, errAccessUnavailable
		}
		var err error
		if sc, err = a.storageSettings(ctx, base.ID, item.folder, storageRead); err != nil {
			return newAttachment{}, err
		}
		if !who.Secret && !sc.public {
			sc.access, err = a.access.AuthorizeFile(ctx, a.schema, base.ID, who.token, http.MethodGet, "/storage/"+sc.folder+"/file")
			if err != nil {
				return newAttachment{}, err
			}
			if sc.access.OwnOnly && sc.access.UserID == "" {
				return newAttachment{}, NewError(CodeForbidden, "The access rules of this base don't allow this.")
			}
		}
		folders[item.folder] = sc
	}
	sc.path = item.path
	file, err := a.findFile(ctx, base.ID, sc)
	return newAttachment{name: path.Base(item.path), file: file}, err
}

func (a *API) assetsTable() string { return a.schemaIdent() + ".assets" }

// copyForRecord copies an uploaded file to an asset of its own and returns it as attachment cells store it
func (a *API) copyForRecord(ctx context.Context, id string, from newAttachment) (map[string]interface{}, error) {
	key := path.Join(a.schema, id, "file"+strings.ToLower(path.Ext(from.name)))
	// Queued for deletion until its record is saved, like an upload
	if _, err := a.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (object_key, delete_after) VALUES ($1, now() + interval '1 hour')`, a.deletionsTable()), key); err != nil {
		return nil, err
	}
	if err := a.copyObject(ctx, from.file, key); err != nil {
		logger.Get().Error().Err(err).Str("object_key", from.file.key).Msg("could not copy an uploaded file for a record")
		if errors.Is(err, storage.ErrNotFound) {
			return nil, NewError(CodeConflict, fmt.Sprintf("The file %q was replaced or deleted during this request. Try again.", from.name))
		}
		return nil, errStorageDown
	}
	title := from.name
	if r := []rune(title); len(r) > 255 {
		title = string(r[len(r)-255:]) // the end has the file's extension
	}
	link, now := filelink.Path(id), time.Now().UTC()
	if _, err := a.db.ExecContext(ctx, fmt.Sprintf(
		`WITH stored AS (DELETE FROM %s WHERE object_key = $4)
		 INSERT INTO %s (id, title, url, thumbnail_url, base_path, mime_type, size, height, width, created_time, last_modified_time)
		 VALUES ($1, $2, $3, $3, $4, $5, $6, 0, 0, $7, $7)`, a.deletionsTable(), a.assetsTable()),
		id, title, link, key, from.file.contentType, from.file.size, now); err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"id": id, "title": title, "url": link, "thumbnail_url": link, "base_path": key, "mime_type": from.file.contentType,
		"size": from.file.size, "height": 0, "width": 0, "created_time": now, "last_modified_time": now,
	}, nil
}

// copyObject goes through a temp file: some storage services need to read an upload twice
func (a *API) copyObject(ctx context.Context, from foundFile, to string) error {
	body, err := a.files.Download(ctx, from.key)
	if err != nil {
		return err
	}
	defer body.Close()
	file, err := os.CreateTemp("", "sb-attach-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	size, err := io.Copy(file, body)
	if err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = a.files.Upload(ctx, to, file, size, from.contentType)
	return err
}

// removeCopies takes back the assets made for a write that failed; their files go through the deletion queue
func (a *API) removeCopies(ctx context.Context, ids []string) {
	if len(ids) == 0 {
		return
	}
	if _, err := a.db.ExecContext(ctx, fmt.Sprintf(
		`WITH gone AS (DELETE FROM %s WHERE id = ANY($1::uuid[]) RETURNING base_path)
		 INSERT INTO %s (object_key) SELECT base_path FROM gone ON CONFLICT DO NOTHING`, a.assetsTable(), a.deletionsTable()), pq.Array(ids)); err != nil {
		logger.Get().Error().Err(err).Strs("asset_ids", ids).Msg("could not remove the files copied for a record that was not saved")
	}
}
