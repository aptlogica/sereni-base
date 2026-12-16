package sereniauth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestA401IsTheUsersOnUserCallsAndOursOnServiceCalls(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid_token","message":"expired"}}`))
	}))
	defer srv.Close()
	c := sereniauth.New(sereniauth.Config{URL: srv.URL, Credential: "service-secret"})

	_, err := c.VerifyUserToken(context.Background(), "ws_1", sereniauth.VerifyRequest{Token: "jwt"})
	assert.True(t, sereniauth.IsCode(err, "invalid_token"))
	_, err = c.Public(context.Background(), "ws_1", sereniauth.PublicCall{Method: "GET", Path: "/auth/userinfo", Token: "jwt"})
	assert.True(t, sereniauth.IsCode(err, "invalid_token"))
	_, err = c.Verify(context.Background(), "ws_1", sereniauth.VerifyRequest{AsRole: "anonymous"})
	require.ErrorIs(t, err, sereniauth.ErrUnavailable)

	assert.Equal(t, []string{"", "Bearer jwt", "Bearer service-secret"}, auth, "the service credential never goes out with a user's call")
}
