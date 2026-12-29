//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"strings"
	"testing"

	apiplatform "github.com/aptlogica/sereni-base/docs/api-platform"
	"github.com/getkin/kin-openapi/openapi3"
)

// Go runs the tests in the order of the files, so these two come after all others: the limit on logins would
// stop them, and the list of endpoints needs all calls.

// The limit counts the address the request came from. An invented X-Forwarded-For doesn't start a new count.
func TestLoginLimit(t *testing.T) {
	a := newApp(t, "Limits")
	for i := range 40 {
		got := visitor(a).with("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i)).
			on(t, a, "POST", "/auth/login", object{"email": email("nobody"), "password": password})
		if got.status == 429 {
			if i != 20 || got.code() != "rate_limited" || got.header.Get("Retry-After") == "" {
				t.Errorf("%s after %d logins, Retry-After %q", got, i, got.header.Get("Retry-After"))
			}
			return
		}
		got.want(t, 401)
	}
	t.Error("40 logins in a row were all let through")
}

// Every endpoint of the contract was called. tests/step1a checks that the contract has every route of the server.
func TestEveryEndpointWasCalled(t *testing.T) {
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "-test.run=") && arg != "-test.run=" {
			t.Skip("only some of the tests ran")
		}
	}
	spec, err := openapi3.NewLoader().LoadFromData(apiplatform.OpenAPIYAML)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			total++
			if !called.made(method, path) {
				t.Errorf("no test calls %s %s", method, path)
			}
		}
	}
	if total < 40 {
		t.Errorf("the contract has only %d endpoints", total)
	}
}
