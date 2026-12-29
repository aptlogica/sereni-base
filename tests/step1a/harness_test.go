package step1a_test

// Phase 1, Step 1a tests (see SERENI-DOCUMENTATION/phase-1-step-1a-plan.md):
//
//	order 3  - schema write routes (base management) and their guards, against Postgres
//	order 2  - bulk record writes are all-or-nothing; the routes and openapi.yaml agree
//	order 42 - the check condition compiler: rejection cases and a fuzz test, against Postgres
//	order 43 - one schema write per base across server instances, time limits, kill switch
//
// Tests that need Postgres skip unless PLATFORM_TEST_PG_PASSWORD is set. PLATFORM_TEST_PG_HOST, _PORT, _USER
// and _DB default to localhost, 5432, postgres and serenibase, as in tests/platform. Every test works in its
// own throwaway schema, dropped afterwards. Set PLATFORM_TEST_PG_SETUP=1 on an empty database to install
// SereniBase's public functions first (as the app does when it starts).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aptlogica/go-postgres-rest/pkg"
	dbConfig "github.com/aptlogica/go-postgres-rest/pkg/config"
	appConstant "github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/scripts"
	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

var setupOnce sync.Once

// connect opens the test database, or skips the test when PLATFORM_TEST_PG_PASSWORD is not set
func connect(t testing.TB) *pkg.DatabaseService {
	t.Helper()
	password := os.Getenv("PLATFORM_TEST_PG_PASSWORD")
	if password == "" {
		t.Skip("set PLATFORM_TEST_PG_PASSWORD to run against Postgres (see make test-step1a)")
	}
	port, _ := strconv.Atoi(env("PLATFORM_TEST_PG_PORT", "5432"))
	db, err := pkg.NewDatabaseServiceWithInit(&dbConfig.Config{Database: dbConfig.DatabaseConfig{
		Host: env("PLATFORM_TEST_PG_HOST", "localhost"), Driver: "postgres", Port: port,
		Username: env("PLATFORM_TEST_PG_USER", "postgres"), Password: password,
		DatabaseName: env("PLATFORM_TEST_PG_DB", "serenibase"), SSLMode: "disable", MaxOpenConns: 10, MaxIdleConns: 4,
	}})
	require.NoError(t, err)
	if os.Getenv("PLATFORM_TEST_PG_SETUP") == "1" {
		setupOnce.Do(func() { scripts.CreateMasterSchema(db) })
	}
	t.Cleanup(func() { _ = db.DB.Close() })
	return db
}

// envelope is the API's response body
type envelope struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Index *int   `json:"index"`
			Field string `json:"field"`
			ID    string `json:"id"`
			Issue string `json:"issue"`
		} `json:"details"`
	} `json:"error"`
	Meta map[string]interface{} `json:"meta"`
}

func (e envelope) code() string {
	if e.Error == nil {
		return ""
	}
	return e.Error.Code
}

// response is one API answer
type response struct {
	Status int
	Body   envelope
	Header http.Header
	Raw    string
}

// harness is one workspace with one base whose API and base management are on, in a throwaway schema
type harness struct {
	t           testing.TB
	db          *pkg.DatabaseService
	schema      string
	workspaceID string
	baseID      string
	ownerID     string // created the base: the actor when the user who turned base management on is gone
	enablerID   string // turned base management on: the actor of schema writes
	publicID    string // bs_...

	svc struct {
		tables      platform.SchemaServices
		recordWrite platform.RecordWriter
	}

	router *gin.Engine // the first server instance
	api    *platform.API
}

// newHarness builds the schema, the workspace, the base and one server instance. With baseManagement false the
// base's API is on but base management is off.
func newHarness(t testing.TB, baseManagement bool) *harness {
	t.Helper()
	db := connect(t)
	h := &harness{t: t, db: db, schema: "s1a_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")}
	s := h.schema
	ctx := context.Background()

	_, _ = db.DB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, s))
	h.exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, s))
	t.Cleanup(func() { _, _ = db.DB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, s)) })

	// The metadata tables CreateMasterSchema makes, in the throwaway schema
	for _, tb := range []struct {
		name string
		err  error
	}{
		{"organizations", db.TableService.CreateTable(tenant.Organization{}.TableSchema(s))},
		{"users", db.TableService.CreateTable(tenant.User{}.TableSchema(s))},
		{"workspaces", db.TableService.CreateTable(tenant.Workspace{}.TableSchema(s))},
		{"bases", db.TableService.CreateTable(tenant.Base{}.TableSchema(s))},
		{"base_api", db.TableService.CreateTable(tenant.BaseAPI{}.TableSchema(s))},
		{"api_idempotency_keys", db.TableService.CreateTable(tenant.APIIdempotencyKey{}.TableSchema(s))},
		{"workspace_members", db.TableService.CreateTable(tenant.WorkspaceMember{}.TableSchema(s))},
		{"models", db.TableService.CreateTable(tenant.Model{}.TableSchema(s))},
		{"columns", db.TableService.CreateTable(tenant.Column{}.TableSchema(s))},
		{"views", db.TableService.CreateTable(tenant.View{}.TableSchema(s))},
		{"relations", db.TableService.CreateTable(tenant.Relation{}.TableSchema(s))},
		{"automations", db.TableService.CreateTable(tenant.Automation{}.TableSchema(s))},
		{"table_constraints", db.TableService.CreateTable(tenant.TableConstraint{}.TableSchema(s))},
	} {
		require.NoError(t, tb.err, tb.name)
	}
	for _, stmt := range (tenant.BaseAPI{}).CheckConstraints(s) {
		h.exec(stmt)
	}
	for _, fn := range appConstant.DefinedFunctions {
		if fn.FunctionName == "base_api_bump_schema_version" {
			h.exec(fmt.Sprintf(`CREATE OR REPLACE FUNCTION "%s".%s(%s) %s`, s, fn.FunctionName, fn.FunctionParams, fn.FunctionSQL))
		}
	}
	require.NoError(t, scripts.InstallSchemaVersionTriggers(db, s))

	h.workspaceID, h.baseID = uuid.NewString(), uuid.NewString()
	h.ownerID, h.enablerID = uuid.NewString(), uuid.NewString()
	h.exec(fmt.Sprintf(`INSERT INTO "%s".workspaces (id, title, slug) VALUES ($1, 'Step 1a', $2)`, s), h.workspaceID, "s1a-"+h.workspaceID[:8])
	h.exec(fmt.Sprintf(`INSERT INTO "%s".bases (id, workspace_id, title, created_by) VALUES ($1, $2, 'Main', $3)`, s), h.baseID, h.workspaceID, h.ownerID)
	for _, u := range []string{h.ownerID, h.enablerID} {
		h.exec(fmt.Sprintf(`INSERT INTO "%s".users (id, email) VALUES ($1, $2)`, s), u, u[:8]+"@step1a.test")
		h.exec(fmt.Sprintf(`INSERT INTO "%s".workspace_members (id, workspace_id, user_id, access_level) VALUES ($1, $2, $3, 'owner')`, s),
			uuid.NewString(), h.workspaceID, u)
	}

	modelSvc := services.NewModelService(db)
	columnSvc := services.NewColumnService(db)
	tableSvc := services.NewTableManagementService("postgres", db, modelSvc, columnSvc,
		services.NewViewService(db), services.NewRelationshipService(db), nil)
	writer, ok := tableSvc.(platform.RecordWriter)
	require.True(t, ok)
	h.svc.recordWrite = writer
	h.svc.tables = platform.SchemaServices{
		Tables:      tableSvc,
		Constraints: services.NewTableConstraintService(db, modelSvc, columnSvc),
		PrimaryKeys: services.NewPrimaryKeyService(db, modelSvc, columnSvc),
	}

	baseAPISvc := platform.NewBaseAPIService(db)
	enabled, err := baseAPISvc.Enable(ctx, s, h.baseID)
	require.NoError(t, err)
	h.publicID = enabled.PublicID
	if baseManagement {
		h.setBaseManagement(true, h.enablerID)
	}

	h.api, h.router = h.newServer()
	return h
}

func (h *harness) exec(query string, args ...interface{}) {
	h.t.Helper()
	_, err := h.db.DB.Exec(query, args...)
	require.NoError(h.t, err, query)
}

// setBaseManagement turns the base's base management on or off, as the Developer switch does
func (h *harness) setBaseManagement(on bool, userID string) {
	h.t.Helper()
	var req dto.UpdateBaseAPISettingsRequest
	require.NoError(h.t, json.Unmarshal([]byte(fmt.Sprintf(`{"base_management":{"enabled":%t}}`, on)), &req))
	_, err := platform.NewBaseAPIService(h.db).UpdateSettings(context.Background(), h.schema, h.baseID, userID, req)
	require.NoError(h.t, err)
}

// newServer builds one more server instance on the same database: its own caches and its own in-process
// locks, as a second replica of the app would have
func (h *harness) newServer() (*platform.API, *gin.Engine) {
	gin.SetMode(gin.TestMode)
	api := platform.NewAPI(h.db.DB, h.schema, h.svc.recordWrite, 100000).WithSchemaServices(h.svc.tables).WithAccess(openAccess{})
	r := gin.New()
	r.UseRawPath = true
	r.Use(middleware.RequestID())
	r.Use(func(c *gin.Context) { c.Request.Header.Set("X-Api-Key", "sk_live_test") })
	api.Register(r.Group("/api/v1"))
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/v1/bs_") {
			platform.NotFound(c)
		}
	})
	return api, r
}

// path is a path under the base, e.g. path("/tables")
func (h *harness) path(p string) string { return "/api/v1/" + h.publicID + p }

// call sends a request to the first server instance
func (h *harness) call(method, p string, body interface{}, headers ...string) response {
	h.t.Helper()
	return callOn(h.t, h.router, method, h.path(p), body, headers...)
}

func callOn(t testing.TB, r http.Handler, method, fullPath string, body interface{}, headers ...string) response {
	t.Helper()
	var reader *bytes.Reader
	switch b := body.(type) {
	case nil:
		reader = bytes.NewReader(nil)
	case string:
		reader = bytes.NewReader([]byte(b))
	default:
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	// names in paths may hold spaces (table and column titles); escape them so the request line stays valid
	req := httptest.NewRequest(method, strings.ReplaceAll(fullPath, " ", "%20"), reader)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	out := response{Status: w.Code, Header: w.Header(), Raw: w.Body.String()}
	if w.Body.Len() > 0 && strings.HasPrefix(strings.TrimSpace(w.Body.String()), "{") {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out.Body), w.Body.String())
	}
	return out
}

// obj and list decode a response's data
func obj(t testing.TB, r response) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	require.NoError(t, json.Unmarshal(r.Body.Data, &out), r.Raw)
	return out
}

func list(t testing.TB, r response) []map[string]interface{} {
	t.Helper()
	var out []map[string]interface{}
	require.NoError(t, json.Unmarshal(r.Body.Data, &out), r.Raw)
	return out
}

// createTable makes a table through the API and fails the test when it can't
func (h *harness) createTable(name string, columns ...map[string]interface{}) map[string]interface{} {
	h.t.Helper()
	body := map[string]interface{}{"name": name}
	if len(columns) > 0 {
		cols := make([]interface{}, len(columns))
		for i, c := range columns {
			cols[i] = c
		}
		body["columns"] = cols
	}
	res := h.call(http.MethodPost, "/tables", body)
	require.Equal(h.t, http.StatusCreated, res.Status, res.Raw)
	return obj(h.t, res)
}

func col(title, uidt string) map[string]interface{} {
	return map[string]interface{}{"title": title, "uidt": uidt}
}

// insert adds records through the data API and returns them
func (h *harness) insert(table string, fields ...map[string]interface{}) []map[string]interface{} {
	h.t.Helper()
	recs := make([]interface{}, len(fields))
	for i, f := range fields {
		recs[i] = map[string]interface{}{"fields": f}
	}
	res := h.call(http.MethodPost, "/tables/"+table+"/records", map[string]interface{}{"records": recs})
	require.Equal(h.t, http.StatusCreated, res.Status, res.Raw)
	return list(h.t, res)
}

// modelCreatedBy reads who the app recorded as the creator of a table
func (h *harness) modelCreatedBy(title string) string {
	h.t.Helper()
	var by string
	require.NoError(h.t, h.db.DB.QueryRow(fmt.Sprintf(
		`SELECT COALESCE(created_by, '') FROM "%s".models WHERE base_id = $1 AND title = $2 AND COALESCE(deleted, false) = false`,
		h.schema), h.baseID, title).Scan(&by))
	return by
}

// recordsTable is the quoted Postgres table of a table made through the API
func (h *harness) recordsTable(title string) string {
	h.t.Helper()
	var alias string
	require.NoError(h.t, h.db.DB.QueryRow(fmt.Sprintf(
		`SELECT alias FROM "%s".models WHERE base_id = $1 AND title = $2 AND COALESCE(deleted, false) = false`,
		h.schema), h.baseID, title).Scan(&alias))
	return fmt.Sprintf(`"%s"."%s"`, h.schema, strings.ReplaceAll(alias, `"`, `""`))
}
