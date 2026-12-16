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
	"math"
	"net/http"
	"strconv"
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
	ForgotPassword(ctx context.Context, from LoginClient, email string) error
	ResendVerification(ctx context.Context, from LoginClient, email string) error
	SetPassword(ctx context.Context, from LoginClient, oneTimeToken, password string) error
	VerifyEmail(ctx context.Context, from LoginClient, oneTimeToken string) (json.RawMessage, error)
}

// loginDone is the data of calls that return nothing else
type loginDone struct {
	OK bool `json:"ok"`
}

func (a *API) registerLogin(keyed *gin.RouterGroup) {
	auth := keyed.Group("/auth", noStore())
	limited := auth.Group("", middleware.RateLimiterBy(
		func(c *gin.Context) string { return currentBase(c).ID + " " + c.ClientIP() },
		loginAttemptsPerMinute,
		func(c *gin.Context, retryAfter time.Duration) {
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
			respondError(c, NewError(CodeRateLimited, "Too many attempts. Try again after the time in Retry-After."))
		}))

	limited.POST("/signup", a.signup)
	limited.POST("/login", a.signIn)
	limited.POST("/forgot-password", a.forgotPassword)
	limited.POST("/resend-verification", a.resendVerification)
	limited.POST("/password", a.setPassword)
	limited.POST("/verify-email", a.verifyEmail)
	auth.POST("/refresh", a.refreshLogin)
	auth.POST("/logout", a.signOut)
	auth.GET("/userinfo", a.userInfo)
	auth.GET("/user-profile", a.userProfile)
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

// GET /auth/userinfo
func (a *API) userInfo(c *gin.Context) {
	who, _ := callerOf(c.Request.Context())
	if who.token == "" {
		respondError(c, NewError(CodeUnauthorized, "Send the signed-in user's access token in Authorization: Bearer, and the API key in X-Api-Key."))
		return
	}
	out, err := a.access.UserInfo(c.Request.Context(), a.loginClient(c), who.token)
	respondLogin(c, http.StatusOK, out, err)
}

// GET /auth/user-profile: the fields a sign-up form needs
func (a *API) userProfile(c *gin.Context) {
	out, err := a.access.UserProfile(c.Request.Context(), a.loginClient(c))
	respondLogin(c, http.StatusOK, out, err)
}

type emailRequest struct {
	Email string `json:"email"`
}

// POST /auth/forgot-password
func (a *API) forgotPassword(c *gin.Context) {
	var req emailRequest
	if !readLogin(c, &req) || !required(c, "email", req.Email) {
		return
	}
	respondDone(c, a.access.ForgotPassword(c.Request.Context(), a.loginClient(c), req.Email))
}

// POST /auth/resend-verification
func (a *API) resendVerification(c *gin.Context) {
	var req emailRequest
	if !readLogin(c, &req) || !required(c, "email", req.Email) {
		return
	}
	respondDone(c, a.access.ResendVerification(c.Request.Context(), a.loginClient(c), req.Email))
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
