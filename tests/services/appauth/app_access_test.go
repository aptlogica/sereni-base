package appauth_test

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- Helpers: what App access reads ----

func expectAppAccess(m sqlmock.Sqlmock, value string) {
	m.ExpectQuery(q(`SELECT app_access FROM "public".workspace_auth_settings`)).WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"a"}).AddRow(value))
}

func expectAccessState(m sqlmock.Sqlmock, value string) {
	m.ExpectQuery(q(`SELECT app_access, access_job_state`)).WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"a", "s", "t", "u", "e", "at"}).AddRow(value, nil, nil, 0, nil, nil))
}

// expectWorkspaceApps lists the workspace's apps that are on: base-1 (bsID) and base-2 (bs_2)
func expectWorkspaceApps(m sqlmock.Sqlmock) {
	m.ExpectQuery(q(`FROM "public".base_auth_app a JOIN "public".bases b`)).WithArgs(wsID).WillReturnRows(
		sqlmock.NewRows([]string{"b", "t", "c"}).AddRow(baseID, "Sales", bsID).AddRow("base-2", "Support", "bs_2"))
}

// expectUserApps is what a user's detail reads besides sereni-auth: the apps and the setting
func expectUserApps(m sqlmock.Sqlmock) {
	expectWorkspaceApps(m)
	expectAccessState(m, "chosen")
}

// jwt is a token whose payload names the app it was issued for (azp); the signature is not checked here
func jwt(azp string) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"azp":"` + azp + `"}`))
	return "eyJhbGciOiJSUzI1NiJ9." + payload + ".sig"
}

func accessRoles(clients ...string) sereniauth.UserRoles {
	held := sereniauth.UserRoles{ApplicationRoles: map[string][]sereniauth.Role{}}
	for _, c := range clients {
		held.ApplicationRoles[c] = append(held.ApplicationRoles[c], sereniauth.Role{Name: appauth.RoleAppAccess})
	}
	return held
}

// ---- Every check names the app and carries the access check ----

func TestAuthorizeSendsRequiredRolesFromTheSetting(t *testing.T) {
	for setting, want := range map[string][]string{"every_app": nil, "chosen": {"app-access"}} {
		t.Run(setting, func(t *testing.T) {
			m, _, auth, _, svc := requestSetup(t)
			auth.grants = map[string][]string{"jwt": {"orders:read"}}
			expectLoginOn(m)
			expectAppAccess(m, setting)
			_, err := svc.Authorize(context.Background(), schema, baseID, "jwt", "GET", "/tables/orders/records")
			require.NoError(t, err)
			require.Len(t, auth.verifies, 1)
			assert.Equal(t, bsID, auth.verifies[0].Application, "every check names the base's app")
			assert.Equal(t, want, auth.verifies[0].RequiredRoles)
		})
	}
}

func TestAnonymousIsNeverAskedForAccess(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.grants = map[string][]string{"": {"orders:read"}}
	expectLoginOn(m)
	expectAppAccess(m, "chosen")
	_, err := svc.Authorize(context.Background(), schema, baseID, "", "GET", "/tables/orders/records")
	require.NoError(t, err)
	require.Len(t, auth.verifies, 1)
	assert.Equal(t, "anonymous", auth.verifies[0].AsRole)
	assert.Empty(t, auth.verifies[0].RequiredRoles, "a visitor has no roles to hold")
}

// A user without access gets 403 even where Anonymous rules would allow the call
func TestNoAccessIsFinalEvenWithAnonymousRules(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.grants = map[string][]string{"": {"orders:read"}, "jwt": {"orders:read"}}
	auth.noAccess = map[string]bool{"jwt": true}
	expectLoginOn(m)
	expectAppAccess(m, "chosen")
	expectLoginSettings(m, "[]", "[]", true)
	_, err := svc.Authorize(context.Background(), schema, baseID, "jwt", "GET", "/tables/orders/records")
	assert.Equal(t, "app_access_required", codeOf(t, err))
	assert.Len(t, auth.verifies, 1, "Anonymous is not tried")

	_, err = svc.AuthorizeFile(context.Background(), schema, baseID, "jwt", "GET", "/storage/avatars/a.png")
	require.Error(t, err)
}

// ---- Sign-in ----

func TestSignInWithoutAccessEndsTheSession(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.answer = `{"access_token":"at","refresh_token":"rt"}`
	auth.noAccess = map[string]bool{"at": true}
	expectLoginOn(m)
	expectAppAccess(m, "chosen")
	_, err := svc.SignIn(context.Background(), from, "a@b.co", "pw")
	assert.Equal(t, "app_access_required", codeOf(t, err))
	require.Len(t, auth.calls, 2)
	assert.Equal(t, "/auth/logout", auth.calls[1].Path, "the new session is ended")
	assert.Equal(t, map[string]string{"refresh_token": "rt"}, auth.calls[1].Body)

	// With access the answer is handed out as is
	auth.calls, auth.noAccess = nil, nil
	expectLoginOn(m)
	expectAppAccess(m, "chosen")
	out, err := svc.SignIn(context.Background(), from, "a@b.co", "pw")
	require.NoError(t, err)
	assert.JSONEq(t, auth.answer, string(out))
	assert.Len(t, auth.calls, 1)
}

func TestTokensOfAnotherAppAreRefused(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.answer = `{}`

	for _, token := range []string{jwt("bs_other00000"), "not-a-jwt"} {
		expectLoginOn(m)
		_, err := svc.Refresh(context.Background(), from, token)
		assert.Equal(t, "unauthorized", codeOf(t, err))
		expectLoginOn(m)
		assert.Equal(t, "unauthorized", codeOf(t, svc.SignOut(context.Background(), from, token)))
		expectLoginOn(m)
		_, err = svc.UserInfo(context.Background(), from, token)
		assert.Equal(t, "unauthorized", codeOf(t, err))
	}
	assert.Empty(t, auth.calls, "nothing reaches sereni-auth")

	expectLoginOn(m)
	_, err := svc.Refresh(context.Background(), from, jwt(bsID))
	require.NoError(t, err)
	require.Len(t, auth.calls, 1)
	assert.Equal(t, "/auth/refresh", auth.calls[0].Path)
}

func TestSignupGivesAccessToThatAppOnly(t *testing.T) {
	m, _, auth, mail, svc := requestSetup(t)
	auth.answer = `{"id":"u1","email":"asha@example.com","pending_activation":true}`
	expectLoginOn(m)
	expectLoginSettings(m, `["https://app.example.com/cb"]`, "[]", true)
	expectLoginSettings(m, `["https://app.example.com/cb"]`, "[]", true)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	_, err := svc.Signup(context.Background(), from, platform.SignupRequest{Email: "asha@example.com", Password: "pw"})
	require.NoError(t, err)
	assert.Equal(t, []string{bsID + " app-access"}, auth.given)
	<-mail
}

// ---- The access role stays out of roles and rules ----

func TestAccessRoleIsReservedAndHidden(t *testing.T) {
	auth := newGridAuth(map[string][]string{"anonymous": {}, "authenticated": {}, "app-access": {}, "editor": {}})
	m, dev := developer(t, auth)
	expectOn(m)
	expectGrid(m, ordersSynced)
	got, err := dev.GetRules(context.Background(), schema, baseID)
	require.NoError(t, err)
	for _, r := range got.Roles {
		assert.NotEqual(t, "app-access", r.Name)
	}
	assert.NotContains(t, got.Cells, "app-access")

	for _, name := range []string{"app-access", "App-Access"} {
		_, err = dev.CreateRole(context.Background(), schema, baseID, dto.CreateAppRoleRequest{Name: name})
		assert.Equal(t, "reserved_role_name", refusal(t, err).Code)
	}
	_, err = dev.DeleteRole(context.Background(), schema, baseID, "app-access")
	assert.Equal(t, "builtin_role", refusal(t, err).Code)
	_, err = dev.SetUserRoles(context.Background(), schema, wsID, baseID, "u1", []string{"app-access"})
	assert.Equal(t, "builtin_role", refusal(t, err).Code)
}

// ---- A user's apps ----

func TestUserDetailListsTheirApps(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", Enabled: true}
	auth.held = accessRoles(bsID)
	auth.held.ApplicationRoles[bsID] = append(auth.held.ApplicationRoles[bsID], sereniauth.Role{Name: "editor"})
	expectUsersScope(m)
	out, err := svc.GetUser(context.Background(), schema, wsID, baseID, "u1")
	require.NoError(t, err)
	assert.Equal(t, []string{"editor"}, out.Roles, "app-access is not a role")
	require.NotNil(t, out.HasAccess)
	assert.True(t, *out.HasAccess)
	assert.Equal(t, []dto.AppUserApp{
		{BaseID: baseID, Title: "Sales", Access: true, Roles: []string{"editor"}},
		{BaseID: "base-2", Title: "Support", Roles: []string{}},
	}, out.Apps, "each app with the user's access and roles there")
	assert.Equal(t, "chosen", out.AppAccess)
}

func TestSetUserAppsGivesAndTakes(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", Enabled: true}
	auth.held = accessRoles(bsID)
	expectRealm(m, "on")
	expectWorkspaceApps(m)
	expectUserApps(m)
	_, err := svc.SetUserApps(context.Background(), schema, wsID, "u1", []string{"base-2"})
	require.NoError(t, err)
	assert.Equal(t, []string{"bs_2 app-access"}, auth.given)
	assert.Equal(t, []string{bsID + " app-access"}, auth.taken)

	expectRealm(m, "on")
	expectWorkspaceApps(m)
	_, err = svc.SetUserApps(context.Background(), schema, wsID, "u1", []string{"base-9"})
	assert.Equal(t, "app_not_found", refusalOf(t, err).Code)
}

func TestCreatedUserGetsAccessToTheBase(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co", Enabled: true}
	expectUsersScope(m)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	expectTemplate(m, "welcome", "Hi", "Hi")
	_, err := svc.CreateUser(context.Background(), schema, wsID, dto.CreateAppUserRequest{Email: "a@b.co", Password: "pw-1234567", BaseID: baseID})
	require.NoError(t, err)
	assert.Equal(t, []string{bsID + " app-access"}, auth.given)
}

// ---- The setting ----

func TestAppAccessValues(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	for value, code := range map[string]string{"anyone": "invalid_app_access"} {
		v := value
		expectRealm(m, "on")
		_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID, dto.UpdateWorkspaceLoginSettings{AppAccess: &v})
		assert.Equal(t, code, refusalOf(t, err).Code, value)
	}
}

func TestStricterAppAccessSwitchesAtOnceWithoutTheJob(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	chosen := appauth.AppAccessChosen
	expectRealm(m, "on")
	expectLoginRead(m)
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings (workspace_id, app_access)`)).WithArgs(wsID, "chosen").WillReturnResult(ok())
	expectLoginRead(m)
	_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID, dto.UpdateWorkspaceLoginSettings{AppAccess: &chosen})
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestGiveCurrentUsersAccessThenSwitch(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.users = []sereniauth.User{{ID: "u1"}, {ID: "u2"}}
	auth.held = accessRoles(bsID) // each has access to Sales only
	chosen := appauth.AppAccessChosen
	expectRealm(m, "on")
	expectLoginRead(m)
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_settings SET access_job_state`)).
		WithArgs(wsID, "running", "chosen", 0, "").WillReturnResult(ok())
	expectLoginRead(m)
	// The job
	switched := make(chan struct{})
	expectRealm(m, "on")
	expectWorkspaceApps(m)
	m.ExpectExec(q(`UPDATE "public".workspace_auth_settings SET access_job_state`)).
		WithArgs(wsID, "running", "chosen", 2, "").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings (workspace_id, app_access)`)).WithArgs(wsID, "chosen").WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_settings SET access_job_state`)).
		WithArgs(wsID, "done", "chosen", 2, "").WillReturnResult(ok())

	_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID,
		dto.UpdateWorkspaceLoginSettings{AppAccess: &chosen, GiveCurrentUsersAccess: true})
	require.NoError(t, err)
	go func() {
		for m.ExpectationsWereMet() != nil {
			time.Sleep(10 * time.Millisecond)
		}
		close(switched)
	}()
	select {
	case <-switched:
	case <-time.After(3 * time.Second):
		t.Fatalf("job did not finish: %v", m.ExpectationsWereMet())
	}
	assert.ElementsMatch(t, []string{"bs_2 app-access", "bs_2 app-access"}, auth.given, "only the app each lacked")
}

func TestAppAccessImpact(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.users = []sereniauth.User{{ID: "u1"}, {ID: "u2"}}
	auth.held = accessRoles(bsID)
	expectRealm(m, "on")
	expectWorkspaceApps(m)
	out, err := svc.AppAccessImpact(context.Background(), schema, wsID, "chosen")
	require.NoError(t, err)
	assert.Equal(t, 2, out.Users)
	assert.Equal(t, 0, out.Apps[0].Lose)
	assert.Equal(t, 2, out.Apps[1].Lose)
	assert.Equal(t, 2, out.LoseSome)
	assert.Equal(t, 0, out.LoseAll)
	assert.False(t, out.Partial)
}

// ---- Test as user ----

func TestTestAsUserWithoutAccess(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.user = sereniauth.User{ID: "u1", Email: "a@b.co"}
	auth.noAccess = map[string]bool{"u1": true}
	auth.grants = map[string][]string{"": {"orders_1765000000_ab12:read"}}
	expectLoginOn(m)
	expectTables(m, orders)
	expectAppAccess(m, "chosen")
	out, err := svc.TestAccess(context.Background(), schema, baseID, dto.AccessTestRequest{UserID: "u1", TableID: "t1", Action: "read"})
	require.NoError(t, err)
	assert.False(t, out.Allowed)
	assert.True(t, out.NoAppAccess)
	assert.False(t, out.ViaAnonymous, "Anonymous rules don't apply to a user without access")
	require.Len(t, auth.verifies, 1)
	assert.Equal(t, []string{"app-access"}, auth.verifies[0].RequiredRoles)
}

// ---- One caller of verify-token ----

// Every verify-token call must go through the checker, which names the app and adds the access check. A
// direct call elsewhere would skip both.
func TestVerifyTokenHasOneCaller(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "internal", "services", "appauth")
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	call := regexp.MustCompile(`\.auth\.(Verify|VerifyUserToken)\(`)
	var callers []string
	for _, f := range files {
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		if call.Match(src) {
			callers = append(callers, filepath.Base(f))
		}
	}
	assert.Equal(t, []string{"app_access.go"}, callers)
}
