package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aptlogica/sereni-base/internal/router"
	"github.com/stretchr/testify/assert"
)

func TestTrimTrailingSlash(t *testing.T) {
	const bs = "/api/v1/bs_abcdefghij"
	for path, want := range map[string]string{
		bs + "/tables/Orders/records/":  bs + "/tables/Orders/records",
		bs + "/tables/Orders/records//": bs + "/tables/Orders/records",
		bs + "/tables/Orders/records":   bs + "/tables/Orders/records",
		bs + "/auth/login/":             bs + "/auth/login",
		bs + "/storage/photos/":         bs + "/storage/photos",
		bs + "/storage/photos/a/":       bs + "/storage/photos/a/", // a file's name may end with a slash
		bs + "/files/photos/a/":         bs + "/files/photos/a/",
		bs + "/docs/":                   bs + "/docs/",
		"/api/v1/workspace/":            "/api/v1/workspace/", // the dashboard's own API is left alone
	} {
		var got string
		h := router.TrimTrailingSlash(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.URL.Path }))
		req := httptest.NewRequest(http.MethodPost, path, nil)
		h.ServeHTTP(httptest.NewRecorder(), req)
		assert.Equal(t, want, got)
		assert.Equal(t, path, req.URL.Path, "the caller's request isn't changed")
	}
}
