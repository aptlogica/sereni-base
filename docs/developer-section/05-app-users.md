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
| `POST /api/v1/workspace/{id}/app-users/bulk` | `CreateUsers`: up to 50 emails, a result per email |
| `GET /api/v1/workspace/{id}/app-users/{uid}?base_id` | `GetUser` (roles on the base, sessions, `last_email`) |
| `PATCH /api/v1/workspace/{id}/app-users/{uid}` | `UpdateUser` |
| `DELETE /api/v1/workspace/{id}/app-users/{uid}` | `DeleteUser` |
| `POST /api/v1/workspace/{id}/app-users/{uid}/{action}` | `UserAction`: block, unblock, activate, sign-out, password-reset, resend-invite, resend-verification |
| `PUT /api/v1/base/{id}/app-users/{uid}/roles` `{roles}` | `SetUserRoles` (the full list; diffed into assign/unassign) |

A `base_id` must belong to the workspace (400 `base_not_in_workspace`).

## Status

| Status | sereni-auth user |
|---|---|
| active | enabled |
| pending | disabled, `pending_activation` (`pending_reason`: `invite` or `signup`; missing for users made before sereni-auth kept it) |
| blocked | disabled |

Whether the email is confirmed is separate: `email_verified`, the "Email verified" column. It doesn't stop a sign-in.

sereni-auth filters on `enabled` only, so `ListUsers` asks for enabled (active) or disabled (pending, blocked)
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
   ├─ password: SetEmailVerified when verify_added_users is on; if it or the roles fail, the account is removed again
   ├─ password: email "welcome" template, without the password
   └─ invite: email "invite" template with {{link}} = redirect address ?token=…&type=invite. If it can't be queued the user is still
      returned, with last_email.status "failed"
```

Actions that send email (password-reset, resend-invite, resend-verification) issue a one-time token
(`IssueOneTimeToken`) and send the matching template through the same link builder. An email that can't be queued is 503
`email_not_sent`; a user without an address is 400 `no_email`. `last_email` is `{kind, status, at}` of the newest email to the
user: `queued`, `sent` (email-service accepted it) or `failed`. Block disables and signs out;
sign-out ends every session (`LogoutUser`).

## Add several

`POST /workspace/{id}/app-users/bulk {emails, password | invite, base_id | base_ids, roles, attributes, link_base_id}` →
`CreateUsers` in `users_bulk.go`, which runs `CreateUser` per email, 5 at a time. Everything but the email is the same for all;
there are no names, so a workspace that requires a first or last name can't use it.

- The answer is 200 with `added` and a result per email, in the order sent: `added`, `exists` or `failed` with `code` and `message`.
  `email_failed` means the user was added but the invite or welcome email could not be queued.
- The whole call is refused only for what is wrong for everybody, such as no emails, more than 50 or no password.
- Repeated emails count once, whatever their case.
- After 12 seconds no new users are started, because the server and nginx end a request after 30. The emails left are `failed`
  with `not_tried`. The dashboard sends 10 at a time.
- Sending the list again is safe: users who were added answer `exists`.

## From a customer's server: /api/v1/{bs}/users

`internal/platform/users.go` (routes, key and switch) → `internal/services/appauth/api_users.go`. Off until `user_management` is on in `base_api.settings`; needs a secret key with the `users:manage` scope, or a user whose role holds `base:users` (below).

- The key belongs to one base, the accounts to the workspace. Every call looks only at users with a role on the key's base; others are 404. `PUT /users/{uid}/roles` is the exception: it can give the first role, by ID.
- Roles change on this base only. Block and unblock change the account, so they work on every base of the workspace; the answer carries a `warning`.
- sereni-auth's `enable` also activates pending accounts, so pending users are refused (409) instead of skipping the invite or the email check.
- sereni-auth can't filter users by role: pages are narrowed after reading, so a page can be short while `has_more` is true.
- `POST /users` runs `CreateUser`, with the roles checked first; no `roles` means the base's default roles. If giving the roles fails, the new account is removed, so the call can be repeated.
- `/auth/signup` refuses a role: it is called with the public key, so anyone could choose `admin`.
- Not in the API: edit, delete.

### Signed-in managers

"Can manage app users" of a custom role (see [04-roles-rules.md](04-roles-rules.md)) opens the same routes to its users, with the public key and their token. `requireUsersAccess` → `AuthorizeUsers`; every change → `CheckUserChange` (`internal/services/appauth/user_managers.go`) first. A secret key acts for the owner and skips it. All refusals are 403 `forbidden`:

- They can only invite (`"invite": true`), not choose a password for someone.
- They can't change their own roles or block themselves.
- They can only give and take roles that allow no more than their own roles do.
- They can't block a user whose roles allow more than theirs, or who also has a role on another base.
- Reading is not limited: they see every user with a role on the base.
