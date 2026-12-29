# Developer › API keys

Code flow of screen 2, backend side. UI: base-ui `docs/developer-section/02-api-keys.md`.

## What it does

A base has two kinds of keys:

| Kind | Value | Stored | Shown again | Use |
|---|---|---|---|---|
| public | `pk_live_` + 32 hex | SHA-256 in `token_hash`, and whole in `public_value` | yes | apps; every request is limited by Roles & rules |
| secret | `sk_live_` + 32 hex | SHA-256 only | never (once, in the create answer) | servers; not limited by rules |

Turning the API on (`Enable`) creates a public key named "Web app" when the base has none, so the Overview snippet is ready to paste.

All routes below are owner or co-owner only. Base routes (`/base/{id}/…`) use `NewObjectRoleGuard([owner, co-owner], …, baseParam)`; workspace routes (`/workspace/{id}/…`) use the same guard with `wsParam`. Every route except Logs needs the API on with app login (`AppAuthNotOn`, 409 `APA_1004`, otherwise). Refusals from sereni-auth keep their status, code and message (`authError` in `internal/services/appauth/common.go`); an unreachable sereni-auth is 502 `APA_1003`.

## Routes

| Route | Handler | Service |
|---|---|---|
| `GET /api/v1/base/{id}/api-keys` | `DeveloperHandler.ListKeys` | `ListKeys` |
| `POST /api/v1/base/{id}/api-keys` | `DeveloperHandler.CreateKey` | `CreateKey` → `dto.CreatedAPIKey{key, secret}` |
| `POST /api/v1/base/{id}/api-keys/{keyId}/revoke` | `DeveloperHandler.RevokeKey` | `RevokeKey` (404 `key_not_found`) |

## Files

| File | Role |
|---|---|
| `internal/models/tenant/api_token.go` | `api_tokens` gains `kind` (`pk`/`sk`, CHECK), `revoked_at`, `revoked_by`, `public_value`, and a unique index on `token_hash` (`CheckConstraints`) |
| `internal/services/appauth/keys.go` | `NewKey`, `HashKey`, list, create, revoke, `ResolveKey` (finds an active, unexpired key by its value; `CheckKey` uses it on every request, see [11-request-check.md](11-request-check.md)) |
| `internal/dto/developer.go` | `APIKey`, `CreateAPIKeyRequest`, `CreatedAPIKey`, `ResolvedKey` |

## Create

```
POST /base/{id}/api-keys {name, kind, expires_in_days, schema_write, users_manage}
└─ CreateKey
   ├─ name 1–80 chars; kind public|secret; expires_in_days ∈ {0, 30, 90, 365} ─▶ 400 invalid_key_name / invalid_key_kind / invalid_key_expiry
   ├─ schema_write only for secret keys (scope "schema:write") ─▶ 400 schema_write_needs_secret_key
   ├─ users_manage only for secret keys (scope "users:manage") ─▶ 400 users_manage_needs_secret_key
   ├─ NewKey: crypto/rand 16 bytes → pk_live_/sk_live_ + hex; hash = sha256 hex
   ├─ INSERT api_tokens (prefix = first 12 chars, public_value only for pk)
   └─ answer {key, secret}: the only time a secret key's value leaves the server
```

`created_by` is the creator's user ID and `created_by_name` their name (display name, else first and last name, else email). Only the ID is stored; the name is read from `users` for every answer (`platform.UserNameSQL`), so a rename shows at once. It is missing when the account no longer exists. `GET /base/{id}/api` does the same with `enabled_by_name` for both feature switches.

Revoke sets `status = revoked`, `revoked_at`, `revoked_by`. A revoked or expired key is listed with that status and can't be used again.
