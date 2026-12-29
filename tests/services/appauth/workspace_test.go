package appauth_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- A login service with roles per app ----

// wsAuth keeps each app's roles, each role's grants and each user's roles per app, and records changes as
// "client name" strings
type wsAuth struct {
	appauth.AuthClient
	roles    map[string][]sereniauth.Role   // client → roles, in order
	grants   map[string]map[string][]string // client → role → grant names
	held     map[string][]sereniauth.Role   // client → the user's roles
	failOn   map[string]error               // client → error of every role change there
	created  []string                       // "client role" created
	renamed  []string                       // "client old→new"
	deleted  []string                       // "client role"
	assigned []string                       // "client role" given to a user
	removed  []string                       // "client role" taken from a user
	newUser  sereniauth.CreateUserRequest
}

func newWSAuth() *wsAuth {
	return &wsAuth{
		roles: map[string][]sereniauth.Role{}, grants: map[string]map[string][]string{},
		held: map[string][]sereniauth.Role{}, failOn: map[string]error{},
	}
}

func (f *wsAuth) Configured() bool { return true }

func (f *wsAuth) ListApplicationRoles(_ context.Context, _, clientID string) ([]sereniauth.Role, error) {
	return append([]sereniauth.Role(nil), f.roles[clientID]...), nil
}

func (f *wsAuth) CreateApplicationRole(_ context.Context, _, clientID, name, description string) error {
	if err := f.failOn[clientID]; err != nil {
		return err
	}
	for _, r := range f.roles[clientID] {
		if r.Name == name {
			return &sereniauth.APIError{Status: http.StatusConflict, Code: sereniauth.CodeRoleExists}
		}
	}
	f.roles[clientID] = append(f.roles[clientID], sereniauth.Role{Name: name, Description: description})
	f.created = append(f.created, clientID+" "+name)
	return nil
}

func (f *wsAuth) UpdateApplicationRole(_ context.Context, _, clientID, name, newName, description string) (sereniauth.Role, error) {
	if err := f.failOn[clientID]; err != nil {
		return sereniauth.Role{}, err
	}
	for i, r := range f.roles[clientID] {
		if r.Name == name {
			f.roles[clientID][i] = sereniauth.Role{Name: newName, Description: description}
			f.renamed = append(f.renamed, clientID+" "+name+"→"+newName)
			return f.roles[clientID][i], nil
		}
	}
	return sereniauth.Role{}, &sereniauth.APIError{Status: http.StatusNotFound, Code: sereniauth.CodeRoleNotFound}
}

func (f *wsAuth) DeleteApplicationRole(_ context.Context, _, clientID, name string) error {
	if err := f.failOn[clientID]; err != nil {
		return err
	}
	f.deleted = append(f.deleted, clientID+" "+name)
	return nil
}

func (f *wsAuth) ListRoleGrants(_ context.Context, _, clientID, role string) ([]sereniauth.Grant, error) {
	var out []sereniauth.Grant
	for _, g := range f.grants[clientID][role] {
		out = append(out, sereniauth.Grant{Name: g})
	}
	return out, nil
}

func (f *wsAuth) GetUserRoles(context.Context, string, string) (sereniauth.UserRoles, error) {
	return sereniauth.UserRoles{ApplicationRoles: f.held}, nil
}

func (f *wsAuth) AssignApplicationRoles(_ context.Context, _, _, clientID string, roles []string) error {
	for _, r := range roles {
		f.assigned = append(f.assigned, clientID+" "+r)
	}
	return nil
}

func (f *wsAuth) UnassignApplicationRole(_ context.Context, _, _, clientID, role string) error {
	f.removed = append(f.removed, clientID+" "+role)
	return nil
}

func (f *wsAuth) GetUser(_ context.Context, _, id string) (sereniauth.User, error) {
	return sereniauth.User{ID: id, Email: "a@b.co", Enabled: true, EmailVerified: true}, nil
}

func (f *wsAuth) SetEmailVerified(_ context.Context, _, id string, verified bool) (sereniauth.User, error) {
	return sereniauth.User{ID: id, Enabled: true, EmailVerified: verified}, nil
}

func (f *wsAuth) CreateUser(_ context.Context, _ string, req sereniauth.CreateUserRequest) (sereniauth.CreatedUser, error) {
	f.newUser = req
	return sereniauth.CreatedUser{User: sereniauth.User{ID: "new", Email: req.Email, Enabled: true}}, nil
}

func (f *wsAuth) ListSessions(context.Context, string, string) ([]sereniauth.Session, error) {
	return nil, nil
}

// ---- What the workspace's roles read ----

func expectRolesImported(m sqlmock.Sqlmock, done bool) {
	rows := sqlmock.NewRows([]string{"d"})
	if done {
		rows.AddRow(true)
	}
	m.ExpectQuery(q(`SELECT roles_imported FROM "public".workspace_auth_settings`)).WithArgs(wsID).WillReturnRows(rows)
}

func expectWorkspaceRoles(m sqlmock.Sqlmock, names ...string) {
	rows := sqlmock.NewRows([]string{"n", "d"})
	for _, n := range names {
		rows.AddRow(n, "")
	}
	m.ExpectQuery(q(`SELECT name, COALESCE(description, '') FROM "public".workspace_app_role`)).WithArgs(wsID).WillReturnRows(rows)
}

// expectShared reads the settings moved from each base; roles nil: not saved for the workspace
func expectShared(m sqlmock.Sqlmock, roles *string) {
	rows := sqlmock.NewRows([]string{"o", "d", "a"})
	if roles != nil {
		rows.AddRow("[]", *roles, true)
	} else {
		rows.AddRow(nil, nil, nil)
	}
	m.ExpectQuery(q(`SELECT allowed_origins::text, default_roles::text, anonymous_for_signed_in FROM "public".workspace_auth_settings`)).
		WithArgs(wsID).WillReturnRows(rows)
}

// expectRolesList is what the answer of a roles call reads
func expectRolesList(m sqlmock.Sqlmock, defaults *string, names ...string) {
	expectWorkspaceRoles(m, names...)
	expectWorkspaceApps(m)
	expectShared(m, defaults)
}

func names(roles []dto.WorkspaceRole) []string {
	out := []string{}
	for _, r := range roles {
		out = append(out, r.Name)
	}
	return out
}

// ---- Roles once per workspace ----

func TestWorkspaceRolesAreCopiedFromTheBasesOnce(t *testing.T) {
	auth := newWSAuth()
	auth.roles[bsID] = []sereniauth.Role{{Name: "anonymous"}, {Name: "authenticated"}, {Name: "app-access"}, {Name: "editor", Description: "Edits"}}
	auth.roles["bs_2"] = []sereniauth.Role{{Name: "Editor", Description: "Other"}, {Name: "viewer", Description: "Views"}}
	m, dev := developer(t, auth)

	expectRealm(m, "on")
	expectRolesImported(m, false)
	expectWorkspaceApps(m) // oldest base first: Sales
	m.ExpectExec(q(`INSERT INTO "public".workspace_app_role`)).WithArgs(wsID, "editor", "Edits").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_app_role`)).WithArgs(wsID, "viewer", "Views").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings (workspace_id, app_access, roles_imported)`)).WithArgs(wsID).WillReturnResult(ok())
	// every app gets the roles it lacks
	expectWorkspaceRoles(m, "editor", "viewer")
	expectWorkspaceApps(m)
	expectRolesList(m, nil, "editor", "viewer")

	got, err := dev.ListWorkspaceRoles(context.Background(), schema, wsID)
	require.NoError(t, err)
	assert.Equal(t, []string{"editor", "viewer"}, names(got.Roles), "one list by name: Editor is editor, the oldest base's wins")
	assert.ElementsMatch(t, []string{bsID + " viewer", "bs_2 editor"}, auth.created, "each app gets the roles it lacks, without rules")
	for _, r := range got.Roles {
		assert.Empty(t, r.Missing, r.Name)
	}
	require.NoError(t, m.ExpectationsWereMet())
}

func TestCreateWorkspaceRoleRunsInEveryApp(t *testing.T) {
	auth := newWSAuth()
	auth.failOn["bs_2"] = sereniauth.ErrUnavailable
	m, dev := developer(t, auth)

	expectRealm(m, "on")
	expectRolesImported(m, true)
	expectWorkspaceRoles(m, "editor")
	expectAppAccess(m, "chosen")
	expectWorkspaceApps(m)
	m.ExpectExec(q(`INSERT INTO "public".workspace_app_role`)).WithArgs(wsID, "nurse", "Ward staff").WillReturnResult(ok())
	expectRolesList(m, nil, "editor", "nurse")

	got, err := dev.CreateWorkspaceRole(context.Background(), schema, wsID, dto.CreateAppRoleRequest{Name: " nurse ", Description: "Ward staff"})
	require.NoError(t, err)
	assert.Equal(t, []string{bsID + " nurse"}, auth.created)
	require.Len(t, got.Roles, 2)
	assert.Equal(t, []dto.RoleBase{{BaseID: "base-2", Title: "Support"}}, got.Roles[1].Missing, "an app that failed shows the role as missing")
	require.NoError(t, m.ExpectationsWereMet())
}

func TestCreateWorkspaceRoleRefusals(t *testing.T) {
	t.Run("same name in another case", func(t *testing.T) {
		m, dev := developer(t, newWSAuth())
		expectRealm(m, "on")
		expectRolesImported(m, true)
		expectWorkspaceRoles(m, "Editor")
		_, err := dev.CreateWorkspaceRole(context.Background(), schema, wsID, dto.CreateAppRoleRequest{Name: "editor"})
		assert.Equal(t, "role_exists", refusalOf(t, err).Code)
	})
	t.Run("the first app fails: nothing is saved", func(t *testing.T) {
		auth := newWSAuth()
		auth.failOn[bsID] = sereniauth.ErrUnavailable
		m, dev := developer(t, auth)
		expectRealm(m, "on")
		expectRolesImported(m, true)
		expectWorkspaceRoles(m)
		expectAppAccess(m, "every_app")
		expectWorkspaceApps(m)
		_, err := dev.CreateWorkspaceRole(context.Background(), schema, wsID, dto.CreateAppRoleRequest{Name: "nurse"})
		require.Error(t, err)
		require.NoError(t, m.ExpectationsWereMet(), "no role row is written")
	})
	t.Run("too many for only apps with a role", func(t *testing.T) {
		m, dev := developer(t, newWSAuth())
		expectRealm(m, "on")
		expectRolesImported(m, true)
		many := make([]string, 19) // app-access and 19 roles fill required_roles
		for i := range many {
			many[i] = fmt.Sprintf("role%02d", i)
		}
		expectWorkspaceRoles(m, many...)
		expectAppAccess(m, "with_role")
		_, err := dev.CreateWorkspaceRole(context.Background(), schema, wsID, dto.CreateAppRoleRequest{Name: "nurse"})
		assert.Equal(t, "too_many_roles", refusalOf(t, err).Code)
	})
	t.Run("built-in name", func(t *testing.T) {
		_, dev := developer(t, newWSAuth())
		_, err := dev.CreateWorkspaceRole(context.Background(), schema, wsID, dto.CreateAppRoleRequest{Name: "app-access"})
		assert.Equal(t, "reserved_role_name", refusalOf(t, err).Code)
	})
}

func TestRenameWorkspaceRoleRenamesDefaultsToo(t *testing.T) {
	auth := newWSAuth()
	auth.roles[bsID] = []sereniauth.Role{{Name: "editor"}}
	m, dev := developer(t, auth)
	saved := `["editor"]`

	expectRealm(m, "on")
	expectRolesImported(m, true)
	m.ExpectQuery(q(`FROM "public".workspace_app_role`)).WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"n", "d"}).AddRow("editor", "Edits"))
	expectWorkspaceApps(m)
	m.ExpectExec(q(`UPDATE "public".workspace_app_role`)).WithArgs(wsID, "editor", "writer", "Edits").WillReturnResult(ok())
	// default roles: the workspace's, then each base's own
	expectShared(m, &saved)
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings (workspace_id, app_access, allowed_origins`)).
		WithArgs(wsID, "[]", `["writer"]`, true).WillReturnResult(ok())
	m.ExpectQuery(q(`SELECT redirect_urls::text`)).WithArgs(baseID).
		WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}).AddRow("[]", "[]", `["editor"]`, true))
	m.ExpectExec(q(`INSERT INTO "public".base_auth_settings`)).WithArgs(baseID, "[]", "[]", `["writer"]`, true).WillReturnResult(ok())
	m.ExpectQuery(q(`SELECT redirect_urls::text`)).WithArgs("base-2").WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}))
	renamedDefaults := `["writer"]`
	expectRolesList(m, &renamedDefaults, "writer")

	got, err := dev.UpdateWorkspaceRole(context.Background(), schema, wsID, "editor", dto.UpdateAppRoleRequest{Name: "writer"})
	require.NoError(t, err)
	assert.Equal(t, []string{bsID + " editor→writer"}, auth.renamed)
	assert.Equal(t, []string{"bs_2 writer"}, auth.created, "an app that never had the role gets it under the new name")
	require.Len(t, got.Roles, 1)
	assert.True(t, got.Roles[0].Default)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestDeleteWorkspaceRoleRunsInEveryApp(t *testing.T) {
	auth := newWSAuth()
	m, dev := developer(t, auth)
	expectRealm(m, "on")
	expectRolesImported(m, true)
	expectWorkspaceRoles(m, "editor")
	expectWorkspaceApps(m)
	m.ExpectExec(q(`DELETE FROM "public".workspace_app_role`)).WithArgs(wsID, "editor").WillReturnResult(ok())
	expectShared(m, nil)
	m.ExpectQuery(q(`SELECT redirect_urls::text`)).WithArgs(baseID).WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}))
	m.ExpectQuery(q(`SELECT redirect_urls::text`)).WithArgs("base-2").WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}))
	expectRolesList(m, nil)

	_, err := dev.DeleteWorkspaceRole(context.Background(), schema, wsID, "editor")
	require.NoError(t, err)
	assert.Equal(t, []string{bsID + " editor", "bs_2 editor"}, auth.deleted)
	require.NoError(t, m.ExpectationsWereMet())

	_, err = dev.DeleteWorkspaceRole(context.Background(), schema, wsID, "authenticated")
	assert.Equal(t, "builtin_role", refusalOf(t, err).Code)
}

// ---- App access "only apps where the user has a role" ----

func TestWithRoleSendsTheWorkspaceRoles(t *testing.T) {
	m, _, auth, _, svc := requestSetup(t)
	auth.grants = map[string][]string{"jwt": {"orders:read"}}
	expectLoginOn(m)
	expectAppAccess(m, "with_role")
	expectWorkspaceRoles(m, "editor", "viewer")
	_, err := svc.Authorize(context.Background(), schema, baseID, "jwt", "GET", "/tables/orders/records")
	require.NoError(t, err)
	require.Len(t, auth.verifies, 1)
	assert.Equal(t, []string{"app-access", "editor", "viewer"}, auth.verifies[0].RequiredRoles,
		"any role of the workspace held in the app lets the user in")
}

func TestWithRoleNeedsFewEnoughRoles(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	withRole := appauth.AppAccessWithRole
	expectRealm(m, "on")
	expectLoginRead(m)
	expectRolesImported(m, true)
	many := make([]string, 20)
	for i := range many {
		many[i] = fmt.Sprintf("role%02d", i)
	}
	expectWorkspaceRoles(m, many...)
	_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID, dto.UpdateWorkspaceLoginSettings{AppAccess: &withRole})
	assert.Equal(t, "too_many_roles", refusalOf(t, err).Code)
}

// ---- Settings moved from each base ----

func TestSaveSharedSettingsForTheWorkspace(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	origins := []string{"https://app.example.com/"}
	roles := []string{"editor"}
	expectRealm(m, "on")
	expectLoginRead(m)
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings (workspace_id, require_email_verification`)).
		WithArgs(wsID, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(ok())
	expectRealm(m, "on")
	expectRolesImported(m, true)
	expectWorkspaceRoles(m, "editor")
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings (workspace_id, app_access, allowed_origins`)).
		WithArgs(wsID, `["https://app.example.com"]`, `["editor"]`, true).WillReturnResult(ok())
	expectLoginRead(m)
	_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID,
		dto.UpdateWorkspaceLoginSettings{AllowedOrigins: &origins, DefaultRoles: &roles})
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet(), "the three are saved together; Anonymous keeps the value shown")
}

func TestSharedDefaultRolesMustBeWorkspaceRoles(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	roles := []string{"boss"}
	expectRealm(m, "on")
	expectLoginRead(m)
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings (workspace_id, require_email_verification`)).WillReturnResult(ok())
	expectRealm(m, "on")
	expectRolesImported(m, true)
	expectWorkspaceRoles(m, "editor")
	_, err := svc.UpdateWorkspaceLoginSettings(context.Background(), schema, wsID, dto.UpdateWorkspaceLoginSettings{DefaultRoles: &roles})
	assert.Equal(t, "role_not_found", refusalOf(t, err).Code)
}

func TestBaseKeepsSharedSettingsOnlyUntilTheWorkspaceSavesThem(t *testing.T) {
	m, dev := developer(t, newWSAuth())
	saved := `[]`
	expectBase(m)
	expectShared(m, &saved)
	_, err := dev.UpdateBaseLoginSettings(context.Background(), schema, baseID, dto.UpdateBaseLoginSettings{AllowedOrigins: []string{"https://a.io"}})
	assert.Equal(t, "set_for_workspace", refusalOf(t, err).Code)

	// Redirect addresses stay per base
	expectBase(m)
	m.ExpectQuery(q(`SELECT redirect_urls::text`)).WithArgs(baseID).WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}))
	m.ExpectExec(q(`INSERT INTO "public".base_auth_settings`)).WillReturnResult(ok())
	got, err := dev.UpdateBaseLoginSettings(context.Background(), schema, baseID, dto.UpdateBaseLoginSettings{RedirectURLs: []string{"https://a.io/cb"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"https://a.io/cb"}, got.RedirectURLs)
	require.NoError(t, m.ExpectationsWereMet())
}

// ---- Status ----

func TestWorkspaceStatusListsTheBases(t *testing.T) {
	m, dev := developer(t, newWSAuth())
	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	expectRealm(m, "on")
	m.ExpectQuery(q(`LEFT JOIN "public".base_api api`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"id", "t", "api", "app"}).
		AddRow(baseID, "Sales", true, "on").AddRow("base-2", "Support", false, "on").AddRow("base-3", "Pharmacy", false, "off"))

	got, err := dev.WorkspaceStatus(context.Background(), schema, wsID)
	require.NoError(t, err)
	assert.Equal(t, "on", got.State)
	assert.Equal(t, "Acme", got.WorkspaceTitle)
	assert.Equal(t, []dto.WorkspaceBase{
		{BaseID: baseID, Title: "Sales", APIOn: true, AppLogin: "on"},
		{BaseID: "base-2", Title: "Support", APIOn: false, AppLogin: "off"},
		{BaseID: "base-3", Title: "Pharmacy", APIOn: false, AppLogin: "off"},
	}, got.Bases, "app login is off while the base API is off")
	require.NoError(t, m.ExpectationsWereMet())
}

// ---- Users across apps ----

func expectDetail(m sqlmock.Sqlmock) {
	expectWorkspaceApps(m)
	expectAccessState(m, "chosen")
}

func TestSetWorkspaceUserRoles(t *testing.T) {
	setup := func(t *testing.T) (*wsAuth, sqlmock.Sqlmock, appauth.Developer) {
		auth := newWSAuth()
		auth.held[bsID] = []sereniauth.Role{{Name: "app-access"}, {Name: "editor"}}
		auth.held["bs_2"] = []sereniauth.Role{{Name: "viewer"}}
		m, dev := developer(t, auth)
		expectRealm(m, "on")
		expectRolesImported(m, true)
		expectWorkspaceRoles(m, "editor", "viewer")
		return auth, m, dev
	}
	t.Run("every app", func(t *testing.T) {
		auth, m, dev := setup(t)
		expectWorkspaceApps(m)
		expectDetail(m)
		_, err := dev.SetWorkspaceUserRoles(context.Background(), schema, wsID, "u1", dto.WorkspaceUserRolesRequest{Roles: []string{"viewer"}})
		require.NoError(t, err)
		assert.Equal(t, []string{bsID + " viewer"}, auth.assigned)
		assert.Equal(t, []string{bsID + " editor"}, auth.removed, "app-access is never taken with the roles")
		require.NoError(t, m.ExpectationsWereMet())
	})
	t.Run("the apps named only", func(t *testing.T) {
		auth, m, dev := setup(t)
		expectWorkspaceApps(m)
		expectDetail(m)
		_, err := dev.SetWorkspaceUserRoles(context.Background(), schema, wsID, "u1",
			dto.WorkspaceUserRolesRequest{Roles: []string{"editor"}, BaseIDs: []string{"base-2"}})
		require.NoError(t, err)
		assert.Equal(t, []string{"bs_2 editor"}, auth.assigned)
		assert.Equal(t, []string{"bs_2 viewer"}, auth.removed)
	})
	t.Run("a role the workspace doesn't have", func(t *testing.T) {
		_, _, dev := setup(t)
		_, err := dev.SetWorkspaceUserRoles(context.Background(), schema, wsID, "u1", dto.WorkspaceUserRolesRequest{Roles: []string{"boss"}})
		assert.Equal(t, "role_not_found", refusalOf(t, err).Code)
	})
	t.Run("an app of another workspace", func(t *testing.T) {
		_, m, dev := setup(t)
		expectWorkspaceApps(m)
		_, err := dev.SetWorkspaceUserRoles(context.Background(), schema, wsID, "u1",
			dto.WorkspaceUserRolesRequest{Roles: []string{"editor"}, BaseIDs: []string{"elsewhere"}})
		assert.Equal(t, "app_not_found", refusalOf(t, err).Code)
	})
}

func TestCreateUserForTheWorkspace(t *testing.T) {
	auth := newWSAuth()
	m, dev := developer(t, auth)
	expectRealm(m, "on")
	expectRolesImported(m, true)
	expectWorkspaceRoles(m, "editor")
	expectWorkspaceApps(m)
	expectWorkspaceSettings(m, "", true, 7, 7, 1)
	expectDetail(m)

	_, err := dev.CreateUser(context.Background(), schema, wsID, dto.CreateAppUserRequest{
		Email: "n@x.io", Password: "pw-1234567", Roles: []string{"editor"}, BaseIDs: []string{"base-2"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"bs_2 app-access", bsID + " editor", "bs_2 editor"}, auth.assigned,
		"access to the apps chosen, roles in every app")
	require.NoError(t, m.ExpectationsWereMet())
}

func TestUserSummaryPerBase(t *testing.T) {
	auth := newWSAuth()
	auth.held[bsID] = []sereniauth.Role{{Name: "app-access"}, {Name: "editor"}}
	auth.grants[bsID] = map[string][]string{
		"authenticated": {"orders_1765000000_ab12:read.own"},
		"editor":        {"orders_1765000000_ab12:read", "orders_1765000000_ab12:write", "customers_1765000000_cd34:read"},
	}
	auth.grants["bs_2"] = map[string][]string{
		"anonymous":     {"tickets_1765000000_ef56:read"},
		"authenticated": {"tickets_1765000000_ef56:write.own"},
	}
	m, dev := developer(t, auth)
	expectRealm(m, "on")
	expectWorkspaceApps(m)
	expectAppAccess(m, "chosen")
	// Sales: Anonymous rules don't apply to signed-in users there
	m.ExpectQuery(baseSettingsQuery).WithArgs(baseID).WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}).AddRow("[]", "[]", "[]", false))
	m.ExpectQuery(q(`FROM "public".models`)).WithArgs(baseID).WillReturnRows(sqlmock.NewRows([]string{"id", "title", "alias"}).
		AddRow("t1", "Orders", "orders_1765000000_ab12").AddRow("t2", "Customers", "customers_1765000000_cd34").AddRow("t3", "Notes", "notes_1765000000_gh78"))
	m.ExpectQuery(baseSettingsQuery).WithArgs("base-2").WillReturnRows(sqlmock.NewRows([]string{"r", "o", "d", "a"}).AddRow("[]", "[]", "[]", true))
	m.ExpectQuery(q(`FROM "public".models`)).WithArgs("base-2").WillReturnRows(sqlmock.NewRows([]string{"id", "title", "alias"}).
		AddRow("t9", "Tickets", "tickets_1765000000_ef56"))

	got, err := dev.UserSummary(context.Background(), schema, wsID, "u1")
	require.NoError(t, err)
	assert.Equal(t, []dto.AppUserBaseSummary{
		{BaseID: baseID, Title: "Sales", Access: true, Roles: []string{"editor"}, ReadWrite: 1, ReadOnly: 1},
		{BaseID: "base-2", Title: "Support", Access: false, Roles: []string{}, ReadWrite: 1, Own: true},
	}, got)
	require.NoError(t, m.ExpectationsWereMet())
}

// Maintainers read only whether the workspace is on, to show its bases' Developer
func TestWorkspaceState(t *testing.T) {
	for realm, want := range map[string]string{"on": "on", "off": "off", "failed": "failed", "": "off"} {
		m, _, _, svc := setupDev(t)
		if realm == "" {
			m.ExpectQuery(q(`FROM "public".workspace_auth_realm`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		} else {
			expectRealm(m, realm)
		}
		got, err := svc.WorkspaceState(context.Background(), schema, wsID)
		require.NoError(t, err)
		assert.Equal(t, dto.WorkspaceAppState{Configured: true, State: want}, got, realm)
	}
}
