package appauth_test

import (
	"context"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Deleting a workspace or base only queues its clean-up (database triggers); CleanupDeleted then deletes the
// realm or application in sereni-auth, and keeps what failed for the next pass.

func expectRealmsToDelete(m sqlmock.Sqlmock, publicIDs ...string) {
	rows := sqlmock.NewRows([]string{"workspace_id", "public_id"})
	for _, id := range publicIDs {
		rows.AddRow(wsID, id)
	}
	m.ExpectQuery(q(`SELECT workspace_id, public_id FROM "public".workspace_auth_realm WHERE status = 'deleting'`)).WillReturnRows(rows)
}

// appsToDelete rows are realm, client_id and the realm's status
func expectAppsToDelete(m sqlmock.Sqlmock, apps ...[3]string) {
	rows := sqlmock.NewRows([]string{"realm", "client_id", "status"})
	for _, a := range apps {
		rows.AddRow(a[0], a[1], a[2])
	}
	m.ExpectQuery(q(`FROM "public".base_auth_app_deletion d`)).WillReturnRows(rows)
}

func TestCleanupDeletesTheRealmOfADeletedWorkspace(t *testing.T) {
	m, _, auth, dev := setupDev(t)

	expectRealmsToDelete(m, "ws_abcdefghij")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "deleted", "", "").WillReturnResult(ok())
	// Its bases' applications were queued too: the realm takes them with it
	expectAppsToDelete(m, [3]string{"ws_abcdefghij", bsID, "deleted"})
	m.ExpectExec(q(`DELETE FROM "public".base_auth_app_deletion`)).WithArgs("ws_abcdefghij", bsID).WillReturnResult(ok())

	require.NoError(t, dev.CleanupDeleted(context.Background(), schema))
	require.NoError(t, m.ExpectationsWereMet())
	assert.Equal(t, []string{"ws_abcdefghij"}, auth.deletedRealms)
	assert.Empty(t, auth.deletedApps)
}

func TestCleanupKeepsARealmItCouldNotDelete(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.deleteRealmErr = sereniauth.ErrUnavailable

	expectRealmsToDelete(m, "ws_abcdefghij")
	m.ExpectExec(q(`UPDATE "public".workspace_auth_realm SET last_error`)).
		WithArgs(wsID, "Login service unreachable, nothing was changed.").WillReturnResult(ok())
	// still "deleting": its applications wait for it
	expectAppsToDelete(m, [3]string{"ws_abcdefghij", bsID, "deleting"})
	m.ExpectExec(q(`DELETE FROM "public".base_auth_app_deletion`)).WithArgs("ws_abcdefghij", bsID).WillReturnResult(ok())

	require.NoError(t, dev.CleanupDeleted(context.Background(), schema))
	require.NoError(t, m.ExpectationsWereMet(), "the realm is not marked deleted")
	assert.Empty(t, auth.deletedApps)
}

func TestCleanupCountsARealmAlreadyGoneAsDeleted(t *testing.T) {
	for _, code := range []string{sereniauth.CodeRealmNotFound, sereniauth.CodeRealmPendingDeletion} {
		m, _, auth, dev := setupDev(t)
		auth.deleteRealmErr = &sereniauth.APIError{Status: 404, Code: code}
		expectRealmsToDelete(m, "ws_abcdefghij")
		m.ExpectExec(q(`UPDATE "public".workspace_auth_realm`)).WithArgs(wsID, "deleted", "", "").WillReturnResult(ok())
		expectAppsToDelete(m)

		require.NoError(t, dev.CleanupDeleted(context.Background(), schema), code)
		require.NoError(t, m.ExpectationsWereMet(), code)
	}
}

func TestCleanupDeletesTheApplicationsOfDeletedBases(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.deleteAppErr = map[string]error{
		"bs_gone00000": &sereniauth.APIError{Status: 404, Code: sereniauth.CodeApplicationNotFound},
		"bs_down00000": sereniauth.ErrTimeout,
	}

	expectRealmsToDelete(m)
	expectAppsToDelete(m,
		[3]string{"ws_abcdefghij", bsID, "on"},
		[3]string{"ws_abcdefghij", "bs_gone00000", "off"},
		[3]string{"ws_abcdefghij", "bs_down00000", "on"},
	)
	m.ExpectExec(q(`DELETE FROM "public".base_auth_app_deletion`)).WithArgs("ws_abcdefghij", bsID).WillReturnResult(ok())
	m.ExpectExec(q(`DELETE FROM "public".base_auth_app_deletion`)).WithArgs("ws_abcdefghij", "bs_gone00000").WillReturnResult(ok())
	// kept, to be tried again
	m.ExpectExec(q(`UPDATE "public".base_auth_app_deletion SET attempts = attempts + 1`)).
		WithArgs("ws_abcdefghij", "bs_down00000", sqlmock.AnyArg()).WillReturnResult(ok())

	require.NoError(t, dev.CleanupDeleted(context.Background(), schema))
	require.NoError(t, m.ExpectationsWereMet())
	assert.Equal(t, []string{bsID, "bs_gone00000", "bs_down00000"}, auth.deletedApps)
}

func TestCleanupWithoutALoginServiceDoesNothing(t *testing.T) {
	m, _, auth, dev := setupDev(t)
	auth.configured = false
	require.NoError(t, dev.CleanupDeleted(context.Background(), schema))
	require.NoError(t, m.ExpectationsWereMet())
}

func TestKickCleanupNeverWaits(t *testing.T) {
	_, _, _, dev := setupDev(t)
	for range 3 {
		dev.KickCleanup()
	}
}

func TestDeletionTriggersQueueEveryDelete(t *testing.T) {
	sql := strings.Join(tenant.BaseAuthAppDeletion{}.DeletionStatements("public"), "\n")
	// A base_auth_app row that goes (its base deleted, or the whole workspace) queues its application
	assert.Contains(t, sql, `AFTER DELETE ON "public".base_auth_app FOR EACH ROW`)
	assert.Contains(t, sql, `INSERT INTO "public".base_auth_app_deletion (realm, client_id)`)
	// A deleted workspace marks its realm for deletion; the realm row has no foreign key, so it stays
	assert.Contains(t, sql, `AFTER DELETE ON "public".workspaces FOR EACH ROW`)
	assert.Contains(t, sql, `SET status = 'deleting'`)
}
