// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package sereniauth

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Calls the Developer screens make after the API is on: realm settings, application roles and their grants,
// users, sessions and "test as user".

// More error codes callers act on
const (
	CodeRoleNameConflict  = "role_name_conflict"
	CodeGrantNameConflict = "grant_name_conflict"
	CodeUserExists        = "user_exists"
	CodeUserNotFound      = "user_not_found"
	CodeRoleNotFound      = "role_not_found"
	CodeInsufficientGrant = "insufficient_grant"
	CodeNoGrantForRoute   = "no_grant_for_route"
	CodeUserDisabled      = "user_disabled"
	// CodeAppAccessRequired: the user holds none of verify-token's required_roles (no access to the app)
	CodeAppAccessRequired = "app_access_required"
	// CodeApplicationDisabled: the application was turned off in sereni-auth
	CodeApplicationDisabled = "application_disabled"
)

// Realm is a realm with its settings
type Realm struct {
	ID          string         `json:"id"`
	Realm       string         `json:"realm"`
	DisplayName string         `json:"display_name,omitempty"`
	Enabled     bool           `json:"enabled"`
	Settings    map[string]any `json:"settings"`
}

// UpdateRealmRequest changes a realm; settings are partial except user_profile, which is replaced whole
type UpdateRealmRequest struct {
	DisplayName *string        `json:"display_name,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
	Token       *TokenContents `json:"token,omitempty"`
}

// Role is a realm or application role
type Role struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	ClientID    string `json:"client_id,omitempty"`
}

// Grant is a grant as sereni-auth lists it
type Grant struct {
	ID          string     `json:"id,omitempty"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	ClientID    string     `json:"client_id,omitempty"`
	Meta        *GrantMeta `json:"meta,omitempty"`
}

// User is an app user
type User struct {
	ID                string `json:"id"`
	Username          string `json:"username"`
	Email             string `json:"email,omitempty"`
	FirstName         string `json:"first_name,omitempty"`
	LastName          string `json:"last_name,omitempty"`
	Enabled           bool   `json:"enabled"`
	EmailVerified     bool   `json:"email_verified"`
	PendingActivation bool   `json:"pending_activation"`
	// PendingReason is PendingInvite or PendingSignup, only while pending; empty for accounts that became
	// pending before sereni-auth recorded it
	PendingReason string              `json:"pending_reason,omitempty"`
	Attributes    map[string][]string `json:"attributes,omitempty"`
	CreatedAt     *time.Time          `json:"created_at,omitempty"`
}

// Why an account is pending
const (
	PendingInvite = "invite"
	PendingSignup = "signup"
)

// UserPage is one page of users
type UserPage struct {
	Items    []User `json:"items"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
	HasMore  bool   `json:"has_more"`
}

// UserQuery filters the user list
type UserQuery struct {
	Search   string
	Email    string
	Exact    bool
	Enabled  *bool
	Page     int
	PageSize int
}

// CreateUserRequest creates a user with a password, or invites one (no password)
type CreateUserRequest struct {
	Username   string              `json:"username"`
	Email      string              `json:"email,omitempty"`
	FirstName  string              `json:"first_name,omitempty"`
	LastName   string              `json:"last_name,omitempty"`
	Attributes map[string][]string `json:"attributes,omitempty"`
	Password   string              `json:"password,omitempty"`
	Invite     bool                `json:"invite,omitempty"`
	// Only with Invite. VerifyEmail: setting the password from the invite also verifies the email. TTLSeconds is
	// the link's lifetime.
	VerifyEmail bool  `json:"verify_email,omitempty"`
	TTLSeconds  int64 `json:"ttl_seconds,omitempty"`
}

// UpdateUserRequest changes the fields sent; an attribute set to [] is removed
type UpdateUserRequest struct {
	Email      *string             `json:"email,omitempty"`
	FirstName  *string             `json:"first_name,omitempty"`
	LastName   *string             `json:"last_name,omitempty"`
	Attributes map[string][]string `json:"attributes,omitempty"`
}

// Purposes of a one-time token
const (
	PurposeReset       = "reset"
	PurposeSetPassword = "set_password"
	PurposeVerifyEmail = "verify_email"
)

// OneTimeTokenRequest asks for a one-time token
type OneTimeTokenRequest struct {
	Purpose string `json:"purpose"`
	// Activate (verify_email only): using the token also enables the account
	Activate bool `json:"activate,omitempty"`
	// VerifyEmail (set_password only): using the token also marks the email verified
	VerifyEmail bool `json:"verify_email,omitempty"`
	// TTLSeconds is the lifetime, up to 30 days; 0 uses sereni-auth's default for the purpose
	TTLSeconds int64 `json:"ttl_seconds,omitempty"`
}

// IssuedToken is a one-time token, returned once
type IssuedToken struct {
	Token     string     `json:"token"`
	Purpose   string     `json:"purpose"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// CreatedUser is a new user, with the set-password token of an invite
type CreatedUser struct {
	User
	SetPasswordToken *IssuedToken `json:"set_password_token,omitempty"`
}

// Session is an active sign-in of a user
type Session struct {
	ID           string     `json:"id"`
	IPAddress    string     `json:"ip_address,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	LastAccessAt *time.Time `json:"last_access_at,omitempty"`
	Applications []string   `json:"applications,omitempty"`
}

// UserRoles are a user's direct roles: realm roles and roles per application (client ID)
type UserRoles struct {
	RealmRoles       []Role            `json:"realm_roles"`
	ApplicationRoles map[string][]Role `json:"application_roles"`
}

// Author is what a verify-token check asks for. grant-meta: Method and Route of the call.
type Author struct {
	Type   string `json:"type"`
	Value  string `json:"value,omitempty"`
	Method string `json:"method,omitempty"`
	Route  string `json:"route,omitempty"`
}

// VerifyRequest is the body of verify-token. SereniBase sends a token, or user_id ("test as user") or
// as_role anonymous, never two of them.
type VerifyRequest struct {
	Token       string  `json:"token,omitempty"`
	Application string  `json:"application,omitempty"`
	AsRole      string  `json:"as_role,omitempty"`
	UserID      string  `json:"user_id,omitempty"`
	Author      *Author `json:"author,omitempty"`
	// RequiredRoles: the user must hold at least one of them (app access); never sent for Anonymous
	RequiredRoles []string `json:"required_roles,omitempty"`
}

// Verified is the answer of a passing verify-token
type Verified struct {
	Valid        bool   `json:"valid"`
	UserID       string `json:"user_id,omitempty"`
	Anonymous    bool   `json:"anonymous,omitempty"`
	AsUser       bool   `json:"as_user,omitempty"`
	MatchedGrant *struct {
		Name     string `json:"name"`
		ClientID string `json:"client_id,omitempty"`
	} `json:"matched_grant,omitempty"`
}

func realmPath(realm string) string { return "/v1/realms/" + url.PathEscape(realm) }

func userPath(realm, userID string) string {
	return realmPath(realm) + "/users/" + url.PathEscape(userID)
}

// ---- Realm ----

// GetRealm calls GET /v1/realms/{realm}
func (c *Client) GetRealm(ctx context.Context, realm string) (Realm, error) {
	var out Realm
	err := c.do(ctx, c.cfg.Timeout, http.MethodGet, realmPath(realm), nil, &out)
	return out, err
}

// UpdateRealm calls PATCH /v1/realms/{realm}
func (c *Client) UpdateRealm(ctx context.Context, realm string, req UpdateRealmRequest) (Realm, error) {
	var out Realm
	err := c.do(ctx, max(c.cfg.Timeout, realmTimeout), http.MethodPatch, realmPath(realm), req, &out)
	return out, err
}

// ---- Application roles and their grants ----

// ListApplicationRoles calls GET .../applications/{client_id}/roles
func (c *Client) ListApplicationRoles(ctx context.Context, realm, clientID string) ([]Role, error) {
	var out struct {
		Items []Role `json:"items"`
	}
	err := c.do(ctx, c.cfg.Timeout, http.MethodGet, applicationPath(realm, clientID)+"/roles", nil, &out)
	return out.Items, err
}

// UpdateApplicationRole renames a role and/or changes its description; grants and holders stay
func (c *Client) UpdateApplicationRole(ctx context.Context, realm, clientID, name, newName, description string) (Role, error) {
	body := map[string]string{}
	if newName != "" {
		body["name"] = newName
	}
	body["description"] = description
	var out Role
	err := c.do(ctx, c.cfg.Timeout, http.MethodPatch, applicationPath(realm, clientID)+"/roles/"+url.PathEscape(name), body, &out)
	return out, err
}

// DeleteApplicationRole deletes a role, its assignments and the grants it holds
func (c *Client) DeleteApplicationRole(ctx context.Context, realm, clientID, name string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodDelete, applicationPath(realm, clientID)+"/roles/"+url.PathEscape(name), nil, nil)
}

// ListRoleGrants lists the grants an application role holds
func (c *Client) ListRoleGrants(ctx context.Context, realm, clientID, role string) ([]Grant, error) {
	var out struct {
		Items []Grant `json:"items"`
	}
	err := c.do(ctx, c.cfg.Timeout, http.MethodGet, applicationPath(realm, clientID)+"/roles/"+url.PathEscape(role)+"/grants", nil, &out)
	return out.Items, err
}

// AddRoleGrants attaches grants of the application to a role (at most 100)
func (c *Client) AddRoleGrants(ctx context.Context, realm, clientID, role string, grants []string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, applicationPath(realm, clientID)+"/roles/"+url.PathEscape(role)+"/grants",
		map[string][]string{"grants": grants}, nil)
}

// RemoveRoleGrants detaches grants from a role (at most 100)
func (c *Client) RemoveRoleGrants(ctx context.Context, realm, clientID, role string, grants []string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, applicationPath(realm, clientID)+"/roles/"+url.PathEscape(role)+"/grants/remove",
		map[string][]string{"grants": grants}, nil)
}

// ---- Users ----

// ListUsers calls GET /v1/realms/{realm}/users
func (c *Client) ListUsers(ctx context.Context, realm string, q UserQuery) (UserPage, error) {
	params := url.Values{}
	if q.Search != "" {
		params.Set("search", q.Search)
	}
	if q.Email != "" {
		params.Set("email", q.Email)
	}
	if q.Exact {
		params.Set("exact", "true")
	}
	if q.Enabled != nil {
		params.Set("enabled", strconv.FormatBool(*q.Enabled))
	}
	if q.Page > 0 {
		params.Set("page", strconv.Itoa(q.Page))
	}
	if q.PageSize > 0 {
		params.Set("page_size", strconv.Itoa(q.PageSize))
	}
	path := realmPath(realm) + "/users"
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	var out UserPage
	err := c.do(ctx, c.cfg.Timeout, http.MethodGet, path, nil, &out)
	return out, err
}

// CreateUser calls POST /v1/realms/{realm}/users
func (c *Client) CreateUser(ctx context.Context, realm string, req CreateUserRequest) (CreatedUser, error) {
	var out CreatedUser
	err := c.do(ctx, c.cfg.Timeout, http.MethodPost, realmPath(realm)+"/users", req, &out)
	return out, err
}

// GetUser calls GET .../users/{id}
func (c *Client) GetUser(ctx context.Context, realm, userID string) (User, error) {
	var out User
	err := c.do(ctx, c.cfg.Timeout, http.MethodGet, userPath(realm, userID), nil, &out)
	return out, err
}

// UpdateUser calls PATCH .../users/{id}
func (c *Client) UpdateUser(ctx context.Context, realm, userID string, req UpdateUserRequest) (User, error) {
	var out User
	err := c.do(ctx, c.cfg.Timeout, http.MethodPatch, userPath(realm, userID), req, &out)
	return out, err
}

// DeleteUser calls DELETE .../users/{id}
func (c *Client) DeleteUser(ctx context.Context, realm, userID string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodDelete, userPath(realm, userID), nil, nil)
}

// UserAction calls POST .../users/{id}/{action}: disable (block, ends all sessions), enable or activate
func (c *Client) UserAction(ctx context.Context, realm, userID, action string) (User, error) {
	var out User
	err := c.do(ctx, c.cfg.Timeout, http.MethodPost, userPath(realm, userID)+"/"+url.PathEscape(action), nil, &out)
	return out, err
}

// SetEmailVerified calls PUT .../users/{id}/email-verified: sets the flag without an email
func (c *Client) SetEmailVerified(ctx context.Context, realm, userID string, verified bool) (User, error) {
	var out User
	err := c.do(ctx, c.cfg.Timeout, http.MethodPut, userPath(realm, userID)+"/email-verified",
		map[string]bool{"email_verified": verified}, &out)
	return out, err
}

// IssueOneTimeToken calls POST .../users/{id}/one-time-tokens
func (c *Client) IssueOneTimeToken(ctx context.Context, realm, userID string, req OneTimeTokenRequest) (IssuedToken, error) {
	var out IssuedToken
	err := c.do(ctx, c.cfg.Timeout, http.MethodPost, userPath(realm, userID)+"/one-time-tokens", req, &out)
	return out, err
}

// ListSessions calls GET .../users/{id}/sessions
func (c *Client) ListSessions(ctx context.Context, realm, userID string) ([]Session, error) {
	var out struct {
		Items []Session `json:"items"`
	}
	err := c.do(ctx, c.cfg.Timeout, http.MethodGet, userPath(realm, userID)+"/sessions", nil, &out)
	return out.Items, err
}

// LogoutUser ends every session of a user ("sign out everywhere")
func (c *Client) LogoutUser(ctx context.Context, realm, userID string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodDelete, userPath(realm, userID)+"/sessions", nil, nil)
}

// GetUserRoles calls GET .../users/{id}/roles
func (c *Client) GetUserRoles(ctx context.Context, realm, userID string) (UserRoles, error) {
	var out UserRoles
	err := c.do(ctx, c.cfg.Timeout, http.MethodGet, userPath(realm, userID)+"/roles", nil, &out)
	return out, err
}

// AssignApplicationRoles gives a user roles of one application
func (c *Client) AssignApplicationRoles(ctx context.Context, realm, userID, clientID string, roles []string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, userPath(realm, userID)+"/applications/"+url.PathEscape(clientID)+"/roles",
		map[string][]string{"roles": roles}, nil)
}

// UnassignApplicationRole takes a role of one application from a user
func (c *Client) UnassignApplicationRole(ctx context.Context, realm, userID, clientID, role string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodDelete,
		userPath(realm, userID)+"/applications/"+url.PathEscape(clientID)+"/roles/"+url.PathEscape(role), nil, nil)
}

// ---- Checks ----

// Verify calls POST /v1/realms/{realm}/verify-token with the service credential. A refusal (401, 403, 404)
// comes back as *APIError; for 403 insufficient_grant, Details["required_grants"] lists what would allow it.
func (c *Client) Verify(ctx context.Context, realm string, req VerifyRequest) (Verified, error) {
	var out Verified
	err := c.do(ctx, c.cfg.Timeout, http.MethodPost, realmPath(realm)+"/verify-token", req, &out)
	return out, err
}
