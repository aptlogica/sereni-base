package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/router"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func publicAPIRouter(t *testing.T) (*gin.Engine, sqlmock.Sqlmock) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	cfg := &config.Config{}
	handlers := createMockHandlers()
	handlers.PublicAPI = platform.NewAPI(db, "public", nil, 600)
	return router.Setup(cfg, handlers, createMockMiddlewares()), mock
}

func serve(r *gin.Engine, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestPublicAPIRoutesSitNextToExistingRoutes(t *testing.T) {
	r, mock := publicAPIRouter(t)
	assert.True(t, r.UseRawPath, "URL-encoded names must reach the handlers")

	// Existing /api/v1 routes still win
	w := serve(r, "/api/v1/health")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Serenibase is running")

	// Any other first segment is a base public ID, looked up by the resolver
	mock.ExpectQuery(`FROM "public".base_api`).WithArgs("bs_abcdefghij").
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "schema_version"}))
	w = serve(r, "/api/v1/bs_abcdefghij/tables")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"not_found"`)
	assert.NoError(t, mock.ExpectationsWereMet(), "the request reached the base resolver")

	// A first segment that is not a public ID is a 404 without a database lookup
	w = serve(r, "/api/v1/auth/bases")
	assert.Equal(t, http.StatusNotFound, w.Code)

	// Unknown paths under a base get the public API's envelope; other unknown paths keep gin's 404
	w = serve(r, "/api/v1/bs_abcdefghij/nothing")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), `"error":{"code":"not_found"`)
	w = serve(r, "/nothing")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.NotContains(t, w.Body.String(), `"error"`)
}

func TestPublicAPIPreflightFromAnyOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	if config.AppConfig == nil {
		config.AppConfig = &config.Config{}
	}
	cfg := &config.Config{}
	handlers := createMockHandlers()
	handlers.PublicAPI = platform.NewAPI(db, "public", nil, 600)
	middlewares := createMockMiddlewares()
	middlewares.CORS = middleware.CORS
	r := router.Setup(cfg, handlers, middlewares)

	// There is no OPTIONS route: the preflight is answered by the CORS middleware before the base lookup
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/bs_abcdefghij/tables/Orders/records", nil)
	req.Header.Set("Origin", "https://my-app.example")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type")
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, "*", w.Header().Get("Access-Control-Allow-Origin"))
	assert.NoError(t, mock.ExpectationsWereMet(), "no database lookup for a preflight")
}
