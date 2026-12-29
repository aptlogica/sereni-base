// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com
package platform_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/scripts"
	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pngBytes = "\x89PNG\x0D\x0A\x1A\x0A"

type fileOut struct {
	Folder       string `json:"folder"`
	Path         string `json:"path"`
	URL          string `json:"url"`
	URLExpiresAt string `json:"url_expires_at"`
}

// Links to files, public folders and attachment fields, on a real database
func TestFileLinksAndAttachmentsAgainstPostgres(t *testing.T) {
	const schema = "papi_filelinks_tmp"
	db, exec, baseID := storageDB(t, schema)
	if os.Getenv("PLATFORM_TEST_PG_SETUP") == "1" {
		scripts.CreateMasterSchema(db)
	}
	for _, err := range []error{
		db.TableService.CreateTable(tenant.Model{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.Column{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.View{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.Relation{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.TableConstraint{}.TableSchema(schema)),
		db.TableService.CreateTable(tenant.Assets{}.TableSchema(schema)),
	} {
		require.NoError(t, err)
	}
	exec(`INSERT INTO {s}.base_storage_folder (base_id, name, public) VALUES ($1, 'site', true)`, baseID)

	modelSvc, columnSvc := services.NewModelService(db), services.NewColumnService(db)
	tableSvc := services.NewTableManagementService("postgres", db, modelSvc, columnSvc, services.NewViewService(db), services.NewRelationshipService(db), nil)
	var workspaceID string
	require.NoError(t, db.DB.QueryRow(`SELECT workspace_id FROM "`+schema+`".bases WHERE id = $1`, baseID).Scan(&workspaceID))
	table, err := tableSvc.CreateTableWithDefaults(context.Background(), dto.CreateTableRequest{BaseID: baseID, WorkspaceID: workspaceID, Title: "Pets"}, schema)
	require.NoError(t, err)
	_, err = tableSvc.AddColumn(context.Background(), schema, dto.AddColumnRequest{ModelID: table.Model.ID, BaseID: uuid.MustParse(baseID), Title: "Photos", UIDT: "attachment"})
	require.NoError(t, err)
	_, err = tableSvc.AddColumn(context.Background(), schema, dto.AddColumnRequest{ModelID: table.Model.ID, BaseID: uuid.MustParse(baseID), Title: "Age", UIDT: "number"})
	require.NoError(t, err)

	objects := &memoryStorage{objects: map[string][]byte{}}
	access := &fakeAccess{files: map[string]platform.FileAccess{}, allow: map[string]bool{}, users: map[string]string{}}
	for _, who := range []string{"ann", "bob"} {
		for _, call := range []string{"GET /storage/docs", "GET /storage/docs/file", "PUT /storage/docs/file"} {
			access.files[who+" "+call] = platform.FileAccess{OwnOnly: true, UserID: "u-" + who}
		}
		create := who + " POST /tables/" + table.Model.Alias + "/records"
		access.allow[create], access.users[create] = true, "u-"+who
	}
	signer, err := filelink.NewSigner("secret", "", "http://fallback")
	require.NoError(t, err)
	api := platform.NewAPI(db.DB, schema, tableSvc.(platform.RecordWriter), 6000).WithAccess(access).WithStorage(objects, wordScanner{}).WithFileLinks(signer)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api.Register(r.Group("/api/v1"))

	const root = "/api/v1/bs_0123456789"
	call := func(who, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, root+path, strings.NewReader(body))
		req.Header.Set("X-Api-Key", publicKey)
		if strings.Contains(path, "/tables/") {
			req.Header.Set("Content-Type", "application/json")
		}
		if who == "secret" {
			req.Header.Set("X-Api-Key", secretKey)
		} else if who != "" {
			req.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	// open loads an address as an <img> does: no key, no token
	open := func(address string, headers ...string) *httptest.ResponseRecorder {
		t.Helper()
		u, err := url.Parse(address)
		require.NoError(t, err)
		req := httptest.NewRequest("GET", u.RequestURI(), nil)
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	data := func(w *httptest.ResponseRecorder, into any) {
		t.Helper()
		var out apiEnvelope
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
		require.Nil(t, out.Error, w.Body.String())
		require.NoError(t, json.Unmarshal(out.Data, into), w.Body.String())
	}
	refusal := func(w *httptest.ResponseRecorder) (string, string) {
		t.Helper()
		var out apiEnvelope
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
		require.NotNil(t, out.Error, w.Body.String())
		issue := ""
		if len(out.Error.Details) > 0 {
			issue = out.Error.Details[0].Issue
		}
		return out.Error.Code, issue
	}
	upload := func(who, path, body string) fileOut {
		t.Helper()
		w := call(who, "PUT", "/storage/"+path, body)
		require.Less(t, w.Code, 300, w.Body.String())
		var f fileOut
		data(w, &f)
		return f
	}

	t.Run("a signed link", func(t *testing.T) {
		f := upload("ann", "docs/me%20%26%20you/cat.png", pngBytes+"1")
		assert.Empty(t, f.URL, "a private file has no address of its own")
		assert.Equal(t, "docs", f.Folder)
		assert.Equal(t, "me & you/cat.png", f.Path)
		w := call("ann", "GET", "/storage/docs/me%20%26%20you/cat.png?link=true", "")
		data(w, &f)
		require.NotEmpty(t, f.URLExpiresAt)
		assert.True(t, strings.HasPrefix(f.URL, "http://example.com/api/v1/bs_0123456789/files/docs/me%20&%20you/cat.png?exp="), f.URL)

		w = open(f.URL)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, pngBytes+"1", w.Body.String())
		assert.True(t, strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline"))
		assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
		assert.True(t, strings.HasPrefix(w.Header().Get("Cache-Control"), "private, max-age="))
		w = open(f.URL, "If-None-Match", w.Header().Get("ETag"))
		assert.Equal(t, http.StatusNotModified, w.Code)

		var list []fileOut
		data(call("ann", "GET", "/storage/docs?link=true", ""), &list)
		require.Len(t, list, 1)
		assert.Equal(t, f.URL, list[0].URL, "the same link for a while, so browsers can cache")

		plain := strings.Split(f.URL, "?")[0]
		for name, address := range map[string]string{
			"no signature": plain, "a changed signature": f.URL + "0", "a later expiry": strings.Replace(f.URL, "exp=1", "exp=2", 1),
			"another file": strings.Replace(f.URL, "cat.png", "dog.png", 1),
		} {
			code, _ := refusal(open(address))
			assert.Equal(t, "forbidden", code, name)
		}
		assert.Equal(t, http.StatusNotFound, call("bob", "GET", "/storage/docs/me%20%26%20you/cat.png?link=true", "").Code, "no link to someone else's file")

		upload("ann", "docs/me%20%26%20you/cat.png", pngBytes+"2")
		code, _ := refusal(open(f.URL))
		assert.Equal(t, "forbidden", code, "the link was for the file that was replaced")
		code, _ = refusal(call("ann", "GET", "/storage/docs?link=yes", ""))
		assert.Equal(t, "bad_request", code)
	})

	t.Run("a web page is never shown", func(t *testing.T) {
		upload("ann", "docs/page.html", "<html><script>alert(1)</script></html>")
		var f fileOut
		data(call("ann", "GET", "/storage/docs/page.html?link=true", ""), &f)
		assert.True(t, strings.HasPrefix(open(f.URL).Header().Get("Content-Disposition"), "attachment"))
	})

	t.Run("a public folder", func(t *testing.T) {
		f := upload("secret", "site/logo.png", pngBytes)
		assert.True(t, strings.HasSuffix(f.URL, "/files/site/logo.png"), f.URL)
		assert.Empty(t, f.URLExpiresAt)
		w := open(f.URL)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "public, max-age=300", w.Header().Get("Cache-Control"))
		assert.Equal(t, http.StatusNotFound, open(strings.Replace(f.URL, "logo", "nope", 1)).Code)
		assert.Equal(t, http.StatusForbidden, call("", "GET", "/storage/site", "").Code, "listing still follows the rules")

		exec(`UPDATE {s}.base_storage_folder SET public = false WHERE name = 'site'`)
		assert.Equal(t, http.StatusForbidden, open(f.URL).Code)
		exec(`UPDATE {s}.base_storage_folder SET public = true WHERE name = 'site'`)
		exec(`UPDATE {s}.base_storage SET allow_download = false`)
		code, _ := refusal(open(f.URL))
		assert.Equal(t, "feature_disabled", code)
		exec(`UPDATE {s}.base_storage SET allow_download = true`)
	})

	type attached struct {
		ID   string `json:"id"`
		URL  string `json:"url"`
		Name string `json:"name"`
		Type string `json:"type"`
		Size int    `json:"size"`
	}
	type pet struct {
		ID     string `json:"id"`
		Fields struct {
			Photos []attached `json:"Photos"`
		} `json:"fields"`
	}
	count := func(query string) (n int) {
		t.Helper()
		require.NoError(t, db.DB.QueryRow(strings.ReplaceAll(query, "{s}", `"`+schema+`"`)).Scan(&n))
		return n
	}

	t.Run("attach files to a record", func(t *testing.T) {
		upload("secret", "docs/a.png", pngBytes+"a")
		second := upload("secret", "site/b.png", pngBytes+"b")
		w := call("secret", "POST", "/tables/Pets/records", `{"fields": {"Photos": ["docs/a.png"]}}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var p pet
		data(w, &p)
		require.Len(t, p.Fields.Photos, 1)
		first := p.Fields.Photos[0]
		assert.Equal(t, attached{ID: first.ID, URL: first.URL, Name: "a.png", Type: "image/png", Size: len(pngBytes) + 1}, first)
		assert.Contains(t, first.URL, "/api/v1/files/"+first.ID+"?exp=")

		var key string
		require.NoError(t, db.DB.QueryRow(`SELECT base_path FROM "`+schema+`".assets WHERE id = $1`, first.ID).Scan(&key))
		assert.Equal(t, pngBytes+"a", string(objects.objects[key]))

		// The record keeps its file when the uploaded one is deleted
		require.Equal(t, http.StatusOK, call("secret", "DELETE", "/storage/docs/a.png", "").Code)
		require.NoError(t, api.DeleteQueuedFiles(context.Background()))
		assert.Contains(t, objects.objects, key)

		// Keep one by sending back what the API returned, and add an upload as the API returned it
		kept, _ := json.Marshal(first)
		added, _ := json.Marshal(second)
		w = call("secret", "PATCH", "/tables/Pets/records/"+p.ID, `{"fields": {"Photos": [`+string(kept)+`,`+string(added)+`]}}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		data(w, &p)
		require.Len(t, p.Fields.Photos, 2)
		assert.Equal(t, first.ID, p.Fields.Photos[0].ID)
		assert.Equal(t, "b.png", p.Fields.Photos[1].Name)

		// Many at once: take the first off
		w = call("secret", "PATCH", "/tables/Pets/records", `{"records": [{"id": "`+p.ID+`", "fields": {"Photos": [{"id": "`+p.Fields.Photos[1].ID+`"}]}}]}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var many []pet
		data(w, &many)
		require.Len(t, many[0].Fields.Photos, 1)

		w = call("secret", "PATCH", "/tables/Pets/records/"+p.ID, `{"fields": {"Photos": []}}`)
		data(w, &p)
		assert.Empty(t, p.Fields.Photos)

		// Files of another record can't be taken by their id
		w = call("secret", "PATCH", "/tables/Pets/records/"+p.ID, `{"fields": {"Photos": [{"id": "`+first.ID+`"}]}}`)
		code, issue := refusal(w)
		assert.Equal(t, "validation_failed", code)
		assert.Contains(t, issue, "no file with this id")
	})

	t.Run("what can't be attached", func(t *testing.T) {
		upload("ann", "docs/private.png", pngBytes)
		before := count(`SELECT count(*) FROM {s}.assets`)
		for name, tc := range map[string]struct{ who, value, issue string }{
			"someone else's file":       {"bob", `["docs/private.png"]`, "No file"},
			"a file that isn't there":   {"secret", `["docs/nope.png"]`, "No file"},
			"a folder that isn't there": {"secret", `["nope/a.png"]`, "No storage folder"},
			"an id on a new record":     {"secret", `[{"id": "x"}]`, "a new record has no files yet"},
			"not a list":                {"secret", `"docs/private.png"`, "must be a list"},
			"a link":                    {"secret", `["https://example.com/a.png"]`, "must be a list"},
			"one good and one bad":      {"secret", `["docs/private.png", "docs/nope.png"]`, "No file"},
		} {
			w := call(tc.who, "POST", "/tables/Pets/records", `{"fields": {"Photos": `+tc.value+`}}`)
			code, issue := refusal(w)
			assert.Equal(t, "validation_failed", code, name)
			assert.Contains(t, issue, tc.issue, name)
		}
		assert.Equal(t, before, count(`SELECT count(*) FROM {s}.assets`), "nothing was copied")
		w := call("ann", "POST", "/tables/Pets/records", `{"fields": {"Photos": ["docs/private.png"]}}`)
		assert.Equal(t, http.StatusCreated, w.Code, w.Body.String())

		files := strings.TrimSuffix(strings.Repeat(`"docs/private.png",`, 21), ",")
		code, _ := refusal(call("secret", "POST", "/tables/Pets/records", `{"fields": {"Photos": [`+files+`]}}`))
		assert.Equal(t, "payload_too_large", code)
	})

	t.Run("a record the database refuses leaves no copies", func(t *testing.T) {
		var alias, column string
		require.NoError(t, db.DB.QueryRow(`SELECT m.alias, c.column_name FROM "`+schema+`".models m JOIN "`+schema+`".columns c ON c.model_id = m.id WHERE c.title = 'Age'`).Scan(&alias, &column))
		exec(`ALTER TABLE {s}."` + alias + `" ADD CONSTRAINT old_enough CHECK ("` + column + `" > 5)`)
		require.NoError(t, api.DeleteQueuedFiles(context.Background()))
		assets, stored := count(`SELECT count(*) FROM {s}.assets`), len(objects.objects)
		w := call("secret", "POST", "/tables/Pets/records", `{"fields": {"Age": 1, "Photos": ["docs/private.png"]}}`)
		require.GreaterOrEqual(t, w.Code, 400, w.Body.String())
		require.NoError(t, api.DeleteQueuedFiles(context.Background()))
		assert.Equal(t, assets, count(`SELECT count(*) FROM {s}.assets`))
		assert.Len(t, objects.objects, stored)

		objects.down = true
		w = call("secret", "POST", "/tables/Pets/records", `{"fields": {"Age": 9, "Photos": ["docs/private.png"]}}`)
		objects.down = false
		assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	})

	t.Run("files have a limit of their own", func(t *testing.T) {
		f := upload("secret", "site/logo.png", pngBytes)
		last := 0
		for range 601 {
			last = open(f.URL).Code
		}
		assert.Equal(t, http.StatusTooManyRequests, last)
		assert.NotEqual(t, http.StatusTooManyRequests, call("", "GET", "/storage/site", "").Code)
	})
}
