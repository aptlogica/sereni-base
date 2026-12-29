package step1a_test

// Order 2 (1.1, F1): openapi.yaml is the contract of the base API, and the SDK will be generated from it, so
// the routes the server registers and the operations the file describes must be the same set. No database.

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	apiplatform "github.com/aptlogica/sereni-base/docs/api-platform"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const basePrefix = "/api/v1/:bs"

// notInContract are routes every base serves that describe the API rather than being part of it
var notInContract = map[string]bool{
	"GET /openapi.json":         true,
	"GET /docs":                 true,
	"GET /postman.json":         true,
	"GET /redoc":                true,
	"GET /redoc/redoc-2.1.5.js": true, // the script of the /redoc page
}

var ginParam = regexp.MustCompile(`[:*]([A-Za-z_]+)`)

// registeredOperations lists "METHOD /path" for every route of the base API, with {param} path parameters.
// The HTTP QUERY method is left out: OpenAPI 3.0 can't describe it, and it does the same as the POST next to it.
func registeredOperations(t *testing.T) []string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	api := platform.NewAPI(nil, "public", nil, 600).WithSchemaServices(platform.SchemaServices{})
	r := gin.New()
	api.Register(r.Group("/api/v1"))
	ops := []string{}
	for _, route := range r.Routes() {
		if !strings.HasPrefix(route.Path, basePrefix+"/") || route.Method == platform.MethodQuery {
			continue
		}
		p := ginParam.ReplaceAllString(strings.TrimPrefix(route.Path, basePrefix), "{$1}")
		op := route.Method + " " + p
		if !notInContract[op] {
			ops = append(ops, op)
		}
	}
	sort.Strings(ops)
	return ops
}

// contractOperations lists "METHOD /path" for every operation in openapi.yaml
func contractOperations(t *testing.T) (*openapi3.T, []string) {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData(apiplatform.OpenAPIYAML)
	require.NoError(t, err)
	ops := []string{}
	for p, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			ops = append(ops, strings.ToUpper(method)+" "+p)
		}
	}
	sort.Strings(ops)
	return doc, ops
}

func TestOpenAPIContract_IsValid(t *testing.T) {
	doc, _ := contractOperations(t)
	require.NoError(t, doc.Validate(openapi3.NewLoader().Context), "openapi.yaml must be a valid OpenAPI document")
}

func TestOpenAPIContract_MatchesRoutes(t *testing.T) {
	routes := registeredOperations(t)
	_, contract := contractOperations(t)
	require.NotEmpty(t, routes)

	inRoutes := map[string]bool{}
	for _, r := range routes {
		inRoutes[r] = true
	}
	inContract := map[string]bool{}
	for _, c := range contract {
		inContract[c] = true
	}
	for _, r := range routes {
		assert.True(t, inContract[r], "route %q is served but not described in docs/api-platform/openapi.yaml", r)
	}
	for _, c := range contract {
		assert.True(t, inRoutes[c], "openapi.yaml describes %q but the server has no such route", c)
	}
}

func TestOpenAPIContract_EveryOperationHasAnIDAndResponses(t *testing.T) {
	doc, _ := contractOperations(t)
	seen := map[string]string{}
	for p, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			where := strings.ToUpper(method) + " " + p
			if assert.NotEmpty(t, op.OperationID, "%s has no operationId (the SDK names its methods after it)", where) {
				if prev, dup := seen[op.OperationID]; dup {
					t.Errorf("operationId %q is used by %s and %s", op.OperationID, prev, where)
				}
				seen[op.OperationID] = where
			}
			if assert.NotNil(t, op.Responses, where) {
				hasSuccess := false
				for code := range op.Responses.Map() {
					hasSuccess = hasSuccess || strings.HasPrefix(code, "2")
				}
				assert.True(t, hasSuccess, "%s documents no 2xx response", where)
			}
		}
	}
}

func TestOpenAPIContract_BaseManagementOperationsAreMarked(t *testing.T) {
	// The per-base spec strips operations marked x-base-management while the feature is off; a schema write
	// route missing the mark would be advertised on bases where it answers 403
	doc, _ := contractOperations(t)
	schemaWrite := regexp.MustCompile(`^/tables(/\{table\}(/columns(/\{column\}|/reorder)?|/constraints(/check|/\{constraint\})?|/primary-key)?)?$`)
	for p, item := range doc.Paths.Map() {
		if !schemaWrite.MatchString(p) {
			continue
		}
		for method, op := range item.Operations() {
			isWrite := method != http.MethodGet ||
				strings.HasSuffix(p, "/constraints") || strings.HasSuffix(p, "/primary-key")
			if !isWrite {
				continue
			}
			marked, _ := op.Extensions["x-base-management"].(bool)
			assert.True(t, marked, "%s %s should be marked x-base-management: true", method, p)
		}
	}
}
