package scripts_test

import (
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"testing"

	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A workspace that saved login settings before the email settings existed gets their defaults.
// Skipped unless PLATFORM_TEST_PG_PASSWORD is set.
func TestExistingWorkspacesGetTheEmailSettings(t *testing.T) {
	password := os.Getenv("PLATFORM_TEST_PG_PASSWORD")
	if password == "" {
		t.Skip("set PLATFORM_TEST_PG_PASSWORD to run against Postgres")
	}
	env := func(key, def string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return def
	}
	dsn := url.URL{Scheme: "postgres", User: url.UserPassword(env("PLATFORM_TEST_PG_USER", "postgres"), password),
		Host: net.JoinHostPort(env("PLATFORM_TEST_PG_HOST", "localhost"), env("PLATFORM_TEST_PG_PORT", "5432")),
		Path: env("PLATFORM_TEST_PG_DB", "serenibase"), RawQuery: "sslmode=disable"}
	db, err := sql.Open("postgres", dsn.String())
	require.NoError(t, err)
	defer db.Close()

	schema := "settings_" + uuid.NewString()[:8]
	table := tenant.WorkspaceAuthSettings{}.TableName(schema)
	_, err = db.Exec(fmt.Sprintf(`CREATE SCHEMA %q; CREATE TABLE %s (workspace_id varchar PRIMARY KEY, require_email_verification boolean NOT NULL DEFAULT true, sender_name varchar);
		INSERT INTO %s VALUES ('w1', false, 'Acme')`, schema, table, table))
	require.NoError(t, err)
	defer func() { _, _ = db.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)) }()

	for _, stmt := range (tenant.WorkspaceAuthSettings{}).CheckConstraints(schema) {
		_, err := db.Exec(stmt)
		require.NoError(t, err)
	}
	var verify, invited, added bool
	var invite, confirm, reset int
	require.NoError(t, db.QueryRow(fmt.Sprintf(`SELECT require_email_verification, verify_invited_users, invite_link_days, verify_link_days, reset_link_hours, verify_added_users FROM %s`, table)).
		Scan(&verify, &invited, &invite, &confirm, &reset, &added))
	assert.Equal(t, []any{false, true, 7, 7, 1, true}, []any{verify, invited, invite, confirm, reset, added})
	_, err = db.Exec(fmt.Sprintf(`UPDATE %s SET invite_link_days = 31`, table))
	assert.Error(t, err)
}
