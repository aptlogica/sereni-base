// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"
	"errors"

	app_errors "github.com/aptlogica/sereni-base/internal/app-errors"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
)

// appRef is a base whose API is on: its realm (the workspace's ws_ ID) and application (its bs_ ID).
// Every call to sereni-auth takes these from SereniBase's tables, never from the request.
type appRef struct {
	base     baseRow
	realm    string
	clientID string
}

// baseApp returns the base's realm and application; AppAuthNotOn unless both are on
func (s *service) baseApp(ctx context.Context, st *store, baseID string) (appRef, error) {
	if s.auth == nil || !s.auth.Configured() {
		return appRef{}, app_errors.AppAuthNotConfigured
	}
	base, err := st.base(ctx, baseID)
	if err != nil {
		return appRef{}, err
	}
	realm, found, err := st.realm(ctx, base.WorkspaceID)
	if err != nil {
		return appRef{}, err
	}
	app, appFound, err := st.app(ctx, baseID)
	if err != nil {
		return appRef{}, err
	}
	if !found || realm.Status != tenant.AppAuthStatusOn || !appFound || app.Status != tenant.AppAuthStatusOn {
		return appRef{}, app_errors.AppAuthNotOn
	}
	return appRef{base: base, realm: realm.PublicID, clientID: app.ClientID}, nil
}

// workspaceRealm returns the workspace's realm; AppAuthNotOn until app login was turned on once
func (s *service) workspaceRealm(ctx context.Context, st *store, workspaceID string) (string, error) {
	if s.auth == nil || !s.auth.Configured() {
		return "", app_errors.AppAuthNotConfigured
	}
	realm, found, err := st.realm(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	if !found || realm.Status != tenant.AppAuthStatusOn {
		return "", app_errors.AppAuthNotOn
	}
	return realm.PublicID, nil
}

// authError turns a sereni-auth failure into the answer of the route: unreachable is 502, a refusal keeps
// sereni-auth's status, code and message (e.g. 409 user_exists, 400 missing_required_attribute)
func authError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *sereniauth.APIError
	switch {
	case errors.Is(err, sereniauth.ErrNotConfigured):
		return app_errors.AppAuthNotConfigured
	case errors.Is(err, sereniauth.ErrTimeout), errors.Is(err, sereniauth.ErrUnavailable):
		return app_errors.AppAuthUnavailable
	case errors.As(err, &apiErr):
		msg := apiErr.Message
		if msg == "" {
			msg = apiErr.Code
		}
		return &app_errors.APIError{Code: apiErr.Code, Message: msg, StatusCode: apiErr.Status, Details: apiErr.Reason}
	}
	return err
}

// refused is a request SereniBase itself refuses, with a code the UI can act on
func refused(status int, code, message string) error {
	return &app_errors.APIError{Code: code, Message: message, StatusCode: status}
}
