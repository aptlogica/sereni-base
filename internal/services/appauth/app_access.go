// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// App access: which of the workspace's app users may use an app (a base's application). One account works in
// every app of the workspace, so without this a user made for App A could sign in to App B.
//
// It is a workspace setting kept by SereniBase (workspace_auth_settings.app_access); sereni-auth has no such
// setting. Each app has a hidden role, app-access, that gives a user access to it. Every verify-token call for a
// signed-in user sends required_roles from the setting, so access and the table rule are checked in one call.

const (
	// RoleAppAccess gives a user access to one app. Hidden from the rules grid and role lists, and never a
	// default role: it is given and taken with the user's apps.
	RoleAppAccess = "app-access"

	// AppAccessEveryApp: every user of the workspace may use every app (as before the setting)
	AppAccessEveryApp = "every_app"
	// AppAccessWithRole: users with app-access or any custom role in the app
	AppAccessWithRole = "with_role"
	// AppAccessChosen: users given access to the app
	AppAccessChosen = "chosen"
)

var appAccessDescription = "Gives the user access to this app"

func validAppAccess(v string) bool {
	return v == AppAccessEveryApp || v == AppAccessWithRole || v == AppAccessChosen
}

// strictness orders the values: a higher one lets fewer users in
func strictness(v string) int {
	switch v {
	case AppAccessWithRole:
		return 1
	case AppAccessChosen:
		return 2
	}
	return 0
}

// appAccess reads the workspace's setting. A workspace without a settings row is on every_app: rows are made
// when app login is turned on, so only workspaces from before the setting can lack one.
func (st *store) appAccess(ctx context.Context, workspaceID string) (string, error) {
	var v string
	err := st.db.QueryRow(fmt.Sprintf(`SELECT app_access FROM %s WHERE workspace_id = $1`,
		st.t("workspace_auth_settings")), workspaceID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !validAppAccess(v)) {
		return AppAccessEveryApp, nil
	}
	if err != nil {
		return "", app_errors.LogDatabaseError(err, "failed to read the app access setting")
	}
	return v, nil
}

// requiredRoles is what verify-token's required_roles must be for a signed-in user of the app: nil lets every
// user of the workspace in. With with_role, roles is the workspace's list: holding any of them in the app is
// enough. More than verify-token takes can't be saved (checkWithRole); if there are, the strict check applies
// to the rest.
func requiredRoles(setting string, roles []string) []string {
	switch setting {
	case AppAccessEveryApp:
		return nil
	case AppAccessWithRole:
		out := []string{RoleAppAccess}
		for _, r := range roles {
			if len(out) == maxRequiredRoles {
				break
			}
			out = append(out, r)
		}
		return out
	}
	return []string{RoleAppAccess}
}

// checker asks verify-token about one app. It is the only way this package calls verify-token
// (TestVerifyTokenHasOneCaller keeps it so), so every check names the app and carries its access check.
type checker struct {
	ref      appRef
	required []string // for a signed-in user; never sent for Anonymous
}

// checkerFor reads the App access setting once for a request
func (s *service) checkerFor(ctx context.Context, st *store, ref appRef) (checker, error) {
	if ref.clientID == "" || ref.realm == "" {
		// A check without an application would accept another app's token
		return checker{}, errors.New("verify-token needs the base's application")
	}
	setting, err := st.appAccess(ctx, ref.base.WorkspaceID)
	if err != nil {
		return checker{}, err
	}
	var roles []string
	if setting == AppAccessWithRole {
		if roles, err = st.workspaceRoleNames(ctx, ref.base.WorkspaceID); err != nil {
			return checker{}, err
		}
	}
	return checker{ref: ref, required: requiredRoles(setting, roles)}, nil
}

// verify sends one check. req names who is asked: Token (a user's token, sent without the service credential),
// UserID ("test as user") or AsRole anonymous.
func (s *service) verify(ctx context.Context, c checker, req sereniauth.VerifyRequest) (sereniauth.Verified, error) {
	req.Application = c.ref.clientID
	req.RequiredRoles = nil
	if req.AsRole == "" {
		req.RequiredRoles = c.required
	}
	if req.Token != "" {
		return s.auth.VerifyUserToken(ctx, c.ref.realm, req)
	}
	return s.auth.Verify(ctx, c.ref.realm, req)
}

// noAccess tells a refusal for missing app access from every other
func noAccess(err error) bool {
	return sereniauth.IsCode(err, sereniauth.CodeAppAccessRequired)
}

// errNoAppAccess is the base API's answer to a signed-in user without access to the app
func errNoAppAccess() error {
	return platform.NewError(platform.CodeAppAccessRequired, "You don't have access to this app.")
}

// tokenApp reads the application a token was issued for (azp) without checking its signature: sereni-auth
// checks that on the call the token is sent with. ok is false when it can't be read.
func tokenApp(token string) (string, bool) {
	claims := readClaims(token)
	return claims.Azp, claims.Azp != ""
}

// tokenUser reads the user of a token, for one sereni-auth has already checked
func tokenUser(token string) (string, bool) {
	claims := readClaims(token)
	return claims.Sub, claims.Sub != ""
}

type tokenClaims struct {
	Azp string `json:"azp"`
	Sub string `json:"sub"`
}

func readClaims(token string) tokenClaims {
	var claims tokenClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(raw, &claims) != nil {
		return tokenClaims{}
	}
	return claims
}

// sameApp refuses a token of another app, so App A's tokens can't be refreshed, signed out or read with App
// B's key
func sameApp(token string, ref appRef) error {
	if app, ok := tokenApp(token); !ok || app != ref.clientID {
		out := platform.NewError(platform.CodeUnauthorized, "This token is not for this app. Sign in to this app.")
		out.HTTPStatus = http.StatusUnauthorized
		return out
	}
	return nil
}

// ---- The access role ----

// ensureAccessRole creates app-access in an app made before it existed. Already there counts as done.
func (s *service) ensureAccessRole(ctx context.Context, realm, clientID string) error {
	err := s.auth.CreateApplicationRole(ctx, realm, clientID, RoleAppAccess, appAccessDescription)
	if err != nil && !sereniauth.IsCode(err, sereniauth.CodeRoleExists) {
		return err
	}
	return nil
}

// giveAccess gives the user access to the app, creating its access role first if the app has none
func (s *service) giveAccess(ctx context.Context, realm, clientID, userID string) error {
	err := s.auth.AssignApplicationRoles(ctx, realm, userID, clientID, []string{RoleAppAccess})
	if sereniauth.IsCode(err, sereniauth.CodeRoleNotFound) {
		if err = s.ensureAccessRole(ctx, realm, clientID); err == nil {
			err = s.auth.AssignApplicationRoles(ctx, realm, userID, clientID, []string{RoleAppAccess})
		}
	}
	return err
}

// takeAccess takes it away; a user without it, or an app without the role, is already done
func (s *service) takeAccess(ctx context.Context, realm, clientID, userID string) error {
	err := s.auth.UnassignApplicationRole(ctx, realm, userID, clientID, RoleAppAccess)
	if sereniauth.IsCode(err, sereniauth.CodeRoleNotFound) {
		return nil
	}
	return err
}

// splitAccess separates app-access from the custom roles a user holds in one app
func splitAccess(roles []sereniauth.Role) (custom []string, access bool) {
	custom = []string{}
	for _, r := range roles {
		if r.Name == RoleAppAccess {
			access = true
			continue
		}
		custom = append(custom, r.Name)
	}
	return custom, access
}

// isReservedRole: roles that can't be given or taken as roles (built-in ones, and app-access)
func isReservedRole(name string) bool {
	return isBuiltinRole(name) || strings.EqualFold(name, RoleAppAccess)
}
