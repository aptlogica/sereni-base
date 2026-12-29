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
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// The check of every base API request (platform.AccessService): the API key, then Roles & rules.

// CheckKey finds the key among the base's active keys and counts its use
func (s *service) CheckKey(ctx context.Context, schemaName, baseID, key string) (platform.KeyAccess, bool, error) {
	k, found, err := s.ResolveKey(ctx, schemaName, key)
	if err != nil || !found || k.BaseID != baseID {
		return platform.KeyAccess{}, false, err
	}
	if off, err := newStore(s.db, schemaName).workspaceOff(ctx, baseID); err != nil {
		return platform.KeyAccess{}, false, err
	} else if off {
		// Secret keys too: turning the workspace off stops every app of it
		return platform.KeyAccess{}, false, platform.NewError(platform.CodeForbidden,
			"App login is turned off for this workspace, so its API answers no requests. An owner can turn it on in the workspace's Developer.")
	}
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf(
		`UPDATE %s SET last_used_at = now(), usage_count = COALESCE(usage_count, 0) + 1 WHERE id = $1`,
		newStore(s.db, schemaName).t("api_tokens")), k.KeyID); err != nil {
		// Only the "last used" shown on API keys; the request goes on
		app_errors.LogDatabaseError(err, "failed to count API key use")
	}
	return platform.KeyAccess{ID: k.KeyID, Secret: k.Kind == KeyKindSecret, SchemaWrite: k.SchemaWrite, UsersManage: k.UsersManage}, true, nil
}

// OriginAllowed checks a website against the allowed origins that apply to the base. An empty list allows all.
func (s *service) OriginAllowed(ctx context.Context, schemaName, baseID, origin string) (bool, error) {
	v, err := newStore(s.db, schemaName).effectiveBaseSettings(ctx, baseID)
	if err != nil {
		return false, err
	}
	if len(v.AllowedOrigins) == 0 {
		return true, nil
	}
	for _, o := range v.AllowedOrigins {
		if strings.EqualFold(o, origin) {
			return true, nil
		}
	}
	return false, nil
}

// ruling is what the rules say about one call
type ruling int

const (
	denied ruling = iota
	ownOnly
	allowed
)

// Authorize asks verify-token for the call, as "Test as user" does: with the user's token, or as Anonymous.
// A signed-in user the rules refuse is tried as Anonymous when the base says those rules apply to them too, but
// never a user without access to the app (App access): that refusal is final. A rule for own rows is passed on
// with the user, and the API narrows the call to the rows they own.
func (s *service) Authorize(ctx context.Context, schemaName, baseID, token, method, route string) (platform.RecordAccess, error) {
	result, userID, err := s.decide(ctx, schemaName, baseID, token, method, route)
	if err != nil {
		return platform.RecordAccess{}, err
	}
	switch result {
	case allowed:
		return platform.RecordAccess{UserID: userID}, nil
	case ownOnly:
		if userID == "" {
			// Nobody signed in owns rows
			return platform.RecordAccess{}, errRefusedByRules()
		}
		return platform.RecordAccess{OwnOnly: true, UserID: userID}, nil
	}
	return platform.RecordAccess{}, errRefusedByRules()
}

// AuthorizeFile is Authorize for the files of a storage folder. Files have an owner, so a rule for own files
// is passed on instead of refused.
func (s *service) AuthorizeFile(ctx context.Context, schemaName, baseID, token, method, route string) (platform.FileAccess, error) {
	result, userID, err := s.decide(ctx, schemaName, baseID, token, method, route)
	if err != nil {
		return platform.FileAccess{}, err
	}
	if result == denied {
		return platform.FileAccess{}, errRefusedByRules()
	}
	return platform.FileAccess{OwnOnly: result == ownOnly, UserID: userID}, nil
}

func errRefusedByRules() error {
	return platform.NewError(platform.CodeForbidden, "The access rules of this base don't allow this.")
}

// decide returns what the rules say about the call, and the user of token when a rule of theirs fits
func (s *service) decide(ctx context.Context, schemaName, baseID, token, method, route string) (ruling, string, error) {
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return denied, "", requestError(err)
	}
	c, err := s.checkerFor(ctx, st, ref)
	if err != nil {
		return denied, "", err
	}
	result, userID, err := s.rule(ctx, c, token, method, route)
	if err != nil {
		return denied, "", requestError(err)
	}
	if token != "" && result != allowed {
		settings, err := st.effectiveBaseSettings(ctx, baseID)
		if err != nil {
			return denied, "", err
		}
		if settings.AnonymousForSignedIn {
			anonymous, _, err := s.rule(ctx, c, "", method, route)
			if err != nil {
				return denied, "", requestError(err)
			}
			result = max(result, anonymous)
			if userID == "" && result != denied {
				// Refused as themselves, so verify-token named no user; it did check the token before the rules
				userID, _ = tokenUser(token)
			}
		}
	}
	return result, userID, nil
}

// rule asks verify-token about one call. The user ID is empty for Anonymous and when nothing fits.
// A user without access to the app is an error (app_access_required), not a ruling.
func (s *service) rule(ctx context.Context, c checker, token, method, route string) (ruling, string, error) {
	verify := func(author sereniauth.Author) (sereniauth.Verified, error) {
		req := sereniauth.VerifyRequest{Author: &author, Token: token}
		if token == "" {
			req.AsRole = RoleAnonymous
		}
		return s.verify(ctx, c, req)
	}
	v, err := verify(sereniauth.Author{Type: "grant-meta", Method: method, Route: route})
	if noRule(err) {
		return denied, "", nil
	}
	if err != nil {
		return denied, "", err
	}
	if v.MatchedGrant == nil {
		return denied, "", fmt.Errorf("verify-token named no grant for %s %s", method, route)
	}
	userID := ""
	if token != "" {
		userID = v.UserID
	}
	all, own := strings.CutSuffix(v.MatchedGrant.Name, ".own")
	if !own {
		return allowed, userID, nil
	}
	// verify-token names one grant that fits. The user may hold the one for all rows as well.
	_, err = verify(sereniauth.Author{Type: "grant", Value: all})
	if noRule(err) {
		return ownOnly, userID, nil
	}
	if err != nil {
		return denied, "", err
	}
	return allowed, userID, nil
}

// noRule tells a refusal by the rules from one about the token or the user
func noRule(err error) bool {
	return sereniauth.IsCode(err, sereniauth.CodeInsufficientGrant) || sereniauth.IsCode(err, sereniauth.CodeNoGrantForRoute)
}

var errLoginUnavailable = platform.NewError(platform.CodeUnavailable, "App login is not available right now. Try again shortly.")

// sentence writes sereni-auth's lower-case message as a sentence
func sentence(message string) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return "The login service refused this."
	}
	if !strings.HasSuffix(message, ".") {
		message += "."
	}
	return strings.ToUpper(message[:1]) + message[1:]
}

// requestError is the base API's answer for a failure of app login. What sereni-auth says about the user or
// their input is passed on; what it says about our setup (realm, application) is not.
func requestError(err error) error {
	var apiErr *sereniauth.APIError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &apiErr):
		if apiErr.Status == http.StatusTooManyRequests {
			return platform.NewError(platform.CodeRateLimited, "Too many attempts. Try again in a minute.")
		}
		if apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusGone ||
			strings.HasPrefix(apiErr.Code, "realm_") || apiErr.Code == "invalid_application" {
			logger.Get().Error().Err(err).Msg("app login is not set up as expected")
			return errLoginUnavailable
		}
		if apiErr.Code == "invalid_request" {
			return platform.NewError(platform.CodeBadRequest, apiErr.Message)
		}
		if apiErr.Code == sereniauth.CodeAppAccessRequired {
			return errNoAppAccess()
		}
		if apiErr.Code == sereniauth.CodeApplicationDisabled {
			return platform.NewError(platform.CodeUnavailable, "App login of this base is turned off.")
		}
		message, ok := platform.LoginMessage(apiErr.Code)
		if !ok {
			message = sentence(apiErr.Message) // names the field, or the rule of the password policy
		}
		out := platform.NewError(platform.ErrorCode(apiErr.Code), message)
		out.HTTPStatus = apiErr.Status
		return out
	case errors.Is(err, app_errors.AppAuthNotConfigured):
		return platform.NewError(platform.CodeUnavailable, "App login is not set up on this server, so only secret keys work.")
	case errors.Is(err, app_errors.AppAuthNotOn):
		return platform.NewError(platform.CodeUnavailable, "App login of this base is still being set up. If this stays, turn it on in Developer > Overview.")
	case errors.Is(err, sereniauth.ErrNotConfigured), errors.Is(err, sereniauth.ErrTimeout), errors.Is(err, sereniauth.ErrUnavailable):
		logger.Get().Error().Err(err).Msg("app login call failed")
		return errLoginUnavailable
	}
	return err
}
