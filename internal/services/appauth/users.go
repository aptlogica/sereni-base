// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/email"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// App users (screen 5). One account per workspace (its realm); roles are per base. Every call takes the realm
// from SereniBase's tables, never from the request.

const maxPageSize = 100

// userStatus: blocked (disabled), pending (invited or signed up, not activated yet), active.
// Whether the email is confirmed is separate: EmailVerified.
func userStatus(u sereniauth.User) string {
	switch {
	case !u.Enabled && u.PendingActivation:
		return "pending"
	case !u.Enabled:
		return "blocked"
	}
	return "active"
}

func toAppUser(u sereniauth.User) dto.AppUser {
	emailAddr := u.Email
	if emailAddr == "" {
		emailAddr = u.Username
	}
	return dto.AppUser{
		ID: u.ID, Email: emailAddr, FirstName: u.FirstName, LastName: u.LastName, Status: userStatus(u), PendingReason: u.PendingReason,
		EmailVerified: u.EmailVerified, Attributes: u.Attributes, CreatedAt: u.CreatedAt,
	}
}

// usersScope is the workspace's realm, and the base's application when a base was named
type usersScope struct {
	workspaceID, realm string
	base               *appRef
	st                 *store
}

func (s *service) usersScope(ctx context.Context, st *store, workspaceID, baseID string) (usersScope, error) {
	realm, err := s.workspaceRealm(ctx, st, workspaceID)
	if err != nil {
		return usersScope{}, err
	}
	scope := usersScope{workspaceID: workspaceID, realm: realm, st: st}
	if baseID != "" {
		ref, err := s.baseApp(ctx, st, baseID)
		if err != nil {
			return usersScope{}, err
		}
		if ref.base.WorkspaceID != workspaceID {
			return usersScope{}, refused(http.StatusBadRequest, "base_not_in_workspace", "The base is not in this workspace.")
		}
		scope.base = &ref
	}
	return scope, nil
}

// rolesOn returns the user's custom roles on the scope's base, and whether they have access to it
func (s *service) rolesOn(ctx context.Context, scope usersScope, userID string) ([]string, bool, error) {
	if scope.base == nil {
		return nil, false, nil
	}
	roles, err := s.auth.GetUserRoles(ctx, scope.realm, userID)
	if err != nil {
		return nil, false, authError(err)
	}
	out, access := splitAccess(roles.ApplicationRoles[scope.base.clientID])
	return out, access, nil
}

// enabledFor is the filter sereni-auth has for a status, which knows enabled only: active users
// are enabled, pending and blocked ones are not. nil: any status.
func enabledFor(status string) *bool {
	var on bool
	switch status {
	case "active":
		on = true
	case "pending", "blocked":
	default:
		return nil
	}
	return &on
}

// ListUsers pages the workspace's app users; with baseID each user carries their roles on that base
func (s *service) ListUsers(ctx context.Context, schemaName, workspaceID, baseID, search, status string, page, pageSize int) (dto.AppUserPage, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, baseID)
	if err != nil {
		return dto.AppUserPage{}, err
	}
	q := sereniauth.UserQuery{Search: strings.TrimSpace(search), Page: max(page, 1), PageSize: pageSize}
	if q.PageSize <= 0 || q.PageSize > maxPageSize {
		q.PageSize = 20
	}
	// The page is then narrowed to the exact status, so a filtered page can hold fewer users than page_size
	// while has_more is still true
	q.Enabled = enabledFor(status)
	res, err := s.auth.ListUsers(ctx, scope.realm, q)
	if err != nil {
		return dto.AppUserPage{}, authError(err)
	}
	users := res.Items[:0:0]
	for _, u := range res.Items {
		if status == "" || userStatus(u) == status {
			users = append(users, u)
		}
	}
	out := dto.AppUserPage{Items: make([]dto.AppUser, len(users)), Page: res.Page, PageSize: res.PageSize, HasMore: res.HasMore}
	var apps []workspaceApp
	if scope.base == nil && len(users) > 0 {
		// Without a base, each user carries the roles they hold in any app
		if apps, err = st.workspaceApps(ctx, workspaceID); err != nil {
			return dto.AppUserPage{}, err
		}
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, accessLookups)
	for i, u := range users {
		out.Items[i] = toAppUser(u)
		if scope.base == nil && len(apps) == 0 {
			continue
		}
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if scope.base == nil {
				if held, err := s.auth.GetUserRoles(ctx, scope.realm, id); err == nil {
					out.Items[i].Roles = rolesEverywhere(held, apps)
				}
				return
			}
			if roles, access, err := s.rolesOn(ctx, scope, id); err == nil {
				out.Items[i].Roles = roles
				out.Items[i].HasAccess = &access
			}
		}(i, u.ID)
	}
	wg.Wait()
	return out, nil
}

// GetUser returns a user, their roles on the base and their sessions
func (s *service) GetUser(ctx context.Context, schemaName, workspaceID, baseID, userID string) (dto.AppUserDetail, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, baseID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	return s.userDetail(ctx, scope, userID)
}

func (s *service) userDetail(ctx context.Context, scope usersScope, userID string) (dto.AppUserDetail, error) {
	u, err := s.auth.GetUser(ctx, scope.realm, userID)
	if err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	out := dto.AppUserDetail{AppUser: toAppUser(u), Sessions: []dto.AppUserSession{}}
	held, err := s.auth.GetUserRoles(ctx, scope.realm, userID)
	if err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	if scope.base != nil {
		var access bool
		out.Roles, access = splitAccess(held.ApplicationRoles[scope.base.clientID])
		out.HasAccess = &access
	}
	apps, err := scope.st.workspaceApps(ctx, scope.workspaceID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	out.Apps = userApps(apps, held)
	if out.AppAccess, _, err = scope.st.accessState(ctx, scope.workspaceID); err != nil {
		return dto.AppUserDetail{}, err
	}
	sessions, err := s.auth.ListSessions(ctx, scope.realm, userID)
	if err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	for _, se := range sessions {
		thisBase := false
		if scope.base != nil {
			for _, app := range se.Applications {
				thisBase = thisBase || app == scope.base.clientID
			}
		}
		out.Sessions = append(out.Sessions, dto.AppUserSession{
			ID: se.ID, IPAddress: se.IPAddress, StartedAt: se.StartedAt, LastAccessAt: se.LastAccessAt, ThisBase: thisBase,
		})
	}
	if s.mailer != nil {
		last, found, err := s.mailer.Latest(ctx, userID)
		if err != nil { // the user is worth showing without it
			logger.Get().Error().Err(err).Str("app_user_id", userID).Msg("could not read the last email of an app user")
		} else if found {
			out.LastEmail = &dto.AppUserEmail{Kind: last.Kind, Status: last.Status, At: last.At}
		}
	}
	return out, nil
}

// CreateUser adds a user with a password (welcome email, without the password), or invites one (invite email with a
// set-password link). Roles are given on the base named. The email of a user added with a password is marked verified
// when the workspace's verify_added_users is on: whoever adds them vouches for the address.
func (s *service) CreateUser(ctx context.Context, schemaName, workspaceID string, req dto.CreateAppUserRequest) (dto.AppUserDetail, error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(req.Email))
	if err != nil {
		return dto.AppUserDetail{}, refused(http.StatusBadRequest, "invalid_email", "Enter a valid email address.")
	}
	if !req.Invite && req.Password == "" {
		return dto.AppUserDetail{}, refused(http.StatusBadRequest, "password_required", "Set a password, or send an invite.")
	}
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, req.BaseID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	if err := checkCustomRoles(req.Roles); err != nil {
		return dto.AppUserDetail{}, err
	}
	// Without a base the user is made for the workspace: roles in every app, access to the apps chosen
	var apps, chosen []workspaceApp
	req.BaseIDs = trimmedIDs(req.BaseIDs)
	if scope.base == nil {
		if len(req.Roles) > 0 {
			if err := s.importRoles(ctx, st, workspaceID, scope.realm); err != nil {
				return dto.AppUserDetail{}, err
			}
			if err := s.checkWorkspaceRoles(ctx, st, workspaceID, req.Roles); err != nil {
				return dto.AppUserDetail{}, err
			}
		}
		if apps, err = st.workspaceApps(ctx, workspaceID); err != nil {
			return dto.AppUserDetail{}, err
		}
		if len(req.BaseIDs) > 0 {
			if chosen, err = appsFor(apps, req.BaseIDs); err != nil {
				return dto.AppUserDetail{}, err
			}
		}
	}
	var link string
	settings, err := st.workspaceSettings(workspaceID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	create := sereniauth.CreateUserRequest{
		Username: strings.ToLower(addr.Address), Email: addr.Address, FirstName: strings.TrimSpace(req.FirstName),
		LastName: strings.TrimSpace(req.LastName), Attributes: req.Attributes, Password: req.Password, Invite: req.Invite,
	}
	if req.Invite {
		if link, err = s.inviteLinkBase(ctx, st, scope, req); err != nil {
			return dto.AppUserDetail{}, err
		}
		if s.mailer == nil {
			return dto.AppUserDetail{}, refused(http.StatusServiceUnavailable, "email_not_configured", "Email is not set up on this server, so invites can’t be sent. Set a password instead.")
		}
		create.VerifyEmail = settings.verifyInvited
		create.TTLSeconds = int64(settings.linkLifetime("invite").Seconds())
	}
	created, err := s.auth.CreateUser(ctx, scope.realm, create)
	if err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	{
		var err error
		if scope.base != nil {
			// A user made for a base may use its app (App access), and gets the roles asked for there
			err = s.giveAccess(ctx, scope.realm, scope.base.clientID, created.ID)
			if err == nil && len(req.Roles) > 0 {
				err = s.auth.AssignApplicationRoles(ctx, scope.realm, created.ID, scope.base.clientID, req.Roles)
			}
		} else {
			for _, a := range chosen {
				if err = s.giveAccess(ctx, scope.realm, a.ClientID, created.ID); err != nil {
					break
				}
			}
			for _, a := range apps {
				if err != nil || len(req.Roles) == 0 {
					break
				}
				err = s.auth.AssignApplicationRoles(ctx, scope.realm, created.ID, a.ClientID, req.Roles)
			}
		}
		if err == nil && !req.Invite && settings.verifyAdded {
			var verified sereniauth.User
			if verified, err = s.auth.SetEmailVerified(ctx, scope.realm, created.ID, true); err == nil {
				created.User = verified
			}
		}
		if err != nil {
			// Without the account the call can simply be repeated; with it, a retry would say user_exists
			if undo := s.auth.DeleteUser(context.WithoutCancel(ctx), scope.realm, created.ID); undo != nil {
				logger.Get().Error().Err(undo).Str("app_user_id", created.ID).Msg("could not remove a new app user that could not be set up")
			}
			return dto.AppUserDetail{}, authError(err)
		}
	}
	var emailErr error
	emailKind := inviteLink.template
	if req.Invite && created.SetPasswordToken != nil {
		emailErr = s.sendLink(ctx, st, workspaceID, inviteLink, settings, created.User, link, *created.SetPasswordToken)
	} else if !req.Invite && s.mailer != nil {
		emailKind = welcomeKind
		if link, err = s.inviteLinkBase(ctx, st, scope, req); err != nil { // only a custom text links to the app
			link = ""
		}
		emailErr = s.sendEmail(ctx, st, workspaceID, welcomeKind, settings, created.User, link, time.Time{})
	}
	out, err := s.userDetail(ctx, scope, created.ID)
	if err != nil { // the user exists, so the request doesn't fail
		logger.Get().Error().Err(err).Str("app_user_id", created.ID).Msg("could not read a new app user back")
		out = dto.AppUserDetail{AppUser: toAppUser(created.User), Sessions: []dto.AppUserSession{}}
		out.Roles = req.Roles
		out.Apps = []dto.AppUserApp{}
	}
	if emailErr != nil { // the user exists, so the request doesn't fail: the answer says the email did
		logger.Get().Error().Err(emailErr).Str("app_user_id", created.ID).Str("kind", emailKind).Msg("could not queue the email of a new app user")
		out.LastEmail = &dto.AppUserEmail{Kind: emailKind, Status: tenant.EmailStatusFailed, At: time.Now()}
	}
	return out, nil
}

func checkCustomRoles(roles []string) error {
	for _, r := range roles {
		if isBuiltinRole(r) {
			return refused(http.StatusBadRequest, "builtin_role", "Anonymous and Authenticated can’t be given to users.")
		}
		if isReservedRole(r) {
			return refused(http.StatusBadRequest, "builtin_role", "Access to an app is given with the user's apps, not as a role.")
		}
	}
	return nil
}

func (s *service) UpdateUser(ctx context.Context, schemaName, workspaceID, baseID, userID string, req dto.UpdateAppUserRequest) (dto.AppUserDetail, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, baseID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	if _, err := s.auth.UpdateUser(ctx, scope.realm, userID, sereniauth.UpdateUserRequest{
		Email: req.Email, FirstName: req.FirstName, LastName: req.LastName, Attributes: req.Attributes,
	}); err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	return s.userDetail(ctx, scope, userID)
}

func (s *service) DeleteUser(ctx context.Context, schemaName, workspaceID, userID string) error {
	st := newStore(s.db, schemaName)
	realm, err := s.workspaceRealm(ctx, st, workspaceID)
	if err != nil {
		return err
	}
	return authError(s.auth.DeleteUser(ctx, realm, userID))
}

// UserAction runs block, unblock, activate, password-reset, resend-invite, resend-verification or sign-out
func (s *service) UserAction(ctx context.Context, schemaName, workspaceID, baseID, userID, action, linkBaseID string) (dto.AppUserDetail, error) {
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, baseID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	switch action {
	case "block", "unblock", "activate":
		call := map[string]string{"block": "disable", "unblock": "enable", "activate": "activate"}[action]
		if _, err := s.auth.UserAction(ctx, scope.realm, userID, call); err != nil {
			return dto.AppUserDetail{}, authError(err)
		}
	case "sign-out":
		if err := s.auth.LogoutUser(ctx, scope.realm, userID); err != nil {
			return dto.AppUserDetail{}, authError(err)
		}
	case "password-reset", "resend-invite", "resend-verification":
		kind := map[string]linkKind{"password-reset": resetLink, "resend-invite": inviteLink, "resend-verification": verifyLink}[action]
		link, err := s.linkFor(ctx, st, scope, userID, linkBaseID)
		if err != nil {
			return dto.AppUserDetail{}, err
		}
		if s.mailer == nil {
			return dto.AppUserDetail{}, refused(http.StatusServiceUnavailable, "email_not_configured", "Email is not set up on this server.")
		}
		u, err := s.auth.GetUser(ctx, scope.realm, userID)
		if err != nil {
			return dto.AppUserDetail{}, authError(err)
		}
		if u.Email == "" {
			return dto.AppUserDetail{}, refused(http.StatusBadRequest, "no_email", "This user has no email address.")
		}
		if err := s.emailToken(ctx, st, scope.realm, workspaceID, kind, u, link); err != nil {
			return dto.AppUserDetail{}, authError(err)
		}
	default:
		return dto.AppUserDetail{}, refused(http.StatusBadRequest, "invalid_action", "Unknown user action.")
	}
	return s.userDetail(ctx, scope, userID)
}

// SetUserRoles makes the user's roles on the base exactly the list given. An empty workspaceID means the base's.
func (s *service) SetUserRoles(ctx context.Context, schemaName, workspaceID, baseID, userID string, roles []string) (dto.AppUserDetail, error) {
	if baseID == "" {
		return dto.AppUserDetail{}, refused(http.StatusBadRequest, "base_required", "Roles are set per base.")
	}
	if err := checkCustomRoles(roles); err != nil {
		return dto.AppUserDetail{}, err
	}
	st := newStore(s.db, schemaName)
	if workspaceID == "" {
		// Called on the base's route: the workspace is the base's own
		base, err := st.base(ctx, baseID)
		if err != nil {
			return dto.AppUserDetail{}, err
		}
		workspaceID = base.WorkspaceID
	}
	scope, err := s.usersScope(ctx, st, workspaceID, baseID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	current, _, err := s.rolesOn(ctx, scope, userID)
	if err != nil {
		return dto.AppUserDetail{}, err
	}
	if err := s.applyRoles(ctx, scope.realm, scope.base.clientID, userID, current, roles); err != nil {
		return dto.AppUserDetail{}, authError(err)
	}
	return s.userDetail(ctx, scope, userID)
}

// applyRoles makes the user's roles of one application exactly roles. New ones are given first, so a role that
// is refused leaves the user with what they had.
func (s *service) applyRoles(ctx context.Context, realm, clientID, userID string, current, roles []string) error {
	want := map[string]bool{}
	for _, r := range roles {
		want[r] = true
	}
	have := map[string]bool{}
	for _, r := range current {
		have[r] = true
	}
	var add []string
	for _, r := range roles {
		if !have[r] {
			add = appendOnce(add, r)
		}
	}
	if len(add) > 0 {
		if err := s.auth.AssignApplicationRoles(ctx, realm, userID, clientID, add); err != nil {
			return err
		}
	}
	for _, r := range current {
		if !want[r] {
			if err := s.auth.UnassignApplicationRole(ctx, realm, userID, clientID, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// linkBase is the first allowed redirect address of the base, where email links point. Without a base: of the
// first base in prefer, or else of the workspace's apps, that has one.
func (s *service) linkBase(ctx context.Context, st *store, scope usersScope, prefer ...string) (string, error) {
	if scope.base == nil {
		return s.linkBaseFor(ctx, st, scope.workspaceID, prefer)
	}
	v, err := st.baseLoginSettings(ctx, scope.base.base.ID)
	if err != nil {
		return "", err
	}
	if len(v.RedirectURLs) == 0 {
		return "", refused(http.StatusConflict, "no_redirect_address",
			"Add an allowed redirect address in Login settings first: email links point there.")
	}
	return v.RedirectURLs[0], nil
}

func withToken(link, token, kind string) string {
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	q := u.Query()
	q.Set("token", token)
	q.Set("type", kind)
	u.RawQuery = q.Encode()
	return u.String()
}

// welcomeKind is the template for a user who can sign in: after verification, or when added with a password
const welcomeKind = "welcome"

// linkKind is an email with a one-time link: the token's purpose, the template, and the type added to the link
type linkKind struct{ purpose, template, linkType string }

var (
	inviteLink = linkKind{sereniauth.PurposeSetPassword, "invite", "invite"}
	resetLink  = linkKind{sereniauth.PurposeReset, "reset_password", "password-reset"}
	verifyLink = linkKind{sereniauth.PurposeVerifyEmail, "verify_email", "verification"}
)

// emailToken issues a one-time token, with the lifetime of the workspace's settings, and emails the link with it
func (s *service) emailToken(ctx context.Context, st *store, realm, workspaceID string, kind linkKind, u sereniauth.User, link string) error {
	settings, err := st.workspaceSettings(workspaceID)
	if err != nil {
		return err
	}
	token, err := s.auth.IssueOneTimeToken(ctx, realm, u.ID, sereniauth.OneTimeTokenRequest{
		Purpose:     kind.purpose,
		Activate:    kind == verifyLink,
		VerifyEmail: kind == inviteLink && settings.verifyInvited,
		TTLSeconds:  int64(settings.linkLifetime(kind.template).Seconds()),
	})
	if err != nil {
		return err
	}
	return s.sendLink(ctx, st, workspaceID, kind, settings, u, link, token)
}

func (s *service) sendLink(ctx context.Context, st *store, workspaceID string, kind linkKind, settings workspaceRow, u sereniauth.User, link string, token sereniauth.IssuedToken) error {
	lifetime := settings.linkLifetime(kind.template)
	expires := time.Now().Add(lifetime)
	if token.ExpiresAt != nil {
		expires = *token.ExpiresAt
	}
	return s.sendEmail(ctx, st, workspaceID, kind.template, settings, u, withToken(link, token.Token, kind.linkType), expires)
}

// sendEmail fills in a template and queues it. The link carries a one-time token: it is never logged.
func (s *service) sendEmail(ctx context.Context, st *store, workspaceID, kind string, settings workspaceRow, u sereniauth.User, link string, expires time.Time) error {
	if s.mailer == nil || u.Email == "" {
		return nil
	}
	t := st.template(ctx, workspaceID, kind)
	workspace := st.workspaceTitle(ctx, workspaceID)
	name := u.FirstName
	if name == "" {
		name = "there"
	}
	expiresIn := ""
	if lifetime := settings.linkLifetime(kind); lifetime > 0 {
		expiresIn = email.Lifetime(lifetime)
	}
	// The subject is plain text. The body is HTML, and with public sign-up anyone can choose a first name: every
	// value is escaped there.
	fill := func(text string, value func(string) string) string {
		return strings.NewReplacer("{{link}}", value(link), "{{workspace}}", value(workspace), "{{first_name}}", value(name),
			"{{expires_in}}", value(expiresIn)).Replace(text)
	}
	plain := func(v string) string { return v }
	err := s.mailer.Enqueue(email.EmailJob{
		To: u.Email, Subject: fill(t.Subject, plain), Body: fill(t.BodyHTML, html.EscapeString),
		FromName: settings.senderName, Kind: kind, UserID: u.ID, ExpiresAt: expires,
	})
	if err != nil {
		return refused(http.StatusServiceUnavailable, "email_not_sent", "The email could not be queued. Try again later.")
	}
	return nil
}

func (st *store) workspaceTitle(ctx context.Context, workspaceID string) string {
	var title string
	_ = st.db.QueryRow(fmt.Sprintf(`SELECT title FROM %s WHERE id::text = $1`, st.t("workspaces")), workspaceID).Scan(&title)
	return title
}
