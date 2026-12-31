// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package router

import (
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aptlogica/sereni-base/internal/config"
	appConstant "github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/services/audit"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/aptlogica/sereni-base/internal/utils/response"
	responseConstants "github.com/aptlogica/sereni-base/internal/utils/response/constants"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

const (
	RouteCreate = "/create"

	// authRateLimitPerMinute caps login/reset/OTP attempts per client IP.
	authRateLimitPerMinute = 20
	// defaultUserRateLimit is used when USER_RATE_LIMIT_PER_MINUTE is not set
	defaultUserRateLimit = 300
)

type Middlewares struct {
	// Audit records who changed settings, keys, roles and tables; nil records nothing
	Audit *audit.Log
	CORS                                       func() gin.HandlerFunc
	RequestLogger                              func() gin.HandlerFunc
	DatabaseQueryLogger                        func() gin.HandlerFunc
	RequestSizeLimit                           func(int64) gin.HandlerFunc
	AuthMiddleware                             func() gin.HandlerFunc
	FileSizeLimitMiddleware                    func() gin.HandlerFunc
	ScopeHeaderMiddleware                      func(scope string) gin.HandlerFunc
	WorkspaceAndBaseAccessValidationMiddleware func(allowedAccess []string) gin.HandlerFunc
	AccessMemberService                        interfaces.AccessMemberService
	ScopeLookups                               middleware.ScopeLookups
	// FileLinks signs the links to stored files in responses; nil leaves them as they are stored
	FileLinks func() gin.HandlerFunc
}

type Handlers struct {
	Auth            *handlers.AuthHandler
	Workspace       *handlers.WorkspaceHandler
	Base            *handlers.BaseHandler
	Asset           *handlers.AssetsHandler
	Table           *handlers.TableHandler
	User            *handlers.UserHandler
	Role            *handlers.RoleHandler
	Organization    *handlers.OrganizationHandler
	Automation      *handlers.AutomationHandler
	PrimaryKey      *handlers.PrimaryKeyHandler
	BaseTransfer    *handlers.BaseTransferHandler
	TableConstraint *handlers.TableConstraintHandler
	BaseAPI         *handlers.BaseAPIHandler
	BaseAPILogs     *handlers.BaseAPILogsHandler
	AppAuth         *handlers.AppAuthHandler
	Developer       *handlers.DeveloperHandler
	// Files serves stored files to signed links
	Files *handlers.FilesHandler
	// PublicAPI serves /api/v1/{bs}; it checks API keys and access rules itself
	PublicAPI *platform.API
}

func Setup(cfg *config.Config,
	handlerGroups Handlers,
	middlewareGroups Middlewares,
) *gin.Engine {

	r := gin.Default()
	trustProxies(r, cfg.Server.TrustedProxies)
	// Names in public API paths are URL-encoded (a table named In/Out is In%2FOut); match routes on the raw
	// path so they reach the handler. Path values are still unescaped.
	r.UseRawPath = true

	// Global middleware
	r.Use(middlewareGroups.CORS())
	r.Use(middleware.RequestID())
	r.Use(middlewareGroups.RequestLogger())
	r.Use(middlewareGroups.DatabaseQueryLogger())
	r.Use(gin.Recovery())
	r.MaxMultipartMemory = 100 << 20 // 100MB

	r.Static("/assets", "./assets")

	// Swagger UI (serves at /swagger/index.html)
	r.GET("/swagger", swaggerSwitch(cfg.Server.SwaggerDisabled), func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/swagger/index.html")
	})
	r.GET("/swagger/*any", swaggerSwitch(cfg.Server.SwaggerDisabled), ginSwagger.WrapHandler(
		swaggerFiles.Handler,
		ginSwagger.URL("/swagger/doc.json"),
	))

	// API routes
	api := r.Group("/api/v1", middlewareGroups.Audit.Middleware())

	// Health check endpoint
	api.GET("/health", func(c *gin.Context) {
		response.SendSuccess(c, responseConstants.CoreSuccess.HealthCheck, gin.H{
			"status":  "ok",
			"message": "Serenibase is running",
			"version": cfg.Server.Version,
			"features": []string{
				"Dynamic table creation",
				"Complex filtering",
				"Relationship joins",
				"Aggregation functions",
				"Full-text search",
				"Range queries",
				"Views management",
			},
		})
	})

	api.GET("/health/live", handlerGroups.Auth.HealthLive)

	// Stored files: the signature in the link is the permission
	if handlerGroups.Files != nil {
		api.GET("/files/:id", handlerGroups.Files.Get)
		api.GET("/files/:id/thumb", handlerGroups.Files.GetThumb)
	}

	// The app's own routes. The base public API below signs the links in its records itself.
	internal := api.Group("")
	if middlewareGroups.FileLinks != nil {
		internal.Use(middlewareGroups.FileLinks())
	}

	// Public Auth Routes
	setupAuthRoutes(internal, handlerGroups)

	// Protected Routes
	private := internal.Group("")
	private.Use(middlewareGroups.AuthMiddleware(), limitUsers(cfg.Server.UserRateLimitPerMinute))
	{
		setupUserRoutes(private, handlerGroups, middlewareGroups)
		setupOrganizationRoutes(private, handlerGroups, middlewareGroups)
		setupWorkspaceRoutes(private, handlerGroups, middlewareGroups)
		setupBaseRoutes(private, handlerGroups, middlewareGroups)
		setupTransferJobRoutes(private, handlerGroups)
		setupTableRoutes(private, handlerGroups, middlewareGroups)
		setupColumnRoutes(private, handlerGroups, middlewareGroups)
		setupRowRoutes(private, handlerGroups, middlewareGroups)
		setupViewRoutes(private, handlerGroups, middlewareGroups)
		setupAutomationRoutes(private, handlerGroups, middlewareGroups)
		setupTableConstraintRoutes(private, handlerGroups, middlewareGroups)
		setupAssetRoutes(private, handlerGroups, middlewareGroups)
	}

	// Base public API (/api/v1/{bs}); it has its own checks (API keys and access rules), not the app's JWT
	if handlerGroups.PublicAPI != nil {
		handlerGroups.PublicAPI.Register(api)
	}
	// Unknown /api/v1/bs_... paths get the public API's 404 envelope; everything else keeps gin's plain 404
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, middleware.PublicAPIPathPrefix) {
			platform.NotFound(c)
		}
	})

	return r
}

// TrimTrailingSlash lets the base public API answer an address with a slash at the end like the one without it.
// Gin would redirect, before the CORS headers are set, and a browser then blocks the answer. File paths stay as
// they are: there a slash is part of the name.
func TrimTrailingSlash(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasExtraSlash(r.URL) {
			u := *r.URL
			u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), strings.TrimRight(u.RawPath, "/")
			r2 := *r
			r2.URL = &u
			r = &r2
		}
		next.ServeHTTP(w, r)
	})
}

func hasExtraSlash(u *url.URL) bool {
	rest, ok := strings.CutPrefix(u.Path, middleware.PublicAPIPathPrefix)
	// With RawPath set, the last character of Path may be an encoded slash of a name
	if !ok || !strings.HasSuffix(u.Path, "/") || (u.RawPath != "" && !strings.HasSuffix(u.RawPath, "/")) {
		return false
	}
	parts := strings.SplitN(rest, "/", 4) // base, area, folder, path in the folder
	if len(parts) > 1 && (parts[1] == "docs" || parts[1] == "redoc") {
		return false // their files are named relative to the page's address, so a browser has to be redirected
	}
	return len(parts) < 4 || parts[3] == "" || (parts[1] != "storage" && parts[1] != "files")
}

// swaggerSwitch hides the docs of the dashboard's own API with SWAGGER_DISABLED=true. The page's scripts stay: each
// base's /docs page uses them.
func swaggerSwitch(disabled bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if page := c.Param("any"); disabled && !strings.HasPrefix(page, "/swagger-ui") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Next()
	}
}

// trustProxies makes X-Forwarded-For count only when a listed proxy sends it. Gin believes everyone by default,
// which would let a caller choose the address limits are counted for. An unreadable list trusts nobody.
func trustProxies(r *gin.Engine, list string) {
	proxies := []string{}
	for _, p := range strings.Split(list, ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	if err := r.SetTrustedProxies(proxies); err != nil {
		logger.Get().Error().Err(err).Msg("TRUSTED_PROXIES is not a list of addresses or CIDR ranges; no proxy is trusted")
		_ = r.SetTrustedProxies(nil)
	}
}

// limitUsers caps the requests of each signed-in SereniBase user. It runs after AuthMiddleware.
func limitUsers(perMinute int) gin.HandlerFunc {
	if perMinute <= 0 {
		perMinute = defaultUserRateLimit
	}
	return middleware.RateLimiterBy(func(c *gin.Context) string { return c.GetString("user_id") }, perMinute,
		func(c *gin.Context, retryAfter time.Duration) {
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
			response.SendError(c, responseConstants.Error.TooManyRequests)
			c.Abort()
		})
}

// setupAuthRoutes configures public authentication endpoints
func setupAuthRoutes(api *gin.RouterGroup, handlers Handlers) {
	auth := api.Group("/auth")
	credentialLimiter := middleware.RateLimiter(authRateLimitPerMinute)
	{
		auth.POST("/login", credentialLimiter, handlers.Auth.LoginUser)
		auth.POST("/forgot-password", credentialLimiter, handlers.Auth.ForgotPassword)
		auth.POST("/reset-password", credentialLimiter, handlers.Auth.ResetPassword)
		auth.POST("/validate-token", handlers.Auth.ValidateToken)
		auth.POST("/verify-token", handlers.Auth.VerifyToken)
		auth.POST("/refresh", handlers.Auth.RefreshToken)
		auth.POST("/logout", handlers.Auth.Logout)

		otp := auth.Group("/otp")
		{
			otp.POST("/verify", credentialLimiter, handlers.Auth.VerifyEmail)
			otp.POST("/resend", credentialLimiter, handlers.Auth.ResendOTP)
		}
	}
}

// setupUserRoutes configures user management endpoints
func setupUserRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	user := private.Group("/user")
	// :id is a user ID: only that user may modify it; owner/co-owner may also read it
	selfOnly := middleware.NewSelfOrRoleGuard(nil, middlewares.AccessMemberService)
	selfOrAdmin := middleware.NewSelfOrRoleGuard(
		[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
		middlewares.AccessMemberService)
	{
		// User profile endpoints
		user.GET("/profile/:id", selfOrAdmin, handlers.User.GetUserProfileByID)
		user.PATCH("/profile/:id", selfOnly, handlers.User.UpdateUserProfile)
		user.POST("/change-password/:id", selfOnly, handlers.Auth.UpdatePassword)
		user.POST("/profile/:id/avatar", selfOnly, handlers.User.AddAvatar)
		user.DELETE("/profile/:id/avatar", selfOnly, handlers.User.RemoveAvatar)
		user.GET("/workspaces", handlers.User.GetWorkspaces)
		user.GET("/access-details", handlers.User.GetUserAccessDetails)
		user.GET("/roles-and-access/:id", selfOrAdmin, handlers.User.GetUserRolesAndAccess)

		// Member assignment endpoints (owner, co-owner, maintainer)
		// Members:Invite must be held in every workspace the body grants access in
		user.POST("/assign",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Invite, middlewares.ScopeLookups.MembershipBody()),
			handlers.Auth.AssignUserToWorkspace)
		user.PUT("/access/update",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Invite, middlewares.ScopeLookups.MembershipBody()),
			handlers.Auth.UpdateUserAccess)

		// System-level admin user management endpoints (owner, co-owner only)
		user.POST(RouteCreate,
			middleware.NewRoleGuard(
				[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
				middlewares.AccessMemberService, "").Middleware(),
			handlers.Auth.AddUser)
		user.POST("/resend-invite",
			middleware.NewRoleGuard(
				[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
				middlewares.AccessMemberService, "").Middleware(),
			handlers.Auth.ResendInvite)
		user.POST("/edit",
			middleware.NewRoleGuard(
				[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
				middlewares.AccessMemberService, "").Middleware(),
			handlers.Auth.EditUser)
		user.POST("/remove",
			middleware.NewRoleGuard(
				[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
				middlewares.AccessMemberService, "").Middleware(),
			handlers.Auth.RemoveUser)
		user.POST("/activate",
			middleware.NewRoleGuard(
				[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
				middlewares.AccessMemberService, "").Middleware(),
			handlers.Auth.ActivateUser)
		user.POST("/deactivate",
			middleware.NewRoleGuard(
				[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
				middlewares.AccessMemberService, "").Middleware(),
			handlers.Auth.DeactivateUser)
		// Accessible to every authenticated user, regardless of role
		user.GET("/list", handlers.Auth.GetUsers)
		user.GET("/list-for-assign",
			middleware.NewRoleGuard(
				[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner, appConstant.RBACRoleNames.WorkspaceMaintainer},
				middlewares.AccessMemberService, "").Middleware(),
			handlers.Auth.GetActiveUsersForAssign)
	}
}

// setupOrganizationRoutes configures organization management endpoints
func setupOrganizationRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	organization := private.Group("/organization")
	{
		organization.GET("",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Settings, appConstant.ActionCodes.Read, middlewares.AccessMemberService).Middleware(),
			handlers.Organization.GetAllOrganizations)
		organization.PUT("/:id",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Settings, appConstant.ActionCodes.Update, middlewares.AccessMemberService).Middleware(),
			handlers.Organization.UpdateOrganization)
	}
}

// objectGuard requires resourceCode/actionCode on a membership that covers every scope target
// resolve returns, binding the permission to the workspace or base the request acts on.
func objectGuard(m Middlewares, resourceCode, actionCode string, resolve middleware.TargetResolver) gin.HandlerFunc {
	return middleware.NewObjectPermissionGuard(resourceCode, actionCode, m.AccessMemberService, resolve)
}

// automationsGuard checks the automations permission, but only for a request that asks for triggers and functions.
func automationsGuard(m Middlewares, action string, asked func(*gin.Context) bool) gin.HandlerFunc {
	guard := middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, action, m.AccessMemberService).Middleware()
	return func(c *gin.Context) {
		if asked(c) {
			guard(c)
		}
	}
}

// automationsAccess records, without refusing the request, whether the user holds the automations permission. The
// export handler reads it to decide whether the triggers and functions go into the file.
func automationsAccess(m Middlewares, action string) gin.HandlerFunc {
	guard := middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, action, m.AccessMemberService)
	return func(c *gin.Context) {
		allowed, err := guard.Check(c)
		if err != nil {
			// when the permission cannot be read, the SQL stays out of the file
			allowed = false
		}
		c.Set(handlers.AutomationsAllowedKey, allowed)
		c.Next()
	}
}

// importAutomationsRequested is the one place that says whether an import asks for triggers and functions; the handler
// reads it the same way. (The route functions have a parameter named handlers, which hides the package.)
var importAutomationsRequested = handlers.ImportAutomationsRequested

func boolParam(raw string) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	return err == nil && v
}

// adminOnly restricts tenant-wide listings to owner/co-owner.
func adminOnly(m Middlewares) gin.HandlerFunc {
	return middleware.NewRoleGuard(
		[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
		m.AccessMemberService, "").Middleware()
}

// setupWorkspaceRoutes configures workspace management endpoints
func setupWorkspaceRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	workspace := private.Group("/workspace")
	lk := middlewares.ScopeLookups
	// Read-only membership check: members of the workspace or of one of its bases
	wsAccess := middleware.NewScopeAccessGuard(appConstant.ScopeLevels.Workspace, middlewares.AccessMemberService, nil)
	wsParam := lk.WorkspaceParam("id")
	{
		workspace.POST(RouteCreate,
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Workspace, appConstant.ActionCodes.Create, middlewares.AccessMemberService).Middleware(),
			handlers.Workspace.CreateWorkspace)
		// Lists every workspace in the tenant; other roles use /user/workspaces
		workspace.GET("/", adminOnly(middlewares), handlers.Workspace.GetAllWorkspaces)
		workspace.GET("/:id/tables",
			objectGuard(middlewares, appConstant.ResourceCodes.Workspace, appConstant.ActionCodes.Read, wsParam),
			handlers.Workspace.GetTablesByWorkspaceId)
		workspace.PUT("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Workspace, appConstant.ActionCodes.Update, wsParam),
			handlers.Workspace.UpdateWorkspace)
		workspace.DELETE("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Workspace, appConstant.ActionCodes.Delete, wsParam),
			handlers.Workspace.DeleteWorkspace)

		// Member management
		workspace.POST("/:id/remove",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Manage, wsParam),
			handlers.Auth.RemoveUserFromWorkspace)
		workspace.GET("/:id/members",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Read, wsParam),
			handlers.Auth.GetWorkspaceMembers)
		workspace.GET("/:id/members-with-roles",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Read, wsParam),
			handlers.Auth.GetWorkspaceMembersWithRole)
		workspace.POST("/:id/bulk-add-members",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Invite, wsParam),
			handlers.Workspace.BulkAddMembers)
		workspace.DELETE("/access/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Manage,
				lk.AccessMemberParam("id", appConstant.ScopeLevels.Workspace)),
			handlers.Auth.RemoveAccessMemberByID)

		// Developer: app login settings shared by every base, and app users (one account per workspace).
		// Owners and co-owners of this workspace only.
		wsOwnerOnly := middleware.NewObjectRoleGuard(
			[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
			middlewares.AccessMemberService, wsParam)
		dev := handlers.Developer
		workspace.PATCH("/:id/app-auth/settings", wsOwnerOnly, dev.UpdateWorkspaceLoginSettings)
		workspace.GET("/:id/app-users", wsOwnerOnly, dev.ListUsers)
		workspace.POST("/:id/app-users", wsOwnerOnly, dev.CreateUser)
		workspace.POST("/:id/app-users/bulk", wsOwnerOnly, dev.CreateUsers)
		workspace.GET("/:id/app-users/:uid", wsOwnerOnly, dev.GetUser)
		workspace.PATCH("/:id/app-users/:uid", wsOwnerOnly, dev.UpdateUser)
		workspace.DELETE("/:id/app-users/:uid", wsOwnerOnly, dev.DeleteUser)
		workspace.POST("/:id/app-users/:uid/:action", wsOwnerOnly, dev.UserAction)
		workspace.PUT("/:id/app-users/:uid/apps", wsOwnerOnly, dev.SetUserApps)
		workspace.GET("/:id/app-auth/app-access/impact", wsOwnerOnly, dev.AppAccessImpact)
		workspace.GET("/:id/app-auth/email-links", wsOwnerOnly, dev.EmailLinks)
		// Workspace Developer: status, Login settings, one list of roles, users across apps
		workspace.GET("/:id/app-auth", wsOwnerOnly, dev.WorkspaceStatus)
		workspace.GET("/:id/app-auth/state", middleware.NewObjectRoleGuard(
			[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner, appConstant.RBACRoleNames.WorkspaceMaintainer},
			middlewares.AccessMemberService, wsParam), dev.WorkspaceState)
		workspace.POST("/:id/app-auth", wsOwnerOnly, dev.EnableWorkspace)
		workspace.DELETE("/:id/app-auth", wsOwnerOnly, dev.DisableWorkspace)
		workspace.GET("/:id/app-auth/settings", wsOwnerOnly, dev.GetWorkspaceLoginSettings)
		workspace.GET("/:id/app-roles", wsOwnerOnly, dev.ListWorkspaceRoles)
		workspace.POST("/:id/app-roles", wsOwnerOnly, dev.CreateWorkspaceRole)
		workspace.POST("/:id/app-roles/sync", wsOwnerOnly, dev.SyncWorkspaceRoles)
		workspace.PATCH("/:id/app-roles/:name", wsOwnerOnly, dev.UpdateWorkspaceRole)
		workspace.DELETE("/:id/app-roles/:name", wsOwnerOnly, dev.DeleteWorkspaceRole)
		workspace.PUT("/:id/app-users/:uid/roles", wsOwnerOnly, dev.SetWorkspaceUserRoles)
		workspace.GET("/:id/app-users/:uid/summary", wsOwnerOnly, dev.UserSummary)

		// Roles of SereniBase users: the default ones, and custom ones with access per table
		workspace.GET("/:id/roles",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Read, wsParam),
			handlers.Role.List)
		workspace.POST("/:id/roles", wsOwnerOnly, handlers.Role.Create)
		workspace.PUT("/:id/roles/:roleId", wsOwnerOnly, handlers.Role.Update)
		workspace.DELETE("/:id/roles/:roleId", wsOwnerOnly, handlers.Role.Delete)

		// Creates a new base from an exported base file
		workspace.POST("/:id/import-base",
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Create, wsParam),
			// Triggers and functions run SQL from the file, so asking for them needs the automations permission as well
			automationsGuard(middlewares, appConstant.ActionCodes.Create, func(c *gin.Context) bool { asked, _ := importAutomationsRequested(c); return asked }),
			handlers.BaseTransfer.ImportBase)
		// The user's exports and imports of the workspace, with progress
		workspace.GET("/:id/transfer-jobs", wsAccess, handlers.BaseTransfer.ListWorkspaceJobs)
		// All access operations
		workspace.GET("/:id/bases", wsAccess, handlers.Workspace.GetBasesByWorkspaceId)
		workspace.GET("/:id", wsAccess, handlers.Workspace.GetWorkspaceByID)
	}
}

// setupBaseRoutes configures base management endpoints
func setupBaseRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	base := private.Group("/base")
	lk := middlewares.ScopeLookups
	// Read-only membership check: members of the base or of its workspace
	baseAccess := middleware.NewScopeAccessGuard(appConstant.ScopeLevels.Base, middlewares.AccessMemberService, lk.BaseWorkspace)
	baseParam := lk.BaseParam("id")
	{
		// Base:Create must be granted in the workspace named by workspace_id
		base.POST(RouteCreate,
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Create, lk.WorkspaceForm("workspace_id")),
			handlers.Base.CreateBase)

		// Member management - specific routes before dynamic :id routes
		base.POST("/:id/remove",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Manage, baseParam),
			handlers.Auth.RemoveUserFromBase)
		base.GET("/:id/members",
			baseAccess,
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Read, baseParam),
			handlers.Auth.GetBaseMembers)
		base.GET("/:id/members-with-roles",
			baseAccess,
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Read, baseParam),
			handlers.Auth.GetBaseMembersWithRole)
		base.POST("/:id/bulk-add-members",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Invite, baseParam),
			handlers.Workspace.BulkAddBaseMembers)
		base.DELETE("/access/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Members, appConstant.ActionCodes.Manage,
				lk.AccessMemberParam("id", appConstant.ScopeLevels.Base)),
			handlers.Auth.RemoveAccessMemberByID)

		// Image operations
		base.POST("/:id/image",
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Update, baseParam),
			handlers.Base.AddBaseImage)
		base.DELETE("/:id/image",
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Update, baseParam),
			handlers.Base.RemoveBaseImage)

		// Base CRUD operations
		base.PUT("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Update, baseParam),
			handlers.Base.UpdateBase)
		base.DELETE("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Delete, baseParam),
			handlers.Base.DeleteBase)

		// Base public API: any member sees the status; only owners and co-owners of the base's own workspace
		// (or system-wide) turn it on
		ownerOnly := middleware.NewObjectRoleGuard(
			[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner},
			middlewares.AccessMemberService, baseParam)
		base.GET("/:id/api",
			objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Read, baseParam),
			handlers.BaseAPI.GetBaseAPI)
		base.POST("/:id/api/enable", ownerOnly, handlers.BaseAPI.EnableBaseAPI)
		base.POST("/:id/api/docs-link", ownerOnly, handlers.BaseAPI.CreateDocsLink)
		// Logs of the base's public API, read from sereni-log. They can hold request and response bodies, so
		// read-only and base-level members don't see them.
		logReaders := middleware.NewObjectRoleGuard(
			[]string{appConstant.RBACRoleNames.Owner, appConstant.RBACRoleNames.CoOwner, appConstant.RBACRoleNames.WorkspaceMaintainer},
			middlewares.AccessMemberService, baseParam)
		base.GET("/:id/api/docs-link", logReaders, handlers.BaseAPI.GetDocsLink)
		base.GET("/:id/api/logs", logReaders, handlers.BaseAPILogs.ListLogs)
		base.GET("/:id/api/logs/count", logReaders, handlers.BaseAPILogs.CountLogs)
		// Base management switch: owners and co-owners of the base's own workspace (or system-wide) only
		base.PATCH("/:id/api/settings", ownerOnly, handlers.BaseAPI.UpdateBaseAPISettings)

		// Developer › Overview: the base API with app login (sereni-auth). Owners and co-owners only.
		base.GET("/:id/app-auth", ownerOnly, handlers.AppAuth.GetStatus)
		base.POST("/:id/app-auth", ownerOnly, handlers.AppAuth.Enable)
		base.DELETE("/:id/app-auth", ownerOnly, handlers.AppAuth.Disable)
		base.POST("/:id/app-auth/sync", ownerOnly, handlers.AppAuth.SyncGrants)

		// Developer screens 2 to 9, same guard
		dev := handlers.Developer
		base.GET("/:id/api-keys", ownerOnly, dev.ListKeys)
		base.POST("/:id/api-keys", ownerOnly, dev.CreateKey)
		base.POST("/:id/api-keys/:keyId/revoke", ownerOnly, dev.RevokeKey)
		base.GET("/:id/app-auth/settings", ownerOnly, dev.GetLoginSettings)
		base.PATCH("/:id/app-auth/settings", ownerOnly, dev.UpdateBaseLoginSettings)
		base.GET("/:id/app-rules", ownerOnly, dev.GetRules)
		base.PUT("/:id/app-rules", ownerOnly, dev.UpdateRules)
		base.POST("/:id/app-rules/test", ownerOnly, dev.TestAccess)
		base.POST("/:id/app-roles", ownerOnly, dev.CreateRole)
		base.PATCH("/:id/app-roles/:name", ownerOnly, dev.UpdateRole)
		base.DELETE("/:id/app-roles/:name", ownerOnly, dev.DeleteRole)
		base.PUT("/:id/app-users/:uid/roles", ownerOnly, dev.SetUserRoles)
		// People in records: any member of the base sees the names; only owners change who owns a record
		baseReader := objectGuard(middlewares, appConstant.ResourceCodes.Base, appConstant.ActionCodes.Read, baseParam)
		base.POST("/:id/people/lookup", baseReader, dev.LookupPeople)
		base.GET("/:id/people", baseReader, dev.SearchPeople)
		base.GET("/:id/records/owner", ownerOnly, dev.GetRecordOwner)
		base.PUT("/:id/records/owner", ownerOnly, dev.AssignOwner)
		base.GET("/:id/app-storage", ownerOnly, dev.GetStorage)
		base.PATCH("/:id/app-storage", ownerOnly, dev.UpdateStorage)
		base.POST("/:id/app-storage/folders", ownerOnly, dev.CreateFolder)
		base.PATCH("/:id/app-storage/folders/:name", ownerOnly, dev.UpdateFolder)
		base.DELETE("/:id/app-storage/folders/:name", ownerOnly, dev.DeleteFolder)

		// Exports the whole base to a file; rows need the records export permission
		base.GET("/:id/export",
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Export, baseParam),
			// Triggers and functions are always exported, but their SQL is read only with the automations permission:
			// a user without it still gets the export, without them
			automationsAccess(middlewares, appConstant.ActionCodes.Read),
			handlers.BaseTransfer.ExportBase)

		// The same export with the options in a JSON body, which can also hold row filters
		base.POST("/:id/export",
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Export, baseParam),
			automationsAccess(middlewares, appConstant.ActionCodes.Read),
			handlers.BaseTransfer.ExportBaseWithBody)

		// Which table needs which, for the warnings of the export dialog. Same permissions as the export.
		base.GET("/:id/export-dependencies",
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Export, baseParam),
			automationsAccess(middlewares, appConstant.ActionCodes.Read),
			handlers.BaseTransfer.ExportDependencies)

		// All access operations
		base.GET("/:id", baseAccess, handlers.Base.GetBaseByID)
		base.GET("/:id/tables", baseAccess,
			middleware.NewBaseTableFilter(middlewares.AccessMemberService, lk, "id"),
			handlers.Base.GetTablesByBaseId)
	}
}

// setupTransferJobRoutes configures the endpoints that follow a background base export or import, and download an
// export. They only need a login: a job can be read only by the user who started it, which the service checks.
func setupTransferJobRoutes(private *gin.RouterGroup, handlers Handlers) {
	export := private.Group("/export-job")
	{
		export.GET("/:id", handlers.BaseTransfer.GetExportJob)
		export.GET("/:id/download", handlers.BaseTransfer.DownloadExportJob)
		export.DELETE("/:id", handlers.BaseTransfer.RemoveExportJob)
	}
	imports := private.Group("/import-job")
	{
		imports.GET("/:id", handlers.BaseTransfer.GetImportJob)
		imports.GET("/:id/log", handlers.BaseTransfer.GetImportJobLog)
		imports.DELETE("/:id", handlers.BaseTransfer.RemoveImportJob)
	}
}

// setupTableRoutes configures table management endpoints
func setupTableRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	table := private.Group("/table")
	lk := middlewares.ScopeLookups
	modelParam := lk.ModelParam("id")
	{
		table.POST(RouteCreate,
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Create, lk.TableCreateBody()),
			handlers.Table.CreateTable)
		table.POST("/import",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Create, lk.TableImportForm()),
			handlers.Table.ImportTableWithConfig)
		table.PATCH("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, modelParam),
			handlers.Table.UpdateTable)

		table.GET("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, modelParam),
			handlers.Table.GetTableByID)
		// Lists every table in the tenant
		table.GET("/", adminOnly(middlewares), handlers.Table.GetAllTables)
		table.GET("/:id/columns",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, modelParam),
			handlers.Table.GetColumnsByTable)
		table.GET("/:id/primary-key",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, modelParam),
			handlers.PrimaryKey.GetPrimaryKey)
		table.PUT("/:id/primary-key",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, modelParam),
			handlers.PrimaryKey.UpdatePrimaryKey)
		table.GET("/:id/views",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, modelParam),
			handlers.Table.GetViewsByModelID)
		table.GET("/:id/records",
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Read, modelParam),
			handlers.Table.GetAllRecords)

		// Split rows or columns off a table into a new table. The source is changed, so the user needs to be able to
		// update the table and to delete its records.
		table.POST("/:id/split/preview",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, modelParam),
			handlers.Table.PreviewSplitTable)
		table.POST("/:id/split",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, modelParam),
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Delete, modelParam),
			handlers.Table.SplitTable)

		// Merge tables into a new table or into one of them. Rows are added, and the merged data can be deleted from
		// the tables it came from, so the user needs to be able to update the table and to create and delete records.
		table.POST("/:id/merge/preview",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, modelParam),
			handlers.Table.PreviewMergeTables)
		table.POST("/:id/merge",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, modelParam),
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Create, modelParam),
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Delete, modelParam),
			handlers.Table.MergeTables)

		table.DELETE("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Delete, modelParam),
			handlers.Table.DeleteTable)
	}
}

// setupColumnRoutes configures column management endpoints
func setupColumnRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	column := private.Group("/column")
	lk := middlewares.ScopeLookups
	columnParam := lk.ColumnParam("id")
	// Data-enhancement operations take model_id (and column_id) in the JSON body
	updateByBody := objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, lk.ModelBody())
	{
		column.POST(RouteCreate,
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Create, lk.ModelBody()),
			handlers.Table.AddColumn)

		column.GET("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, columnParam),
			handlers.Table.GetColumnById)
		column.GET("/:id/empty-count",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, columnParam),
			handlers.Table.GetColumnEmptyCount)
		// Lists every column in the tenant
		column.GET("/", adminOnly(middlewares), handlers.Table.GetAllColumns)

		column.PATCH("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, columnParam),
			handlers.Table.UpdateColumn)
		column.DELETE("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Delete, columnParam),
			handlers.Table.DeleteColumn)
		column.POST("/reorder",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update,
				lk.ColumnPairBody("source_column_id", "target_column_id")),
			handlers.Table.ReorderColumn)
		column.POST("/bulk-update", updateByBody, handlers.Table.BulkUpdateColumns)
		column.POST("/reset", updateByBody, handlers.Table.ResetColumnValues)
		column.POST("/trim-whitespace", updateByBody, handlers.Table.TrimWhitespace)
		column.POST("/find-replace", updateByBody, handlers.Table.FindReplace)
		column.POST("/case-normalize", updateByBody, handlers.Table.CaseNormalization)
		column.POST("/remove-special-characters", updateByBody, handlers.Table.RemoveSpecialCharacters)
		column.POST("/split", updateByBody, handlers.Table.ColumnSplit)
		column.POST("/remove-formatting", updateByBody, handlers.Table.RemoveFormatting)
		column.POST("/remove-duplicates", updateByBody, handlers.Table.RemoveDuplicates)
		column.POST("/merge-columns", updateByBody, handlers.Table.MergeColumns)
		column.POST("/extract-substring", updateByBody, handlers.Table.ExtractSubstring)
		column.POST("/fuzzy-duplicates", updateByBody, handlers.Table.FuzzyDuplicates)
	}
}

// setupRowRoutes configures row management endpoints
func setupRowRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	row := private.Group("/row")
	lk := middlewares.ScopeLookups
	records := func(action string) gin.HandlerFunc {
		return objectGuard(middlewares, appConstant.ResourceCodes.Records, action, lk.ModelBody())
	}
	{
		row.POST(RouteCreate, records(appConstant.ActionCodes.Create), handlers.Table.CreateRow)
		row.PATCH("/update", records(appConstant.ActionCodes.Update), handlers.Table.UpdateRow)

		row.POST("/remove", records(appConstant.ActionCodes.Delete), handlers.Table.DeleteRow)
		row.POST("/bulk-remove", records(appConstant.ActionCodes.Delete), handlers.Table.BulkDeleteRows)

		row.POST("/data/insert", records(appConstant.ActionCodes.Create), handlers.Table.InsertRowData)
		row.POST("/data/relation", records(appConstant.ActionCodes.Create), handlers.Table.InsertRowDataForLinks)

		// Attachment endpoints with file size limit; add is multipart, so model_id is a form field
		am := row.Group("")
		am.Use(middlewares.FileSizeLimitMiddleware())
		am.POST("/attachment/add",
			objectGuard(middlewares, appConstant.ResourceCodes.Records, appConstant.ActionCodes.Create, lk.ModelForm()),
			handlers.Table.AddAttachment)
		row.POST("/attachment/update", records(appConstant.ActionCodes.Create), handlers.Table.UpdateAttachment)
		row.POST("/attachment/remove", records(appConstant.ActionCodes.Delete), handlers.Table.RemoveAttachments)
	}
}

// setupViewRoutes configures view management endpoints
func setupViewRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	view := private.Group("/view")
	lk := middlewares.ScopeLookups
	viewParam := lk.ViewParam("id")
	{
		view.POST(RouteCreate,
			objectGuard(middlewares, appConstant.ResourceCodes.Views, appConstant.ActionCodes.Create, lk.ModelBody()),
			handlers.Table.CreateView)

		view.GET("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Views, appConstant.ActionCodes.Read, viewParam),
			handlers.Table.GetViewByID)
		// Lists views across the tenant; the handler drops tables the caller cannot access
		view.GET("/",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Views, appConstant.ActionCodes.Read, middlewares.AccessMemberService).Middleware(),
			middleware.NewModelAccessFilter(middlewares.AccessMemberService, lk),
			handlers.Table.GetAllViews)

		view.PATCH("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Views, appConstant.ActionCodes.Update, viewParam),
			handlers.Table.UpdateView)
		view.DELETE("/:id",
			objectGuard(middlewares, appConstant.ResourceCodes.Views, appConstant.ActionCodes.Delete, viewParam),
			handlers.Table.DeleteView)
	}
}

// setupTableConstraintRoutes configures unique key endpoints. Keys change the table's
// structure, so they use the table permissions: read to list and check, update to change.
func setupTableConstraintRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	constraint := private.Group("/table-constraint")
	lk := middlewares.ScopeLookups
	{
		constraint.GET("",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, lk.ModelQuery("model_id")),
			handlers.TableConstraint.GetTableConstraints)
		constraint.POST("/check",
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Read, lk.ModelBody()),
			handlers.TableConstraint.CheckTableConstraint)
		constraint.POST(RouteCreate,
			objectGuard(middlewares, appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, lk.ModelBody()),
			handlers.TableConstraint.CreateTableConstraint)
		constraint.PUT("/:id",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, middlewares.AccessMemberService).Middleware(),
			handlers.TableConstraint.UpdateTableConstraint)
		constraint.DELETE("/:id",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Table, appConstant.ActionCodes.Update, middlewares.AccessMemberService).Middleware(),
			handlers.TableConstraint.DeleteTableConstraint)
	}
}

// setupAutomationRoutes configures trigger & webhook endpoints
func setupAutomationRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	automation := private.Group("/automation")
	{
		automation.POST(RouteCreate,
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, appConstant.ActionCodes.Create, middlewares.AccessMemberService).Middleware(),
			handlers.Automation.CreateAutomation)
		automation.GET("",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, appConstant.ActionCodes.Read, middlewares.AccessMemberService).Middleware(),
			handlers.Automation.GetAutomations)
		automation.PUT("/:id",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, appConstant.ActionCodes.Update, middlewares.AccessMemberService).Middleware(),
			handlers.Automation.UpdateAutomation)
		automation.POST("/:id/run",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, appConstant.ActionCodes.Update, middlewares.AccessMemberService).Middleware(),
			handlers.Automation.RunAutomation)
		// Runs the query in a rolled-back transaction, so it needs the same permission as Run
		automation.POST("/validate",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, appConstant.ActionCodes.Update, middlewares.AccessMemberService).Middleware(),
			handlers.Automation.ValidateAutomation)
		automation.DELETE("/:id",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Automations, appConstant.ActionCodes.Delete, middlewares.AccessMemberService).Middleware(),
			handlers.Automation.DeleteAutomation)
	}
}

// setupAssetRoutes configures asset management endpoints
func setupAssetRoutes(private *gin.RouterGroup, handlers Handlers, middlewares Middlewares) {
	asset := private.Group("/asset")
	{
		am := asset.Group("")
		am.Use(middlewares.FileSizeLimitMiddleware())
		// Upload requires records.create permission (for storing assets)
		am.POST("/upload",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Records, appConstant.ActionCodes.Create, middlewares.AccessMemberService).Middleware(),
			handlers.Asset.Upload)
		am.POST("/upload-image",
			middleware.NewPermissionGuard(appConstant.ResourceCodes.Records, appConstant.ActionCodes.Create, middlewares.AccessMemberService).Middleware(),
			handlers.Asset.UploadImage)

		// Assets carry no link to a workspace or base, so direct access by ID is limited to
		// owner/co-owner. Attachments are managed through the /row/attachment routes.
		asset.POST("/bulk", adminOnly(middlewares), handlers.Asset.GetBulkAssets)
		asset.PATCH("/:id", adminOnly(middlewares), handlers.Asset.UpdateAssetByID)
		asset.DELETE("/:id", adminOnly(middlewares), handlers.Asset.DeleteAssetByID)
	}
}
