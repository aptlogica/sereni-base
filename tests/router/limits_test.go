package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/router"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// clientAddress is the address the server sees for a request from remote that says it is forwarded for 1.2.3.4
func clientAddress(t *testing.T, trusted, remote string) (ip string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := router.Setup(&config.Config{Server: config.ServerConfig{TrustedProxies: trusted}}, createMockHandlers(), createMockMiddlewares())
	r.GET("/address", func(c *gin.Context) { ip = c.ClientIP() })
	req := httptest.NewRequest(http.MethodGet, "/address", nil)
	req.RemoteAddr = remote + ":1000"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	req.Header.Set("X-Real-IP", "1.2.3.4")
	r.ServeHTTP(httptest.NewRecorder(), req)
	return ip
}

func TestForwardedAddressIsBelievedOnlyFromTrustedProxies(t *testing.T) {
	assert.Equal(t, "203.0.113.7", clientAddress(t, "", "203.0.113.7"), "no proxy by default")
	assert.Equal(t, "1.2.3.4", clientAddress(t, "10.0.0.5, 192.168.0.0/16", "10.0.0.5"))
	assert.Equal(t, "1.2.3.4", clientAddress(t, "10.0.0.5, 192.168.0.0/16", "192.168.4.4"))
	assert.Equal(t, "203.0.113.7", clientAddress(t, "10.0.0.5", "203.0.113.7"), "someone else")
	assert.Equal(t, "10.0.0.5", clientAddress(t, "10.0.0.5,nonsense", "10.0.0.5"), "an unreadable list trusts nobody")
}

func TestFalseAddressDoesNotResetTheLoginLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := router.Setup(&config.Config{}, createMockHandlers(), createMockMiddlewares())
	last := 0
	for i := 0; i < 21; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.Header.Set("X-Forwarded-For", "1.2.3."+string(rune('0'+i%10))+string(rune('0'+i/10)))
		r.ServeHTTP(w, req)
		last = w.Code
	}
	assert.Equal(t, http.StatusTooManyRequests, last)
}

func TestDashboardUsersHaveTheirOwnLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	middlewares := createMockMiddlewares()
	middlewares.AuthMiddleware = func() gin.HandlerFunc {
		return func(c *gin.Context) { c.Set("user_id", c.GetHeader("X-User")) }
	}
	r := router.Setup(&config.Config{Server: config.ServerConfig{UserRateLimitPerMinute: 2}}, createMockHandlers(), middlewares)
	send := func(user string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/export-job/x", nil)
		req.Header.Set("X-User", user)
		r.ServeHTTP(w, req)
		return w
	}
	assert.NotEqual(t, http.StatusTooManyRequests, send("a").Code)
	assert.NotEqual(t, http.StatusTooManyRequests, send("a").Code)
	w := send("a")
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.NotEmpty(t, w.Header().Get("Retry-After"))
	assert.NotEqual(t, http.StatusTooManyRequests, send("b").Code)
}
