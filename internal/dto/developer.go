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
	VerifyAddedUsers         bool            `json:"verify_added_users"`   // a user added with a password has a verified email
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
	// AppAccess is who may use each app: every_app, with_role or chosen
	AppAccess string `json:"app_access"`
	// AccessJob is the last "give current users access" run, while one is known
	AccessJob *AppAccessJob `json:"access_job,omitempty"`
	// Settings moved from each base: they apply to every base once saved here (SharedSaved). Until then each
	// base keeps its own, and these are what saving would set: the origins of every base (none, so every
	// origin, if a base that is on has none), the default roles every base has, and Anonymous for signed-in
	// users only if every base has it.
	AllowedOrigins       []string `json:"allowed_origins"`
	DefaultRoles         []string `json:"default_roles"`
	AnonymousForSignedIn bool     `json:"anonymous_for_signed_in"`
	SharedSaved          bool     `json:"shared_saved"`
}

// AppAccessJob gives every current user access to every app, then switches App access to Target. It can be
// started again safely: users who have access already are skipped.
type AppAccessJob struct {
	State  string     `json:"state"`  // running, done or failed
	Target string     `json:"target"` // the App access value set when it is done
	Users  int        `json:"users"`  // users handled so far
	Error  string     `json:"error,omitempty"`
	At     *time.Time `json:"at,omitempty"` // when it last changed
}

// AppAccessImpact says who would lose access to each app with a stricter App access value
type AppAccessImpact struct {
	Value    string              `json:"value"`
	Apps     []AppAccessAppCount `json:"apps"`
	Users    int                 `json:"users"`     // users of the workspace looked at
	Partial  bool                `json:"partial"`   // more users than are counted; the numbers are at least these
	LoseAll  int                 `json:"lose_all"`  // users who would lose access to every app
	LoseSome int                 `json:"lose_some"` // users who would lose access to at least one app
}

// AppAccessAppCount is one app (base) and how many users would lose access to it
type AppAccessAppCount struct {
	BaseID string `json:"base_id"`
	Title  string `json:"title"`
	Lose   int    `json:"lose"`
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
	VerifyAddedUsers         *bool                 `json:"verify_added_users"`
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
	// AppAccess changes who may use each app. A stricter value with GiveCurrentUsersAccess first gives every
	// current user access to every app (a background job), then switches; without it, it switches at once.
	AppAccess              *string `json:"app_access"`
	GiveCurrentUsersAccess bool    `json:"give_current_users_access"`
	// Settings moved from each base. Sending any of them saves all three for the workspace (the ones left out
	// keep the values shown), and from then on they apply to every base.
	AllowedOrigins       *[]string `json:"allowed_origins"`
	DefaultRoles         *[]string `json:"default_roles"`
	AnonymousForSignedIn *bool     `json:"anonymous_for_signed_in"`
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
	// ManageUsers: its users may manage the base's app users through the base API
	ManageUsers bool `json:"manage_users"`
	// ManageBase: its users may create, change and delete the base's tables and fields through the base API
	ManageBase bool `json:"manage_base"`
}

// CreateAppRoleRequest creates a custom role
type CreateAppRoleRequest struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
}

// UpdateAppRoleRequest renames a role, changes its description and/or lets its users manage app users or the
// base's tables. The name and description are the workspace's; the Manage fields are for one base, so only the
// base's route takes them.
type UpdateAppRoleRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	ManageUsers *bool   `json:"manage_users"`
	ManageBase  *bool   `json:"manage_base"`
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

// AppUser is an app user as the screens show it. Status: active, pending (invited or awaiting
// verification) or blocked; whether the email is confirmed is EmailVerified.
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
	// HasAccess: the user was given access to the base asked for (App access); only with base_id
	HasAccess *bool `json:"has_access,omitempty"`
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
	// Apps lists every app of the workspace that is on, and whether the user was given access to it
	Apps []AppUserApp `json:"apps"`
	// AppAccess is the workspace's setting, so a screen can tell whether access matters (every_app: it doesn't)
	AppAccess string `json:"app_access"`
}

// AppUserApp is one app (base) of the workspace, the user's access to it and the roles they hold there
type AppUserApp struct {
	BaseID string   `json:"base_id"`
	Title  string   `json:"title"`
	Access bool     `json:"access"`
	Roles  []string `json:"roles"`
}

// AppUserBaseSummary is what a user can do in one app (base), from the rules of the roles they hold there
type AppUserBaseSummary struct {
	BaseID string   `json:"base_id"`
	Title  string   `json:"title"`
	Access bool     `json:"access"` // App access lets them use the app
	Roles  []string `json:"roles"`  // their custom roles there
	// Tables they may read and write, and read only. Own: some of it is their own rows only.
	ReadWrite int  `json:"read_write"`
	ReadOnly  int  `json:"read_only"`
	Own       bool `json:"own"`
}

// WorkspaceUserRolesRequest sets a user's roles (the full list) in every app, or in the apps listed
type WorkspaceUserRolesRequest struct {
	Roles   []string `json:"roles"`
	BaseIDs []string `json:"base_ids"` // empty: every app of the workspace
}

// AppUserAppsRequest sets the apps a user has access to (the full list of base IDs)
type AppUserAppsRequest struct {
	BaseIDs []string `json:"base_ids"`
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

// CreateAppUserRequest adds a user (password) or invites one (invite email). With BaseID, roles are for that
// base and the user gets access to it. Without it, roles are given in every app and access to the apps in BaseIDs.
type CreateAppUserRequest struct {
	Email      string              `json:"email" binding:"required"`
	FirstName  string              `json:"first_name"`
	LastName   string              `json:"last_name"`
	Attributes map[string][]string `json:"attributes"`
	Password   string              `json:"password"`
	Invite     bool                `json:"invite"`
	BaseID     string              `json:"base_id"`
	BaseIDs    []string            `json:"base_ids"`
	Roles      []string            `json:"roles"`
	// LinkBaseID is the base whose app the emailed link opens; empty: the first of the user's apps with an address
	LinkBaseID string `json:"link_base_id"`
}

// CreateAppUsersRequest adds or invites several app users, all with the same roles, apps, attributes and password
type CreateAppUsersRequest struct {
	Emails     []string            `json:"emails" binding:"required"` // 1 to 50; repeated ones count once
	Attributes map[string][]string `json:"attributes"`
	Password   string              `json:"password"`
	Invite     bool                `json:"invite"`
	BaseID     string              `json:"base_id"`
	BaseIDs    []string            `json:"base_ids"`
	Roles      []string            `json:"roles"`
	LinkBaseID string              `json:"link_base_id"`
}

// What became of an email in CreateAppUsersResult
const (
	AppUserAdded     = "added"
	AppUserExists    = "exists"
	AppUserAddFailed = "failed"
)

// CreateAppUserResult is what became of one email
type CreateAppUserResult struct {
	Email       string `json:"email"`
	Status      string `json:"status"` // added, exists or failed
	ID          string `json:"id,omitempty"`
	Code        string `json:"code,omitempty"` // why it was not added, e.g. user_exists, invalid_email or not_tried
	Message     string `json:"message,omitempty"`
	EmailFailed bool   `json:"email_failed,omitempty"` // added, but the invite or welcome email could not be queued
}

// CreateAppUsersResult has a result per email, in the order sent
type CreateAppUsersResult struct {
	Added   int                   `json:"added"`
	Results []CreateAppUserResult `json:"results"`
}

// EmailLinkApp is an app whose page the emails to an app user can open
type EmailLinkApp struct {
	BaseID string `json:"base_id"`
	Title  string `json:"title"`
	URL    string `json:"url"`    // its first redirect address
	Access bool   `json:"access"` // the user may use the app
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

// ---- Workspace Developer ----

// WorkspaceAppAuth is the workspace Developer: app login of the workspace and each base
type WorkspaceAppAuth struct {
	WorkspaceID    string          `json:"workspace_id"`
	WorkspaceTitle string          `json:"workspace_title"`
	Configured     bool            `json:"configured"` // the server has a login service
	State          string          `json:"state"`      // the workspace's app login: on, off, enabling or failed
	RealmID        string          `json:"realm_id,omitempty"`
	LastError      string          `json:"last_error,omitempty"`
	Bases          []WorkspaceBase `json:"bases"`
}

// WorkspaceAppState is the part of the workspace Developer its maintainers may read too: it decides whether bases
// show their Developer
type WorkspaceAppState struct {
	Configured bool   `json:"configured"` // the server has a login service
	State      string `json:"state"`      // on, off, enabling or failed
}

// WorkspaceBase is a base of the workspace: its API and its app login
type WorkspaceBase struct {
	BaseID   string `json:"base_id"`
	Title    string `json:"title"`
	APIOn    bool   `json:"api_on"`
	AppLogin string `json:"app_login"` // on, off, enabling or failed
}

// WorkspaceRole is a role of the workspace's app users. Missing lists the apps that don't have it yet; Sync
// adds it there, without rules.
type WorkspaceRole struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Default     bool       `json:"default"`
	Missing     []RoleBase `json:"missing"`
}

// RoleBase names a base
type RoleBase struct {
	BaseID string `json:"base_id"`
	Title  string `json:"title"`
}

// WorkspaceRoles is the workspace's list of roles, and the apps that hold a copy
type WorkspaceRoles struct {
	Roles []WorkspaceRole `json:"roles"`
	Apps  []RoleBase      `json:"apps"`
	// Unreachable: apps whose roles could not be read just now
	Unreachable []RoleBase `json:"unreachable"`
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
	Allowed      bool        `json:"allowed"`
	Subject      string      `json:"subject"`
	Table        string      `json:"table"`
	Action       string      `json:"action"`
	DecidedBy    *AccessRule `json:"decided_by,omitempty"`
	ViaAnonymous bool        `json:"via_anonymous"`
	// NoAppAccess: refused because the user has no access to the app (App access), whatever the rules say
	NoAppAccess bool             `json:"no_app_access,omitempty"`
	WouldAllow  []AccessRule     `json:"would_allow"`
	// AllowedRoles are the roles of the base that hold one of these rules: giving the user one of them is enough
	AllowedRoles []string         `json:"allowed_roles,omitempty"`
	Reason      string           `json:"reason,omitempty"`
	Sample      []map[string]any `json:"sample,omitempty"`
	SampleNote  string           `json:"sample_note,omitempty"`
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
	// Public: anyone can load the folder's files, without a key
	Public bool `json:"public"`
}

// UpdateFolderRequest makes a folder public or private
type UpdateFolderRequest struct {
	Public *bool `json:"public" binding:"required"`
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

// ---- People in records ----

// Person is who created or changed a record, or a user in a user field
type Person struct {
	// Ref is how records store the person: a SereniBase user's ID, app_user:<id> or api_key:<id>
	Ref    string `json:"ref"`
	ID     string `json:"id"`
	Type   string `json:"type"` // serenibase_user, app_user or api_key
	Name   string `json:"name"`
	Email  string `json:"email,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// PeoplePage is a page of the app users who can be picked. It can be short while HasMore is true.
type PeoplePage struct {
	Items   []Person `json:"items"`
	HasMore bool     `json:"has_more"`
}

// LookupPeopleRequest names the stored references to look up
type LookupPeopleRequest struct {
	Refs []string `json:"refs" binding:"required,max=500"`
}

// RecordOwner is the app user who owns a record; null when nobody does
type RecordOwner struct {
	Owner *Person `json:"owner"`
}

// AssignOwnerRequest makes an app user the owner of records, or takes the owner away with a null user_id
type AssignOwnerRequest struct {
	TableID string   `json:"table_id" binding:"required"`
	RowKeys []string `json:"row_keys" binding:"required,min=1,max=1000"`
	UserID  *string  `json:"user_id"`
}
