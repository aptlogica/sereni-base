package platform_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const appUserID = "5f0c0a52-7d0e-4a5e-9b6e-0d1f3f1f9a11"

// fakeUsers records the calls and answers with one user
type fakeUsers struct {
	platform.AppUsers
	query   platform.AppUserQuery
	roles   []string
	blocked *bool
	more    bool
	created []platform.CreateAppUserRequest
	// manager is the user whose token ("manager") may manage users; checked are the changes asked for them
	manager string
	refuse  error
	checked []platform.UserChange
}

func (f *fakeUsers) AuthorizeUsers(_ context.Context, _, _, token string) (string, error) {
	if token != "manager" {
		return "", platform.NewError(platform.CodeForbidden, "None of your roles may manage app users.")
	}
	return f.manager, nil
}

func (f *fakeUsers) AuthorizeSchema(_ context.Context, _, _, token string) (string, error) {
	if token != "builder" {
		return "", platform.NewError(platform.CodeForbidden, "None of your roles may manage tables and fields.")
	}
	return f.manager, nil
}

func (f *fakeUsers) CheckUserChange(_ context.Context, _, _, managerID string, change platform.UserChange) error {
	if managerID != f.manager {
		return errors.New("checked as someone else")
	}
	f.checked = append(f.checked, change)
	return f.refuse
}

func (f *fakeUsers) ListAppUsers(_ context.Context, _, _ string, q platform.AppUserQuery) ([]platform.AppUser, bool, error) {
	f.query = q
	return []platform.AppUser{{ID: appUserID, Roles: []string{"editor"}}}, f.more, nil
}

func (f *fakeUsers) CreateAppUser(_ context.Context, _, _ string, req platform.CreateAppUserRequest) (platform.CreatedAppUser, error) {
	f.created = append(f.created, req)
	return platform.CreatedAppUser{AppUser: platform.AppUser{ID: appUserID, Roles: req.Roles}, EmailStatus: "queued"}, nil
}

func (f *fakeUsers) GetAppUser(_ context.Context, _, _, id string) (platform.AppUser, error) {
	return platform.AppUser{ID: id}, nil
}

func (f *fakeUsers) SetAppUserRoles(_ context.Context, _, _, id string, roles []string) (platform.AppUser, error) {
	f.roles = roles
	return platform.AppUser{ID: id, Roles: roles}, nil
}

func (f *fakeUsers) SetAppUserBlocked(_ context.Context, _, _, id string, blocked bool) (platform.AppUser, error) {
	f.blocked = &blocked
	return platform.AppUser{ID: id}, nil
}

// sendWith sends a request to a base with the settings given
func (m *mockAPI) sendWith(settings, method, path, body, key string) (int, string) {
	return m.sendAs(settings, method, path, body, key, "")
}

// sendAs is sendWith with an app user's access token
func (m *mockAPI) sendAs(settings, method, path, body, key, token string) (int, string) {
	m.mock.ExpectQuery(q(`FROM "public".base_api a JOIN "public".bases b ON b.id = a.base_id`)).WithArgs(mockBS).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "schema_version", "settings", "owner"}).
			AddRow(mockBaseID, mockWSID, 1, settings, ""))
	req := httptest.NewRequest(method, "/api/v1/"+mockBS+path, strings.NewReader(body))
	req.Header.Set("X-Api-Key", key)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	m.r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

const usersOn = `{"user_management":{"enabled":true}}`

func TestUserManagementNeedsTheKeyPermissionAndTheSwitch(t *testing.T) {
	routes := [][2]string{
		{"GET", "/users"}, {"GET", "/users/" + appUserID}, {"PUT", "/users/" + appUserID + "/roles"},
		{"POST", "/users/" + appUserID + "/block"}, {"POST", "/users/" + appUserID + "/unblock"},
	}
	for _, r := range routes {
		t.Run(r[0]+" "+r[1], func(t *testing.T) {
			// secretKey may change the schema, which doesn't let it manage users
			for _, key := range []string{publicKey, secretKey, "sk_live_noschema"} {
				code, body := accessAPI(t, &fakeAccess{AppUsers: &fakeUsers{}}).sendWith(usersOn, r[0], r[1], `{"roles":[]}`, key)
				assert.Equal(t, http.StatusForbidden, code, key)
				assert.Contains(t, body, `"forbidden"`)
			}
			for _, settings := range []string{"{}", `{"base_management":{"enabled":true}}`} {
				code, body := accessAPI(t, &fakeAccess{AppUsers: &fakeUsers{}}).sendWith(settings, r[0], r[1], `{"roles":[]}`, usersKey)
				assert.Equal(t, http.StatusForbidden, code)
				assert.Contains(t, body, `"feature_disabled"`)
				assert.Contains(t, body, "User management is off")
			}
			code, body := accessAPI(t, &fakeAccess{AppUsers: &fakeUsers{}}).sendWith(usersOn, r[0], r[1], `{"roles":[]}`, usersKey)
			assert.Equal(t, http.StatusOK, code, body)
		})
	}
}

// A role can let its users manage app users: with the public key and their own token
func TestSignedInUserWithTheRoleManagesUsers(t *testing.T) {
	const manager = "9f0c0a52-7d0e-4a5e-9b6e-0d1f3f1f9a99"
	user := "/users/" + appUserID
	for _, r := range []struct {
		method, path, body string
		status             int
		checked            []platform.UserChange
	}{
		{"GET", "/users", "", 200, nil},
		{"GET", user, "", 200, nil},
		{"POST", "/users", `{"email":"a@b.co","invite":true,"roles":["editor"]}`, 201, []platform.UserChange{{Roles: []string{"editor"}}}},
		{"POST", "/users", `{"email":"a@b.co","invite":true}`, 201, []platform.UserChange{{}}},
		{"PUT", user + "/roles", `{"roles":["editor"]}`, 200, []platform.UserChange{{UserID: appUserID, Roles: []string{"editor"}}}},
		{"POST", user + "/block", "", 200, []platform.UserChange{{UserID: appUserID, Block: true}}},
		{"POST", user + "/unblock", "", 200, []platform.UserChange{{UserID: appUserID, Block: true}}},
	} {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			users := &fakeUsers{manager: manager}
			code, body := accessAPI(t, &fakeAccess{AppUsers: users}).sendAs(usersOn, r.method, r.path, r.body, publicKey, "manager")
			assert.Equal(t, r.status, code, body)
			assert.Equal(t, r.checked, users.checked)

			for token, settings := range map[string]string{"other": usersOn, "manager": "{}"} {
				users = &fakeUsers{manager: manager}
				code, _ = accessAPI(t, &fakeAccess{AppUsers: users}).sendAs(settings, r.method, r.path, r.body, publicKey, token)
				assert.Equal(t, http.StatusForbidden, code, "%s with %s", token, settings)
			}
			// A key without the permission doesn't borrow the user's
			code, _ = accessAPI(t, &fakeAccess{AppUsers: users}).sendAs(usersOn, r.method, r.path, r.body, secretKey, "manager")
			assert.Equal(t, http.StatusForbidden, code)

			if r.checked != nil {
				users = &fakeUsers{manager: manager, refuse: platform.NewError(platform.CodeForbidden, "too much")}
				code, body = accessAPI(t, &fakeAccess{AppUsers: users}).sendAs(usersOn, r.method, r.path, r.body, publicKey, "manager")
				assert.Equal(t, http.StatusForbidden, code)
				assert.Contains(t, body, "too much")
				assert.Empty(t, users.created)
				assert.Nil(t, users.roles)
				assert.Nil(t, users.blocked)
			}
		})
	}
	t.Run("only invites", func(t *testing.T) {
		users := &fakeUsers{manager: manager}
		code, body := accessAPI(t, &fakeAccess{AppUsers: users}).sendAs(usersOn, "POST", "/users", `{"email":"a@b.co","password":"pw"}`, publicKey, "manager")
		assert.Equal(t, http.StatusForbidden, code, body)
		assert.Empty(t, users.created)
	})
	t.Run("a user without an ID is refused", func(t *testing.T) {
		code, _ := accessAPI(t, &fakeAccess{AppUsers: &fakeUsers{}}).sendAs(usersOn, "GET", "/users", "", publicKey, "manager")
		assert.Equal(t, http.StatusServiceUnavailable, code)
	})
}

type managerLogin struct{ platform.AppLogin }

func (managerLogin) Permissions(context.Context, platform.LoginClient, string) (platform.Permissions, error) {
	return platform.Permissions{ManageUsers: true, ManageBase: true}, nil
}

func TestPermissionsShowManagementOnlyWhileItIsOn(t *testing.T) {
	for settings, want := range map[string]string{
		usersOn: `"manage_users":true,"manage_base":false`, `{"base_management":{"enabled":true}}`: `"manage_users":false,"manage_base":true`,
		"{}": `"manage_users":false,"manage_base":false`,
	} {
		code, body := accessAPI(t, &fakeAccess{AppLogin: managerLogin{}}).sendAs(settings, "GET", "/auth/permissions", "", publicKey, "manager")
		assert.Equal(t, http.StatusOK, code, body)
		assert.Contains(t, body, want)
	}
}

func TestListAppUsersPages(t *testing.T) {
	users := &fakeUsers{more: true}
	code, body := accessAPI(t, &fakeAccess{AppUsers: users}).
		sendWith(usersOn, "GET", "/users?search=asha&status=blocked&limit=10&cursor=3", "", usersKey)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, platform.AppUserQuery{Search: "asha", Status: "blocked", Page: 3, Limit: 10}, users.query)
	assert.Contains(t, body, `"next_cursor":"4"`)

	for _, query := range []string{"status=nope", "limit=0", "limit=101", "cursor=x", "cursor=0"} {
		code, body := accessAPI(t, &fakeAccess{AppUsers: users}).sendWith(usersOn, "GET", "/users?"+query, "", usersKey)
		assert.Equal(t, http.StatusBadRequest, code, "%s: %s", query, body)
	}
}

func TestSetAppUserRolesNeedsTheList(t *testing.T) {
	path := "/users/" + appUserID + "/roles"
	for _, body := range []string{`{}`, `{"roles":null}`, `{"role":"editor"}`, `x`} {
		users := &fakeUsers{}
		code, _ := accessAPI(t, &fakeAccess{AppUsers: users}).sendWith(usersOn, "PUT", path, body, usersKey)
		assert.Equal(t, http.StatusBadRequest, code, body)
		assert.Nil(t, users.roles)
	}
	users := &fakeUsers{}
	code, _ := accessAPI(t, &fakeAccess{AppUsers: users}).sendWith(usersOn, "PUT", path, `{"roles":["editor"]}`, usersKey)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{"editor"}, users.roles)
}

func TestCreateAppUser(t *testing.T) {
	send := func(body, key string) (*fakeUsers, int, string) {
		users := &fakeUsers{}
		code, out := accessAPI(t, &fakeAccess{AppUsers: users}).sendWith(usersOn, "POST", "/users", body, key)
		return users, code, out
	}
	users, code, body := send(`{"email":"a@b.co","password":"pw","roles":["editor"]}`, usersKey)
	require.Equal(t, http.StatusCreated, code, body)
	assert.Equal(t, []string{"editor"}, users.created[0].Roles)
	assert.Contains(t, body, `"email_status":"queued"`)

	users, code, _ = send(`{"email":"a@b.co","invite":true}`, usersKey)
	require.Equal(t, http.StatusCreated, code)
	assert.Nil(t, users.created[0].Roles, "not sent: the default roles")

	for _, bad := range []string{`{"password":"pw"}`, `{"email":"a@b.co"}`, `{"email":"a@b.co","password":"pw","invite":true}`, `{"email":"a@b.co","password":"pw","role":"x"}`} {
		users, code, _ = send(bad, usersKey)
		assert.Equal(t, http.StatusBadRequest, code, bad)
		assert.Empty(t, users.created)
	}
	for _, key := range []string{publicKey, secretKey} {
		users, code, _ = send(`{"email":"a@b.co","password":"pw","roles":["editor"]}`, key)
		assert.Equal(t, http.StatusForbidden, code)
		assert.Empty(t, users.created)
	}
}

func TestSignupTakesNoRole(t *testing.T) {
	access := &fakeAccess{signUp: func(platform.SignupRequest) (json.RawMessage, error) {
		t.Error("signed up")
		return nil, nil
	}}
	code, _ := accessAPI(t, access).sendWith(usersOn, "POST", "/auth/signup", `{"email":"a@b.co","password":"pw","roles":["admin"]}`, publicKey)
	assert.Equal(t, http.StatusBadRequest, code)
}

func TestBlockWarnsAboutTheOtherBases(t *testing.T) {
	for action, blocked := range map[string]bool{"block": true, "unblock": false} {
		users := &fakeUsers{}
		code, body := accessAPI(t, &fakeAccess{AppUsers: users}).sendWith(usersOn, "POST", "/users/"+appUserID+"/"+action, "", usersKey)
		require.Equal(t, http.StatusOK, code, body)
		require.NotNil(t, users.blocked)
		assert.Equal(t, blocked, *users.blocked)
		assert.Contains(t, body, `"warning":"The account is shared by every base of the workspace`)
	}
	code, _ := accessAPI(t, &fakeAccess{AppUsers: &fakeUsers{}}).sendWith(usersOn, "POST", "/users/not-a-uuid/block", "", usersKey)
	assert.Equal(t, http.StatusNotFound, code)
}

func TestSpecListsUsersOnlyWhileTheSwitchIsOn(t *testing.T) {
	for settings, listed := range map[string]bool{"{}": false, usersOn: true} {
		m := accessAPI(t, &fakeAccess{})
		m.expectSchema()
		m.expectLinkTarget()
		code, body := m.sendWith(settings, "GET", "/openapi.json", "", "")
		require.Equal(t, http.StatusOK, code, body)
		var spec struct {
			Paths map[string]any          `json:"paths"`
			Tags  []struct{ Name string } `json:"tags"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &spec))
		tagged := false
		for _, tag := range spec.Tags {
			tagged = tagged || tag.Name == "User management"
		}
		assert.Equal(t, listed, tagged)
		for _, p := range []string{"/users", "/users/{user}", "/users/{user}/roles", "/users/{user}/block", "/users/{user}/unblock"} {
			_, ok := spec.Paths[p]
			assert.Equal(t, listed, ok, "%s with %s", p, settings)
		}
	}
}
