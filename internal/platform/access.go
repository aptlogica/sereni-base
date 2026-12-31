// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/aptlogica/sereni-base/internal/services/audit"
	"github.com/gin-gonic/gin"
)

// The request check. Every route of a base except its docs needs an API key in X-Api-Key (or as the Bearer
// token):
//   - a secret key (sk_) reads and writes every record; schema changes also need its schema:write scope, and
//     app users its users:manage scope
//   - a public key (pk_) is limited by Roles & rules, as the app user whose access token is in
//     Authorization: Bearer, or as Anonymous without one. A role can also let its users manage app users,
//     or tables and fields
// Anything the check can't settle is refused.

// KeyAccess is what a valid API key may do
type KeyAccess struct {
	ID          string // the key's ID, never the key itself
	Secret      bool
	SchemaWrite bool
	UsersManage bool
}

// AccessService checks keys and rules and signs app users in (appauth.Service). Its errors are *Error when
// the client should see them.
type AccessService interface {
	// CheckKey finds the key among the base's active keys; false when it isn't one
	CheckKey(ctx context.Context, schemaName, baseID, key string) (KeyAccess, bool, error)
	// OriginAllowed says whether a website may use the base's public keys. Without a saved list every one may.
	OriginAllowed(ctx context.Context, schemaName, baseID, origin string) (bool, error)
	// Authorize returns nil when the rules allow the call to the user of token, or to Anonymous when token is
	// empty. route is relative to the base and names the table by its DB name. With RecordAccess.OwnOnly the
	// rules allow the call on the user's own rows only, and the API narrows it to them.
	Authorize(ctx context.Context, schemaName, baseID, token, method, route string) (RecordAccess, error)
	// AuthorizeFile is Authorize for the files of a storage folder, which have an owner: it says whether the
	// caller may use all of them or only their own.
	AuthorizeFile(ctx context.Context, schemaName, baseID, token, method, route string) (FileAccess, error)
	AppLogin
	AppUsers
	People
}

// WithAccess sets the request check. Without it every route that needs a key answers 503.
func (a *API) WithAccess(s AccessService) *API {
	a.access = s
	return a
}

// RecordAccess says which rows of a table the caller may use: all, or with OwnOnly those UserID owns (the
// rows whose OwnerColumn holds UserID). UserID is the signed-in user when a rule of theirs decided, so it is
// always set with OwnOnly; it is empty for Anonymous.
type RecordAccess struct {
	OwnOnly bool
	UserID  string
}

// caller is who a request is made by
type caller struct {
	KeyAccess
	token string       // the app user's access token; empty for Anonymous
	rows  RecordAccess // what the rules allow of the table the request addresses
	// userID is the signed-in app user, empty for Anonymous and until the rules were checked
	userID string
}

// callerKey holds the caller in the request's context, which every query of the request is made with
type callerKey struct{}

// callerOf also takes the gin context itself, which doesn't look into its request's context: without this, code
// given one would silently see no caller, and so no owner rule.
func callerOf(ctx context.Context) (caller, bool) {
	who, ok := ctx.Value(callerKey{}).(caller)
	if !ok {
		if c, isGin := ctx.Value(gin.ContextKey).(*gin.Context); isGin && c.Request != nil {
			who, ok = c.Request.Context().Value(callerKey{}).(caller)
		}
	}
	return who, ok
}

var errAccessUnavailable = NewError(CodeUnavailable, "API keys and access rules can't be checked right now. Try again shortly.")

// credentials reads the API key and the app user's token of a request. A key may also be sent as the Bearer
// token, when there is no user token to send.
func credentials(c *gin.Context) (key, token string) {
	key = strings.TrimSpace(c.GetHeader("X-Api-Key"))
	if scheme, value, ok := strings.Cut(c.GetHeader("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") {
		token = strings.TrimSpace(value)
	}
	if strings.HasPrefix(token, "pk_") || strings.HasPrefix(token, "sk_") {
		if key == "" {
			key = token
		}
		token = ""
	}
	return key, token
}

// requireKey lets a request through only with an active API key of the base
func (a *API) requireKey() gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.access == nil {
			respondError(c, errAccessUnavailable)
			return
		}
		key, token := credentials(c)
		if key == "" {
			respondError(c, NewError(CodeUnauthorized, "Send an API key of this base in the X-Api-Key header. Keys are made in Developer > API keys."))
			return
		}
		access, ok, err := a.access.CheckKey(c.Request.Context(), a.schema, currentBase(c).ID, key)
		if err != nil {
			respondError(c, err)
			return
		}
		if !ok {
			respondError(c, NewError(CodeUnauthorized, "This API key is not valid for this base. It may have been revoked or have expired."))
			return
		}
		if access.Secret && !a.countSecretKey(c, key) {
			return
		}
		if !access.Secret && !a.checkOrigin(c) {
			return
		}
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), callerKey{}, caller{KeyAccess: access, token: token}))
		c.Next()
	}
}

// checkOrigin refuses a public key on a website that isn't among the allowed ones. Only browsers name the website
// (Origin); other programs send what they like, so this keeps other sites from using a key, not attackers out. The
// server's own pages (/docs) always pass. The CORS headers stay as they are, so the site can read the reason.
func (a *API) checkOrigin(c *gin.Context) bool {
	origin := strings.TrimSpace(c.GetHeader("Origin"))
	if origin == "" || strings.EqualFold(origin, requestOrigin(c)) {
		return true
	}
	allowed, err := a.access.OriginAllowed(c.Request.Context(), a.schema, currentBase(c).ID, origin)
	if err != nil {
		respondError(c, err)
		return false
	}
	if !allowed {
		c.Set(ctxRefusal, fmt.Sprintf("The website %s is not an allowed origin. To allow it, add it in Login settings.", clip(origin, 200)))
		respondError(c, NewError(CodeForbidden, "This website may not use this app's API. The app's owner can allow it in Login settings."))
		return false
	}
	return true
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// requireSchemaAccess guards base management: a secret key passes that may change the schema, and a signed-in user
// whose role may manage the base (Roles & rules)
func (a *API) requireSchemaAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		who, ok := callerOf(c.Request.Context())
		if !ok || !who.Secret || !who.SchemaWrite {
			if !ok || who.Secret || who.token == "" {
				respondError(c, NewError(CodeForbidden,
					"Base management needs a secret key that is allowed to make schema changes, or a signed-in user whose role is."))
				return
			}
			userID, ok := a.passManager(c, who, a.access.AuthorizeSchema, "tables and fields")
			if !ok {
				return
			}
			c.Set(audit.AppUserID, userID)
		}
		// Who makes the change, for the audit log
		c.Set(audit.KeyID, who.ID)
		c.Set(audit.BaseID, currentBase(c).ID)
		c.Next()
	}
}

// passManager lets a signed-in user go on whom authorize allows to manage what is named. False: answered.
func (a *API) passManager(c *gin.Context, who caller,
	authorize func(ctx context.Context, schemaName, baseID, token string) (string, error), what string) (string, bool) {
	userID, err := authorize(c.Request.Context(), a.schema, currentBase(c).ID, who.token)
	if err == nil && userID == "" {
		err = errAccessUnavailable // never go on without knowing who asks
	}
	if err != nil {
		var apiErr *Error
		if errors.As(err, &apiErr) && apiErr.Code == CodeForbidden {
			c.Set(ctxRefusal, fmt.Sprintf("App user %s: none of their roles may manage %s. To allow it, open Roles & rules > Management.",
				tokenSubject(who.token), what))
		}
		respondError(c, err)
		return "", false
	}
	if !a.countUser(c, userID) {
		return "", false
	}
	who.userID = userID
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), callerKey{}, who))
	return userID, true
}

// requireRules checks a public key's request against the base's access rules
func (a *API) requireRules() gin.HandlerFunc {
	return func(c *gin.Context) {
		who, ok := callerOf(c.Request.Context())
		if !ok {
			respondError(c, errAccessUnavailable)
			return
		}
		if who.Secret {
			c.Next()
			return
		}
		route, err := a.ruleRoute(c)
		if err != nil {
			respondError(c, err)
			return
		}
		method := c.Request.Method
		if method == MethodQuery {
			method = http.MethodPost // the same call; sereni-auth knows no QUERY method
		}
		rows, err := a.access.Authorize(c.Request.Context(), a.schema, currentBase(c).ID, who.token, method, route)
		if err != nil {
			noteRefusal(c, err, who.token, method, a.ruleSubject(c))
			respondError(c, err)
			return
		}
		if !a.countUser(c, rows.UserID) {
			return
		}
		if rows.OwnOnly {
			if rows.UserID == "" {
				// Own rows need someone to own them
				respondError(c, NewError(CodeForbidden, "The access rules of this base don't allow this."))
				return
			}
			who.rows = rows
		}
		who.userID = rows.UserID
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), callerKey{}, who))
		c.Next()
	}
}

// noteRefusal tells the owner, in the access log, which rule was missing. The client only learns that the rules
// refused: more would tell strangers how the base is protected.
func noteRefusal(c *gin.Context, err error, token, method, what string) {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return
	}
	who, whose := "Visitors (Anonymous)", "Anonymous"
	if token != "" {
		who, whose = "This app user", "one of the user's roles"
		if id := tokenSubject(token); id != "" {
			who = "App user " + id
		}
	}
	switch apiErr.Code {
	case CodeAppAccessRequired:
		c.Set(ctxRefusal, who+" has no access to this app. Give access in App users, or change App access in Login settings.")
	case CodeForbidden:
		action := "read"
		if isWrite(method, c.FullPath()) {
			action = "write"
		}
		c.Set(ctxRefusal, fmt.Sprintf("%s: no rule allows to %s %s. To allow it, give %s to %s in Roles & rules.", who, action, what, action, whose))
	}
}

// isWrite tells calls that need a rule to write from those that need one to read; finding and counting records are POST
func isWrite(method, fullPath string) bool {
	return method != http.MethodGet && !strings.HasSuffix(fullPath, "/query") && !strings.HasSuffix(fullPath, "/aggregate")
}

// ruleSubject is the table of the request in words
func (a *API) ruleSubject(c *gin.Context) string {
	if name := c.Param("table"); name != "" {
		if table, err := a.resolveTable(c, currentBase(c), name); err == nil {
			name = table.Title
		}
		return "the table " + strconv.Quote(name)
	}
	return "the list of tables"
}

// tokenSubject reads the user ID of a token that was already checked; empty when it can't be read
func tokenSubject(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	return subjectOf(payload)
}

// ruleRoute is the request's path as the rules name it: from the base, with the table's DB name in place of
// the name or ID in the URL, and a fixed word for the record, which no rule looks at
func (a *API) ruleRoute(c *gin.Context) (string, error) {
	_, route, ok := strings.Cut(c.FullPath(), "/:bs")
	if !ok {
		return "", fmt.Errorf("no base in route %q", c.FullPath())
	}
	if strings.Contains(route, ":table") {
		table, err := a.resolveTable(c, currentBase(c), c.Param("table"))
		if err != nil {
			return "", err
		}
		route = strings.Replace(route, ":table", table.Alias, 1)
	}
	return strings.Replace(route, ":record", "record", 1), nil
}

// allowLinkedRead checks that the caller may read a linked table, before a request reaches its fields through
// expand or a filter such as Customer.Country. Lookups don't need it: they are fields of the table itself.
func (a *API) allowLinkedRead(ctx context.Context, base baseRef, table *tableInfo) error {
	who, ok := callerOf(ctx)
	if !ok || a.access == nil {
		return errAccessUnavailable
	}
	if who.Secret {
		return nil
	}
	rows, err := a.access.Authorize(ctx, a.schema, base.ID, who.token, http.MethodGet, "/tables/"+table.Alias+"/records")
	if err != nil {
		return err
	}
	if rows.OwnOnly {
		// expand and link filters read the linked table's rows without the owner filter, so they would show
		// rows of others
		return NewError(CodeForbidden, fmt.Sprintf(
			"The access rules give only own rows of %q, so it can't be reached through a link field (expand or a filter on its fields). List its records directly.", table.Title))
	}
	return nil
}
