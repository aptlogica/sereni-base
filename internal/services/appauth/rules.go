// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// Roles & rules (screens 4 and 4b). Rules are grants held by the base's application roles; SereniBase keeps
// no rule table. A cell of the grid (role × table × read/write) is All rows (<db>:read), Own rows
// (<db>:read.own) or No access (neither).

const (
	RoleAnonymous     = "anonymous"
	RoleAuthenticated = "authenticated"
	ScopeAll          = "all"
	ScopeOwn          = "own"
	ScopeNone         = "none"
	maxRoleName       = 40
)

var roleName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]*$`)

func isBuiltinRole(name string) bool {
	return strings.EqualFold(name, RoleAnonymous) || strings.EqualFold(name, RoleAuthenticated)
}

// validRoleName refuses built-in and Keycloak names, and ":" (kept for grants)
func validRoleName(name string) error {
	lower := strings.ToLower(name)
	switch {
	case name == "" || len(name) > maxRoleName || !roleName.MatchString(name):
		return refused(http.StatusBadRequest, "invalid_role_name",
			fmt.Sprintf("A role name has 1 to %d letters, digits, spaces, _ . or -, and starts with a letter or digit.", maxRoleName))
	case isReservedRole(name), lower == "offline_access", lower == "uma_authorization", strings.HasPrefix(lower, "default-roles-"):
		return refused(http.StatusBadRequest, "reserved_role_name", "This name is kept for a built-in role.")
	}
	return nil
}

// roleExistsError maps sereni-auth's name conflicts to one message
func roleExistsError(err error) error {
	if sereniauth.IsCode(err, sereniauth.CodeRoleExists) || sereniauth.IsCode(err, sereniauth.CodeRoleNameConflict) ||
		sereniauth.IsCode(err, sereniauth.CodeGrantNameConflict) {
		return refused(http.StatusConflict, "role_exists", "A role with this name already exists.")
	}
	return authError(err)
}

// grid holds roles and the grants each holds
type grid struct {
	roles  []sereniauth.Role
	grants map[string]map[string]bool // role → grant names
}

func (s *service) loadGrid(ctx context.Context, ref appRef) (grid, error) {
	all, err := s.auth.ListApplicationRoles(ctx, ref.realm, ref.clientID)
	if err != nil {
		return grid{}, authError(err)
	}
	// app-access holds no rules: it is shown as the user's apps, not as a role
	roles := all[:0:0]
	for _, r := range all {
		if r.Name != RoleAppAccess {
			roles = append(roles, r)
		}
	}
	sort.SliceStable(roles, func(i, j int) bool { return roleOrder(roles[i].Name) < roleOrder(roles[j].Name) ||
		(roleOrder(roles[i].Name) == roleOrder(roles[j].Name) && strings.ToLower(roles[i].Name) < strings.ToLower(roles[j].Name)) })
	g := grid{roles: roles, grants: map[string]map[string]bool{}}
	for _, r := range roles {
		held, err := s.auth.ListRoleGrants(ctx, ref.realm, ref.clientID, r.Name)
		if err != nil {
			return grid{}, authError(err)
		}
		set := map[string]bool{}
		for _, gr := range held {
			set[gr.Name] = true
		}
		g.grants[r.Name] = set
	}
	return g, nil
}

func roleOrder(name string) int {
	switch name {
	case RoleAnonymous:
		return 0
	case RoleAuthenticated:
		return 1
	}
	return 2
}

func cellOf(held map[string]bool, resource string) dto.RuleCell {
	scope := func(action string) string {
		switch {
		case held[resource+":"+action]:
			return ScopeAll
		case held[resource+":"+action+".own"]:
			return ScopeOwn
		}
		return ScopeNone
	}
	return dto.RuleCell{Read: scope("read"), Write: scope("write")}
}

// tablesWithRules counts the tables some role holds a grant on; -1 when sereni-auth cannot be asked
func (s *service) tablesWithRules(ctx context.Context, realm, clientID string) int {
	g, err := s.loadGrid(ctx, appRef{realm: realm, clientID: clientID})
	if err != nil {
		return -1
	}
	resources := map[string]bool{}
	for _, held := range g.grants {
		for name := range held {
			res := resourceOf(name)
			if res != "base" && !strings.HasPrefix(res, folderResourcePrefix) {
				resources[res] = true
			}
		}
	}
	return len(resources)
}

func (s *service) GetRules(ctx context.Context, schemaName, baseID string) (dto.AppRules, error) {
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.AppRules{}, err
	}
	return s.rules(ctx, st, ref)
}

func (s *service) rules(ctx context.Context, st *store, ref appRef) (dto.AppRules, error) {
	g, err := s.loadGrid(ctx, ref)
	if err != nil {
		return dto.AppRules{}, err
	}
	return s.rulesOf(ctx, st, ref, g)
}

// rulesOf builds the grid from roles and grants already read from sereni-auth
func (s *service) rulesOf(ctx context.Context, st *store, ref appRef, g grid) (dto.AppRules, error) {
	app, _, err := st.app(ctx, ref.base.ID)
	if err != nil {
		return dto.AppRules{}, err
	}
	synced := map[string]bool{}
	for _, t := range app.SyncedTables {
		synced[t.ID] = true
	}
	tables, err := st.tables(ctx, ref.base.ID)
	if err != nil {
		return dto.AppRules{}, err
	}
	folders, err := st.folders(ctx, ref.base.ID)
	if err != nil {
		return dto.AppRules{}, err
	}
	settings, err := st.effectiveBaseSettings(ctx, ref.base.ID)
	if err != nil {
		return dto.AppRules{}, err
	}
	defaults := map[string]bool{}
	for _, r := range settings.DefaultRoles {
		defaults[r] = true
	}

	out := dto.AppRules{
		Roles: []dto.AppRole{}, Tables: []dto.RuleTarget{}, Folders: []dto.RuleTarget{},
		Cells: map[string]map[string]dto.RuleCell{}, Folder: map[string]map[string]dto.RuleCell{}, Base: settings,
	}
	for _, r := range g.roles {
		out.Roles = append(out.Roles, dto.AppRole{
			Name: r.Name, Description: r.Description, Builtin: isBuiltinRole(r.Name), Default: defaults[r.Name],
			Rules: len(g.grants[r.Name]), ManageUsers: g.grants[r.Name][ManageUsersGrant],
			ManageBase: g.grants[r.Name][ManageBaseGrant],
		})
		out.Cells[r.Name] = map[string]dto.RuleCell{}
		out.Folder[r.Name] = map[string]dto.RuleCell{}
	}
	for _, t := range tables {
		resource, ok := GrantResource(t.Alias)
		out.Tables = append(out.Tables, dto.RuleTarget{ID: t.ID, Title: t.Title, Supported: ok, Pending: ok && !synced[t.ID]})
		if !ok {
			continue
		}
		for _, r := range g.roles {
			out.Cells[r.Name][t.ID] = cellOf(g.grants[r.Name], resource)
		}
	}
	for _, f := range folders {
		out.Folders = append(out.Folders, dto.RuleTarget{ID: f.Name, Title: f.Name + "/", Supported: true, Pending: !synced[folderID(f.Name)]})
		for _, r := range g.roles {
			out.Folder[r.Name][f.Name] = cellOf(g.grants[r.Name], FolderResource(f.Name))
		}
	}
	return out, nil
}

// UpdateRules applies the changed cells: per role, the grants to attach and to detach
func (s *service) UpdateRules(ctx context.Context, schemaName, baseID string, req dto.UpdateAppRulesRequest) (dto.AppRules, error) {
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.AppRules{}, err
	}
	g, err := s.loadGrid(ctx, ref)
	if err != nil {
		return dto.AppRules{}, err
	}
	current, err := s.rulesOf(ctx, st, ref, g)
	if err != nil {
		return dto.AppRules{}, err
	}
	tables, err := st.tables(ctx, baseID)
	if err != nil {
		return dto.AppRules{}, err
	}
	resourceOfTable := map[string]string{}
	for _, t := range tables {
		if r, ok := GrantResource(t.Alias); ok {
			resourceOfTable[t.ID] = r
		}
	}
	targets := map[string]dto.RuleTarget{}
	for _, t := range current.Tables {
		targets["table:"+t.ID] = t
	}
	for _, f := range current.Folders {
		targets["folder:"+f.ID] = f
	}

	add := map[string][]string{}
	remove := map[string][]string{}
	for _, c := range req.Changes {
		held, ok := g.grants[c.Role]
		if !ok {
			return dto.AppRules{}, refused(http.StatusBadRequest, "role_not_found", fmt.Sprintf("No role %q on this base.", c.Role))
		}
		target, ok := targets[c.Kind+":"+c.Target]
		if !ok || !target.Supported {
			return dto.AppRules{}, refused(http.StatusBadRequest, "rule_target_not_found", "No such table or folder on this base.")
		}
		if target.Pending {
			return dto.AppRules{}, refused(http.StatusConflict, "grants_pending",
				fmt.Sprintf("The access rules of %s are not in the login service yet. Sync on Overview first.", target.Title))
		}
		resource := resourceOfTable[c.Target]
		if c.Kind == "folder" {
			resource = FolderResource(c.Target)
		}
		for action, scope := range map[string]string{"read": c.Read, "write": c.Write} {
			if scope == "" {
				continue
			}
			if scope != ScopeAll && scope != ScopeOwn && scope != ScopeNone {
				return dto.AppRules{}, refused(http.StatusBadRequest, "invalid_scope", "A rule is all, own or none.")
			}
			if scope == ScopeOwn && c.Role == RoleAnonymous {
				return dto.AppRules{}, refused(http.StatusBadRequest, "own_rows_for_anonymous",
					"Own rows can’t be chosen for Anonymous: visitors without a login own no rows.")
			}
			all, own := resource+":"+action, resource+":"+action+".own"
			want := map[string]bool{all: scope == ScopeAll, own: scope == ScopeOwn}
			for name, on := range want {
				switch {
				case on && !held[name]:
					add[c.Role] = append(add[c.Role], name)
				case !on && held[name]:
					remove[c.Role] = append(remove[c.Role], name)
				}
			}
			if action == "read" && scope != ScopeNone && c.Kind == "table" && !held[BaseReadGrant] {
				// A role that may read a table may also list the tables
				add[c.Role] = appendOnce(add[c.Role], BaseReadGrant)
			}
		}
	}
	for role, names := range remove {
		for _, batch := range chunks(names) {
			if err := s.auth.RemoveRoleGrants(ctx, ref.realm, ref.clientID, role, batch); err != nil {
				return dto.AppRules{}, authError(err)
			}
		}
	}
	for role, names := range add {
		for _, batch := range chunks(names) {
			if err := s.auth.AddRoleGrants(ctx, ref.realm, ref.clientID, role, batch); err != nil {
				return dto.AppRules{}, authError(err)
			}
		}
	}
	return s.rules(ctx, st, ref)
}

func appendOnce(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func chunks(names []string) [][]string {
	var out [][]string
	for len(names) > 0 {
		n := min(len(names), sereniauth.MaxBulkGrants)
		out = append(out, names[:n])
		names = names[n:]
	}
	return out
}

// ---- Roles ----

func (s *service) ListRoles(ctx context.Context, schemaName, baseID string) ([]dto.AppRole, error) {
	r, err := s.GetRules(ctx, schemaName, baseID)
	return r.Roles, err
}

// The base's role routes change the workspace's list: roles are one list for every base

func (s *service) CreateRole(ctx context.Context, schemaName, baseID string, req dto.CreateAppRoleRequest) (dto.AppRules, error) {
	req.Name = strings.TrimSpace(req.Name)
	if err := validRoleName(req.Name); err != nil {
		return dto.AppRules{}, err
	}
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.AppRules{}, err
	}
	if err := s.importRoles(ctx, st, ref.base.WorkspaceID, ref.realm); err != nil {
		return dto.AppRules{}, err
	}
	if err := s.createWorkspaceRole(ctx, st, ref.base.WorkspaceID, ref.realm, req); err != nil {
		return dto.AppRules{}, err
	}
	return s.rules(ctx, st, ref)
}

func (s *service) UpdateRole(ctx context.Context, schemaName, baseID, name string, req dto.UpdateAppRoleRequest) (dto.AppRules, error) {
	manages := req.ManageUsers != nil || req.ManageBase != nil
	if isReservedRole(name) && manages {
		// Everyone who signs up is Authenticated
		return dto.AppRules{}, refused(http.StatusBadRequest, "builtin_role", "Only a custom role can manage app users, or tables and fields.")
	}
	if isReservedRole(name) {
		return dto.AppRules{}, refused(http.StatusBadRequest, "builtin_role", "Anonymous and Authenticated can’t be renamed or deleted.")
	}
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.AppRules{}, err
	}
	if err := s.importRoles(ctx, st, ref.base.WorkspaceID, ref.realm); err != nil {
		return dto.AppRules{}, err
	}
	for _, right := range []struct {
		grant sereniauth.GrantInput
		on    *bool
	}{{UsersGrant(), req.ManageUsers}, {SchemaGrant(), req.ManageBase}} {
		if right.on == nil {
			continue
		}
		if err := s.setRight(ctx, ref, name, right.grant, *right.on); err != nil {
			return dto.AppRules{}, err
		}
	}
	if !manages || req.Name != "" || req.Description != nil {
		if err := s.updateWorkspaceRoleIn(ctx, st, ref.base.WorkspaceID, ref.realm, name, req); err != nil {
			return dto.AppRules{}, err
		}
	}
	return s.rules(ctx, st, ref)
}

// setRight gives a role of the base the grant of a right to manage (UsersGrant, SchemaGrant), or takes it.
// Repeating is fine.
func (s *service) setRight(ctx context.Context, ref appRef, role string, grant sereniauth.GrantInput, on bool) error {
	held, err := s.auth.ListRoleGrants(ctx, ref.realm, ref.clientID, role)
	if sereniauth.IsCode(err, sereniauth.CodeRoleNotFound) {
		return refused(http.StatusNotFound, "role_not_found", fmt.Sprintf("No role %q on this base.", role))
	}
	if err != nil {
		return authError(err)
	}
	has := false
	for _, g := range held {
		has = has || g.Name == grant.Name
	}
	if has == on {
		return nil
	}
	if !on {
		return authError(s.auth.RemoveRoleGrants(ctx, ref.realm, ref.clientID, role, []string{grant.Name}))
	}
	// Bases made before this grant don't have it yet; creating it again updates it
	res, err := s.auth.BulkApplicationGrants(ctx, ref.realm, ref.clientID, sereniauth.BulkGrantsRequest{Create: []sereniauth.GrantInput{grant}})
	if err != nil {
		return authError(err)
	}
	for _, r := range res.Results {
		if r.Outcome == "failed" {
			logger.Get().Error().Interface("result", r).Str("grant", grant.Name).Msg("could not create the grant of a right to manage")
			return app_errors.AppAuthUnavailable
		}
	}
	return authError(s.auth.AddRoleGrants(ctx, ref.realm, ref.clientID, role, []string{grant.Name}))
}

func (s *service) DeleteRole(ctx context.Context, schemaName, baseID, name string) (dto.AppRules, error) {
	if isReservedRole(name) {
		return dto.AppRules{}, refused(http.StatusBadRequest, "builtin_role", "Anonymous and Authenticated can’t be renamed or deleted.")
	}
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return dto.AppRules{}, err
	}
	if err := s.importRoles(ctx, st, ref.base.WorkspaceID, ref.realm); err != nil {
		return dto.AppRules{}, err
	}
	if err := s.deleteWorkspaceRoleIn(ctx, st, ref.base.WorkspaceID, ref.realm, name); err != nil {
		return dto.AppRules{}, err
	}
	return s.rules(ctx, st, ref)
}
