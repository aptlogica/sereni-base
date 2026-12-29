// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"sync"
	"time"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
)

const (
	// maxBulkUsers is how many emails one CreateUsers call takes
	maxBulkUsers = 50
	// bulkCreates is how many users are added at once
	bulkCreates = 5
	// bulkBudget is how long CreateUsers starts new users: the server and nginx end a request after 30 seconds, and
	// the answer must say what became of every email. Emails left over are answered with not_tried.
	bulkBudget = 12 * time.Second
)

// CreateUsers adds or invites a user per email, all with the same roles, apps, attributes and password. What is
// wrong for every user refuses the call; anything else is the result of that email, and the others go on.
func (s *service) CreateUsers(ctx context.Context, schemaName, workspaceID string, req dto.CreateAppUsersRequest) (dto.CreateAppUsersResult, error) {
	emails := uniqueEmails(req.Emails)
	if len(emails) == 0 {
		return dto.CreateAppUsersResult{}, refused(http.StatusBadRequest, "emails_required", "Enter at least one email address.")
	}
	if len(emails) > maxBulkUsers {
		return dto.CreateAppUsersResult{}, refused(http.StatusBadRequest, "too_many_emails", fmt.Sprintf("Add at most %d users at a time.", maxBulkUsers))
	}
	if !req.Invite && req.Password == "" {
		return dto.CreateAppUsersResult{}, refused(http.StatusBadRequest, "password_required", "Set a password, or send an invite.")
	}
	if err := checkCustomRoles(req.Roles); err != nil {
		return dto.CreateAppUsersResult{}, err
	}
	st := newStore(s.db, schemaName)
	scope, err := s.usersScope(ctx, st, workspaceID, req.BaseID)
	if err != nil {
		return dto.CreateAppUsersResult{}, err
	}
	if scope.base == nil && len(req.Roles) > 0 {
		// Once here, so the users added at the same time don't each import the roles
		if err := s.importRoles(ctx, st, workspaceID, scope.realm); err != nil {
			return dto.CreateAppUsersResult{}, err
		}
	}

	out := dto.CreateAppUsersResult{Results: make([]dto.CreateAppUserResult, len(emails))}
	stopAt := time.Now().Add(bulkBudget)
	var wg sync.WaitGroup
	slots := make(chan struct{}, bulkCreates)
	for i, addr := range emails {
		slots <- struct{}{}
		if time.Now().After(stopAt) || ctx.Err() != nil {
			<-slots
			out.Results[i] = dto.CreateAppUserResult{Email: addr, Status: dto.AppUserAddFailed, Code: "not_tried", Message: "Not added yet: this took too long. Try again."}
			continue
		}
		wg.Add(1)
		go func(i int, addr string) {
			defer wg.Done()
			defer func() { <-slots }()
			user, err := s.CreateUser(ctx, schemaName, workspaceID, dto.CreateAppUserRequest{
				Email: addr, Attributes: req.Attributes, Password: req.Password, Invite: req.Invite,
				BaseID: req.BaseID, BaseIDs: append([]string(nil), req.BaseIDs...), Roles: req.Roles, LinkBaseID: req.LinkBaseID,
			})
			out.Results[i] = bulkResult(addr, user, err)
		}(i, addr)
	}
	wg.Wait()
	for _, r := range out.Results {
		if r.Status == dto.AppUserAdded {
			out.Added++
		}
	}
	return out, nil
}

// uniqueEmails trims the emails and leaves out empty and repeated ones. Upper and lower case are the same account.
func uniqueEmails(emails []string) []string {
	out, seen := []string{}, map[string]bool{}
	for _, e := range emails {
		e = strings.TrimSpace(e)
		if addr, err := mail.ParseAddress(e); err == nil {
			e = addr.Address
		}
		if key := strings.ToLower(e); e != "" && !seen[key] {
			seen[key] = true
			out = append(out, e)
		}
	}
	return out
}

func bulkResult(addr string, user dto.AppUserDetail, err error) dto.CreateAppUserResult {
	if err == nil {
		return dto.CreateAppUserResult{
			Email: addr, Status: dto.AppUserAdded, ID: user.ID,
			EmailFailed: user.LastEmail != nil && user.LastEmail.Status == tenant.EmailStatusFailed,
		}
	}
	out := dto.CreateAppUserResult{Email: addr, Status: dto.AppUserAddFailed, Code: "failed", Message: "Something went wrong. Try again."}
	var refusal *app_errors.APIError
	switch {
	case errors.As(err, &refusal):
		out.Code, out.Message = refusal.Code, refusal.Error()
		if refusal.Code == "user_exists" {
			out.Status = dto.AppUserExists
		}
	case errors.Is(err, app_errors.AppAuthUnavailable):
		out.Code, out.Message = "login_service_unavailable", "The login service didn’t answer. Try again."
	default:
		logger.Get().Error().Err(err).Msg("could not add one of several app users")
	}
	return out
}
