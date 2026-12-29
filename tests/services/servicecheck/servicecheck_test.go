package servicecheck_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aptlogica/sereni-base/internal/services/servicecheck"
	"github.com/stretchr/testify/assert"
)

func TestCheck(t *testing.T) {
	answer := func(status int) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(s.Close)
		return s.URL
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	c := servicecheck.New([]servicecheck.Service{
		{Key: "up", Name: "Up", URL: answer(200)},
		{Key: "no_health_page", Name: "No page", URL: answer(404) + "/api/v1/"},
		{Key: "proxy", Name: "Proxy", URL: answer(502)},
		{Key: "gone", Name: "Gone", URL: gone.URL, Without: "Nothing works."},
		{Key: "unset", Name: "Email", Setting: "EMAIL_URL", Without: "No emails."},
	})
	want := map[string]string{"up": "ok", "no_health_page": "ok", "proxy": "unreachable", "gone": "unreachable", "unset": "not_set"}
	for _, s := range c.Check(context.Background()) {
		assert.Equal(t, want[s.Key], s.State, s.Key)
		if s.Key == "unset" {
			assert.Equal(t, "Email is not set up on this server (EMAIL_URL). No emails.", s.Message)
		}
	}
	assert.Len(t, c.Status(), 5)
}

func TestStatusNeverWaits(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { time.Sleep(300 * time.Millisecond) }))
	defer slow.Close()
	c := servicecheck.New([]servicecheck.Service{{Key: "slow", Name: "Slow", URL: slow.URL}})
	start := time.Now()
	assert.Empty(t, c.Status(), "nothing known yet")
	assert.Less(t, time.Since(start), 100*time.Millisecond)
	assert.Eventually(t, func() bool { return len(c.Status()) == 1 }, 3*time.Second, 50*time.Millisecond)
	assert.Nil(t, (*servicecheck.Checker)(nil).Status())
}
