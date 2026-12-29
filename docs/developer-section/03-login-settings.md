# Developer › Login settings (and 3b, User profile)

Code flow of screens 3 and 3b, backend side. UI: base-ui `docs/developer-section/03-login-settings.md`.

## Two scopes

| Part | Where it is kept | Applies to |
|---|---|---|
| Sign-up, verification, passwords, lockout, sessions, devices, token lifetime, user profile | sereni-auth realm `settings` (PATCH /v1/realms/{realm}) | every base of the workspace (one realm per workspace) |
| Sender name, email templates, "Mark invited users as verified", link lifetimes | `workspace_auth_settings`, `auth_email_template` (SereniBase sends the emails) | every base of the workspace |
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
   │  invite and verification links 1–30 days, reset links 1–72 hours (invalid_link_lifetime),
   │  templates of a known kind (reset → built-in), profile ≤ 50 attributes with valid names ─▶ 400
   ├─ realmPatch → PATCH realm settings FIRST (sereni-auth may refuse, e.g. a bad pattern)
   │    password_policy "length(n)[ and digits(1) and regexPattern(.*[A-Za-z].*)]"
   │    session_limit {max, behavior: terminate_oldest}; user_profile replaces the whole profile
   │    (attributes always sent, [] when none: a removed attribute loses its values)
   └─ then save workspace_auth_settings and auth_email_template
```

## Emails

| Setting | Field | Default | Used for |
|---|---|---|---|
| Sender name | `sender_name` | empty (`EMAIL_FROM_NAME`) | `from_name` of every app user email |
| Mark invited users as verified | `verify_invited_users` | on | `verify_email` of the invite's token: opening the link proves the address |
| Mark added users as verified | `verify_added_users` | on | a user added with a password, on App users or with `POST /users`, gets `email_verified: true`. Off: they stay not verified until they open a verification email |
| Invite link lifetime | `invite_link_days` | 7 days | `ttl_seconds` of the token, and `{{expires_in}}` |
| Verification link lifetime | `verify_link_days` | 7 days | same |
| Reset link lifetime | `reset_link_hours` | 1 hour | same |

`workspaceSettings` returns the defaults only when the workspace has no row; a failed read is an error. `sendEmail` fills in
`{{link}}`, `{{workspace}}`, `{{first_name}}` and `{{expires_in}}`: escaped in the body, plain in the subject. The "welcome"
email goes out once: when `verify-email` answers `activated: true`, or when an owner adds a user with a password (without the
password in it). Invited users get no welcome.

Emails are saved in `email_outbox` (`internal/providers/email/outbox.go`) and sent by 5 workers per server. A failed attempt is
repeated after 1, 5, 15 and 60 minutes, unless the link would expire first or email-service answers 400. The body is emptied once
an email is sent or has failed; rows are deleted after 7 days (sent) or 30 days (failed).

## Save the base part

`cleanURLs` keeps http(s) addresses only; origins must have no path; at most 20 each. `checkRedirects` refuses a new
`http://` redirect address that isn't localhost (`insecure_address`, 400); one that was saved before stays. The first
redirect address is the one emails sent from SereniBase open. An app can ask for another with `redirect_url` on sign-up,
forgot-password and resend-verification; it must equal a saved one (`redirect_not_allowed`, 400).

Allowed origins are enforced on the base API for public keys (`checkOrigin` in `internal/platform/access.go`): an empty list
allows every website, a request without an `Origin` header (servers, phone apps) or from the server's own address passes,
and any other origin that isn't listed is 403 `forbidden`. Default roles must be existing custom
roles of the base. Saving sets `saved_at`, which ticks "Login settings saved" on the Overview checklist.
