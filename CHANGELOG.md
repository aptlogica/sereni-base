# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added – app user roles that can manage app users
- Roles & rules: a custom role can be allowed to manage the base's app users (`manage_users` in `PATCH /api/v1/base/{id}/app-roles/{name}` and in the roles of `GET …/app-rules`). Off for every role. Its users call `/api/v1/{bs}/users` with the public key and their own access token, so an app needs no server for it. `user_management` must be on for the base.
- They can only invite, can't change their own roles or block themselves, and can't give, take or block roles that allow more than their own. They can't block a user who has a role on another base.
- `GET /auth/permissions` answers `manage_users`.

### Added – app user roles that can manage tables and fields
- Roles & rules: a custom role can be allowed to manage the base (`manage_base` in `PATCH /api/v1/base/{id}/app-roles/{name}` and in the roles of `GET …/app-rules`). Off for every role. Its users call the base management routes with the public key and their own access token. `base_management` must be on for the base.
- It gives no access to records. The audit log has the app user who made a change (`app_user_id`).
- `GET /auth/permissions` answers `manage_base`.

### Added – custom roles with access per table
- `GET`, `POST`, `PUT` and `DELETE /api/v1/workspace/{id}/roles`: owners and co-owners add roles for SereniBase users, with `none`, `read` or `write` for each table and a default for all other tables. A custom role is given on a base like `base-member`, by its name. The default roles keep their permissions and can't be changed.
- Tables with `none` are left out of the lists of tables and views, and their records can't be opened.

### Changed – unique keys and check constraints
- Listing, checking and adding them needs the permission on the table itself. Before, the permission on any table was enough. A request without a valid `model_id` now answers "unauthorized".

### Added – Storage API
- `/api/v1/{bs}/storage/{folder}/{path}`: apps list, download, upload and delete files with a base API key. The Storage API settings and the folder rules of Roles & rules apply, "own files" included. Files are up to 32 MB (the setting allowed 1024 before) and are scanned for viruses. Listed in `/docs`, `/redoc` and `/openapi.json`.
- Deleting a storage folder that has files answers 409 `folder_not_empty` unless `?force=true` is sent. Folders have `file_count`.

### Changed – stored files are private
- Attachments, avatars, covers and form images are served by `GET /api/v1/files/{id}` with a signed link that works for 1 to 2 hours. Before, anyone could read, change and delete every file in the bucket. **Breaking:** direct links to the bucket stop working, so don't save a `url`; use the file's `id`.
- **Back up the database before updating.** Saved links are changed at the first start.
- The "export ready" email links to a page of the web app, where the user logs in to download. **Needs the base-ui with `/exports/:id`.**
- New settings: `STORAGE_API_KEY`, `FILE_LINK_SECRET`, `FILE_PUBLIC_URL`, `TRANSFER_DOWNLOAD_URL`, `STORAGE_MAX_UPLOAD_SIZE_BYTES`. Run setup again, or add them to `.env` by hand.
- The compose files no longer publish ports 8083 and 9000, and the RustFS console (9001) is for the server itself only. `rustfs-init` removes the bucket's public policy. With AWS S3, check the bucket's policy yourself.
- `nginx.conf` takes uploads up to 40 MB.

### Added – names instead of user IDs in the Developer section
- API keys answer with `created_by_name`, and the base API's feature settings with `enabled_by_name`: the user's current name, looked up for every answer. `created_by` and `enabled_by` are still the user ID.

### Added – add several app users at once
- `POST /api/v1/workspace/{id}/app-users/bulk`: invite up to 50 emails, or add them with one password, with the same roles and apps. The answer has a result per email, and one that fails doesn't stop the others.

### Added – manage app users from a server
- `/api/v1/{bs}/users`: add (with roles, by password or invite), list and get the base's app users, set their roles on the base, block and unblock them. Off by default: turn on `user_management` (`PATCH /base/{id}/api/settings`) and use a secret key made with `users_manage`. Existing keys don't get the permission.
- **Block and unblock work on every base of the workspace**, because the account is shared; the answer says so in `warning`.
- Setting a user's roles gives the new roles before taking the old ones, so a refused role no longer leaves the user without any. Adding a user whose roles can't be given no longer leaves an account behind.

### Added – reliable emails
- Emails are saved in a new table `email_outbox` and sent by workers, so a restart or an email-service outage no longer loses them. Failed attempts are repeated after 1, 5, 15 and 60 minutes. `EMAIL_OUTBOX_DATABASE_URL` puts the table on another database. With several servers, each email is sent once.
- `EMAIL_API_KEY`, sent to email-service as `X-API-Key`; setup generates it. `docker-compose.all.yaml` no longer publishes port 8082.
- `EMAIL_SMTP_TLS_MODE` (`starttls`, or `implicit` for port 465) and `EMAIL_FROM_NAME`.
- Login settings: `verify_invited_users`, `invite_link_days`, `verify_link_days` and `reset_link_hours`. Templates can use `{{expires_in}}`. **Needs sereni-auth with `verify_email` and `ttl_seconds`: update it before SereniBase.**
- App users: `pending_reason` (`invite` or `signup`) and `last_email` (`queued`, `sent` or `failed`).
- `POST /api/v1/user/resend-invite` (owner, co-owner) sends a pending workspace member a new invitation.

### Fixed – emails
- The sender name of Login settings is used, and the welcome email is sent once an app user confirms their email, or when they are added with a password (the email doesn't contain it).
- User records, with password hashes, are no longer printed to the server log at login.
- Names are escaped in email bodies: a sign-up could put links or HTML in an email.
- Workspace member emails state the real lifetime of their link: invitations 3 days, password resets 1 hour.

### Removed
- MailHog from the setup scripts. Its container was already gone, so choosing it meant no email was sent.

### Added – the base API checks keys and rules, and signs app users in
- Every `/api/v1/{bs}` route except the docs pages needs an API key (`X-Api-Key`). Public keys are limited by Roles & rules, as Anonymous or as the user of `Authorization: Bearer`; secret keys are not. Base management needs a secret key with schema changes. `expand` and linked-field filters check the linked table too. Rules for own rows only are refused (403) until rows have an owner.
- App login at `/api/v1/{bs}/auth/…`: signup, login, refresh, logout, userinfo, user-profile, forgot-password, resend-verification, password, verify-email. No separate switch: turning the base API on sets app login up, and bases turned on earlier are set up at server start. Listed in `/docs`, `/redoc` and `/openapi.json`.
- Code flow: [docs/developer-section/11-request-check.md](docs/developer-section/11-request-check.md).

### Removed
- `PUBLIC_API_OPEN_ACCESS`. The base API is always served, in production too, and always checked. **Breaking:** callers that sent no key now get `401`.

### Added – app login with SERENI-AUTH (Developer › Overview)
- `internal/providers/sereniauth`: Admin API client of sereni-auth (create and restore realm, create application, application roles, bulk grants). Sends `SERENI_AUTH_SERVICE_CREDENTIAL` as `Authorization: Bearer`; maps `{error:{code,message,reason}}` answers to `*sereniauth.APIError`, and 401, 5xx and transport failures to `ErrUnavailable` or `ErrTimeout`.
- New config `SERENI_AUTH_SVC_URL`, `SERENI_AUTH_SERVICE_CREDENTIAL`, `SERENI_AUTH_TIMEOUT` (default `2s`; bulk grant calls get 30s). Empty URL or credential: the API cannot be turned on, everything else works.
- Master-schema tables `workspace_auth_realm` (one realm per workspace, named by a new `ws_` public ID), `workspace_auth_settings`, `base_auth_app` (the base's application, `client_id` = its `bs_` ID, with `grants_state` and `synced_tables`) and `base_auth_settings`.
- `internal/services/appauth` and routes, owners and co-owners only:
  - `GET /api/v1/base/{id}/app-auth`: the Overview switch (`off`, `enabling`, `on`, `failed`), the base's public ID, the workspace's app login, grants in step or pending per table, the setup checklist and warnings.
  - `POST /api/v1/base/{id}/app-auth`: turns the API on with app login. Creates the workspace's realm if needed (realm_exists is fine, realm_pending_deletion is restored), turns the base API on, registers the application with token contents carrying no roles and no grants, creates the built-in roles `anonymous` and `authenticated`, and bulk-creates `base:read` plus `<db_name>:read`, `:read.own`, `:write`, `:write.own` for every table, held by no role. Safe to repeat. If the application step fails, the base API is turned back off.
  - `DELETE /api/v1/base/{id}/app-auth`: turns the base API off and keeps realm, application, roles and grants.
  - `POST /api/v1/base/{id}/app-auth/sync`: syncs grants again and deletes (with `force`) those of deleted tables. Tables that fail stay pending.
- `BaseAPIService.Disable`, and `platform.NewPrefixedPublicID` for `ws_` IDs.
- Response codes `APA_1001`–`APA_1005` and `APA_SUCCESS_2001`–`2004`.
- Code flow: [docs/developer-section/01-overview-app-auth.md](docs/developer-section/01-overview-app-auth.md).

### Added – SERENI-AUTH in the local stack
- `make setup` now also clones sereni-auth-provider into `services/sereni-auth` (`build/scripts/services.list`, branch `grants-improvements`: it has the user profile and token contents sereni-base uses).
- `docker-compose.all.yaml` runs it as `sereni-auth`, `sereni-auth-keycloak`, `sereni-auth-keycloak-init` and `sereni-auth-postgres`. The `serenibase` container reaches it at `SERENI_AUTH_INTERNAL_URL` (default `http://sereni-auth:8081`), so app login works without manual steps.
- `build/scripts/sereni-auth-secrets.ps1` and `.sh` generate the stack's six secrets once (setup.ps1, setup.sh, setup.bat and setup-y.bat call it). The `SERENI_AUTH_*` variables are in every env template. See docs/ENVIRONMENT_VARIABLES.md.

### Added – Developer section, screens 2 to 9
- Admin API of sereni-auth in `internal/providers/sereniauth/admin.go`: realm read and settings, application roles (list, rename, delete) and their grants (list, add, remove), users (list, create or invite, get, change, delete, disable, enable, activate, one-time tokens, sessions, sign out everywhere), user roles (list, assign, unassign) and `verify-token`. `APIError` now carries `error.details`; GET calls are tried once more on an unreachable or timed-out sereni-auth.
- API keys (`/base/{id}/api-keys`, list, create, revoke): public keys (`pk_live_…`, readable again) and secret keys (`sk_live_…`, shown once), stored as SHA-256; expiry 30, 90, 365 days or never; secret keys can be allowed schema changes. `api_tokens` gains `kind`, `revoked_at`, `revoked_by`, `public_value` and a unique index on `token_hash`. Turning the API on creates a "Web app" public key when the base has none.
- Login settings: `GET/PATCH /base/{id}/app-auth/settings` (redirect addresses, allowed origins, default roles, "Anonymous rules also apply to signed-in users") and `PATCH /workspace/{id}/app-auth/settings` (sign-up, email verification, password policy, lockout, sessions, devices, token lifetime, sender name, email templates, and the user profile with custom attributes, sent to the realm). New table `auth_email_template`.
- Roles & rules: `GET/PUT /base/{id}/app-rules` (grid of roles × tables and storage folders, cells all/own/none), `POST /base/{id}/app-roles`, `PATCH/DELETE /base/{id}/app-roles/{name}`. Own rows are refused for Anonymous; tables waiting to sync are refused; reading a table also grants `base:read`.
- App users: `GET/POST /workspace/{id}/app-users`, `GET/PATCH/DELETE /workspace/{id}/app-users/{uid}`, `POST /workspace/{id}/app-users/{uid}/{action}` (block, unblock, activate, sign-out, password-reset, resend-invite, resend-verification) and `PUT /base/{id}/app-users/{uid}/roles`. Invites and resets send the workspace's templates by email. The status filter (active, unverified, pending, blocked) is exact.
- Test as user: `POST /base/{id}/app-rules/test` asks sereni-auth's `verify-token` as the user (or Anonymous) and answers allowed or denied, the deciding rule, the rules that would allow it, and up to 5 sample rows.
- Storage API settings: `GET/PATCH /base/{id}/app-storage`, `POST /base/{id}/app-storage/folders`, `DELETE /base/{id}/app-storage/folders/{name}`. New tables `base_storage` and `base_storage_folder`; each folder gets `storage.<folder>:read|read.own|write|write.own` grants through the grant sync.
- Admin swagger (`/swagger/index.html`) regenerated: the Developer routes plus the routes missing from the last generated copy (base API settings and logs, automations, table constraints, primary key, column tools). New `make swagger` target (CONTRIBUTING already pointed to it). Handlers that name `models` or `tenant` types in annotations import them blank so swag can resolve them. Code flow: [docs/developer-section/10-documentation.md](docs/developer-section/10-documentation.md).
- Overview checklist: "Keys made" and "Access rules set" are now computed; the status carries `public_key`.
- Code flows: [docs/developer-section/02-api-keys.md](docs/developer-section/02-api-keys.md) to [09-table-api-access.md](docs/developer-section/09-table-api-access.md).

### Changed
- The `Schema` section is gone from `/docs` and `/redoc`: `GET /tables`, `GET /tables/{table}` and `GET /tables/{table}/columns` are listed under Base management, so only while it is on. The endpoints work as before.
- New table and column DB names drop leading underscores and cap their title part at 47 characters, so a DB name is at most 63 characters and the longest grant name (`<db_name>:write.own`) fits sereni-auth's 100 (security plan D2). Existing names are unchanged; a table whose DB name sereni-auth cannot take is listed on Overview and gets no grants.
- Records are found, updated, deleted, linked and expanded through the table's primary key columns, never through a column named `id`. The default `id` (auto uuid) is only the default key: it can be deleted once it is no longer in the key, while any column in the key stays protected. Every record the app returns carries `row_key`; request fields that carried a row id now take the row key (identical to the old id for the default key).
- API platform: with the default key a record's ID is still `rec_<id>`; with another key it is the row key (the key value for one field, `k1.…` for several). Treat record `id` as an opaque string. `filter[id]` and `sort=id` are only valid on a table that has an `id` column; sorting and paging end on the key columns.
- Changing a table's primary key is refused while the table has link fields; a table always keeps at least one key column. The link database functions take a row key instead of a row id and `link_key_columns` raises for a table without a key.

### Added
- Base management API (`/api/v1/{bs}`): create, rename and delete tables; add, change, delete and reorder columns (with optional per-column constraints and type changes with `dry_run`); list, add, change, check and drop unique and check constraints; show and set the primary key. Off by default per base (`settings` jsonb on `base_api`, owners and co-owners only via `PATCH /api/v1/base/{id}/api/settings`); writes run as the user who turned it on, fall back to the base owner, and are serialised per base. Check conditions are structured JSON compiled to SQL on the server.
- Background refresh of the schema snapshot and OpenAPI spec after schema writes, plus a periodic sweep.
- New API error codes: `in_use`, `forbidden`, `feature_disabled`, `conversion_not_allowed`, `system_column`, `type_not_supported`, `unavailable`.
- Base management routes need no secret key yet, like the rest of the base API (open access, dev only); the secret key check and its error message come with the security work.
- Per-base OpenAPI spec (`/docs`, `/redoc`, `/openapi.json`) lists the base management paths only while the feature is on.

## [0.1.0-beta] - 2026-03-24
### Added
- Initial open-source hygiene files added
- Comprehensive A+ readiness audit compliance
- CODEOWNERS file for branch protection
- Complete test infrastructure with 40+ new test cases
- Security validation and dev container configuration

### Changed
- Project status updated to Beta for public testing

### Note
This is an **active beta version**. APIs and features are subject to change. Please report issues and provide feedback.
