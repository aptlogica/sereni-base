package platform_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// accessAPI is the API with access as its check, and no key added to requests
func accessAPI(t *testing.T, access platform.AccessService) *mockAPI {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.UseRawPath = true
	r.Use(middleware.RequestID())
	api := platform.NewAPI(db, "public", &fakeWriter{}, 600).WithSchemaServices(platform.SchemaServices{})
	if access != nil {
		api.WithAccess(access)
	}
	api.Register(r.Group("/api/v1"))
	return &mockAPI{r: r, mock: mock}
}

func (m *mockAPI) send(method, path, body string, headers ...string) (int, string) {
	m.expectBase()
	req := httptest.NewRequest(method, "/api/v1/"+mockBS+path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	m.r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestRequestsNeedAKey(t *testing.T) {
	m := accessAPI(t, &fakeAccess{})
	for _, route := range m.r.Routes() {
		path := strings.TrimPrefix(route.Path, "/api/v1/:bs")
		if path == "/openapi.json" || path == "/postman.json" || path == "/docs" || path == "/redoc" || strings.HasPrefix(path, "/redoc/") ||
			path == "/files/:folder/*path" { // needs a public folder or a signed link instead
			continue
		}
		path = strings.NewReplacer(":table", "Orders", ":record", "r", ":column", "c", ":constraint", "k", ":user", "u").Replace(path)
		code, body := m.send(route.Method, path, "{}")
		assert.Equal(t, http.StatusUnauthorized, code, "%s %s", route.Method, path)
		assert.Contains(t, body, `"unauthorized"`)
	}
	code, _ := m.send("GET", "/tables", "", "X-Api-Key", "sk_live_other")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = m.send("GET", "/docs", "")
	assert.Equal(t, http.StatusOK, code)
}

func TestWithoutACheckNothingIsServed(t *testing.T) {
	code, _ := accessAPI(t, nil).send("GET", "/tables", "", "X-Api-Key", secretKey)
	assert.Equal(t, http.StatusServiceUnavailable, code)
}

func TestBaseManagementNeedsASecretKeyWithSchemaChanges(t *testing.T) {
	m := accessAPI(t, &fakeAccess{})
	for _, key := range []string{publicKey, "sk_live_noschema"} {
		code, body := m.send("POST", "/tables", `{"name":"X"}`, "X-Api-Key", key)
		assert.Equal(t, http.StatusForbidden, code)
		assert.Contains(t, body, `"forbidden"`)
	}
	_, body := m.send("POST", "/tables", `{"name":"X"}`, "X-Api-Key", secretKey)
	assert.Contains(t, body, `"feature_disabled"`, "the key passes; the base's switch is next")
}

// A role can let its users change tables and fields: with the public key and their own token
func TestSignedInUserWithTheRoleManagesTheBase(t *testing.T) {
	const on = `{"base_management":{"enabled":true}}`
	routes := [][2]string{
		{"POST", "/tables"}, {"PATCH", "/tables/Orders"}, {"DELETE", "/tables/Orders"},
		{"POST", "/tables/Orders/columns"}, {"PATCH", "/tables/Orders/columns/c"}, {"DELETE", "/tables/Orders/columns/c"},
		{"POST", "/tables/Orders/columns/reorder"}, {"GET", "/tables/Orders/constraints"}, {"POST", "/tables/Orders/constraints"},
		{"POST", "/tables/Orders/constraints/check"}, {"PUT", "/tables/Orders/constraints/k"}, {"DELETE", "/tables/Orders/constraints/k"},
		{"GET", "/tables/Orders/primary-key"}, {"PUT", "/tables/Orders/primary-key"},
	}
	send := func(manager, settings string, r [2]string, key, token string) (int, string) {
		return accessAPI(t, &fakeAccess{AppUsers: &fakeUsers{manager: manager}}).sendAs(settings, r[0], r[1], "{}", key, token)
	}
	for _, r := range routes {
		t.Run(r[0]+" "+r[1], func(t *testing.T) {
			_, body := send("u1", "{}", r, publicKey, "builder")
			assert.Contains(t, body, `"feature_disabled"`, "the user passes; the base's switch is next")
			for _, who := range [][2]string{{publicKey, "other"}, {publicKey, ""}, {"sk_live_noschema", "builder"}} {
				code, body := send("u1", on, r, who[0], who[1])
				assert.Equal(t, http.StatusForbidden, code, who)
				assert.Contains(t, body, `"forbidden"`)
			}
			code, _ := send("", on, r, publicKey, "builder")
			assert.Equal(t, http.StatusServiceUnavailable, code, "a user without an ID is refused")
		})
	}
}

func TestPublicKeyIsCheckedByTheTablesDBName(t *testing.T) {
	access := &fakeAccess{}
	m := accessAPI(t, access)
	m.expectSchema()
	records := "/tables/" + mockAlias + "/records"

	for _, call := range []struct{ method, path, want string }{
		{"GET", "/tables", "GET /tables"},
		{"GET", "/tables/Orders/records", "GET " + records},
		{"GET", "/tables/Orders/records/rec_7", "GET " + records + "/record"},
		{"DELETE", "/tables/Orders/records/rec_7", "DELETE " + records + "/record"},
		{"QUERY", "/tables/Orders/records/query", "POST " + records + "/query"},
	} {
		access.asked = nil
		code, _ := m.send(call.method, call.path, "{}", "Authorization", "Bearer "+publicKey)
		assert.Equal(t, http.StatusForbidden, code)
		assert.Equal(t, []string{" " + call.want}, access.asked, "as Anonymous")
	}
	access.asked = nil
	_, _ = m.send("GET", "/tables", "", "X-Api-Key", publicKey, "Authorization", "Bearer user.jwt")
	assert.Equal(t, []string{"user.jwt GET /tables"}, access.asked)
}

func TestLinkedTablesAreCheckedToo(t *testing.T) {
	read := " GET /tables/" + mockAlias + "/records"
	for name, path := range map[string]string{
		"expand": "/tables/Orders/records?expand=Customer",
		"filter": "/tables/Orders/records?filter%5BCustomer.Country%5D=India",
	} {
		t.Run(name, func(t *testing.T) {
			access := &fakeAccess{allow: map[string]bool{read: true}}
			m := accessAPI(t, access)
			m.expectSchema()
			m.expectLinkTarget()
			m.expectDefaultKey()
			m.mock.ExpectQuery(q(`FROM "public".columns WHERE model_id = $1`)).WithArgs(mockTargetID).
				WillReturnRows(sqlmock.NewRows([]string{"id", "title", "column_name", "uidt", "dt", "meta", "system", "order_index"}).
					AddRow("bbbbbbbb-0000-0000-0000-000000000001", "Country", "country_x", "text", "", "{}", false, 0))
			code, body := m.send("GET", path, "", "X-Api-Key", publicKey)
			assert.Equal(t, http.StatusForbidden, code, body)
			assert.Equal(t, []string{read, " GET /tables/customers_x/records"}, access.asked)
		})
	}
}

func TestLoginRoutes(t *testing.T) {
	access := &fakeAccess{}
	m := accessAPI(t, access)
	access.signIn = func(email, password string) (json.RawMessage, error) {
		if password != "right" {
			err := platform.NewError("invalid_credentials", "invalid username or password")
			err.HTTPStatus = http.StatusUnauthorized
			return nil, err
		}
		return json.RawMessage(`{"access_token":"a"}`), nil
	}
	// No rule is asked: anyone with the public key may sign in
	code, body := m.send("POST", "/auth/login", `{"email":"a@b.co","password":"right"}`, "X-Api-Key", publicKey)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"data":{"access_token":"a"}`)
	assert.Empty(t, access.asked)

	code, body = m.send("POST", "/auth/login", `{"email":"a@b.co","password":"wrong"}`, "X-Api-Key", publicKey)
	assert.Equal(t, http.StatusUnauthorized, code)
	assert.Contains(t, body, `"code":"invalid_credentials"`)

	for _, bad := range []string{``, `{`, `{"email":"a@b.co"}`, `{"email":"a@b.co","password":"x","application":"bs_other00000"}`, `{"email":"a","password":"b"}{}`} {
		code, _ = m.send("POST", "/auth/login", bad, "X-Api-Key", publicKey)
		assert.Equal(t, http.StatusBadRequest, code, bad)
	}

	access.signUp = func(req platform.SignupRequest) (json.RawMessage, error) {
		return json.RawMessage(`{"id":"u1"}`), nil
	}
	code, _ = m.send("POST", "/auth/signup", `{"email":"a@b.co","password":"x"}`, "X-Api-Key", publicKey)
	assert.Equal(t, http.StatusCreated, code)

	code, _ = m.send("GET", "/auth/userinfo", "", "X-Api-Key", publicKey)
	assert.Equal(t, http.StatusUnauthorized, code, "no user token")
}

func TestLoginAttemptsAreLimited(t *testing.T) {
	access := &fakeAccess{signIn: func(string, string) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }}
	m := accessAPI(t, access)
	last := 0
	for i := 0; i < 21; i++ {
		last, _ = m.send("POST", "/auth/login", `{"email":"a@b.co","password":"x"}`, "X-Api-Key", publicKey)
	}
	assert.Equal(t, http.StatusTooManyRequests, last)
}
