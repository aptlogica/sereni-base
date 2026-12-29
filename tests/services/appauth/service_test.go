package appauth_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const (
	schema = "public"
	baseID = "base-1"
	wsID   = "ws-uuid-1"
	bsID   = "bs_0123456789"
)

// fakeAuth records calls and answers with the errors set on it
type fakeAuth struct {
	// The methods the enable flow does not call; calling one panics
	appauth.AuthClient
	configured     bool
	realmErr       error
	restoreCalled  bool
	appErr         error
	roleErr        error
	bulkErr        error
	bulkFail       map[string]bool // grant names answered as failed
	realms         []sereniauth.CreateRealmRequest
	realmSwitch    []bool // SetRealmEnabled calls
	switchErr      error
	deletedRealms  []string
	deleteRealmErr error
	deletedApps    []string
	deleteAppErr   map[string]error // by client_id
	updateErr      error
	updates        []sereniauth.UpdateRealmRequest
	apps           []sereniauth.CreateApplicationRequest
	roles          []string
	bulk           []sereniauth.BulkGrantsRequest
}

func (f *fakeAuth) Configured() bool { return f.configured }
func (f *fakeAuth) ListApplicationRoles(context.Context, string, string) ([]sereniauth.Role, error) {
	return []sereniauth.Role{{Name: "anonymous"}, {Name: "authenticated"}}, nil
}
func (f *fakeAuth) ListRoleGrants(context.Context, string, string, string) ([]sereniauth.Grant, error) {
	return nil, nil
}
func (f *fakeAuth) CreateRealm(_ context.Context, req sereniauth.CreateRealmRequest) error {
	f.realms = append(f.realms, req)
	return f.realmErr
}
func (f *fakeAuth) UpdateRealm(_ context.Context, realm string, req sereniauth.UpdateRealmRequest) (sereniauth.Realm, error) {
	f.updates = append(f.updates, req)
	return sereniauth.Realm{Realm: realm}, f.updateErr
}
func (f *fakeAuth) RestoreRealm(context.Context, string) error { f.restoreCalled = true; return nil }
func (f *fakeAuth) DeleteRealm(_ context.Context, realm string) error {
	f.deletedRealms = append(f.deletedRealms, realm)
	return f.deleteRealmErr
}
func (f *fakeAuth) DeleteApplication(_ context.Context, _, clientID string) error {
	f.deletedApps = append(f.deletedApps, clientID)
	return f.deleteAppErr[clientID]
}
func (f *fakeAuth) SetRealmEnabled(_ context.Context, _ string, enabled bool) error {
	f.realmSwitch = append(f.realmSwitch, enabled)
	return f.switchErr
}
func (f *fakeAuth) CreateApplication(_ context.Context, _ string, req sereniauth.CreateApplicationRequest) error {
	f.apps = append(f.apps, req)
	return f.appErr
}
func (f *fakeAuth) CreateApplicationRole(_ context.Context, _, _, name, _ string) error {
	f.roles = append(f.roles, name)
	return f.roleErr
}
func (f *fakeAuth) BulkApplicationGrants(_ context.Context, _, _ string, req sereniauth.BulkGrantsRequest) (sereniauth.BulkGrantsResult, error) {
	f.bulk = append(f.bulk, req)
	if f.bulkErr != nil {
		return sereniauth.BulkGrantsResult{}, f.bulkErr
	}
	var res sereniauth.BulkGrantsResult
	for _, g := range req.Create {
		outcome := "created"
		if f.bulkFail[g.Name] {
			outcome = "failed"
			res.Failed++
		}
		r := sereniauth.BulkGrantResult{Name: g.Name, Action: "create", Outcome: outcome}
		if outcome == "failed" {
			r.Error = &struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Reason  string `json:"reason,omitempty"`
			}{Code: "x", Message: "boom"}
		}
		res.Results = append(res.Results, r)
	}
	for _, name := range req.Delete {
		res.Results = append(res.Results, sereniauth.BulkGrantResult{Name: name, Action: "delete", Outcome: "deleted"})
	}
	return res, nil
}

func q(sql string) string { return regexp.QuoteMeta(sql) }

func expectBase(m sqlmock.Sqlmock) {
	m.ExpectQuery(q(`FROM "public".bases b`)).WithArgs(baseID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "workspace_id", "title"}).AddRow(baseID, "Sales", wsID, "Acme"))
}

func expectRealm(m sqlmock.Sqlmock, status string) {
	rows := sqlmock.NewRows([]string{"workspace_id", "public_id", "status", "last_error", "enabled_at"})
	if status != "" {
		rows.AddRow(wsID, "ws_abcdefghij", status, nil, nil)
	}
	m.ExpectQuery(q(`FROM "public".workspace_auth_realm`)).WithArgs(wsID).WillReturnRows(rows)
}

func expectApp(m sqlmock.Sqlmock, status, grants, synced string) {
	rows := sqlmock.NewRows([]string{"base_id", "workspace_id", "client_id", "status", "grants_state", "synced_tables", "last_error", "enabled_at"})
	if status != "" {
		rows.AddRow(baseID, wsID, bsID, status, grants, synced, nil, time.Now())
	}
	m.ExpectQuery(q(`FROM "public".base_auth_app WHERE base_id`)).WithArgs(baseID).WillReturnRows(rows)
}

func expectTables(m sqlmock.Sqlmock, rows ...[3]string) {
	r := sqlmock.NewRows([]string{"id", "title", "alias"})
	for _, t := range rows {
		r.AddRow(t[0], t[1], t[2])
	}
	m.ExpectQuery(q(`FROM "public".models`)).WithArgs(baseID).WillReturnRows(r)
}

func expectFolders(m sqlmock.Sqlmock) {
	m.ExpectQuery(q(`FROM "public".base_storage_folder`)).WithArgs(baseID).
		WillReturnRows(sqlmock.NewRows([]string{"name", "created_time", "public"}))
}

func expectKeyCounts(m sqlmock.Sqlmock, publicKey bool) {
	rows := sqlmock.NewRows([]string{"kind", "public_value"})
	if publicKey {
		rows.AddRow("pk", "pk_live_abc")
	}
	m.ExpectQuery(q(`FROM "public".api_tokens`)).WithArgs(baseID).WillReturnRows(rows)
}

func expectStatusTail(m sqlmock.Sqlmock, realmStatus, appStatus, grants, synced string, tables ...[3]string) {
	expectBase(m)
	expectRealm(m, realmStatus)
	expectApp(m, appStatus, grants, synced)
	expectTables(m, tables...)
	m.ExpectQuery(q(`SELECT count(*) FROM "public".base_auth_app`)).WillReturnRows(sqlmock.NewRows([]string{"n"}).AddRow(0))
	expectKeyCounts(m, true)
	m.ExpectQuery(q(`FROM "public".base_auth_settings`)).WillReturnRows(sqlmock.NewRows([]string{"saved"}).AddRow(false))
}

func ok() driver.Result { return sqlmock.NewResult(0, 1) }

func setup(t *testing.T) (sqlmock.Sqlmock, *mocks.MockBaseAPIService, *fakeAuth, appauth.Service) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	api := mocks.NewMockBaseAPIService(gomock.NewController(t))
	auth := &fakeAuth{configured: true}
	return m, api, auth, appauth.New(db, auth, api)
}

var orders = [3]string{"t1", "Orders", "orders_1765000000_ab12"}

// expectRealmOnBefore is a realm that came on once: enabled_at is set
func expectRealmOnBefore(m sqlmock.Sqlmock, status string) {
	m.ExpectQuery(q(`FROM "public".workspace_auth_realm`)).WithArgs(wsID).WillReturnRows(
		sqlmock.NewRows([]string{"workspace_id", "public_id", "status", "last_error", "enabled_at"}).
			AddRow(wsID, "ws_abcdefghij", status, nil, time.Now()))
}

// expectWorkspaceStatus is what WorkspaceStatus reads: the title, the realm and the bases
func expectWorkspaceStatus(m sqlmock.Sqlmock, realmStatus string) {
	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	expectRealm(m, realmStatus)
	m.ExpectQuery(q(`LEFT JOIN "public".base_api api`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"id", "t", "api", "app"}))
}

func setupDev(t *testing.T) (sqlmock.Sqlmock, *mocks.MockBaseAPIService, *fakeAuth, appauth.Developer) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	api := mocks.NewMockBaseAPIService(gomock.NewController(t))
	auth := &fakeAuth{configured: true}
	return m, api, auth, appauth.NewDeveloper(db, auth, api, nil)
}

// ---- The workspace: its realm only ----

func TestEnableWorkspaceCreatesTheRealmOnly(t *testing.T) {
	m, _, auth, dev := setupDev(t)

	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	// realm: missing, inserted, read back
	expectRealm(m, "")
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_realm`)).WillReturnResult(ok())
	expectRealm(m, "enabling")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	expectWorkspaceStatus(m, "on")

	out, err := dev.EnableWorkspace(context.Background(), schema, wsID, "u1")
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())
	assert.Equal(t, "on", out.State)
	require.Len(t, auth.realms, 1)
	assert.Equal(t, "ws_abcdefghij", auth.realms[0].Realm)
	assert.Equal(t, "Acme", auth.realms[0].DisplayName)
	assert.Equal(t, map[string]any{"attributes": []any{}}, auth.realms[0].Settings["user_profile"])
	assert.Empty(t, auth.apps, "no application until a base turns its API on")
	assert.Empty(t, auth.roles)
}

func TestEnableWorkspaceAgainKeepsItsSettings(t *testing.T) {
	m, _, auth, dev := setupDev(t)

	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	expectRealmOnBefore(m, "off")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	expectWorkspaceStatus(m, "on")

	_, err := dev.EnableWorkspace(context.Background(), schema, wsID, "u1")
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())
	assert.Equal(t, []bool{true}, auth.realmSwitch)
	assert.Empty(t, auth.realms, "not created again")
	assert.Empty(t, auth.updates, "saved settings are not replaced by the defaults")
}

func TestEnableWorkspaceRealmUnreachableFailsAndRecordsIt(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.realmErr = sereniauth.ErrUnavailable

	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	expectRealm(m, "failed")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).
		WithArgs(wsID, "failed", "Login service unreachable, nothing was changed.", "u1").WillReturnResult(ok())

	_, err := dev.EnableWorkspace(context.Background(), schema, wsID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthUnavailable)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestEnableWorkspaceRestoresRealmPendingDeletion(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.realmErr = &sereniauth.APIError{Status: 409, Code: sereniauth.CodeRealmPendingDeletion}

	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	expectRealm(m, "off")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	expectWorkspaceStatus(m, "on")

	_, err := dev.EnableWorkspace(context.Background(), schema, wsID, "u1")
	require.NoError(t, err)
	assert.True(t, auth.restoreCalled)
	require.NoError(t, m.ExpectationsWereMet())
}

// A try that timed out leaves the realm in Keycloak; the next one repairs it
func TestEnableWorkspaceRepairsRealmLeftByFailedTry(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.realmErr = &sereniauth.APIError{Status: 409, Code: sereniauth.CodeRealmExists, Message: "a realm with this name already exists"}

	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	expectRealm(m, "failed")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	expectWorkspaceStatus(m, "on")

	_, err := dev.EnableWorkspace(context.Background(), schema, wsID, "u1")
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())
	require.Len(t, auth.updates, 1)
	assert.Equal(t, appauth.DefaultRealmSettings(), auth.updates[0].Settings)
	assert.Equal(t, sereniauth.NoRolesNoGrants(), auth.updates[0].Token)
}

func TestEnableWorkspaceRealmRepairFailureIsNotMarkedOn(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.realmErr = &sereniauth.APIError{Status: 409, Code: sereniauth.CodeRealmExists}
	auth.updateErr = sereniauth.ErrTimeout

	m.ExpectQuery(q(`SELECT title FROM "public".workspaces`)).WithArgs(wsID).WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow("Acme"))
	expectRealm(m, "failed")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "failed", sqlmock.AnyArg(), "u1").WillReturnResult(ok())

	_, err := dev.EnableWorkspace(context.Background(), schema, wsID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthUnavailable)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestEnableWorkspaceNotConfigured(t *testing.T) {
	_, _, auth, dev := setupDev(t)
	auth.configured = false
	_, err := dev.EnableWorkspace(context.Background(), schema, wsID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthNotConfigured)
}

func TestDisableWorkspaceDisablesTheRealm(t *testing.T) {
	m, _, auth, dev := setupDev(t)

	expectRealmOnBefore(m, "on")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "off", "", "u1").WillReturnResult(ok())
	expectWorkspaceStatus(m, "off")

	out, err := dev.DisableWorkspace(context.Background(), schema, wsID, "u1")
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())
	assert.Equal(t, "off", out.State)
	assert.Equal(t, []bool{false}, auth.realmSwitch)
}

func TestDisableWorkspaceKeepsItOnWhenTheLoginServiceFails(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.switchErr = sereniauth.ErrUnavailable

	expectRealmOnBefore(m, "on")

	_, err := dev.DisableWorkspace(context.Background(), schema, wsID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthUnavailable)
	require.NoError(t, m.ExpectationsWereMet(), "the row still says on")
}

func TestDisableWorkspaceThatNeverCameOn(t *testing.T) {
	m, _, auth, dev := setupDev(t)

	expectRealm(m, "failed")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "off", "", "u1").WillReturnResult(ok())
	expectWorkspaceStatus(m, "off")

	_, err := dev.DisableWorkspace(context.Background(), schema, wsID, "u1")
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())
	assert.Empty(t, auth.realmSwitch, "nothing to disable in the login service")
}

// ---- Each base: its application only ----

func TestEnableBaseCreatesOnlyItsApplicationAndNoKey(t *testing.T) {
	m, api, auth, svc := setup(t)
	ctx := context.Background()
	on := dto.BaseAPIResponse{BaseID: baseID, Enabled: true, PublicID: bsID}

	expectBase(m)
	expectRealm(m, "on")
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID}, nil)
	api.EXPECT().Enable(ctx, schema, baseID).Return(on, nil)
	m.ExpectExec(q(`INSERT INTO "public".base_auth_app`)).WithArgs(baseID, wsID, bsID, "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".base_auth_settings`)).WillReturnResult(ok())
	// No key is made: the owner makes them on API keys (an INSERT into api_tokens would fail this test)
	m.ExpectExec(q(`UPDATE "public".base_auth_app SET status`)).WithArgs(baseID, "on", "", "u1").WillReturnResult(ok())
	// grant sync
	expectApp(m, "on", "pending", "[]")
	expectTables(m, orders)
	expectFolders(m)
	m.ExpectExec(q(`UPDATE "public".base_auth_app SET grants_state`)).
		WithArgs(baseID, "in_step", `[{"id":"t1","resource":"orders_1765000000_ab12"}]`, "").WillReturnResult(ok())
	// status
	api.EXPECT().Get(ctx, schema, baseID).Return(on, nil)
	expectStatusTail(m, "on", "on", "in_step", `[{"id":"t1","resource":"orders_1765000000_ab12"}]`, orders)

	out, err := svc.Enable(ctx, schema, baseID, "u1")
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())

	assert.Equal(t, "on", out.State)
	assert.Equal(t, "in_step", out.Grants.State)
	assert.Empty(t, out.Warnings)
	assert.Empty(t, auth.realms, "the workspace's Developer makes the realm")
	assert.Empty(t, auth.realmSwitch)
	require.Len(t, auth.apps, 1)
	assert.Equal(t, bsID, auth.apps[0].ClientID)
	assert.Equal(t, []string{"anonymous", "authenticated", "app-access"}, auth.roles, "and the hidden access role")
	require.Len(t, auth.bulk, 1)
	assert.Len(t, auth.bulk[0].Create, 5) // base:read and 4 for Orders
	assert.Equal(t, appauth.BaseReadGrant, auth.bulk[0].Create[0].Name)
}

func TestEnableBaseNeedsTheWorkspaceOn(t *testing.T) {
	for _, realm := range []string{"", "off", "enabling", "failed"} {
		m, _, auth, svc := setup(t)
		expectBase(m)
		expectRealm(m, realm)

		_, err := svc.Enable(context.Background(), schema, baseID, "u1")
		assert.ErrorIs(t, err, app_errors.WorkspaceAppAuthOff, "realm %q", realm)
		require.NoError(t, m.ExpectationsWereMet())
		assert.Empty(t, auth.realms)
		assert.Empty(t, auth.apps)
	}
}

func TestCanTurnOnFollowsTheWorkspace(t *testing.T) {
	for realm, want := range map[string]error{"on": nil, "off": app_errors.WorkspaceAppAuthOff, "": app_errors.WorkspaceAppAuthOff} {
		m, _, _, dev := setupDev(t)
		expectBase(m)
		expectRealm(m, realm)
		assert.Equal(t, want, dev.CanTurnOn(context.Background(), schema, baseID), "realm %q", realm)
		require.NoError(t, m.ExpectationsWereMet())
	}
	_, _, auth, dev := setupDev(t)
	auth.configured = false
	assert.NoError(t, dev.CanTurnOn(context.Background(), schema, baseID), "no login service: secret keys only, as before")
}

// A base whose API was on before app login came: at start-up its workspace gets a realm, once
func TestEnsureLoginGivesAnOlderWorkspaceItsRealm(t *testing.T) {
	m, api, auth, dev := setupDev(t)
	ctx := context.Background()
	stop := errors.New("stop after the realm")

	expectBase(m)
	expectRealm(m, "")
	expectApp(m, "", "", "")
	expectBase(m)
	expectRealm(m, "")
	expectRealm(m, "")
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_realm`)).WillReturnResult(ok())
	expectRealm(m, "enabling")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{}, stop)

	err := dev.EnsureLogin(ctx, schema, baseID, "u1")
	assert.ErrorIs(t, err, stop)
	require.NoError(t, m.ExpectationsWereMet())
	require.Len(t, auth.realms, 1)
}

func TestEnsureLoginLeavesAWorkspaceTurnedOffAlone(t *testing.T) {
	m, _, auth, dev := setupDev(t)

	expectBase(m)
	expectRealmOnBefore(m, "off")
	expectApp(m, "on", "in_step", "[]")
	expectBase(m)
	expectRealmOnBefore(m, "off")

	require.NoError(t, dev.EnsureLogin(context.Background(), schema, baseID, "u1"))
	require.NoError(t, m.ExpectationsWereMet())
	assert.Empty(t, auth.realms)
	assert.Empty(t, auth.realmSwitch)
}

func TestEnableApplicationRefusedTurnsAPIBackOff(t *testing.T) {
	m, api, auth, svc := setup(t)
	ctx := context.Background()
	auth.appErr = &sereniauth.APIError{Status: 400, Code: "invalid_client_id", Message: "bad client"}

	expectBase(m)
	expectRealm(m, "on")
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID}, nil)
	api.EXPECT().Enable(ctx, schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID, Enabled: true, PublicID: bsID}, nil)
	m.ExpectExec(q(`INSERT INTO "public".base_auth_app`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".base_auth_app SET status`)).WithArgs(baseID, "failed", "bad client", "u1").WillReturnResult(ok())
	api.EXPECT().Disable(ctx, schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID}, nil)

	_, err := svc.Enable(ctx, schema, baseID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthEnableFailed)
	require.NoError(t, m.ExpectationsWereMet())
	assert.Empty(t, auth.realms, "a realm that is on is not created again")
}

func TestEnableExistingEverythingIsSafeToRepeat(t *testing.T) {
	m, api, auth, svc := setup(t)
	ctx := context.Background()
	exists := func(code string) error { return &sereniauth.APIError{Status: 409, Code: code} }
	auth.appErr = exists(sereniauth.CodeApplicationExists)
	auth.roleErr = exists(sereniauth.CodeRoleExists)
	on := dto.BaseAPIResponse{BaseID: baseID, Enabled: true, PublicID: bsID}

	expectBase(m)
	expectRealm(m, "on")
	api.EXPECT().Get(ctx, schema, baseID).Return(on, nil).Times(2)
	api.EXPECT().Enable(ctx, schema, baseID).Return(on, nil)
	m.ExpectExec(q(`INSERT INTO "public".base_auth_app`)).WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".base_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".base_auth_app SET status`)).WithArgs(baseID, "on", "", "u1").WillReturnResult(ok())
	expectApp(m, "on", "in_step", "[]")
	expectTables(m)
	expectFolders(m)
	m.ExpectExec(q(`UPDATE "public".base_auth_app SET grants_state`)).WithArgs(baseID, "in_step", "[]", "").WillReturnResult(ok())
	expectStatusTail(m, "on", "on", "in_step", "[]")

	out, err := svc.Enable(ctx, schema, baseID, "u1")
	require.NoError(t, err)
	require.NoError(t, m.ExpectationsWereMet())
	assert.Equal(t, "on", out.State)
}

func TestEnableNotConfigured(t *testing.T) {
	_, _, auth, svc := setup(t)
	auth.configured = false
	_, err := svc.Enable(context.Background(), schema, baseID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthNotConfigured)
}

func TestSyncDeletesGrantsOfGoneTablesAndKeepsFailedPending(t *testing.T) {
	m, api, auth, svc := setup(t)
	ctx := context.Background()
	auth.bulkFail = map[string]bool{"orders_1765000000_ab12:write": true}
	synced := `[{"id":"gone","resource":"old_1765000000_cd34"}]`

	expectBase(m)
	expectApp(m, "on", "in_step", synced)
	expectRealm(m, "on")
	expectApp(m, "on", "in_step", synced)
	expectTables(m, orders)
	expectFolders(m)
	m.ExpectExec(q(`UPDATE "public".base_auth_app SET grants_state`)).
		WithArgs(baseID, "pending", "[]", "orders_1765000000_ab12:write: boom").WillReturnResult(ok())

	_, err := svc.SyncGrants(ctx, schema, baseID)
	assert.ErrorIs(t, err, app_errors.AppAuthEnableFailed)
	require.NoError(t, m.ExpectationsWereMet())
	_ = api

	require.Len(t, auth.bulk, 2)
	assert.Equal(t, []string{"old_1765000000_cd34:read", "old_1765000000_cd34:read.own", "old_1765000000_cd34:write", "old_1765000000_cd34:write.own"}, auth.bulk[1].Delete)
	assert.True(t, auth.bulk[1].Force)
}

func TestSyncNeedsAPIOn(t *testing.T) {
	m, _, _, svc := setup(t)
	expectBase(m)
	expectApp(m, "off", "pending", "[]")
	expectRealm(m, "on")
	_, err := svc.SyncGrants(context.Background(), schema, baseID)
	assert.ErrorIs(t, err, app_errors.AppAuthNotOn)
}

func TestStatusShowsPendingTablesAndChecklist(t *testing.T) {
	m, api, _, svc := setup(t)
	ctx := context.Background()
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID, Enabled: true, PublicID: bsID}, nil)
	suppliers := [3]string{"t2", "Suppliers", "suppliers_1765000000_ef56"}
	underscore := [3]string{"t3", "Legacy", "_legacy_1765000000_aa11"}
	expectStatusTail(m, "on", "on", "in_step", `[{"id":"t1","resource":"orders_1765000000_ab12"}]`, orders, suppliers, underscore)

	out, err := svc.Status(ctx, schema, baseID)
	require.NoError(t, err)
	assert.Equal(t, "on", out.State)
	assert.Equal(t, "pending", out.Grants.State)
	require.Len(t, out.Grants.PendingTables, 1)
	assert.Equal(t, "Suppliers", out.Grants.PendingTables[0].Title)
	require.Len(t, out.Grants.Unsupported, 1)
	assert.Len(t, out.Warnings, 2)
	keys := []string{}
	for _, c := range out.Checklist {
		keys = append(keys, c.Key)
	}
	assert.Equal(t, []string{"api_on", "keys_made", "rules_set", "grants_in_step", "login_settings_saved"}, keys)
	assert.True(t, out.Checklist[0].Done)
	assert.True(t, out.Checklist[3].Pending)
	assert.Contains(t, out.Checklist[3].Detail, "Suppliers")
}

func TestStatusOfBaseNeverTurnedOn(t *testing.T) {
	m, api, _, svc := setup(t)
	ctx := context.Background()
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID}, nil)
	expectStatusTail(m, "", "", "", "")
	out, err := svc.Status(ctx, schema, baseID)
	require.NoError(t, err)
	assert.Equal(t, "off", out.State)
	assert.Equal(t, "off", out.AppLogin.Status)
	assert.Empty(t, out.Warnings)
}

func TestStatusBaseNotFound(t *testing.T) {
	m, _, _, svc := setup(t)
	m.ExpectQuery(q(`FROM "public".bases b`)).WillReturnError(sql.ErrNoRows)
	_, err := svc.Status(context.Background(), schema, baseID)
	assert.ErrorIs(t, err, app_errors.BaseNotFound)
}

func TestListKeysNamesTheirCreators(t *testing.T) {
	m, _, _, _, svc := requestSetup(t)
	expectBase(m)
	// The name is read from users with every list; only the ID is stored
	m.ExpectQuery(`(?s)btrim\(u\.display_name\).*FROM "public"\.users u WHERE u\.id::text = "public"\.api_tokens\.user_id.*FROM "public"\.api_tokens`).
		WithArgs(baseID).WillReturnRows(sqlmock.NewRows(
		[]string{"id", "name", "kind", "prefix", "public_value", "scopes", "status", "created_time", "last_used_at", "usage_count", "expires_at", "revoked_at", "user_id", "created_by_name"}).
		AddRow("k1", "Server", "sk", "sk_live_abcd", "", "", "active", time.Now(), nil, 0, nil, nil, "u1", "Asha Rao").
		AddRow("k2", "Old", "sk", "sk_live_efgh", "", "", "active", time.Now(), nil, 0, nil, nil, "u2", ""))

	keys, err := svc.ListKeys(context.Background(), schema, baseID)
	require.NoError(t, err)
	require.Len(t, keys, 2)
	assert.Equal(t, "u1", keys[0].CreatedBy)
	assert.Equal(t, "Asha Rao", keys[0].CreatedByName)
	assert.Empty(t, keys[1].CreatedByName, "the account is gone")
}
