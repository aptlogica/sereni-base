// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package config

import (
	"fmt"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

var AppConfig *Config

type Config struct {
	Server                     ServerConfig                     `mapstructure:"server"`
	Auth                       AuthConfig                       `mapstructure:"auth"`
	Email                      EmailConfig                      `mapstructure:"email"`
	Storage                    StorageConfig                    `mapstructure:"storage"`
	FileLink                   FileLinkConfig                   `mapstructure:"file_link"`
	Log                        LogConfig                        `mapstructure:"log"`
	Asset                      AssetConfig                      `mapstructure:"asset"`
	Import                     ImportConfig                     `mapstructure:"import"`
	Transfer                   TransferConfig                   `mapstructure:"transfer"`
	Antivirus                  AntivirusConfig                  `mapstructure:"antivirus"`
	TemporaryAddedUserPassword TemporaryAddedUserPasswordConfig `mapstructure:"temporary_added_user_password"`
	OwnerRegistration          OwnerRegistrationConfig          `mapstructure:"owner_registration"`
	CORS                       CORSConfig                       `mapstructure:"cors"`
	Database                   DatabaseConfig                   `mapstructure:"database"`
	PublicAPI                  PublicAPIConfig                  `mapstructure:"public_api"`
	SereniAuth                 SereniAuthConfig                 `mapstructure:"sereni_auth"`
}

// SereniAuthConfig points at sereni-auth, which holds app users: one realm per workspace, one application per
// base. Empty URL or credential: app login cannot be turned on, everything else works.
type SereniAuthConfig struct {
	URL               string `mapstructure:"url"`                // SERENI_AUTH_SVC_URL, the Admin and Auth APIs
	ServiceCredential string `mapstructure:"service_credential"` // SERENI_AUTH_SERVICE_CREDENTIAL, sent as Bearer
	Timeout           string `mapstructure:"timeout"`            // SERENI_AUTH_TIMEOUT, a Go duration, default 2s
}

type ServerConfig struct {
	Port         string `mapstructure:"port"`
	Host         string `mapstructure:"host"`
	ReadTimeout  int    `mapstructure:"read_timeout"`
	WriteTimeout int    `mapstructure:"write_timeout"`
	Scheme       string `mapstructure:"scheme"` // "http" or "https"
	Env          string `mapstructure:"env"`    // "dev" or "prod"
	Version      string `mapstructure:"version"`
	// TrustedProxies are the comma-separated addresses or CIDR ranges of the proxies in front of the server.
	// Only their X-Forwarded-For is believed; empty: nobody's, and a client is the address it connects from.
	TrustedProxies string `mapstructure:"trusted_proxies"`
	// SwaggerDisabled hides /swagger, the docs of the dashboard's own API. The docs of the bases aren't affected.
	SwaggerDisabled bool `mapstructure:"swagger_disabled"`
	// UserRateLimitPerMinute is how many requests one signed-in SereniBase user may make to the app's own API
	UserRateLimitPerMinute int `mapstructure:"user_rate_limit_per_minute"`
}

type DatabaseConfig struct {
	Host         string `mapstructure:"host"`
	Port         int    `mapstructure:"port"`
	Username     string `mapstructure:"username"`
	Password     string `mapstructure:"password"`
	DatabaseName string `mapstructure:"database_name"`
	SSLMode      string `mapstructure:"ssl_mode"`
	MaxOpenConns int    `mapstructure:"max_open_conns"`
	MaxIdleConns int    `mapstructure:"max_idle_conns"`
	Driver       string `mapstructure:"driver"`
}

type EmailConfig struct {
	URL string `mapstructure:"url"`
	// APIKey is sent to email-service as X-API-Key; the same EMAIL_API_KEY is set there
	APIKey string `mapstructure:"api_key"`
	// OutboxDatabaseURL puts the email_outbox table on another Postgres server; empty uses the main database
	OutboxDatabaseURL string `mapstructure:"outbox_database_url"`
	// SMTPHost     string `mapstructure:"smtp_host"`
	// SMTPPort     string `mapstructure:"smtp_port"`
	// SMTPUsername string `mapstructure:"smtp_username"`
	// SMTPPassword string `mapstructure:"smtp_password"`
	// FromEmail    string `mapstructure:"from_email"`
	// FromName     string `mapstructure:"from_name"`
}

type JWTConfig struct {
	Secret             string `mapstructure:"secret"`
	AccessTokenExpiry  int    `mapstructure:"access_token_expiry"`
	RefreshTokenExpiry int    `mapstructure:"refresh_token_expiry"`
	Issuer             string `mapstructure:"issuer"`
}

type AuthConfig struct {
	URL              string    `mapstructure:"url"` // Kept for backward compat if needed, or remove if unused. User asked to remove social/keycloak.
	ResetPasswordURL string    `mapstructure:"reset_password_url"`
	JWT              JWTConfig `mapstructure:"jwt"`
}

type StorageConfig struct {
	URL string `mapstructure:"url"`
	// APIKey is sent to the storage service as X-API-Key; the same STORAGE_API_KEY is set there
	APIKey string `mapstructure:"api_key"`
}

// FileLinkConfig holds the settings of the links browsers load stored files with
type FileLinkConfig struct {
	Secret string `mapstructure:"secret"`
	// PublicURL is this server's address for browsers, e.g. https://api.example.com. Empty uses the address
	// each request came to.
	PublicURL string `mapstructure:"public_url"`
}

type AntivirusConfig struct {
	URL string `mapstructure:"url"`
}

type LogConfig struct {
	Level      string `mapstructure:"level"`
	File       string `mapstructure:"file"`
	ErrorFile  string `mapstructure:"error_file"`
	MaxSize    int    `mapstructure:"max_size"`
	MaxBackups int    `mapstructure:"max_backups"`
	MaxAge     int    `mapstructure:"max_age"`
	Compress   bool   `mapstructure:"compress"`
}

type AssetConfig struct {
	MaxSize int `mapstructure:"max_size"`
}

// ImportConfig holds upload limits used by the import endpoints
type ImportConfig struct {
	MaxSize int `mapstructure:"max_size"`
}

// TransferConfig holds the settings of background base exports and imports (the old EXPORT_* names still work)
type TransferConfig struct {
	Storage     string `mapstructure:"storage"`
	Dir         string `mapstructure:"dir"`
	TTLMinutes  int    `mapstructure:"ttl_minutes"`
	MaxPerUser  int    `mapstructure:"max_per_user"`
	DownloadURL string `mapstructure:"download_url"`
}

// TemporaryAddedUserPasswordConfig holds config for temporary password assigned to newly added users so they can change it later
type TemporaryAddedUserPasswordConfig struct {
	Value string `mapstructure:"value"`
}

// OwnerRegistrationConfig holds config for pre-registering an owner user
type OwnerRegistrationConfig struct {
	FirstName string `mapstructure:"first_name"`
	LastName  string `mapstructure:"last_name"`
	Email     string `mapstructure:"email"`
	Password  string `mapstructure:"password"`
}

// CORSConfig holds CORS configuration
type CORSConfig struct {
	AllowedOrigins   string `mapstructure:"allowed_origins"`
	AllowedMethods   string `mapstructure:"allowed_methods"`
	AllowedHeaders   string `mapstructure:"allowed_headers"`
	AllowCredentials bool   `mapstructure:"allow_credentials"`
}

// PublicAPIConfig holds the base public API (/api/v1/{bs}) settings
type PublicAPIConfig struct {
	// Requests per minute. Each caller has a limit of their own; LimitBase is a safety limit on all of a
	// base's callers together. 0 takes the default.
	LimitVisitor int `mapstructure:"limit_visitor"` // not signed in, per IP address
	LimitUser    int `mapstructure:"limit_user"`    // per signed-in app user
	LimitKey     int `mapstructure:"limit_key"`     // per secret key
	LimitBase    int `mapstructure:"limit_base"`
	// SchemaWritesDisabled is the kill switch of base management: on, every schema write through the API
	// answers 403 feature_disabled on every base, whatever the base's own setting says. Reads still work.
	SchemaWritesDisabled bool `mapstructure:"schema_writes_disabled"`
	// Comma-separated workspace slugs whose bases all get the API enabled at startup
	SeedWorkspaces string `mapstructure:"seed_workspaces"`
	// LogMode is "all" (default): every request is logged; "errors": only those that end with status 400 or
	// higher; "off": none
	LogMode string `mapstructure:"log_mode"`

	// Log service (sereni-log). Empty LogServiceURL turns shipping off: only the local log line is written.
	LogServiceURL    string `mapstructure:"log_service_url"`     // including /api/v1, like STORAGE_URL
	LogServiceAPIKey string `mapstructure:"log_service_api_key"` // sent as X-API-Key only when set
	// LogBodies is "errors" (default): request and response bodies are stored only for status 400 and up,
	// "all" or "off"
	LogBodies       string `mapstructure:"log_bodies"`
	LogMaxBodyBytes int    `mapstructure:"log_max_body_bytes"` // cap of one body
	// LogRedactFields are comma-separated field names masked in bodies, added to the built-in secret names
	LogRedactFields string `mapstructure:"log_redact_fields"`
	LogQueueSize    int    `mapstructure:"log_queue_size"`    // entries buffered before dropping
	LogBatchSize    int    `mapstructure:"log_batch_size"`    // entries per push, at most 1000
	LogFlushSeconds int    `mapstructure:"log_flush_seconds"` // longest wait before a partial batch is sent
}

func Load() (*Config, error) {
	// Load .env file
	_ = godotenv.Load()

	// Setup Viper to read from environment variables
	viper.AutomaticEnv()

	// Set environment variable binding prefix
	viper.SetEnvPrefix("")

	// Bind individual environment variables
	// Server Config
	viper.BindEnv("server.port", "SERVER_PORT")
	viper.BindEnv("server.host", "SERVER_HOST")
	viper.BindEnv("server.read_timeout", "SERVER_READ_TIMEOUT")
	viper.BindEnv("server.write_timeout", "SERVER_WRITE_TIMEOUT")
	viper.BindEnv("server.scheme", "SERVER_SCHEME")
	viper.BindEnv("server.env", "SERVER_ENV")
	viper.BindEnv("server.version", "SERVER_VERSION")
	viper.BindEnv("server.trusted_proxies", "TRUSTED_PROXIES")
	viper.BindEnv("server.swagger_disabled", "SWAGGER_DISABLED")
	viper.BindEnv("server.user_rate_limit_per_minute", "USER_RATE_LIMIT_PER_MINUTE")

	// Database Config
	viper.BindEnv("database.host", "DATABASE_HOST")
	viper.BindEnv("database.port", "DATABASE_PORT")
	viper.BindEnv("database.username", "DATABASE_USERNAME")
	viper.BindEnv("database.password", "DATABASE_PASSWORD")
	viper.BindEnv("database.database_name", "DATABASE_NAME")
	viper.BindEnv("database.ssl_mode", "DATABASE_SSL_MODE")
	viper.BindEnv("database.max_open_conns", "DATABASE_MAX_OPEN_CONNS")
	viper.BindEnv("database.max_idle_conns", "DATABASE_MAX_IDLE_CONNS")
	viper.BindEnv("database.driver", "DATABASE_DRIVER")

	// Base export and import jobs
	viper.BindEnv("transfer.max_per_user", "TRANSFER_MAX_PER_USER")
	viper.BindEnv("transfer.ttl_minutes", "TRANSFER_TTL_MINUTES")
	viper.BindEnv("transfer.download_url", "TRANSFER_DOWNLOAD_URL")

	// Auth Config
	viper.BindEnv("auth.url", "AUTH_URL")
	viper.BindEnv("auth.reset_password_url", "AUTH_RESET_PASSWORD_URL")
	viper.BindEnv("auth.jwt.secret", "AUTH_JWT_SECRET")
	viper.BindEnv("auth.jwt.access_token_expiry", "AUTH_JWT_ACCESS_TOKEN_EXPIRY")
	viper.BindEnv("auth.jwt.refresh_token_expiry", "AUTH_JWT_REFRESH_TOKEN_EXPIRY")
	viper.BindEnv("auth.jwt.issuer", "AUTH_JWT_ISSUER")

	// Email Config
	viper.BindEnv("email.url", "EMAIL_URL")
	viper.BindEnv("email.api_key", "EMAIL_API_KEY")
	viper.BindEnv("email.outbox_database_url", "EMAIL_OUTBOX_DATABASE_URL")

	// Antivirus Config
	viper.BindEnv("antivirus.url", "ANTIVIRUS_URL")

	// Storage Config
	viper.BindEnv("storage.url", "STORAGE_URL")
	viper.BindEnv("storage.api_key", "STORAGE_API_KEY")

	// Links to stored files
	viper.BindEnv("file_link.secret", "FILE_LINK_SECRET")
	viper.BindEnv("file_link.public_url", "FILE_PUBLIC_URL")

	// Log Config
	viper.BindEnv("log.level", "LOG_LEVEL")
	viper.BindEnv("log.file", "LOG_FILE")
	viper.BindEnv("log.max_size", "LOG_MAX_SIZE")
	viper.BindEnv("log.max_backups", "LOG_MAX_BACKUPS")
	viper.BindEnv("log.max_age", "LOG_MAX_AGE")
	viper.BindEnv("log.compress", "LOG_COMPRESS")

	// Asset Config
	viper.BindEnv("asset.max_size", "ASSET_MAX_SIZE")
	viper.BindEnv("import.max_size", "IMPORT_MAX_SIZE")

	// Temporary User Password Config
	viper.BindEnv("temporary_added_user_password.value", "TEMPORARY_USER_PASSWORD")

	// Owner Registration Config
	viper.BindEnv("owner_registration.first_name", "OWNER_FIRST_NAME")
	viper.BindEnv("owner_registration.last_name", "OWNER_LAST_NAME")
	viper.BindEnv("owner_registration.email", "OWNER_EMAIL")
	viper.BindEnv("owner_registration.password", "OWNER_PASSWORD")

	// CORS Config
	viper.BindEnv("cors.allowed_origins", "CORS_ALLOWED_ORIGINS")
	viper.BindEnv("cors.allowed_methods", "CORS_ALLOWED_METHODS")
	viper.BindEnv("cors.allowed_headers", "CORS_ALLOWED_HEADERS")
	viper.BindEnv("cors.allow_credentials", "CORS_ALLOW_CREDENTIALS")

	// Public API Config
	viper.BindEnv("public_api.limit_visitor", "PUBLIC_API_LIMIT_VISITOR")
	viper.BindEnv("public_api.limit_user", "PUBLIC_API_LIMIT_USER")
	viper.BindEnv("public_api.limit_key", "PUBLIC_API_LIMIT_KEY")
	viper.BindEnv("public_api.limit_base", "PUBLIC_API_LIMIT_BASE")
	viper.BindEnv("public_api.schema_writes_disabled", "PUBLIC_API_SCHEMA_WRITES_DISABLED")
	viper.BindEnv("public_api.seed_workspaces", "PUBLIC_API_SEED_WORKSPACES")
	viper.BindEnv("public_api.log_mode", "PUBLIC_API_LOG_MODE")
	viper.BindEnv("public_api.log_service_url", "LOG_SERVICE_URL")
	viper.BindEnv("public_api.log_service_api_key", "LOG_SERVICE_API_KEY")
	viper.BindEnv("public_api.log_bodies", "PUBLIC_API_LOG_BODIES")
	viper.BindEnv("public_api.log_max_body_bytes", "PUBLIC_API_LOG_MAX_BODY_BYTES")
	viper.BindEnv("public_api.log_redact_fields", "PUBLIC_API_LOG_REDACT_FIELDS")
	viper.BindEnv("public_api.log_queue_size", "PUBLIC_API_LOG_QUEUE_SIZE")
	viper.BindEnv("public_api.log_batch_size", "PUBLIC_API_LOG_BATCH_SIZE")
	viper.BindEnv("public_api.log_flush_seconds", "PUBLIC_API_LOG_FLUSH_SECONDS")

	// sereni-auth (app login). Not AUTH_*: those belong to the dashboard login.
	viper.BindEnv("sereni_auth.url", "SERENI_AUTH_SVC_URL")
	viper.BindEnv("sereni_auth.service_credential", "SERENI_AUTH_SERVICE_CREDENTIAL")
	viper.BindEnv("sereni_auth.timeout", "SERENI_AUTH_TIMEOUT")

	// Set defaults
	viper.SetDefault("server.port", "8080")
	viper.SetDefault("server.host", "0.0.0.0")
	viper.SetDefault("server.read_timeout", 30)
	viper.SetDefault("server.write_timeout", 30)
	viper.SetDefault("server.scheme", "http")
	viper.SetDefault("server.env", "dev")
	viper.SetDefault("server.version", "dev")
	viper.SetDefault("server.trusted_proxies", "")
	viper.SetDefault("server.user_rate_limit_per_minute", 300)

	viper.SetDefault("database.host", "localhost")
	viper.SetDefault("database.port", "5432")
	viper.SetDefault("database.username", "postgres")
	viper.SetDefault("database.password", "postgres")
	viper.SetDefault("database.database_name", "serenibase")
	viper.SetDefault("database.ssl_mode", "disable")
	viper.SetDefault("database.max_open_conns", 25)
	viper.SetDefault("database.max_idle_conns", 5)
	viper.SetDefault("database.driver", "postgres")

	viper.SetDefault("auth.url", "http://localhost:8081")
	viper.SetDefault("transfer.ttl_minutes", 1440)
	viper.SetDefault("transfer.storage", "storage")
	viper.SetDefault("transfer.max_per_user", 2)
	viper.SetDefault("transfer.download_url", "http://localhost:5050/exports/%s")
	viper.SetDefault("auth.reset_password_url", "http://localhost:5050/reset-password?token=%s")
	viper.SetDefault("auth.jwt.access_token_expiry", 3600)
	viper.SetDefault("auth.jwt.refresh_token_expiry", 86400)
	viper.SetDefault("auth.jwt.secret", "default-secret-change-me")
	viper.SetDefault("auth.jwt.issuer", "serenibase")

	viper.SetDefault("email.url", "http://localhost:8082/api/v1/email")

	viper.SetDefault("storage.driver", "dev")
	viper.SetDefault("storage.dev.path", "./assets")
	viper.SetDefault("storage.RustFS.endpoint", "192.170.1.29:9000")
	viper.SetDefault("storage.RustFS.access_key", "RustFSadmin")
	viper.SetDefault("storage.RustFS.secret_key", "RustFSadmin")
	viper.SetDefault("storage.RustFS.bucket", "serenibase")
	viper.SetDefault("storage.RustFS.use_ssl", false)
	viper.SetDefault("storage.RustFS.region", "us-east-1")
	viper.SetDefault("storage.aws.access_key", "YOUR_AWS_ACCESS_KEY")
	viper.SetDefault("storage.aws.secret_key", "YOUR_AWS_SECRET_KEY")
	viper.SetDefault("storage.aws.bucket", "your-s3-bucket-name")
	viper.SetDefault("storage.aws.region", "us-east-1")
	viper.SetDefault("storage.aws.use_ssl", true)

	viper.SetDefault("log.level", "info")
	viper.SetDefault("log.file", "app.log")
	viper.SetDefault("log.max_size", 50)
	viper.SetDefault("log.max_backups", 10)
	viper.SetDefault("log.max_age", 30)
	viper.SetDefault("log.compress", true)

	viper.SetDefault("asset.max_size", 5242880)
	viper.SetDefault("import.max_size", 26214400)

	viper.SetDefault("antivirus.driver", "clamav")
	viper.SetDefault("antivirus.clamav.address", "192.170.1.77:3310")
	viper.SetDefault("antivirus.clamav.timeout_seconds", 30)

	viper.SetDefault("temporary_added_user_password.value", "FC4i;<S8q?~0")

	viper.SetDefault("owner_registration.first_name", "Admin")
	viper.SetDefault("owner_registration.last_name", "User")
	viper.SetDefault("owner_registration.email", "admin@example.com")
	viper.SetDefault("owner_registration.password", "")

	viper.SetDefault("cors.allowed_origins", "*")
	viper.SetDefault("cors.allowed_methods", "GET,POST,PUT,DELETE,OPTIONS,PATCH")
	viper.SetDefault("cors.allowed_headers", "Content-Type,Content-Length,Accept-Encoding,X-CSRF-Token,Authorization,accept,origin,Cache-Control,X-Requested-With,schema,workspace,base,Idempotency-Key,X-Request-Id")
	viper.SetDefault("cors.allow_credentials", true)

	viper.SetDefault("public_api.limit_visitor", 60)
	viper.SetDefault("public_api.limit_user", 120)
	viper.SetDefault("public_api.limit_key", 600)
	viper.SetDefault("public_api.limit_base", 3000)
	viper.SetDefault("public_api.seed_workspaces", "")
	viper.SetDefault("public_api.log_mode", "all")
	viper.SetDefault("public_api.log_service_url", "")
	viper.SetDefault("public_api.log_service_api_key", "")
	viper.SetDefault("public_api.log_bodies", "errors")
	viper.SetDefault("public_api.log_max_body_bytes", 8192)
	viper.SetDefault("public_api.log_redact_fields", "password,token,secret,authorization,api_key")
	viper.SetDefault("public_api.log_queue_size", 10000)
	viper.SetDefault("public_api.log_batch_size", 500)
	viper.SetDefault("public_api.log_flush_seconds", 2)

	viper.SetDefault("sereni_auth.url", "")
	viper.SetDefault("sereni_auth.service_credential", "")
	viper.SetDefault("sereni_auth.timeout", "2s")

	var config Config
	if err := viper.Unmarshal(&config); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return &config, nil
}
