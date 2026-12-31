// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// Roles once per workspace. workspace_app_role is the list of roles; each app (a base's application in
// sereni-auth) holds a copy of every role, with that base's own rules. Create, rename and delete run on every
// app; an app that fails shows the role as missing there, and Sync adds it without rules.
//
// The first time a workspace's roles are read, the roles of its bases are copied in (one list, by name; the
// oldest base's description wins), and every app gets the roles it lacks, without rules: nobody gains access.

// maxRequiredRoles is how many roles sereni-auth's verify-token takes in required_roles. "Only apps where the
// user has a role" sends app-access and every workspace role, so it allows one role fewer.
const maxRequiredRoles = 20

type workspaceRoleRow struct {
	Name, Description string
}

func (st *store) workspaceRoles(ctx context.Context, workspaceID string) ([]workspaceRoleRow, error) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT name, COALESCE(description, '') FROM %s WHERE workspace_id = $1 ORDER BY lower(name), name`,
		st.t("workspace_app_role")), workspaceID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to list the workspace's app roles")
	}
	defer rows.Close()
	out := []workspaceRoleRow{}
	for rows.Next() {
		var r workspaceRoleRow
		if err := rows.Scan(&r.Name, &r.Description); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read an app role")
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// workspaceRoleNames is the names alone, for verify-token's required_roles
func (st *store) workspaceRoleNames(ctx context.Context, workspaceID string) ([]string, error) {
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(roles))
	for i, r := range roles {
		out[i] = r.Name
	}
	return out, nil
}

func (st *store) insertWorkspaceRole(ctx context.Context, workspaceID, name, description string) error {
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (workspace_id, name, description) VALUES ($1, $2, NULLIF($3, ''))
		 ON CONFLICT (workspace_id, name) DO NOTHING`, st.t("workspace_app_role")), workspaceID, name, description)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save an app role")
	}
	return nil
}

func (st *store) updateWorkspaceRole(ctx context.Context, workspaceID, name, newName, description string) error {
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET name = $3, description = NULLIF($4, ''), last_modified_time = now()
		 WHERE workspace_id = $1 AND name = $2`, st.t("workspace_app_role")), workspaceID, name, newName, description)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to change an app role")
	}
	return nil
}

func (st *store) deleteWorkspaceRole(ctx context.Context, workspaceID, name string) error {
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE workspace_id = $1 AND name = $2`,
		st.t("workspace_app_role")), workspaceID, name)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to delete an app role")
	}
	return nil
}

func (st *store) rolesImported(ctx context.Context, workspaceID string) (bool, error) {
	var done bool
	err := st.db.QueryRow(fmt.Sprintf(`SELECT roles_imported FROM %s WHERE workspace_id = $1`,
		st.t("workspace_auth_settings")), workspaceID).Scan(&done)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, app_errors.LogDatabaseError(err, "failed to read whether the workspace's roles were copied")
	}
	return done, nil
}

// setRolesImported marks the copy done. A workspace without a settings row is from before App access, so its
// new row keeps every_app.
func (st *store) setRolesImported(ctx context.Context, workspaceID string) error {
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (workspace_id, app_access, roles_imported) VALUES ($1, '%s', true)
		 ON CONFLICT (workspace_id) DO UPDATE SET roles_imported = true, last_modified_time = now()`,
		st.t("workspace_auth_settings"), AppAccessEveryApp), workspaceID)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save that the workspace's roles were copied")
	}
	return nil
}

// appsByAge lists the workspace's apps, oldest base first
func (st *store) appsByAge(ctx context.Context, workspaceID string) ([]workspaceApp, error) {
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT a.base_id, b.title, a.client_id FROM %s a JOIN %s b ON b.id::text = a.base_id
		 WHERE a.workspace_id = $1 AND a.status = '%s' AND COALESCE(b.status, 'active') = 'active'
		 ORDER BY b.created_time, a.base_id`, st.t("base_auth_app"), st.t("bases"), tenant.AppAuthStatusOn), workspaceID)
	if err != nil {
		return nil, app_errors.LogDatabaseError(err, "failed to list the workspace's apps")
	}
	defer rows.Close()
	var out []workspaceApp
	for rows.Next() {
		var a workspaceApp
		if err := rows.Scan(&a.BaseID, &a.Title, &a.ClientID); err != nil {
			return nil, app_errors.LogDatabaseError(err, "failed to read an app of the workspace")
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// customRoles is an app's roles without the built-in ones and app-access
func customRoles(roles []sereniauth.Role) []sereniauth.Role {
	out := roles[:0:0]
	for _, r := range roles {
		if !isReservedRole(r.Name) {
			out = append(out, r)
		}
	}
	return out
}

// importRoles copies the roles of the workspace's bases into its list, once. A base that can't be read stops
// it: it is tried again on the next read, so no base's roles are left out.
func (s *service) importRoles(ctx context.Context, st *store, workspaceID, realm string) error {
	done, err := st.rolesImported(ctx, workspaceID)
	if err != nil || done {
		return err
	}
	apps, err := st.appsByAge(ctx, workspaceID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, a := range apps {
		roles, err := s.auth.ListApplicationRoles(ctx, realm, a.ClientID)
		if err != nil {
			return authError(err)
		}
		for _, r := range customRoles(roles) {
			if seen[strings.ToLower(r.Name)] {
				continue // the oldest base's description is kept
			}
			seen[strings.ToLower(r.Name)] = true
			if err := st.insertWorkspaceRole(ctx, workspaceID, r.Name, r.Description); err != nil {
				return err
			}
		}
	}
	if err := st.setRolesImported(ctx, workspaceID); err != nil {
		return err
	}
	// Every app gets the roles it lacks; one that fails shows them as missing
	_, err = s.syncRoles(ctx, st, workspaceID, realm)
	return err
}

// syncRoles adds every workspace role an app lacks, without rules, and says which apps could not be reached
func (s *service) syncRoles(ctx context.Context, st *store, workspaceID, realm string) ([]dto.RoleBase, error) {
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	failed := []dto.RoleBase{}
	for _, a := range apps {
		if err := s.copyRoles(ctx, realm, a.ClientID, roles); err != nil {
			logger.Get().Error().Err(err).Str("base_id", a.BaseID).Msg("could not copy the workspace's roles to an app")
			failed = append(failed, dto.RoleBase{BaseID: a.BaseID, Title: a.Title})
		}
	}
	return failed, nil
}

// copyRoles creates the roles an app lacks; ones it has already count as done
func (s *service) copyRoles(ctx context.Context, realm, clientID string, roles []workspaceRoleRow) error {
	have, err := s.auth.ListApplicationRoles(ctx, realm, clientID)
	if err != nil {
		return err
	}
	held := map[string]bool{}
	for _, r := range have {
		held[r.Name] = true
	}
	for _, r := range roles {
		if held[r.Name] {
			continue
		}
		if err := s.auth.CreateApplicationRole(ctx, realm, clientID, r.Name, r.Description); err != nil &&
			!sereniauth.IsCode(err, sereniauth.CodeRoleExists) {
			return err
		}
	}
	return nil
}

// copyWorkspaceRoles gives a new app the workspace's roles, when the workspace has its list already. A failure
// is logged: the roles screen shows the roles as missing there, and Sync adds them.
func (s *service) copyWorkspaceRoles(ctx context.Context, st *store, workspaceID, realm, clientID string) {
	done, err := st.rolesImported(ctx, workspaceID)
	if err != nil || !done {
		return // the first read of the roles copies them to every app, this one included
	}
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err == nil {
		err = s.copyRoles(ctx, realm, clientID, roles)
	}
	if err != nil {
		logger.Get().Error().Err(err).Str("client_id", clientID).Msg("could not give a new app the workspace's roles")
	}
}

// rolesScope is the workspace's realm, after its roles were copied in
func (s *service) rolesScope(ctx context.Context, st *store, workspaceID string) (string, error) {
	realm, err := s.workspaceRealm(ctx, st, workspaceID)
	if err != nil {
		return "", err
	}
	return realm, s.importRoles(ctx, st, workspaceID, realm)
}

// ListWorkspaceRoles returns the workspace's roles and, for each, the apps that lack it
func (s *service) ListWorkspaceRoles(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceRoles, error) {
	st := newStore(s.db, schemaName)
	realm, err := s.rolesScope(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	return s.workspaceRolesOf(ctx, st, workspaceID, realm)
}

func (s *service) workspaceRolesOf(ctx context.Context, st *store, workspaceID, realm string) (dto.WorkspaceRoles, error) {
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	shared, err := st.sharedSettings(ctx, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	defaults := map[string]bool{}
	if shared.saved() {
		for _, r := range *shared.defaultRoles {
			defaults[r] = true
		}
	}
	out := dto.WorkspaceRoles{Roles: make([]dto.WorkspaceRole, len(roles)), Apps: []dto.RoleBase{}, Unreachable: []dto.RoleBase{}}
	for i, r := range roles {
		out.Roles[i] = dto.WorkspaceRole{Name: r.Name, Description: r.Description, Default: defaults[r.Name], Missing: []dto.RoleBase{}}
	}
	for _, a := range apps {
		base := dto.RoleBase{BaseID: a.BaseID, Title: a.Title}
		out.Apps = append(out.Apps, base)
		have, err := s.auth.ListApplicationRoles(ctx, realm, a.ClientID)
		if err != nil {
			out.Unreachable = append(out.Unreachable, base)
			continue
		}
		held := map[string]bool{}
		for _, h := range have {
			held[h.Name] = true
		}
		for i := range out.Roles {
			if !held[out.Roles[i].Name] {
				out.Roles[i].Missing = append(out.Roles[i].Missing, base)
			}
		}
	}
	return out, nil
}

// findRole returns the role of the list with this name; with fold, ignoring case
func findRole(roles []workspaceRoleRow, name string, fold bool) (workspaceRoleRow, bool) {
	for _, r := range roles {
		if r.Name == name || (fold && strings.EqualFold(r.Name, name)) {
			return r, true
		}
	}
	return workspaceRoleRow{}, false
}

// CreateWorkspaceRole adds a role to the workspace and to every app, without rules
func (s *service) CreateWorkspaceRole(ctx context.Context, schemaName, workspaceID string, req dto.CreateAppRoleRequest) (dto.WorkspaceRoles, error) {
	req.Name = strings.TrimSpace(req.Name)
	if err := validRoleName(req.Name); err != nil {
		return dto.WorkspaceRoles{}, err
	}
	st := newStore(s.db, schemaName)
	realm, err := s.rolesScope(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	if err := s.createWorkspaceRole(ctx, st, workspaceID, realm, req); err != nil {
		return dto.WorkspaceRoles{}, err
	}
	return s.workspaceRolesOf(ctx, st, workspaceID, realm)
}

func (s *service) createWorkspaceRole(ctx context.Context, st *store, workspaceID, realm string, req dto.CreateAppRoleRequest) error {
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return err
	}
	if _, found := findRole(roles, req.Name, true); found {
		return refused(http.StatusConflict, "role_exists", "A role with this name already exists.")
	}
	setting, err := st.appAccess(ctx, workspaceID)
	if err != nil {
		return err
	}
	if setting == AppAccessWithRole && len(roles)+1 >= maxRequiredRoles {
		return refused(http.StatusConflict, "too_many_roles", fmt.Sprintf(
			"With App access \"only apps where the user has a role\" a workspace has at most %d roles. Change App access first.",
			maxRequiredRoles-1))
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return err
	}
	for i, a := range apps {
		err := s.auth.CreateApplicationRole(ctx, realm, a.ClientID, req.Name, req.Description)
		switch {
		case err == nil, sereniauth.IsCode(err, sereniauth.CodeRoleExists):
		case i == 0:
			// Nothing changed yet: the request fails, as it did per base
			return roleExistsError(err)
		default:
			logger.Get().Error().Err(err).Str("base_id", a.BaseID).Msg("could not add a role to an app; it shows as missing there")
		}
	}
	return st.insertWorkspaceRole(ctx, workspaceID, req.Name, req.Description)
}

// UpdateWorkspaceRole renames a role and/or changes its description, in the workspace and every app. Users
// keep the role under its new name, and each base its rules.
func (s *service) UpdateWorkspaceRole(ctx context.Context, schemaName, workspaceID, name string, req dto.UpdateAppRoleRequest) (dto.WorkspaceRoles, error) {
	if isReservedRole(name) {
		return dto.WorkspaceRoles{}, refused(http.StatusBadRequest, "builtin_role", "Anonymous and Authenticated can’t be renamed or deleted.")
	}
	if req.ManageUsers != nil || req.ManageBase != nil {
		return dto.WorkspaceRoles{}, refused(http.StatusBadRequest, "management_per_base",
			"What a role can manage is set for each base, in its Roles & rules.")
	}
	st := newStore(s.db, schemaName)
	realm, err := s.rolesScope(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	if err := s.updateWorkspaceRoleIn(ctx, st, workspaceID, realm, name, req); err != nil {
		return dto.WorkspaceRoles{}, err
	}
	return s.workspaceRolesOf(ctx, st, workspaceID, realm)
}

func (s *service) updateWorkspaceRoleIn(ctx context.Context, st *store, workspaceID, realm, name string, req dto.UpdateAppRoleRequest) error {
	if isReservedRole(name) {
		return refused(http.StatusBadRequest, "builtin_role", "Anonymous and Authenticated can’t be renamed or deleted.")
	}
	req.Name = strings.TrimSpace(req.Name)
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return err
	}
	current, found := findRole(roles, name, false)
	if !found {
		return refused(http.StatusNotFound, "role_not_found", fmt.Sprintf("No role %q in this workspace.", name))
	}
	newName := current.Name
	if req.Name != "" && req.Name != name {
		if err := validRoleName(req.Name); err != nil {
			return err
		}
		if other, taken := findRole(roles, req.Name, true); taken && other.Name != name {
			return refused(http.StatusConflict, "role_exists", "A role with this name already exists.")
		}
		newName = req.Name
	}
	description := current.Description
	if req.Description != nil {
		description = *req.Description
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return err
	}
	for i, a := range apps {
		_, err := s.auth.UpdateApplicationRole(ctx, realm, a.ClientID, name, newName, description)
		if sereniauth.IsCode(err, sereniauth.CodeRoleNotFound) {
			// The app never got the role: it gets it now, under the new name
			err = s.auth.CreateApplicationRole(ctx, realm, a.ClientID, newName, description)
			if sereniauth.IsCode(err, sereniauth.CodeRoleExists) {
				err = nil
			}
		}
		switch {
		case err == nil:
		case i == 0:
			return roleExistsError(err)
		default:
			logger.Get().Error().Err(err).Str("base_id", a.BaseID).Msg("could not change a role in an app")
		}
	}
	if err := st.updateWorkspaceRole(ctx, workspaceID, name, newName, description); err != nil {
		return err
	}
	if newName != name {
		return s.renameDefaults(ctx, st, workspaceID, apps, name, newName)
	}
	return nil
}

// DeleteWorkspaceRole deletes a role from the workspace and every app; users lose it, bases its rules
func (s *service) DeleteWorkspaceRole(ctx context.Context, schemaName, workspaceID, name string) (dto.WorkspaceRoles, error) {
	if isReservedRole(name) {
		return dto.WorkspaceRoles{}, refused(http.StatusBadRequest, "builtin_role", "Anonymous and Authenticated can’t be renamed or deleted.")
	}
	st := newStore(s.db, schemaName)
	realm, err := s.rolesScope(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	if err := s.deleteWorkspaceRoleIn(ctx, st, workspaceID, realm, name); err != nil {
		return dto.WorkspaceRoles{}, err
	}
	return s.workspaceRolesOf(ctx, st, workspaceID, realm)
}

func (s *service) deleteWorkspaceRoleIn(ctx context.Context, st *store, workspaceID, realm, name string) error {
	if isReservedRole(name) {
		return refused(http.StatusBadRequest, "builtin_role", "Anonymous and Authenticated can’t be renamed or deleted.")
	}
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return err
	}
	if _, found := findRole(roles, name, false); !found {
		return refused(http.StatusNotFound, "role_not_found", fmt.Sprintf("No role %q in this workspace.", name))
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return err
	}
	for i, a := range apps {
		err := s.auth.DeleteApplicationRole(ctx, realm, a.ClientID, name)
		switch {
		case err == nil, sereniauth.IsCode(err, sereniauth.CodeRoleNotFound):
		case i == 0:
			return authError(err)
		default:
			// The copy stays in that app, outside the list: its users keep it there until it is deleted again
			logger.Get().Error().Err(err).Str("base_id", a.BaseID).Msg("could not delete a role in an app")
		}
	}
	if err := st.deleteWorkspaceRole(ctx, workspaceID, name); err != nil {
		return err
	}
	return s.renameDefaults(ctx, st, workspaceID, apps, name, "")
}

// renameDefaults renames (to "": removes) a role in the default roles of the workspace and of every base
func (s *service) renameDefaults(ctx context.Context, st *store, workspaceID string, apps []workspaceApp, from, to string) error {
	shared, err := st.sharedSettings(ctx, workspaceID)
	if err != nil {
		return err
	}
	if shared.saved() {
		roles := renamed(*shared.defaultRoles, from, to)
		shared.defaultRoles = &roles
		if err := st.saveSharedSettings(ctx, workspaceID, shared); err != nil {
			return err
		}
	}
	for _, a := range apps {
		if err := st.renameDefaultRole(ctx, a.BaseID, from, to); err != nil {
			return err
		}
	}
	return nil
}

func renamed(list []string, from, to string) []string {
	out := []string{}
	for _, r := range list {
		if r == from {
			if to == "" {
				continue
			}
			r = to
		}
		out = appendOnce(out, r)
	}
	return out
}

// SyncWorkspaceRoles adds every role to the apps that lack it, without rules
func (s *service) SyncWorkspaceRoles(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceRoles, error) {
	st := newStore(s.db, schemaName)
	realm, err := s.rolesScope(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceRoles{}, err
	}
	if _, err := s.syncRoles(ctx, st, workspaceID, realm); err != nil {
		return dto.WorkspaceRoles{}, err
	}
	return s.workspaceRolesOf(ctx, st, workspaceID, realm)
}

// checkWorkspaceRoles refuses roles that are not in the workspace's list
func (s *service) checkWorkspaceRoles(ctx context.Context, st *store, workspaceID string, names []string) error {
	if err := checkCustomRoles(names); err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, n := range names {
		if _, found := findRole(roles, n, false); !found {
			return refused(http.StatusBadRequest, "role_not_found", fmt.Sprintf("No role %q in this workspace.", n))
		}
	}
	return nil
}

// checkWithRole lets App access switch to "only apps where the user has a role": the workspace's roles are
// copied in first (they make up required_roles), and there must be few enough for one verify-token call
func (s *service) checkWithRole(ctx context.Context, st *store, workspaceID, realm string) error {
	if err := s.importRoles(ctx, st, workspaceID, realm); err != nil {
		return err
	}
	roles, err := st.workspaceRoles(ctx, workspaceID)
	if err != nil {
		return err
	}
	if len(roles) >= maxRequiredRoles {
		return refused(http.StatusConflict, "too_many_roles", fmt.Sprintf(
			"\"Only apps where the user has a role\" works with at most %d roles, and this workspace has %d. Delete some, or choose another App access.",
			maxRequiredRoles-1, len(roles)))
	}
	return nil
}

// sortedKeys is a set's members, sorted
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
