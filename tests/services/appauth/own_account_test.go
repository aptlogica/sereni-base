// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth_test

import (
	"context"
	"net/http"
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

// permAuth has grants per role, for GET /auth/permissions
type permAuth struct {
	*requestAuth
	byRole map[string][]string
}

func (f *permAuth) ListRoleGrants(_ context.Context, _, _, role string) ([]sereniauth.Grant, error) {
	var out []sereniauth.Grant
	for _, g := range f.byRole[role] {
		out = append(out, sereniauth.Grant{Name: g})
	}
	return out, nil
}

func TestEmailLinksGoToTheAskedAddressOnlyWhenSaved(t *testing.T) {
	const saved = `["https://app.example.com/cb","http://localhost:5173/cb"]`
	for asked, want := range map[string]string{
		"":                              "https://app.example.com/cb?token=tok",
		"http://localhost:5173/cb":      "http://localhost:5173/cb?token=tok",
		"http://localhost:5173/cb/":     "",
		"https://localhost:5173/cb":     "",
		"https://evil.example.com/cb":   "",
		"https://app.example.com/cb?x=": "",
	} {
		m, _, auth, mail, svc := requestSetup(t)
		auth.users = []sereniauth.User{{ID: "u1", Email: "a@b.co", Enabled: true}}
		expectLoginOn(m)
		expectLoginSettings(m, saved, "[]", true)
		expectWorkspaceSettings(m, "", true, 7, 7, 1)
		err := svc.ForgotPassword(context.Background(), from, "a@b.co", asked)
		if want == "" {
			assert.Equal(t, "redirect_not_allowed", codeOf(t, err), asked)
			assert.Empty(t, auth.issued, "no link was made")
			continue
		}
		require.NoError(t, err, asked)
		assert.Contains(t, (<-mail).Body, want)
	}
}

func TestSignupChecksTheAddressBeforeItCreatesTheUser(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	expectLoginOn(m)
	expectLoginSettings(m, `["https://app.example.com/cb"]`, "[]", true)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	_, err := svc.Signup(context.Background(), from,
		platform.SignupRequest{Email: "a@b.co", Password: "pw", RedirectURL: "https://other.example.com"})
	assert.Equal(t, "redirect_not_allowed", codeOf(t, err))
	assert.Empty(t, auth.calls)
}

func TestLoginErrorsAreInPlainWords(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	for code, want := range map[string]string{
		"invalid_credentials":       "Wrong email or password.",
		"password_policy_violation": "Password needs 8 characters.", // the login service names the rule
	} {
		auth.err = &sereniauth.APIError{Status: http.StatusBadRequest, Code: code, Message: "password needs 8 characters"}
		expectLoginOn(m)
		expectAppAccess(m, "every_app")
		_, err := svc.SignIn(context.Background(), from, "a@b.co", "pw")
		var e *platform.Error
		require.ErrorAs(t, err, &e)
		assert.Equal(t, code, string(e.Code))
		assert.Equal(t, want, e.Message)
	}
}

// What an app user sees of the rules: only its own roles, and only what they open
func TestPermissions(t *testing.T) {
	const orders, notes = "aaaaaaaa-0000-4000-8000-000000000001", "aaaaaaaa-0000-4000-8000-000000000002"
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	m.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	auth := &permAuth{requestAuth: &requestAuth{fakeAuth: fakeAuth{configured: true}}, byRole: map[string][]string{
		"anonymous":     {"orders:read", "notes:read.own"},
		"authenticated": {"notes:read.own", "notes:write.own"},
		"editor":        {"orders:write", "base:users", "base:manage"},
	}}
	svc := appauth.NewDeveloper(db, auth, mocks.NewMockBaseAPIService(gomock.NewController(t)), make(outbox, 1))
	lists := func() {
		expectTables(m, [3]string{orders, "Orders", "orders"}, [3]string{notes, "Notes", "notes"},
			[3]string{"aaaaaaaa-0000-4000-8000-000000000003", "Salaries", "salaries"})
		expectFolders(m)
	}

	expectLoginOn(m)
	lists()
	got, err := svc.Permissions(context.Background(), from, "")
	require.NoError(t, err)
	assert.Nil(t, got.UserID)
	assert.Empty(t, got.Roles)
	assert.False(t, got.ManageUsers)
	assert.False(t, got.ManageBase)
	require.Len(t, got.Tables, 1, "a visitor owns nothing, so own rows open nothing")
	assert.Equal(t, "Orders", got.Tables[0].Name)
	assert.Equal(t, "all", got.Tables[0].Read)
	assert.Equal(t, "none", got.Tables[0].Write)

	auth.grants = map[string][]string{jwt(bsID): {""}}
	auth.held = sereniauth.UserRoles{ApplicationRoles: map[string][]sereniauth.Role{bsID: {{Name: "editor"}, {Name: appauth.RoleAppAccess}}}}
	expectLoginOn(m)
	expectLoginOn(m)
	expectAppAccess(m, "every_app")
	expectLoginSettings(m, "[]", "[]", false)
	lists()
	got, err = svc.Permissions(context.Background(), from, jwt(bsID))
	require.NoError(t, err)
	require.NotNil(t, got.UserID)
	assert.Equal(t, "user-"+jwt(bsID), *got.UserID)
	assert.Equal(t, []string{"editor"}, got.Roles, "the app-access role is internal")
	assert.True(t, got.ManageUsers)
	assert.True(t, got.ManageBase)
	require.Len(t, got.Tables, 2)
	assert.Equal(t, [2]string{"none", "all"}, [2]string{got.Tables[0].Read, got.Tables[0].Write}, "visitors' rules are not for users here")
	assert.Equal(t, [2]string{"own", "own"}, [2]string{got.Tables[1].Read, got.Tables[1].Write})
}

func TestOwnAccountNeedsAValidToken(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.tokenErr = &sereniauth.APIError{Status: http.StatusUnauthorized, Code: "invalid_token"}
	name := "Asha"
	for _, call := range []func() error{
		func() error {
			_, err := svc.UpdateProfile(context.Background(), from, jwt(bsID), platform.ProfileUpdate{FirstName: &name})
			return err
		},
		func() error {
			_, err := svc.ChangePassword(context.Background(), from, jwt(bsID), "old", "new")
			return err
		},
	} {
		expectLoginOn(m)
		expectAppAccess(m, "every_app")
		assert.Equal(t, "invalid_token", codeOf(t, call()))
	}
	assert.Empty(t, auth.calls, "the login service was not asked to change anything")
}

func TestOriginAllowed(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	ask := func(saved, origin string) bool {
		m.ExpectQuery(baseSettingsQuery).WithArgs(baseID).WillReturnRows(
			sqlmock.NewRows([]string{"r", "o", "d", "a"}).AddRow("[]", saved, "[]", true))
		ok, err := svc.OriginAllowed(context.Background(), schema, baseID, origin)
		require.NoError(t, err)
		return ok
	}
	assert.True(t, ask("[]", "https://any.example"))
	assert.True(t, ask(`["https://App.example"]`, "https://app.example"))
	assert.False(t, ask(`["https://app.example"]`, "http://app.example"))
	assert.False(t, ask(`["https://app.example"]`, "https://app.example.evil.example"))
}

func TestRedirectAddressesNeedHTTPS(t *testing.T) {
	for address, ok := range map[string]bool{
		"https://a.io/cb": true, "http://localhost:5173/cb": true, "http://127.0.0.1/cb": true, "http://[::1]:3000/cb": true,
		"http://old.example/cb": true, // saved before the rule
		"http://a.io/cb":        false, "http://localhost.a.io/cb": false, "http://192.168.1.5/cb": false,
	} {
		m, _, _, _, svc := requestSetup(t)
		expectBase(m)
		expectLoginSettings(m, `["http://old.example/cb"]`, "[]", true)
		m.ExpectExec(q(`INSERT INTO "public".base_auth_settings`)).WillReturnResult(sqlmock.NewResult(0, 1))
		_, err := svc.UpdateBaseLoginSettings(context.Background(), schema, baseID, dto.UpdateBaseLoginSettings{RedirectURLs: []string{address}})
		if ok {
			assert.NoError(t, err, address)
		} else {
			assert.ErrorContains(t, err, "https://", address)
		}
	}
}

// An email opens an app the user has access to, unless the owner chose another
func TestEmailsOpenAnAppOfTheUser(t *testing.T) {
	for chosen, want := range map[string]string{"": "https://support.example/cb", baseID: "https://sales.example/cb", "base-9": "no_redirect_address"} {
		m, _, auth, mail, svc := requestSetup(t)
		auth.user = sereniauth.User{ID: "u1", Email: "a@b.co"}
		auth.held = accessRoles("bs_2") // Support, the second app of the workspace
		addresses := func() {
			expectWorkspaceApps(m)
			expectAppAccess(m, "chosen")
			expectLoginSettings(m, `["https://sales.example/cb"]`, "[]", true)
			m.ExpectQuery(baseSettingsQuery).WithArgs("base-2").WillReturnRows(
				sqlmock.NewRows([]string{"r", "o", "d", "a"}).AddRow(`["https://support.example/cb"]`, "[]", "[]", true))
		}
		expectRealm(m, "on")
		addresses()
		links, err := svc.EmailLinks(context.Background(), schema, wsID, "", "u1")
		require.NoError(t, err)
		assert.Equal(t, []dto.EmailLinkApp{
			{BaseID: "base-2", Title: "Support", URL: "https://support.example/cb", Access: true},
			{BaseID: baseID, Title: "Sales", URL: "https://sales.example/cb"},
		}, links)

		expectRealm(m, "on")
		addresses()
		expectWorkspaceSettings(m, "", true, 7, 7, 1)
		expectUserApps(m)
		_, err = svc.UserAction(context.Background(), schema, wsID, "", "u1", "password-reset", chosen)
		if want == "no_redirect_address" {
			assert.Equal(t, want, refusalOf(t, err).Code)
			assert.Empty(t, auth.issued)
			continue
		}
		require.NoError(t, err)
		assert.Contains(t, receive(t, mail).Body, want)
	}
}
