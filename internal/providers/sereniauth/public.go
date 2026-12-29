// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package sereniauth

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// Calls made for an app user. They carry the user's own token or password, never the service credential, so
// a 401 is about the user and comes back as *APIError.

// loginTimeout bounds a sign-in or sign-up: Keycloak hashes the password, which takes longer than a check
const loginTimeout = 10 * time.Second

// PublicCall is one call to the Auth API of a realm (/v1/realms/{realm}/auth/...)
type PublicCall struct {
	Method   string
	Path     string // after the realm, e.g. /auth/login
	Token    string // the user's access token, when the call needs one
	ClientIP string // the app user's address, for sereni-auth's own limits (it must trust SereniBase as a proxy)
	Body     any
}

// Public makes a call for an app user and returns the answer's JSON; empty for 204
func (c *Client) Public(ctx context.Context, realm string, call PublicCall) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.public(ctx, max(c.cfg.Timeout, loginTimeout), realm, call, &out)
	return out, err
}

// VerifyUserToken is Verify for a request's own token: an invalid, expired or revoked token is a 401 *APIError
func (c *Client) VerifyUserToken(ctx context.Context, realm string, req VerifyRequest) (Verified, error) {
	var out Verified
	err := c.public(ctx, c.cfg.Timeout, realm, PublicCall{Method: http.MethodPost, Path: "/verify-token", Body: req}, &out)
	return out, err
}

func (c *Client) public(ctx context.Context, timeout time.Duration, realm string, call PublicCall, out any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	header := http.Header{}
	if call.Token != "" {
		header.Set("Authorization", "Bearer "+call.Token)
	}
	if call.ClientIP != "" {
		header.Set("X-Forwarded-For", call.ClientIP)
	}
	return c.once(ctx, timeout, call.Method, realmPath(realm)+call.Path, header, call.Body, out)
}
