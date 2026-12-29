// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package app_errors

import (
	"errors"
	"fmt"

	dbModels "github.com/aptlogica/go-postgres-rest/pkg/models"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
)

// var (
// 	KeycloakAdminLoginFailed   = errors.New("keycloak admin login failed")
// 	KeycloakRegisterFailed     = errors.New("keycloak register failed")
// 	KeycloakLoginFailed        = errors.New("keycloak login failed")
// 	KeycloakRefreshTokenFailed = errors.New("keycloak refresh token failed")
// )

var (
	FileNotFound           = errors.New("file not found")
	FileAlreadyExists      = errors.New("file already exists")
	FileReadFailed         = errors.New("file read failed")
	FileWriteFailed        = errors.New("file write failed")
	FileDeleteFailed       = errors.New("file delete failed")
	FilePermissionDenied   = errors.New("file permission denied")
	FileInvalidPath        = errors.New("file invalid path")
	FolderNotFound         = errors.New("folder not found")
	FolderAlreadyExists    = errors.New("folder already exists")
	FolderCreateFailed     = errors.New("folder create failed")
	FolderDeleteFailed     = errors.New("folder delete failed")
	FolderPermissionDenied = errors.New("folder permission denied")
	FolderInvalidPath      = errors.New("folder invalid path")

	// New errors for refactoring
	ErrInvalidDateOfBirth         = errors.New("invalid date of birth format")
	ErrRoleCreation               = errors.New("failed to create role")
	ErrRoleNotFound               = errors.New("role not found")
	ErrUserDisableFailed          = errors.New("failed to disable user")
	ErrInvalidWorkspaceMemberData = errors.New("invalid workspace member data")
	ErrUserContextNotFound        = errors.New("user context not found")
)

// var (
// 	StorageUploadFailed     = errors.New("storage upload failed")
// 	StorageDownloadFailed   = errors.New("storage download failed")
// 	StorageDeleteFailed     = errors.New("storage delete failed")
// 	FileNotReceived         = errors.New("no file is received")
// 	StorageExistsFailed     = errors.New("storage exists check failed")
// 	StorageInvalidPath      = errors.New("storage invalid path")
// 	StoragePermissionDenied = errors.New("storage permission denied")
// 	StorageFileOpenFailed   = errors.New("storage file open failed")
// )

var (
	DatabaseError            = errors.New("database error")
	ErrInternal              = errors.New("internal error")
	ErrMapToStruct           = errors.New("failed to map to struct")
	ErrStructToStruct        = errors.New("failed to struct to struct")
	ErrHashed                = errors.New("failed to hash value")
	InvalidCredentials       = errors.New("invalid credentials")
	InvalidPayload           = errors.New("invalid payload")
	InvalidDriver            = errors.New("invalid driver")
	InvalidOldPassword       = errors.New("invalid old password")
	ErrRecordNotFound        = errors.New("record not found")
	ErrJSONMarshal           = errors.New("failed to marshal JSON")
	ErrHTTPRequestCreation   = errors.New("failed to create HTTP request")
	ErrHTTPDoRequest         = errors.New("failed to execute HTTP request")
	ErrServiceNotInitialized = errors.New("service not initialized")
	UserNotActive            = errors.New("user is not active")
	UserNotPending           = errors.New("user has no open invitation")
	EmailNotQueued           = errors.New("email could not be queued")
)

// LogDatabaseError logs the original database error and returns the generic DatabaseError sentinel
// so callers can keep returning the standardized error while still capturing the root cause.
// Use this whenever wrapping a DB failure as DatabaseError.
func LogDatabaseError(err error, msg string) error {
	if err == nil {
		return DatabaseError
	}
	lg := logger.Get()
	lg.Error().Stack().Err(err).Msg(msg)
	return DatabaseError
}

// user management
var (
	UserAlreadyExists            = errors.New("user already exists")
	UserNotFound                 = errors.New("user not found")
	EmailAlreadyVerified         = errors.New("email already verified")
	NewPasswordInvalid           = errors.New("new password is invalid")
	OwnerCannotBeDeactivated     = errors.New("owner cannot be deactivated")
	CoOwnerCannotBeDeactivated   = errors.New("co-owner cannot be deactivated")
	OwnerCannotBeRemoved         = errors.New("owner cannot be removed")
	CoOwnerCannotBeRemoved       = errors.New("co-owner cannot be removed")
	OnlyPendingUsersCanBeDeleted = errors.New("only users with pending status can be deleted")
	EmailVerificationPending     = errors.New("email verification is pending")
)

// role management
var (
	RoleAlreadyExists = errors.New("role already exists")
	RoleNotFound      = errors.New("role not found")
)

// tenant management
var (
	TenantAlreadyExists = errors.New("tenant already exists")
	TenantNotFound      = errors.New("tenant not found")
)

// auth management
var (
	InvalidOTP                       = errors.New("invalid OTP")
	AuthProviderLoginFailed          = errors.New("authentication provider login failed")
	AuthProviderRefreshTokenFailed   = errors.New("authentication provider refresh token failed")
	AuthProviderTokenInvalid         = errors.New("authentication provider token invalid")
	AuthProviderPingFailed           = errors.New("authentication provider ping failed")
	AuthProviderAuthHeaderRequired   = errors.New("authentication provider authorization header required")
	AuthProviderTokenDecodeFailed    = errors.New("authentication provider token decode failed")
	AuthProviderClaimsNotFound       = errors.New("authentication provider claims not found")
	AuthProviderUserIDNotFound       = errors.New("authentication provider user id not found")
	TokenUserIdNotFound              = errors.New("token user id not found")
	TokenAccessTokenSignFailed       = errors.New("failed to sign access token")
	TokenRefreshTokenSignFailed      = errors.New("failed to sign refresh token")
	TokenRefreshTokenInvalid         = errors.New("invalid refresh token")
	TokenRefreshTokenClaimsInvalid   = errors.New("invalid claims in refresh token")
	TokenInvalid                     = errors.New("invalid token")
	TokenClaimsInvalid               = errors.New("invalid claims in token")
	TokenAuthorizationHeaderRequired = errors.New("authorization header required for token")
	TokenClaimsNotFound              = errors.New("token claims not found")
	AuthProviderAdminLoginFailed     = errors.New("failed to login as admin to authentication provider")
	AuthProviderUserCreateFailed     = errors.New("failed to create user in authentication provider")
	AuthProviderSetPasswordFailed    = errors.New("failed to set user password in authentication provider")
	TokenExpired                     = errors.New("token has expired")
	AuthProviderTokenExpired         = errors.New("authentication provider token has expired")
	TokenUnauthorized                = errors.New("unauthorized token")
)

// workspace management
var (
	ErrWorkspaceInsertion     = errors.New("failed to insert workspace")
	WorkspaceMemberNotFound   = errors.New("workspace member not found")
	ErrUserAlreadyInWorkspace = errors.New("user already in workspace")
	WorkspaceNotFound         = errors.New("workspace not found")
)

// base API
var (
	BaseAPIPublicIDFailed = errors.New("could not generate a unique base API ID")
)

// app login (sereni-auth)
var (
	// AppAuthNotConfigured: SERENI_AUTH_SVC_URL or the service credential is empty
	AppAuthNotConfigured = errors.New("app login is not configured on this server")
	// AppAuthUnavailable: sereni-auth could not be reached, timed out or failed
	AppAuthUnavailable = errors.New("the login service is unavailable")
	// AppAuthEnableFailed: sereni-auth refused a step of turning the API on; the message says which
	AppAuthEnableFailed = errors.New("the API could not be turned on")
	// AppAuthNotOn: the action needs the base API and app login on
	AppAuthNotOn = errors.New("the API is not on for this base")
	// WorkspaceAppAuthOff: a base's API needs the workspace's app login on first (Developer › Workspace)
	WorkspaceAppAuthOff = errors.New("app login is off for this workspace")
	// WorkspaceAuthPublicIDFailed: no unused ws_ ID was found
	WorkspaceAuthPublicIDFailed = errors.New("could not generate a unique workspace login ID")
)

// RecordWriteError is a record of a multi-record write that could not be saved; Index is its position in the
// request. Nothing in the request is written when one record fails.
type RecordWriteError struct {
	Index int
	Err   error
}

func (e *RecordWriteError) Error() string { return fmt.Sprintf("record %d: %v", e.Index, e.Err) }

func (e *RecordWriteError) Unwrap() error { return e.Err }

// LinkWriteError is a link that could not be made or removed: the link field, and the row key of the linked record
type LinkWriteError struct {
	ColumnID string
	Target   string
	Err      error
}

func (e *LinkWriteError) Error() string { return fmt.Sprintf("link to %s: %v", e.Target, e.Err) }

func (e *LinkWriteError) Unwrap() error { return e.Err }

// ErrRecordChanged: the record was changed since the caller read it
var ErrRecordChanged = errors.New("record changed since it was read")

// base management
var (
	BaseNotFound = errors.New("base not found")
)

// asset management
var (
	VirusDetected              = errors.New("virus detected in uploaded file")
	StorageFileOpenFailed      = errors.New("failed to open file for storage")
	StorageUploadFailed        = errors.New("failed to upload file to storage")
	AssetNotFound              = errors.New("asset not found")
	InvalidFileFormat          = errors.New("invalid file format")
	FileTooLargeError          = errors.New("File is too large. Limit is 5MB.")
	MultipleFilesTooLargeError = errors.New("One or more files exceed the 5MB size limit.")
	TooManyFilesError          = errors.New("Too many files uploaded. Only 5 files are allowed.")
	MultipartFormNotFound      = errors.New("multipart form not found")
	InvalidImageDimensions     = errors.New("image dimensions must be max 800 x 400px")
)

// table management
var (
	UpdateNotAllowed               = errors.New("update not allowed")
	DeleteNotAllowed               = errors.New("delete not allowed")
	ViewNotFound                   = errors.New("view not found")
	ViewUploadFailed               = errors.New("failed to update view")
	ColumnNotFound                 = errors.New("column not found")
	ColumnUpdateFailed             = errors.New("failed to update column")
	TableNotFound                  = errors.New("table not found")
	InvalidUIDT                    = errors.New("invalid UI data type")
	InvalidColumnMetaForLinkType   = errors.New("invalid column meta for link type")
	RowNotFound                    = errors.New("row not found")
	InvalidColumnMetaForLookupType = errors.New("invalid column meta for lookup type")
	SplitNotPossible               = errors.New("split is not possible")
	SelfReferenceNotAllowed        = errors.New("self reference not allowed")
	LinkCycleDetected              = errors.New("link would create a cycle")
	InvalidLookupLinkColumn        = errors.New("invalid lookup link field")
	LinkTargetRowNotFound          = errors.New("linked record not found")
	InvalidLookupTargetColumn      = errors.New("lookup field not allowed")
	LinkColumnNotWritable          = errors.New("field is not directly writable")
	InvalidDisplayColumn           = errors.New("field can't be used as the display column")
	DisplayColumnInUse             = errors.New("field is used as a display column by a link")
	// ColumnTitleInvalid wraps the reason a column title can't be used (empty, or too long for its database name)
	ColumnTitleInvalid = errors.New("invalid column title")
)

// automations (triggers & webhooks)
var (
	// RowDeleteFailed wraps the database message of a failed row delete, e.g. from a trigger
	RowDeleteFailed          = errors.New("failed to delete record")
	AutomationNotFound       = errors.New("automation not found")
	InvalidTriggerQuery      = errors.New("invalid trigger query")
	InvalidFunctionQuery     = errors.New("invalid function query")
	TriggerFailed            = errors.New("failed to run trigger query")
	TriggerHasFunction       = errors.New("trigger query contains a function")
	InvalidTriggerEvent      = errors.New("invalid trigger timing or events")
	DuplicateAutomationTitle = errors.New("automation title already exists")
)

// primary key
var (
	PrimaryKeyRequired      = errors.New("at least one primary key column is required")
	PrimaryKeyColumnInvalid = errors.New("column cannot be part of the primary key")
	PrimaryKeyLocked        = errors.New("primary key is locked by link fields")
	PrimaryKeyDataInvalid   = errors.New("existing records do not satisfy the primary key")
	PrimaryKeyUpdateFailed  = errors.New("failed to update primary key")
	ColumnInPrimaryKey      = errors.New("column is part of the primary key")
)

// uuid fields
var (
	UUIDInvalid       = errors.New("not a valid UUID")
	RowIDInvalid      = errors.New("not a valid row id")
	UUIDReadOnly      = errors.New("this field is generated automatically")
	UUIDConfigInvalid = errors.New("invalid UUID generation settings")
)

// KeyViolation keeps a Postgres unique (23505) or not-null (23502) error from a write to a user table, so the
// table service can name the key fields; it matches DatabaseError like other failed writes
type KeyViolation struct {
	Postgres *dbModels.DBError
}

func (e *KeyViolation) Error() string { return e.Postgres.Error() }

func (e *KeyViolation) Unwrap() error { return DatabaseError }

// DatabaseOrKeyError logs a failed write; key violations are returned as *KeyViolation, others as DatabaseError
func DatabaseOrKeyError(err error, msg string) error {
	if dbErr, ok := DBError(err); ok && (dbErr.Code == "23505" || dbErr.Code == "23502") {
		logger.Get().Warn().Err(err).Msg(msg)
		return &KeyViolation{Postgres: dbErr}
	}
	return LogDatabaseError(err, msg)
}

// PrimaryKeyViolation carries the records that block a primary key change; it matches PrimaryKeyDataInvalid
type PrimaryKeyViolation struct {
	// Message states exactly what failed
	Message string
	Details interface{}
}

func (e *PrimaryKeyViolation) Error() string {
	if e.Message == "" {
		return PrimaryKeyDataInvalid.Error()
	}
	return e.Message
}

func (e *PrimaryKeyViolation) Unwrap() error { return PrimaryKeyDataInvalid }

// table constraints (unique keys)
var (
	ConstraintNotFound         = errors.New("constraint not found")
	ConstraintColumnNotFound   = errors.New("column not found in this table")
	ConstraintColumnNotAllowed = errors.New("column can't be part of a key")
	ConstraintRepeatedColumn   = errors.New("column repeated in key")
	ConstraintAlreadyExists    = errors.New("a key on these columns already exists")
	ConstraintDuplicateValues  = errors.New("records repeat values in these columns")
	ConstraintFailed           = errors.New("failed to apply constraint")
	ColumnUsedInConstraint     = errors.New("column is used by a key")
	UniqueKeyViolation         = errors.New("record repeats a unique key")
	UniqueKeyDefaultConflict   = errors.New("default value conflicts with a unique key")
	// check constraints
	CheckConditionInvalid    = errors.New("check condition not allowed")
	CheckCategoryUnknown     = errors.New("unknown check category")
	CheckExistingRows        = errors.New("existing records break the check condition")
	CheckConstraintViolation = errors.New("record breaks a check constraint")
	// limits of a base
	TableLimitReached  = errors.New("the base has too many tables")
	ColumnLimitReached = errors.New("the table has too many columns")
)

// DetailedError keeps a known error, for mapping to a response code, and a message for the user
type DetailedError struct {
	Err     error
	Message string
	Fields  []string // titles of the fields it is about, when known
}

func (e *DetailedError) Error() string { return e.Err.Error() + ": " + e.Message }

func (e *DetailedError) Unwrap() error { return e.Err }

// WithMessage returns err with a message for the user
func WithMessage(err error, message string) error {
	return &DetailedError{Err: err, Message: message}
}

// WithFields is WithMessage for an error about these fields, by title
func WithFields(err error, message string, fields []string) error {
	return &DetailedError{Err: err, Message: message, Fields: fields}
}

// ErrorFields returns the titles of the fields a write error is about; nil when it doesn't say
func ErrorFields(err error) []string {
	var detailed *DetailedError
	if errors.As(err, &detailed) && len(detailed.Fields) > 0 {
		return detailed.Fields
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Fields
	}
	return nil
}

// APIError represents an error response from an external API
type APIError struct {
	Code       string
	Message    string
	Details    interface{}
	StatusCode int      // optional HTTP status to forward from upstream
	Fields     []string // titles of the fields it is about, when known
}

// Error implements the error interface for APIError
func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// Transfer jobs (background base exports and imports)
var (
	TransferJobNotFound  = errors.New("export not found")
	TransferJobNotReady  = errors.New("export is not ready")
	TransferJobExpired   = errors.New("export expired")
	TransferLimitReached = errors.New("too many active exports")

	// BaseNameExists is returned by an import that is given a base name the workspace already uses
	BaseNameExists = errors.New("a base with this name already exists")
)
