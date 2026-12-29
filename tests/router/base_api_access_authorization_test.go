package tests

// Who may turn a base's API on, read its status and read its logs, by role.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/stretchr/testify/assert"
)

// roleAccess models a user with one role on one scope. Permission checks always pass, so a refusal comes
// from the role guard.
type roleAccess struct {
	regularMemberAccess
	role, scopeType, scopeID string
}

func (a roleAccess) GetUserAccessMembers(context.Context, string, string) ([]dto.AccessMemberDTO, error) {
	return []dto.AccessMemberDTO{{UserID: "user-b", ScopeType: a.scopeType, ScopeID: &a.scopeID}}, nil
}

func (a roleAccess) GetUserHighestRole(context.Context, string, string, string, *string) (*dto.AccessRoleDTO, error) {
	return &dto.AccessRoleDTO{Name: a.role}, nil
}

func TestBaseAPIAccessByRole(t *testing.T) {
	roles, scopes := constant.RBACRoleNames, constant.ScopeLevels
	users := []struct {
		name                 string
		access               roleAccess
		enable, logs, status bool
	}{
		{"owner", roleAccess{role: roles.Owner, scopeType: scopes.System}, true, true, true},
		{"co-owner", roleAccess{role: roles.CoOwner, scopeType: scopes.System}, true, true, true},
		{"maintainer", roleAccess{role: roles.WorkspaceMaintainer, scopeType: scopes.Workspace, scopeID: "ws-attacker"}, false, true, true},
		{"workspace-read", roleAccess{role: roles.WorkspaceMaintainerRO, scopeType: scopes.Workspace, scopeID: "ws-attacker"}, false, false, true},
		{"base-member", roleAccess{role: roles.BaseMember, scopeType: scopes.Base, scopeID: "base-own"}, false, false, true},
		{"base-read", roleAccess{role: roles.BaseMemberReadOnly, scopeType: scopes.Base, scopeID: "base-own"}, false, false, true},
		{"maintainer of another workspace", roleAccess{role: roles.WorkspaceMaintainer, scopeType: scopes.Workspace, scopeID: "ws-victim"}, false, false, false},
	}
	for _, u := range users {
		r := settingsRouter(u.access)
		for _, route := range []struct {
			method, path string
			allowed      bool
		}{
			{http.MethodPost, "/api/enable", u.enable},
			{http.MethodGet, "/api/logs", u.logs},
			{http.MethodGet, "/api/logs/count", u.logs},
			{http.MethodGet, "/api", u.status},
		} {
			t.Run(u.name+" "+route.method+" "+route.path, func(t *testing.T) {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(route.method, "/api/v1/base/base-own"+route.path, strings.NewReader("{}")))
				if route.allowed {
					// The stub handler fails after the guards; it must not be refused by them
					assert.NotContains(t, w.Body.String(), "ERR_0002", "refused: %d %s", w.Code, w.Body.String())
				} else {
					assert.Contains(t, w.Body.String(), "ERR_0002", "not refused: %d %s", w.Code, w.Body.String())
				}
			})
		}
	}
}
