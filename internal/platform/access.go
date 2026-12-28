// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package platform

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// The request check. Every route of a base except its docs needs an API key in X-Api-Key (or as the Bearer
// token):
//   - a secret key (sk_) reads and writes every record; schema changes also need its schema:write scope, and
//     app users its users:manage scope
//   - a public key (pk_) is limited by Roles & rules, as the app user whose access token is in
//     Authorization: Bearer, or as Anonymous without one
// Anything the check can't settle is refused.

// KeyAccess is what a valid API key may do
type KeyAccess struct {
	Secret      bool
	SchemaWrite bool
	UsersManage bool
}

// AccessService checks keys and rules and signs app users in (appauth.Service). Its errors are *Error when
// the client should see them.
type AccessService interface {
	// CheckKey finds the key among the base's active keys; false when it isn't one
	CheckKey(ctx context.Context, schemaName, baseID, key string) (KeyAccess, bool, error)
	// Authorize returns nil when the rules allow the call to the user of token, or to Anonymous when token is
	// empty. route is relative to the base and names the table by its DB name. With RecordAccess.OwnOnly the
	// rules allow the call on the user's own rows only, and the API narrows it to them.
	Authorize(ctx context.Context, schemaName, baseID, token, method, route string) (RecordAccess, error)
	// AuthorizeFile is Authorize for the files of a storage folder, which have an owner: it says whether the
	// caller may use all of them or only their own.
	AuthorizeFile(ctx context.Context, schemaName, baseID, token, method, route string) (FileAccess, error)
	AppLogin
	AppUsers
}

// WithAccess sets the request check. Without it every route that needs a key answers 503.
func (a *API) WithAccess(s AccessService) *API {
	a.access = s
	return a
}

// RecordAccess says which rows of a table the caller may use: all, or with OwnOnly those UserID owns (the
// rows whose OwnerColumn holds UserID). UserID is set whenever OwnOnly is.
type RecordAccess struct {
	OwnOnly bool
	UserID  string
}

// caller is who a request is made by
type caller struct {
	KeyAccess
	token string       // the app user's access token; empty for Anonymous
	rows  RecordAccess // what the rules allow of the table the request addresses
}

// callerKey holds the caller in the request's context, which every query of the request is made with
type callerKey struct{}

func callerOf(ctx context.Context) (caller, bool) {
	who, ok := ctx.Value(callerKey{}).(caller)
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
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), callerKey{}, caller{KeyAccess: access, token: token}))
		c.Next()
	}
}

// requireSchemaKey guards base management: only a secret key that may change the schema passes
func requireSchemaKey() gin.HandlerFunc {
	return func(c *gin.Context) {
		if who, ok := callerOf(c.Request.Context()); !ok || !who.Secret || !who.SchemaWrite {
			respondError(c, NewError(CodeForbidden, "Base management needs a secret key that is allowed to make schema changes."))
			return
		}
		c.Next()
	}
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
			respondError(c, err)
			return
		}
		if rows.OwnOnly {
			if rows.UserID == "" {
				// Own rows need someone to own them
				respondError(c, NewError(CodeForbidden, "The access rules of this base don't allow this."))
				return
			}
			who.rows = rows
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), callerKey{}, who))
		}
		c.Next()
	}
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
