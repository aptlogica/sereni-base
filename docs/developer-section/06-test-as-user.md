# Developer › Test as user

Code flow of screen 6, backend side. UI: base-ui `docs/developer-section/06-test-as-user.md`.

All routes below are owner or co-owner only. Base routes (`/base/{id}/…`) use `NewObjectRoleGuard([owner, co-owner], …, baseParam)`; workspace routes (`/workspace/{id}/…`) use the same guard with `wsParam`. Every route except Logs needs the API on with app login (`AppAuthNotOn`, 409 `APA_1004`, otherwise). Refusals from sereni-auth keep their status, code and message (`authError` in `internal/services/appauth/common.go`); an unreachable sereni-auth is 502 `APA_1003`.

## Route

`POST /api/v1/base/{id}/app-rules/test` `{user_id, table_id, action}` → `dto.AccessTestResult` (service `TestAccess`, `internal/services/appauth/access.go`).

## Flow

```
TestAccess
├─ table on the base with a supported DB name
├─ route = /tables/<db_name>/records, GET for read, POST for write
├─ sereni-auth verify-token: as user_id (empty → as_role anonymous), author grant-meta {method, route}
│   allowed  → matched_grant → decided_by {role holding it, table, action, scope}
│   403 insufficient_grant → required_grants → would_allow (as role/table/action/scope, never grant names)
├─ denied for a signed-in user and anonymous_for_signed_in on → the same check as anonymous; via_anonymous
└─ read allowed: sample = first 5 rows (SELECT * … LIMIT 5). Own scope needs the owner column
   created_by_app_user; without it the answer carries sample_note instead of rows
```

A denied request shows the same reason in the request log: the logged entry says which role and rule would have allowed it.
The app itself only gets a general message and the request ID.

The check is the one a real request goes through, so the answer stays right as rules change.
