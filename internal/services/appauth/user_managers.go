// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/aptlogica/sereni-base/internal/platform"
)

// App users who manage app users: a custom role can hold base:users ("User management" in Roles & rules > Management).
// 
// Unlike a secret key, which acts for the owner, they can't reach further than their own roles do. Otherwise
// anyone with such a role could give themselves, or a second account, every other role.

// clientIDPrefix starts the application of every base; a realm has others, of the login service itself
const clientIDPrefix = "bs_"

// AuthorizeUsers asks verify-token whether a role of the user may manage app users. Anonymous' rules are never
// tried: they would say nothing about this user.
func (s *service) AuthorizeUsers(ctx context.Context, schemaName, baseID, token string) (string, error) {
	return s.authorizeManager(ctx, schemaName, baseID, token, http.MethodGet, usersRoute, "None of your roles may manage app users.")
}

// AuthorizeSchema asks the same about tables and fields. Only base:manage opens the route asked for.
func (s *service) AuthorizeSchema(ctx context.Context, schemaName, baseID, token string) (string, error) {
	return s.authorizeManager(ctx, schemaName, baseID, token, http.MethodPost, tablesRoute, "None of your roles may manage tables and fields.")
}

func (s *service) authorizeManager(ctx context.Context, schemaName, baseID, token, method, route, refusal string) (string, error) {
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return "", requestError(err)
	}
	c, err := s.checkerFor(ctx, st, ref)
	if err != nil {
		return "", err
	}
	result, userID, err := s.rule(ctx, c, token, method, route)
	if err != nil {
		return "", requestError(err)
	}
	if token == "" || result != allowed {
		return "", platform.NewError(platform.CodeForbidden, refusal)
	}
	return userID, nil
}

// CheckUserChange holds a signed-in manager to these limits:
//   - they can't change their own roles, or block themselves
//   - they can only give and take roles that allow no more than their own
//   - they can't block a user with a role that allows more, or one who has a role on another base, because a
//     block works on every base of the workspace
//
// A user or role that doesn't exist passes: the change itself answers that.
func (s *service) CheckUserChange(ctx context.Context, schemaName, baseID, managerID string, change platform.UserChange) error {
	if change.UserID != "" && change.UserID == managerID {
		return platform.NewError(platform.CodeForbidden, "You can't change your own roles or block yourself. Ask another user who can manage app users.")
	}
	st := newStore(s.db, schemaName)
	ref, err := s.baseApp(ctx, st, baseID)
	if err != nil {
		return usersError(err)
	}
	var current []string
	if change.UserID != "" {
		held, err := s.auth.GetUserRoles(ctx, ref.realm, change.UserID)
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return usersError(err)
		}
		current, _ = splitAccess(held.ApplicationRoles[ref.clientID])
		if change.Block && len(current) > 0 {
			for clientID, roles := range held.ApplicationRoles {
				if custom, _ := splitAccess(roles); clientID != ref.clientID && strings.HasPrefix(clientID, clientIDPrefix) && len(custom) > 0 {
					return platform.NewError(platform.CodeForbidden,
						"This user also has a role in another app of the workspace, and a block works on all of them. Take away their roles here instead, or ask the owner.")
				}
			}
		}
	}
	touched := current // a block takes everything the user has
	if !change.Block {
		wanted := change.Roles
		if wanted == nil {
			settings, err := st.effectiveBaseSettings(ctx, baseID)
			if err != nil {
				return err
			}
			wanted = settings.DefaultRoles
		}
		touched = differing(current, wanted)
	}
	if len(touched) == 0 {
		return nil
	}
	_, counting, err := s.countingRoles(ctx, st, ref, managerID)
	if err != nil {
		return err
	}
	own, err := s.grantsOf(ctx, ref.realm, ref.clientID, counting)
	if err != nil {
		return requestError(err)
	}
	for _, role := range touched {
		grants, err := s.grantsOf(ctx, ref.realm, ref.clientID, []string{role})
		if err != nil {
			return requestError(err)
		}
		for g := range grants {
			if own[g] || own[strings.TrimSuffix(g, ".own")] {
				continue
			}
			if change.Block {
				return platform.NewError(platform.CodeForbidden, "This user has a role that allows more than yours, so you can't block or unblock them.")
			}
			return platform.NewError(platform.CodeForbidden, fmt.Sprintf("The role %q allows more than your own roles, so you can't give it or take it away.", role))
		}
	}
	return nil
}

// differing are the roles in one of the lists only: those a change gives or takes
func differing(current, wanted []string) []string {
	var out []string
	for _, r := range wanted {
		if !slices.Contains(current, r) {
			out = appendOnce(out, r)
		}
	}
	for _, r := range current {
		if !slices.Contains(wanted, r) {
			out = append(out, r)
		}
	}
	return out
}
