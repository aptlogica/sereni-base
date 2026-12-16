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
// roles on the base and block them. Sign-up (/auth/signup) takes no role: anyone can call it with the public key. It needs the per-base switch and a secret key with users:manage; a public key never
// passes, whatever the roles of the signed-in user.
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
	Status        string              `json:"status"` // active, unverified, pending or blocked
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
}

// blockedUser is the answer of block and unblock: the user, and what else the call changed
type blockedUser struct {
	AppUser
	Warning string `json:"warning"`
}

func (a *API) registerUsers(keyed *gin.RouterGroup) {
	users := keyed.Group("/users", requireUsersKey(), a.requireFeature(featureUserManagement), noStore())
	users.GET("", a.listAppUsers)
	users.POST("", a.createAppUser)
	users.GET("/:user", a.getAppUser)
	users.PUT("/:user/roles", a.setAppUserRoles)
	users.POST("/:user/block", a.setAppUserBlocked(true))
	users.POST("/:user/unblock", a.setAppUserBlocked(false))
}

// requireUsersKey lets only a secret key that may manage app users pass
func requireUsersKey() gin.HandlerFunc {
	return func(c *gin.Context) {
		if who, ok := callerOf(c.Request.Context()); !ok || !who.Secret || !who.UsersManage {
			respondError(c, NewError(CodeForbidden, "User management needs a secret key that is allowed to manage app users."))
			return
		}
		c.Next()
	}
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
	case "", "active", "unverified", "pending", "blocked":
	default:
		respondError(c, badRequest("status must be active, unverified, pending or blocked."))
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
		user, err := a.access.SetAppUserBlocked(c.Request.Context(), a.schema, currentBase(c).ID, id, blocked)
		if err != nil {
			respondError(c, err)
			return
		}
		respond(c, http.StatusOK, blockedUser{AppUser: user, Warning: warning})
	}
}
