// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/lib/pq"
)

// Test as user (screen 6). SereniBase asks verify-token as the user (user_id) or as Anonymous, for the
// canonical route of the table and action, exactly as the request check will. The answer names the rule the
// way screens do (role, table, action, scope), never the grant name.

const (
	sampleRows = 5
	// OwnerColumn is the hidden owner field that "Own rows" adds to a table (the base API fills it)
	OwnerColumn = platform.OwnerColumn
)

// testRoute is the request the check is asked about: list records to read, create a record to write
func testRoute(resource, action string) (method, route string) {
	if action == "write" {
		return http.MethodPost, "/tables/" + resource + "/records"
	}
	return http.MethodGet, "/tables/" + resource + "/records"
}

func ruleOf(grant, tableTitle string) dto.AccessRule {
	_, actionScope, _ := strings.Cut(grant, ":")
	action, own := strings.CutSuffix(actionScope, ".own")
	scope := ScopeAll
	if own {
		scope = ScopeOwn
	}
	return dto.AccessRule{Table: tableTitle, Action: action, Scope: scope}
}

func (s *service) TestAccess(ctx context.Context, schemaName, baseID string, req dto.AccessTestRequest) (dto.AccessTestResult, error) {
	if req.Action != "read" && req.Action != "write" {
		return dto.AccessTestResult{}, refused(http.StatusBadRequest, "invalid_action", "The action is read or write.")
	}
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.AccessTestResult{}, err
	}
	tables, err := st.tables(ctx, baseID)
	if err != nil {
		return dto.AccessTestResult{}, err
	}
	var table *tableRow
	for i := range tables {
		if tables[i].ID == req.TableID {
			table = &tables[i]
		}
	}
	if table == nil {
		return dto.AccessTestResult{}, refused(http.StatusNotFound, "table_not_found", "No such table on this base.")
	}
	resource, ok := GrantResource(table.Alias)
	if !ok {
		return dto.AccessTestResult{}, refused(http.StatusBadRequest, "table_name_unsupported", "This table has no access rules.")
	}
	method, route := testRoute(resource, req.Action)
	anonymous := req.UserID == "" || req.UserID == RoleAnonymous

	out := dto.AccessTestResult{Table: table.Title, Action: req.Action, Subject: "Anonymous", WouldAllow: []dto.AccessRule{}}
	var user sereniauth.User
	if !anonymous {
		if user, err = s.auth.GetUser(ctx, ref.realm, req.UserID); err != nil {
			return dto.AccessTestResult{}, authError(err)
		}
		out.Subject = user.Email
	}

	c, err := s.checkerFor(ctx, st, ref)
	if err != nil {
		return dto.AccessTestResult{}, err
	}
	check := func(asAnonymous bool) (sereniauth.Verified, error) {
		v := sereniauth.VerifyRequest{Author: &sereniauth.Author{Type: "grant-meta", Method: method, Route: route}}
		if asAnonymous {
			v.AsRole = RoleAnonymous
		} else {
			v.UserID = req.UserID
		}
		return s.verify(ctx, c, v)
	}

	verified, err := check(anonymous)
	refusal := err
	if noAccess(err) {
		// Final, as for requests: Anonymous rules don't apply to a user without access to the app
		out.Reason = "This user has no access to this app. Give them access in App users, or change App access in Login settings."
		out.NoAppAccess = true
		return out, nil
	}
	if err != nil && !anonymous && isRefusal(err) {
		if settings, serr := st.effectiveBaseSettings(ctx, baseID); serr == nil && settings.AnonymousForSignedIn {
			if v, aerr := check(true); aerr == nil {
				verified, err, out.ViaAnonymous = v, nil, true
			}
		}
	}
	if err != nil {
		if !isRefusal(err) {
			return dto.AccessTestResult{}, authError(err)
		}
		out.Reason = refusalReason(refusal)
		out.WouldAllow = wouldAllow(refusal, resource, req.Action, table.Title)
		if !anonymous {
			out.AllowedRoles = s.rolesHolding(ctx, ref, resource, req.Action)
		}
		return out, nil
	}

	out.Allowed = true
	if verified.MatchedGrant != nil {
		rule := ruleOf(verified.MatchedGrant.Name, table.Title)
		rule.Role = "Anonymous"
		if !anonymous && !out.ViaAnonymous {
			rule.Role = s.roleHolding(ctx, ref, req.UserID, verified.MatchedGrant.Name)
		}
		out.DecidedBy = &rule
	}
	if req.Action == "read" {
		own := out.DecidedBy != nil && out.DecidedBy.Scope == ScopeOwn
		out.Sample, out.SampleNote = s.sample(ctx, schemaName, table.Alias, own, req.UserID)
	}
	return out, nil
}

func isRefusal(err error) bool {
	var apiErr *sereniauth.APIError
	return errors.As(err, &apiErr) && (apiErr.Status == http.StatusForbidden || apiErr.Status == http.StatusUnauthorized)
}

func refusalReason(err error) string {
	switch {
	case sereniauth.IsCode(err, sereniauth.CodeUserDisabled):
		return "This user is blocked."
	case sereniauth.IsCode(err, sereniauth.CodeNoGrantForRoute):
		return "This table’s access rules are not in the login service yet. Sync on Overview."
	}
	return "No rule allows it."
}

// wouldAllow lists the rules that would allow the call: from sereni-auth's required_grants, or the table's
// grants for the action
func wouldAllow(err error, resource, action, title string) []dto.AccessRule {
	var names []string
	var apiErr *sereniauth.APIError
	if errors.As(err, &apiErr) {
		if list, ok := apiErr.Details["required_grants"].([]any); ok {
			for _, g := range list {
				switch v := g.(type) {
				case string:
					names = append(names, v)
				case map[string]any:
					if n, ok := v["name"].(string); ok {
						names = append(names, n)
					}
				}
			}
		}
	}
	if len(names) == 0 {
		names = []string{resource + ":" + action + ".own", resource + ":" + action}
	}
	out := []dto.AccessRule{}
	for _, n := range names {
		if resourceOf(n) == resource {
			out = append(out, ruleOf(n, title))
		}
	}
	return out
}

// roleHolding names the user's role (or Authenticated) that holds the grant
func (s *service) roleHolding(ctx context.Context, ref appRef, userID, grant string) string {
	g, err := s.loadGrid(ctx, ref)
	if err != nil {
		return ""
	}
	roles, err := s.auth.GetUserRoles(ctx, ref.realm, userID)
	if err != nil {
		return ""
	}
	for _, r := range roles.ApplicationRoles[ref.clientID] {
		if g.grants[r.Name][grant] {
			return r.Name
		}
	}
	if g.grants[RoleAuthenticated][grant] {
		return "Authenticated"
	}
	return ""
}

// rolesHolding names the roles people can be given that allow the action on the table, all or own rows
func (s *service) rolesHolding(ctx context.Context, ref appRef, resource, action string) []string {
	g, err := s.loadGrid(ctx, ref)
	if err != nil {
		return nil // only a hint
	}
	var out []string
	for _, r := range g.roles {
		held := g.grants[r.Name]
		if !isBuiltinRole(r.Name) && (held[resource+":"+action] || held[resource+":"+action+".own"]) {
			out = append(out, r.Name)
		}
	}
	return out
}

// sample reads a few rows the subject would see. Own rows need the owner field, which the request check adds.
func (s *service) sample(ctx context.Context, schemaName, alias string, own bool, userID string) ([]map[string]any, string) {
	table := pq.QuoteIdentifier(schemaName) + "." + pq.QuoteIdentifier(alias)
	query := fmt.Sprintf(`SELECT * FROM %s LIMIT %d`, table, sampleRows)
	args := []any{}
	if own {
		var exists bool
		_ = s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 AND column_name = $3)`,
			schemaName, alias, OwnerColumn).Scan(&exists)
		if !exists {
			return nil, "Own rows: this table has no owner field yet, so this user owns no rows."
		}
		query = fmt.Sprintf(`SELECT * FROM %s WHERE %s = $1 LIMIT %d`, table, pq.QuoteIdentifier(OwnerColumn), sampleRows)
		args = append(args, userID)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		app_errors.LogDatabaseError(err, "failed to read sample rows")
		return nil, "Rows could not be read."
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) != nil {
			continue
		}
		row := map[string]any{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				row[c] = string(b)
			} else {
				row[c] = vals[i]
			}
		}
		out = append(out, row)
	}
	if len(out) == 0 {
		return out, "No rows to show."
	}
	return out, ""
}
