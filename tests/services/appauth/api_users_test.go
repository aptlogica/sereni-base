package appauth_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// membersAuth is a realm with users and their roles per application
type membersAuth struct {
	appauth.AuthClient
	mu                   sync.Mutex
	users                map[string]sereniauth.User
	roles                map[string]map[string][]string // user → client ID → roles
	rolesErr             error
	createErr, assignErr error
	changes              []string
}

func (f *membersAuth) Configured() bool { return true }

func (f *membersAuth) ListUsers(context.Context, string, sereniauth.UserQuery) (sereniauth.UserPage, error) {
	page := sereniauth.UserPage{Page: 1, HasMore: true}
	for _, id := range []string{"here", "elsewhere", "pending", "blocked"} {
		page.Items = append(page.Items, f.users[id])
	}
	return page, nil
}

func (f *membersAuth) GetUser(_ context.Context, _, id string) (sereniauth.User, error) {
	u, ok := f.users[id]
	if !ok {
		return u, &sereniauth.APIError{Status: http.StatusNotFound, Code: sereniauth.CodeUserNotFound}
	}
	return u, nil
}

func (f *membersAuth) GetUserRoles(_ context.Context, _, id string) (sereniauth.UserRoles, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rolesErr != nil {
		return sereniauth.UserRoles{}, f.rolesErr
	}
	if _, ok := f.users[id]; !ok {
		return sereniauth.UserRoles{}, &sereniauth.APIError{Status: http.StatusNotFound, Code: sereniauth.CodeUserNotFound}
	}
	out := sereniauth.UserRoles{ApplicationRoles: map[string][]sereniauth.Role{}}
	for client, names := range f.roles[id] {
		for _, n := range names {
			out.ApplicationRoles[client] = append(out.ApplicationRoles[client], sereniauth.Role{Name: n})
		}
	}
	return out, nil
}

func (f *membersAuth) ListApplicationRoles(context.Context, string, string) ([]sereniauth.Role, error) {
	return []sereniauth.Role{{Name: "anonymous"}, {Name: "authenticated"}, {Name: "editor"}, {Name: "viewer"}}, nil
}

func (f *membersAuth) AssignApplicationRoles(_ context.Context, _, id, client string, roles []string) error {
	if f.assignErr != nil {
		return f.assignErr
	}
	for _, r := range roles {
		f.changes = append(f.changes, "+"+r)
	}
	if f.roles[id] == nil {
		f.roles[id] = map[string][]string{}
	}
	f.roles[id][client] = append(f.roles[id][client], roles...)
	return nil
}

func (f *membersAuth) UnassignApplicationRole(_ context.Context, _, id, client, role string) error {
	f.changes = append(f.changes, "-"+role)
	var left []string
	for _, r := range f.roles[id][client] {
		if r != role {
			left = append(left, r)
		}
	}
	f.roles[id][client] = left
	return nil
}

func (f *membersAuth) UserAction(_ context.Context, _, id, action string) (sereniauth.User, error) {
	f.changes = append(f.changes, action)
	u := f.users[id]
	u.Enabled = action == "enable"
	return u, nil
}

// members: "elsewhere" has a role on another base of the workspace only
func members(t *testing.T) (*membersAuth, appauth.Developer) {
	auth := &membersAuth{
		users: map[string]sereniauth.User{
			"here":      {ID: "here", Email: "here@x.io", Enabled: true, EmailVerified: true},
			"elsewhere": {ID: "elsewhere", Email: "elsewhere@x.io", Enabled: true, EmailVerified: true},
			"pending":   {ID: "pending", Email: "pending@x.io", PendingActivation: true},
			"blocked":   {ID: "blocked", Email: "blocked@x.io", EmailVerified: true},
		},
		roles: map[string]map[string][]string{
			"here": {bsID: {"viewer"}, "bs_other00000": {"admin"}}, "elsewhere": {"bs_other00000": {"viewer"}},
			"pending": {bsID: {"viewer"}}, "blocked": {bsID: {"viewer"}},
		},
	}
	m, dev := developer(t, auth)
	expectLoginOn(m)
	return auth, dev
}

func TestAPIUsersAreThoseOfTheKeysBase(t *testing.T) {
	ctx := context.Background()
	t.Run("list", func(t *testing.T) {
		_, dev := members(t)
		got, more, err := dev.ListAppUsers(ctx, schema, baseID, platform.AppUserQuery{Page: 1, Limit: 50})
		require.NoError(t, err)
		assert.True(t, more)
		var ids []string
		for _, u := range got {
			ids = append(ids, u.ID)
			assert.Equal(t, []string{"viewer"}, u.Roles, "only the roles on this base")
		}
		assert.Equal(t, []string{"here", "pending", "blocked"}, ids)
	})
	t.Run("a failed role lookup is an error, not a missing user", func(t *testing.T) {
		auth, dev := members(t)
		auth.rolesErr = sereniauth.ErrUnavailable
		_, _, err := dev.ListAppUsers(ctx, schema, baseID, platform.AppUserQuery{Page: 1, Limit: 50})
		assert.Equal(t, "unavailable", codeOf(t, err))
	})
	for _, id := range []string{"elsewhere", "unknown"} {
		t.Run("get and block "+id, func(t *testing.T) {
			_, dev := members(t)
			_, err := dev.GetAppUser(ctx, schema, baseID, id)
			assert.Equal(t, "not_found", codeOf(t, err))
			auth, dev := members(t)
			_, err = dev.SetAppUserBlocked(ctx, schema, baseID, id, true)
			assert.Equal(t, "not_found", codeOf(t, err))
			assert.Empty(t, auth.changes)
		})
	}
}

func TestAPISetRoles(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, user string
		roles      []string
		changes    []string
		want       string
	}{
		{name: "replace, new role first", user: "here", roles: []string{"editor"}, changes: []string{"+editor", "-viewer"}},
		{name: "none", user: "here", roles: []string{}, changes: []string{"-viewer"}},
		{name: "first role here", user: "elsewhere", roles: []string{"viewer"}, changes: []string{"+viewer"}},
		{name: "no role here and none asked", user: "elsewhere", roles: []string{}, want: "not_found"},
		{name: "unknown user", user: "unknown", roles: []string{"viewer"}, want: "not_found"},
		{name: "unknown role changes nothing", user: "here", roles: []string{"editor", "boss"}, want: "validation_failed"},
		{name: "built-in role", user: "here", roles: []string{"authenticated"}, want: "validation_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth, dev := members(t)
			got, err := dev.SetAppUserRoles(ctx, schema, baseID, tc.user, tc.roles)
			assert.Equal(t, tc.changes, auth.changes)
			if tc.want != "" {
				assert.Equal(t, tc.want, codeOf(t, err))
				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, tc.roles, got.Roles)
			if tc.user == "here" {
				assert.Equal(t, []string{"admin"}, auth.roles["here"]["bs_other00000"], "the other base keeps its roles")
			}
		})
	}
}

func (f *membersAuth) CreateUser(_ context.Context, _ string, req sereniauth.CreateUserRequest) (sereniauth.CreatedUser, error) {
	if f.createErr != nil {
		return sereniauth.CreatedUser{}, f.createErr
	}
	u := sereniauth.User{ID: "new", Email: req.Email, Enabled: true}
	f.users["new"] = u
	return sereniauth.CreatedUser{User: u}, nil
}

func (f *membersAuth) SetEmailVerified(_ context.Context, _, id string, verified bool) (sereniauth.User, error) {
	u := f.users[id]
	u.EmailVerified = verified
	f.users[id] = u
	return u, nil
}

func (f *membersAuth) DeleteUser(_ context.Context, _, id string) error {
	delete(f.users, id)
	return nil
}

func (f *membersAuth) ListSessions(context.Context, string, string) ([]sereniauth.Session, error) {
	return nil, nil
}

func TestAPICreateUser(t *testing.T) {
	for _, tc := range []struct {
		name      string
		roles     []string
		createErr error
		assignErr error
		got       []string
		want      string
	}{
		{name: "with a role", roles: []string{"editor"}, got: []string{"editor"}},
		{name: "default roles", got: []string{"viewer"}},
		{name: "no role", roles: []string{}, got: []string{}},
		{name: "unknown role creates nothing", roles: []string{"boss"}, want: "validation_failed"},
		{name: "email in use", roles: []string{"editor"}, want: "user_exists",
			createErr: &sereniauth.APIError{Status: http.StatusConflict, Code: sereniauth.CodeUserExists, Message: "exists"}},
		{name: "roles fail: no account is left", roles: []string{"editor"}, assignErr: sereniauth.ErrUnavailable, want: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth, _ := members(t)
			auth.createErr, auth.assignErr = tc.createErr, tc.assignErr
			db, m, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			m.MatchExpectationsInOrder(false)
			expectLoginOn(m)
			expectRealm(m, "on")
			expectLoginOn(m)
			expectLoginSettings(m, "[]", `["viewer"]`, true)
			expectWorkspaceSettings(m, "", true, 7, 7, 1)
			dev := appauth.NewDeveloper(db, auth, mocks.NewMockBaseAPIService(gomock.NewController(t)), nil)

			got, err := dev.CreateAppUser(context.Background(), schema, baseID, platform.CreateAppUserRequest{Email: "n@x.io", Password: "pw", Roles: tc.roles})
			if tc.want != "" {
				assert.Equal(t, tc.want, codeOf(t, err))
				assert.NotContains(t, auth.users, "new")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "new", got.ID)
			assert.Equal(t, tc.got, got.Roles)
			assert.True(t, got.EmailVerified, "verify_added_users is on")
		})
	}
}

func TestAPIBlock(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, user string
		block      bool
		changes    []string
		status     string
		want       string
	}{
		{name: "block", user: "here", block: true, changes: []string{"disable"}, status: "blocked"},
		{name: "block again", user: "blocked", block: true, changes: []string{"disable"}, status: "blocked"},
		{name: "unblock", user: "blocked", changes: []string{"enable"}, status: "active"},
		{name: "unblock an active user", user: "here", status: "active"},
		{name: "unblock can't activate a pending user", user: "pending", want: "conflict"},
		{name: "block a pending user", user: "pending", block: true, want: "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth, dev := members(t)
			got, err := dev.SetAppUserBlocked(ctx, schema, baseID, tc.user, tc.block)
			assert.Equal(t, tc.changes, auth.changes)
			if tc.want != "" {
				assert.Equal(t, tc.want, codeOf(t, err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.status, got.Status)
		})
	}
}

func TestOnlySecretKeysManageUsers(t *testing.T) {
	_, dev := developer(t, &membersAuth{})
	_, err := dev.CreateKey(context.Background(), schema, baseID, "u1", dto.CreateAPIKeyRequest{Name: "App", Kind: "public", UsersManage: true})
	assert.ErrorContains(t, err, "Only a secret key can manage app users")
}
