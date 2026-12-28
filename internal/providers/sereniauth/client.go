// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// Package sereniauth calls the Admin API of sereni-auth: realms (one per workspace), applications (one per
// base), application roles and grants. Every call sends the service credential as a Bearer token.
//
// Only the calls the app-auth enable flow needs are here. Creates are not retried: each caller treats
// "already exists" (409) as success, so running its whole flow again is the retry.
package sereniauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultTimeout = 2 * time.Second
	// bulkTimeout bounds a bulk grants call: sereni-auth applies each grant on its own
	bulkTimeout = 30 * time.Second
	// realmTimeout bounds creating or updating a realm: Keycloak needs seconds to build one, and giving up early
	// leaves a half-built realm behind. Below SERVER_WRITE_TIMEOUT (30s), so the caller still gets an answer.
	realmTimeout = 20 * time.Second
	maxBodyBytes = 4 << 20
	// MaxBulkGrants is the most grants one bulk call takes (create and delete together)
	MaxBulkGrants = 100
)

// Error codes of sereni-auth this package's callers act on
const (
	CodeRealmExists          = "realm_exists"
	CodeRealmPendingDeletion = "realm_pending_deletion"
	CodeApplicationExists    = "application_exists"
	CodeRoleExists           = "role_exists"
	CodeRealmNotFound        = "realm_not_found"
	CodeApplicationNotFound  = "application_not_found"
)

var (
	// ErrNotConfigured means SERENI_AUTH_SVC_URL or the service credential is empty
	ErrNotConfigured = errors.New("login service is not configured")
	// ErrTimeout means sereni-auth did not answer in time
	ErrTimeout = errors.New("login service timed out")
	// ErrUnavailable means sereni-auth cannot be reached, failed (5xx), or refused our credential (401)
	ErrUnavailable = errors.New("login service is unavailable")
)

// APIError is an error answer of sereni-auth: {"error":{"code","message","reason"},"request_id"}
type APIError struct {
	Status    int
	Code      string
	Message   string
	Reason    string
	RequestID string
	// Details is error.details, e.g. required_grants of a 403 insufficient_grant
	Details map[string]any
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("login service: %s (%d): %s", e.Code, e.Status, e.Message)
	}
	return fmt.Sprintf("login service: %s (%d)", e.Code, e.Status)
}

// IsCode reports whether err is an answer of sereni-auth with this error code
func IsCode(err error, code string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

// Config holds the settings of the client
type Config struct {
	URL        string        // SERENI_AUTH_SVC_URL, without /v1
	Credential string        // SERENI_AUTH_SERVICE_CREDENTIAL, sent as Authorization: Bearer
	Timeout    time.Duration // SERENI_AUTH_TIMEOUT, default 2s
}

// TokenContents is what an access token carries. SereniBase turns every roles and grants item off:
// verify-token looks them up live.
type TokenContents struct {
	UserFields        []string `json:"user_fields,omitempty"`
	RealmRoles        *bool    `json:"realm_roles,omitempty"`
	ApplicationRoles  *bool    `json:"application_roles,omitempty"`
	RealmGrants       *bool    `json:"realm_grants,omitempty"`
	ApplicationGrants *bool    `json:"application_grants,omitempty"`
}

// NoRolesNoGrants returns token contents with every roles and grants item off
func NoRolesNoGrants() *TokenContents {
	off := false
	return &TokenContents{RealmRoles: &off, ApplicationRoles: &off, RealmGrants: &off, ApplicationGrants: &off}
}

// CreateRealmRequest is the body of POST /v1/realms
type CreateRealmRequest struct {
	Realm       string         `json:"realm"`
	DisplayName string         `json:"display_name,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
	Config      map[string]any `json:"config,omitempty"`
	Token       *TokenContents `json:"token,omitempty"`
}

// CreateApplicationRequest is the body of POST /v1/realms/{realm}/applications
type CreateApplicationRequest struct {
	ClientID    string         `json:"client_id"`
	DisplayName string         `json:"display_name,omitempty"`
	Config      map[string]any `json:"config,omitempty"`
	Token       *TokenContents `json:"token,omitempty"`
}

// GrantRoute is one request a grant allows: a method (or "*") and a path template with {param} segments
type GrantRoute struct {
	Method string `json:"method"`
	Route  string `json:"route"`
}

// GrantMeta holds a grant's routes
type GrantMeta struct {
	Routes []GrantRoute `json:"routes"`
}

// GrantInput is one grant to create (or update, when it exists)
type GrantInput struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Meta        *GrantMeta `json:"meta,omitempty"`
}

// BulkGrantsRequest is the body of POST .../applications/{client_id}/grants/bulk
type BulkGrantsRequest struct {
	Create []GrantInput `json:"create,omitempty"`
	Delete []string     `json:"delete,omitempty"`
	Force  bool         `json:"force,omitempty"`
}

// BulkGrantResult is the outcome of one grant: created, updated, deleted, absent or failed
type BulkGrantResult struct {
	Name    string `json:"name"`
	Action  string `json:"action"`
	Outcome string `json:"outcome"`
	Error   *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Reason  string `json:"reason,omitempty"`
	} `json:"error,omitempty"`
}

// BulkGrantsResult is the answer of a bulk call
type BulkGrantsResult struct {
	Failed  int               `json:"failed"`
	Results []BulkGrantResult `json:"results"`
}

// Client calls sereni-auth's Admin API
type Client struct {
	cfg  Config
	http *http.Client
}

// New returns a client. With an empty URL or credential every call returns ErrNotConfigured.
func New(cfg Config) *Client {
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	cfg.Credential = strings.TrimSpace(cfg.Credential)
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	// Each call sets its own deadline (do), so the HTTP client has none
	return &Client{cfg: cfg, http: &http.Client{}}
}

// Configured reports whether the client has a URL and a credential
func (c *Client) Configured() bool {
	return c != nil && c.cfg.URL != "" && c.cfg.Credential != ""
}

// CreateRealm calls POST /v1/realms. 409 realm_exists and realm_pending_deletion come back as *APIError.
func (c *Client) CreateRealm(ctx context.Context, req CreateRealmRequest) error {
	return c.do(ctx, max(c.cfg.Timeout, realmTimeout), http.MethodPost, "/v1/realms", req, nil)
}

// RestoreRealm calls POST /v1/realms/{realm}/restore, for a realm deleted less than 30 days ago
func (c *Client) RestoreRealm(ctx context.Context, realm string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, "/v1/realms/"+url.PathEscape(realm)+"/restore", nil, nil)
}

// DeleteRealm calls DELETE /v1/realms/{realm}: the realm is disabled at once and deleted with its users,
// applications and roles after the grace period (30 days); RestoreRealm undoes it until then.
func (c *Client) DeleteRealm(ctx context.Context, realm string) error {
	return c.do(ctx, max(c.cfg.Timeout, realmTimeout), http.MethodDelete, "/v1/realms/"+url.PathEscape(realm), nil, nil)
}

// DeleteApplication calls DELETE /v1/realms/{realm}/applications/{client_id}: the application, its roles and
// grants. The realm's users stay.
func (c *Client) DeleteApplication(ctx context.Context, realm, clientID string) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodDelete, applicationPath(realm, clientID), nil, nil)
}

// SetRealmEnabled calls POST /v1/realms/{realm}/disable or /enable. Turning a realm off never schedules its
// deletion: users, roles and settings are kept. Both are safe to repeat.
func (c *Client) SetRealmEnabled(ctx context.Context, realm string, enabled bool) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, "/v1/realms/"+url.PathEscape(realm)+"/"+onOff(enabled), nil, nil)
}

// SetApplicationEnabled calls POST .../applications/{client_id}/disable or /enable. Safe to repeat.
func (c *Client) SetApplicationEnabled(ctx context.Context, realm, clientID string, enabled bool) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, applicationPath(realm, clientID)+"/"+onOff(enabled), nil, nil)
}

func onOff(enabled bool) string {
	if enabled {
		return "enable"
	}
	return "disable"
}

// CreateApplication calls POST /v1/realms/{realm}/applications. 409 application_exists comes back as *APIError.
func (c *Client) CreateApplication(ctx context.Context, realm string, req CreateApplicationRequest) error {
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, "/v1/realms/"+url.PathEscape(realm)+"/applications", req, nil)
}

// CreateApplicationRole calls POST /v1/realms/{realm}/applications/{client_id}/roles. 409 role_exists comes
// back as *APIError.
func (c *Client) CreateApplicationRole(ctx context.Context, realm, clientID, name, description string) error {
	body := map[string]string{"name": name}
	if description != "" {
		body["description"] = description
	}
	return c.do(ctx, c.cfg.Timeout, http.MethodPost, applicationPath(realm, clientID)+"/roles", body, nil)
}

// BulkApplicationGrants calls POST .../applications/{client_id}/grants/bulk with at most MaxBulkGrants grants.
// Grants that failed one by one are in the result, not in the error.
func (c *Client) BulkApplicationGrants(ctx context.Context, realm, clientID string, req BulkGrantsRequest) (BulkGrantsResult, error) {
	if len(req.Create)+len(req.Delete) > MaxBulkGrants {
		return BulkGrantsResult{}, fmt.Errorf("at most %d grants per bulk call", MaxBulkGrants)
	}
	var out BulkGrantsResult
	err := c.do(ctx, bulkTimeout, http.MethodPost, applicationPath(realm, clientID)+"/grants/bulk", req, &out)
	return out, err
}

func applicationPath(realm, clientID string) string {
	return "/v1/realms/" + url.PathEscape(realm) + "/applications/" + url.PathEscape(clientID)
}

// do sends one call. 2xx: out is filled when given. 400, 403, 404 and 409 are the caller's problem and come
// back as *APIError. 401 (our credential), 5xx and transport failures are ErrUnavailable or ErrTimeout.
func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, body, out any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	err := c.once(ctx, timeout, method, path, c.serviceHeader(), body, out)
	if apiErr := (*APIError)(nil); errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		// It is our credential that was refused, not the caller's
		return fmt.Errorf("%w: sereni-auth answered %d", ErrUnavailable, apiErr.Status)
	}
	if method == http.MethodGet && (errors.Is(err, ErrUnavailable) || errors.Is(err, ErrTimeout)) {
		// Reads are safe to repeat: one more try for a dropped connection or a busy server
		err = c.once(ctx, timeout, method, path, c.serviceHeader(), body, out)
	}
	return err
}

// serviceHeader authenticates SereniBase itself
func (c *Client) serviceHeader() http.Header {
	return http.Header{"Authorization": {"Bearer " + c.cfg.Credential}}
}

func (c *Client) once(ctx context.Context, timeout time.Duration, method, path string, header http.Header, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.URL+path, reader)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return mapTransportError(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return mapTransportError(err)
	}

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if out != nil && len(raw) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("%w: unreadable answer: %v", ErrUnavailable, err)
			}
		}
		return nil
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: sereni-auth answered %d", ErrUnavailable, resp.StatusCode)
	default:
		return parseAPIError(resp.StatusCode, raw)
	}
}

func parseAPIError(status int, raw []byte) *APIError {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Reason  string         `json:"reason"`
			Details map[string]any `json:"details"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	_ = json.Unmarshal(raw, &envelope)
	code := envelope.Error.Code
	if code == "" {
		code = http.StatusText(status)
	}
	return &APIError{
		Status:    status,
		Code:      code,
		Message:   envelope.Error.Message,
		Reason:    envelope.Error.Reason,
		RequestID: envelope.RequestID,
		Details:   envelope.Error.Details,
	}
}

func mapTransportError(err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return fmt.Errorf("%w: %v", ErrTimeout, err)
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}
