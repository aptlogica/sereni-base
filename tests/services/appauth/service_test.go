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
	configured    bool
	realmErr      error
	restoreCalled bool
	appErr        error
	roleErr       error
	bulkErr       error
	bulkFail      map[string]bool // grant names answered as failed
	realms        []sereniauth.CreateRealmRequest
	updateErr     error
	updates       []sereniauth.UpdateRealmRequest
	apps          []sereniauth.CreateApplicationRequest
	roles         []string
	bulk          []sereniauth.BulkGrantsRequest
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
		WillReturnRows(sqlmock.NewRows([]string{"name", "created_time"}))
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

func TestEnableFirstBaseOfWorkspace(t *testing.T) {
	m, api, auth, svc := setup(t)
	ctx := context.Background()
	on := dto.BaseAPIResponse{BaseID: baseID, Enabled: true, PublicID: bsID}

	expectBase(m)
	// realm: missing, inserted, read back
	expectRealm(m, "")
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_realm`)).WillReturnResult(ok())
	expectRealm(m, "enabling")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{BaseID: baseID}, nil)
	api.EXPECT().Enable(ctx, schema, baseID).Return(on, nil)
	m.ExpectExec(q(`INSERT INTO "public".base_auth_app`)).WithArgs(baseID, wsID, bsID, "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".base_auth_settings`)).WillReturnResult(ok())
	// no public key yet: "Web app" is made
	expectKeyCounts(m, false)
	m.ExpectExec(q(`INSERT INTO "public".api_tokens`)).WillReturnResult(ok())
	m.ExpectQuery(q(`FROM "public".api_tokens WHERE id`)).WillReturnRows(sqlmock.NewRows(
		[]string{"id", "name", "kind", "prefix", "public_value", "scopes", "status", "created_time", "last_used_at", "usage_count", "expires_at", "revoked_at", "user_id", "created_by_name"}).
		AddRow("k1", "Web app", "pk", "pk_live_abcd", "pk_live_abc", "", "active", time.Now(), nil, 0, nil, nil, "u1", "Asha Rao"))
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
	require.Len(t, auth.realms, 1)
	assert.Equal(t, "ws_abcdefghij", auth.realms[0].Realm)
	assert.Equal(t, "Acme", auth.realms[0].DisplayName)
	assert.Equal(t, map[string]any{"attributes": []any{}}, auth.realms[0].Settings["user_profile"])
	require.Len(t, auth.apps, 1)
	assert.Equal(t, bsID, auth.apps[0].ClientID)
	assert.Equal(t, []string{"anonymous", "authenticated"}, auth.roles)
	require.Len(t, auth.bulk, 1)
	assert.Len(t, auth.bulk[0].Create, 5) // base:read and 4 for Orders
	assert.Equal(t, appauth.BaseReadGrant, auth.bulk[0].Create[0].Name)
}

func TestEnableRealmUnreachableFailsAndRecordsIt(t *testing.T) {
	m, _, auth, svc := setup(t)
	auth.realmErr = sereniauth.ErrUnavailable

	expectBase(m)
	expectRealm(m, "failed")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).
		WithArgs(wsID, "failed", "Login service unreachable, nothing was changed.", "u1").WillReturnResult(ok())

	_, err := svc.Enable(context.Background(), schema, baseID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthUnavailable)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestEnableRestoresRealmPendingDeletion(t *testing.T) {
	m, api, auth, svc := setup(t)
	ctx := context.Background()
	auth.realmErr = &sereniauth.APIError{Status: 409, Code: sereniauth.CodeRealmPendingDeletion}
	stop := errors.New("stop after the realm")

	expectBase(m)
	expectRealm(m, "off")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{}, stop)

	_, err := svc.Enable(ctx, schema, baseID, "u1")
	assert.ErrorIs(t, err, stop)
	assert.True(t, auth.restoreCalled)
	require.NoError(t, m.ExpectationsWereMet())
}

// A try that timed out leaves the realm in Keycloak; the next one repairs it and goes on
func TestEnableRepairsRealmLeftByFailedTry(t *testing.T) {
	m, api, auth, svc := setup(t)
	ctx := context.Background()
	auth.realmErr = &sereniauth.APIError{Status: 409, Code: sereniauth.CodeRealmExists, Message: "a realm with this name already exists"}
	stop := errors.New("stop after the realm")

	expectBase(m)
	expectRealm(m, "failed")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`INSERT INTO "public".workspace_auth_settings`)).WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "on", "", "u1").WillReturnResult(ok())
	api.EXPECT().Get(ctx, schema, baseID).Return(dto.BaseAPIResponse{}, stop)

	_, err := svc.Enable(ctx, schema, baseID, "u1")
	assert.ErrorIs(t, err, stop)
	require.NoError(t, m.ExpectationsWereMet())
	require.Len(t, auth.updates, 1)
	assert.Equal(t, appauth.DefaultRealmSettings(), auth.updates[0].Settings)
	assert.Equal(t, sereniauth.NoRolesNoGrants(), auth.updates[0].Token)
}

func TestEnableRealmRepairFailureIsNotMarkedOn(t *testing.T) {
	m, _, auth, svc := setup(t)
	auth.realmErr = &sereniauth.APIError{Status: 409, Code: sereniauth.CodeRealmExists}
	auth.updateErr = sereniauth.ErrTimeout

	expectBase(m)
	expectRealm(m, "failed")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "enabling", "", "u1").WillReturnResult(ok())
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "failed", sqlmock.AnyArg(), "u1").WillReturnResult(ok())

	_, err := svc.Enable(context.Background(), schema, baseID, "u1")
	assert.ErrorIs(t, err, app_errors.AppAuthUnavailable)
	require.NoError(t, m.ExpectationsWereMet())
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
	expectKeyCounts(m, true)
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
