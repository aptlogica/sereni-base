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
	"net/url"
	"slices"
	"regexp"
	"strconv"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// Login settings (screen 3) and user profile (screen 3b). "All bases" settings live in the workspace's realm
// (sereni-auth) and in workspace_auth_settings and auth_email_template; "this base" settings in
// base_auth_settings. Field mapping: integration guide 10.2.

const (
	maxAttributes   = 50
	maxOptions      = 100
	maxPatternChars = 500
	maxURLs         = 20
	letterAndDigit  = " and digits(1) and regexPattern(.*[A-Za-z].*)"
)

var (
	attributeName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
	policyLength   = regexp.MustCompile(`length\((\d+)\)`)
	standardFields = map[string]bool{"username": true, "email": true, "first_name": true, "last_name": true,
		"firstname": true, "lastname": true, "password": true, "id": true}
	templateKinds = []string{"verify_email", "reset_password", "welcome", "invite"}
)

// DefaultTemplates are the built-in emails. {{link}}, {{workspace}}, {{first_name}} and {{expires_in}} (how long the
// link works) are filled in.
var DefaultTemplates = map[string]dto.EmailTemplate{
	"verify_email": {Kind: "verify_email", Subject: "Confirm your email for {{workspace}}",
		BodyHTML: `<p>Hi {{first_name}},</p><p>Confirm your email to finish signing up:</p><p><a href="{{link}}">Confirm email</a></p><p>The link works for {{expires_in}}.</p>`},
	"reset_password": {Kind: "reset_password", Subject: "Reset your {{workspace}} password",
		BodyHTML: `<p>Hi {{first_name}},</p><p>Someone asked to reset your password. If it was you, choose a new one:</p><p><a href="{{link}}">Reset password</a></p><p>The link works for {{expires_in}}.</p><p>If not, ignore this email.</p>`},
	"welcome": {Kind: "welcome", Subject: "Welcome to {{workspace}}",
		BodyHTML: `<p>Hi {{first_name}},</p><p>Your account is ready. You can sign in now.</p>`},
	"invite": {Kind: "invite", Subject: "You’re invited to {{workspace}}",
		BodyHTML: `<p>Hi {{first_name}},</p><p>You’ve been given an account. Set your password to sign in:</p><p><a href="{{link}}">Set password</a></p><p>The link works for {{expires_in}}.</p>`},
}

func (st *store) baseLoginSettings(ctx context.Context, baseID string) (dto.BaseLoginSettings, error) {
	out := dto.BaseLoginSettings{RedirectURLs: []string{}, AllowedOrigins: []string{}, DefaultRoles: []string{}, AnonymousForSignedIn: true}
	var redirects, origins, roles []byte
	err := st.db.QueryRow(fmt.Sprintf(
		`SELECT redirect_urls::text, allowed_origins::text, default_roles::text, anonymous_for_signed_in FROM %s WHERE base_id = $1`,
		st.t("base_auth_settings")), baseID).Scan(&redirects, &origins, &roles, &out.AnonymousForSignedIn)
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

func (st *store) saveBaseLoginSettings(ctx context.Context, baseID string, v dto.BaseLoginSettings) error {
	redirects, _ := json.Marshal(v.RedirectURLs)
	origins, _ := json.Marshal(v.AllowedOrigins)
	roles, _ := json.Marshal(v.DefaultRoles)
	_, err := st.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (base_id, redirect_urls, allowed_origins, default_roles, anonymous_for_signed_in, saved_at)
		 VALUES ($1, $2::jsonb, $3::jsonb, $4::jsonb, $5, now())
		 ON CONFLICT (base_id) DO UPDATE SET redirect_urls = EXCLUDED.redirect_urls, allowed_origins = EXCLUDED.allowed_origins,
		   default_roles = EXCLUDED.default_roles, anonymous_for_signed_in = EXCLUDED.anonymous_for_signed_in,
		   saved_at = now(), last_modified_time = now()`, st.t("base_auth_settings")),
		baseID, string(redirects), string(origins), string(roles), v.AnonymousForSignedIn)
	if err != nil {
		return app_errors.LogDatabaseError(err, "failed to save base login settings")
	}
	return nil
}

// renameDefaultRole renames (or with to empty, removes) a role in the base's default roles
func (st *store) renameDefaultRole(ctx context.Context, baseID, from, to string) error {
	v, err := st.baseLoginSettings(ctx, baseID)
	if err != nil {
		return err
	}
	changed := false
	roles := []string{}
	for _, r := range v.DefaultRoles {
		if r == from {
			changed = true
			if to == "" {
				continue
			}
			r = to
		}
		roles = append(roles, r)
	}
	if !changed {
		return nil
	}
	v.DefaultRoles = roles
	return st.saveBaseLoginSettings(ctx, baseID, v)
}

// workspaceRow holds the workspace's settings that SereniBase keeps
type workspaceRow struct {
	requireVerification bool
	senderName          string
	verifyInvited       bool
	verifyAdded         bool
	inviteDays          int
	verifyDays          int
	resetHours          int
}

// linkLifetime is how long the link in an email of this kind works; 0 for an email without one
func (r workspaceRow) linkLifetime(kind string) time.Duration {
	switch kind {
	case "invite":
		return time.Duration(r.inviteDays) * 24 * time.Hour
	case "verify_email":
		return time.Duration(r.verifyDays) * 24 * time.Hour
	case "reset_password":
		return time.Duration(r.resetHours) * time.Hour
	}
	return 0
}

// workspaceSettings returns the workspace's settings, or the defaults when it has none. A read error is returned,
// not hidden: with the defaults, saved settings would be silently ignored.
func (st *store) workspaceSettings(workspaceID string) (workspaceRow, error) {
	out := workspaceRow{requireVerification: true, verifyInvited: true, verifyAdded: true, inviteDays: 7, verifyDays: 7, resetHours: 1}
	err := st.db.QueryRow(fmt.Sprintf(
		`SELECT require_email_verification, COALESCE(sender_name, ''), verify_invited_users, invite_link_days, verify_link_days,
		        reset_link_hours, verify_added_users
		 FROM %s WHERE workspace_id = $1`, st.t("workspace_auth_settings")), workspaceID).
		Scan(&out.requireVerification, &out.senderName, &out.verifyInvited, &out.inviteDays, &out.verifyDays, &out.resetHours, &out.verifyAdded)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, app_errors.LogDatabaseError(err, "failed to read workspace login settings")
	}
	return out, nil
}

// templates returns every email: the workspace's own text, or the built-in one
func (st *store) templates(ctx context.Context, workspaceID string) []dto.EmailTemplate {
	custom := map[string]dto.EmailTemplate{}
	rows, err := st.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT kind, subject, body_html FROM %s WHERE workspace_id = $1`, st.t("auth_email_template")), workspaceID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var t dto.EmailTemplate
			if err = rows.Scan(&t.Kind, &t.Subject, &t.BodyHTML); err != nil {
				break
			}
			t.Custom = true
			custom[t.Kind] = t
		}
		if err == nil {
			err = rows.Err()
		}
	}
	if err != nil {
		logger.Get().Error().Err(err).Str("workspace_id", workspaceID).Msg("could not read the custom email templates; the built-in ones are used")
	}
	out := make([]dto.EmailTemplate, 0, len(templateKinds))
	for _, k := range templateKinds {
		if t, ok := custom[k]; ok {
			out = append(out, t)
		} else {
			out = append(out, DefaultTemplates[k])
		}
	}
	return out
}

// template returns the workspace's template of a kind, or the built-in one
func (st *store) template(ctx context.Context, workspaceID, kind string) dto.EmailTemplate {
	for _, t := range st.templates(ctx, workspaceID) {
		if t.Kind == kind {
			return t
		}
	}
	return DefaultTemplates[kind]
}

// GetLoginSettings returns screen 3: the workspace's settings and this base's
func (s *service) GetLoginSettings(ctx context.Context, schemaName, baseID string) (dto.LoginSettings, error) {
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return dto.LoginSettings{}, err
	}
	ws, err := s.workspaceLoginSettings(ctx, st, base.WorkspaceID)
	if err != nil {
		return dto.LoginSettings{}, err
	}
	b, err := st.baseLoginSettings(ctx, baseID)
	if err != nil {
		return dto.LoginSettings{}, err
	}
	return dto.LoginSettings{Workspace: ws, Base: b}, nil
}

func (s *service) workspaceLoginSettings(ctx context.Context, st *store, workspaceID string) (dto.WorkspaceLoginSettings, error) {
	realm, err := s.workspaceRealm(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	r, err := s.auth.GetRealm(ctx, realm)
	if err != nil {
		return dto.WorkspaceLoginSettings{}, authError(err)
	}
	out := fromRealmSettings(r.Settings)
	row, err := st.workspaceSettings(workspaceID)
	if err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	out.SenderName = row.senderName
	out.VerifyInvitedUsers, out.VerifyAddedUsers = row.verifyInvited, row.verifyAdded
	out.InviteLinkDays, out.VerifyLinkDays, out.ResetLinkHours = row.inviteDays, row.verifyDays, row.resetHours
	out.Templates = st.templates(ctx, workspaceID)
	if out.AppAccess, out.AccessJob, err = st.accessState(ctx, workspaceID); err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	if err := st.fillShared(ctx, workspaceID, &out); err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	return out, nil
}

// fromRealmSettings reads the screen's fields out of the realm's settings
func fromRealmSettings(settings map[string]any) dto.WorkspaceLoginSettings {
	out := dto.WorkspaceLoginSettings{UserProfile: dto.UserProfile{Attributes: []dto.UserAttribute{}}}
	out.SignupEnabled, _ = settings["signup_enabled"].(bool)
	out.RequireEmailVerification, _ = settings["signup_requires_activation"].(bool)
	policy, _ := settings["password_policy"].(string)
	if m := policyLength.FindStringSubmatch(policy); m != nil {
		out.MinPasswordLength, _ = strconv.Atoi(m[1])
	}
	out.RequireLetterAndDigit = strings.Contains(policy, "digits(") && strings.Contains(policy, "regexPattern(")
	if lockout, ok := settings["lockout"].(map[string]any); ok {
		if enabled, _ := lockout["enabled"].(bool); enabled {
			out.LockoutFailures = toInt(lockout["failure_factor"])
		}
	}
	if tokens, ok := settings["tokens"].(map[string]any); ok {
		out.SessionDays = toInt(tokens["session_max_seconds"]) / 86400
		out.AccessTokenMinutes = toInt(tokens["access_token_lifespan_seconds"]) / 60
	}
	if limit, ok := settings["session_limit"].(map[string]any); ok {
		out.MaxDevices = toInt(limit["max_sessions"])
	}
	if profile, ok := settings["user_profile"].(map[string]any); ok {
		raw, _ := json.Marshal(profile)
		var p struct {
			Fields map[string]struct {
				Required bool `json:"required"`
			} `json:"fields"`
			Attributes []struct {
				Name      string   `json:"name"`
				Required  bool     `json:"required"`
				Signup    *bool    `json:"signup"`
				MaxLength int      `json:"max_length"`
				MaxValues int      `json:"max_values"`
				Pattern   string   `json:"pattern"`
				Options   []string `json:"options"`
			} `json:"attributes"`
		}
		_ = json.Unmarshal(raw, &p)
		out.UserProfile.FirstNameRequired = p.Fields["first_name"].Required
		out.UserProfile.LastNameRequired = p.Fields["last_name"].Required
		for _, a := range p.Attributes {
			signup := a.Signup == nil || *a.Signup
			out.UserProfile.Attributes = append(out.UserProfile.Attributes, dto.UserAttribute{
				Name: a.Name, Required: a.Required, Signup: signup, MaxLength: a.MaxLength, MaxValues: a.MaxValues,
				Pattern: a.Pattern, Options: a.Options,
			})
		}
	}
	return out
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// UpdateWorkspaceLoginSettings saves the "all bases" settings: realm fields in sereni-auth first; only when that
// worked are SereniBase's own fields saved
func (s *service) UpdateWorkspaceLoginSettings(ctx context.Context, schemaName, workspaceID string, req dto.UpdateWorkspaceLoginSettings) (dto.WorkspaceLoginSettings, error) {
	st := newStore(s.db, schemaName)
	realm, err := s.workspaceRealm(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	if err := validateWorkspaceSettings(req); err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	current, err := s.workspaceLoginSettings(ctx, st, workspaceID)
	if err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	changeAccess := req.AppAccess != nil && *req.AppAccess != current.AppAccess
	if (changeAccess || req.GiveCurrentUsersAccess) && current.AccessJob != nil && current.AccessJob.State == accessJobRunning {
		return dto.WorkspaceLoginSettings{}, refused(http.StatusConflict, "access_job_running",
			"Current users are still being given access. Change App access when that is done.")
	}
	if req.AppAccess != nil && *req.AppAccess == AppAccessWithRole && changeAccess {
		if err := s.checkWithRole(ctx, st, workspaceID, realm); err != nil {
			return dto.WorkspaceLoginSettings{}, err
		}
	}
	patch := realmPatch(req, current)
	if len(patch) > 0 {
		if _, err := s.auth.UpdateRealm(ctx, realm, sereniauth.UpdateRealmRequest{Settings: patch}); err != nil {
			return dto.WorkspaceLoginSettings{}, authError(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (workspace_id, require_email_verification, sender_name, verify_invited_users, invite_link_days,
		   verify_link_days, reset_link_hours, verify_added_users)
		 VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8)
		 ON CONFLICT (workspace_id) DO UPDATE SET require_email_verification = EXCLUDED.require_email_verification,
		   sender_name = EXCLUDED.sender_name, verify_invited_users = EXCLUDED.verify_invited_users,
		   invite_link_days = EXCLUDED.invite_link_days, verify_link_days = EXCLUDED.verify_link_days,
		   reset_link_hours = EXCLUDED.reset_link_hours, verify_added_users = EXCLUDED.verify_added_users,
		   last_modified_time = now()`, st.t("workspace_auth_settings")),
		workspaceID, valueOr(req.RequireEmailVerification, current.RequireEmailVerification),
		strings.TrimSpace(valueOr(req.SenderName, current.SenderName)), valueOr(req.VerifyInvitedUsers, current.VerifyInvitedUsers),
		valueOr(req.InviteLinkDays, current.InviteLinkDays), valueOr(req.VerifyLinkDays, current.VerifyLinkDays),
		valueOr(req.ResetLinkHours, current.ResetLinkHours), valueOr(req.VerifyAddedUsers, current.VerifyAddedUsers)); err != nil {
		return dto.WorkspaceLoginSettings{}, app_errors.LogDatabaseError(err, "failed to save workspace login settings")
	}
	for _, t := range req.Templates {
		var err error
		if t.Reset {
			_, err = s.db.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE workspace_id = $1 AND kind = $2`,
				st.t("auth_email_template")), workspaceID, t.Kind)
		} else {
			_, err = s.db.ExecContext(ctx, fmt.Sprintf(
				`INSERT INTO %s (workspace_id, kind, subject, body_html) VALUES ($1, $2, $3, $4)
				 ON CONFLICT (workspace_id, kind) DO UPDATE SET subject = EXCLUDED.subject, body_html = EXCLUDED.body_html,
				   last_modified_time = now()`, st.t("auth_email_template")), workspaceID, t.Kind, t.Subject, t.BodyHTML)
		}
		if err != nil {
			return dto.WorkspaceLoginSettings{}, app_errors.LogDatabaseError(err, "failed to save email template")
		}
	}
	if err := s.saveShared(ctx, st, workspaceID, req, current); err != nil {
		return dto.WorkspaceLoginSettings{}, err
	}
	if req.AppAccess != nil && (changeAccess || req.GiveCurrentUsersAccess) {
		if err := s.changeAppAccess(ctx, st, workspaceID, current.AppAccess, *req.AppAccess, req.GiveCurrentUsersAccess); err != nil {
			return dto.WorkspaceLoginSettings{}, err
		}
	}
	return s.workspaceLoginSettings(ctx, st, workspaceID)
}

// valueOr is the value sent, or the current one when the field was left out
func valueOr[T any](sent *T, current T) T {
	if sent != nil {
		return *sent
	}
	return current
}

func validateWorkspaceSettings(req dto.UpdateWorkspaceLoginSettings) error {
	bad := func(code, msg string) error { return refused(http.StatusBadRequest, code, msg) }
	switch {
	case req.MinPasswordLength != nil && (*req.MinPasswordLength < 8 || *req.MinPasswordLength > 128):
		return bad("invalid_password_length", "Minimum password length is 8 to 128.")
	case req.LockoutFailures != nil && (*req.LockoutFailures < 0 || *req.LockoutFailures > 100):
		return bad("invalid_lockout", "Lock after 1 to 100 failed attempts, or 0 for never.")
	case req.SessionDays != nil && (*req.SessionDays < 1 || *req.SessionDays > 365):
		return bad("invalid_session_days", "Keep users signed in for 1 to 365 days.")
	case req.MaxDevices != nil && (*req.MaxDevices < 0 || *req.MaxDevices > 100):
		return bad("invalid_max_devices", "Devices per user is 1 to 100, or 0 for no limit.")
	case req.AccessTokenMinutes != nil && (*req.AccessTokenMinutes < 1 || *req.AccessTokenMinutes > 1440):
		return bad("invalid_token_lifetime", "Login token lifetime is 1 to 1440 minutes.")
	case req.SenderName != nil && len(*req.SenderName) > 100:
		return bad("invalid_sender_name", "Sender name is at most 100 characters.")
	case req.InviteLinkDays != nil && (*req.InviteLinkDays < 1 || *req.InviteLinkDays > 30):
		return bad("invalid_link_lifetime", "Invite links work for 1 to 30 days.")
	case req.VerifyLinkDays != nil && (*req.VerifyLinkDays < 1 || *req.VerifyLinkDays > 30):
		return bad("invalid_link_lifetime", "Email verification links work for 1 to 30 days.")
	case req.ResetLinkHours != nil && (*req.ResetLinkHours < 1 || *req.ResetLinkHours > 72):
		return bad("invalid_link_lifetime", "Password reset links work for 1 to 72 hours.")
	case req.AppAccess != nil && !validAppAccess(*req.AppAccess):
		return bad("invalid_app_access", "App access is every_app, with_role or chosen.")
	case req.GiveCurrentUsersAccess && req.AppAccess == nil:
		return bad("invalid_app_access", "Say which App access to switch to once current users have access.")
	}
	for _, t := range req.Templates {
		known := false
		for _, k := range templateKinds {
			known = known || k == t.Kind
		}
		if !known {
			return bad("invalid_template", "Templates are verify_email, reset_password, welcome and invite.")
		}
		if !t.Reset && (strings.TrimSpace(t.Subject) == "" || strings.TrimSpace(t.BodyHTML) == "") {
			return bad("invalid_template", "A template needs a subject and a body.")
		}
	}
	if req.UserProfile != nil {
		return validateProfile(*req.UserProfile)
	}
	return nil
}

func validateProfile(p dto.UserProfile) error {
	bad := func(msg string) error { return refused(http.StatusBadRequest, "invalid_user_profile", msg) }
	if len(p.Attributes) > maxAttributes {
		return bad(fmt.Sprintf("At most %d attributes.", maxAttributes))
	}
	seen := map[string]bool{}
	for _, a := range p.Attributes {
		lower := strings.ToLower(a.Name)
		switch {
		case !attributeName.MatchString(a.Name):
			return bad(fmt.Sprintf("%q: a name starts with a letter, then letters, digits, _ . or -, at most 64.", a.Name))
		case standardFields[lower] || strings.HasPrefix(lower, "sereni"):
			return bad(fmt.Sprintf("%q is kept for a standard field.", a.Name))
		case seen[lower]:
			return bad(fmt.Sprintf("%q is listed twice.", a.Name))
		case len(a.Pattern) > maxPatternChars:
			return bad(fmt.Sprintf("%q: the format is at most %d characters.", a.Name, maxPatternChars))
		case len(a.Options) > maxOptions:
			return bad(fmt.Sprintf("%q: at most %d choices.", a.Name, maxOptions))
		case a.MaxLength < 0 || a.MaxValues < 0:
			return bad(fmt.Sprintf("%q: limits can’t be negative.", a.Name))
		}
		if a.Pattern != "" {
			if _, err := regexp.Compile(a.Pattern); err != nil {
				return bad(fmt.Sprintf("%q: the format is not a valid regular expression.", a.Name))
			}
		}
		seen[lower] = true
	}
	return nil
}

// realmPatch builds the realm settings that change
func realmPatch(req dto.UpdateWorkspaceLoginSettings, current dto.WorkspaceLoginSettings) map[string]any {
	patch := map[string]any{}
	if req.SignupEnabled != nil {
		patch["signup_enabled"] = *req.SignupEnabled
	}
	if req.RequireEmailVerification != nil {
		patch["signup_requires_activation"] = *req.RequireEmailVerification
	}
	if req.MinPasswordLength != nil || req.RequireLetterAndDigit != nil {
		length, mixed := current.MinPasswordLength, current.RequireLetterAndDigit
		if req.MinPasswordLength != nil {
			length = *req.MinPasswordLength
		}
		if req.RequireLetterAndDigit != nil {
			mixed = *req.RequireLetterAndDigit
		}
		policy := fmt.Sprintf("length(%d)", length)
		if mixed {
			policy += letterAndDigit
		}
		patch["password_policy"] = policy
	}
	if req.LockoutFailures != nil {
		if *req.LockoutFailures == 0 {
			patch["lockout"] = map[string]any{"enabled": false}
		} else {
			patch["lockout"] = map[string]any{"enabled": true, "failure_factor": *req.LockoutFailures}
		}
	}
	if req.SessionDays != nil || req.AccessTokenMinutes != nil {
		tokens := map[string]any{}
		if req.SessionDays != nil {
			tokens["session_max_seconds"] = *req.SessionDays * 86400
			tokens["session_idle_seconds"] = *req.SessionDays * 86400
		}
		if req.AccessTokenMinutes != nil {
			tokens["access_token_lifespan_seconds"] = *req.AccessTokenMinutes * 60
		}
		patch["tokens"] = tokens
	}
	if req.MaxDevices != nil {
		patch["session_limit"] = map[string]any{"max_sessions": *req.MaxDevices, "behavior": "terminate_oldest"}
	}
	if req.UserProfile != nil {
		patch["user_profile"] = profileSettings(*req.UserProfile)
	}
	return patch
}

// profileSettings is the realm's user_profile. It always lists attributes ([] when none): an absent list would
// let sereni-auth's server-wide whitelist apply.
func profileSettings(p dto.UserProfile) map[string]any {
	attrs := make([]map[string]any, 0, len(p.Attributes))
	for _, a := range p.Attributes {
		m := map[string]any{"name": a.Name, "required": a.Required, "signup": a.Signup}
		if a.MaxLength > 0 {
			m["max_length"] = a.MaxLength
		}
		if a.MaxValues > 0 {
			m["max_values"] = a.MaxValues
		}
		if a.Pattern != "" {
			m["pattern"] = a.Pattern
		}
		if len(a.Options) > 0 {
			m["options"] = a.Options
		}
		attrs = append(attrs, m)
	}
	return map[string]any{
		"fields": map[string]any{
			"email":      map[string]any{"required": true},
			"first_name": map[string]any{"required": p.FirstNameRequired},
			"last_name":  map[string]any{"required": p.LastNameRequired},
		},
		"attributes": attrs,
	}
}

// UpdateBaseLoginSettings saves the "this base" settings, and the base's default roles and Anonymous access
func (s *service) UpdateBaseLoginSettings(ctx context.Context, schemaName, baseID string, req dto.UpdateBaseLoginSettings) (dto.BaseLoginSettings, error) {
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return dto.BaseLoginSettings{}, err
	}
	if req.AllowedOrigins != nil || req.DefaultRoles != nil || req.AnonymousForSignedIn != nil {
		// Once saved for the workspace, these apply to every base: a base's own value would be ignored
		shared, err := st.sharedSettings(ctx, base.WorkspaceID)
		if err != nil {
			return dto.BaseLoginSettings{}, err
		}
		if shared.saved() {
			return dto.BaseLoginSettings{}, refused(http.StatusConflict, "set_for_workspace",
				"Allowed origins, default roles and Anonymous for signed-in users are set for the whole workspace now. Change them in the workspace's Login settings.")
		}
	}
	v, err := st.baseLoginSettings(ctx, baseID)
	if err != nil {
		return dto.BaseLoginSettings{}, err
	}
	if req.RedirectURLs != nil {
		urls, err := cleanURLs(req.RedirectURLs, false)
		if err != nil {
			return dto.BaseLoginSettings{}, err
		}
		if err := checkRedirects(urls, v.RedirectURLs); err != nil {
			return dto.BaseLoginSettings{}, err
		}
		v.RedirectURLs = urls
	}
	if req.AllowedOrigins != nil {
		if v.AllowedOrigins, err = cleanURLs(req.AllowedOrigins, true); err != nil {
			return dto.BaseLoginSettings{}, err
		}
	}
	if req.AnonymousForSignedIn != nil {
		v.AnonymousForSignedIn = *req.AnonymousForSignedIn
	}
	if req.DefaultRoles != nil {
		roles := []string{}
		if len(req.DefaultRoles) > 0 {
			ref, err := s.baseApp(ctx, st, baseID)
			if err != nil {
				return dto.BaseLoginSettings{}, err
			}
			existing, err := s.auth.ListApplicationRoles(ctx, ref.realm, ref.clientID)
			if err != nil {
				return dto.BaseLoginSettings{}, authError(err)
			}
			known := map[string]bool{}
			for _, r := range existing {
				known[r.Name] = true
			}
			for _, r := range req.DefaultRoles {
				switch {
				case isReservedRole(r):
					return dto.BaseLoginSettings{}, refused(http.StatusBadRequest, "builtin_role", "Only your own roles can be default roles.")
				case !known[r]:
					return dto.BaseLoginSettings{}, refused(http.StatusBadRequest, "role_not_found", fmt.Sprintf("No role %q on this base.", r))
				}
				roles = appendOnce(roles, r)
			}
		}
		v.DefaultRoles = roles
	}
	if err := st.saveBaseLoginSettings(ctx, baseID, v); err != nil {
		return dto.BaseLoginSettings{}, err
	}
	return v, nil
}

// cleanURLs checks redirect addresses (full http(s) URLs) or origins (scheme://host[:port], no path)
func cleanURLs(in []string, origins bool) ([]string, error) {
	if len(in) > maxURLs {
		return nil, refused(http.StatusBadRequest, "too_many_addresses", fmt.Sprintf("At most %d addresses.", maxURLs))
	}
	out := []string{}
	for _, raw := range in {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, refused(http.StatusBadRequest, "invalid_address", fmt.Sprintf("%q is not an http(s) address.", raw))
		}
		if origins {
			if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
				return nil, refused(http.StatusBadRequest, "invalid_address", fmt.Sprintf("%q: an app address has no path, e.g. https://app.example.com", raw))
			}
			raw = u.Scheme + "://" + u.Host
		}
		out = appendOnce(out, raw)
	}
	return out, nil
}

// checkRedirects refuses new http addresses except on this computer: the link carries a one-time token, which
// anyone on the way could read. Addresses saved before this rule stay.
func checkRedirects(urls, saved []string) error {
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "http" || isLocalHost(u.Hostname()) || slices.Contains(saved, raw) {
			continue
		}
		return refused(http.StatusBadRequest, "insecure_address",
			fmt.Sprintf("%q must start with https://. Only addresses on localhost may use http://.", raw))
	}
	return nil
}

func isLocalHost(host string) bool {
	host = strings.ToLower(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "127.0.0.1" || host == "::1"
}
