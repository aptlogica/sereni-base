// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// Storage API (screen 8) and its folder rules (screen 4b). Each folder has the grants storage.<folder>:read,
// :read.own, :write and :write.own, kept in step with the table grants (synced_tables holds "folder:<name>").
// The file routes themselves (/api/v1/{bs}/storage/{folder}/…) are in package platform (storage.go).

const folderResourcePrefix = "storage."

var folderName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// FolderResource is the grant resource of a folder
func FolderResource(name string) string { return folderResourcePrefix + name }

func folderID(name string) string { return "folder:" + name }

// FolderGrants returns the four grants of a folder: read is download and list, write is upload, replace and
// delete
func FolderGrants(name string) []sereniauth.GrantInput {
	resource := FolderResource(name)
	base := "/storage/" + name
	read := []sereniauth.GrantRoute{{Method: http.MethodGet, Route: base}, {Method: http.MethodGet, Route: base + "/*"}}
	write := []sereniauth.GrantRoute{
		{Method: http.MethodPut, Route: base + "/*"}, {Method: http.MethodPost, Route: base + "/*"},
		{Method: http.MethodDelete, Route: base + "/*"},
	}
	return []sereniauth.GrantInput{
		{Name: resource + ":read", Description: "Download and list every file in " + name + "/", Meta: &sereniauth.GrantMeta{Routes: read}},
		{Name: resource + ":read.own", Description: "Download and list own files in " + name + "/", Meta: &sereniauth.GrantMeta{Routes: read}},
		{Name: resource + ":write", Description: "Upload, replace and delete every file in " + name + "/", Meta: &sereniauth.GrantMeta{Routes: write}},
		{Name: resource + ":write.own", Description: "Upload files to " + name + "/; replace and delete own files", Meta: &sereniauth.GrantMeta{Routes: write}},
	}
}

type folderRow struct {
	Name      string
	CreatedAt time.Time
	Public    bool
}

// fileCounts returns how many files each folder of the base has
func (st *store) fileCounts(ctx context.Context, baseID string) (map[string]int64, error) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT folder, count(*) FROM %s WHERE base_id = $1 GROUP BY folder`, st.t("base_storage_file")), baseID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to count stored files")
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var folder string
		var n int64
		if err := rows.Scan(&folder, &n); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to count stored files")
		}
		out[folder] = n
	}
	return out, rows.Err()
}

func (st *store) folders(ctx context.Context, baseID string) ([]folderRow, error) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT name, created_time, public FROM %s WHERE base_id = $1 ORDER BY name`, st.t("base_storage_folder")), baseID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to list storage folders")
	}
	defer rows.Close()
	var out []folderRow
	for rows.Next() {
		var f folderRow
		if err := rows.Scan(&f.Name, &f.CreatedAt, &f.Public); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read storage folder")
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *service) GetStorage(ctx context.Context, schemaName, baseID string) (dto.StorageSettings, error) {
	st := newStore(s.db, schemaName)
	if _, err := st.base(ctx, baseID); err != nil {
		return dto.StorageSettings{}, err
	}
	out := dto.StorageSettings{AllowUpload: true, AllowDownload: true, MaxFileMB: 10, AllowedTypes: []string{}, Folders: []dto.StorageFolder{}}
	var types []byte
	err := s.db.QueryRow(fmt.Sprintf(
		`SELECT enabled, allow_upload, allow_download, allow_delete, max_file_mb, allowed_types::text FROM %s WHERE base_id = $1`,
		st.t("base_storage")), baseID).Scan(&out.Enabled, &out.AllowUpload, &out.AllowDownload, &out.AllowDelete, &out.MaxFileMB, &types)
	if err == nil {
		_ = json.Unmarshal(types, &out.AllowedTypes)
	}
	// Saved when the limit was higher: uploads are held to the current one
	out.MaxFileMB = min(out.MaxFileMB, platform.MaxStorageFileMB)
	folders, err := st.folders(ctx, baseID)
	if err != nil {
		return dto.StorageSettings{}, err
	}
	files, err := st.fileCounts(ctx, baseID)
	if err != nil {
		return dto.StorageSettings{}, err
	}
	app, _, err := st.app(ctx, baseID)
	if err != nil {
		return dto.StorageSettings{}, err
	}
	synced := map[string]bool{}
	for _, t := range app.SyncedTables {
		synced[t.ID] = true
	}
	for _, f := range folders {
		out.Folders = append(out.Folders, dto.StorageFolder{Name: f.Name, CreatedAt: f.CreatedAt, FileCount: files[f.Name], Pending: !synced[folderID(f.Name)], Public: f.Public})
	}
	return out, nil
}

func (s *service) UpdateStorage(ctx context.Context, schemaName, baseID string, req dto.UpdateStorageRequest) (dto.StorageSettings, error) {
	if req.MaxFileMB != nil && (*req.MaxFileMB < 1 || *req.MaxFileMB > platform.MaxStorageFileMB) {
		return dto.StorageSettings{}, refused(http.StatusBadRequest, "invalid_max_file_size",
			fmt.Sprintf("Max file size is 1 to %d MB.", platform.MaxStorageFileMB))
	}
	current, err := s.GetStorage(ctx, schemaName, baseID)
	if err != nil {
		return dto.StorageSettings{}, err
	}
	set := func(v *bool, cur bool) bool {
		if v != nil {
			return *v
		}
		return cur
	}
	maxMB := current.MaxFileMB
	if req.MaxFileMB != nil {
		maxMB = *req.MaxFileMB
	}
	types := current.AllowedTypes
	if req.AllowedTypes != nil {
		types = []string{}
		for _, t := range req.AllowedTypes {
			if t = strings.TrimSpace(strings.ToLower(t)); t != "" {
				types = append(types, t)
			}
		}
	}
	raw, _ := json.Marshal(types)
	st := newStore(s.db, schemaName)
	_, err = s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (base_id, enabled, allow_upload, allow_download, allow_delete, max_file_mb, allowed_types)
		 VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		 ON CONFLICT (base_id) DO UPDATE SET enabled = EXCLUDED.enabled, allow_upload = EXCLUDED.allow_upload,
		   allow_download = EXCLUDED.allow_download, allow_delete = EXCLUDED.allow_delete,
		   max_file_mb = EXCLUDED.max_file_mb, allowed_types = EXCLUDED.allowed_types, last_modified_time = now()`,
		st.t("base_storage")), baseID, set(req.Enabled, current.Enabled), set(req.AllowUpload, current.AllowUpload),
		set(req.AllowDownload, current.AllowDownload), set(req.AllowDelete, current.AllowDelete), maxMB, string(raw))
	if err != nil {
		return dto.StorageSettings{}, app_errors.LogDatabaseError(err, "failed to save storage settings")
	}
	return s.GetStorage(ctx, schemaName, baseID)
}

// CreateFolder adds a folder and its grants, held by no role: a new folder is locked until rules are set
func (s *service) CreateFolder(ctx context.Context, schemaName, baseID, userID string, req dto.CreateFolderRequest) (dto.StorageSettings, error) {
	name := strings.TrimSuffix(strings.TrimSpace(strings.ToLower(req.Name)), "/")
	if !folderName.MatchString(name) {
		return dto.StorageSettings{}, refused(http.StatusBadRequest, "invalid_folder_name",
			"A folder name has 1 to 40 lowercase letters, digits, _ or -, and starts with a letter or digit.")
	}
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.StorageSettings{}, err
	}
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (base_id, name, created_by) VALUES ($1, $2, NULLIF($3, '')) ON CONFLICT DO NOTHING`,
		st.t("base_storage_folder")), baseID, name, userID)
	if err != nil {
		return dto.StorageSettings{}, app_errors.LogDatabaseError(err, "failed to create storage folder")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return dto.StorageSettings{}, refused(http.StatusConflict, "folder_exists", "A folder with this name already exists.")
	}
	// Its grants: a failure leaves the folder pending, like a table ("Sync now" on Overview)
	_ = s.syncGrants(ctx, st, ref.realm, baseID)
	return s.GetStorage(ctx, schemaName, baseID)
}

// UpdateFolder makes a folder public or private. Anyone can load the files of a public folder without a key; its
// rules still say who may list, upload and delete.
func (s *service) UpdateFolder(ctx context.Context, schemaName, baseID, name string, req dto.UpdateFolderRequest) (dto.StorageSettings, error) {
	st := newStore(s.db, schemaName)
	if _, err := st.base(ctx, baseID); err != nil {
		return dto.StorageSettings{}, err
	}
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(`UPDATE %s SET public = $3 WHERE base_id = $1 AND name = $2`,
		st.t("base_storage_folder")), baseID, name, *req.Public)
	if err != nil {
		return dto.StorageSettings{}, app_errors.LogDatabaseError(err, "failed to change storage folder")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return dto.StorageSettings{}, refused(http.StatusNotFound, "folder_not_found", "No such folder on this base.")
	}
	return s.GetStorage(ctx, schemaName, baseID)
}

// DeleteFolder removes a folder and its grants (taken from every role). A folder with files is refused unless
// force is set, which deletes the files too: their records go with the folder, and the stored files through the
// deletion queue (tenant.BaseStorageFile).
func (s *service) DeleteFolder(ctx context.Context, schemaName, baseID, name string, force bool) (dto.StorageSettings, error) {
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.StorageSettings{}, err
	}
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`DELETE FROM %s d WHERE d.base_id = $1 AND d.name = $2
		 AND ($3 OR NOT EXISTS (SELECT 1 FROM %s f WHERE f.base_id = d.base_id AND f.folder = d.name))`,
		st.t("base_storage_folder"), st.t("base_storage_file")), baseID, name, force)
	if err != nil {
		return dto.StorageSettings{}, app_errors.LogDatabaseError(err, "failed to delete storage folder")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		files, err := st.fileCounts(ctx, baseID)
		if err != nil {
			return dto.StorageSettings{}, err
		}
		if count := files[name]; count > 0 {
			noun := "files"
			if count == 1 {
				noun = "file"
			}
			return dto.StorageSettings{}, &app_errors.APIError{
				StatusCode: http.StatusConflict, Code: "folder_not_empty",
				Message: fmt.Sprintf("This folder has %d %s. Delete them first, or send force=true to delete them with the folder.", count, noun),
				Details: map[string]any{"file_count": count},
			}
		}
		return dto.StorageSettings{}, refused(http.StatusNotFound, "folder_not_found", "No such folder on this base.")
	}
	// The sync deletes the grants of folders that are gone (force)
	_ = s.syncGrants(ctx, st, ref.realm, baseID)
	return s.GetStorage(ctx, schemaName, baseID)
}
