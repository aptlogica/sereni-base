package tests

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/router"
	"github.com/aptlogica/sereni-base/internal/services/audit"
	"github.com/stretchr/testify/assert"
)

// notAudited are the changing routes of settings, roles and tables that are left out of the audit log on purpose
var notAudited = map[string]string{
	"POST /base/:id/image": "a picture", "DELETE /base/:id/image": "a picture",
	"POST /base/:id/app-auth/sync": "repeats a sync", "POST /workspace/:id/app-roles/sync": "repeats a sync",
	"POST /base/:id/app-rules/test": "changes nothing", "POST /base/:id/people/lookup": "changes nothing",
	"POST /base/:id/export": "changes nothing", "POST /table-constraint/check": "changes nothing",
	"PUT /base/:id/records/owner":     "a record",
	"POST /workspace/:id/import-base": "runs in the background; listed under imports",
	"POST /workspace/:id/app-users":   "app users", "PATCH /workspace/:id/app-users/:uid": "app users",
	"POST /workspace/:id/app-users/bulk":   "app users",
	"DELETE /workspace/:id/app-users/:uid": "app users", "POST /workspace/:id/app-users/:uid/:action": "app users",
	"POST /column/reorder": "order only", "POST /:bs/tables/:table/columns/reorder": "order only",
	"POST /:bs/tables/:table/constraints/check": "changes nothing",
	"POST /workspace/create":                    "creates only",
}

func TestEveryAuditedRouteExists(t *testing.T) {
	h := createMockHandlers()
	h.BaseTransfer, h.TableConstraint, h.PrimaryKey = &handlers.BaseTransferHandler{}, &handlers.TableConstraintHandler{}, &handlers.PrimaryKeyHandler{}
	h.AppAuth, h.Developer, h.BaseAPILogs = &handlers.AppAuthHandler{}, &handlers.DeveloperHandler{}, &handlers.BaseAPILogsHandler{}
	h.PublicAPI = platform.NewAPI(nil, "public", nil, 0).WithSchemaServices(platform.SchemaServices{})
	routes := map[string]bool{}
	for _, r := range router.Setup(&config.Config{}, h, createMockMiddlewares()).Routes() {
		routes[r.Method+" "+strings.TrimPrefix(r.Path, "/api/v1")] = true
	}
	for route := range audit.Events {
		assert.True(t, routes[route], "no such route: %s", route)
	}
	for route := range routes {
		method, path, _ := strings.Cut(route, " ")
		watched := false
		for _, area := range []string{"/workspace/", "/base/", "/table/", "/table-constraint/", "/:bs/tables"} {
			watched = watched || strings.HasPrefix(path, area)
		}
		if method == http.MethodGet || method == platform.MethodQuery || !watched || strings.Contains(path, "/records") {
			continue
		}
		_, audited := audit.Events[route]
		assert.True(t, audited || notAudited[route] != "", "%s changes something: add it to audit.Events, or to notAudited here", route)
	}
}

func TestSwaggerCanBeTurnedOff(t *testing.T) {
	for _, off := range []bool{false, true} {
		r := router.Setup(&config.Config{Server: config.ServerConfig{SwaggerDisabled: off}}, createMockHandlers(), createMockMiddlewares())
		get := func(path string) int {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			return w.Code
		}
		for _, page := range []string{"/swagger", "/swagger/index.html", "/swagger/doc.json"} {
			assert.Equal(t, off, get(page) == http.StatusNotFound, page)
		}
		assert.Equal(t, http.StatusOK, get("/swagger/swagger-ui-bundle.js"), "the bases' docs pages need it")
	}
}
