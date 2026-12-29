// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform_test

// The Storage API and the migration of old file links against a real Postgres, in a throwaway schema. Skipped
// unless PLATFORM_TEST_PG_PASSWORD is set (see api_db_test.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aptlogica/go-postgres-rest/pkg"
	dbConfig "github.com/aptlogica/go-postgres-rest/pkg/config"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	antivirus "github.com/aptlogica/sereni-base/internal/providers/antivirus/interfaces"
	storage "github.com/aptlogica/sereni-base/internal/providers/storage/interfaces"
	"github.com/aptlogica/sereni-base/internal/scripts"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// storageDB makes the tables files need in a schema of its own, and a base with the API and the Storage API on
func storageDB(t *testing.T, schema string) (db *pkg.DatabaseService, exec func(string, ...interface{}), baseID string) {
	t.Helper()
	password := os.Getenv("PLATFORM_TEST_PG_PASSWORD")
	if password == "" {
		t.Skip("set PLATFORM_TEST_PG_PASSWORD to run against Postgres")
	}
	port, _ := strconv.Atoi(env("PLATFORM_TEST_PG_PORT", "5432"))
	db, err := pkg.NewDatabaseServiceWithInit(&dbConfig.Config{Database: dbConfig.DatabaseConfig{
		Host: env("PLATFORM_TEST_PG_HOST", "localhost"), Driver: "postgres", Port: port,
		Username: env("PLATFORM_TEST_PG_USER", "postgres"), Password: password,
		DatabaseName: env("PLATFORM_TEST_PG_DB", "serenibase"), SSLMode: "disable", MaxOpenConns: 4, MaxIdleConns: 2,
	}})
	require.NoError(t, err)
	exec = func(query string, args ...interface{}) {
		t.Helper()
		_, err := db.DB.Exec(strings.ReplaceAll(query, "{s}", `"`+schema+`"`), args...)
		require.NoError(t, err, query)
	}
	exec(`DROP SCHEMA IF EXISTS {s} CASCADE`)
	exec(`CREATE SCHEMA {s}`)
	t.Cleanup(func() { exec(`DROP SCHEMA IF EXISTS {s} CASCADE`) })
	require.NoError(t, db.TableService.CreateTable(tenant.Workspace{}.TableSchema(schema)))
	require.NoError(t, db.TableService.CreateTable(tenant.Base{}.TableSchema(schema)))
	require.NoError(t, db.TableService.CreateTable(tenant.BaseAPI{}.TableSchema(schema)))
	require.NoError(t, db.TableService.CreateTable(tenant.BaseStorage{}.TableSchema(schema)))
	require.NoError(t, db.TableService.CreateTable(tenant.BaseStorageFolder{}.TableSchema(schema)))
	require.NoError(t, db.TableService.CreateTable(tenant.BaseStorageDeletion{}.TableSchema(schema)))
	require.NoError(t, db.TableService.CreateTable(tenant.BaseStorageFile{}.TableSchema(schema)))
	for range 2 { // they run at every start
		for _, stmt := range (tenant.BaseStorageFolder{}).Statements(schema) {
			exec(stmt)
		}
		for _, stmt := range (tenant.BaseStorageFile{}).Statements(schema) {
			exec(stmt)
		}
	}
	workspaceID := uuid.NewString()
	baseID = uuid.NewString()
	exec(`INSERT INTO {s}.workspaces (id, title, slug) VALUES ($1, 'W', $2)`, workspaceID, "w-"+workspaceID[:8])
	exec(`INSERT INTO {s}.bases (id, workspace_id, title) VALUES ($1, $2, 'B')`, baseID, workspaceID)
	exec(`INSERT INTO {s}.base_api (base_id, public_id, enabled) VALUES ($1, 'bs_0123456789', true)`, baseID)
	exec(`INSERT INTO {s}.base_storage (base_id, enabled, allow_delete, max_file_mb) VALUES ($1, true, true, 1)`, baseID)
	exec(`INSERT INTO {s}.base_storage_folder (base_id, name) VALUES ($1, 'docs')`, baseID)
	return db, exec, baseID
}

type memoryStorage struct {
	mu      sync.Mutex
	objects map[string][]byte
	down    bool
}

var errDown = fmt.Errorf("connection refused")

func (m *memoryStorage) Upload(_ context.Context, key string, r io.Reader, _ int64, _ string) (storage.UploadResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.down {
		return storage.UploadResponse{}, errDown
	}
	data, err := io.ReadAll(r)
	m.objects[key] = data
	return storage.UploadResponse{}, err
}

func (m *memoryStorage) Download(_ context.Context, key string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if data, ok := m.objects[key]; ok {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	return nil, storage.ErrNotFound
}

func (m *memoryStorage) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.down {
		return errDown
	}
	if _, ok := m.objects[key]; !ok {
		return storage.ErrNotFound
	}
	delete(m.objects, key)
	return nil
}

func (m *memoryStorage) Exists(context.Context, string) (bool, error) { return false, nil }

type wordScanner struct{}

func (wordScanner) Ping(context.Context) error { return nil }

func (wordScanner) ScanReader(_ context.Context, _ string, r io.Reader) (antivirus.ScanResult, error) {
	data, _ := io.ReadAll(r)
	if bytes.Contains(data, []byte("VIRUS")) {
		return antivirus.ScanResult{}, fmt.Errorf("scan: %w", antivirus.ErrVirusDetected)
	}
	return antivirus.ScanResult{Clean: true}, nil
}

func TestStorageAPIAgainstPostgres(t *testing.T) {
	const schema = "papi_storage_tmp"
	db, exec, baseID := storageDB(t, schema)
	objects := &memoryStorage{objects: map[string][]byte{}}
	access := &fakeAccess{files: map[string]platform.FileAccess{}}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		for _, route := range []string{"/storage/docs", "/storage/docs/file"} {
			access.files["ann "+method+" "+route] = platform.FileAccess{OwnOnly: true, UserID: "u-ann"}
			access.files["bob "+method+" "+route] = platform.FileAccess{OwnOnly: true, UserID: "u-bob"}
			access.files["admin "+method+" "+route] = platform.FileAccess{UserID: "u-admin"}
		}
	}
	// A rule for own files means nothing for Anonymous, who owns none
	access.files[" GET /storage/docs"] = platform.FileAccess{OwnOnly: true}
	api := platform.NewAPI(db.DB, schema, nil, 6000).WithAccess(access).WithStorage(objects, wordScanner{})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api.Register(r.Group("/api/v1"))

	// who is a user's token, "" for Anonymous, or "secret" for the secret key
	call := func(who, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/bs_0123456789/storage/"+strings.ReplaceAll(path, " ", "%20"), strings.NewReader(body))
		req.Header.Set("X-Api-Key", publicKey)
		switch who {
		case "":
		case "secret":
			req.Header.Set("X-Api-Key", secretKey)
		default:
			req.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	errorCode := func(w *httptest.ResponseRecorder) string {
		var out apiEnvelope
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out.Error == nil {
			return ""
		}
		return out.Error.Code
	}
	paths := func(w *httptest.ResponseRecorder) []string {
		var out struct{ Data []struct{ Path string } }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
		names := []string{}
		for _, f := range out.Data {
			names = append(names, f.Path)
		}
		return names
	}
	stored := func() int {
		require.NoError(t, api.DeleteQueuedFiles(context.Background()))
		objects.mu.Lock()
		defer objects.mu.Unlock()
		return len(objects.objects)
	}

	t.Run("a user's own files", func(t *testing.T) {
		w := call("ann", "PUT", "docs/2026/ä b.txt", "hello")
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), `"owner_id":"u-ann"`)
		assert.Contains(t, w.Body.String(), `"content_type":"text/plain"`)
		assert.Contains(t, w.Body.String(), `"size":5`)

		w = call("ann", "GET", "docs/2026/ä b.txt", "")
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "hello", w.Body.String())
		assert.True(t, strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment"))
		assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))

		assert.Equal(t, http.StatusNotFound, call("bob", "GET", "docs/2026/ä b.txt", "").Code)
		assert.Equal(t, http.StatusNotFound, call("bob", "DELETE", "docs/2026/ä b.txt", "").Code)
		assert.Equal(t, http.StatusForbidden, call("bob", "PUT", "docs/2026/ä b.txt", "mine").Code)
		assert.Equal(t, "hello", call("ann", "GET", "docs/2026/ä b.txt", "").Body.String(), "a refused upload changes nothing")
		assert.Equal(t, 1, stored(), "the refused upload is cleaned up")

		assert.Equal(t, []string{"2026/ä b.txt"}, paths(call("ann", "GET", "docs", "")))
		assert.Empty(t, paths(call("bob", "GET", "docs", "")))
		assert.Equal(t, []string{"2026/ä b.txt"}, paths(call("admin", "GET", "docs", "")))
	})

	t.Run("Anonymous", func(t *testing.T) {
		assert.Equal(t, "forbidden", errorCode(call("", "GET", "docs", "")), "own files of nobody")
		assert.Equal(t, "forbidden", errorCode(call("", "GET", "docs/2026/ä b.txt", "")))
	})

	t.Run("a secret key replaces a file, which keeps its owner", func(t *testing.T) {
		w := call("secret", "PUT", "docs/2026/ä b.txt", "hello again")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), `"owner_id":"u-ann"`)
		assert.Equal(t, 1, stored(), "the old file is deleted")
		assert.Equal(t, "hello again", call("ann", "GET", "docs/2026/ä b.txt", "").Body.String())
	})

	t.Run("refused uploads", func(t *testing.T) {
		assert.Equal(t, "payload_too_large", errorCode(call("ann", "PUT", "docs/big", strings.Repeat("x", 1<<20+1))))
		assert.Equal(t, http.StatusCreated, call("ann", "PUT", "docs/fits", strings.Repeat("x", 1<<20)).Code)
		assert.Equal(t, "bad_request", errorCode(call("ann", "PUT", "docs/empty", "")))
		assert.Equal(t, "bad_request", errorCode(call("ann", "PUT", "docs/", "x")))
		assert.Equal(t, "bad_request", errorCode(call("ann", "PUT", "docs/a/../b", "x")))
		assert.Equal(t, "validation_failed", errorCode(call("ann", "PUT", "docs/v.txt", "a VIRUS")))
		assert.Equal(t, "not_found", errorCode(call("ann", "PUT", "nope/a.txt", "x")))

		exec(`UPDATE {s}.base_storage SET allowed_types = '["image/*", ".pdf"]'`)
		defer exec(`UPDATE {s}.base_storage SET allowed_types = '[]'`)
		assert.Equal(t, "validation_failed", errorCode(call("ann", "PUT", "docs/page.png", "<html><script>")), "the name doesn't hide a web page")
		assert.Equal(t, http.StatusCreated, call("ann", "PUT", "docs/a.png", "\x89PNG\x0D\x0A\x1A\x0A").Code)
		assert.Equal(t, http.StatusCreated, call("ann", "PUT", "docs/a.pdf", "%PDF-1.7").Code)
	})

	t.Run("pages", func(t *testing.T) {
		w := call("ann", "GET", "docs?limit=3", "")
		assert.Equal(t, []string{"2026/ä b.txt", "a.pdf", "a.png"}, paths(w))
		var out apiEnvelope
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		next, _ := out.Meta["next_cursor"].(string)
		assert.Equal(t, []string{"fits"}, paths(call("ann", "GET", "docs?limit=3&cursor="+next, "")))
		assert.Equal(t, []string{"a.pdf", "a.png"}, paths(call("ann", "GET", "docs?prefix=a.", "")))
		assert.Equal(t, "bad_request", errorCode(call("ann", "GET", "docs?limit=0", "")))
	})

	t.Run("the storage service is down", func(t *testing.T) {
		objects.down = true
		assert.Equal(t, "unavailable", errorCode(call("ann", "PUT", "docs/down.txt", "x")))
		assert.Equal(t, http.StatusNotFound, call("ann", "GET", "docs/down.txt", "").Code)
		// A delete works, and the stored file follows when the service is back
		assert.Equal(t, http.StatusOK, call("ann", "DELETE", "docs/fits", "").Code)
		assert.Equal(t, 4, stored())
		objects.down = false
		exec(`UPDATE {s}.base_storage_deletion SET delete_after = now() WHERE delete_after < now() + interval '10 minutes'`)
		assert.Equal(t, 3, stored())
	})

	t.Run("settings", func(t *testing.T) {
		for column, request := range map[string][3]string{
			"allow_upload": {"PUT", "docs/x", "x"}, "allow_download": {"GET", "docs", ""}, "allow_delete": {"DELETE", "docs/a.pdf", ""}, "enabled": {"GET", "docs", ""},
		} {
			exec(`UPDATE {s}.base_storage SET ` + column + ` = false`)
			assert.Equal(t, "feature_disabled", errorCode(call("secret", request[0], request[1], request[2])), column)
			exec(`UPDATE {s}.base_storage SET ` + column + ` = true`)
		}
	})

	t.Run("files go with their base", func(t *testing.T) {
		exec(`DELETE FROM {s}.bases WHERE id = $1`, baseID)
		assert.Equal(t, 0, stored())
	})
}

func TestMigrateFileLinksAgainstPostgres(t *testing.T) {
	const schema = "papi_links_tmp"
	db, exec, baseID := storageDB(t, schema)
	for _, err := range []error{
		db.TableService.CreateTable(tenant.Model{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.Column{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.View{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.Assets{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.User{}.TableSchema(schema)),
	} {
		require.NoError(t, err)
	}
	image, doc := uuid.NewString(), uuid.NewString()
	const bucket = "http://localhost:9000/uploads/public/"
	for _, a := range [][3]string{{image, "a.png", "thumb_a.png"}, {doc, "b.pdf", "b.pdf"}} {
		exec(`INSERT INTO {s}.assets (id, title, url, thumbnail_url, base_path, created_time, last_modified_time) VALUES ($1, $2, $3, $4, $5, now(), now())`,
			a[0], a[1], bucket+a[1], bucket+a[2], "public/"+a[1])
	}
	model := uuid.NewString()
	exec(`INSERT INTO {s}.models (id, base_id, workspace_id, title, alias) SELECT $1, id, workspace_id, 'T', 'tt' FROM {s}.bases WHERE id = $2`, model, baseID)
	for _, c := range []string{"files", "old_files"} {
		exec(`INSERT INTO {s}.columns (id, model_id, base_id, title, column_name, uidt) VALUES ($1, $2, $3, $4, $4, 'attachment')`, uuid.NewString(), model, baseID, c)
	}
	exec(`CREATE TABLE {s}.tt (n int, files jsonb[], old_files jsonb, changed int DEFAULT 0)`)
	exec(`CREATE FUNCTION {s}.touch() RETURNS trigger AS $$ BEGIN NEW.changed = NEW.changed + 1; RETURN NEW; END $$ LANGUAGE plpgsql`)
	exec(`CREATE TRIGGER touch BEFORE UPDATE ON {s}.tt FOR EACH ROW EXECUTE FUNCTION {s}.touch()`)
	cell := func(id, file, thumb string) string {
		return fmt.Sprintf(`{"id": "%s", "url": "%s", "title": "%s", "thumbnail_url": "%s"}`, id, bucket+file, file, bucket+thumb)
	}
	both := cell(image, "a.png", "thumb_a.png") + "," + cell(doc, "b.pdf", "b.pdf")
	exec(`INSERT INTO {s}.tt (n, files, old_files) VALUES (1, ARRAY(SELECT jsonb_array_elements($1::jsonb)), $1::jsonb), (2, NULL, NULL), (3, '{}', '[]')`, "["+both+"]")
	exec(`INSERT INTO {s}.users (id, email, avatar) VALUES ($1, 'a@example.com', $2)`, uuid.NewString(), bucket+"a.png")
	exec(`UPDATE {s}.bases SET image = $1 WHERE id = $2`, bucket+"a.png", baseID)
	exec(`INSERT INTO {s}.views (id, model_id, base_id, title, type, meta) VALUES ($1, $2, $3, 'Form', 'form', $4)`, uuid.NewString(), model, baseID,
		`{"cover": "`+bucket+`a.png", "logo": "`+bucket+`thumb_a.png", "site": "https://example.com/x"}`)

	read := func(query string) string {
		t.Helper()
		var out string
		require.NoError(t, db.DB.QueryRow(strings.ReplaceAll(query, "{s}", `"`+schema+`"`)).Scan(&out), query)
		return out
	}
	path, thumb, docPath := "/api/v1/files/"+image, "/api/v1/files/"+image+"/thumb", "/api/v1/files/"+doc
	for run := 1; run <= 2; run++ {
		require.NoError(t, scripts.MigrateFileLinks(db, schema), "run %d", run)
		for _, column := range []string{"to_jsonb(files)", "old_files"} {
			got := read(`SELECT ` + column + `::text FROM {s}.tt WHERE n = 1`)
			assert.JSONEq(t, fmt.Sprintf(`[{"id":"%s","url":"%s","title":"a.png","thumbnail_url":"%s"},{"id":"%s","url":"%s","title":"b.pdf","thumbnail_url":"%s"}]`,
				image, path, thumb, doc, docPath, docPath), got)
		}
		assert.Equal(t, "true", read(`SELECT (files IS NULL AND old_files IS NULL)::text FROM {s}.tt WHERE n = 2`))
		assert.Equal(t, "true", read(`SELECT (files = '{}' AND old_files = '[]')::text FROM {s}.tt WHERE n = 3`))
		assert.Equal(t, "0", read(`SELECT changed::text FROM {s}.tt WHERE n = 1`), "records don't count as changed")
		assert.Equal(t, path, read(`SELECT avatar FROM {s}.users`))
		assert.Equal(t, path, read(`SELECT image FROM {s}.bases`))
		assert.JSONEq(t, `{"cover":"`+path+`","logo":"`+thumb+`","site":"https://example.com/x"}`, read(`SELECT meta::text FROM {s}.views`))
		assert.Equal(t, path+" "+thumb, read(`SELECT url || ' ' || thumbnail_url FROM {s}.assets WHERE title = 'a.png'`))
		assert.Equal(t, docPath+" "+docPath, read(`SELECT url || ' ' || thumbnail_url FROM {s}.assets WHERE title = 'b.pdf'`))
	}
	exec(`UPDATE {s}.tt SET n = n`)
	assert.Equal(t, "1", read(`SELECT changed::text FROM {s}.tt WHERE n = 1`), "the table's triggers are on again")
}
