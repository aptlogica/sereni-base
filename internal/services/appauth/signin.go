// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// App login of the base API, /api/v1/{bs}/auth/... (platform.AppLogin). sereni-auth signs users in; SereniBase
// names the realm and application, gives default roles and sends the emails. The username is the email in
// lower case, as for users added in App users.

// emailTimeout bounds finding a user and sending their email after the request was answered
const emailTimeout = 30 * time.Second

// EnsureLogin sets up app login for a base whose API is on, if it isn't yet
func (s *service) EnsureLogin(ctx context.Context, schemaName, baseID, userID string) error {
	if s.auth == nil || !s.auth.Configured() {
		return nil // only secret keys work on this server
	}
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return err
	}
	realm, _, err := st.realm(ctx, base.WorkspaceID)
	if err != nil {
		return err
	}
	app, _, err := st.app(ctx, baseID)
	if err != nil {
		return err
	}
	if realm.Status == tenant.AppAuthStatusOn && app.Status == tenant.AppAuthStatusOn {
		return nil
	}
	_, err = s.enable(ctx, schemaName, baseID, userID, false)
	if errors.Is(err, app_errors.WorkspaceAppAuthOff) {
		return nil // an owner turned the workspace off: it stays off
	}
	return err
}

// CanTurnOn refuses turning a base's API on while its workspace's app login is off. A server without a login
// service has no app login: its base APIs work with secret keys only, as before.
func (s *service) CanTurnOn(ctx context.Context, schemaName, baseID string) error {
	if s.auth == nil || !s.auth.Configured() {
		return nil
	}
	st := newStore(s.db, schemaName)
	base, err := st.base(ctx, baseID)
	if err != nil {
		return err
	}
	realm, found, err := st.realm(ctx, base.WorkspaceID)
	if err != nil {
		return err
	}
	if !found || realm.Status != tenant.AppAuthStatusOn {
		return app_errors.WorkspaceAppAuthOff
	}
	return nil
}

// EnsureLogins runs EnsureLogin for every base whose API was turned on before app login came with it. A base
// that fails is logged and tried again at the next start.
func (s *service) EnsureLogins(ctx context.Context, schemaName string) {
	if s.auth == nil || !s.auth.Configured() {
		return
	}
	st := newStore(s.db, schemaName)
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT b.id::text, COALESCE(b.created_by::text, '') FROM %s a JOIN %s b ON b.id = a.base_id
		 LEFT JOIN %s l ON l.base_id = b.id::text
		 WHERE a.enabled = true AND COALESCE(b.status, 'active') = 'active' AND COALESCE(l.status, '') <> '%s'`,
		st.t("base_api"), st.t("bases"), st.t("base_auth_app"), tenant.AppAuthStatusOn))
	if err != nil {
		logger.Get().Error().Err(err).Msg("could not list bases without app login")
		return
	}
	var bases [][2]string
	for rows.Next() {
		var b [2]string
		if err := rows.Scan(&b[0], &b[1]); err != nil {
			logger.Get().Error().Err(err).Msg("could not read a base without app login")
			continue
		}
		bases = append(bases, b)
	}
	_ = rows.Close()
	for _, b := range bases {
		if err := s.EnsureLogin(ctx, schemaName, b[0], b[1]); err != nil {
			logger.Get().Error().Err(err).Str("base_id", b[0]).Msg("could not set up app login for a base")
		}
	}
}

func (s *service) loginApp(ctx context.Context, from platform.LoginClient) (*store, appRef, error) {
	st := newStore(s.db, from.SchemaName)
	ref, err := s.baseApp(ctx, st, from.BaseID)
	return st, ref, requestError(err)
}

// public makes one sign-in call for the base
func (s *service) public(ctx context.Context, from platform.LoginClient, method, path, token string, body any) (json.RawMessage, error) {
	_, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return nil, err
	}
	out, err := s.auth.Public(ctx, ref.realm, sereniauth.PublicCall{
		Method: method, Path: path, Token: token, ClientIP: from.IP, Body: body})
	return out, requestError(err)
}

func (s *service) Signup(ctx context.Context, from platform.LoginClient, req platform.SignupRequest) (json.RawMessage, error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(req.Email))
	if err != nil {
		return nil, platform.NewError(platform.CodeBadRequest, "email must be a valid email address.")
	}
	st, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return nil, err
	}
	// Without an email the account could never be activated, so nothing is created
	link, linkErr := s.emailLink(ctx, st, ref, req.RedirectURL)
	if errors.Is(linkErr, errRedirectNotSaved) {
		return nil, linkErr
	}
	if linkErr != nil {
		ws, err := st.workspaceSettings(ref.base.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if ws.requireVerification {
			return nil, linkErr
		}
	}
	settings, err := st.effectiveBaseSettings(ctx, from.BaseID)
	if err != nil {
		return nil, err
	}

	body := map[string]any{"username": strings.ToLower(addr.Address), "email": addr.Address, "password": req.Password}
	if v := strings.TrimSpace(req.FirstName); v != "" {
		body["first_name"] = v
	}
	if v := strings.TrimSpace(req.LastName); v != "" {
		body["last_name"] = v
	}
	if len(req.Attributes) > 0 {
		body["attributes"] = req.Attributes
	}
	raw, err := s.auth.Public(ctx, ref.realm, sereniauth.PublicCall{
		Method: http.MethodPost, Path: "/auth/signup", ClientIP: from.IP, Body: body})
	if err != nil {
		return nil, requestError(err)
	}
	var user sereniauth.User
	if err := json.Unmarshal(raw, &user); err != nil {
		return nil, fmt.Errorf("unreadable signup answer: %w", err)
	}

	// The account exists from here on: what follows must not fail the request, or a retry says user_exists
	after := context.WithoutCancel(ctx)
	// Signing up through an app gives access to that app (only): with App access "chosen", the account could
	// otherwise never sign in
	if err := s.giveAccess(after, ref.realm, ref.clientID, user.ID); err != nil {
		logger.Get().Error().Err(err).Str("base_id", from.BaseID).Str("app_user_id", user.ID).Msg("could not give a new app user access to the app")
	}
	if len(settings.DefaultRoles) > 0 {
		if err := s.auth.AssignApplicationRoles(after, ref.realm, user.ID, ref.clientID, settings.DefaultRoles); err != nil {
			logger.Get().Error().Err(err).Str("base_id", from.BaseID).Str("app_user_id", user.ID).Msg("could not give a new app user the default roles")
		}
	}
	if user.PendingActivation {
		if linkErr == nil {
			linkErr = s.emailToken(after, st, ref.realm, ref.base.WorkspaceID, verifyLink, user, link)
		}
		if linkErr != nil {
			logger.Get().Error().Err(linkErr).Str("base_id", from.BaseID).Str("app_user_id", user.ID).Msg("could not send a verification email")
		}
	}
	return raw, nil
}

// SignIn signs the user in to the base's app. A user without access to the app (App access) gets 403: the
// session sereni-auth just started is ended, so no token of it is handed out.
func (s *service) SignIn(ctx context.Context, from platform.LoginClient, email, password string) (json.RawMessage, error) {
	st, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return nil, err
	}
	c, err := s.checkerFor(ctx, st, ref)
	if err != nil {
		return nil, err
	}
	out, err := s.auth.Public(ctx, ref.realm, sereniauth.PublicCall{
		Method: http.MethodPost, Path: "/auth/login", ClientIP: from.IP,
		Body: map[string]string{"application": ref.clientID, "username": strings.ToLower(strings.TrimSpace(email)), "password": password}})
	if err != nil || len(c.required) == 0 {
		return out, requestError(err)
	}
	var session struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if json.Unmarshal(out, &session) != nil || session.AccessToken == "" {
		// Cookie transport, or an answer we can't read: the access check can't be made, so nothing is handed out
		logger.Get().Error().Str("base_id", from.BaseID).Msg("sign-in answer has no access token to check app access with")
		return nil, errLoginUnavailable
	}
	if _, err = s.verify(ctx, c, sereniauth.VerifyRequest{Token: session.AccessToken}); err == nil {
		return out, nil
	}
	if session.RefreshToken != "" {
		end := sereniauth.PublicCall{Method: http.MethodPost, Path: "/auth/logout", ClientIP: from.IP,
			Body: map[string]string{"refresh_token": session.RefreshToken}}
		if _, lerr := s.auth.Public(context.WithoutCancel(ctx), ref.realm, end); lerr != nil {
			logger.Get().Error().Err(lerr).Str("base_id", from.BaseID).Msg("could not end the session of a user refused at sign-in")
		}
	}
	return nil, requestError(err)
}

// Refresh, SignOut and UserInfo take only tokens of this base's app: App A's tokens don't work with App B's key

func (s *service) Refresh(ctx context.Context, from platform.LoginClient, refreshToken string) (json.RawMessage, error) {
	return s.ownPublic(ctx, from, http.MethodPost, "/auth/refresh", refreshToken, "", map[string]string{"refresh_token": refreshToken})
}

func (s *service) SignOut(ctx context.Context, from platform.LoginClient, refreshToken string) error {
	_, err := s.ownPublic(ctx, from, http.MethodPost, "/auth/logout", refreshToken, "", map[string]string{"refresh_token": refreshToken})
	return err
}

func (s *service) UserInfo(ctx context.Context, from platform.LoginClient, token string) (json.RawMessage, error) {
	return s.ownPublic(ctx, from, http.MethodGet, "/auth/userinfo", token, token, nil)
}

// ownPublic is public for a call that carries a token of the user (owned): it must be the app's own
func (s *service) ownPublic(ctx context.Context, from platform.LoginClient, method, path, owned, token string, body any) (json.RawMessage, error) {
	_, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return nil, err
	}
	if err := sameApp(owned, ref); err != nil {
		return nil, err
	}
	out, err := s.auth.Public(ctx, ref.realm, sereniauth.PublicCall{
		Method: method, Path: path, Token: token, ClientIP: from.IP, Body: body})
	return out, requestError(err)
}

// UpdateProfile and ChangePassword are for users who may still use the app: their token is checked live first
func (s *service) UpdateProfile(ctx context.Context, from platform.LoginClient, token string, req platform.ProfileUpdate) (json.RawMessage, error) {
	if _, err := s.appUser(ctx, from, token); err != nil {
		return nil, err
	}
	return s.ownPublic(ctx, from, http.MethodPatch, "/auth/profile", token, token, req)
}

func (s *service) ChangePassword(ctx context.Context, from platform.LoginClient, token, current, next string) (json.RawMessage, error) {
	if _, err := s.appUser(ctx, from, token); err != nil {
		return nil, err
	}
	return s.ownPublic(ctx, from, http.MethodPost, "/auth/change-password", token, token,
		map[string]string{"current_password": current, "new_password": next})
}

// appUser returns the user of a token of this app, when they are signed in and have access to the app
func (s *service) appUser(ctx context.Context, from platform.LoginClient, token string) (string, error) {
	st, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return "", err
	}
	if err := sameApp(token, ref); err != nil {
		return "", err
	}
	c, err := s.checkerFor(ctx, st, ref)
	if err != nil {
		return "", err
	}
	v, err := s.verify(ctx, c, sereniauth.VerifyRequest{Token: token})
	if err != nil {
		return "", requestError(err)
	}
	return v.UserID, nil
}

// Permissions reads what the roles of the user allow, as decide does for one call: Authenticated counts, and
// Anonymous where it applies to signed-in users
func (s *service) Permissions(ctx context.Context, from platform.LoginClient, token string) (platform.Permissions, error) {
	out := platform.Permissions{Roles: []string{}, Tables: []platform.TablePermission{}, Folders: []platform.FolderPermission{}}
	st, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return out, err
	}
	roles := []string{RoleAnonymous}
	if token != "" {
		userID, err := s.appUser(ctx, from, token)
		if err != nil {
			return out, err
		}
		custom, counting, err := s.countingRoles(ctx, st, ref, userID)
		if err != nil {
			return out, err
		}
		out.UserID = &userID
		out.Roles = append(out.Roles, custom...)
		roles = counting
	}
	grants, err := s.grantsOf(ctx, ref.realm, ref.clientID, roles)
	if err != nil {
		return out, requestError(err)
	}
	out.ManageUsers = token != "" && grants[ManageUsersGrant]
	out.ManageBase = token != "" && grants[ManageBaseGrant]
	may := func(resource string) (dto.RuleCell, bool) {
		cell := cellOf(grants, resource)
		if token == "" {
			// Nobody signed in owns records or files
			if cell.Read == ScopeOwn {
				cell.Read = ScopeNone
			}
			if cell.Write == ScopeOwn {
				cell.Write = ScopeNone
			}
		}
		return cell, cell.Read != ScopeNone || cell.Write != ScopeNone
	}
	tables, err := st.tables(ctx, from.BaseID)
	if err != nil {
		return out, err
	}
	for _, t := range tables {
		resource, ok := GrantResource(t.Alias)
		if !ok {
			continue
		}
		if cell, any := may(resource); any {
			out.Tables = append(out.Tables, platform.TablePermission{
				ID: platform.EncodeUUID(platform.PrefixTable, t.ID), Name: t.Title, Read: cell.Read, Write: cell.Write})
		}
	}
	folders, err := st.folders(ctx, from.BaseID)
	if err != nil {
		return out, err
	}
	for _, f := range folders {
		if cell, any := may(FolderResource(f.Name)); any {
			out.Folders = append(out.Folders, platform.FolderPermission{Name: f.Name, Read: cell.Read, Write: cell.Write})
		}
	}
	return out, nil
}

// countingRoles are the custom roles a user has on the base, and every role whose rules count for them:
// Authenticated too, and Anonymous when the base says so
func (s *service) countingRoles(ctx context.Context, st *store, ref appRef, userID string) (custom, counting []string, err error) {
	held, err := s.auth.GetUserRoles(ctx, ref.realm, userID)
	if err != nil {
		return nil, nil, requestError(err)
	}
	settings, err := st.effectiveBaseSettings(ctx, ref.base.ID)
	if err != nil {
		return nil, nil, err
	}
	custom, _ = splitAccess(held.ApplicationRoles[ref.clientID])
	counting = append([]string{RoleAuthenticated}, custom...)
	if settings.AnonymousForSignedIn {
		counting = append(counting, RoleAnonymous)
	}
	return custom, counting, nil
}

// grantsOf are the grants any of the roles of an application holds
func (s *service) grantsOf(ctx context.Context, realm, clientID string, roles []string) (map[string]bool, error) {
	grants := map[string]bool{}
	for _, r := range roles {
		list, err := s.auth.ListRoleGrants(ctx, realm, clientID, r)
		if sereniauth.IsCode(err, sereniauth.CodeRoleNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, g := range list {
			grants[g.Name] = true
		}
	}
	return grants, nil
}

func (s *service) UserProfile(ctx context.Context, from platform.LoginClient) (json.RawMessage, error) {
	return s.public(ctx, from, http.MethodGet, "/auth/user-profile", "", nil)
}

func (s *service) SetPassword(ctx context.Context, from platform.LoginClient, oneTimeToken, password string) error {
	_, err := s.public(ctx, from, http.MethodPost, "/auth/password", "", map[string]string{"token": oneTimeToken, "new_password": password})
	return err
}

// VerifyEmail uses the token of a verification email. When that activated the account, the welcome email follows
// after the answer; a problem with it is only logged.
func (s *service) VerifyEmail(ctx context.Context, from platform.LoginClient, oneTimeToken string) (json.RawMessage, error) {
	st, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return nil, err
	}
	out, err := s.auth.Public(ctx, ref.realm, sereniauth.PublicCall{
		Method: http.MethodPost, Path: "/auth/verify-email", ClientIP: from.IP, Body: map[string]string{"token": oneTimeToken}})
	if err != nil {
		return out, requestError(err)
	}
	var verified struct {
		UserID    string `json:"user_id"`
		Activated bool   `json:"activated"`
	}
	if s.mailer != nil && json.Unmarshal(out, &verified) == nil && verified.Activated && verified.UserID != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), emailTimeout)
			defer cancel()
			if err := s.sendWelcome(ctx, st, ref, verified.UserID); err != nil {
				logger.Get().Error().Err(err).Str("base_id", from.BaseID).Str("app_user_id", verified.UserID).Msg("could not send a welcome email")
			}
		}()
	}
	return out, nil
}

func (s *service) sendWelcome(ctx context.Context, st *store, ref appRef, userID string) error {
	u, err := s.auth.GetUser(ctx, ref.realm, userID)
	if err != nil {
		return err
	}
	settings, err := st.workspaceSettings(ref.base.WorkspaceID)
	if err != nil {
		return err
	}
	link, err := s.emailLink(ctx, st, ref, "") // a custom text may link to the app
	if err != nil {
		link = ""
	}
	return s.sendEmail(ctx, st, ref.base.WorkspaceID, welcomeKind, settings, u, link, time.Time{})
}

func (s *service) ForgotPassword(ctx context.Context, from platform.LoginClient, email, redirectURL string) error {
	return s.emailAccount(ctx, from, email, redirectURL, resetLink,
		func(u sereniauth.User) bool { return u.Enabled })
}

func (s *service) ResendVerification(ctx context.Context, from platform.LoginClient, email, redirectURL string) error {
	return s.emailAccount(ctx, from, email, redirectURL, verifyLink,
		// Not a blocked user: the link would let them back in
		func(u sereniauth.User) bool { return u.PendingActivation || (u.Enabled && !u.EmailVerified) })
}

// emailAccount sends a one-time link to the account with this email, if there is one and it is eligible. That
// happens after the answer, so neither the answer nor its time tells whether the account exists.
func (s *service) emailAccount(ctx context.Context, from platform.LoginClient, email, redirectURL string, kind linkKind, eligible func(sereniauth.User) bool) error {
	addr, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil {
		return platform.NewError(platform.CodeBadRequest, "email must be a valid email address.")
	}
	st, ref, err := s.loginApp(ctx, from)
	if err != nil {
		return err
	}
	link, err := s.emailLink(ctx, st, ref, redirectURL)
	if err != nil {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), emailTimeout)
		defer cancel()
		page, err := s.auth.ListUsers(ctx, ref.realm, sereniauth.UserQuery{Email: addr.Address, Exact: true, PageSize: 2})
		if err == nil {
			for _, u := range page.Items {
				if strings.EqualFold(u.Email, addr.Address) && eligible(u) {
					err = s.emailToken(ctx, st, ref.realm, ref.base.WorkspaceID, kind, u, link)
				}
			}
		}
		if err != nil {
			logger.Get().Error().Err(err).Str("base_id", from.BaseID).Str("email_kind", kind.template).Msg("could not send an app login email")
		}
	}()
	return nil
}

// errRedirectNotSaved refuses an address the owner didn't save: otherwise anyone with the public key could have a
// link with a working token emailed that opens their own site
var errRedirectNotSaved = func() error {
	out := platform.NewError("redirect_not_allowed",
		"redirect_url is not one of the base's redirect addresses. It must be exactly as saved in Developer > Login settings.")
	out.HTTPStatus = http.StatusBadRequest
	return out
}()

// emailLink is where the base's email links point, or why no email can be sent: the address the app asked for, which
// must be exactly one of the saved ones, or else the first
func (s *service) emailLink(ctx context.Context, st *store, ref appRef, asked string) (string, error) {
	if s.mailer == nil {
		return "", platform.NewError(platform.CodeUnavailable, "Email is not set up on this server, so this can't be used.")
	}
	settings, err := st.baseLoginSettings(ctx, ref.base.ID)
	if err != nil {
		return "", err
	}
	if len(settings.RedirectURLs) == 0 {
		out := platform.NewError("no_redirect_address",
			"The base has no redirect address, so email links have nowhere to go. An owner adds one in Developer > Login settings.")
		out.HTTPStatus = http.StatusConflict
		return "", out
	}
	if asked == "" {
		return settings.RedirectURLs[0], nil
	}
	if !slices.Contains(settings.RedirectURLs, asked) {
		return "", errRedirectNotSaved
	}
	return asked, nil
}
