// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

// @title           GoPostgREST
// @version         1.0
// @description     GoPostgREST is a RESTful API for PostgreSQL.
// @host            localhost:8080
// @BasePath        /api/v1
// @license.name    Apache 2.0
// @license.url     https://www.apache.org/licenses/LICENSE-2.0
package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/aptlogica/sereni-base/internal/config"
	appConstant "github.com/aptlogica/sereni-base/internal/constant"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/filelink"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/platform"
	"github.com/aptlogica/sereni-base/internal/providers/logger"
	"github.com/aptlogica/sereni-base/internal/providers/logquery"
	"github.com/aptlogica/sereni-base/internal/providers/logship"
	"github.com/aptlogica/sereni-base/internal/providers/sereniauth"
	"github.com/aptlogica/sereni-base/internal/router"
	"github.com/aptlogica/sereni-base/internal/scripts"
	"github.com/aptlogica/sereni-base/internal/services"
	"github.com/aptlogica/sereni-base/internal/services/appauth"
	"github.com/aptlogica/sereni-base/internal/services/audit"
	"github.com/aptlogica/sereni-base/internal/services/servicecheck"
	rbac "github.com/aptlogica/sereni-base/internal/services/rbac"
	tableServices "github.com/aptlogica/sereni-base/internal/services/table"

	"github.com/aptlogica/sereni-base/internal/providers/antivirus"
	"github.com/aptlogica/sereni-base/internal/providers/auth"
	"github.com/aptlogica/sereni-base/internal/providers/email"
	"github.com/aptlogica/sereni-base/internal/providers/otp"
	"github.com/aptlogica/sereni-base/internal/providers/storage"

	"time"

	docs "github.com/aptlogica/sereni-base/docs"

	"github.com/aptlogica/go-postgres-rest/pkg"
	dbConfig "github.com/aptlogica/go-postgres-rest/pkg/config"

	"github.com/gin-gonic/gin"
)

const emailWorkers = 5

type App struct {
	config       *config.Config
	server       *http.Server
	router       *gin.Engine
	authProvider auth.AuthProvider
	dbService    *pkg.DatabaseService
	publicAPI    *platform.API
	appLogin     appauth.Developer
	emails       email.EmailService
	outboxDB     *pkg.DatabaseService // holds the email outbox: dbService, or EMAIL_OUTBOX_DATABASE_URL
	logShipper   *logship.Client      // sends API platform logs to sereni-log; nil when LOG_SERVICE_URL is empty
	auditLog     *audit.Log
	serviceCheck *servicecheck.Checker
}

func New(cfg *config.Config) (*App, error) {
	// Keep Swagger runtime metadata aligned with active server config.
	host := cfg.Server.Host
	if host == "" || host == "0.0.0.0" {
		host = "localhost"
	}

	scheme := strings.ToLower(strings.TrimSpace(cfg.Server.Scheme))
	if scheme != "https" {
		scheme = "http"
	}

	docs.SwaggerInfo.Title = "SereniBase API"
	docs.SwaggerInfo.Description = "SereniBase REST API documentation"
	docs.SwaggerInfo.Version = cfg.Server.Version
	docs.SwaggerInfo.Host = fmt.Sprintf("%s:%s", host, cfg.Server.Port)
	docs.SwaggerInfo.BasePath = "/api/v1"
	docs.SwaggerInfo.Schemes = []string{scheme}

	logger.Init(cfg)

	dfConfig := dbConfig.Config{
		Database: dbConfig.DatabaseConfig{
			Host:         cfg.Database.Host,
			Driver:       cfg.Database.Driver,
			Port:         cfg.Database.Port,
			Username:     cfg.Database.Username,
			Password:     cfg.Database.Password,
			DatabaseName: cfg.Database.DatabaseName,
			SSLMode:      cfg.Database.SSLMode,
			MaxOpenConns: cfg.Database.MaxOpenConns,
			MaxIdleConns: cfg.Database.MaxIdleConns,
		},
	}

	// Initialize database service for repository
	dbService, err := pkg.NewDatabaseServiceWithInit(&dfConfig)
	if err != nil {
		fmt.Printf("failed to initialize database service: %v", err)
		return nil, err
	}

	// providers
	emailTemplateService := email.NewEmailTemplateService()
	outboxDB, err := openOutboxDatabase(cfg, dbService)
	if err != nil {
		return nil, err
	}
	// Run starts its workers, once the table exists
	emailProvider := email.NewService(cfg.Email, outboxDB.DB, appConstant.MasterDatabase)

	otpProvider := otp.NewService(email.MemberOTPTTL)
	// otpProvider := otp.NewService(24 * time.Hour)

	authProvider, err := auth.NewAuthProvider(&cfg.Auth)
	if err != nil {
		fmt.Printf("failed to connect to auth provider: %v", err)
		return nil, err
	}

	storageProvider, err := storage.NewStorage(&cfg.Storage)
	if err != nil {
		fmt.Printf("failed to connect to storage provider: %v", err)
		return nil, err
	}

	if strings.TrimSpace(cfg.Storage.APIKey) == "" {
		logger.Get().Warn().Msg("STORAGE_API_KEY is not set. A future release of the storage service will require it")
	}
	if strings.TrimSpace(cfg.FileLink.Secret) == "" {
		logger.Get().Warn().Msg("FILE_LINK_SECRET is not set: links to stored files stop working when the server restarts, and don't work with more than one server")
	}
	fileLinks, err := filelink.NewSigner(cfg.FileLink.Secret, cfg.FileLink.PublicURL, fmt.Sprintf("%s://%s:%s", scheme, host, cfg.Server.Port))
	if err != nil {
		return nil, err
	}

	antivirusProvider, err := antivirus.NewAntivirus(&cfg.Antivirus)
	if err != nil {
		fmt.Printf("failed to initialize antivirus provider: %v", err)
		return nil, err
	}

	// Initialize services
	userService := services.NewUserService(dbService)
	workspaceService := services.NewWorkspaceService(dbService)
	workspaceMemberService := services.NewWorkspaceMemberService(dbService)
	baseService := services.NewBaseService(dbService)
	assetService := services.NewAssetsService(dbService)
	modelService := services.NewModelService(dbService)
	columnService := services.NewColumnService(dbService)
	viewService := services.NewViewService(dbService)
	automationService := services.NewAutomationService(dbService, modelService)
	primaryKeyService := services.NewPrimaryKeyService(dbService, modelService, columnService)
	tableConstraintService := services.NewTableConstraintService(dbService, modelService, columnService)
	relationshipService := services.NewRelationshipService(dbService)
	userResetTokenService := services.NewUserResetTokenService(dbService)
	resourceService := services.NewCoreResourceService(dbService)
	actionService := services.NewCoreActionService(dbService)
	permissionService := services.NewRBACPermissionService(dbService)
	rolePermissionService := services.NewRolePermissionService(dbService)
	accessMemberService := services.NewAccessMemberService(dbService)
	accessRoleService := services.NewRBACAccessRoleService(dbService)

	assetManagementService := services.NewAssetManagementService(
		dbService,
		assetService,
		storageProvider,
		antivirusProvider,
	)

	tableManagementService := services.NewTableManagementService(
		dfConfig.Database.Driver,
		dbService,
		modelService,
		columnService,
		viewService,
		relationshipService,
		assetManagementService,
	)

	rbacManagementService := services.NewRBACManagementService(
		dbService,
		services.RBACManagementServiceDeps{
			RoleService:           accessRoleService,
			ResourceService:       resourceService,
			ActionService:         actionService,
			PermissionService:     permissionService,
			RolePermissionService: rolePermissionService,
			AccessMemberService:   accessMemberService,
			BaseService:           baseService,
		},
	)

	baseManagementService := services.NewBaseManagementService(
		dbService,
		baseService,
		tableManagementService,
		modelService,
		assetManagementService,
	)

	importService := services.NewImportService(tableManagementService, baseManagementService, antivirusProvider)
	baseTransferService := services.NewBaseTransferService(baseManagementService, tableManagementService, primaryKeyService, storageProvider, assetManagementService, tableConstraintService, automationService)

	// Create workspaceManagementService first (no circular dependency needed here)
	workspaceManagementService := services.NewWorkspaceManagementService(
		dbService,
		workspaceService,
		workspaceMemberService,
		baseManagementService,
		tableManagementService,
		rbacManagementService,
	)

	userManagementService := services.NewUserManagementService(
		dbService,
		userService,
		assetManagementService,
		userResetTokenService,
		workspaceManagementService, // Now pass the actual service
		rbacManagementService,
		authProvider,
	)

	authService := services.NewAuthManagementService(
		cfg.TemporaryAddedUserPassword,
		dbService,
		services.AuthManagementServiceDeps{
			UserManagementService:      userManagementService,
			WorkspaceManagementService: workspaceManagementService,
			UserResetTokenService:      userResetTokenService,
			RBACManagementService:      rbacManagementService,
		},
		services.AuthManagementProviderDeps{
			OTPProviderService:   otpProvider,
			EmailTemplateService: emailTemplateService,
			EmailProviderService: emailProvider,
			AuthProviderService:  authProvider,
		},
	)

	organizationService := services.NewOrganizationService(dbService)
	baseAPIService := platform.NewBaseAPIService(dbService)

	// Base public API (/api/v1/{bs}). Keys and access rules are checked by developerService, set below.
	recordWriter, ok := tableManagementService.(platform.RecordWriter)
	if !ok {
		return nil, fmt.Errorf("table management service does not support public API writes")
	}
	publicAPI := platform.NewAPI(dbService.DB, appConstant.MasterDatabase, recordWriter, cfg.PublicAPI.LimitBase).
		WithLimits(platform.Limits{Visitor: cfg.PublicAPI.LimitVisitor, User: cfg.PublicAPI.LimitUser, Key: cfg.PublicAPI.LimitKey}).
		WithSchemaServices(platform.SchemaServices{
			Tables:      tableManagementService,
			Constraints: tableConstraintService,
			PrimaryKeys: primaryKeyService,
		}).
		WithSchemaWritesDisabled(cfg.PublicAPI.SchemaWritesDisabled).
		WithStorage(storageProvider, antivirusProvider).
		WithFileLinks(fileLinks)
	logShipper, err := configurePublicAPILog(publicAPI, cfg)
	if err != nil {
		return nil, err
	}
	publicAPI.StartBackground(context.Background())

	// Initialize handlers
	authHandler := handlers.NewAuthHandler(authService, workspaceManagementService, baseManagementService)
	workspaceHandler := handlers.NewWorkspaceHandler(workspaceManagementService, authService)
	baseHandler := handlers.NewBaseHandler(baseManagementService)
	filesHandler := handlers.NewFilesHandler(assetService, storageProvider, fileLinks, appConstant.MasterDatabase)
	assetHandler := handlers.NewAssetsHandler(assetManagementService)
	tableHandler := handlers.NewTableHandler(tableManagementService, importService)
	userHandler := handlers.NewUserHandler(userManagementService)
	roleHandler := handlers.NewRoleHandler(services.NewCustomRoleService(dbService))
	organizationHandler := handlers.NewOrganizationHandler(organizationService)
	automationHandler := handlers.NewAutomationHandler(automationService)
	tableConstraintHandler := handlers.NewTableConstraintHandler(tableConstraintService)
	primaryKeyHandler := handlers.NewPrimaryKeyHandler(primaryKeyService)
	// Reading the API logs only needs LOG_SERVICE_URL; it does not depend on the API itself
	logQuery := logquery.New(logquery.Config{URL: cfg.PublicAPI.LogServiceURL, APIKey: cfg.PublicAPI.LogServiceAPIKey})
	baseAPILogsHandler := handlers.NewBaseAPILogsHandler(services.NewBaseAPILogService(baseAPIService, logQuery))
	// App login (sereni-auth): with no SERENI_AUTH_SVC_URL the API cannot be turned on; status still works
	sereniAuthTimeout, _ := time.ParseDuration(cfg.SereniAuth.Timeout)
	sereniAuth := sereniauth.New(sereniauth.Config{
		URL:        cfg.SereniAuth.URL,
		Credential: cfg.SereniAuth.ServiceCredential,
		Timeout:    sereniAuthTimeout,
	})
	developerService := appauth.NewDeveloper(dbService.DB, sereniAuth, baseAPIService, emailProvider)
	// Deleting a workspace or base deletes its realm or application in sereni-auth (queued, then cleaned up)
	baseHandler.WithAuthCleanup(developerService)
	workspaceHandler.WithAuthCleanup(developerService)
	publicAPI.WithAccess(developerService)
	baseAPIHandler := handlers.NewBaseAPIHandler(baseAPIService).WithAppLogin(developerService).WithDocsLinks(fileLinks)
	serviceCheck := newServiceCheck(cfg)
	appAuthHandler := handlers.NewAppAuthHandler(developerService).WithServiceChecks(serviceCheck)
	auditLog := audit.New(dbService.DB, appConstant.MasterDatabase)
	developerHandler := handlers.NewDeveloperHandler(developerService).WithRecordOwners(publicAPI)
	// The app's own record writes check app users in user fields with the same service
	if s, ok := tableManagementService.(interface {
		SetPeopleChecker(tableServices.PeopleChecker)
	}); ok {
		s.SetPeopleChecker(developerService)
	}
	// Exports with data run in the background; the finished zip is kept for a while in the storage service (or a local
	// folder) and emailed to the user
	var exportFiles services.TransferFileStore = services.NewStorageTransferFileStore(storageProvider)
	if cfg.Transfer.Storage == "local" {
		exportFiles = services.NewLocalTransferFileStore(cfg.Transfer.Dir)
	}
	transferJobService := services.NewBaseTransferJobService(
		dbService,
		exportFiles,
		baseTransferService,
		baseManagementService,
		emailProvider,
		func(ctx context.Context, schema, userID string) (string, error) {
			user, err := userManagementService.GetUserByID(ctx, schema, userID)
			return user.Email, err
		},
		services.TransferJobSettings{
			TTL:                 time.Duration(cfg.Transfer.TTLMinutes) * time.Minute,
			MaxPerUser:          cfg.Transfer.MaxPerUser,
			DownloadURLTemplate: cfg.Transfer.DownloadURL,
		},
	)
	baseTransferHandler := handlers.NewBaseTransferHandlerWithJobs(baseTransferService, transferJobService)

	handlerGroups := router.Handlers{
		Auth:            authHandler,
		Workspace:       workspaceHandler,
		Base:            baseHandler,
		Asset:           assetHandler,
		Table:           tableHandler,
		User:            userHandler,
		Role:            roleHandler,
		Organization:    organizationHandler,
		Automation:      automationHandler,
		TableConstraint: tableConstraintHandler,
		PrimaryKey:      primaryKeyHandler,
		BaseAPI:         baseAPIHandler,
		BaseAPILogs:     baseAPILogsHandler,
		AppAuth:         appAuthHandler,
		Developer:       developerHandler,
		Files:           filesHandler,
		PublicAPI:       publicAPI,
		BaseTransfer:    baseTransferHandler,
	}

	middlewareGroups := router.Middlewares{
		Audit:                   auditLog,
		CORS:                    middleware.CORS,
		RequestLogger:           middleware.RequestLogger,
		DatabaseQueryLogger:     middleware.DatabaseQueryLogger,
		RequestSizeLimit:        middleware.RequestSizeLimit,
		AuthMiddleware:          func() gin.HandlerFunc { return middleware.AuthMiddleware(authProvider, userManagementService) },
		FileSizeLimitMiddleware: middleware.FileSizeLimitMiddleware,
		ScopeHeaderMiddleware:   func(scope string) gin.HandlerFunc { return middleware.ScopeHeaderMiddleware(scope) },
		WorkspaceAndBaseAccessValidationMiddleware: func(allowedAccess []string) gin.HandlerFunc {
			return middleware.WorkspaceAndBaseAccessValidationMiddleware(workspaceMemberService, allowedAccess)
		},
		AccessMemberService: accessMemberService,
		FileLinks:           func() gin.HandlerFunc { return middleware.FileLinks(fileLinks) },
		// Resolve tables, columns, views and access rows to the base/workspace that owns them,
		// for object-level authorization. Columns and views resolve through their table, whose
		// base is authoritative, rather than their own client-supplied base_id.
		ScopeLookups: middleware.ScopeLookups{
			BaseWorkspace: func(ctx context.Context, schema, baseID string) (string, error) {
				base, err := baseService.GetBaseByID(ctx, schema, baseID)
				return base.WorkspaceID, err
			},
			ModelBase: func(ctx context.Context, schema, modelID string) (string, error) {
				model, err := modelService.GetModelByID(ctx, schema, modelID)
				return model.BaseID.String(), err
			},
			ColumnModel: func(ctx context.Context, schema, columnID string) (string, error) {
				column, err := columnService.GetColumnByID(ctx, schema, columnID)
				return column.ModelID, err
			},
			ViewModel: func(ctx context.Context, schema, viewID string) (string, error) {
				view, err := viewService.GetViewByID(ctx, schema, viewID)
				return view.ModelID, err
			},
			AccessMember: func(_ context.Context, schema, id string) (dto.AccessMemberDTO, error) {
				return rbac.GetAccessMemberByID(dbService, schema, id)
			},
		},
	}

	r := router.Setup(cfg, handlerGroups, middlewareGroups)

	// Create server
	server := &http.Server{
		Addr:         fmt.Sprintf("%s:%s", cfg.Server.Host, cfg.Server.Port),
		Handler:      router.TrimTrailingSlash(r),
		ReadTimeout:  time.Duration(cfg.Server.ReadTimeout) * time.Second,
		WriteTimeout: time.Duration(cfg.Server.WriteTimeout) * time.Second,
		// MaxHeaderBytes: 100 << 20, // 100MB
	}

	return &App{
		config:       cfg,
		server:       server,
		router:       r,
		authProvider: authProvider,
		dbService:    dbService,
		publicAPI:    publicAPI,
		appLogin:     developerService,
		emails:       emailProvider,
		outboxDB:     outboxDB,
		logShipper:   logShipper,
		auditLog:     auditLog,
		serviceCheck: serviceCheck,
	}, nil
}

// openOutboxDatabase returns the database of the email outbox: the main one, or the server of
// EMAIL_OUTBOX_DATABASE_URL. When that can't be reached SereniBase does not start: using the main database
// instead would split the emails between two places.
func openOutboxDatabase(cfg *config.Config, main *pkg.DatabaseService) (*pkg.DatabaseService, error) {
	url := strings.TrimSpace(cfg.Email.OutboxDatabaseURL)
	if url == "" {
		return main, nil
	}
	db, err := pkg.NewDatabaseServiceWithInit(&dbConfig.Config{Database: dbConfig.DatabaseConfig{Driver: "postgres", URL: url}})
	if err != nil {
		return nil, fmt.Errorf("cannot connect to EMAIL_OUTBOX_DATABASE_URL: %w", err)
	}
	return db, nil
}

// configurePublicAPILog sets up the access log of the public API from the PUBLIC_API_LOG_* and LOG_SERVICE_*
// settings. Every logged request goes to the local log; with LOG_SERVICE_URL set it is also queued for
// sereni-log, with bodies as PUBLIC_API_LOG_BODIES says. It returns the shipper to flush at shutdown, or nil.
func configurePublicAPILog(api *platform.API, cfg *config.Config) (*logship.Client, error) {
	pc := cfg.PublicAPI
	var logAll bool
	switch strings.ToLower(strings.TrimSpace(pc.LogMode)) {
	case "", "all":
		logAll = true
	case "errors":
	case "off":
		return nil, nil
	default:
		return nil, fmt.Errorf("PUBLIC_API_LOG_MODE must be all, errors or off, got %q", pc.LogMode)
	}
	sinks := platform.MultiSink{platform.ZerologSink{}}

	var shipper *logship.Client
	if url := strings.TrimSpace(pc.LogServiceURL); url != "" {
		bodies := strings.ToLower(strings.TrimSpace(pc.LogBodies))
		switch bodies {
		case "":
			bodies = platform.BodiesErrors
		case platform.BodiesOff, platform.BodiesErrors, platform.BodiesAll:
		default:
			return nil, fmt.Errorf("PUBLIC_API_LOG_BODIES must be off, errors or all, got %q", pc.LogBodies)
		}
		shipper = logship.New(logship.Config{
			URL:           url,
			APIKey:        pc.LogServiceAPIKey,
			QueueSize:     pc.LogQueueSize,
			BatchSize:     pc.LogBatchSize,
			FlushInterval: time.Duration(pc.LogFlushSeconds) * time.Second,
			OnDrop:        platform.LogShipDropped,
		})
		shipper.Start()
		sinks = append(sinks, platform.LogServiceSink{Shipper: shipper})
		api.WithLogBodies(bodies, pc.LogMaxBodyBytes, splitList(pc.LogRedactFields))
	}
	api.WithLogSink(sinks, cfg.Server.Env, logAll)
	return shipper, nil
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// Shutdown flushes the API platform logs still queued for sereni-log. It waits until ctx is done.
func (a *App) Shutdown(ctx context.Context) error {
	if a.logShipper == nil {
		return nil
	}
	return a.logShipper.Shutdown(ctx)
}

func (a *App) Run() error {
	// Run any pre-server logic, like migrations or initializations
	if a.dbService == nil {
		return fmt.Errorf("database service not initialized")
	}

	runBeforeServer(a.dbService, a.authProvider, a.config)

	if a.emails != nil {
		if err := scripts.CreateEmailOutbox(a.outboxDB, appConstant.MasterDatabase); err != nil {
			return err
		}
		a.emails.Start(emailWorkers)
		defer a.emails.Stop()
	}

	// Idempotency keys of the public API are kept for 24 hours
	if a.publicAPI != nil {
		a.publicAPI.StartIdempotencyCleanup(time.Hour)
		// Files of deleted records, folders and bases
		a.publicAPI.StartStorageCleanup(context.Background(), time.Minute)
	}
	// Bases whose API was turned on before app login came with it
	if a.appLogin != nil {
		go a.appLogin.EnsureLogins(context.Background(), appConstant.MasterDatabase)
		go a.appLogin.ResumeAccessJobs(context.Background(), appConstant.MasterDatabase)
		// Realms and applications of deleted workspaces and bases, also those a failed call left
		go a.appLogin.RunCleanup(context.Background(), appConstant.MasterDatabase)
	}

	if a.auditLog != nil {
		a.auditLog.StartCleanup(context.Background())
	}
	if a.serviceCheck != nil {
		go a.serviceCheck.LogMissing(context.Background(), serviceCheckDelay)
	}

	fmt.Printf("🚀 Serenibase server starting on %s\n", a.server.Addr)
	// fmt.Printf("📚 API Documentation available at http://%s/api/v1/health\n", a.server.Addr)
	// fmt.Printf("🔍 Database introspection: GET /api/v1/schema/tables\n")
	// fmt.Printf("⚡ Advanced querying: POST /api/v1/{table}/query\n")
	// fmt.Printf("🛠️  DDL operations: POST /api/v1/ddl/tables\n")
	// fmt.Printf("📊 Analytics: GET /api/v1/analytics/database\n")
	// fmt.Printf("📈 Metrics: GET /metrics\n")
	// fmt.Printf("💾 Export data: GET /api/v1/export/{table}/csv\n")
	// fmt.Printf("🔧 Health checks: GET /health, /ready, /live\n")

	// Start the server. On SIGINT or SIGTERM stop taking requests, then flush the logs still queued for
	// sereni-log, each with a short deadline.
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	serverErr := make(chan error, 1)
	go func() { serverErr <- a.server.ListenAndServe() }()

	select {
	case err := <-serverErr:
		a.flushLogs()
		return err
	case <-stop.Done():
		ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if err := a.server.Shutdown(ctx); err != nil {
			logger.Get().Warn().Err(err).Msg("server did not stop cleanly")
		}
		a.flushLogs()
		return nil
	}
}

// flushLogs sends the API platform logs still queued for sereni-log, waiting up to 5 seconds
func (a *App) flushLogs() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Shutdown(ctx); err != nil {
		logger.Get().Warn().Err(err).Msg("API logs were not all sent before shutdown")
	}
}

func runBeforeServer(repo *pkg.DatabaseService, authProvider auth.AuthProvider, cfg *config.Config) {
	fmt.Println("Running script before Gin server starts...")

	// Your custom logic like DB connection, migration, etc.
	scripts.CreateMasterSchema(repo) // Example: Create database schema

	if err := scripts.CreateDefaultRBAC(repo); err != nil {
		fmt.Printf("⚠ Warning: Default RBAC creation failed: %v\n", err)
	}
	// Register predefined owner from configuration
	if err := scripts.RegisterOwner(repo, authProvider, cfg); err != nil {
		fmt.Printf("⚠ Warning: Owner registration failed: %v\n", err)
	}
	// Bases of these workspaces get the public API turned on
	if cfg.PublicAPI.SeedWorkspaces != "" {
		scripts.SeedAPIBases(repo, cfg.PublicAPI.SeedWorkspaces)
	}
}

// Router exposes the Gin engine so that callers can modify or augment routes.
func (a *App) Router() *gin.Engine {
	return a.router
}
