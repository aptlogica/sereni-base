# Developer › App users

Code flow of screen 5, backend side. UI: base-ui `docs/developer-section/05-app-users.md`.

App users live in the workspace's realm: one account for every base of the workspace. Roles are per base (application roles
of the base's client).

All routes below are owner or co-owner only. Base routes (`/base/{id}/…`) use `NewObjectRoleGuard([owner, co-owner], …, baseParam)`; workspace routes (`/workspace/{id}/…`) use the same guard with `wsParam`. Every route except Logs needs the API on with app login (`AppAuthNotOn`, 409 `APA_1004`, otherwise). Refusals from sereni-auth keep their status, code and message (`authError` in `internal/services/appauth/common.go`); an unreachable sereni-auth is 502 `APA_1003`.

## Routes

| Route | Service |
|---|---|
| `GET /api/v1/workspace/{id}/app-users?base_id&search&status&page&page_size` | `ListUsers` |
| `POST /api/v1/workspace/{id}/app-users` | `CreateUser` |
| `GET /api/v1/workspace/{id}/app-users/{uid}?base_id` | `GetUser` (roles on the base, sessions, `last_email`) |
| `PATCH /api/v1/workspace/{id}/app-users/{uid}` | `UpdateUser` |
| `DELETE /api/v1/workspace/{id}/app-users/{uid}` | `DeleteUser` |
| `POST /api/v1/workspace/{id}/app-users/{uid}/{action}` | `UserAction`: block, unblock, activate, sign-out, password-reset, resend-invite, resend-verification |
| `PUT /api/v1/base/{id}/app-users/{uid}/roles` `{roles}` | `SetUserRoles` (the full list; diffed into assign/unassign) |

A `base_id` must belong to the workspace (400 `base_not_in_workspace`).

## Status

| Status | sereni-auth user |
|---|---|
| active | enabled, email verified |
| unverified | enabled, email not verified |
| pending | disabled, `pending_activation` (`pending_reason`: `invite` or `signup`; missing for users made before sereni-auth kept it) |
| blocked | disabled |

sereni-auth filters on `enabled` only, so `ListUsers` asks for enabled (active, unverified) or disabled (pending, blocked)
users and narrows the page to the exact status. A filtered page can hold fewer than `page_size` users while `has_more` is true.
Roles of each listed user are fetched concurrently when `base_id` is given.

## Add or invite

```
POST /workspace/{id}/app-users {email, names, attributes, password | invite, base_id, roles}
└─ CreateUser
   ├─ invite needs a redirect address on the base (409 no_redirect_address) and a mailer (503 email_not_configured)
   ├─ username = email, lower-cased; sereni-auth checks required attributes (400 missing_required_attribute)
   ├─ CreateUser in the realm (409 user_exists); invite sends verify_email and ttl_seconds from
   │  the Emails settings and answers set_password_token
   ├─ AssignApplicationRoles on the base's client
   └─ invite: email "invite" template with {{link}} = redirect address ?token=…&type=invite. If it can't be queued the user is still
      returned, with last_email.status "failed"
```

Actions that send email (password-reset, resend-invite, resend-verification) issue a one-time token
(`IssueOneTimeToken`) and send the matching template through the same link builder. An email that can't be queued is 503
`email_not_sent`; a user without an address is 400 `no_email`. `last_email` is `{kind, status, at}` of the newest email to the
user: `queued`, `sent` (email-service accepted it) or `failed`. Block disables and signs out;
sign-out ends every session (`LogoutUser`).
