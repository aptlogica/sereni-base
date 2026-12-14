# Developer › Login settings (and 3b, User profile)

Code flow of screens 3 and 3b, backend side. UI: base-ui `docs/developer-section/03-login-settings.md`.

## Two scopes

| Part | Where it is kept | Applies to |
|---|---|---|
| Sign-up, verification, passwords, lockout, sessions, devices, token lifetime, user profile | sereni-auth realm `settings` (PATCH /v1/realms/{realm}) | every base of the workspace (one realm per workspace) |
| Sender name, email templates | `workspace_auth_settings`, `auth_email_template` (SereniBase sends the emails) | every base of the workspace |
| Redirect addresses, allowed origins, default roles, "Anonymous rules also apply to signed-in users" | `base_auth_settings` | this base |

All routes below are owner or co-owner only. Base routes (`/base/{id}/…`) use `NewObjectRoleGuard([owner, co-owner], …, baseParam)`; workspace routes (`/workspace/{id}/…`) use the same guard with `wsParam`. Every route except Logs needs the API on with app login (`AppAuthNotOn`, 409 `APA_1004`, otherwise). Refusals from sereni-auth keep their status, code and message (`authError` in `internal/services/appauth/common.go`); an unreachable sereni-auth is 502 `APA_1003`.

## Routes

| Route | Service |
|---|---|
| `GET /api/v1/base/{id}/app-auth/settings` | `GetLoginSettings` → `{workspace, base}` |
| `PATCH /api/v1/workspace/{id}/app-auth/settings` | `UpdateWorkspaceLoginSettings` |
| `PATCH /api/v1/base/{id}/app-auth/settings` | `UpdateBaseLoginSettings` |

## Read

`GetLoginSettings` reads the realm (`GetRealm`) and maps its settings with `fromRealmSettings`:
`password_policy` `length(n)` → min length, `digits(1)` / `regexPattern(...)` → letter and digit, `lockout` → failed sign-ins,
token and session lifetimes, `session_limit`, and `user_profile`. Templates come from `auth_email_template`, falling back to
`DefaultTemplates` (`custom: false`).

## Save the workspace part

```
PATCH /workspace/{id}/app-auth/settings (only the fields sent change)
└─ UpdateWorkspaceLoginSettings
   ├─ validate: min length 8–128, lockout 0–100, session 1–365 days, devices 0–100, token 1–1440 min, sender ≤ 100 chars,
   │  templates of a known kind (reset → built-in), profile ≤ 50 attributes with valid names ─▶ 400
   ├─ realmPatch → PATCH realm settings FIRST (sereni-auth may refuse, e.g. a bad pattern)
   │    password_policy "length(n)[ and digits(1) and regexPattern(.*[A-Za-z].*)]"
   │    session_limit {max, behavior: terminate_oldest}; user_profile replaces the whole profile
   │    (attributes always sent, [] when none: a removed attribute loses its values)
   └─ then save workspace_auth_settings and auth_email_template
```

## Save the base part

`cleanURLs` keeps http(s) addresses only; origins must have no path; at most 20 each. Default roles must be existing custom
roles of the base. Saving sets `saved_at`, which ticks "Login settings saved" on the Overview checklist.
