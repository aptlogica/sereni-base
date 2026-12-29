package platform_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tokenAccess knows app users by their token. Anonymous may list the tables too.
type tokenAccess struct {
	fakeAccess
	users map[string]string // token -> user ID
	err   error             // answers every check
	asked int
}

func (f *tokenAccess) CheckKey(ctx context.Context, schema, base, key string) (platform.KeyAccess, bool, error) {
	f.asked++
	if key == "sk_live_second" {
		return platform.KeyAccess{Secret: true}, true, nil
	}
	return f.fakeAccess.CheckKey(ctx, schema, base, key)
}

func (f *tokenAccess) Authorize(_ context.Context, _, _, token, _, _ string) (platform.RecordAccess, error) {
	switch user, ok := f.users[token]; {
	case f.err != nil:
		return platform.RecordAccess{}, f.err
	case token == "" || ok:
		return platform.RecordAccess{UserID: user}, nil
	}
	return platform.RecordAccess{}, platform.NewError(platform.CodeUnauthorized, "bad token")
}

func (f *tokenAccess) UserInfo(_ context.Context, _ platform.LoginClient, token string) (json.RawMessage, error) {
	return json.RawMessage(`{"sub":"` + f.users[token] + `"}`), nil
}

type limitAPI struct {
	t      *testing.T
	r      *gin.Engine
	mock   sqlmock.Sqlmock
	access *tokenAccess
}

func newLimitAPI(t *testing.T, limits platform.Limits, base int) *limitAPI {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	gin.SetMode(gin.TestMode)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	access := &tokenAccess{users: map[string]string{"asha": "u1", "asha-again": "u1", "ravi": "u2"}}
	platform.NewAPI(db, "public", &fakeWriter{}, base).WithLimits(limits).WithAccess(access).Register(r.Group("/api/v1"))
	// The tables are read once and then cached
	mock.ExpectQuery(q(`FROM "public".models WHERE base_id = $1`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "base_id", "title", "alias"}))
	return &limitAPI{t: t, r: r, mock: mock, access: access}
}

// get lists the tables from an address with a key and an optional user token
func (l *limitAPI) get(ip, key, token string) *httptest.ResponseRecorder {
	return l.path("/tables", ip, key, token)
}

func (l *limitAPI) path(path, ip, key, token string) *httptest.ResponseRecorder {
	(&mockAPI{mock: l.mock}).expectBase()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/"+mockBS+path, nil)
	req.RemoteAddr = ip + ":1234"
	if key != "" {
		req.Header.Set("X-Api-Key", key)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	l.r.ServeHTTP(w, req)
	return w
}

func (l *limitAPI) expect(status int, w *httptest.ResponseRecorder, msg string) {
	l.t.Helper()
	assert.Equal(l.t, status, w.Code, "%s: %s", msg, w.Body.String())
}

func TestVisitorsAreLimitedByAddress(t *testing.T) {
	l := newLimitAPI(t, platform.Limits{Visitor: 2}, 0)
	w := l.get("1.1.1.1", publicKey, "")
	l.expect(200, w, "first")
	assert.Equal(t, "2", w.Header().Get("X-RateLimit-Limit"))
	assert.Equal(t, "1", w.Header().Get("X-RateLimit-Remaining"))
	l.expect(200, l.get("1.1.1.1", publicKey, ""), "second")

	w = l.get("1.1.1.1", publicKey, "")
	l.expect(429, w, "third")
	assert.Equal(t, "0", w.Header().Get("X-RateLimit-Remaining"))
	assert.NotEmpty(t, w.Header().Get("Retry-After"))
	assert.Contains(t, w.Body.String(), `"rate_limited"`)

	l.expect(200, l.get("2.2.2.2", publicKey, ""), "another visitor")
}

func TestDocsPagesCountForTheVisitor(t *testing.T) {
	l := newLimitAPI(t, platform.Limits{Visitor: 1}, 0)
	l.expect(200, l.path("/docs", "1.1.1.1", "", ""), "docs")
	l.expect(429, l.path("/docs", "1.1.1.1", "", ""), "docs again")
}

func TestUsersAreLimitedOnTheirOwn(t *testing.T) {
	l := newLimitAPI(t, platform.Limits{Visitor: 100, User: 2}, 0)
	l.expect(200, l.get("1.1.1.1", publicKey, "asha"), "first")
	w := l.get("9.9.9.9", publicKey, "asha-again")
	l.expect(200, w, "another token and address of the same user")
	assert.Equal(t, "0", w.Header().Get("X-RateLimit-Remaining"))

	asked := l.access.asked
	l.expect(429, l.get("1.1.1.1", publicKey, "asha"), "third")
	assert.Equal(t, asked, l.access.asked, "a known user over the limit is refused before the key is looked up")

	l.expect(200, l.get("1.1.1.1", publicKey, "ravi"), "another user at the same address")
	l.expect(200, l.get("1.1.1.1", publicKey, ""), "a visitor at the same address")
}

func TestUserInfoCountsForTheUser(t *testing.T) {
	l := newLimitAPI(t, platform.Limits{Visitor: 1, User: 2}, 0)
	l.expect(200, l.path("/auth/userinfo", "1.1.1.1", publicKey, "asha"), "first")
	l.expect(200, l.get("1.1.1.1", publicKey, "asha"), "second")
	l.expect(429, l.get("1.1.1.1", publicKey, "asha"), "third")
}

func TestSecretKeysAreLimitedPerKey(t *testing.T) {
	l := newLimitAPI(t, platform.Limits{Visitor: 100, Key: 2}, 0)
	l.expect(200, l.get("1.1.1.1", secretKey, ""), "first")
	l.expect(200, l.get("2.2.2.2", secretKey, ""), "second, another server")
	l.expect(429, l.get("1.1.1.1", secretKey, ""), "third")
	l.expect(200, l.get("1.1.1.1", "sk_live_second", ""), "another key")
}

// Made-up credentials must not have a limit each
func TestWrongKeysAndTokensCountForTheAddress(t *testing.T) {
	for name, send := range map[string]func(l *limitAPI, i string) *httptest.ResponseRecorder{
		"tokens":      func(l *limitAPI, i string) *httptest.ResponseRecorder { return l.get("1.1.1.1", publicKey, "bad"+i) },
		"secret keys": func(l *limitAPI, i string) *httptest.ResponseRecorder { return l.get("1.1.1.1", "sk_live_bad"+i, "") },
		"public keys": func(l *limitAPI, i string) *httptest.ResponseRecorder { return l.get("1.1.1.1", "pk_live_bad"+i, "") },
		"no key":      func(l *limitAPI, _ string) *httptest.ResponseRecorder { return l.get("1.1.1.1", "", "") },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLimitAPI(t, platform.Limits{Visitor: 2}, 0)
			l.expect(200, l.get("1.1.1.1", secretKey, ""), "a working server")
			l.expect(200, l.get("1.1.1.1", publicKey, "asha"), "a signed-in user")
			l.expect(401, send(l, "1"), "first")
			l.expect(401, send(l, "2"), "second")
			l.expect(429, send(l, "3"), "third")
			// Those the server knows go on
			l.expect(200, l.get("1.1.1.1", secretKey, ""), "the server")
			l.expect(200, l.get("1.1.1.1", publicKey, "asha"), "the user")
		})
	}
}

func TestServerErrorsDontCountForTheAddress(t *testing.T) {
	l := newLimitAPI(t, platform.Limits{Visitor: 1}, 0)
	l.access.err = platform.NewError(platform.CodeUnavailable, "down")
	for i := 0; i < 3; i++ {
		l.expect(503, l.get("1.1.1.1", publicKey, "asha"), "sereni-auth is down")
	}
	l.access.err = nil
	l.expect(200, l.get("1.1.1.1", publicKey, "asha"), "and is back")
}

func TestOneCallerCantUseUpTheBase(t *testing.T) {
	l := newLimitAPI(t, platform.Limits{Visitor: 2}, 4)
	for i := 0; i < 20; i++ {
		l.get("1.1.1.1", publicKey, "")
	}
	l.expect(200, l.get("2.2.2.2", publicKey, ""), "third request that counts")
	l.expect(200, l.get("3.3.3.3", publicKey, ""), "fourth")
	w := l.get("4.4.4.4", publicKey, "")
	l.expect(429, w, "the base's safety limit")
	assert.True(t, strings.Contains(w.Body.String(), "this base"))
}
