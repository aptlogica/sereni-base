# Developer › Storage API

Code flow of screen 8, backend side. UI: base-ui `docs/developer-section/08-storage-api.md`.

All routes below are owner or co-owner only. Base routes (`/base/{id}/…`) use `NewObjectRoleGuard([owner, co-owner], …, baseParam)`; workspace routes (`/workspace/{id}/…`) use the same guard with `wsParam`. Every route except Logs needs the API on with app login (`AppAuthNotOn`, 409 `APA_1004`, otherwise). Refusals from sereni-auth keep their status, code and message (`authError` in `internal/services/appauth/common.go`); an unreachable sereni-auth is 502 `APA_1003`.

## Tables

| Table | Holds |
|---|---|
| `base_storage` | enabled, allow_upload, allow_download, allow_delete, max_file_mb (1–1024, default 10), allowed_types (jsonb) |
| `base_storage_folder` | base_id + name (PK), created_time |

## Routes

| Route | Service |
|---|---|
| `GET /api/v1/base/{id}/app-storage` | `GetStorage` (defaults until saved; folders with pending state) |
| `PATCH /api/v1/base/{id}/app-storage` | `UpdateStorage` (upsert of the fields sent) |
| `POST /api/v1/base/{id}/app-storage/folders` `{name}` | `CreateFolder` (400 invalid_folder_name, 409 folder_exists) |
| `DELETE /api/v1/base/{id}/app-storage/folders/{name}` | `DeleteFolder` (404 folder_not_found) |

## Folders and grants

Folder names match `^[a-z0-9][a-z0-9_-]{0,39}$`. Each folder has four grants (`FolderGrants`):

| Grant | Routes (relative to `/api/v1/{bs}`) |
|---|---|
| `storage.<f>:read`, `:read.own` | GET `/storage/<f>`, GET `/storage/<f>/*` |
| `storage.<f>:write`, `:write.own` | PUT, POST, DELETE `/storage/<f>/*` |

Adding or deleting a folder runs `syncGrants`, which now includes folders (id `folder:<name>`) next to tables: new folders'
grants are created, deleted folders' grants are deleted. Who holds them is set on Roles & rules › Storage folders.

The file routes themselves (`/storage/...` on the base API) come with the request check; this screen prepares settings and rules.
