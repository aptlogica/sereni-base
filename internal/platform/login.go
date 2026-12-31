// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/gin-gonic/gin"
)

// App login: /api/v1/{bs}/auth/... signs an app's own users in and out. They are there for every base whose
// API is on; there is no separate switch. SereniBase's own users sign in at /api/v1/auth, not here.

const (
	// loginAttemptsPerMinute caps sign-in, sign-up and email requests per base and client address
	loginAttemptsPerMinute = 20
	maxLoginBodyBytes      = 64 << 10
)

// LoginClient is where an app login request came from
type LoginClient struct {
	SchemaName, BaseID string
	IP                 string
}

// SignupRequest is the body of POST /auth/signup
type SignupRequest struct {
	Email      string              `json:"email"`
	Password   string              `json:"password"`
	FirstName  string              `json:"first_name"`
	LastName   string              `json:"last_name"`
	Attributes map[string][]string `json:"attributes"`
	// RedirectURL is where the link of the confirmation email goes: one of the base's redirect addresses, exactly
	// as saved. Without it the first one is used. The other calls that send an email take it too.
	RedirectURL string `json:"redirect_url"`
}

// ProfileUpdate is the body of PATCH /auth/profile. Only the fields sent change.
type ProfileUpdate struct {
	FirstName  *string             `json:"first_name,omitempty"`
	LastName   *string             `json:"last_name,omitempty"`
	Attributes map[string][]string `json:"attributes,omitempty"`
}

// Permissions is what the caller may do on the base: with their roles, or as a visitor. Tables and folders the
// caller can't use are left out.
type Permissions struct {
	UserID  *string            `json:"user_id"` // null for a visitor
	Roles   []string           `json:"roles"`
	Tables  []TablePermission  `json:"tables"`
	Folders []FolderPermission `json:"folders"`
	// ManageUsers: a role of the user may manage app users, and user management is on for the base
	ManageUsers bool `json:"manage_users"`
	// ManageBase: a role of the user may change tables and fields, and base management is on for the base
	ManageBase bool `json:"manage_base"`
}

// TablePermission says which records of a table the caller may read, and create, change and delete: all, own or none
type TablePermission struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Read  string `json:"read"`
	Write string `json:"write"`
}

// FolderPermission is TablePermission for the files of a storage folder
type FolderPermission struct {
	Name  string `json:"name"`
	Read  string `json:"read"`
	Write string `json:"write"`
}

// AppLogin signs the users of a base's app in. Answers are sereni-auth's JSON.
type AppLogin interface {
	Signup(ctx context.Context, from LoginClient, req SignupRequest) (json.RawMessage, error)
	SignIn(ctx context.Context, from LoginClient, email, password string) (json.RawMessage, error)
	Refresh(ctx context.Context, from LoginClient, refreshToken string) (json.RawMessage, error)
	SignOut(ctx context.Context, from LoginClient, refreshToken string) error
	UserInfo(ctx context.Context, from LoginClient, token string) (json.RawMessage, error)
	UserProfile(ctx context.Context, from LoginClient) (json.RawMessage, error)
	// ForgotPassword and ResendVerification never tell whether the email has an account
	ForgotPassword(ctx context.Context, from LoginClient, email, redirectURL string) error
	ResendVerification(ctx context.Context, from LoginClient, email, redirectURL string) error
	SetPassword(ctx context.Context, from LoginClient, oneTimeToken, password string) error
	VerifyEmail(ctx context.Context, from LoginClient, oneTimeToken string) (json.RawMessage, error)

	// The signed-in user's own account; token is their access token
	UpdateProfile(ctx context.Context, from LoginClient, token string, req ProfileUpdate) (json.RawMessage, error)
	// ChangePassword ends all sessions of the user and answers with the tokens of a new one; empty when the
	// password changed but the user has to log in again
	ChangePassword(ctx context.Context, from LoginClient, token, current, next string) (json.RawMessage, error)
	// Permissions takes an empty token for a visitor
	Permissions(ctx context.Context, from LoginClient, token string) (Permissions, error)
}

// loginDone is the data of calls that return nothing else
type loginDone struct {
	OK bool `json:"ok"`
}

func (a *API) registerLogin(keyed *gin.RouterGroup) {
	auth := keyed.Group("/auth", noStore())
	limited := auth.Group("", middleware.RateLimiterBy(
		func(c *gin.Context) string { return currentBase(c).ID + " " + middleware.ClientAddress(c) },
		loginAttemptsPerMinute,
		func(c *gin.Context, retryAfter time.Duration) {
			respondLimited(c, retryAfter, "Too many attempts. Try again after the time in Retry-After.")
		}))

	limited.POST("/signup", a.signup)
	limited.POST("/login", a.signIn)
	limited.POST("/forgot-password", a.forgotPassword)
	limited.POST("/resend-verification", a.resendVerification)
	limited.POST("/password", a.setPassword)
	limited.POST("/verify-email", a.verifyEmail)
	limited.PATCH("/profile", a.updateProfile)
	limited.POST("/change-password", a.changePassword)
	auth.POST("/refresh", a.refreshLogin)
	auth.POST("/logout", a.signOut)
	auth.GET("/userinfo", a.userInfo)
	auth.GET("/user-profile", a.userProfile)
	auth.GET("/permissions", a.permissions)
}

// noStore keeps tokens out of caches
func noStore() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
}

func (a *API) loginClient(c *gin.Context) LoginClient {
	return LoginClient{SchemaName: a.schema, BaseID: currentBase(c).ID, IP: c.ClientIP()}
}

// readLogin decodes a login body, refusing unknown keys; false when the error was answered
func readLogin(c *gin.Context, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, maxLoginBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(into)
	if err == nil {
		if _, more := dec.Token(); more == io.EOF {
			return true
		}
		err = errors.New("more than one JSON value")
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		respondError(c, NewError(CodePayloadTooLarge, "The request body is too large."))
		return false
	}
	respondError(c, badRequest("The request body must be a JSON object with only the fields this endpoint takes."))
	return false
}

// required answers 400 when one of the name, value pairs is empty
func required(c *gin.Context, pairs ...string) bool {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			respondError(c, badRequest(fmt.Sprintf("%s is required.", pairs[i])))
			return false
		}
	}
	return true
}

func respondLogin(c *gin.Context, status int, data json.RawMessage, err error) {
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, status, data)
}

func respondDone(c *gin.Context, err error) {
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, http.StatusOK, loginDone{OK: true})
}

// POST /auth/signup
func (a *API) signup(c *gin.Context) {
	var req SignupRequest
	if !readLogin(c, &req) || !required(c, "email", req.Email, "password", req.Password) {
		return
	}
	out, err := a.access.Signup(c.Request.Context(), a.loginClient(c), req)
	respondLogin(c, http.StatusCreated, out, err)
}

// POST /auth/login
func (a *API) signIn(c *gin.Context) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !readLogin(c, &req) || !required(c, "email", req.Email, "password", req.Password) {
		return
	}
	out, err := a.access.SignIn(c.Request.Context(), a.loginClient(c), req.Email, req.Password)
	respondLogin(c, http.StatusOK, out, err)
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// POST /auth/refresh
func (a *API) refreshLogin(c *gin.Context) {
	var req refreshRequest
	if !readLogin(c, &req) || !required(c, "refresh_token", req.RefreshToken) {
		return
	}
	out, err := a.access.Refresh(c.Request.Context(), a.loginClient(c), req.RefreshToken)
	respondLogin(c, http.StatusOK, out, err)
}

// POST /auth/logout
func (a *API) signOut(c *gin.Context) {
	var req refreshRequest
	if !readLogin(c, &req) || !required(c, "refresh_token", req.RefreshToken) {
		return
	}
	respondDone(c, a.access.SignOut(c.Request.Context(), a.loginClient(c), req.RefreshToken))
}

// userToken returns the signed-in user's access token; false when there is none and the error was answered
func userToken(c *gin.Context) (string, bool) {
	who, _ := callerOf(c.Request.Context())
	if who.token == "" {
		respondError(c, NewError(CodeUnauthorized, "Send the signed-in user's access token in Authorization: Bearer, and the API key in X-Api-Key."))
		return "", false
	}
	return who.token, true
}

// PATCH /auth/profile: the signed-in user's own names and attributes
func (a *API) updateProfile(c *gin.Context) {
	var req ProfileUpdate
	token, ok := userToken(c)
	if !ok || !readLogin(c, &req) {
		return
	}
	if req.FirstName == nil && req.LastName == nil && len(req.Attributes) == 0 {
		respondError(c, badRequest("Send first_name, last_name or attributes."))
		return
	}
	out, err := a.access.UpdateProfile(c.Request.Context(), a.loginClient(c), token, req)
	respondLogin(c, http.StatusOK, out, err)
}

// POST /auth/change-password
func (a *API) changePassword(c *gin.Context) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	token, ok := userToken(c)
	if !ok || !readLogin(c, &req) || !required(c, "current_password", req.CurrentPassword, "new_password", req.NewPassword) {
		return
	}
	out, err := a.access.ChangePassword(c.Request.Context(), a.loginClient(c), token, req.CurrentPassword, req.NewPassword)
	if err == nil && len(out) == 0 {
		out = json.RawMessage(`{"access_token":null,"refresh_token":null}`) // changed; the user logs in again
	}
	respondLogin(c, http.StatusOK, out, err)
}

// GET /auth/permissions: what the signed-in user, or a visitor, may do
func (a *API) permissions(c *gin.Context) {
	who, _ := callerOf(c.Request.Context())
	if who.Secret {
		respondError(c, badRequest("A secret key may read and write everything. Send a public key, with or without a user's access token."))
		return
	}
	out, err := a.access.Permissions(c.Request.Context(), a.loginClient(c), who.token)
	if err != nil {
		respondError(c, err)
		return
	}
	if out.UserID != nil && !a.countUser(c, *out.UserID) {
		return
	}
	out.ManageUsers = out.ManageUsers && currentBase(c).Settings.enabled(featureUserManagement)
	out.ManageBase = out.ManageBase && currentBase(c).Settings.enabled(featureBaseManagement) && !a.schemaWritesOff.Load()
	respond(c, http.StatusOK, out)
}

// GET /auth/userinfo
func (a *API) userInfo(c *gin.Context) {
	token, ok := userToken(c)
	if !ok {
		return
	}
	out, err := a.access.UserInfo(c.Request.Context(), a.loginClient(c), token)
	if err == nil && !a.countUser(c, subjectOf(out)) {
		return
	}
	respondLogin(c, http.StatusOK, out, err)
}

// subjectOf is the user ID in a userinfo answer, or empty
func subjectOf(userInfo json.RawMessage) string {
	var claims struct {
		Subject string `json:"sub"`
	}
	_ = json.Unmarshal(userInfo, &claims)
	return claims.Subject
}

// GET /auth/user-profile: the fields a sign-up form needs
func (a *API) userProfile(c *gin.Context) {
	out, err := a.access.UserProfile(c.Request.Context(), a.loginClient(c))
	respondLogin(c, http.StatusOK, out, err)
}

type emailRequest struct {
	Email       string `json:"email"`
	RedirectURL string `json:"redirect_url"`
}

// POST /auth/forgot-password
func (a *API) forgotPassword(c *gin.Context) {
	var req emailRequest
	if !readLogin(c, &req) || !required(c, "email", req.Email) {
		return
	}
	respondDone(c, a.access.ForgotPassword(c.Request.Context(), a.loginClient(c), req.Email, req.RedirectURL))
}

// POST /auth/resend-verification
func (a *API) resendVerification(c *gin.Context) {
	var req emailRequest
	if !readLogin(c, &req) || !required(c, "email", req.Email) {
		return
	}
	respondDone(c, a.access.ResendVerification(c.Request.Context(), a.loginClient(c), req.Email, req.RedirectURL))
}

// POST /auth/password: a new password with the token of a reset or invite email
func (a *API) setPassword(c *gin.Context) {
	var req struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if !readLogin(c, &req) || !required(c, "token", req.Token, "new_password", req.NewPassword) {
		return
	}
	respondDone(c, a.access.SetPassword(c.Request.Context(), a.loginClient(c), req.Token, req.NewPassword))
}

// POST /auth/verify-email: the token of a verification email
func (a *API) verifyEmail(c *gin.Context) {
	var req struct {
		Token string `json:"token"`
	}
	if !readLogin(c, &req) || !required(c, "token", req.Token) {
		return
	}
	out, err := a.access.VerifyEmail(c.Request.Context(), a.loginClient(c), req.Token)
	respondLogin(c, http.StatusOK, out, err)
}
