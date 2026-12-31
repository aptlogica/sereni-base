package tests

// Custom roles through the real routes, guards and services against a real Postgres, in a throwaway schema.
// Skipped unless PLATFORM_TEST_PG_PASSWORD is set; PLATFORM_TEST_PG_SETUP=1 installs the database functions first
// (see tests/platform/api_db_test.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/aptlogica/go-postgres-rest/pkg"
	dbConfig "github.com/aptlogica/go-postgres-rest/pkg/config"
	"github.com/aptlogica/go-postgres-rest/pkg/models"
	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/router"
	"github.com/aptlogica/sereni-base/internal/scripts"
	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const roleSchema = "custom_role_test"

func pgEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func TestCustomRolesAgainstPostgres(t *testing.T) {
	password := os.Getenv("PLATFORM_TEST_PG_PASSWORD")
	if password == "" {
		t.Skip("set PLATFORM_TEST_PG_PASSWORD to run against Postgres")
	}
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	port, _ := strconv.Atoi(pgEnv("PLATFORM_TEST_PG_PORT", "5432"))
	db, err := pkg.NewDatabaseServiceWithInit(&dbConfig.Config{Database: dbConfig.DatabaseConfig{
		Host: pgEnv("PLATFORM_TEST_PG_HOST", "localhost"), Driver: "postgres", Port: port,
		Username: pgEnv("PLATFORM_TEST_PG_USER", "postgres"), Password: password,
		DatabaseName: pgEnv("PLATFORM_TEST_PG_DB", "serenibase"), SSLMode: "disable", MaxOpenConns: 4, MaxIdleConns: 2,
	}})
	require.NoError(t, err)
	if os.Getenv("PLATFORM_TEST_PG_SETUP") == "1" {
		scripts.CreateMasterSchema(db)
	}
	exec := func(query string, args ...interface{}) {
		t.Helper()
		_, err := db.DB.Exec(strings.ReplaceAll(query, "{s}", roleSchema), args...)
		require.NoError(t, err, query)
	}
	exec(`DROP SCHEMA IF EXISTS {s} CASCADE`)
	exec(`CREATE SCHEMA {s}`)
	t.Cleanup(func() { exec(`DROP SCHEMA IF EXISTS {s} CASCADE`) })
	for _, table := range []interface {
		TableSchema(string) models.CreateTableRequest
	}{tenant.Resource{}, tenant.Action{}, tenant.AccessRole{}, tenant.Permission{}, tenant.RolePermission{}, tenant.AccessMember{},
		tenant.Workspace{}, tenant.Base{}, tenant.Model{}, tenant.RoleTableAccess{}} {
		require.NoError(t, db.TableService.CreateTable(table.TableSchema(roleSchema)))
	}

	access, bases := services.NewAccessMemberService(db), services.NewBaseService(db)
	rbac := services.NewRBACManagementService(db, services.RBACManagementServiceDeps{
		RoleService: services.NewRBACAccessRoleService(db), ResourceService: services.NewCoreResourceService(db),
		ActionService: services.NewCoreActionService(db), PermissionService: services.NewRBACPermissionService(db),
		RolePermissionService: services.NewRolePermissionService(db), AccessMemberService: access, BaseService: bases,
	})
	require.NoError(t, rbac.InitializeRBACSystem(ctx, roleSchema))

	ws, otherWS, base, otherBase := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	orders, customers, salaries, foreign := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	for id, baseID := range map[string]string{ws: base, otherWS: otherBase} {
		exec(`INSERT INTO {s}.workspaces (id, title, slug) VALUES ($1, 'W', $2)`, id, "w-"+id[:8])
		exec(`INSERT INTO {s}.bases (id, workspace_id, title) VALUES ($1, $2, 'B')`, baseID, id)
	}
	addTable := func(id, baseID, wsID string) {
		exec(`INSERT INTO {s}.models (id, base_id, workspace_id, title, alias) VALUES ($1, $2, $3, 'T', $4)`, id, baseID, wsID, "t"+id[:8])
	}
	addTable(orders, base, ws)
	addTable(customers, base, ws)
	addTable(salaries, base, ws)
	addTable(foreign, otherBase, otherWS)

	owner, member, reader := uuid.NewString(), uuid.NewString(), uuid.NewString()
	ownerRole, err := rbac.GetRoleByName(ctx, roleSchema, "owner")
	require.NoError(t, err)
	_, err = rbac.AssignRoleToUser(ctx, roleSchema, dto.AccessMemberDTO{UserID: owner, ScopeType: "system", RoleID: ownerRole.ID.String()})
	require.NoError(t, err)

	modelService := services.NewModelService(db)
	h, m := createMockHandlers(), createMockMiddlewares()
	h.Role = handlers.NewRoleHandler(services.NewCustomRoleService(db))
	h.TableConstraint = &handlers.TableConstraintHandler{}
	m.AuthMiddleware = func() gin.HandlerFunc {
		return func(c *gin.Context) { c.Set("user_id", c.GetHeader("X-User")); c.Set("schema", roleSchema) }
	}
	m.AccessMemberService = access
	m.ScopeLookups = middleware.ScopeLookups{
		BaseWorkspace: func(ctx context.Context, schema, id string) (string, error) {
			b, err := bases.GetBaseByID(ctx, schema, id)
			return b.WorkspaceID, err
		},
		ModelBase: func(ctx context.Context, schema, id string) (string, error) {
			mo, err := modelService.GetModelByID(ctx, schema, id)
			return mo.BaseID.String(), err
		},
	}
	engine := router.Setup(&config.Config{Server: config.ServerConfig{UserRateLimitPerMinute: 10000}}, h, m)
	call := func(user, method, path string, body any) (int, string) {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-User", user)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	// The table handlers have no services here, so a request that passes the guard ends in another error than this one
	allowed := func(user, method, path string, body any) bool {
		_, out := call(user, method, path, body)
		return !strings.Contains(out, "ERR_0002")
	}
	roleOf := func(out string) dto.RoleResponse {
		var r struct{ Data dto.RoleResponse }
		require.NoError(t, json.Unmarshal([]byte(out), &r), out)
		return r.Data
	}
	grants := func(name, def string, tables ...string) dto.SaveRoleRequest {
		req := dto.SaveRoleRequest{Name: name, DefaultAccess: def}
		for i := 0; i < len(tables); i += 2 {
			req.Tables = append(req.Tables, dto.RoleTableAccess{TableID: tables[i], Access: tables[i+1]})
		}
		return req
	}
	assign := func(user, baseID, role string) {
		_, err := rbac.ProcessUserMemberships(ctx, roleSchema, user, owner, []dto.MembershipRequest{{Bases: []dto.BaseMembership{{BaseID: baseID, Role: role}}}})
		require.NoError(t, err)
	}
	roles := "/workspace/" + ws + "/roles"

	// Create
	code, out := call(owner, http.MethodPost, roles, grants(" Sales ", "none", orders, "write", customers, "read"))
	require.Equal(t, http.StatusCreated, code, out)
	sales := roleOf(out)
	assert.Equal(t, "Sales", sales.Name)
	assert.False(t, sales.BuiltIn)
	assert.Len(t, sales.Tables, 2)

	// Refused requests
	for name, tc := range map[string]struct {
		body any
		want int
	}{
		"name of a default role":     {grants("Owner", "read"), http.StatusConflict},
		"name taken":                 {grants("sales", "read"), http.StatusConflict},
		"table of another workspace": {grants("X", "read", foreign, "read"), http.StatusBadRequest},
		"same table twice":           {grants("X", "read", orders, "read", orders, "write"), http.StatusBadRequest},
		"unknown access":             {grants("X", "admin"), http.StatusUnprocessableEntity},
		"unknown access on a table":  {grants("X", "none", orders, "all"), http.StatusUnprocessableEntity},
		"blank name":                 {grants("  ", "read"), http.StatusBadRequest},
	} {
		code, out = call(owner, http.MethodPost, roles, tc.body)
		assert.Equal(t, tc.want, code, "%s: %s", name, out)
	}

	// Members: a custom role, and a default role that must work as before
	assign(member, base, "Sales")
	assign(reader, base, "base-read")

	body := func(table string) any { return map[string]any{"model_id": table} }
	for _, tc := range []struct {
		user, method, path string
		body               any
		want               bool
	}{
		{member, "GET", "/table/" + orders + "/records", nil, true},
		{member, "POST", "/row/create", body(orders), true},
		{member, "PATCH", "/row/update", body(orders), true},
		{member, "POST", "/row/remove", body(orders), true},
		{member, "POST", "/view/create", body(orders), true},
		{member, "PATCH", "/table/" + orders, nil, false},
		{member, "DELETE", "/table/" + orders, nil, false},
		{member, "POST", "/column/create", body(orders), false},
		{member, "POST", "/table-constraint/create", body(orders), false},
		{member, "GET", "/table/" + customers + "/records", nil, true},
		{member, "GET", "/table-constraint?model_id=" + customers, nil, true},
		{member, "POST", "/row/create", body(customers), false},
		{member, "PATCH", "/row/update", body(customers), false},
		{member, "GET", "/table/" + salaries, nil, false},
		{member, "GET", "/table/" + salaries + "/records", nil, false},
		{member, "GET", "/table/" + salaries + "/columns", nil, false},
		{member, "GET", "/table-constraint?model_id=" + salaries, nil, false},
		{member, "POST", "/table-constraint/check", body(salaries), false},
		{member, "GET", "/table/" + foreign + "/records", nil, false},
		{member, "GET", "/base/" + base + "/export", nil, false},
		{member, "POST", "/table/create", map[string]any{"base_id": base, "workspace_id": ws}, false},
		{member, "GET", "/base/" + base, nil, true},
		{member, "GET", "/base/" + base + "/members", nil, true},
		{member, "GET", roles, nil, false},
		{member, "POST", roles, grants("Mine", "write"), false},
		{member, "PUT", roles + "/" + sales.ID.String(), grants("Sales", "write"), false},
		{reader, "GET", "/table/" + salaries + "/records", nil, true},
		{reader, "POST", "/row/create", body(orders), false},
		{owner, "GET", "/table/" + salaries + "/records", nil, true},
		{owner, "DELETE", "/table/" + orders, nil, true},
	} {
		who := map[string]string{member: "member", reader: "base-read", owner: "owner"}[tc.user]
		assert.Equal(t, tc.want, allowed(tc.user, tc.method, tc.path, tc.body), "%s %s %s %v", who, tc.method, tc.path, tc.body)
	}

	// New grants work with the next request
	code, out = call(owner, http.MethodPut, roles+"/"+sales.ID.String(), grants("Sales team", "read", orders, "none"))
	require.Equal(t, http.StatusOK, code, out)
	assert.Equal(t, 1, roleOf(out).UserCount)
	assert.False(t, allowed(member, "GET", "/table/"+orders+"/records", nil))
	assert.True(t, allowed(member, "GET", "/table/"+salaries+"/records", nil))
	assert.False(t, allowed(member, "POST", "/row/create", body(salaries)))

	// Default roles can't be changed or deleted, and a role can't be reached through another workspace
	code, _ = call(owner, http.MethodPut, roles+"/"+ownerRole.ID.String(), grants("Boss", "none"))
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = call(owner, http.MethodDelete, roles+"/"+ownerRole.ID.String(), nil)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = call(owner, http.MethodDelete, "/workspace/"+otherWS+"/roles/"+sales.ID.String(), nil)
	assert.Equal(t, http.StatusNotFound, code)

	// The role of one workspace can't be given in another
	stranger := uuid.NewString()
	assign(stranger, otherBase, "Sales team")
	assert.False(t, allowed(stranger, "GET", "/base/"+otherBase, nil))

	// List: default roles with permissions, custom roles only in their workspace
	_, out = call(owner, http.MethodGet, roles, nil)
	var listed struct{ Data []dto.RoleResponse }
	require.NoError(t, json.Unmarshal([]byte(out), &listed), out)
	require.Len(t, listed.Data, 8, out)
	assert.True(t, listed.Data[0].BuiltIn)
	assert.Contains(t, listed.Data[0].Permissions, "records.read")
	assert.Equal(t, "Sales team", listed.Data[7].Name)
	_, out = call(owner, http.MethodGet, "/workspace/"+otherWS+"/roles", nil)
	assert.NotContains(t, out, "Sales team")

	// Delete: not while a user has it; a deleted table takes its grant with it
	exec(`DELETE FROM {s}.models WHERE id = $1`, orders)
	code, out = call(owner, http.MethodDelete, roles+"/"+sales.ID.String(), nil)
	assert.Equal(t, http.StatusConflict, code, out)
	assign(member, base, "base-read")
	code, out = call(owner, http.MethodDelete, roles+"/"+sales.ID.String(), nil)
	assert.Equal(t, http.StatusOK, code, out)
	assert.True(t, allowed(member, "GET", "/table/"+salaries+"/records", nil))
}
