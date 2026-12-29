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
		sum := dto.AppUserBaseSummary{BaseID: a.BaseID, Title: a.Title, Roles: custom, Access: hasAppAccess(setting, access, custom)}
		settings, err := st.effectiveBaseSettings(ctx, a.BaseID)
		if err != nil {
			return nil, err
		}
		roles := append([]string{RoleAuthenticated}, custom...)
		if settings.AnonymousForSignedIn {
			roles = append(roles, RoleAnonymous)
		}
		grants, err := s.grantsOf(ctx, scope.realm, a.ClientID, roles)
		if err != nil {
			return nil, authError(err)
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

// hasAppAccess applies the workspace's App access setting to what a user holds in one app
func hasAppAccess(setting string, access bool, custom []string) bool {
	switch setting {
	case AppAccessEveryApp:
		return true
	case AppAccessWithRole:
		return access || len(custom) > 0
	}
	return access
}

// EmailLinks lists the apps with a redirect address: the base's own, or those of the workspace. With a user, the
// apps they have access to come first.
func (s *service) EmailLinks(ctx context.Context, schemaName, workspaceID, baseID, userID string) ([]dto.EmailLinkApp, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, baseID)
	if err != nil {
		return nil, err
	}
	return s.emailLinks(ctx, st, scope, userID)
}

func (s *service) emailLinks(ctx context.Context, st *store, scope usersScope, userID string) ([]dto.EmailLinkApp, error) {
	var apps []workspaceApp
	if scope.base != nil {
		apps = []workspaceApp{{BaseID: scope.base.base.ID, Title: scope.base.base.Title, ClientID: scope.base.clientID}}
	} else {
		var err error
		if apps, err = st.workspaceApps(ctx, scope.workspaceID); err != nil {
			return nil, err
		}
	}
	setting := AppAccessEveryApp
	var held sereniauth.UserRoles
	if userID != "" {
		var err error
		if setting, err = st.appAccess(ctx, scope.workspaceID); err != nil {
			return nil, err
		}
		if held, err = s.auth.GetUserRoles(ctx, scope.realm, userID); err != nil {
			return nil, authError(err)
		}
	}
	first, rest := []dto.EmailLinkApp{}, []dto.EmailLinkApp{}
	for _, a := range apps {
		v, err := st.baseLoginSettings(ctx, a.BaseID)
		if err != nil {
			return nil, err
		}
		if len(v.RedirectURLs) == 0 {
			continue
		}
		custom, access := splitAccess(held.ApplicationRoles[a.ClientID])
		link := dto.EmailLinkApp{BaseID: a.BaseID, Title: a.Title, URL: v.RedirectURLs[0], Access: hasAppAccess(setting, access, custom)}
		if link.Access {
			first = append(first, link)
		} else {
			rest = append(rest, link)
		}
	}
	return append(first, rest...), nil
}

// linkFor is the address an email to an existing user opens: of the app asked for, or the first of emailLinks
func (s *service) linkFor(ctx context.Context, st *store, scope usersScope, userID, linkBaseID string) (string, error) {
	if scope.base != nil && (linkBaseID == "" || linkBaseID == scope.base.base.ID) {
		return s.linkBase(ctx, st, scope)
	}
	links, err := s.emailLinks(ctx, st, scope, userID)
	if err != nil {
		return "", err
	}
	for _, l := range links {
		if linkBaseID == "" || l.BaseID == linkBaseID {
			return l.URL, nil
		}
	}
	return "", errNoLinkAddress(linkBaseID != "")
}

// inviteLinkBase is linkFor for a user who is being added
func (s *service) inviteLinkBase(ctx context.Context, st *store, scope usersScope, req dto.CreateAppUserRequest) (string, error) {
	if req.LinkBaseID != "" {
		return s.linkFor(ctx, st, scope, "", req.LinkBaseID)
	}
	return s.linkBase(ctx, st, scope, req.BaseIDs...)
}

func errNoLinkAddress(chosen bool) error {
	if chosen {
		return refused(http.StatusConflict, "no_redirect_address", "The app chosen for the link has no redirect address. Add one in its Login settings, or choose another app.")
	}
	return refused(http.StatusConflict, "no_redirect_address",
		"Add an allowed redirect address to one of the apps in Login settings first: email links point there.")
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
	return "", errNoLinkAddress(false)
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
