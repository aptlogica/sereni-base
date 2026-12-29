# Developer › Overview: turning the base API on with app login

Code flow of screen 1 of the Developer section, backend side. The UI side is in base-ui, `docs/developer-section/01-overview.md`.

## What it does

An owner or co-owner opens a base's Developer section and turns the API on. One click:

1. Sets up app login for the workspace if no base has it yet. sereni-auth holds app users in **one realm per workspace**, named by the workspace's `ws_` public ID.
2. Turns the base API on (`base_api`, with the base's permanent `bs_` ID).
3. Registers the base as an **application** in that realm, with `client_id` set to the `bs_` ID.
4. Creates the built-in roles `anonymous` and `authenticated`.
5. Creates the grants (access rules) of every table, held by no role, so every table starts locked.

## Routes

All four are owner or co-owner only (`middleware.NewObjectRoleGuard([owner, co-owner], …, baseParam)`): a membership in the base's own workspace, or a system-wide one.

| Route | Handler | Service |
|---|---|---|
| `GET /api/v1/base/{id}/app-auth` | `AppAuthHandler.GetStatus` | `appauth.Service.Status` |
| `POST /api/v1/base/{id}/app-auth` | `AppAuthHandler.Enable` | `appauth.Service.Enable` |
| `DELETE /api/v1/base/{id}/app-auth` | `AppAuthHandler.Disable` | `appauth.Service.Disable` |
| `POST /api/v1/base/{id}/app-auth/sync` | `AppAuthHandler.SyncGrants` | `appauth.Service.SyncGrants` |

Each route answers with `dto.AppAuthStatus`, so the screen redraws from one shape.

## Files

| File | Role |
|---|---|
| `internal/providers/sereniauth/client.go` | Admin API client: `CreateRealm`, `RestoreRealm`, `CreateApplication`, `CreateApplicationRole`, `BulkApplicationGrants`. Sends a Bearer credential and gives each call its own deadline |
| `internal/models/tenant/app_auth.go` | Schemas of `workspace_auth_realm`, `workspace_auth_settings`, `base_auth_app`, `base_auth_settings`, plus status constants |
| `internal/scripts/create_db.go` | Creates the four tables and their CHECK constraints at startup |
| `internal/services/appauth/service.go` | Enable, Disable, SyncGrants, Status, and the checklist |
| `internal/services/appauth/store.go` | SQL for the registry tables. Upserts need `ON CONFLICT`, which the generic table service lacks |
| `internal/services/appauth/grants.go` | Grant names and the routes each one opens |
| `internal/handlers/app_auth.go` | HTTP handlers (swagger annotations) |
| `internal/router/router.go` | Routes and the owner/co-owner guard |
| `internal/app/app.go` | Wiring: config → client → service → handler |
| `internal/utils/response/constants/app_auth.go` | `APA_*` codes. The sentinel errors live in `internal/app-errors` and are mapped in `errorMapping.go` |

## Enable, step by step

```
POST /base/{id}/app-auth
└─ appauth.Enable(schema, baseID, userID)
   ├─ client not configured ─────────────────────────────▶ 503 APA_1001
   ├─ store.base: base title, workspace id and title ─────▶ 404 if missing
   ├─ A. enableRealm
   │   ├─ store.ensureRealm: insert workspace_auth_realm with a new ws_ ID
   │   │   (ON CONFLICT DO NOTHING; a taken ws_ ID is drawn again, 5 tries)
   │   ├─ status already "on" → skip to B
   │   ├─ status = enabling
   │   ├─ sereni-auth POST /v1/realms {realm: ws_…, display_name, settings, token: no roles/grants}
   │   │   409 realm_exists            → fine
   │   │   409 realm_pending_deletion  → POST /v1/realms/{realm}/restore
   │   │   any other failure           → status = failed, last_error ──▶ 502 APA_1002 / APA_1003
   │   ├─ insert workspace_auth_settings (defaults, kept if present)
   │   └─ status = on
   ├─ B. base API
   │   ├─ baseAPI.Get (remember if it was already on)
   │   ├─ baseAPI.Enable → bs_ ID (same ID as before if it was turned on earlier)
   │   ├─ upsert base_auth_app {client_id: bs_…, status: enabling}
   │   ├─ createApplication
   │   │   POST …/applications {client_id, display_name, token: no roles/grants}  409 application_exists → fine
   │   │   POST …/applications/{bs}/roles anonymous, authenticated                409 role_exists → fine
   │   │   failure → base_auth_app failed + last_error; base API turned back off
   │   │             if it was off before ──────────────────▶ 502
   │   ├─ insert base_auth_settings defaults (no default roles, anonymous_for_signed_in = true)
   │   ├─ no public key on the base yet → create one named "Web app" (keys.go), for the Connect snippet
   │   └─ base_auth_app status = on
   ├─ C. syncGrants (failures do not undo B; they leave grants pending)
   └─ Status ─────────────────────────────────────────────▶ 200 APA_SUCCESS_2002
```

Every step is safe to repeat, so "Try again" on the screen calls the same route. Nothing in sereni-auth is ever deleted on failure.

Default realm settings (`appauth.DefaultRealmSettings`) are the ones in the integration guide, section 6.3. They include `user_profile: {attributes: []}`, so sereni-auth's server-wide attribute whitelist never applies to app realms.

## Grant sync

`syncGrants(realm, baseID)`:

1. Reads `base_auth_app.synced_tables`, which lists `{id, resource}` for the tables whose grants sereni-auth has, and the base's current tables (`models`, not deleted).
2. Builds `base:read` plus four grants per table, named from the table's DB name (`alias`), which does not change when the table is renamed:

   | Grant | Routes (relative to `/api/v1/{bs}`) |
   |---|---|
   | `<db>:read`, `<db>:read.own` | `GET /tables/<db>`, `GET …/columns`, `GET …/records`, `GET …/records/{record}`, `* …/records/query`, `* …/records/aggregate` |
   | `<db>:write`, `<db>:write.own` | `POST …/records`, `PATCH …/records`, `PATCH …/records/{record}`, `DELETE …/records/{record}`, `POST …/records/delete` |
   | `base:read` | `GET /tables` |

   `query` and `aggregate` use `*` because sereni-auth knows no `QUERY` method. They are read-only routes.
3. Builds delete lists for tables in `synced_tables` that no longer exist, deleted with `force`.
4. Sends the grants in bulk calls of at most 100 each. A table counts as synced only if all four of its grants succeed. A table whose delete fails stays in `synced_tables`, so the next sync retries it.
5. Saves `grants_state` (`in_step` or `pending`), `synced_tables`, and `last_error`.

Storage folders (`base_storage_folder`) are synced the same way, with id `folder:<name>` and resource `storage.<name>`; see [08-storage-api.md](08-storage-api.md).

A DB name that sereni-auth cannot take (one starting with `_`, or longer than 90 characters) is skipped. Status lists it as `unsupported_tables` with a warning. New DB names can no longer be like this (see `slugify`).

**The request check** ([11-request-check.md](11-request-check.md)): the public API takes a table by its ID or title, not by its DB name, so the check rewrites the request path into this canonical form, `/tables/<db_name>/…`, before asking `verify-token` with `grant-meta`.

## Status

`Status` reads the base, `base_api`, the workspace's realm row, the base's app row, its tables, the number of other bases with the API on, and whether Login settings were saved. From those it builds:

- **state**:
  - `on` when `base_auth_app.status = on` and the base API is on.
  - `enabling` or `failed` from the app row. A realm failure before the app row exists also shows as `failed`.
  - Otherwise `off`.
- **grants**: `pending_tables` are the current tables missing from `synced_tables`.
- **checklist** (the keys the UI renders): `api_on`, `keys_made`, `rules_set`, `grants_in_step`, `login_settings_saved`. `keys_made` is done with at least one active public and one active secret key; `rules_set` with at least one table some role holds a grant on (asked from sereni-auth only while the API is on). The answer also carries `public_key`, the first active public key, for the Connect snippet.
- **warnings** (shown only while on): `grants_pending` for each pending table, and `table_name_unsupported`.

## Disable

`baseAPI.Disable` sets `base_api.enabled = false` and keeps the `bs_` ID. `base_auth_app.status` becomes `off`. The realm, application, roles, grants and settings are all kept, so turning the API on again restores everything.

The public API caches base lookups (`internal/platform/resolve.go`), so a base can keep answering for up to the cache lifetime after it is turned off.

## Errors

| Error | Code | HTTP |
|---|---|---|
| `AppAuthNotConfigured` | `APA_1001` | 503 |
| `AppAuthUnavailable` (sereni-auth unreachable, timed out, 5xx, or our credential refused) | `APA_1002` | 502 |
| `AppAuthEnableFailed` (sereni-auth refused a step; the message says why) | `APA_1003` | 502 |
| `AppAuthNotOn` (sync while off) | `APA_1004` | 409 |
| `WorkspaceAuthPublicIDFailed` | `APA_1005` | 500 |

## Tests

- `tests/providers/sereniauth/client_test.go`: credential header, request bodies, conflict codes, 401 and 5xx, timeout, unreachable, bulk limit.
- `tests/services/appauth/service_test.go`, using sqlmock and a fake sereni-auth:
  - first enable in a workspace
  - realm unreachable
  - realm pending deletion is restored
  - application refused turns the API back off
  - repeat enable
  - not configured
  - sync deletes grants of gone tables and keeps failed tables pending
  - sync while off
  - status with pending and unsupported tables
  - never turned on
  - base not found
- `tests/services/appauth/grants_test.go`: names, routes and the length limit.

## Not in this slice

- Turning app login off for a whole workspace (`/workspace/{id}/app-auth`).
- Delete and rename hooks for workspaces and bases.
- Grants on table create and delete, and the background job for pending grants.
- Audit rows.
- Keys: screen 2, [02-api-keys.md](02-api-keys.md). The other screens: `02` to `09` in this folder.
