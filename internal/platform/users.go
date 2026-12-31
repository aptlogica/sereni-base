// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// User management: /api/v1/{bs}/users lets a customer's server add and list the base's app users, set their
// roles on the base and block them. Sign-up (/auth/signup) takes no role: anyone can call it with the public key.
// It needs the per-base switch, and either a secret key with users:manage or a public key with the access token of
// a user whose role may manage app users (Roles & rules). Such a user is held to what their own roles allow:
// see CheckUserChange.
//
// Roles belong to the base. The account does not: it is one for every base of the workspace, so a block works
// on all of them. The answer of a block says so.

const (
	defaultUserLimit = 50
	maxUserLimit     = 100
	maxUserPage      = 1_000_000

	blockWarning   = "The account is shared by every base of the workspace, so the user is blocked on all of them and signed out everywhere."
	unblockWarning = "The account is shared by every base of the workspace, so the user can sign in on all of them again."
)

// AppUser is an app user as the base API shows it. Roles are those on the base of the request.
type AppUser struct {
	ID            string              `json:"id"`
	Email         string              `json:"email"`
	FirstName     string              `json:"first_name"`
	LastName      string              `json:"last_name"`
	Status        string              `json:"status"` // active, pending or blocked
	EmailVerified bool                `json:"email_verified"`
	Attributes    map[string][]string `json:"attributes"`
	Roles         []string            `json:"roles"`
	CreatedAt     *time.Time          `json:"created_at"`
}

// CreateAppUserRequest is the body of POST /users: Password, or Invite to let the user choose one
type CreateAppUserRequest struct {
	Email      string              `json:"email"`
	Password   string              `json:"password"`
	Invite     bool                `json:"invite"`
	FirstName  string              `json:"first_name"`
	LastName   string              `json:"last_name"`
	Attributes map[string][]string `json:"attributes"`
	Roles      []string            `json:"roles"` // nil: the base's default roles
}

// CreatedAppUser is a new user, and what became of their invite or welcome email
type CreatedAppUser struct {
	AppUser
	EmailStatus string `json:"email_status,omitempty"` // queued, sent or failed
}

// AppUserQuery is a page of the user list
type AppUserQuery struct {
	Search string
	Status string // empty: any
	Page   int    // from 1
	Limit  int
}

// AppUsers manages the app users of one base. A user without a role on the base is not found, except by
// SetAppUserRoles, which can give the first one.
type AppUsers interface {
	// ListAppUsers returns a page and whether there are more. A page can hold fewer than Limit users.
	ListAppUsers(ctx context.Context, schemaName, baseID string, q AppUserQuery) ([]AppUser, bool, error)
	GetAppUser(ctx context.Context, schemaName, baseID, userID string) (AppUser, error)
	// CreateAppUser adds a user with a password, or invites one
	CreateAppUser(ctx context.Context, schemaName, baseID string, req CreateAppUserRequest) (CreatedAppUser, error)
	SetAppUserRoles(ctx context.Context, schemaName, baseID, userID string, roles []string) (AppUser, error)
	SetAppUserBlocked(ctx context.Context, schemaName, baseID, userID string, blocked bool) (AppUser, error)
	// AuthorizeUsers returns the signed-in user of token when one of their roles may manage app users
	AuthorizeUsers(ctx context.Context, schemaName, baseID, token string) (userID string, err error)
	// AuthorizeSchema is AuthorizeUsers for tables and fields (base management)
	AuthorizeSchema(ctx context.Context, schemaName, baseID, token string) (userID string, err error)
	// CheckUserChange refuses a change that a signed-in manager may not make, before it is made
	CheckUserChange(ctx context.Context, schemaName, baseID, managerID string, change UserChange) error
}

// UserChange is what a signed-in manager wants to do: add a user (no UserID), set roles, or block and unblock
type UserChange struct {
	UserID string
	// Roles is the full list wanted. nil for a new user: the base's default roles
	Roles []string
	// Block: the change blocks or unblocks the account, and Roles is not looked at
	Block bool
}

// blockedUser is the answer of block and unblock: the user, and what else the call changed
type blockedUser struct {
	AppUser
	Warning string `json:"warning"`
}

func (a *API) registerUsers(keyed *gin.RouterGroup) {
	users := keyed.Group("/users", a.requireUsersAccess(), a.requireFeature(featureUserManagement), noStore())
	users.GET("", a.listAppUsers)
	users.POST("", a.createAppUser)
	users.GET("/:user", a.getAppUser)
	users.PUT("/:user/roles", a.setAppUserRoles)
	users.POST("/:user/block", a.setAppUserBlocked(true))
	users.POST("/:user/unblock", a.setAppUserBlocked(false))
}

// requireUsersAccess lets a secret key pass that may manage app users, and a signed-in user whose role may
func (a *API) requireUsersAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		who, ok := callerOf(c.Request.Context())
		if ok && who.Secret && who.UsersManage {
			c.Next()
			return
		}
		if !ok || who.Secret || who.token == "" {
			respondError(c, NewError(CodeForbidden,
				"User management needs a secret key that is allowed to manage app users, or a signed-in user whose role is."))
			return
		}
		if _, ok := a.passManager(c, who, a.access.AuthorizeUsers, "app users"); !ok {
			return
		}
		c.Next()
	}
}

// mayChange checks a change of a signed-in manager; a secret key may make every one. False: answered.
func (a *API) mayChange(c *gin.Context, change UserChange) bool {
	who, ok := callerOf(c.Request.Context())
	if ok && who.Secret {
		return true
	}
	if !ok || who.userID == "" {
		respondError(c, errAccessUnavailable)
		return false
	}
	if err := a.access.CheckUserChange(c.Request.Context(), a.schema, currentBase(c).ID, who.userID, change); err != nil {
		respondError(c, err)
		return false
	}
	return true
}

// ErrAppUserNotFound is the answer for an ID without an account, and for an account without a role on the base:
// the two are not told apart, so a key can't find out who uses the workspace's other bases
func ErrAppUserNotFound() *Error {
	return notFound("No app user with this ID has a role on this base.")
}

// pathUser is the user ID of the path; ok is false when the error was answered
func pathUser(c *gin.Context) (id string, ok bool) {
	u, err := uuid.Parse(c.Param("user"))
	if err != nil {
		respondError(c, ErrAppUserNotFound())
		return "", false
	}
	return u.String(), true
}

// GET /users
func (a *API) listAppUsers(c *gin.Context) {
	q := AppUserQuery{Search: c.Query("search"), Status: c.Query("status"), Page: 1, Limit: defaultUserLimit}
	switch q.Status {
	case "", "active", "pending", "blocked":
	default:
		respondError(c, badRequest("status must be active, pending or blocked."))
		return
	}
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxUserLimit {
			respondError(c, badRequest(fmt.Sprintf("limit must be a whole number from 1 to %d.", maxUserLimit)))
			return
		}
		q.Limit = n
	}
	// The login service pages by number, so the cursor is the next page's number
	if raw := c.Query("cursor"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxUserPage {
			respondError(c, badRequest("cursor is not valid. Send meta.next_cursor of the previous page."))
			return
		}
		q.Page = n
	}
	users, more, err := a.access.ListAppUsers(c.Request.Context(), a.schema, currentBase(c).ID, q)
	if err != nil {
		respondError(c, err)
		return
	}
	next := ""
	if more {
		next = strconv.Itoa(q.Page + 1)
	}
	respondList(c, users, next, q.Limit, nil)
}

// POST /users
func (a *API) createAppUser(c *gin.Context) {
	var req CreateAppUserRequest
	if !readLogin(c, &req) || !required(c, "email", req.Email) {
		return
	}
	if req.Invite == (req.Password != "") {
		respondError(c, badRequest("Send either password, or invite: true to let the user choose one from an email."))
		return
	}
	if who, _ := callerOf(c.Request.Context()); !who.Secret && !req.Invite {
		// The email of a user added with a password counts as confirmed, and the account works on every base of
		// the workspace: a signed-in manager could take someone else's address
		respondError(c, NewError(CodeForbidden, "A signed-in user can only invite: send invite: true instead of a password."))
		return
	}
	if !a.mayChange(c, UserChange{Roles: req.Roles}) {
		return
	}
	user, err := a.access.CreateAppUser(c.Request.Context(), a.schema, currentBase(c).ID, req)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, http.StatusCreated, user)
}

// GET /users/{user}
func (a *API) getAppUser(c *gin.Context) {
	id, ok := pathUser(c)
	if !ok {
		return
	}
	user, err := a.access.GetAppUser(c.Request.Context(), a.schema, currentBase(c).ID, id)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, http.StatusOK, user)
}

// PUT /users/{user}/roles: the full list of the user's roles on this base
func (a *API) setAppUserRoles(c *gin.Context) {
	id, ok := pathUser(c)
	if !ok {
		return
	}
	var req struct {
		Roles []string `json:"roles"`
	}
	if !readLogin(c, &req) {
		return
	}
	if req.Roles == nil { // a missing list must not take every role away
		respondError(c, badRequest("roles is required: the full list of the user's roles on this base, or [] for none."))
		return
	}
	if !a.mayChange(c, UserChange{UserID: id, Roles: req.Roles}) {
		return
	}
	user, err := a.access.SetAppUserRoles(c.Request.Context(), a.schema, currentBase(c).ID, id, req.Roles)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, http.StatusOK, user)
}

// POST /users/{user}/block and /unblock
func (a *API) setAppUserBlocked(blocked bool) gin.HandlerFunc {
	warning := unblockWarning
	if blocked {
		warning = blockWarning
	}
	return func(c *gin.Context) {
		id, ok := pathUser(c)
		if !ok {
			return
		}
		if !a.mayChange(c, UserChange{UserID: id, Block: true}) {
			return
		}
		user, err := a.access.SetAppUserBlocked(c.Request.Context(), a.schema, currentBase(c).ID, id, blocked)
		if err != nil {
			respondError(c, err)
			return
		}
		respond(c, http.StatusOK, blockedUser{AppUser: user, Warning: warning})
	}
}
