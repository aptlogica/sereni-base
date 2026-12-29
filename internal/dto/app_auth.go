// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import "time"

// AppAuthStatus is what Developer › Overview shows: the base API switch, app login of the workspace, the
// setup checklist and what to check before going live
type AppAuthStatus struct {
	BaseID         string `json:"base_id"`
	BaseTitle      string `json:"base_title"`
	WorkspaceID    string `json:"workspace_id"`
	WorkspaceTitle string `json:"workspace_title"`
	// State of the Overview switch: off, enabling, on or failed
	State string `json:"state"`
	// LastError is set when State is failed
	LastError string `json:"last_error,omitempty"`
	// Configured is false when this server has no login service set up: the API cannot be turned on
	Configured bool             `json:"configured"`
	API        BaseAPIResponse  `json:"api"`
	// PublicKey is an active pk_ key of the base, for the "Connect your app" snippet
	PublicKey string `json:"public_key,omitempty"`
	AppLogin   AppLoginStatus   `json:"app_login"`
	Grants     AppGrantsStatus  `json:"grants"`
	Checklist  []ChecklistItem  `json:"checklist"`
	Warnings   []AppAuthWarning `json:"warnings"`
	// Services are the services this server works with, as last checked
	Services []ServiceStatus `json:"services,omitempty"`
}

// ServiceStatus is one service this server works with. State is ok, not_set or unreachable; Message says what
// doesn't work without it.
type ServiceStatus struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// AppLoginStatus is the workspace's realm in the login service, shared by every base of the workspace
type AppLoginStatus struct {
	// RealmID is the workspace's ws_ public ID, also the realm name; empty until app login is first turned on
	RealmID   string     `json:"realm_id,omitempty"`
	Status    string     `json:"status"`
	EnabledAt *time.Time `json:"enabled_at,omitempty"`
	// OtherBasesOn counts the other bases of the workspace with the API on
	OtherBasesOn int `json:"other_bases_on"`
}

// AppGrantsStatus says whether the login service has the grants (access rules) of every table
type AppGrantsStatus struct {
	State         string     `json:"state"` // in_step or pending
	Tables        int        `json:"tables"`
	PendingTables []TableRef `json:"pending_tables"`
	Unsupported   []TableRef `json:"unsupported_tables,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
}

// TableRef names a table
type TableRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// ChecklistItem is one step of the Overview setup checklist. Key is one of api_on, keys_made, rules_set,
// grants_in_step, login_settings_saved.
type ChecklistItem struct {
	Key     string `json:"key"`
	Done    bool   `json:"done"`
	Pending bool   `json:"pending,omitempty"`
	Detail  string `json:"detail"`
}

// AppAuthWarning is a "Check before going live" line. Kind is grants_pending or table_name_unsupported.
type AppAuthWarning struct {
	Kind    string `json:"kind"`
	TableID string `json:"table_id,omitempty"`
	Message string `json:"message"`
}
