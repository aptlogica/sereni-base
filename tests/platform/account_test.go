package platform_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// accountAccess records the calls about the signed-in user's own account
type accountAccess struct {
	*fakeAccess
	calls   []string
	profile platform.ProfileUpdate
	answer  json.RawMessage
}

func (f *accountAccess) UpdateProfile(_ context.Context, _ platform.LoginClient, token string, req platform.ProfileUpdate) (json.RawMessage, error) {
	f.calls, f.profile = append(f.calls, "profile "+token), req
	return json.RawMessage(`{"id":"u1"}`), nil
}

func (f *accountAccess) ChangePassword(_ context.Context, _ platform.LoginClient, token, current, next string) (json.RawMessage, error) {
	f.calls = append(f.calls, "password "+token+" "+current+" "+next)
	return f.answer, nil
}

func (f *accountAccess) ForgotPassword(_ context.Context, _ platform.LoginClient, email, redirectURL string) error {
	f.calls = append(f.calls, "forgot "+email+" "+redirectURL)
	return nil
}

func (f *accountAccess) Permissions(_ context.Context, _ platform.LoginClient, token string) (platform.Permissions, error) {
	out := platform.Permissions{Roles: []string{}, Tables: []platform.TablePermission{}, Folders: []platform.FolderPermission{}}
	if token != "" {
		user := "u1"
		out.UserID, out.Roles = &user, []string{"editor"}
	}
	return out, nil
}

func TestOwnAccountRoutes(t *testing.T) {
	access := &accountAccess{fakeAccess: &fakeAccess{}}
	m := accessAPI(t, access)
	user := []string{"X-Api-Key", publicKey, "Authorization", "Bearer jwt"}

	code, body := m.send("PATCH", "/auth/profile", `{"last_name":"Rao"}`, user...)
	assert.Equal(t, http.StatusOK, code, body)
	require.NotNil(t, access.profile.LastName)
	assert.Equal(t, "Rao", *access.profile.LastName)
	assert.Nil(t, access.profile.FirstName, "not sent, so not changed")
	for _, bad := range []string{`{}`, `{"email":"new@b.co"}`, `{"roles":["admin"]}`} {
		code, _ = m.send("PATCH", "/auth/profile", bad, user...)
		assert.Equal(t, http.StatusBadRequest, code, bad)
	}

	access.answer = json.RawMessage(`{"access_token":"new","refresh_token":"r"}`)
	code, body = m.send("POST", "/auth/change-password", `{"current_password":"old","new_password":"new"}`, user...)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"access_token":"new"`)
	access.answer = nil
	_, body = m.send("POST", "/auth/change-password", `{"current_password":"old","new_password":"new"}`, user...)
	assert.Contains(t, body, `"access_token":null`, "changed, but the user logs in again")
	code, _ = m.send("POST", "/auth/change-password", `{"new_password":"new"}`, user...)
	assert.Equal(t, http.StatusBadRequest, code)

	before := len(access.calls)
	for _, call := range [][2]string{{"PATCH", "/auth/profile"}, {"POST", "/auth/change-password"}} {
		code, _ = m.send(call[0], call[1], `{"last_name":"x"}`, "X-Api-Key", publicKey)
		assert.Equal(t, http.StatusUnauthorized, code, "no user token")
	}
	assert.Len(t, access.calls, before)

	_, _ = m.send("POST", "/auth/forgot-password", `{"email":"a@b.co","redirect_url":"http://localhost:5173/cb"}`, "X-Api-Key", publicKey)
	assert.Equal(t, "forgot a@b.co http://localhost:5173/cb", access.calls[len(access.calls)-1])
}

func TestPermissionsRoute(t *testing.T) {
	m := accessAPI(t, &accountAccess{fakeAccess: &fakeAccess{}})
	code, body := m.send("GET", "/auth/permissions", "", "X-Api-Key", publicKey, "Authorization", "Bearer jwt")
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"data":{"user_id":"u1","roles":["editor"],"tables":[],"folders":[],"manage_users":false,"manage_base":false}`)
	_, body = m.send("GET", "/auth/permissions", "", "X-Api-Key", publicKey)
	assert.Contains(t, body, `"user_id":null`, "a visitor")
	code, _ = m.send("GET", "/auth/permissions", "", "X-Api-Key", secretKey)
	assert.Equal(t, http.StatusBadRequest, code)
}

type logEntries []platform.LogEntry

func (l *logEntries) Write(e platform.LogEntry) { *l = append(*l, e) }

// The owner reads in the logs which rule was missing; the app is told only that the rules refused
func TestRefusalsAreExplainedInTheLogOnly(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	var logs logEntries
	r := gin.New()
	api := platform.NewAPI(db, "public", &fakeWriter{}, 600).WithAccess(&fakeAccess{}).WithLogSink(&logs, "test", false)
	api.Register(r.Group("/api/v1"))
	m := &mockAPI{r: r, mock: mock}
	m.expectSchema()

	token := "x." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user-7"}`)) + ".y"
	code, body := m.send("POST", "/tables/Orders/records", `{"fields":{}}`, "X-Api-Key", publicKey, "Authorization", "Bearer "+token)
	assert.Equal(t, http.StatusForbidden, code)
	assert.NotContains(t, body, "Orders")
	assert.NotContains(t, body, "user-7")
	_, _ = m.send("POST", "/tables/Orders/records/query", `{}`, "X-Api-Key", publicKey)

	require.Len(t, logs, 2)
	assert.Equal(t, `App user user-7: no rule allows to write the table "Orders". To allow it, give write to one of the user's roles in Roles & rules.`, logs[0].Fields.Refusal)
	assert.Equal(t, `Visitors (Anonymous): no rule allows to read the table "Orders". To allow it, give read to Anonymous in Roles & rules.`, logs[1].Fields.Refusal)
}

func TestRedocIsServedByUs(t *testing.T) {
	m := newMockAPI(t, 600)
	for _, encoding := range []string{"", "gzip"} {
		m.expectBase()
		req := httptest.NewRequest("GET", "/api/v1/"+mockBS+"/redoc/redoc-2.1.5.js", nil)
		req.Header.Set("Accept-Encoding", encoding)
		w := httptest.NewRecorder()
		m.r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, encoding, w.Header().Get("Content-Encoding"))
		assert.Greater(t, w.Body.Len(), 200_000)
	}
}
