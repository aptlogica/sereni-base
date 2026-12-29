// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package appauth

import (
	"context"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
)

// Developer is every Developer screen's backend: Overview (Service) and screens 2 to 9
type Developer interface {
	Service

	// The base API itself: keys, rules and sign-in of every request
	platform.AccessService
	// EnsureLogin sets up app login for a base whose API is on; EnsureLogins does so for all of them
	EnsureLogin(ctx context.Context, schemaName, baseID, userID string) error
	EnsureLogins(ctx context.Context, schemaName string)
	// CanTurnOn refuses turning a base's API on while its workspace's app login is off
	CanTurnOn(ctx context.Context, schemaName, baseID string) error
	// Deleted workspaces and bases: their realms and applications are deleted in sereni-auth. RunCleanup runs
	// at start, on KickCleanup and every few minutes; CleanupDeleted is one pass.
	RunCleanup(ctx context.Context, schemaName string)
	KickCleanup()
	CleanupDeleted(ctx context.Context, schemaName string) error
	// ResumeAccessJobs starts again the "give current users access" jobs a restart stopped
	ResumeAccessJobs(ctx context.Context, schemaName string)

	// Screen 2: API keys
	ListKeys(ctx context.Context, schemaName, baseID string) ([]dto.APIKey, error)
	CreateKey(ctx context.Context, schemaName, baseID, userID string, req dto.CreateAPIKeyRequest) (dto.CreatedAPIKey, error)
	RevokeKey(ctx context.Context, schemaName, baseID, keyID, userID string) (dto.APIKey, error)
	ResolveKey(ctx context.Context, schemaName, key string) (dto.ResolvedKey, bool, error)

	// Screens 3 and 3b: Login settings and user profile
	GetLoginSettings(ctx context.Context, schemaName, baseID string) (dto.LoginSettings, error)
	UpdateWorkspaceLoginSettings(ctx context.Context, schemaName, workspaceID string, req dto.UpdateWorkspaceLoginSettings) (dto.WorkspaceLoginSettings, error)
	UpdateBaseLoginSettings(ctx context.Context, schemaName, baseID string, req dto.UpdateBaseLoginSettings) (dto.BaseLoginSettings, error)

	// Screens 4, 4b and 9: roles and rules
	GetRules(ctx context.Context, schemaName, baseID string) (dto.AppRules, error)
	UpdateRules(ctx context.Context, schemaName, baseID string, req dto.UpdateAppRulesRequest) (dto.AppRules, error)
	CreateRole(ctx context.Context, schemaName, baseID string, req dto.CreateAppRoleRequest) (dto.AppRules, error)
	UpdateRole(ctx context.Context, schemaName, baseID, name string, req dto.UpdateAppRoleRequest) (dto.AppRules, error)
	DeleteRole(ctx context.Context, schemaName, baseID, name string) (dto.AppRules, error)

	// Screen 5: app users
	ListUsers(ctx context.Context, schemaName, workspaceID, baseID, search, status string, page, pageSize int) (dto.AppUserPage, error)
	GetUser(ctx context.Context, schemaName, workspaceID, baseID, userID string) (dto.AppUserDetail, error)
	CreateUser(ctx context.Context, schemaName, workspaceID string, req dto.CreateAppUserRequest) (dto.AppUserDetail, error)
	// CreateUsers adds or invites up to 50 users with the same roles and apps, with a result per email
	CreateUsers(ctx context.Context, schemaName, workspaceID string, req dto.CreateAppUsersRequest) (dto.CreateAppUsersResult, error)
	UpdateUser(ctx context.Context, schemaName, workspaceID, baseID, userID string, req dto.UpdateAppUserRequest) (dto.AppUserDetail, error)
	DeleteUser(ctx context.Context, schemaName, workspaceID, userID string) error
	// UserAction runs an action on a user. An email's link opens the app of linkBaseID, or of baseID; with neither, the
	// first of EmailLinks.
	UserAction(ctx context.Context, schemaName, workspaceID, baseID, userID, action, linkBaseID string) (dto.AppUserDetail, error)
	// EmailLinks lists the apps an email to the user can open, those they have access to first
	EmailLinks(ctx context.Context, schemaName, workspaceID, baseID, userID string) ([]dto.EmailLinkApp, error)
	SetUserRoles(ctx context.Context, schemaName, workspaceID, baseID, userID string, roles []string) (dto.AppUserDetail, error)
	// App access: a user's apps, and who a stricter setting would lock out
	SetUserApps(ctx context.Context, schemaName, workspaceID, userID string, baseIDs []string) (dto.AppUserDetail, error)
	AppAccessImpact(ctx context.Context, schemaName, workspaceID, value string) (dto.AppAccessImpact, error)

	// Workspace Developer: status, Login settings, one list of roles, and users across apps
	WorkspaceState(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceAppState, error)
	WorkspaceStatus(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceAppAuth, error)
	// EnableWorkspace makes the workspace's realm, without applications; DisableWorkspace turns it off
	EnableWorkspace(ctx context.Context, schemaName, workspaceID, userID string) (dto.WorkspaceAppAuth, error)
	DisableWorkspace(ctx context.Context, schemaName, workspaceID, userID string) (dto.WorkspaceAppAuth, error)
	GetWorkspaceLoginSettings(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceLoginSettings, error)
	ListWorkspaceRoles(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceRoles, error)
	CreateWorkspaceRole(ctx context.Context, schemaName, workspaceID string, req dto.CreateAppRoleRequest) (dto.WorkspaceRoles, error)
	UpdateWorkspaceRole(ctx context.Context, schemaName, workspaceID, name string, req dto.UpdateAppRoleRequest) (dto.WorkspaceRoles, error)
	DeleteWorkspaceRole(ctx context.Context, schemaName, workspaceID, name string) (dto.WorkspaceRoles, error)
	SyncWorkspaceRoles(ctx context.Context, schemaName, workspaceID string) (dto.WorkspaceRoles, error)
	SetWorkspaceUserRoles(ctx context.Context, schemaName, workspaceID, userID string, req dto.WorkspaceUserRolesRequest) (dto.AppUserDetail, error)
	UserSummary(ctx context.Context, schemaName, workspaceID, userID string) ([]dto.AppUserBaseSummary, error)

	// People in records: names for the dashboard, and the app users who can be picked
	LookupPeople(ctx context.Context, schemaName, baseID string, refs []string) ([]dto.Person, error)
	UnknownAppUsers(ctx context.Context, schemaName, baseID string, ids []string) ([]string, error)
	SearchPeople(ctx context.Context, schemaName, baseID, search string, page int) (dto.PeoplePage, error)

	// Screen 6: test as user
	TestAccess(ctx context.Context, schemaName, baseID string, req dto.AccessTestRequest) (dto.AccessTestResult, error)

	// Screen 8: Storage API
	GetStorage(ctx context.Context, schemaName, baseID string) (dto.StorageSettings, error)
	UpdateStorage(ctx context.Context, schemaName, baseID string, req dto.UpdateStorageRequest) (dto.StorageSettings, error)
	CreateFolder(ctx context.Context, schemaName, baseID, userID string, req dto.CreateFolderRequest) (dto.StorageSettings, error)
	UpdateFolder(ctx context.Context, schemaName, baseID, name string, req dto.UpdateFolderRequest) (dto.StorageSettings, error)
	DeleteFolder(ctx context.Context, schemaName, baseID, name string, force bool) (dto.StorageSettings, error)
}

// NewDeveloper returns the Developer backend. mailer may be nil: invites and password resets are then refused.
func NewDeveloper(db DB, auth AuthClient, baseAPI interfaces.BaseAPIService, mailer Mailer) Developer {
	return &service{db: db, auth: auth, baseAPI: baseAPI, mailer: mailer, cleanup: newCleanupState()}
}
