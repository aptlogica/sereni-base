package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestLimiterCountsAWindowPerKey(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	l := middleware.NewLimiter().WithClock(func() time.Time { return now })

	assert.Equal(t, middleware.Quota{OK: true, Limit: 2, Remaining: 1}, l.Take("a", 2))
	now = now.Add(20 * time.Second)
	assert.Equal(t, middleware.Quota{OK: true, Limit: 2, Remaining: 0}, l.Take("a", 2))
	assert.Equal(t, middleware.Quota{Limit: 2, RetryAfter: 40 * time.Second}, l.Take("a", 2))
	assert.True(t, l.Take("b", 2).OK, "another key has its own limit")

	// The first request leaves the window, the second is still in it
	now = now.Add(40 * time.Second)
	assert.True(t, l.Take("a", 2).OK)
	assert.False(t, l.Take("a", 2).OK)
}

func TestLimiterPeekDoesNotCount(t *testing.T) {
	l := middleware.NewLimiter()
	for i := 0; i < 5; i++ {
		assert.True(t, l.Peek("a", 1).OK)
	}
	assert.True(t, l.Take("a", 1).OK)
	assert.False(t, l.Peek("a", 1).OK)
}

func TestLimiterDropsIdleKeys(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	l := middleware.NewLimiter().WithClock(func() time.Time { return now })
	for _, key := range []string{"a", "b", "c"} {
		l.Take(key, 5)
	}
	assert.Equal(t, 3, l.Keys())
	now = now.Add(61 * time.Second)
	l.Take("d", 5)
	assert.Equal(t, 1, l.Keys())
}

func TestClientAddressGroupsIPv6Networks(t *testing.T) {
	address := func(remote string) (out string) {
		_, r := gin.CreateTestContext(httptest.NewRecorder())
		r.GET("/", func(c *gin.Context) { out = middleware.ClientAddress(c) })
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = remote
		r.ServeHTTP(httptest.NewRecorder(), req)
		return out
	}
	assert.Equal(t, "203.0.113.7", address("203.0.113.7:1000"))
	assert.Equal(t, address("[2001:db8:1:2::1]:1000"), address("[2001:db8:1:2:ffff::9]:1000"))
	assert.NotEqual(t, address("[2001:db8:1:2::1]:1000"), address("[2001:db8:1:3::1]:1000"))
}
