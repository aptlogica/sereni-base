# Developer › Storage API

Code flow of screen 8, backend side. UI: base-ui `docs/developer-section/08-storage-api.md`.

All routes below are owner or co-owner only. Base routes (`/base/{id}/…`) use `NewObjectRoleGuard([owner, co-owner], …, baseParam)`; workspace routes (`/workspace/{id}/…`) use the same guard with `wsParam`. Every route except Logs needs the API on with app login (`AppAuthNotOn`, 409 `APA_1004`, otherwise). Refusals from sereni-auth keep their status, code and message (`authError` in `internal/services/appauth/common.go`); an unreachable sereni-auth is 502 `APA_1003`.

## Tables

| Table | Holds |
|---|---|
| `base_storage` | enabled, allow_upload, allow_download, allow_delete, max_file_mb (1–32, default 10), allowed_types (jsonb) |
| `base_storage_folder` | base_id + name (PK), public (default false), created_time |
| `base_storage_file` | base_id + folder + path (PK), object_key, owner_id (app user, null for secret keys and Anonymous), content_type, size. Deleted with its folder |
| `base_storage_deletion` | object_key (PK), delete_after: stored files still to be deleted |

## Routes

| Route | Service |
|---|---|
| `GET /api/v1/base/{id}/app-storage` | `GetStorage` (defaults until saved; folders with pending state) |
| `PATCH /api/v1/base/{id}/app-storage` | `UpdateStorage` (upsert of the fields sent) |
| `POST /api/v1/base/{id}/app-storage/folders` `{name}` | `CreateFolder` (400 invalid_folder_name, 409 folder_exists) |
| `PATCH /api/v1/base/{id}/app-storage/folders/{name}` `{public}` | `UpdateFolder` (404 folder_not_found) |
| `DELETE /api/v1/base/{id}/app-storage/folders/{name}` | `DeleteFolder` (404 folder_not_found). A folder with files: 409 folder_not_empty with `file_count`, unless `?force=true`, which deletes them |

## Folders and grants

Folder names match `^[a-z0-9][a-z0-9_-]{0,39}$`. Each folder has four grants (`FolderGrants`):

| Grant | Routes (relative to `/api/v1/{bs}`) |
|---|---|
| `storage.<f>:read`, `:read.own` | GET `/storage/<f>`, GET `/storage/<f>/*` |
| `storage.<f>:write`, `:write.own` | PUT, POST, DELETE `/storage/<f>/*` |

Adding or deleting a folder runs `syncGrants`, which now includes folders (id `folder:<name>`) next to tables: new folders'
grants are created, deleted folders' grants are deleted. Who holds them is set on Roles & rules › Storage folders.

## File routes

`internal/platform/storage.go`, on the base API with a base API key:

| Route | Does |
|---|---|
| `GET /api/v1/{bs}/storage/{folder}` | List files (`prefix`, `limit`, `cursor`) |
| `GET /api/v1/{bs}/storage/{folder}/{path}` | Download, always as an attachment. `?link=true`, also on the list: JSON with a link instead |
| `PUT /api/v1/{bs}/storage/{folder}/{path}` | Upload (201) or replace (200). The body is the file, not a form |
| `DELETE /api/v1/{bs}/storage/{folder}/{path}` | Delete |
| `GET /api/v1/{bs}/files/{folder}/{path}` | Open a file without a key: any file of a public folder, or one with a signed link |

Checks, in order:

1. `requireStorage`: Storage API and the action are on (403 feature_disabled), the folder exists (404).
2. The access rules, with `AuthorizeFile`. It is asked with the folder's name, e.g. `PUT /storage/invoices/file`. A secret key skips this step only. "Own files" gives `FileAccess.OwnOnly`: the list is filtered, someone else's file is 404, and replacing it is 403.
3. For uploads: size (413), type (422, read from the content first), virus scan (422).

The file is stored at `apps/{base_id}/{folder}/{new uuid}`, so a failed replace leaves the old file as it was. A replaced file keeps its owner.

### Links (`storage_links.go`)

- The signature (`filelink.SignFile`, with `FILE_LINK_SECRET`) covers the base, folder, path, `object_key` and expiry. A replaced or deleted file ends the link, so it never opens someone else's later file.
- Links made within 5 minutes are the same, so browsers can cache. They work for 55 to 60 minutes.
- Turning the Storage API or downloads off stops links and public folders at once. Browsers keep a public file for 5 minutes.
- They are counted apart from API calls: 10 times the visitor limit per IP address, and the base's safety limit in a counter of its own.

### Attachment fields (`attachments.go`)

A write names uploaded files, and files the record already has by `id`. The caller must be allowed to read an uploaded file. Each new file is copied to an `assets` row, as the app's own uploads are. The copies are removed again when the record can't be saved. Copies have no thumbnail; the app shows the image itself.

### Deleting stored files

Triggers on `base_storage_file` put `object_key` in `base_storage_deletion` when a record is deleted or replaced, also when its folder or base goes. A worker (`StartStorageCleanup`) deletes those files every minute and tries failed ones again after 5 minutes. A new upload is queued first and taken off the queue when its record is saved, so a failed upload leaves nothing behind.

## Files of the app itself

Attachments, avatars, covers and form images are private too. See `internal/filelink`:

- The database holds `/api/v1/files/{asset id}` (or `…/thumb`).
- `middleware.FileLinks` adds the address, `exp` and `sig` to every JSON response, and takes them off JSON requests. The base API signs only the `url` fields of attachments.
- `GET /api/v1/files/{id}` checks the signature and streams the file. Links work for 1 to 2 hours.
- `scripts.MigrateFileLinks` changes links saved before this, once, at server start.
