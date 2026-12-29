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
	"net/http"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

// Settings moved from each base to the workspace: allowed origins, default roles, and whether Anonymous rules
// also apply to signed-in users. Until an owner saves them for the workspace (columns NULL), each base keeps
// its own, so the release changes nobody's access. Redirect addresses stay per base: each app has its own.

// sharedRow holds the workspace's values; nil: not saved for the workspace
type sharedRow struct {
	origins      *[]string
	defaultRoles *[]string
	anonymous    *bool
}

// saved: the workspace's values apply to every base. The three are saved together.
func (r sharedRow) saved() bool {
	return r.origins != nil && r.defaultRoles != nil && r.anonymous != nil
}

func (st *store) sharedSettings(ctx context.Context, workspaceID string) (sharedRow, error) {
	var origins, roles sql.NullString
	var anonymous sql.NullBool
	err := st.db.QueryRow(fmt.Sprintf(
		`SELECT allowed_origins::text, default_roles::text, anonymous_for_signed_in FROM %s WHERE workspace_id = $1`,
		st.t("workspace_auth_settings")), workspaceID).Scan(&origins, &roles, &anonymous)
	if errors.Is(err, sql.ErrNoRows) {
		return sharedRow{}, nil
	}
	if err != nil {
		return sharedRow{}, app_errors.LogDatabaseError(err, "failed to read the workspace's shared login settings")
	}
	out := sharedRow{}
	if origins.Valid {
		list := []string{}
		_ = json.Unmarshal([]byte(origins.String), &list)
		out.origins = &list
	}
	if roles.Valid {
		list := []string{}
		_ = json.Unmarshal([]byte(roles.String), &list)
		out.defaultRoles = &list
	}
	if anonymous.Valid {
		out.anonymous = &anonymous.Bool
	}
	return out, nil
}

// saveSharedSettings saves the three. A workspace without a settings row is from before App access: every_app.
func (st *store) saveSharedSettings(ctx context.Context, workspaceID string, v sharedRow) error {
	origins, _ := json.Marshal(*v.origins)
	roles, _ := json.Marshal(*v.defaultRoles)
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (workspace_id, app_access, allowed_origins, default_roles, anonymous_for_signed_in)
		 VALUES ($1, '%s', $2::jsonb, $3::jsonb, $4)
		 ON CONFLICT (workspace_id) DO UPDATE SET allowed_origins = EXCLUDED.allowed_origins,
		   default_roles = EXCLUDED.default_roles, anonymous_for_signed_in = EXCLUDED.anonymous_for_signed_in,
		   last_modified_time = now()`, st.t("workspace_auth_settings"), AppAccessEveryApp),
		workspaceID, string(origins), string(roles), *v.anonymous)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save the workspace's shared login settings")
	}
	return nil
}

// effectiveBaseSettings is what applies to a base's requests: its own redirect addresses, and the workspace's
// origins, default roles and Anonymous setting once saved there, else its own
func (st *store) effectiveBaseSettings(ctx context.Context, baseID string) (dto.BaseLoginSettings, error) {
	out := dto.BaseLoginSettings{RedirectURLs: []string{}, AllowedOrigins: []string{}, DefaultRoles: []string{}, AnonymousForSignedIn: true}
	var redirects, origins, roles []byte
	err := st.db.QueryRow(fmt.Sprintf(
		`SELECT COALESCE(s.redirect_urls, '[]'::jsonb)::text,
		        COALESCE(w.allowed_origins, s.allowed_origins, '[]'::jsonb)::text,
		        COALESCE(w.default_roles, s.default_roles, '[]'::jsonb)::text,
		        COALESCE(w.anonymous_for_signed_in, s.anonymous_for_signed_in, true)
		 FROM %s x
		 LEFT JOIN %s s ON s.base_id = x.id::text
		 LEFT JOIN %s w ON w.workspace_id = x.workspace_id::text
		 WHERE x.id::text = $1`, st.t("bases"), st.t("base_auth_settings"), st.t("workspace_auth_settings")), baseID).
		Scan(&redirects, &origins, &roles, &out.AnonymousForSignedIn)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, app_errors.LogDatabaseError(err, "failed to read base login settings")
	}
	_ = json.Unmarshal(redirects, &out.RedirectURLs)
	_ = json.Unmarshal(origins, &out.AllowedOrigins)
	_ = json.Unmarshal(roles, &out.DefaultRoles)
	return out, nil
}

// proposedShared is what saving for the workspace would set while each base keeps its own: every base's
// origins (none, so every origin, if a base that is on has none), the default roles every base has, and
// Anonymous for signed-in users only if every base has it. Nobody gains access by saving it unchanged.
func (st *store) proposedShared(ctx context.Context, workspaceID string) (sharedRow, error) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT COALESCE(s.allowed_origins, '[]'::jsonb)::text, COALESCE(s.default_roles, '[]'::jsonb)::text,
		        COALESCE(s.anonymous_for_signed_in, true)
		 FROM %s a LEFT JOIN %s s ON s.base_id = a.base_id
		 WHERE a.workspace_id = $1 AND a.status = '%s'`,
		st.t("base_auth_app"), st.t("base_auth_settings"), tenant.AppAuthStatusOn), workspaceID)
	if err != nil {
		return sharedRow{}, app_errors.LogDatabaseError(err, "failed to read the bases' login settings")
	}
	defer rows.Close()
	origins, roles, anonymous := []string{}, []string{}, true
	anyOpen, first := false, true
	for rows.Next() {
		var o, r []byte
		var a bool
		if err := rows.Scan(&o, &r, &a); err != nil {
			return sharedRow{}, app_errors.LogDatabaseError(err, "failed to read a base's login settings")
		}
		var baseOrigins, baseRoles []string
		_ = json.Unmarshal(o, &baseOrigins)
		_ = json.Unmarshal(r, &baseRoles)
		if len(baseOrigins) == 0 {
			anyOpen = true
		}
		for _, x := range baseOrigins {
			origins = appendOnce(origins, x)
		}
		if first {
			roles = append(roles, baseRoles...)
			first = false
		} else {
			roles = common(roles, baseRoles)
		}
		anonymous = anonymous && a
	}
	if err := rows.Err(); err != nil {
		return sharedRow{}, app_errors.LogDatabaseError(err, "failed to read the bases' login settings")
	}
	if anyOpen {
		origins = []string{}
	}
	return sharedRow{origins: &origins, defaultRoles: &roles, anonymous: &anonymous}, nil
}

// common is the members of a that b has too
func common(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	out := []string{}
	for _, x := range a {
		if in[x] {
			out = append(out, x)
		}
	}
	return out
}

// fillShared puts the shared settings, saved or proposed, on the screen's answer
func (st *store) fillShared(ctx context.Context, workspaceID string, out *dto.WorkspaceLoginSettings) error {
	shared, err := st.sharedSettings(ctx, workspaceID)
	if err != nil {
		return err
	}
	out.SharedSaved = shared.saved()
	if !out.SharedSaved {
		if shared, err = st.proposedShared(ctx, workspaceID); err != nil {
			return err
		}
	}
	out.AllowedOrigins, out.DefaultRoles, out.AnonymousForSignedIn = *shared.origins, *shared.defaultRoles, *shared.anonymous
	return nil
}

// saveShared saves the three settings sent, with the values shown for the ones left out
func (s *service) saveShared(ctx context.Context, st *store, workspaceID string, req dto.UpdateWorkspaceLoginSettings, current dto.WorkspaceLoginSettings) error {
	if req.AllowedOrigins == nil && req.DefaultRoles == nil && req.AnonymousForSignedIn == nil {
		return nil
	}
	origins, roles, anonymous := current.AllowedOrigins, current.DefaultRoles, current.AnonymousForSignedIn
	var err error
	if req.AllowedOrigins != nil {
		if origins, err = cleanURLs(*req.AllowedOrigins, true); err != nil {
			return err
		}
	}
	if req.DefaultRoles != nil {
		if _, err := s.rolesScope(ctx, st, workspaceID); err != nil {
			return err
		}
		for _, r := range *req.DefaultRoles {
			if isReservedRole(r) {
				return refused(http.StatusBadRequest, "builtin_role", "Only your own roles can be default roles.")
			}
		}
		if err := s.checkWorkspaceRoles(ctx, st, workspaceID, *req.DefaultRoles); err != nil {
			return err
		}
		roles = []string{}
		for _, r := range *req.DefaultRoles {
			roles = appendOnce(roles, r)
		}
	}
	if req.AnonymousForSignedIn != nil {
		anonymous = *req.AnonymousForSignedIn
	}
	if origins == nil {
		origins = []string{}
	}
	if roles == nil {
		roles = []string{}
	}
	return st.saveSharedSettings(ctx, workspaceID, sharedRow{origins: &origins, defaultRoles: &roles, anonymous: &anonymous})
}

// GetWorkspaceLoginSettings returns the workspace's Login settings
func (s *service) GetWorkspaceLoginSettings(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceLoginSettings, error) {
	return s.workspaceLoginSettings(ctx, newStore(s.db, schemaName), workspaceID)
}

// ---- Status ----

// WorkspaceState tells whether the workspace's app login is on
func (s *service) WorkspaceState(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceAppState, error) {
	realm, _, err := newStore(s.db, schemaName).realm(ctx, workspaceID)
	if err != nil {
		return dto.WorkspaceAppState{}, err
	}
	return dto.WorkspaceAppState{Configured: s.auth != nil && s.auth.Configured(), State: orOff(realm.Status)}, nil
}

// WorkspaceStatus returns the workspace's app login and each base's API and app login
func (s *service) WorkspaceStatus(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceAppAuth, error) {
	st := newStore(s.db, schemaName)
	out := dto.WorkspaceAppAuth{
		WorkspaceID: workspaceID, WorkspaceTitle: st.workspaceTitle(ctx, workspaceID),
		Configured: s.auth != nil && s.auth.Configured(), State: tenant.AppAuthStatusOff, Bases: []dto.WorkspaceBase{},
	}
	realm, found, err := st.realm(ctx, workspaceID)
	if err != nil {
		return dto.WorkspaceAppAuth{}, err
	}
	if found {
		out.State, out.RealmID = orOff(realm.Status), realm.PublicID
		if realm.Status == tenant.AppAuthStatusFailed {
			out.LastError = realm.LastError
		}
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT b.id::text, b.title, COALESCE(api.enabled, false), COALESCE(a.status, '%s')
		 FROM %s b
		 LEFT JOIN %s api ON api.base_id = b.id::text
		 LEFT JOIN %s a ON a.base_id = b.id::text
		 WHERE b.workspace_id::text = $1 AND COALESCE(b.status, 'active') = 'active'
		 ORDER BY b.title, b.id`, tenant.AppAuthStatusOff, st.t("bases"), st.t("base_api"), st.t("base_auth_app")), workspaceID)
	if err != nil {
		return dto.WorkspaceAppAuth{}, app_errors.LogDatabaseError(err, "failed to list the workspace's bases")
	}
	defer rows.Close()
	for rows.Next() {
		var b dto.WorkspaceBase
		var appStatus string
		if err := rows.Scan(&b.BaseID, &b.Title, &b.APIOn, &appStatus); err != nil {
			return dto.WorkspaceAppAuth{}, app_errors.LogDatabaseError(err, "failed to read a base of the workspace")
		}
		// App login is on only while the base API is on too, as on the base's Overview
		b.AppLogin = orOff(appStatus)
		if b.AppLogin == tenant.AppAuthStatusOn && !b.APIOn {
			b.AppLogin = tenant.AppAuthStatusOff
		}
		out.Bases = append(out.Bases, b)
	}
	return out, rows.Err()
}
