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
   ├─ base management    requireSchemaKey: secret key with schema:write, else 403
   ├─ /users…            requireUsersKey: secret key with users:manage, then the base's user_management switch, else 403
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
- Sign-in, sign-up and email calls: 20 a minute per base and client address. sereni-auth limits `password` and `verify-email` per address too (10 a minute); add SereniBase to its `TRUSTED_PROXIES`, or all app users share that limit.

## Own rows

`internal/platform/owner.go`. The hidden column `created_by_app_user` is added to a table the first time it is needed. A caller
limited to own rows gets it as a filter on every read, and as the owner of the records they create; changing or deleting
someone else's record is 404. Records made in any other way have no owner. A linked table with own rows can't be reached
through `expand` or a link filter (403). Files have an owner too: see [08-storage-api.md](08-storage-api.md).

## Not yet

- The per-base allowed origins are not enforced: CORS is open.
