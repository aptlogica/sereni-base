// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// App users for the base API (platform.AppUsers): what a secret key with users:manage may do, and a signed-in user
// whose role may manage app users, within CheckUserChange. A key belongs to one base while the accounts are the workspace's, so every call looks only at users with a role on that base.

// roleLookups is how many users' roles are asked at once for a page
const roleLookups = 10

func (s *service) ListAppUsers(ctx context.Context, schemaName, baseID string, q platform.AppUserQuery) ([]platform.AppUser, bool, error) {
	ref, err := s.baseApp(ctx, newStore(s.db, schemaName), baseID)
	if err != nil {
		return nil, false, usersError(err)
	}
	query := sereniauth.UserQuery{Search: strings.TrimSpace(q.Search), Page: q.Page, PageSize: q.Limit, Enabled: enabledFor(q.Status)}
	page, err := s.auth.ListUsers(ctx, ref.realm, query)
	if err != nil {
		return nil, false, usersError(err)
	}
	// sereni-auth can't filter on a role or the exact status, so the page is narrowed here
	var users []sereniauth.User
	for _, u := range page.Items {
		if q.Status == "" || userStatus(u) == q.Status {
			users = append(users, u)
		}
	}
	roles := make([][]string, len(users))
	errs := make([]error, len(users))
	slots := make(chan struct{}, roleLookups)
	var wg sync.WaitGroup
	for i, u := range users {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			roles[i], errs[i] = s.baseRoles(ctx, ref, id)
		}(i, u.ID)
	}
	wg.Wait()
	out := []platform.AppUser{}
	for i, u := range users {
		if isNotFound(errs[i]) {
			continue // deleted since the page was read
		}
		if errs[i] != nil {
			// Leaving the user out would look as if they had no role here
			return nil, false, usersError(errs[i])
		}
		if len(roles[i]) > 0 {
			out = append(out, apiUser(u, roles[i]))
		}
	}
	return out, page.HasMore, nil
}

// CreateAppUser adds or invites a user as Developer › App users does, with roles on the base
func (s *service) CreateAppUser(ctx context.Context, schemaName, baseID string, req platform.CreateAppUserRequest) (platform.CreatedAppUser, error) {
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return platform.CreatedAppUser{}, usersError(err)
	}
	roles := req.Roles
	if roles == nil {
		settings, err := st.effectiveBaseSettings(ctx, baseID)
		if err != nil {
			return platform.CreatedAppUser{}, err
		}
		roles = settings.DefaultRoles
	}
	if err := s.checkBaseRoles(ctx, ref, roles); err != nil {
		return platform.CreatedAppUser{}, err
	}
	u, err := s.CreateUser(ctx, schemaName, ref.base.WorkspaceID, dto.CreateAppUserRequest{
		Email: req.Email, FirstName: req.FirstName, LastName: req.LastName, Attributes: req.Attributes,
		Password: req.Password, Invite: req.Invite, BaseID: baseID, Roles: roles,
	})
	if err != nil {
		return platform.CreatedAppUser{}, createError(err)
	}
	out := platform.CreatedAppUser{AppUser: shownUser(u.AppUser, u.Roles)}
	if u.LastEmail != nil {
		out.EmailStatus = u.LastEmail.Status
	}
	return out, nil
}

// createError is the base API's answer for a refusal of CreateUser, which answers as the dashboard's routes do
func createError(err error) error {
	var apiErr *app_errors.APIError
	switch {
	case errors.As(err, &apiErr):
		return requestError(&sereniauth.APIError{Status: apiErr.StatusCode, Code: apiErr.Code, Message: apiErr.Message})
	case errors.Is(err, app_errors.AppAuthUnavailable):
		return errLoginUnavailable
	}
	return usersError(err)
}

func (s *service) GetAppUser(ctx context.Context, schemaName, baseID, userID string) (platform.AppUser, error) {
	ref, err := s.baseApp(ctx, newStore(s.db, schemaName), baseID)
	if err != nil {
		return platform.AppUser{}, usersError(err)
	}
	u, roles, err := s.baseUser(ctx, ref, userID)
	if err != nil {
		return platform.AppUser{}, err
	}
	return apiUser(u, roles), nil
}

// SetAppUserRoles makes the user's roles on the base exactly roles. It also works for an account that has no
// role here yet: otherwise a user who signed up without a default role could never get one from a server.
func (s *service) SetAppUserRoles(ctx context.Context, schemaName, baseID, userID string, roles []string) (platform.AppUser, error) {
	ref, err := s.baseApp(ctx, newStore(s.db, schemaName), baseID)
	if err != nil {
		return platform.AppUser{}, usersError(err)
	}
	if err := s.checkBaseRoles(ctx, ref, roles); err != nil {
		return platform.AppUser{}, err
	}
	current, err := s.baseRoles(ctx, ref, userID)
	if err != nil {
		return platform.AppUser{}, usersError(err)
	}
	if len(current) == 0 && len(roles) == 0 {
		return platform.AppUser{}, platform.ErrAppUserNotFound()
	}
	u, err := s.auth.GetUser(ctx, ref.realm, userID)
	if err != nil {
		return platform.AppUser{}, usersError(err)
	}
	if err := s.applyRoles(ctx, ref.realm, ref.clientID, userID, current, roles); err != nil {
		return platform.AppUser{}, usersError(err)
	}
	if roles, err = s.baseRoles(ctx, ref, userID); err != nil {
		return platform.AppUser{}, usersError(err)
	}
	return apiUser(u, roles), nil
}

// SetAppUserBlocked blocks or unblocks the account, on every base of the workspace. Repeating a call is fine.
func (s *service) SetAppUserBlocked(ctx context.Context, schemaName, baseID, userID string, blocked bool) (platform.AppUser, error) {
	ref, err := s.baseApp(ctx, newStore(s.db, schemaName), baseID)
	if err != nil {
		return platform.AppUser{}, usersError(err)
	}
	u, roles, err := s.baseUser(ctx, ref, userID)
	if err != nil {
		return platform.AppUser{}, err
	}
	status := userStatus(u)
	if status == "pending" {
		// They can't sign in yet, and enabling the account would skip the invite or the email check
		return platform.AppUser{}, platform.NewError(platform.CodeConflict,
			"This user hasn't accepted their invite or verified their email yet, so they can't be blocked or unblocked.")
	}
	// A block is sent again for a blocked user: an earlier one may have failed before it ended the sessions
	action := "disable"
	if !blocked {
		if status != "blocked" {
			return apiUser(u, roles), nil
		}
		action = "enable"
	}
	if u, err = s.auth.UserAction(ctx, ref.realm, userID, action); err != nil {
		return platform.AppUser{}, usersError(err)
	}
	return apiUser(u, roles), nil
}

// baseUser is a user with a role on the base; any other is not found
func (s *service) baseUser(ctx context.Context, ref appRef, userID string) (sereniauth.User, []string, error) {
	roles, err := s.baseRoles(ctx, ref, userID)
	if err != nil {
		return sereniauth.User{}, nil, usersError(err)
	}
	if len(roles) == 0 {
		return sereniauth.User{}, nil, platform.ErrAppUserNotFound()
	}
	u, err := s.auth.GetUser(ctx, ref.realm, userID)
	if err != nil {
		return sereniauth.User{}, nil, usersError(err)
	}
	return u, roles, nil
}

func (s *service) baseRoles(ctx context.Context, ref appRef, userID string) ([]string, error) {
	held, err := s.auth.GetUserRoles(ctx, ref.realm, userID)
	if err != nil {
		return nil, err
	}
	out, _ := splitAccess(held.ApplicationRoles[ref.clientID])
	return out, nil
}

// checkBaseRoles refuses built-in roles and roles the base doesn't have, before anything changes
func (s *service) checkBaseRoles(ctx context.Context, ref appRef, roles []string) error {
	if len(roles) == 0 {
		return nil
	}
	existing, err := s.auth.ListApplicationRoles(ctx, ref.realm, ref.clientID)
	if err != nil {
		return usersError(err)
	}
	known := map[string]bool{}
	for _, r := range existing {
		known[r.Name] = !isReservedRole(r.Name)
	}
	var details []platform.ErrorDetail
	for _, r := range roles {
		if isReservedRole(r) {
			details = append(details, platform.ErrorDetail{Field: "roles", Issue: fmt.Sprintf("%q is built in and can't be given to users.", r)})
		} else if !known[r] {
			details = append(details, platform.ErrorDetail{Field: "roles", Issue: fmt.Sprintf("This base has no role %q.", r)})
		}
	}
	if len(details) > 0 {
		return platform.NewError(platform.CodeValidationFailed, "Some roles can't be given. Nothing was changed.", details...)
	}
	return nil
}

func apiUser(u sereniauth.User, roles []string) platform.AppUser {
	return shownUser(toAppUser(u), roles)
}

func shownUser(shown dto.AppUser, roles []string) platform.AppUser {
	if roles == nil {
		roles = []string{}
	}
	attributes := shown.Attributes
	if attributes == nil {
		attributes = map[string][]string{}
	}
	return platform.AppUser{
		ID: shown.ID, Email: shown.Email, FirstName: shown.FirstName, LastName: shown.LastName, Status: shown.Status,
		EmailVerified: shown.EmailVerified, Attributes: attributes, Roles: roles, CreatedAt: shown.CreatedAt,
	}
}

// isNotFound tells a missing user from a realm or application that is missing, which is our setup
func isNotFound(err error) bool {
	return sereniauth.IsCode(err, sereniauth.CodeUserNotFound)
}

// usersError is requestError, where "not found" is the user and not our setup
func usersError(err error) error {
	if isNotFound(err) {
		return platform.ErrAppUserNotFound()
	}
	if errors.Is(err, app_errors.AppAuthNotConfigured) {
		return platform.NewError(platform.CodeUnavailable, "App login is not set up on this server, so there are no app users to manage.")
	}
	return requestError(err)
}
