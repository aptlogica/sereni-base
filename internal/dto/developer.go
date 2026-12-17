// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package dto

import "time"

// Developer section, screens 2 to 9. Screen 1 (Overview) is in app_auth.go.

// ---- Screen 2: API keys ----

// APIKey is a key of a base. Value is set only for public keys, which are not secret.
type APIKey struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"` // public or secret
	Prefix      string    `json:"prefix"`
	Value       string    `json:"value,omitempty"`
	SchemaWrite bool      `json:"schema_write"`
	UsersManage bool      `json:"users_manage"`
	Status      string    `json:"status"` // active, revoked or expired
	CreatedAt   time.Time `json:"created_at"`
	CreatedBy   string    `json:"created_by,omitempty"`
	// CreatedByName is the creator's current name, looked up for every answer; empty when the account is gone
	CreatedByName string     `json:"created_by_name,omitempty"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	UsageCount    int64      `json:"usage_count"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
}

// CreateAPIKeyRequest creates a key. ExpiresInDays is 30, 90, 365 or 0 (never).
type CreateAPIKeyRequest struct {
	Name          string `json:"name" binding:"required"`
	Kind          string `json:"kind" binding:"required"`
	ExpiresInDays int    `json:"expires_in_days"`
	SchemaWrite   bool   `json:"schema_write"`
	UsersManage   bool   `json:"users_manage"`
}

// CreatedAPIKey carries the full key once
type CreatedAPIKey struct {
	Key    APIKey `json:"key"`
	Secret string `json:"secret"`
}

// ResolvedKey is a valid key found by its value
type ResolvedKey struct {
	KeyID       string
	BaseID      string
	Kind        string
	SchemaWrite bool
	UsersManage bool
}

// ---- Screen 3 and 3b: Login settings and user profile ----

// LoginSettings are the settings of screen 3: Workspace applies to every base, Base to this one
type LoginSettings struct {
	Workspace WorkspaceLoginSettings `json:"workspace"`
	Base      BaseLoginSettings      `json:"base"`
}

// WorkspaceLoginSettings are shared by every base of the workspace (sereni-auth realm plus SereniBase)
type WorkspaceLoginSettings struct {
	SignupEnabled            bool            `json:"signup_enabled"`
	RequireEmailVerification bool            `json:"require_email_verification"`
	SenderName               string          `json:"sender_name"`
	VerifyInvitedUsers       bool            `json:"verify_invited_users"` // setting a password from the invite verifies the email
	InviteLinkDays           int             `json:"invite_link_days"`
	VerifyLinkDays           int             `json:"verify_link_days"`
	ResetLinkHours           int             `json:"reset_link_hours"`
	MinPasswordLength        int             `json:"min_password_length"`
	RequireLetterAndDigit    bool            `json:"require_letter_and_digit"`
	LockoutFailures          int             `json:"lockout_failures"` // 0 = off
	SessionDays              int             `json:"session_days"`
	MaxDevices               int             `json:"max_devices"` // 0 = no limit
	AccessTokenMinutes       int             `json:"access_token_minutes"`
	Templates                []EmailTemplate `json:"templates"`
	UserProfile              UserProfile     `json:"user_profile"`
}

// EmailTemplate is one of the emails sent to app users. Custom is false while the built-in text is used.
type EmailTemplate struct {
	Kind     string `json:"kind"` // verify_email, reset_password, welcome, invite
	Subject  string `json:"subject"`
	BodyHTML string `json:"body_html"`
	Custom   bool   `json:"custom"`
}

// UserProfile is what app users fill in: required standard fields and custom attributes
type UserProfile struct {
	FirstNameRequired bool            `json:"first_name_required"`
	LastNameRequired  bool            `json:"last_name_required"`
	Attributes        []UserAttribute `json:"attributes"`
}

// UserAttribute is a custom attribute of the user profile. Signup false: only admins fill it.
type UserAttribute struct {
	Name      string   `json:"name"`
	Required  bool     `json:"required"`
	Signup    bool     `json:"signup"`
	MaxLength int      `json:"max_length,omitempty"`
	MaxValues int      `json:"max_values,omitempty"`
	Pattern   string   `json:"pattern,omitempty"`
	Options   []string `json:"options,omitempty"`
}

// BaseLoginSettings apply to this base only (SereniBase)
type BaseLoginSettings struct {
	RedirectURLs         []string `json:"redirect_urls"`
	AllowedOrigins       []string `json:"allowed_origins"`
	DefaultRoles         []string `json:"default_roles"`
	AnonymousForSignedIn bool     `json:"anonymous_for_signed_in"`
}

// UpdateWorkspaceLoginSettings changes the fields sent. UserProfile, when sent, replaces the whole profile.
type UpdateWorkspaceLoginSettings struct {
	SignupEnabled            *bool                 `json:"signup_enabled"`
	RequireEmailVerification *bool                 `json:"require_email_verification"`
	SenderName               *string               `json:"sender_name"`
	VerifyInvitedUsers       *bool                 `json:"verify_invited_users"`
	InviteLinkDays           *int                  `json:"invite_link_days"` // 1 to 30
	VerifyLinkDays           *int                  `json:"verify_link_days"` // 1 to 30
	ResetLinkHours           *int                  `json:"reset_link_hours"` // 1 to 72
	MinPasswordLength        *int                  `json:"min_password_length"`
	RequireLetterAndDigit    *bool                 `json:"require_letter_and_digit"`
	LockoutFailures          *int                  `json:"lockout_failures"`
	SessionDays              *int                  `json:"session_days"`
	MaxDevices               *int                  `json:"max_devices"`
	AccessTokenMinutes       *int                  `json:"access_token_minutes"`
	Templates                []EmailTemplateUpdate `json:"templates"`
	UserProfile              *UserProfile          `json:"user_profile"`
}

// EmailTemplateUpdate sets a template; Reset goes back to the built-in text
type EmailTemplateUpdate struct {
	Kind     string `json:"kind"`
	Subject  string `json:"subject"`
	BodyHTML string `json:"body_html"`
	Reset    bool   `json:"reset"`
}

// UpdateBaseLoginSettings changes the fields sent
type UpdateBaseLoginSettings struct {
	RedirectURLs         []string `json:"redirect_urls"`
	AllowedOrigins       []string `json:"allowed_origins"`
	DefaultRoles         []string `json:"default_roles"`
	AnonymousForSignedIn *bool    `json:"anonymous_for_signed_in"`
}

// ---- Screen 4 and 4b: Roles and rules ----

// AppRole is a role of the base. Builtin: anonymous and authenticated.
type AppRole struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Builtin     bool   `json:"builtin"`
	Default     bool   `json:"default"`
	Rules       int    `json:"rules"` // grants the role holds
}

// CreateAppRoleRequest creates a custom role
type CreateAppRoleRequest struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
}

// UpdateAppRoleRequest renames a role and/or changes its description
type UpdateAppRoleRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

// RuleTarget is a table or a storage folder that rules apply to
type RuleTarget struct {
	ID        string `json:"id"` // table ID, or the folder name
	Title     string `json:"title"`
	Supported bool   `json:"supported"` // false: its DB name cannot carry grants
	Pending   bool   `json:"pending"`   // its grants are not in the login service yet
}

// RuleCell is what a role may do with one table or folder: none, own or all
type RuleCell struct {
	Read  string `json:"read"`
	Write string `json:"write"`
}

// AppRules is the Roles & rules grid: per role, per table or folder (ID → cell)
type AppRules struct {
	Roles   []AppRole                      `json:"roles"`
	Tables  []RuleTarget                   `json:"tables"`
	Folders []RuleTarget                   `json:"folders"`
	Cells   map[string]map[string]RuleCell `json:"cells"`  // role → table ID → cell
	Folder  map[string]map[string]RuleCell `json:"folder"` // role → folder → cell
	Base    BaseLoginSettings              `json:"settings"`
}

// RuleChange sets one cell. Kind is table or folder; Read and Write are none, own or all, empty keeps it.
type RuleChange struct {
	Role   string `json:"role"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Read   string `json:"read"`
	Write  string `json:"write"`
}

// UpdateAppRulesRequest applies cell changes at once
type UpdateAppRulesRequest struct {
	Changes []RuleChange `json:"changes"`
}

// ---- Screen 5: App users ----

// AppUser is an app user as the screens show it. Status: active, unverified, pending (invited or awaiting verification) or blocked.
type AppUser struct {
	ID            string              `json:"id"`
	Email         string              `json:"email"`
	FirstName     string              `json:"first_name,omitempty"`
	LastName      string              `json:"last_name,omitempty"`
	Status        string              `json:"status"`
	PendingReason string              `json:"pending_reason,omitempty"` // invite or signup, when pending and known
	EmailVerified bool                `json:"email_verified"`
	Attributes    map[string][]string `json:"attributes,omitempty"`
	CreatedAt     *time.Time          `json:"created_at,omitempty"`
	// Roles on the base asked for (base_id), when one was
	Roles []string `json:"roles,omitempty"`
}

// AppUserPage is one page of app users
type AppUserPage struct {
	Items    []AppUser `json:"items"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
	HasMore  bool      `json:"has_more"`
}

// AppUserDetail is a user with roles on one base and their sessions
type AppUserDetail struct {
	AppUser
	Sessions []AppUserSession `json:"sessions"`
	// LastEmail is the newest email sent to the user, while it is remembered (sent: 7 days, failed: 30 days)
	LastEmail *AppUserEmail `json:"last_email,omitempty"`
}

// AppUserEmail says what became of an email
type AppUserEmail struct {
	Kind   string    `json:"kind"`   // verify_email, reset_password, welcome or invite
	Status string    `json:"status"` // queued, sent or failed
	At     time.Time `json:"at"`     // when it was sent or failed, or queued
}

// AppUserSession is a device signed in
type AppUserSession struct {
	ID           string     `json:"id"`
	IPAddress    string     `json:"ip_address,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	LastAccessAt *time.Time `json:"last_access_at,omitempty"`
	ThisBase     bool       `json:"this_base"`
}

// CreateAppUserRequest adds a user (password) or invites one (invite email). Roles are for BaseID.
type CreateAppUserRequest struct {
	Email      string              `json:"email" binding:"required"`
	FirstName  string              `json:"first_name"`
	LastName   string              `json:"last_name"`
	Attributes map[string][]string `json:"attributes"`
	Password   string              `json:"password"`
	Invite     bool                `json:"invite"`
	BaseID     string              `json:"base_id"`
	Roles      []string            `json:"roles"`
}

// UpdateAppUserRequest changes the fields sent
type UpdateAppUserRequest struct {
	Email      *string             `json:"email"`
	FirstName  *string             `json:"first_name"`
	LastName   *string             `json:"last_name"`
	Attributes map[string][]string `json:"attributes"`
}

// AppUserRolesRequest sets a user's roles on a base (the full list)
type AppUserRolesRequest struct {
	Roles []string `json:"roles"`
}

// ---- Screen 6: Test as user ----

// AccessTestRequest asks what a user (or Anonymous) gets on a table
type AccessTestRequest struct {
	UserID  string `json:"user_id"` // empty or "anonymous" for Anonymous
	TableID string `json:"table_id" binding:"required"`
	Action  string `json:"action" binding:"required"` // read or write
}

// AccessRule names a rule the way screens show it: role, table, action and scope; never the grant name
type AccessRule struct {
	Role   string `json:"role,omitempty"`
	Table  string `json:"table"`
	Action string `json:"action"`
	Scope  string `json:"scope"` // all or own
}

// AccessTestResult is the decision and why
type AccessTestResult struct {
	Allowed      bool             `json:"allowed"`
	Subject      string           `json:"subject"`
	Table        string           `json:"table"`
	Action       string           `json:"action"`
	DecidedBy    *AccessRule      `json:"decided_by,omitempty"`
	ViaAnonymous bool             `json:"via_anonymous"`
	WouldAllow   []AccessRule     `json:"would_allow"`
	Reason       string           `json:"reason,omitempty"`
	Sample       []map[string]any `json:"sample,omitempty"`
	SampleNote   string           `json:"sample_note,omitempty"`
}

// ---- Screen 8: Storage API ----

// StorageSettings is the Storage API of a base
type StorageSettings struct {
	Enabled       bool            `json:"enabled"`
	AllowUpload   bool            `json:"allow_upload"`
	AllowDownload bool            `json:"allow_download"`
	AllowDelete   bool            `json:"allow_delete"`
	MaxFileMB     int             `json:"max_file_mb"`
	AllowedTypes  []string        `json:"allowed_types"`
	Folders       []StorageFolder `json:"folders"`
}

// StorageFolder is a folder with its own rules
type StorageFolder struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	FileCount int64     `json:"file_count"`
	Pending   bool      `json:"pending"`
}

// UpdateStorageRequest changes the fields sent
type UpdateStorageRequest struct {
	Enabled       *bool    `json:"enabled"`
	AllowUpload   *bool    `json:"allow_upload"`
	AllowDownload *bool    `json:"allow_download"`
	AllowDelete   *bool    `json:"allow_delete"`
	MaxFileMB     *int     `json:"max_file_mb"`
	AllowedTypes  []string `json:"allowed_types"`
}

// CreateFolderRequest adds a folder
type CreateFolderRequest struct {
	Name string `json:"name" binding:"required"`
}
