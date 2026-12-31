# Developer › The request check and app login

What happens to every request to `/api/v1/{bs}/…`, and the sign-in routes of apps.

## Flow

```
/api/v1/{bs}/…                                   internal/platform/api.go, Register
├─ accessLog → resolveBase → rateLimit
├─ /openapi.json, /docs, /redoc                  open: no key
└─ requireKey (access.go)                        401 unauthorized
   │  key: X-Api-Key, or Bearer pk_/sk_; user token: Authorization: Bearer
   │  appauth.CheckKey: active key of this base; updates last_used_at and usage_count
   ├─ /auth/…            login.go → appauth/signin.go → sereni-auth /v1/realms/{ws}/auth/…
   ├─ base management    requireSchemaAccess: secret key with schema:write, or a user token with a role holding base:manage; then the base's base_management switch, else 403
   ├─ /users…            requireUsersAccess: secret key with users:manage, or a user token with a role holding base:users; then the base's user_management switch, else 403
   └─ tables, records    requireRules
      ├─ secret key: passes
      └─ public key: appauth.Authorize(method, /tables/<db_name>/…)
         ├─ verify-token, grant-meta, with the user's token or as_role anonymous
         ├─ the grant is .own → ask for the grant of all rows; without it only the user's own rows (owner.go)
         └─ refused and signed in, "Anonymous rules also apply to signed-in users" → ask as anonymous
```

- A QUERY request is checked as POST. The record in the path is sent as the word `record`.
- `expand` and a filter such as `Customer.Country` check read access to the linked table (`allowLinkedRead`). Lookups don't: they are fields of the table.
- An invalid or expired user token is always 401. It never falls back to Anonymous.
- If the check can't be made (sereni-auth is down), the answer is 503. Secret keys keep working.
- Calls with a user's token or password don't carry the service credential (`sereniauth/public.go`), so their 401 is about the user.

## App login

There is no switch. `EnsureLogin` sets app login up when the base API is turned on (`POST /base/{id}/api/enable`), and `EnsureLogins` does it at server start for bases turned on earlier. It never turns an API on.

- The email in lower case is the username, as in App users.
- Sign-up gives the base's default roles and emails the verification link. If verification is on and no email can be sent (no redirect address), it is refused before anything is created.
- `forgot-password` and `resend-verification` look the account up after answering, so they don't show which emails have one.
- Sign-in, sign-up and email calls: 20 a minute per base and client address. sereni-auth limits `password` and `verify-email` per address too (10 a minute). It must have SereniBase in its `TRUSTED_PROXIES`, or all app users share that limit; `docker-compose.all.yaml` sets it.

## Limits

`internal/platform/limits.go`, counted by `middleware.Limiter`. `limitCallers` runs before `requireKey`:

- No user token: counted for the IP address (60).
- A token or secret key the server has confirmed in the last 10 minutes: counted for its user (120) or key (600), before any other work.
- Any other token or secret key gets through while its IP address has requests left. `countUser` or `countSecretKey` counts it once the check says whose it is. If it never does, the request counts for the IP address, unless the server failed (5xx).
- What passes is also counted for the base (3000). Refused requests are not, so one caller can't use up the base's limit.

The address is the connection's, or `X-Forwarded-For` from a proxy in `TRUSTED_PROXIES`.

## Own rows

`internal/platform/owner.go`. The hidden column `created_by_app_user` is added to a table the first time it is needed. A caller
limited to own rows gets it as a filter on every read; changing or deleting
someone else's record is 404. Every record an app user creates is theirs, whatever their rule. A secret key
sets it with `owner`, a base owner with `PUT /base/{id}/records/owner`; other records have none. A linked table with own rows can't be reached
through `expand` or a link filter (403). Files have an owner too: see [08-storage-api.md](08-storage-api.md).

## Not yet

- Allowed origins are enforced for public keys when the list is not empty (`checkOrigin` in `internal/platform/access.go`). The CORS headers stay open, so a refused website can read the reason.
