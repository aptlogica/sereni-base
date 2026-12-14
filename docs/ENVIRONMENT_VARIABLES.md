# Environment Variables Guide

This document categorizes all environment variables in SereniBase into what users need to configure vs what should have sensible defaults.

## 🔧 User-Configurable Variables (Setup Prompts)

These variables SHOULD be prompted during setup:

### Network Configuration
- **PUBLIC_HOST** - The IP/domain where users access the application
  - Examples: `localhost`, `192.168.1.100`, `myapp.example.com`

### Owner/Admin Account
- **OWNER_FIRST_NAME** - First admin user's first name
- **OWNER_LAST_NAME** - First admin user's last name  
- **OWNER_EMAIL** - First admin user's email (login)
- **OWNER_PASSWORD** - First admin user's password

### Optional: Email Configuration (if user wants email features)
- **EMAIL_SMTP_HOST** - SMTP server (e.g., smtp.gmail.com)
- **EMAIL_SMTP_PORT** - SMTP port (e.g., 587)
- **EMAIL_SMTP_USERNAME** - Email username
- **EMAIL_SMTP_PASSWORD** - Email password
- **EMAIL_FROM_EMAIL** - From email address

---

## ⚙️ System Variables (Auto-Configured, No User Input Needed)

These variables should NOT be prompted - they are automatically configured based on PUBLIC_HOST or have sensible defaults:

### Automatically Derived from PUBLIC_HOST
- `AUTH_RESET_PASSWORD_URL=http://${PUBLIC_HOST}:5050/reset-password?token=%s`
- `ANTIVIRUS_ALLOWED_ORIGINS=http://${PUBLIC_HOST}:8080,http://${PUBLIC_HOST}:5050,...`
- `AUTH_ALLOWED_ORIGINS=http://${PUBLIC_HOST}:8080,http://${PUBLIC_HOST}:5050,...`
- `EMAIL_ALLOWED_ORIGIN=http://${PUBLIC_HOST}:8080,http://${PUBLIC_HOST}:5050,...`
- `STORAGE_ALLOWED_ORIGINS=http://${PUBLIC_HOST}:8080,http://${PUBLIC_HOST}:5050,...`
- `BASEUI_VITE_API_BASE_URL=http://${PUBLIC_HOST}:8080`
- `CORS_ALLOWED_ORIGINS=http://${PUBLIC_HOST}:5050,http://${PUBLIC_HOST}:8080,...`

### Server Configuration (Sensible Defaults)
- `SERVER_HOST=0.0.0.0` - Bind to all interfaces
- `SERVER_PORT=8080` - Backend port
- `SERVER_SCHEME=http` - HTTP protocol
- `SERVER_ENV=dev` - Development environment

### Database Configuration (Docker defaults)
- `DATABASE_HOST=postgres` - Docker service name
- `DATABASE_PORT=5432` - PostgreSQL default port
- `DATABASE_USER=postgres` - Default user
- `DATABASE_PASSWORD=postgres` - Default password (should be changed in production)
- `DATABASE_NAME=serenibase` - Database name

### Authentication Service (Internal)
- `AUTH_URL=http://jwt-provider:8081` - Internal Docker network URL
- `AUTH_JWT_SECRET=CHANGE_THIS_TO_A_SECURE_RANDOM_STRING_MIN_32_CHARS` - Should be auto-generated
- `AUTH_PORT=8081`
- `AUTH_HOST=0.0.0.0`

### Email Service (Internal)
- `EMAIL_URL=http://email-service:8082/api/v1/email`
- `EMAIL_HOST=0.0.0.0`
- `EMAIL_PORT=8082`

### Storage Service (Defaults)
- `STORAGE_URL=http://sereni-storage-provider:8083/api/v1`
- `STORAGE_DRIVER=local` - Local filesystem by default
- `STORAGE_DEV_PATH=./uploads`
- All cloud storage settings (AWS, RustFS) - Not needed unless user selects cloud storage

### Antivirus Service (Internal)
- `ANTIVIRUS_URL=http://antivirus-service:8084`
- `ANTIVIRUS_HOST=0.0.0.0`
- `ANTIVIRUS_PORT=8084`
- `ANTIVIRUS_DRIVER=clamav`
- `ANTIVIRUS_CLAMAV_ADDRESS=clamav:3310`

### CORS Configuration (Auto-derived)
- `CORS_ALLOWED_METHODS=GET,POST,PUT,DELETE,OPTIONS,PATCH`
- `CORS_ALLOWED_HEADERS=Content-Type,...`
- `CORS_ALLOW_CREDENTIALS=true`

### Public API (Defaults)
The base public API (`/api/v1/{bs}`), see [API_PLATFORM_FOUNDATION.md](API_PLATFORM_FOUNDATION.md).
- `PUBLIC_API_OPEN_ACCESS=false` - Registers the public API routes **without authentication**. Dev only: the server refuses to start with it on when `SERVER_ENV=prod`
- `PUBLIC_API_RATE_LIMIT_PER_MINUTE=600` - Requests per minute per base
- `PUBLIC_API_SEED_WORKSPACES=` - Comma-separated workspace slugs whose bases all get the API enabled at startup (only when open access is on)
- `PUBLIC_API_LOG_MODE=all` - Access log of public API calls, one line each with the base ID and `request_id`: `all` (default), `errors` (status 400 and up only) or `off`
- `LOG_SERVICE_URL=` - Send the API logs to sereni-log in the background, including `/api/v1`, e.g. `http://sereni-log:8089/api/v1`. Empty: only the local log line is written
- `LOG_SERVICE_API_KEY=` - Sent as `X-API-Key` when set
- `PUBLIC_API_LOG_BODIES=errors` - Bodies sent with the entry: `errors` (status 400 and up, default), `all` or `off`. Secret fields are masked
- `PUBLIC_API_LOG_MAX_BODY_BYTES=8192` - Cap of one body (at most 12288)
- `PUBLIC_API_LOG_REDACT_FIELDS=password,token,secret,authorization,api_key` - Names masked in bodies, added to the built-in list (also `access_key`)
- `PUBLIC_API_LOG_QUEUE_SIZE=10000` - Entries buffered before dropping
- `PUBLIC_API_LOG_BATCH_SIZE=500` - Entries per push, at most 1000
- `PUBLIC_API_LOG_FLUSH_SECONDS=2` - Longest wait before a partial batch is sent
- The `CORS_*` settings don't apply to the public API: `/api/v1/bs_...` is open to every origin.

### App login (SERENI-AUTH)
- `SERENI_AUTH_SVC_URL=http://localhost:8091` - Base URL of sereni-auth's Admin and Auth APIs, without `/v1`, as sereni-base sees it when run with `go run`. Private network only. Empty: app login is off (Developer › Overview says "not configured"; the base API still works)
- `SERENI_AUTH_INTERNAL_URL=http://sereni-auth:8081` - The same, for the `serenibase` container in `docker-compose.all.yaml`, which overrides `SERENI_AUTH_SVC_URL` with it
- `SERENI_AUTH_SERVICE_CREDENTIAL=` - Secret from sereni-auth's `SERVICE_CREDENTIALS` (`label:secret`), sent as `Authorization: Bearer`. Keep it in the secrets store
- `SERENI_AUTH_TIMEOUT=2s` - Deadline of one call (Go duration). Bulk grant calls get 30s
- Not `AUTH_*`: those names belong to the dashboard login (jwt-provider)

#### The sereni-auth stack (`docker-compose.all.yaml`)
`make setup` clones sereni-auth-provider into `services/sereni-auth` (branch in `build/scripts/services.list`). It runs as four services: `sereni-auth`, `sereni-auth-keycloak` (Keycloak 26.8.2), `sereni-auth-keycloak-init` (runs `scripts/bootstrap-keycloak.sh` once per start) and `sereni-auth-postgres` (its own databases `sereni_auth` and `keycloak`, volume `sereni_auth_postgres_data`). Only the variables below are passed to it, because sereni-auth reads generic names (`SERVER_PORT`, `DATABASE_URL`) that `.env` uses for sereni-base.
- `SERENI_AUTH_PORT=8091` - Host port of sereni-auth
- `SERENI_AUTH_KEYCLOAK_CONSOLE_PORT=8281` - Keycloak admin console, bound to 127.0.0.1. Also the token issuer (`KEYCLOAK_PUBLIC_URL`)
- `SERENI_AUTH_KEYCLOAK_ADMIN_USER=admin` - Keycloak console user
- Secrets, filled in once by `build/scripts/sereni-auth-secrets.ps1` / `.sh` (setup runs it; existing values are kept; never printed):
  - `SERENI_AUTH_SERVICE_CREDENTIAL` - sereni-base → sereni-auth; sereni-auth gets it as `SERVICE_CREDENTIALS=primary:<value>`
  - `SERENI_AUTH_KEYCLOAK_CLIENT_SECRET` - sereni-auth → Keycloak (`sereni-auth-admin` client)
  - `SERENI_AUTH_KEYCLOAK_ADMIN_PASSWORD` - Keycloak console
  - `SERENI_AUTH_DB_ROOT_PASSWORD`, `SERENI_AUTH_DB_PASSWORD`, `SERENI_AUTH_KEYCLOAK_DB_PASSWORD` - its Postgres
- The database passwords are fixed when `sereni_auth_postgres_data` is first created. To change them, remove that volume (`docker compose -f docker-compose.all.yaml down -v` drops every volume, app users included).
- `make up` stops with "run setup or build/scripts/sereni-auth-secrets" while `SERENI_AUTH_SERVICE_CREDENTIAL` is empty. Run `make setup` again, or only the secrets script, on an existing `.env`.

### Logging (Defaults)
- `LOG_LEVEL=info`
- `LOG_FILE=app.log`
- `LOG_MAX_SIZE=50`
- `LOG_MAX_BACKUPS=10`
- `LOG_MAX_AGE=30`
- `LOG_COMPRESS=true`

### Assets (Defaults)
- `ASSET_MAX_SIZE=5242880` - 5MB default
- `TEMPORARY_USER_PASSWORD=ChangeMe@123`

---

## 📝 Setup Script Workflow

### Minimal Setup (Recommended)
1. Prompt for **PUBLIC_HOST** (IP/domain)
2. Prompt for **Owner Account** details (first name, last name, email, password)
3. Auto-configure all other variables based on PUBLIC_HOST
4. Start services

### Advanced Setup (Optional)
1. Ask "Do you want to configure email notifications?" (Yes/No)
   - If Yes: Prompt for SMTP settings
   - If No: Skip email configuration
2. Continue with minimal setup

---

## 🔐 Security Recommendations

### Variables that should be auto-generated (not prompted):
- `AUTH_JWT_SECRET` - Generate a secure random 32+ character string
- `DATABASE_PASSWORD` - Generate a random password in production

### Variables that should be changed in production:
- `TEMPORARY_USER_PASSWORD` - Used for new user accounts

### Variables that should NOT be committed:
- `GIT_TOKEN` - Only for development, should be in .gitignore

---

## Example: Simplified Setup Flow

```bash
========================================================================
                     SERENIBASE SETUP WIZARD
========================================================================

Network Configuration
--------------------
Enter your IP address or domain name: 192.168.1.100

Owner Account Setup
------------------
First Name: John
Last Name: Doe
Email: john@example.com
Password: ********

Email Configuration (Optional)
-----------------------------
Configure email notifications? [y/N]: n

========================================================================
Configuring SereniBase with:
  - Public Host: 192.168.1.100
  - Admin Email: john@example.com
  - Email Notifications: Disabled

Starting services...
========================================================================
```

This keeps the setup simple while still allowing advanced users to configure optional features!

