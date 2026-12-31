package appauth_test

import (
	"context"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthorizeManagers(t *testing.T) {
	for grant, route := range map[string]string{"base:users": "GET /users", "base:manage": "POST /tables"} {
		t.Run(grant, func(t *testing.T) { testAuthorizeManager(t, grant, route) })
	}
}

func testAuthorizeManager(t *testing.T, grant, route string) {
	for _, tc := range []struct {
		name, token string
		grants      map[string][]string
		tokenErr    error
		want        string
	}{
		{name: "role with the grant", token: "jwt", grants: map[string][]string{"jwt": {"base:users"}}},
		{name: "no role with it", token: "jwt", want: "forbidden"},
		{name: "never as Anonymous", token: "jwt", grants: map[string][]string{"": {"base:users"}}, want: "forbidden"},
		{name: "not signed in", grants: map[string][]string{"": {"base:users"}}, want: "forbidden"},
		{name: "bad token", token: "jwt", tokenErr: &sereniauth.APIError{Status: 401, Code: "invalid_token"}, want: "invalid_token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, auth, _, svc := requestSetup(t)
			auth.grants, auth.tokenErr = tc.grants, tc.tokenErr
			expectLoginOn(m)
			expectAppAccess(m, "every_app")
			authorize := svc.AuthorizeUsers
			if grant == "base:manage" {
				authorize = svc.AuthorizeSchema
			}
			got, err := authorize(context.Background(), schema, baseID, tc.token)
			if tc.want != "" {
				assert.Equal(t, tc.want, codeOf(t, err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "user-jwt", got)
			assert.Equal(t, route, auth.verifies[0].Author.Method+" "+auth.verifies[0].Author.Route)
		})
	}
}

// managersAuth is membersAuth whose roles hold grants
type managersAuth struct {
	*membersAuth
	byRole map[string][]string
}

func (f *managersAuth) ListRoleGrants(_ context.Context, _, _, role string) ([]sereniauth.Grant, error) {
	names, ok := f.byRole[role]
	if !ok {
		return nil, &sereniauth.APIError{Status: 404, Code: sereniauth.CodeRoleNotFound}
	}
	var out []sereniauth.Grant
	for _, n := range names {
		out = append(out, sereniauth.Grant{Name: n})
	}
	return out, nil
}

func TestCheckUserChange(t *testing.T) {
	at := func(roles ...string) map[string][]string { return map[string][]string{bsID: roles} }
	for _, tc := range []struct {
		name     string
		change   platform.UserChange
		defaults string
		refused  string // part of the message; empty: allowed
	}{
		{name: "invite with a lesser role", change: platform.UserChange{Roles: []string{"viewer"}}},
		{name: "own rows are less than all rows", change: platform.UserChange{Roles: []string{"member"}}},
		{name: "rules of Authenticated count for the manager", change: platform.UserChange{Roles: []string{"noter"}}},
		{name: "a role like their own", change: platform.UserChange{Roles: []string{"manager"}}},
		{name: "invite with a greater role", change: platform.UserChange{Roles: []string{"viewer", "admin"}}, refused: `"admin" allows more`},
		{name: "invite with default roles", defaults: `["viewer"]`},
		{name: "default roles that allow more", defaults: `["admin"]`, refused: `"admin" allows more`},
		{name: "invite without roles", change: platform.UserChange{Roles: []string{}}, defaults: `["admin"]`},
		{name: "give a role", change: platform.UserChange{UserID: "viewer", Roles: []string{"viewer", "member"}}},
		{name: "give a greater role", change: platform.UserChange{UserID: "viewer", Roles: []string{"admin"}}, refused: `"admin" allows more`},
		{name: "give a role that manages the base", change: platform.UserChange{UserID: "viewer", Roles: []string{"builder"}}, refused: `"builder" allows more`},
		{name: "take a greater role", change: platform.UserChange{UserID: "admin", Roles: []string{}}, refused: `"admin" allows more`},
		{name: "keep a greater role", change: platform.UserChange{UserID: "admin", Roles: []string{"admin", "viewer"}}},
		{name: "own roles", change: platform.UserChange{UserID: "manager", Roles: []string{"manager", "viewer"}}, refused: "your own roles"},
		{name: "unknown role is answered by the change", change: platform.UserChange{Roles: []string{"boss"}}},
		{name: "unknown user is answered by the change", change: platform.UserChange{UserID: "nobody", Roles: []string{"admin"}}},
		{name: "block", change: platform.UserChange{UserID: "viewer", Block: true}},
		{name: "block an equal", change: platform.UserChange{UserID: "peer", Block: true}},
		{name: "block oneself", change: platform.UserChange{UserID: "manager", Block: true}, refused: "block yourself"},
		{name: "block an admin", change: platform.UserChange{UserID: "admin", Block: true}, refused: "allows more than yours"},
		{name: "block a user of another app", change: platform.UserChange{UserID: "shared", Block: true}, refused: "another app"},
		{name: "a user only of another app is not found by the change", change: platform.UserChange{UserID: "elsewhere", Block: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := &managersAuth{
				membersAuth: &membersAuth{users: map[string]sereniauth.User{}, roles: map[string]map[string][]string{
					"manager": at("manager", appauth.RoleAppAccess), "peer": at("manager"), "admin": at("admin"),
					// roles of Keycloak's own applications, and access alone, are not another app's roles
					"viewer":    {bsID: {"viewer"}, "account": {"manage-account"}, "bs_other00000": {appauth.RoleAppAccess}},
					"shared":    {bsID: {"viewer"}, "bs_other00000": {"viewer"}},
					"elsewhere": {"bs_other00000": {"admin"}},
				}},
				byRole: map[string][]string{
					"authenticated": {"notes:read"}, "anonymous": {},
					"viewer": {"orders:read", "base:read"}, "member": {"orders:read.own", "orders:write.own"}, "noter": {"notes:read"},
					"manager": {"orders:read", "orders:write", "base:read", "base:users"},
					"admin":   {"orders:read", "salaries:read"},
					"builder": {"base:manage"},
				},
			}
			for id := range auth.roles {
				auth.users[id] = sereniauth.User{ID: id}
			}
			m, dev := developer(t, auth)
			m.MatchExpectationsInOrder(false)
			expectLoginOn(m)
			if tc.defaults == "" {
				tc.defaults = "[]"
			}
			expectLoginSettings(m, "[]", tc.defaults, false)
			expectLoginSettings(m, "[]", tc.defaults, false)
			err := dev.CheckUserChange(context.Background(), schema, baseID, "manager", tc.change)
			if tc.refused == "" {
				require.NoError(t, err)
				return
			}
			assert.Equal(t, "forbidden", codeOf(t, err))
			assert.ErrorContains(t, err, tc.refused)
		})
	}
}

// ---- Roles & rules: Management ----

func (g *gridAuth) BulkApplicationGrants(_ context.Context, _, _ string, req sereniauth.BulkGrantsRequest) (sereniauth.BulkGrantsResult, error) {
	for _, c := range req.Create {
		g.made = append(g.made, c.Name)
	}
	return sereniauth.BulkGrantsResult{}, nil
}

func TestRoleCanManage(t *testing.T) {
	on := true
	testRoleRight(t, "base:users", func(on *bool) dto.UpdateAppRoleRequest { return dto.UpdateAppRoleRequest{ManageUsers: on} },
		func(r dto.AppRole) [2]bool { return [2]bool{r.ManageUsers, r.ManageBase} })
	testRoleRight(t, "base:manage", func(on *bool) dto.UpdateAppRoleRequest { return dto.UpdateAppRoleRequest{ManageBase: on} },
		func(r dto.AppRole) [2]bool { return [2]bool{r.ManageBase, r.ManageUsers} })
	for _, req := range []dto.UpdateAppRoleRequest{{ManageUsers: &on}, {ManageBase: &on}} {
		for _, role := range []string{"anonymous", "authenticated"} {
			_, dev := developer(t, newGridAuth(nil))
			_, err := dev.UpdateRole(context.Background(), schema, baseID, role, req)
			assert.Equal(t, "builtin_role", refusal(t, err).Code)
		}
		_, dev := developer(t, newGridAuth(nil))
		_, err := dev.UpdateWorkspaceRole(context.Background(), schema, wsID, "editor", req)
		assert.Equal(t, "management_per_base", refusal(t, err).Code)
	}
}

// testRoleRight turns one right on and off; read returns it and the other one, which must stay off
func testRoleRight(t *testing.T, grant string, request func(on *bool) dto.UpdateAppRoleRequest, read func(dto.AppRole) [2]bool) {
	on, off := true, false
	for _, tc := range []struct {
		name                 string
		held                 []string
		set                  *bool
		made, added, removed []string
	}{
		{name: "on", set: &on, made: []string{grant}, added: []string{grant}},
		{name: "on again", held: []string{grant}, set: &on},
		{name: "off", held: []string{grant}, set: &off, removed: []string{grant}},
		{name: "off again", set: &off},
	} {
		t.Run(grant+" "+tc.name, func(t *testing.T) {
			auth := newGridAuth(map[string][]string{"anonymous": {}, "authenticated": {}, "editor": tc.held})
			m, dev := developer(t, auth)
			expectOn(m)
			expectRolesImported(m, true)
			expectGrid(m, ordersSynced)
			got, err := dev.UpdateRole(context.Background(), schema, baseID, "editor", request(tc.set))
			require.NoError(t, err)
			require.Len(t, got.Roles, 3)
			assert.Equal(t, [2]bool{}, read(got.Roles[1]))
			assert.Equal(t, [2]bool{*tc.set, false}, read(got.Roles[2]))
			assert.Equal(t, tc.made, auth.made)
			assert.Equal(t, tc.added, auth.added["editor"])
			assert.Equal(t, tc.removed, auth.removed["editor"])
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}
