// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import "time"

// BaseAPIResponse is the public API status of a base. PublicID, BasePath and EnabledAt are
// empty until the API is turned on for the first time.
type BaseAPIResponse struct {
	BaseID  string `json:"base_id"`
	Enabled bool   `json:"enabled"`
	// Permanent public ID, e.g. bs_8f3k2m9qx7
	PublicID string `json:"public_id,omitempty"`
	// Path of the base's public API, e.g. /api/v1/bs_8f3k2m9qx7
	BasePath  string     `json:"base_path,omitempty"`
	EnabledAt *time.Time `json:"enabled_at,omitempty"`
	// Settings are the base API's per-feature settings, e.g. base_management
	Settings *BaseAPISettings `json:"settings,omitempty"`
}

// BaseManagementSettings turns the schema write APIs (tables, columns, constraints, primary key) on for a base
type BaseManagementSettings struct {
	Enabled bool `json:"enabled"`
	// The user who turned it on; schema writes through the API are made in this user's name
	EnabledBy string `json:"enabled_by,omitempty"`
	// The current name of that user, looked up for every answer; empty when the account is gone
	EnabledByName string     `json:"enabled_by_name,omitempty"`
	EnabledAt     *time.Time `json:"enabled_at,omitempty"`
}

// UserManagementSettings turns the app user routes of the base API (/users) on for a base
type UserManagementSettings struct {
	Enabled   bool   `json:"enabled"`
	EnabledBy string `json:"enabled_by,omitempty"`
	// The current name of that user, looked up for every answer; empty when the account is gone
	EnabledByName string     `json:"enabled_by_name,omitempty"`
	EnabledAt     *time.Time `json:"enabled_at,omitempty"`
}

// BaseAPISettings has one entry per feature
type BaseAPISettings struct {
	BaseManagement BaseManagementSettings `json:"base_management"`
	UserManagement UserManagementSettings `json:"user_management"`
	Docs           BaseDocsSettings       `json:"docs"`
}

// BaseDocsSettings says who may open the base's API docs (/docs, /redoc, /openapi.json, /postman.json)
type BaseDocsSettings struct {
	// Private docs open with a link from the app, which expires, or with a secret key. Public: for everyone with
	// the address.
	Private bool `json:"private"`
}

// DocsLinkRequest is the body of POST /base/{id}/api/docs-link
type DocsLinkRequest struct {
	// Days the link works, 1 to 30
	Days int `json:"days" binding:"required,min=1,max=30"`
}

// DocsLinkResponse has the paths of the base's docs on this server, with a signature that expires
type DocsLinkResponse struct {
	Docs      string    `json:"docs"`
	Redoc     string    `json:"redoc"`
	OpenAPI   string    `json:"openapi"`
	Postman   string    `json:"postman"`
	ExpiresAt time.Time `json:"expires_at"`
}

// UpdateBaseAPISettingsRequest is the body of PATCH /base/{id}/api/settings; only the features sent change
type UpdateBaseAPISettingsRequest struct {
	BaseManagement *struct {
		Enabled *bool `json:"enabled" binding:"required"`
	} `json:"base_management"`
	UserManagement *struct {
		Enabled *bool `json:"enabled" binding:"required"`
	} `json:"user_management"`
	Docs *struct {
		Private *bool `json:"private" binding:"required"`
	} `json:"docs"`
}
