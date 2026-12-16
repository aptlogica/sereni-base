package tests

import (
	"net/http"
	"testing"

	appPkg "github.com/aptlogica/sereni-base/internal/app"
)

func TestAppNew_ServesThePublicAPIInEveryEnvironment(t *testing.T) {
	for _, env := range []string{"local", "prod"} {
		cleanup := withFakeDatabase(t)
		cfg := validConfig()
		cfg.Server.Env = env
		cfg.PublicAPI.RateLimitPerMinute = 600

		appInstance, err := appPkg.New(cfg)
		cleanup()
		if err != nil {
			t.Fatalf("%s: expected no error, got %v", env, err)
		}
		found := map[string]bool{}
		for _, route := range appInstance.Router().Routes() {
			found[route.Method+" "+route.Path] = true
		}
		for _, want := range []string{
			http.MethodGet + " /api/v1/:bs/tables/:table/records",
			http.MethodPost + " /api/v1/:bs/auth/login",
			http.MethodPost + " /api/v1/:bs/auth/logout",
		} {
			if !found[want] {
				t.Fatalf("%s: expected %s to be registered", env, want)
			}
		}
	}
}
