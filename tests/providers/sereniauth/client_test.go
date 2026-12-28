package sereniauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type captured struct {
	method, path, auth string
	body               map[string]any
}

func server(t *testing.T, status int, answer string, got *captured) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			got.method, got.path, got.auth = r.Method, r.URL.Path, r.Header.Get("Authorization")
			raw, _ := io.ReadAll(r.Body)
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &got.body)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestNotConfigured(t *testing.T) {
	c := sereniauth.New(sereniauth.Config{URL: "http://x"})
	assert.False(t, c.Configured())
	assert.ErrorIs(t, c.CreateRealm(context.Background(), sereniauth.CreateRealmRequest{Realm: "ws_a"}), sereniauth.ErrNotConfigured)
}

func TestCreateRealmSendsCredentialAndBody(t *testing.T) {
	var got captured
	srv := server(t, http.StatusCreated, `{"realm":"ws_0123456789"}`, &got)
	c := sereniauth.New(sereniauth.Config{URL: srv.URL + "/", Credential: "secret"})

	err := c.CreateRealm(context.Background(), sereniauth.CreateRealmRequest{
		Realm: "ws_0123456789", DisplayName: "Acme", Token: sereniauth.NoRolesNoGrants(),
	})
	require.NoError(t, err)
	assert.Equal(t, http.MethodPost, got.method)
	assert.Equal(t, "/v1/realms", got.path)
	assert.Equal(t, "Bearer secret", got.auth)
	assert.Equal(t, "ws_0123456789", got.body["realm"])
	token := got.body["token"].(map[string]any)
	assert.Equal(t, false, token["application_grants"])
	assert.Equal(t, false, token["realm_roles"])
}

// Keycloak needs longer than the timeout of one call to build a realm
func TestCreateRealmOutlastsTheCallTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "s", Timeout: 20 * time.Millisecond})

	require.NoError(t, c.CreateRealm(context.Background(), sereniauth.CreateRealmRequest{Realm: "ws_a"}))
	assert.ErrorIs(t, c.RestoreRealm(context.Background(), "ws_a"), sereniauth.ErrTimeout)
}

func TestConflictIsAPIErrorWithCode(t *testing.T) {
	srv := server(t, http.StatusConflict, `{"error":{"code":"realm_exists","message":"exists"},"request_id":"r1"}`, nil)
	c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "s"})

	err := c.CreateRealm(context.Background(), sereniauth.CreateRealmRequest{Realm: "ws_a"})
	require.Error(t, err)
	assert.True(t, sereniauth.IsCode(err, sereniauth.CodeRealmExists))
	var apiErr *sereniauth.APIError
	require.True(t, errors.As(err, &apiErr))
	assert.Equal(t, http.StatusConflict, apiErr.Status)
	assert.Equal(t, "r1", apiErr.RequestID)
}

func TestServerErrorAndUnauthorizedAreUnavailable(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusUnauthorized} {
		srv := server(t, status, `{}`, nil)
		c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "s"})
		err := c.CreateApplication(context.Background(), "ws_a", sereniauth.CreateApplicationRequest{ClientID: "bs_a"})
		assert.ErrorIs(t, err, sereniauth.ErrUnavailable, "status %d", status)
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	t.Cleanup(srv.Close)
	c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "s", Timeout: 20 * time.Millisecond})
	err := c.CreateApplicationRole(context.Background(), "ws_a", "bs_a", "anonymous", "")
	assert.ErrorIs(t, err, sereniauth.ErrTimeout)
}

func TestUnreachableIsUnavailable(t *testing.T) {
	c := sereniauth.New(sereniauth.Config{URL: "http://127.0.0.1:1", Credential: "s"})
	assert.ErrorIs(t, c.RestoreRealm(context.Background(), "ws_a"), sereniauth.ErrUnavailable)
}

func TestBulkGrantsPathAndResult(t *testing.T) {
	var got captured
	srv := server(t, http.StatusOK,
		`{"failed":1,"results":[{"name":"t:read","action":"create","outcome":"created"},{"name":"t:write","action":"create","outcome":"failed","error":{"code":"x","message":"boom"}}]}`,
		&got)
	c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "s"})

	res, err := c.BulkApplicationGrants(context.Background(), "ws_a", "bs_b", sereniauth.BulkGrantsRequest{
		Create: []sereniauth.GrantInput{{Name: "t:read"}, {Name: "t:write"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "/v1/realms/ws_a/applications/bs_b/grants/bulk", got.path)
	assert.Equal(t, 1, res.Failed)
	require.Len(t, res.Results, 2)
	assert.Equal(t, "boom", res.Results[1].Error.Message)
}

func TestBulkGrantsRefusesOver100(t *testing.T) {
	c := sereniauth.New(sereniauth.Config{URL: "http://x", Credential: "s"})
	_, err := c.BulkApplicationGrants(context.Background(), "ws_a", "bs_b", sereniauth.BulkGrantsRequest{
		Create: make([]sereniauth.GrantInput, 101),
	})
	assert.Error(t, err)
}

func TestRoleBodyAndPath(t *testing.T) {
	var got captured
	srv := server(t, http.StatusCreated, `{}`, &got)
	c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "s"})
	require.NoError(t, c.CreateApplicationRole(context.Background(), "ws_a", "bs_b", "authenticated", "Every signed-in user"))
	assert.Equal(t, "/v1/realms/ws_a/applications/bs_b/roles", got.path)
	assert.Equal(t, "authenticated", got.body["name"])
}

func TestSetEmailVerified(t *testing.T) {
	var got captured
	srv := server(t, http.StatusOK, `{"id":"u1","enabled":true,"email_verified":true}`, &got)
	u, err := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "s"}).SetEmailVerified(context.Background(), "ws_a", "u1", true)
	require.NoError(t, err)
	assert.True(t, u.EmailVerified)
	assert.Equal(t, "/v1/realms/ws_a/users/u1/email-verified", got.path)
	assert.Equal(t, map[string]any{"email_verified": true}, got.body)
}

// Fields left at their zero value are not sent: sereni-auth refuses activate and verify_email on other purposes
func TestIssueOneTimeTokenBody(t *testing.T) {
	for _, tc := range []struct {
		req  sereniauth.OneTimeTokenRequest
		want map[string]any
	}{
		{sereniauth.OneTimeTokenRequest{Purpose: sereniauth.PurposeSetPassword, VerifyEmail: true, TTLSeconds: 60},
			map[string]any{"purpose": "set_password", "verify_email": true, "ttl_seconds": 60.0}},
		{sereniauth.OneTimeTokenRequest{Purpose: sereniauth.PurposeVerifyEmail, Activate: true, TTLSeconds: 60},
			map[string]any{"purpose": "verify_email", "activate": true, "ttl_seconds": 60.0}},
		{sereniauth.OneTimeTokenRequest{Purpose: sereniauth.PurposeReset}, map[string]any{"purpose": "reset"}},
	} {
		var got captured
		srv := server(t, http.StatusCreated, `{"token":"tok"}`, &got)
		c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "secret"})
		_, err := c.IssueOneTimeToken(context.Background(), "ws_a", "u1", tc.req)
		require.NoError(t, err)
		assert.Equal(t, "/v1/realms/ws_a/users/u1/one-time-tokens", got.path)
		assert.Equal(t, tc.want, got.body)
	}
}
