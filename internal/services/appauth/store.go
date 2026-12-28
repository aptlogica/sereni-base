// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/lib/pq"
)

const maxPublicIDAttempts = 5

// DB is the database the registry lives in: *sql.DB and go-postgres-rest's DB both fit
type DB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// store reads and writes the app login registry tables (tenant.WorkspaceAuthRealm and friends) with SQL
type store struct {
	db     DB
	schema string // quoted schema name
}

func newStore(db DB, schemaName string) *store {
	return &store{db: db, schema: pq.QuoteIdentifier(schemaName)}
}

func (s *store) t(name string) string { return s.schema + "." + name }

type baseRow struct {
	ID, Title, WorkspaceID, WorkspaceTitle string
}

func (s *store) base(ctx context.Context, baseID string) (baseRow, error) {
	var b baseRow
	err := s.db.QueryRow(fmt.Sprintf(
		`SELECT b.id::text, b.title, b.workspace_id::text, COALESCE(w.title, '')
		 FROM %s b LEFT JOIN %s w ON w.id::text = b.workspace_id::text
		 WHERE b.id::text = $1`, s.t("bases"), s.t("workspaces")), baseID).
		Scan(&b.ID, &b.Title, &b.WorkspaceID, &b.WorkspaceTitle)
	if errors.Is(err, sql.ErrNoRows) {
		return baseRow{}, app_errors.BaseNotFound
	}
	if err != nil {
		return baseRow{}, app_errors.LogDatabaseError(err, "failed to read base for app login")
	}
	return b, nil
}

type tableRow struct {
	ID, Title, Alias string
}

// tables returns the base's tables, as the base API lists them
func (s *store) tables(ctx context.Context, baseID string) ([]tableRow, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT id::text, title, alias FROM %s WHERE base_id::text = $1 AND COALESCE(deleted, false) = false
		 ORDER BY order_index NULLS LAST, created_time, id`, s.t("models")), baseID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to list tables for app login")
	}
	defer rows.Close()
	var out []tableRow
	for rows.Next() {
		var t tableRow
		if err := rows.Scan(&t.ID, &t.Title, &t.Alias); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read table for app login")
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// realmRow is a row of workspace_auth_realm
type realmRow struct {
	WorkspaceID, PublicID, Status, LastError string
	EnabledAt                                *time.Time
}

func (s *store) realm(ctx context.Context, workspaceID string) (realmRow, bool, error) {
	var r realmRow
	var lastError sql.NullString
	err := s.db.QueryRow(fmt.Sprintf(
		`SELECT workspace_id, public_id, status, last_error, enabled_at FROM %s WHERE workspace_id = $1`,
		s.t("workspace_auth_realm")), workspaceID).
		Scan(&r.WorkspaceID, &r.PublicID, &r.Status, &lastError, &r.EnabledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return realmRow{}, false, nil
	}
	if err != nil {
		return realmRow{}, false, app_errors.LogDatabaseError(err, "failed to read workspace realm")
	}
	r.LastError = lastError.String
	return r, true, nil
}

// ensureRealm returns the workspace's realm row, inserting one with a new ws_ ID (status enabling) if missing
func (s *store) ensureRealm(ctx context.Context, workspaceID, userID string) (realmRow, error) {
	if r, found, err := s.realm(ctx, workspaceID); err != nil || found {
		return r, err
	}
	for attempt := 0; attempt < maxPublicIDAttempts; attempt++ {
		publicID, err := platform.NewPrefixedPublicID("ws_")
		if err != nil {
			return realmRow{}, err
		}
		_, err = s.db.ExecContext(ctx, fmt.Sprintf(
			`INSERT INTO %s (workspace_id, public_id, status, enabled_by) VALUES ($1, $2, 'enabling', $3)
			 ON CONFLICT (workspace_id) DO NOTHING`, s.t("workspace_auth_realm")), workspaceID, publicID, userID)
		if err == nil {
			break
		}
		if _, _, ok := app_errors.UniqueViolation(err); ok {
			continue // the ws_ ID is taken: draw another
		}
		return realmRow{}, app_errors.LogDatabaseError(err, "failed to create workspace realm")
	}
	r, found, err := s.realm(ctx, workspaceID)
	if err != nil {
		return realmRow{}, err
	}
	if !found {
		return realmRow{}, app_errors.WorkspaceAuthPublicIDFailed
	}
	return r, nil
}

// workspaceOff says whether an owner turned off app login of the base's workspace. A workspace that never had
// a realm is not off: its base API keeps working with secret keys.
func (s *store) workspaceOff(ctx context.Context, baseID string) (bool, error) {
	var status string
	err := s.db.QueryRow(fmt.Sprintf(
		`SELECT r.status FROM %s r JOIN %s b ON b.workspace_id::text = r.workspace_id::text WHERE b.id::text = $1`,
		s.t("workspace_auth_realm"), s.t("bases")), baseID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, app_errors.LogDatabaseError(err, "failed to read the workspace's app login")
	}
	return status == tenant.AppAuthStatusOff, nil
}

// $2 is cast: used as the varchar status and compared with text, Postgres could not settle its type (42P08)
func (s *store) setRealmStatus(ctx context.Context, workspaceID, status, lastError, userID string) error {
	_, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET status = $2::text, last_error = NULLIF($3, ''), updated_by = NULLIF($4, ''),
		   enabled_at = CASE WHEN $2::text = 'on' THEN COALESCE(enabled_at, now()) ELSE enabled_at END,
		   last_modified_time = now()
		 WHERE workspace_id = $1`, s.t("workspace_auth_realm")), workspaceID, status, lastError, userID)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to update workspace realm")
	}
	return nil
}

// ensureWorkspaceSettings makes the settings row of a workspace turning app login on. A new workspace starts on
// App access "chosen": no app user may use an app until an owner gives them access. A row that exists keeps
// its value.
func (s *store) ensureWorkspaceSettings(ctx context.Context, workspaceID string) error {
	_, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (workspace_id, app_access) VALUES ($1, '%s') ON CONFLICT (workspace_id) DO NOTHING`,
		s.t("workspace_auth_settings"), AppAccessChosen), workspaceID)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to create workspace login settings")
	}
	return nil
}

// syncedTable is an entry of base_auth_app.synced_tables: a table whose grants sereni-auth has. The resource
// is kept so the grants can be deleted after the table is gone.
type syncedTable struct {
	ID       string `json:"id"`
	Resource string `json:"resource"`
}

// appRow is a row of base_auth_app
type appRow struct {
	BaseID, WorkspaceID, ClientID, Status, GrantsState, LastError string
	SyncedTables                                                  []syncedTable
	EnabledAt                                                     *time.Time
}

func (s *store) app(ctx context.Context, baseID string) (appRow, bool, error) {
	var a appRow
	var lastError sql.NullString
	var synced []byte
	err := s.db.QueryRow(fmt.Sprintf(
		`SELECT base_id, workspace_id, client_id, status, grants_state, synced_tables::text, last_error, enabled_at
		 FROM %s WHERE base_id = $1`, s.t("base_auth_app")), baseID).
		Scan(&a.BaseID, &a.WorkspaceID, &a.ClientID, &a.Status, &a.GrantsState, &synced, &lastError, &a.EnabledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return appRow{}, false, nil
	}
	if err != nil {
		return appRow{}, false, app_errors.LogDatabaseError(err, "failed to read base application")
	}
	a.LastError = lastError.String
	if len(synced) > 0 {
		_ = json.Unmarshal(synced, &a.SyncedTables)
	}
	return a, true, nil
}

// upsertAppEnabling inserts or resets the base's application row to status enabling
func (s *store) upsertAppEnabling(ctx context.Context, baseID, workspaceID, clientID, userID string) error {
	_, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (base_id, workspace_id, client_id, status, enabled_by) VALUES ($1, $2, $3, 'enabling', NULLIF($4, ''))
		 ON CONFLICT (base_id) DO UPDATE SET status = 'enabling', workspace_id = EXCLUDED.workspace_id,
		   client_id = EXCLUDED.client_id, updated_by = EXCLUDED.enabled_by, last_modified_time = now()`,
		s.t("base_auth_app")), baseID, workspaceID, clientID, userID)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to create base application")
	}
	return nil
}

func (s *store) setAppStatus(ctx context.Context, baseID, status, lastError, userID string) error {
	_, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET status = $2::text, last_error = NULLIF($3, ''), updated_by = NULLIF($4, ''),
		   enabled_at = CASE WHEN $2::text = 'on' THEN now() ELSE enabled_at END,
		   last_modified_time = now()
		 WHERE base_id = $1`, s.t("base_auth_app")), baseID, status, lastError, userID)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to update base application")
	}
	return nil
}

// setGrants saves the outcome of a grant sync; lastError is kept for the Overview warning (empty clears it)
func (s *store) setGrants(ctx context.Context, baseID, state string, synced []syncedTable, lastError string) error {
	if synced == nil {
		synced = []syncedTable{}
	}
	raw, err := json.Marshal(synced)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET grants_state = $2, synced_tables = $3::jsonb, last_error = NULLIF($4, ''), last_modified_time = now()
		 WHERE base_id = $1`,
		s.t("base_auth_app")), baseID, state, string(raw), lastError)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save grant sync")
	}
	return nil
}

func (s *store) ensureBaseSettings(ctx context.Context, baseID string) error {
	_, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (base_id) VALUES ($1) ON CONFLICT (base_id) DO NOTHING`, s.t("base_auth_settings")), baseID)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to create base login settings")
	}
	return nil
}

// baseSettingsSaved reports whether an owner has saved the base's Login settings
func (s *store) baseSettingsSaved(ctx context.Context, baseID string) bool {
	var saved bool
	err := s.db.QueryRow(fmt.Sprintf(
		`SELECT saved_at IS NOT NULL FROM %s WHERE base_id = $1`, s.t("base_auth_settings")), baseID).Scan(&saved)
	return err == nil && saved
}

// otherBasesOn counts the workspace's other bases whose application is on
func (s *store) otherBasesOn(ctx context.Context, workspaceID, baseID string) int {
	var n int
	_ = s.db.QueryRow(fmt.Sprintf(
		`SELECT count(*) FROM %s WHERE workspace_id = $1 AND base_id <> $2 AND status = '%s'`,
		s.t("base_auth_app"), tenant.AppAuthStatusOn), workspaceID, baseID).Scan(&n)
	return n
}
