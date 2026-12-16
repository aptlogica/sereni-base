// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package appauth turns a base's API on with app login: the workspace's realm in sereni-auth (one per
// workspace, named by its ws_ public ID), the base's application (client_id = the base's bs_ public ID), its
// built-in roles anonymous and authenticated, and the grants of every table. Developer › Overview calls it.
//
// Every step is safe to repeat: "already exists" counts as done, so "Try again" runs the same flow.
package appauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/email"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
)

// Built-in roles of every base. SereniBase gives them to no one: anonymous applies to requests without a
// token, authenticated to every signed-in user.
var builtInRoles = []struct{ Name, Description string }{
	{"anonymous", "Requests without a signed-in user"},
	{"authenticated", "Every signed-in user"},
}

// AuthClient is the part of sereni-auth's Admin API this package calls
type AuthClient interface {
	Configured() bool
	CreateRealm(ctx context.Context, req sereniauth.CreateRealmRequest) error
	RestoreRealm(ctx context.Context, realm string) error
	CreateApplication(ctx context.Context, realm string, req sereniauth.CreateApplicationRequest) error
	CreateApplicationRole(ctx context.Context, realm, clientID, name, description string) error
	BulkApplicationGrants(ctx context.Context, realm, clientID string, req sereniauth.BulkGrantsRequest) (sereniauth.BulkGrantsResult, error)

	// Login settings
	GetRealm(ctx context.Context, realm string) (sereniauth.Realm, error)
	UpdateRealm(ctx context.Context, realm string, req sereniauth.UpdateRealmRequest) (sereniauth.Realm, error)
	// Roles and rules
	ListApplicationRoles(ctx context.Context, realm, clientID string) ([]sereniauth.Role, error)
	UpdateApplicationRole(ctx context.Context, realm, clientID, name, newName, description string) (sereniauth.Role, error)
	DeleteApplicationRole(ctx context.Context, realm, clientID, name string) error
	ListRoleGrants(ctx context.Context, realm, clientID, role string) ([]sereniauth.Grant, error)
	AddRoleGrants(ctx context.Context, realm, clientID, role string, grants []string) error
	RemoveRoleGrants(ctx context.Context, realm, clientID, role string, grants []string) error
	// App users
	ListUsers(ctx context.Context, realm string, q sereniauth.UserQuery) (sereniauth.UserPage, error)
	CreateUser(ctx context.Context, realm string, req sereniauth.CreateUserRequest) (sereniauth.CreatedUser, error)
	GetUser(ctx context.Context, realm, userID string) (sereniauth.User, error)
	UpdateUser(ctx context.Context, realm, userID string, req sereniauth.UpdateUserRequest) (sereniauth.User, error)
	DeleteUser(ctx context.Context, realm, userID string) error
	UserAction(ctx context.Context, realm, userID, action string) (sereniauth.User, error)
	IssueOneTimeToken(ctx context.Context, realm, userID string, req sereniauth.OneTimeTokenRequest) (sereniauth.IssuedToken, error)
	ListSessions(ctx context.Context, realm, userID string) ([]sereniauth.Session, error)
	LogoutUser(ctx context.Context, realm, userID string) error
	GetUserRoles(ctx context.Context, realm, userID string) (sereniauth.UserRoles, error)
	AssignApplicationRoles(ctx context.Context, realm, userID, clientID string, roles []string) error
	UnassignApplicationRole(ctx context.Context, realm, userID, clientID, role string) error
	// Test as user
	Verify(ctx context.Context, realm string, req sereniauth.VerifyRequest) (sereniauth.Verified, error)
	// Requests of apps: the rules check with a user's token, and sign-in
	VerifyUserToken(ctx context.Context, realm string, req sereniauth.VerifyRequest) (sereniauth.Verified, error)
	Public(ctx context.Context, realm string, call sereniauth.PublicCall) (json.RawMessage, error)
}

// Service is the app login side of the base API
type Service interface {
	// Status returns what Developer › Overview shows for the base
	Status(ctx context.Context, schemaName, baseID string) (dto.AppAuthStatus, error)
	// Enable turns the base API on with app login. Safe to repeat.
	Enable(ctx context.Context, schemaName, baseID, userID string) (dto.AppAuthStatus, error)
	// Disable turns the base API off. The realm, application, roles, grants and keys are kept.
	Disable(ctx context.Context, schemaName, baseID, userID string) (dto.AppAuthStatus, error)
	// SyncGrants sends the grants of every table to sereni-auth and deletes those of deleted tables
	SyncGrants(ctx context.Context, schemaName, baseID string) (dto.AppAuthStatus, error)
}

type service struct {
	db      DB
	auth    AuthClient
	baseAPI interfaces.BaseAPIService
	mailer  Mailer
}

// Mailer sends the emails of app users (invite, password reset) and says what became of them; nil sends none
type Mailer interface {
	Enqueue(job email.EmailJob) error
	Latest(ctx context.Context, userID string) (email.Latest, bool, error)
}

// New returns the service. auth may be unconfigured: Status still works, Enable answers AppAuthNotConfigured.
func New(db DB, auth AuthClient, baseAPI interfaces.BaseAPIService) Service {
	return &service{db: db, auth: auth, baseAPI: baseAPI}
}


// DefaultRealmSettings are sent when a workspace's realm is created (integration guide 6.3)
func DefaultRealmSettings() map[string]any {
	return map[string]any{
		"signup_enabled":             true,
		"signup_requires_activation": true,
		"password_policy":            "length(10) and digits(1) and regexPattern(.*[A-Za-z].*)",
		"lockout":                    map[string]any{"enabled": true, "failure_factor": 5},
		"tokens": map[string]any{
			"access_token_lifespan_seconds": 900,
			"session_idle_seconds":          2592000,
			"session_max_seconds":           2592000,
		},
		"session_limit":     map[string]any{"max_sessions": 5, "behavior": "terminate_oldest"},
		"session_transport": "body",
		// No custom attributes until an owner adds some: sereni-auth's server-wide whitelist never applies
		"user_profile": map[string]any{"attributes": []any{}},
	}
}

func (s *service) Enable(ctx context.Context, schemaName, baseID, userID string) (dto.AppAuthStatus, error) {
	return s.enable(ctx, schemaName, baseID, userID, true)
}

// enable sets up app login. Without turnOn it only does so for a base whose API is on, and never turns the
// API on itself.
func (s *service) enable(ctx context.Context, schemaName, baseID, userID string, turnOn bool) (dto.AppAuthStatus, error) {
	if s.auth == nil || !s.auth.Configured() {
		return dto.AppAuthStatus{}, app_errors.AppAuthNotConfigured
	}
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}

	// A. App login for the workspace: its realm
	realm, err := s.enableRealm(ctx, st, base, userID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}

	// B. The base API and its application
	before, err := s.baseAPI.Get(ctx, schemaName, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	if !turnOn && !before.Enabled {
		return dto.AppAuthStatus{}, app_errors.AppAuthNotOn
	}
	api, err := s.baseAPI.Enable(ctx, schemaName, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	if err := st.upsertAppEnabling(ctx, baseID, base.WorkspaceID, api.PublicID, userID); err != nil {
		return dto.AppAuthStatus{}, err
	}
	if err := s.createApplication(ctx, realm.PublicID, api.PublicID, base.Title); err != nil {
		_ = st.setAppStatus(ctx, baseID, tenant.AppAuthStatusFailed, describe(err), userID)
		if !before.Enabled {
			// The switch stays off when turning on fails; nothing in sereni-auth is deleted
			_, _ = s.baseAPI.Disable(ctx, schemaName, baseID)
		}
		return dto.AppAuthStatus{}, enableError(err)
	}
	if err := st.ensureBaseSettings(ctx, baseID); err != nil {
		return dto.AppAuthStatus{}, err
	}
	// A public key for the app, so the snippet on Overview works at once. Secret keys are made on API keys,
	// where their full value can be shown once.
	if public, _, _ := st.keyCounts(ctx, baseID); public == 0 {
		if _, err := s.insertKey(ctx, st, base, userID, dto.CreateAPIKeyRequest{Name: "Web app", Kind: KeyKindPublic}); err != nil {
			return dto.AppAuthStatus{}, err
		}
	}
	if err := st.setAppStatus(ctx, baseID, tenant.AppAuthStatusOn, "", userID); err != nil {
		return dto.AppAuthStatus{}, err
	}

	// Grants last: a failure leaves them pending ("Sync now"), it does not undo the API
	_ = s.syncGrants(ctx, st, realm.PublicID, baseID)

	return s.Status(ctx, schemaName, baseID)
}

// enableRealm makes sure the workspace has a realm in sereni-auth and its row says on
func (s *service) enableRealm(ctx context.Context, st *store, base baseRow, userID string) (realmRow, error) {
	realm, err := st.ensureRealm(ctx, base.WorkspaceID, userID)
	if err != nil {
		return realmRow{}, err
	}
	if realm.Status == tenant.AppAuthStatusOn {
		return realm, nil
	}
	if err := st.setRealmStatus(ctx, base.WorkspaceID, tenant.AppAuthStatusEnabling, "", userID); err != nil {
		return realmRow{}, err
	}
	// A closed browser tab must not stop the call halfway: Keycloak would keep a half-built realm
	authCtx := context.WithoutCancel(ctx)
	err = s.auth.CreateRealm(authCtx, sereniauth.CreateRealmRequest{
		Realm:       realm.PublicID,
		DisplayName: base.WorkspaceTitle,
		Settings:    DefaultRealmSettings(),
		Token:       sereniauth.NoRolesNoGrants(),
	})
	switch {
	case sereniauth.IsCode(err, sereniauth.CodeRealmExists):
		// Left by an earlier try that failed partway, so its setup may be missing: apply it again
		_, err = s.auth.UpdateRealm(authCtx, realm.PublicID, sereniauth.UpdateRealmRequest{
			DisplayName: &base.WorkspaceTitle,
			Settings:    DefaultRealmSettings(),
			Token:       sereniauth.NoRolesNoGrants(),
		})
	case sereniauth.IsCode(err, sereniauth.CodeRealmPendingDeletion):
		err = s.auth.RestoreRealm(authCtx, realm.PublicID)
	}
	if err != nil {
		_ = st.setRealmStatus(ctx, base.WorkspaceID, tenant.AppAuthStatusFailed, describe(err), userID)
		return realmRow{}, enableError(err)
	}
	if err := st.ensureWorkspaceSettings(ctx, base.WorkspaceID); err != nil {
		return realmRow{}, err
	}
	if err := st.setRealmStatus(ctx, base.WorkspaceID, tenant.AppAuthStatusOn, "", userID); err != nil {
		return realmRow{}, err
	}
	realm.Status = tenant.AppAuthStatusOn
	return realm, nil
}

// createApplication registers the base's application and its built-in roles; each may already exist
func (s *service) createApplication(ctx context.Context, realm, clientID, title string) error {
	err := s.auth.CreateApplication(ctx, realm, sereniauth.CreateApplicationRequest{
		ClientID:    clientID,
		DisplayName: title,
		Token:       sereniauth.NoRolesNoGrants(),
	})
	if err != nil && !sereniauth.IsCode(err, sereniauth.CodeApplicationExists) {
		return err
	}
	for _, role := range builtInRoles {
		err := s.auth.CreateApplicationRole(ctx, realm, clientID, role.Name, role.Description)
		if err != nil && !sereniauth.IsCode(err, sereniauth.CodeRoleExists) {
			return err
		}
	}
	return nil
}

func (s *service) Disable(ctx context.Context, schemaName, baseID, userID string) (dto.AppAuthStatus, error) {
	st := newStore(s.db, schemaName)
	if _, err := st.base(ctx, baseID); err != nil {
		return dto.AppAuthStatus{}, err
	}
	if _, err := s.baseAPI.Disable(ctx, schemaName, baseID); err != nil {
		return dto.AppAuthStatus{}, err
	}
	if _, found, err := st.app(ctx, baseID); err != nil {
		return dto.AppAuthStatus{}, err
	} else if found {
		if err := st.setAppStatus(ctx, baseID, tenant.AppAuthStatusOff, "", userID); err != nil {
			return dto.AppAuthStatus{}, err
		}
	}
	return s.Status(ctx, schemaName, baseID)
}

func (s *service) SyncGrants(ctx context.Context, schemaName, baseID string) (dto.AppAuthStatus, error) {
	if s.auth == nil || !s.auth.Configured() {
		return dto.AppAuthStatus{}, app_errors.AppAuthNotConfigured
	}
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	app, found, err := st.app(ctx, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	realm, realmFound, err := st.realm(ctx, base.WorkspaceID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	if !found || app.Status != tenant.AppAuthStatusOn || !realmFound {
		return dto.AppAuthStatus{}, app_errors.AppAuthNotOn
	}
	if err := s.syncGrants(ctx, st, realm.PublicID, baseID); err != nil {
		return dto.AppAuthStatus{}, err
	}
	return s.Status(ctx, schemaName, baseID)
}

// syncGrants creates (or updates) the grants of base:read and every table, deletes those of tables that are
// gone, and saves which tables are in step. A table whose grants did not all succeed stays pending.
func (s *service) syncGrants(ctx context.Context, st *store, realm, baseID string) error {
	app, _, err := st.app(ctx, baseID)
	if err != nil {
		return err
	}
	tables, err := st.tables(ctx, baseID)
	if err != nil {
		return err
	}

	creates := []sereniauth.GrantInput{BaseGrant()}
	tableOf := map[string]syncedTable{} // grant name → table
	current := map[string]bool{}
	for _, t := range tables {
		resource, ok := GrantResource(t.Alias)
		if !ok {
			continue
		}
		current[t.ID] = true
		for _, g := range TableGrants(resource, t.Title) {
			creates = append(creates, g)
			tableOf[g.Name] = syncedTable{ID: t.ID, Resource: resource}
		}
	}
	// Storage folders get grants the same way; their entries in synced_tables are "folder:<name>"
	folders, err := st.folders(ctx, baseID)
	if err != nil {
		return err
	}
	for _, f := range folders {
		id := folderID(f.Name)
		current[id] = true
		for _, g := range FolderGrants(f.Name) {
			creates = append(creates, g)
			tableOf[g.Name] = syncedTable{ID: id, Resource: FolderResource(f.Name)}
		}
	}
	var deletes []string
	for _, gone := range app.SyncedTables {
		if !current[gone.ID] {
			deletes = append(deletes, TableGrantNames(gone.Resource)...)
		}
	}

	failedTables := map[string]bool{}
	var lastErr error
	baseReadOK := false
	keptDeleted := map[string]bool{} // tables whose grant delete failed: try again next sync
	for _, batch := range batches(creates, deletes) {
		res, err := s.auth.BulkApplicationGrants(ctx, realm, app.ClientID, batch)
		if err != nil {
			lastErr = err
			for _, g := range batch.Create {
				if t, ok := tableOf[g.Name]; ok {
					failedTables[t.ID] = true
				}
			}
			for _, name := range batch.Delete {
				keptDeleted[resourceOf(name)] = true
			}
			continue
		}
		for _, r := range res.Results {
			ok := r.Outcome != "failed"
			if r.Name == BaseReadGrant && r.Action == "create" {
				baseReadOK = ok
			}
			if ok {
				continue
			}
			if r.Error != nil {
				lastErr = fmt.Errorf("%s: %s", r.Name, r.Error.Message)
			}
			if r.Action == "delete" {
				keptDeleted[resourceOf(r.Name)] = true
			} else if t, found := tableOf[r.Name]; found {
				failedTables[t.ID] = true
			}
		}
	}

	var synced []syncedTable
	seen := map[string]bool{}
	for _, t := range tableOf {
		if !failedTables[t.ID] && !seen[t.ID] {
			synced = append(synced, t)
			seen[t.ID] = true
		}
	}
	for _, gone := range app.SyncedTables {
		if !current[gone.ID] && keptDeleted[gone.Resource] {
			synced = append(synced, gone)
		}
	}
	sort.Slice(synced, func(i, j int) bool { return synced[i].ID < synced[j].ID })

	state := tenant.GrantsInStep
	if lastErr != nil || !baseReadOK || len(failedTables) > 0 || len(keptDeleted) > 0 {
		state = tenant.GrantsPending
	}
	reason := ""
	if lastErr != nil {
		reason = describe(lastErr)
	}
	if err := st.setGrants(ctx, baseID, state, synced, reason); err != nil {
		return err
	}
	if lastErr != nil {
		return enableError(lastErr)
	}
	return nil
}

// batches splits creates and deletes into bulk calls of at most sereniauth.MaxBulkGrants grants
func batches(creates []sereniauth.GrantInput, deletes []string) []sereniauth.BulkGrantsRequest {
	var out []sereniauth.BulkGrantsRequest
	for len(creates) > 0 {
		n := min(len(creates), sereniauth.MaxBulkGrants)
		out = append(out, sereniauth.BulkGrantsRequest{Create: creates[:n]})
		creates = creates[n:]
	}
	for len(deletes) > 0 {
		n := min(len(deletes), sereniauth.MaxBulkGrants)
		// force: the table is gone, so roles that still hold its grants lose them
		out = append(out, sereniauth.BulkGrantsRequest{Delete: deletes[:n], Force: true})
		deletes = deletes[n:]
	}
	return out
}

func resourceOf(grant string) string {
	resource, _, _ := strings.Cut(grant, ":")
	return resource
}

func (s *service) Status(ctx context.Context, schemaName, baseID string) (dto.AppAuthStatus, error) {
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	api, err := s.baseAPI.Get(ctx, schemaName, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	realm, _, err := st.realm(ctx, base.WorkspaceID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	app, appFound, err := st.app(ctx, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}
	tables, err := st.tables(ctx, baseID)
	if err != nil {
		return dto.AppAuthStatus{}, err
	}

	out := dto.AppAuthStatus{
		BaseID:         base.ID,
		BaseTitle:      base.Title,
		WorkspaceID:    base.WorkspaceID,
		WorkspaceTitle: base.WorkspaceTitle,
		Configured:     s.auth != nil && s.auth.Configured(),
		API:            api,
		AppLogin: dto.AppLoginStatus{
			RealmID:      realm.PublicID,
			Status:       orOff(realm.Status),
			EnabledAt:    realm.EnabledAt,
			OtherBasesOn: st.otherBasesOn(ctx, base.WorkspaceID, baseID),
		},
		Checklist: []dto.ChecklistItem{},
		Warnings:  []dto.AppAuthWarning{},
	}

	// The switch: on only when the base API and its application are both on
	out.State = tenant.AppAuthStatusOff
	if appFound {
		switch {
		case app.Status == tenant.AppAuthStatusOn && api.Enabled:
			out.State = tenant.AppAuthStatusOn
		case app.Status == tenant.AppAuthStatusEnabling:
			out.State = tenant.AppAuthStatusEnabling
		case app.Status == tenant.AppAuthStatusFailed:
			out.State = tenant.AppAuthStatusFailed
			out.LastError = app.LastError
		}
	}
	if !appFound && realm.Status == tenant.AppAuthStatusFailed {
		// Turning on failed before the base got its application: at the realm step
		out.State = tenant.AppAuthStatusFailed
		out.LastError = realm.LastError
	}

	out.Grants = grantsStatus(app, appFound, tables)
	for _, t := range out.Grants.PendingTables {
		out.Warnings = append(out.Warnings, dto.AppAuthWarning{
			Kind:    "grants_pending",
			TableID: t.ID,
			Message: fmt.Sprintf("Grants pending for %s: app users get 403 on this table until it syncs.", t.Title),
		})
	}
	for _, t := range out.Grants.Unsupported {
		out.Warnings = append(out.Warnings, dto.AppAuthWarning{
			Kind:    "table_name_unsupported",
			TableID: t.ID,
			Message: fmt.Sprintf("%s has a database name the login service cannot use, so it has no access rules.", t.Title),
		})
	}
	if out.State != tenant.AppAuthStatusOn {
		out.Warnings = out.Warnings[:0]
	}
	public, secret, publicValue := st.keyCounts(ctx, baseID)
	out.PublicKey = publicValue
	rules := -1
	if out.State == tenant.AppAuthStatusOn && realm.PublicID != "" && out.Configured {
		rules = s.tablesWithRules(ctx, realm.PublicID, app.ClientID)
	}
	out.Checklist = checklist(out, checklistFacts{
		settingsSaved: st.baseSettingsSaved(ctx, baseID),
		publicKeys:    public,
		secretKeys:    secret,
		tablesRuled:   rules,
	})
	return out, nil
}

func grantsStatus(app appRow, appFound bool, tables []tableRow) dto.AppGrantsStatus {
	g := dto.AppGrantsStatus{State: tenant.GrantsPending, Tables: len(tables), PendingTables: []dto.TableRef{}}
	if !appFound {
		return g
	}
	synced := map[string]bool{}
	for _, t := range app.SyncedTables {
		synced[t.ID] = true
	}
	for _, t := range tables {
		if _, ok := GrantResource(t.Alias); !ok {
			g.Unsupported = append(g.Unsupported, dto.TableRef{ID: t.ID, Title: t.Title})
			continue
		}
		if !synced[t.ID] {
			g.PendingTables = append(g.PendingTables, dto.TableRef{ID: t.ID, Title: t.Title})
		}
	}
	g.State = app.GrantsState
	if len(g.PendingTables) > 0 {
		g.State = tenant.GrantsPending
	}
	if g.State == tenant.GrantsPending {
		g.LastError = app.LastError
	}
	return g
}

// checklist builds the Overview setup checklist. Keys and rules are filled in by their own screens' features;
// until those exist they show as not done.
type checklistFacts struct {
	settingsSaved          bool
	publicKeys, secretKeys int
	tablesRuled            int // tables some role has a rule on; -1 when unknown
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func checklist(out dto.AppAuthStatus, f checklistFacts) []dto.ChecklistItem {
	on := out.State == tenant.AppAuthStatusOn
	inStep := on && out.Grants.State == tenant.GrantsInStep
	grantsDetail := "Every table's access rules are in the login service."
	if !inStep {
		switch n := len(out.Grants.PendingTables); {
		case !on:
			grantsDetail = "Checked once the API is on."
		case n == 1:
			grantsDetail = out.Grants.PendingTables[0].Title + " is waiting to sync. App users get 403 on it until then."
		case n > 1:
			grantsDetail = fmt.Sprintf("%d tables are waiting to sync. App users get 403 on them until then.", n)
		default:
			grantsDetail = "Some access rules are waiting to sync."
		}
	}
	return []dto.ChecklistItem{
		{Key: "api_on", Done: on, Detail: "Built-in roles Anonymous and Authenticated are ready."},
		{Key: "keys_made", Done: f.publicKeys > 0 && f.secretKeys > 0, Detail: keysDetail(f)},
		{Key: "rules_set", Done: f.tablesRuled > 0, Detail: rulesDetail(f, out.Grants.Tables)},
		{Key: "grants_in_step", Done: inStep, Pending: on && !inStep, Detail: grantsDetail},
		{Key: "login_settings_saved", Done: f.settingsSaved, Detail: "Sign-up, emails and the redirect addresses for this base."},
	}
}

func keysDetail(f checklistFacts) string {
	if f.publicKeys == 0 && f.secretKeys == 0 {
		return "A public key (pk_) for your app and a secret key (sk_) for your server."
	}
	detail := plural(f.publicKeys, "public key (pk_)", "public keys (pk_)") + " and " +
		plural(f.secretKeys, "secret key (sk_)", "secret keys (sk_)") + " for this base."
	if f.secretKeys == 0 {
		detail += " Make a secret key for your server."
	}
	return detail
}

func rulesDetail(f checklistFacts, tables int) string {
	if f.tablesRuled <= 0 {
		return "Give roles access to tables. Tables without rules stay locked."
	}
	return fmt.Sprintf("%d of %d tables have at least one rule. The rest stay locked.", f.tablesRuled, tables)
}

func orOff(status string) string {
	if status == "" {
		return tenant.AppAuthStatusOff
	}
	return status
}

// describe returns a short reason for last_error
func describe(err error) string {
	var apiErr *sereniauth.APIError
	switch {
	case errors.As(err, &apiErr):
		if apiErr.Message != "" {
			return apiErr.Message
		}
		return apiErr.Code
	case errors.Is(err, sereniauth.ErrTimeout), errors.Is(err, sereniauth.ErrUnavailable):
		return "Login service unreachable, nothing was changed."
	case errors.Is(err, sereniauth.ErrNotConfigured):
		return "App login is not configured on this server."
	}
	return err.Error()
}

// enableError maps a sereni-auth failure to the error the handler answers with
func enableError(err error) error {
	switch {
	case errors.Is(err, sereniauth.ErrNotConfigured):
		return app_errors.AppAuthNotConfigured
	case errors.Is(err, sereniauth.ErrTimeout), errors.Is(err, sereniauth.ErrUnavailable):
		return app_errors.AppAuthUnavailable
	}
	return app_errors.WithMessage(app_errors.AppAuthEnableFailed, describe(err))
}
