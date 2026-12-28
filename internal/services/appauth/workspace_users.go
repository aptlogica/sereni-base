// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"net/http"
	"strings"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// App users seen from the workspace: one list of roles for every app, and what a user can do in each base.

// appsFor is the workspace's apps named by baseIDs, or every app when none are named
func appsFor(apps []workspaceApp, baseIDs []string) ([]workspaceApp, error) {
	if len(baseIDs) == 0 {
		return apps, nil
	}
	byID := map[string]workspaceApp{}
	for _, a := range apps {
		byID[a.BaseID] = a
	}
	out := make([]workspaceApp, 0, len(baseIDs))
	seen := map[string]bool{}
	for _, id := range baseIDs {
		a, ok := byID[id]
		if !ok {
			return nil, refused(http.StatusBadRequest, "app_not_found", "One of the bases is not in this workspace, or its API is off.")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, a)
		}
	}
	return out, nil
}

// SetWorkspaceUserRoles makes the user's roles exactly the list given, in every app or in the apps named. The
// roles in the other apps don't change.
func (s *service) SetWorkspaceUserRoles(ctx context.Context, schemaName, workspaceID, userID string, req dto.WorkspaceUserRolesRequest) (dto.AppUserDetail, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, "")
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	if err := s.importRoles(ctx, st, workspaceID, scope.realm); err != nil {
		return dto.AppUserDetail{}, err
	}
	if err := s.checkWorkspaceRoles(ctx, st, workspaceID, req.Roles); err != nil {
		return dto.AppUserDetail{}, err
	}
	all, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	apps, err := appsFor(all, req.BaseIDs)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	held, err := s.auth.GetUserRoles(ctx, scope.realm, userID)
	if err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	for _, a := range apps {
		current, _ := splitAccess(held.ApplicationRoles[a.ClientID])
		if err := s.applyRoles(ctx, scope.realm, a.ClientID, userID, current, req.Roles); err != nil {
			return dto.AppUserDetail{}, authError(err)
		}
	}
	return s.userDetail(ctx, scope, userID)
}

// UserSummary says, per app of the workspace, whether the user may use it and how many tables the rules of their
// roles let them read and write. Built-in Authenticated counts, and Anonymous where it applies to signed-in users.
func (s *service) UserSummary(ctx context.Context, schemaName, workspaceID, userID string) ([]dto.AppUserBaseSummary, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, "")
	if err != nil {
		return nil, err
	}
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	setting, err := st.appAccess(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	held, err := s.auth.GetUserRoles(ctx, scope.realm, userID)
	if err != nil {
		return nil, authError(err)
	}
	out := make([]dto.AppUserBaseSummary, 0, len(apps))
	for _, a := range apps {
		custom, access := splitAccess(held.ApplicationRoles[a.ClientID])
		sum := dto.AppUserBaseSummary{BaseID: a.BaseID, Title: a.Title, Roles: custom}
		switch setting {
		case AppAccessEveryApp:
			sum.Access = true
		case AppAccessWithRole:
			sum.Access = access || len(custom) > 0
		default:
			sum.Access = access
		}
		settings, err := st.effectiveBaseSettings(ctx, a.BaseID)
		if err != nil {
			return nil, err
		}
		roles := append([]string{RoleAuthenticated}, custom...)
		if settings.AnonymousForSignedIn {
			roles = append(roles, RoleAnonymous)
		}
		grants := map[string]bool{}
		for _, r := range roles {
			list, err := s.auth.ListRoleGrants(ctx, scope.realm, a.ClientID, r)
			if sereniauth.IsCode(err, sereniauth.CodeRoleNotFound) {
				continue
			}
			if err != nil {
				return nil, authError(err)
			}
			for _, g := range list {
				grants[g.Name] = true
			}
		}
		tables, err := st.tables(ctx, a.BaseID)
		if err != nil {
			return nil, err
		}
		for _, t := range tables {
			resource, ok := GrantResource(t.Alias)
			if !ok {
				continue
			}
			cell := cellOf(grants, resource)
			switch {
			case cell.Write != ScopeNone && cell.Read != ScopeNone:
				sum.ReadWrite++
			case cell.Read != ScopeNone:
				sum.ReadOnly++
			default:
				continue
			}
			sum.Own = sum.Own || cell.Read == ScopeOwn || cell.Write == ScopeOwn
		}
		out = append(out, sum)
	}
	return out, nil
}

// linkBaseFor is the base whose first redirect address email links point to, when none was named: the first of
// the bases given that has one, else the first app of the workspace that has one
func (s *service) linkBaseFor(ctx context.Context, st *store, workspaceID string, prefer []string) (string, error) {
	apps, err := st.workspaceApps(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	ordered := []string{}
	for _, id := range prefer {
		ordered = appendOnce(ordered, id)
	}
	for _, a := range apps {
		ordered = appendOnce(ordered, a.BaseID)
	}
	for _, id := range ordered {
		v, err := st.baseLoginSettings(ctx, id)
		if err != nil {
			return "", err
		}
		if len(v.RedirectURLs) > 0 {
			return v.RedirectURLs[0], nil
		}
	}
	return "", refused(http.StatusConflict, "no_redirect_address",
		"Add an allowed redirect address to one of the apps in Login settings first: email links point there.")
}

// rolesEverywhere is the user's custom roles in any app, sorted
func rolesEverywhere(held sereniauth.UserRoles, apps []workspaceApp) []string {
	set := map[string]bool{}
	for _, a := range apps {
		custom, _ := splitAccess(held.ApplicationRoles[a.ClientID])
		for _, r := range custom {
			set[r] = true
		}
	}
	out := sortedKeys(set)
	if len(out) == 0 {
		return nil
	}
	return out
}

// trimmedIDs drops empty IDs
func trimmedIDs(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out = appendOnce(out, id)
		}
	}
	return out
}
