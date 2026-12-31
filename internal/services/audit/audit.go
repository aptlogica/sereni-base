// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package audit records who changed settings, keys, roles, members, tables and columns, in the app or through base
// management of the API. Changes to records are not recorded. Records are kept for 90 days.
package audit

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	retention = 90 * 24 * time.Hour
	// maxBody is the largest request body read for a record; a longer one is left out
	maxBody = 64 << 10
	// maxText is the longest text kept of a value, e.g. of an email template
	maxText = 500
	// KeyID, AppUserID and BaseID are where the base API puts the key and the signed-in app user (when a role of
	// theirs allowed it) that made a call, and on which base
	KeyID     = "audit_key_id"
	AppUserID = "audit_app_user_id"
	BaseID    = "audit_base_id"
)

// Event is what a route changes
type Event struct {
	Type, Category, Resource string
	// Param is the path parameter with the ID of what was changed; empty when it is new
	Param string
}

const (
	settings = "settings"
	keys     = "keys"
	roles    = "roles"
	tables   = "tables"
)

// Events are the recorded routes, by method and path under /api/v1
var Events = map[string]Event{
	"PUT /workspace/:id":    {"workspace.changed", settings, "workspace", "id"},
	"DELETE /workspace/:id": {"workspace.deleted", settings, "workspace", "id"},
	"POST /base/create":     {"base.created", settings, "base", ""},
	"PUT /base/:id":         {"base.changed", settings, "base", "id"},
	"DELETE /base/:id":      {"base.deleted", settings, "base", "id"},

	"POST /workspace/:id/app-auth":           {"app_login.turned_on", settings, "workspace", "id"},
	"DELETE /workspace/:id/app-auth":         {"app_login.turned_off", settings, "workspace", "id"},
	"PATCH /workspace/:id/app-auth/settings": {"login_settings.changed", settings, "workspace", "id"},
	"POST /base/:id/app-auth":                {"api.turned_on", settings, "base", "id"},
	"DELETE /base/:id/app-auth":              {"api.turned_off", settings, "base", "id"},
	"POST /base/:id/api/enable":              {"api.turned_on", settings, "base", "id"},
	"POST /base/:id/api/docs-link":           {"docs_link.created", settings, "base", "id"},
	"PATCH /base/:id/api/settings":           {"api_settings.changed", settings, "base", "id"},
	"PATCH /base/:id/app-auth/settings":      {"login_settings.changed", settings, "base", "id"},
	"PATCH /base/:id/app-storage":            {"storage_settings.changed", settings, "base", "id"},

	"POST /base/:id/app-storage/folders":         {"folder.created", settings, "base", "id"},
	"PATCH /base/:id/app-storage/folders/:name":  {"folder.changed", settings, "base", "id"},
	"DELETE /base/:id/app-storage/folders/:name": {"folder.deleted", settings, "base", "id"},

	"POST /base/:id/api-keys":               {"api_key.created", keys, "base", "id"},
	"POST /base/:id/api-keys/:keyId/revoke": {"api_key.revoked", keys, "api_key", "keyId"},

	"PUT /base/:id/app-rules":                 {"access_rules.changed", roles, "base", "id"},
	"POST /base/:id/app-roles":                {"app_role.created", roles, "base", "id"},
	"PATCH /base/:id/app-roles/:name":         {"app_role.changed", roles, "base", "id"},
	"DELETE /base/:id/app-roles/:name":        {"app_role.deleted", roles, "base", "id"},
	"PUT /base/:id/app-users/:uid/roles":      {"app_user.roles_changed", roles, "app_user", "uid"},
	"POST /workspace/:id/app-roles":           {"app_role.created", roles, "workspace", "id"},
	"PATCH /workspace/:id/app-roles/:name":    {"app_role.changed", roles, "workspace", "id"},
	"DELETE /workspace/:id/app-roles/:name":   {"app_role.deleted", roles, "workspace", "id"},
	"PUT /workspace/:id/app-users/:uid/roles": {"app_user.roles_changed", roles, "app_user", "uid"},
	"PUT /workspace/:id/app-users/:uid/apps":  {"app_user.apps_changed", roles, "app_user", "uid"},

	"POST /workspace/:id/roles":           {"role.created", roles, "workspace", "id"},
	"PUT /workspace/:id/roles/:roleId":    {"role.changed", roles, "role", "roleId"},
	"DELETE /workspace/:id/roles/:roleId": {"role.deleted", roles, "role", "roleId"},

	"POST /workspace/:id/bulk-add-members": {"members.added", roles, "workspace", "id"},
	"POST /workspace/:id/remove":           {"member.removed", roles, "workspace", "id"},
	"DELETE /workspace/access/:id":         {"member.removed", roles, "access", "id"},
	"POST /base/:id/bulk-add-members":      {"members.added", roles, "base", "id"},
	"POST /base/:id/remove":                {"member.removed", roles, "base", "id"},
	"DELETE /base/access/:id":              {"member.removed", roles, "access", "id"},
	"PUT /user/access/update":              {"member.role_changed", roles, "user", ""},
	"POST /user/assign":                    {"member.role_changed", roles, "user", ""},

	"POST /table/create":            {"table.created", tables, "table", ""},
	"POST /table/import":            {"table.imported", tables, "table", ""},
	"PATCH /table/:id":              {"table.changed", tables, "table", "id"},
	"DELETE /table/:id":             {"table.deleted", tables, "table", "id"},
	"PUT /table/:id/primary-key":    {"primary_key.changed", tables, "table", "id"},
	"POST /column/create":           {"column.created", tables, "column", ""},
	"PATCH /column/:id":             {"column.changed", tables, "column", "id"},
	"DELETE /column/:id":            {"column.deleted", tables, "column", "id"},
	"POST /table-constraint/create": {"constraint.created", tables, "constraint", ""},
	"PUT /table-constraint/:id":     {"constraint.changed", tables, "constraint", "id"},
	"DELETE /table-constraint/:id":  {"constraint.deleted", tables, "constraint", "id"},

	// Base management of the API, with a secret key or as an app user whose role may
	"POST /:bs/tables":                                  {"table.created", tables, "table", ""},
	"PATCH /:bs/tables/:table":                          {"table.changed", tables, "table", "table"},
	"DELETE /:bs/tables/:table":                         {"table.deleted", tables, "table", "table"},
	"POST /:bs/tables/:table/columns":                   {"column.created", tables, "table", "table"},
	"PATCH /:bs/tables/:table/columns/:column":          {"column.changed", tables, "column", "column"},
	"DELETE /:bs/tables/:table/columns/:column":         {"column.deleted", tables, "column", "column"},
	"POST /:bs/tables/:table/constraints":               {"constraint.created", tables, "table", "table"},
	"PUT /:bs/tables/:table/constraints/:constraint":    {"constraint.changed", tables, "constraint", "constraint"},
	"DELETE /:bs/tables/:table/constraints/:constraint": {"constraint.deleted", tables, "constraint", "constraint"},
	"PUT /:bs/tables/:table/primary-key":                {"primary_key.changed", tables, "table", "table"},
}

// DB is the part of the database the log uses
type DB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Log writes the audit records of one schema
type Log struct {
	db    DB
	table string
}

// New returns the log; nil without a database
func New(db DB, schemaName string) *Log {
	return &Log{db: db, table: tenant.GlobalAuditLog{}.TableName(schemaName)}
}

// Middleware records the calls of the routes in Events that changed something. A nil log records nothing.
func (l *Log) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if l == nil || c.Request.Method == http.MethodGet {
			c.Next()
			return
		}
		event, ok := Events[c.Request.Method+" "+strings.TrimPrefix(c.FullPath(), "/api/v1")]
		if !ok {
			c.Next()
			return
		}
		body := peekBody(c.Request)
		c.Next()
		if status := c.Writer.Status(); status >= 200 && status < 300 {
			l.record(c, event, body)
		}
	}
}

func (l *Log) record(c *gin.Context, e Event, body any) {
	data := map[string]any{}
	if body != nil {
		data["request"] = body
	}
	params := map[string]string{}
	for _, p := range c.Params {
		params[p.Key] = clip(p.Value)
	}
	if len(params) > 0 {
		data["path"] = params
	}
	for field, key := range map[string]string{"api_key_id": KeyID, "app_user_id": AppUserID, "base_id": BaseID} {
		if v := c.GetString(key); v != "" {
			data[field] = v
		}
	}
	raw, _ := json.Marshal(data)
	// The change is saved already, so the record is written even when the caller has gone
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
	defer cancel()
	_, err := l.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (id, user_id, event_type, event_category, resource_type, resource_id, ip_address, user_agent, request_id, event_data, created_time)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, (now() AT TIME ZONE 'UTC'))`, l.table),
		uuid.NewString(), asUUID(c.GetString("user_id")), e.Type, e.Category, e.Resource, asUUID(c.Param(e.Param)),
		c.ClientIP(), clip(c.Request.UserAgent()), c.Writer.Header().Get("X-Request-Id"), string(raw))
	if err != nil {
		logger.Get().Error().Err(err).Str("event", e.Type).Msg("audit record not saved")
	}
}

// asUUID is the ID, or nil (NULL) for anything else; path keeps the value as it was
func asUUID(id string) any {
	if uuid.Validate(id) != nil {
		return nil
	}
	return id
}

// StartCleanup deletes records older than 90 days, now and then once a day
func (l *Log) StartCleanup(ctx context.Context) {
	go func() {
		tick := time.NewTicker(24 * time.Hour)
		defer tick.Stop()
		for {
			if err := l.deleteOld(ctx); err != nil && ctx.Err() == nil {
				logger.Get().Warn().Err(err).Msg("old audit records not deleted")
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

func (l *Log) deleteOld(ctx context.Context) error {
	_, err := l.db.ExecContext(ctx, fmt.Sprintf(
		`DELETE FROM %s WHERE created_time < (now() AT TIME ZONE 'UTC') - $1 * interval '1 second'`, l.table), int64(retention.Seconds()))
	return err
}

// peekBody reads a small JSON body and puts it back for the handler; nil for anything else
func peekBody(r *http.Request) any {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Body == nil || r.ContentLength == 0 || r.ContentLength > maxBody || (kind != "" && kind != "application/json") {
		return nil
	}
	head, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), r.Body), r.Body}
	if err != nil || len(head) > maxBody {
		return nil
	}
	var v any
	if json.Unmarshal(head, &v) != nil {
		return nil
	}
	return clean(v)
}

// clean shortens long texts and hides values that must never be stored
func clean(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, item := range v {
			if isSecret(k) {
				v[k] = "[hidden]"
				continue
			}
			v[k] = clean(item)
		}
		return v
	case []any:
		for i := range v {
			v[i] = clean(v[i])
		}
		return v
	case string:
		return clip(v)
	}
	return v
}

func isSecret(key string) bool {
	key = strings.ToLower(key)
	for _, word := range []string{"password", "secret", "token", "credential"} {
		if strings.Contains(key, word) {
			return true
		}
	}
	return false
}

func clip(s string) string {
	if r := []rune(s); len(r) > maxText {
		return string(r[:maxText]) + "…"
	}
	return s
}
