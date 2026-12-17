# Storage API: code changes per repo

What changed in each repo to make stored files private and to let apps upload and download files through the base API.

**Status:** built in `sereni-storage-provider`, `sereni-base`, `base-ui` and `base-sdk`. Not committed or released. Still to do:

- Release `sereni-storage-provider` and base-ui, and set their new versions in `build/scripts/services.list`. The setup scripts still clone the old ones.
- Move the `upstream` submodule of `sereni-base-extended`.
- Roll out in the order [below](#rollout-order).

Code blocks are sketches: they show the shape of a change, not the finished code.

## Design

```
App or base-ui ──> serenibase ──────────> storage-service ──> RustFS / S3 / local disk
                   login, rules, limits    X-API-Key only      private bucket
                   virus scan, records
```

- **serenibase decides, storage-service stores.** storage-service has no database and knows nothing about users, bases or folders.
- **Browsers load files from serenibase**, through links that expire: `/api/v1/files/{asset_id}?exp=…&sig=…`. An `<img>` tag can't send a login token, so the signature is the permission.
- **The database stores the link without `exp` and `sig`.** serenibase adds them each time it returns a file.

### Why not use RustFS signed links

They contain the RustFS host name. Browsers can't reach `rustfs:9000`, so port 9000 would have to stay public.

## Summary

| Repo | Change | Breaking |
|---|---|---|
| serenibase (`sereni-base`) | Signed links, storage key, file routes, file records | Old direct links stop working |
| storage-service (`sereni-storage-provider`) | API key, size limit, 404s, content type | Calls without the key are refused |
| base-ui | Identify files by `id` instead of `url`; confirm folder deletion; export download page | No |
| Compose, env and setup scripts | Private bucket, new secrets, closed ports | Every install needs the new settings |
| base-sdk | `client.storage`, and an `apiKey` option | No |
| sereni-base-extended | Update its `upstream` submodule | Follows serenibase |

`services/storage-service` and `services/base-ui` are clones that setup makes. They were not changed.

No changes are needed in email-service, sereni-auth, sereni-log or antivirus-service. The exception is antivirus-service, if files over 32 MB must be allowed (see [Decisions](#decisions)).

## New settings

| Variable | Used by | Purpose |
|---|---|---|
| `STORAGE_API_KEY` | serenibase, storage-service | Shared secret, sent as `X-API-Key` |
| `STORAGE_MAX_UPLOAD_SIZE_BYTES` | storage-service (as `MAX_UPLOAD_SIZE_BYTES`) | Largest file it accepts. Must also cover base exports, which can pass 500 MB |
| `FILE_LINK_SECRET` | serenibase | Signs file links |
| `FILE_PUBLIC_URL` | serenibase | Public address put in file links, e.g. `https://api.example.com` |
| `TRANSFER_DOWNLOAD_URL` | serenibase | Page of the web app that the "export ready" email links to, e.g. `https://app.example.com/exports/%s` |

---

## 1. storage-service

### 1.1 Require an API key

The same approach as `EMAIL_API_KEY` in email-service.

| File | Change |
|---|---|
| `internal/api/middleware/apikey.go` | New: `APIKeyMiddleware`, the same as in email-service |
| `internal/config/config.go` | `ServerConfig.APIKey`, read from `STORAGE_API_KEY` |
| `internal/api/routes/routes.go` | Put the key on the `/storage` group. Leave `/health` open |
| `cmd/server/main.go` | Log a warning when the key is empty |

```go
storage := api.Group("/storage", middleware.APIKeyMiddleware(apiKey))
```

Also remove `router.Static("/uploads", storagePath)` from `routes.go`. With the `local` driver it serves every file without the key.

### 1.2 Raise the upload limit safely

`MaxUploadSizeBytes` defaults to 10 MB and compose never sets it. Larger uploads, including exports, get 413.

**Don't only raise the number.** `main.go` also uses it as `router.MaxMultipartMemory`, so a 1 GB limit would let each upload use up to 1 GB of memory. Separate the two:

```go
router.MaxMultipartMemory = 32 << 20 // the rest of a larger file goes to a temp file
```

Temp files need free disk space in the container. Also wrap the body in `http.MaxBytesReader` in `Upload`: today the size is checked only after the whole body has been read.

### 1.3 Return 404 for missing files

`Download` in the RustFS and S3 drivers returns the raw S3 error, so the handler answers 500. Both packages already have `isObjectNotFound`:

```go
if err != nil {
    if isObjectNotFound(err) {
        return nil, app_errors.FileNotFound
    }
    return nil, err
}
```

S3 reports a successful delete even when the object doesn't exist. Keep that 200: it makes a retried delete safe.

This also matters to serenibase. Its `Exists` calls the download route and expects 404, so today it reports an error for a missing file.

### 1.4 Keep the content type it is sent

`UploadFile` in `internal/services/storage_service.go` replaces `application/octet-stream` with a type guessed from the extension. This undoes serenibase's safety check for SVG and HTML.

- Accept an optional `content_type` form field in `Upload`.
- Use it as is when present. Guess only when it is missing.

### 1.5 Stop returning public links

`url` in the upload response points to the bucket (RustFS) or is a link that expires after 15 minutes (S3). serenibase saves it, so **with the S3 driver, saved links already stop working after 15 minutes**. Keep the field for compatibility, but serenibase will ignore it.

### 1.6 Tests

- `tests/private_access_test.go`, `tests/routes_test.go`: no key, wrong key, right key, open health check, no `/uploads`.
- A missing object returns 404.
- `tests/storage_service_test.go`: a `.svg` sent as `application/octet-stream` keeps that type.

---

## 2. serenibase

### 2.1 Storage client

| File | Change |
|---|---|
| `internal/config/config.go` | `StorageConfig.APIKey`; a new `FileLinkConfig` with `Secret` and `PublicURL` |
| `internal/providers/storage/factory.go` | Pass the key to `http.New` |
| `internal/providers/storage/http/http_client.go` | Send `X-API-Key` on all four calls, and the `content_type` field on upload |

`Upload` takes a `contentType` argument today but never sends it.

### 2.2 Signed links: new package `internal/filelink`

```go
type Signer struct { secret []byte; baseURL string }

func Path(id, variant string) string             // /api/v1/files/{id} or /api/v1/files/{id}/thumb
func (s *Signer) Sign(path string) string        // adds the base URL, exp and sig
func (s *Signer) Strip(url string) string        // back to the stored path
func (s *Signer) Verify(path, exp, sig string) bool
```

- `sig` is HMAC-SHA256 over the path and `exp`, in hex. Compare it with `hmac.Equal`.
- Round `exp` up to a fixed window, such as the end of the next hour. Links then stay the same within a window, so browsers can cache images.

### 2.3 File route

`GET /api/v1/files/:id` and `GET /api/v1/files/:id/thumb`, in `internal/router/router.go`, outside the login group.

1. Check the signature: 403 if it is wrong or expired.
2. Find the asset by ID and read `base_path`. A thumbnail is `thumb_` plus the file name, as in `DeleteAsset`.
3. Stream it from storage-service.

Headers:
- `X-Content-Type-Options: nosniff`
- The asset's `mime_type` with `Content-Disposition: inline` for JPEG, PNG, GIF, WebP and PDF. Everything else is sent as `attachment`.

### 2.4 Store links that don't expire

In `processAndUploadFile` (`internal/services/asset/asset_management.go`):

- Create the asset's UUID first.
- Save `filelink.Path(id, "")` as `Url`, and the `thumb` path as `ThumbnailUrl` when a thumbnail was made.
- Put the ID in the storage path: `{schema}/{id}/{file name}`. Today two uploads with the same name in the same second overwrite each other.

### 2.5 Where links are signed and stripped

One middleware does it for every route of the app: `FileLinks` in `internal/middleware/filelinks.go`. It signs the file links in JSON responses and strips them from JSON requests. This covers attachments, avatars, base covers, form images and rich text without a change in each handler. File downloads are left as they are.

The base API is separate: `signLinks` in `internal/platform/fields.go` signs only the `url` and `thumbnail_url` of attachments. App users choose other text, so a link in that text is never signed.

### 2.6 Update existing data

`MigrateFileLinks` in `internal/scripts/file_links.go` runs at server start, until no old link is left:

1. Attachments in record cells get the link of their asset's ID. The table's triggers are off meanwhile, so records don't count as changed.
2. `users.avatar` and `bases.image` are matched to `assets.url` and replaced.
3. The same for links inside form view settings.
4. Then `assets.url` and `assets.thumbnail_url`.

Step 4 is last, because steps 2 and 3 match on the old value. Links that match no file are counted in the log and left as they are.

**It changes user data: back up the database first.**

### 2.7 Exports

Finished exports save a direct bucket link in `FileURL` and send it by email. The app already has a login-protected download at `/export-job/{id}/download`.

- `storageExportFiles.Put` (`internal/services/transfer/transfer_job_files.go`) returns `""` instead of the link.
- The email then uses `DownloadURLTemplate`, now set with `TRANSFER_DOWNLOAD_URL`.
- It links to `/exports/{id}` in base-ui, a page that didn't exist before (see section 3).

Users will have to be logged in to download an export from the email.

### 2.8 App file records: new table `base_storage_file`

Model in `internal/models/tenant/app_auth.go`, created in `internal/scripts/create_db.go` after `BaseStorageFolder`.

| Column | Type | Notes |
|---|---|---|
| `base_id`, `folder`, `path` | varchar | Primary key. Foreign key to `base_storage_folder`, cascade on delete |
| `object_key` | varchar | Where it is stored, see below |
| `owner_id` | varchar, null | App user. Null for secret keys and Anonymous |
| `content_type`, `size` | varchar, integer | |
| `created_time`, `last_modified_time` | timestamp | |

`object_key` is `apps/{base_id}/{folder}/{uuid}`, with a new UUID for each upload. App users never choose the real storage path, and a failed replace leaves the old file intact.

### 2.9 App file routes: new file `internal/platform/storage.go`

These are the routes the Storage API screen already shows:

| Route | Action |
|---|---|
| `GET /{bs}/storage/{folder}` | List files, page by page |
| `GET /{bs}/storage/{folder}/{path}` | Download |
| `PUT /{bs}/storage/{folder}/{path}` | Upload or replace; the body is the file |
| `DELETE /{bs}/storage/{folder}/{path}` | Delete |

Register them in `API.Register` (`internal/platform/api.go`) on the `keyed` group, **not** on `data`. `data` uses `requireRules`, which refuses "own files only" (see 2.10).

```go
st := keyed.Group("/storage/:folder", a.requireStorage())
st.GET("", a.listFiles)
st.GET("/*path", a.downloadFile)
st.PUT("/*path", a.uploadFile)
st.DELETE("/*path", a.deleteFile)
```

A path that ends in `/` reaches the `/*path` handlers with an empty file name. Treat it as the list route for GET, and as 400 for PUT and DELETE.

Order of checks for an upload:

1. Storage is enabled and `allow_upload` is on, else 403 `feature_disabled`.
2. The folder exists, else 404.
3. The access rules allow it, else 403.
4. The size is within `max_file_mb`, else 413. Enforce it with `http.MaxBytesReader`; don't trust `Content-Length`.
5. The type is in `allowed_types`. Check the detected type as well as the extension.
6. The virus scan passes. Write the body to a temp file first, because it is read twice.
7. Upload to storage-service, then save the record.
8. If the record can't be saved, or a file was replaced, the object that is no longer needed is deleted by the queue (see 2.11).

Secret keys skip step 3 only.

`API` also needs the storage client and virus scanner, added with a `WithStorage(...)` option like `WithAccess`. Wire it in `internal/app/app.go`.

### 2.10 "Own files only"

`Authorize` in `internal/services/appauth/requests.go` refuses this rule today, because records have no owner. Files will have one. Add a method to `AccessService` that returns the result instead of refusing it:

```go
// AuthorizeFile returns whose files the caller may use: all files, or only those of UserID
AuthorizeFile(ctx context.Context, schemaName, baseID, token, method, route string) (FileAccess, error)

type FileAccess struct { OwnOnly bool; UserID string }
```

`rule` must also return `Verified.UserID`. Leave `Authorize` unchanged for tables.

With `OwnOnly`:
- **List:** filter by `owner_id`.
- **Download and delete:** 404 for someone else's file, so its existence isn't revealed.
- **Replace:** 403 if the path belongs to someone else. Replacing a file never changes its owner.

The route sent to the rules must contain the real folder name, such as `/storage/invoices/file`. `ruleRoute` only fills in `:table` and `:record`.

### 2.11 Clean up files with their folder or base

The foreign keys delete the records but not the stored files. A queue does that, the new table `base_storage_deletion`:

- A trigger on `base_storage_file` adds `object_key` when a record is deleted or replaced, also when its folder or base goes.
- A worker in serenibase deletes the queued files every minute. A file that can't be deleted is tried again after 5 minutes.
- An upload is queued first and taken off the queue when its record is saved. So a failed upload leaves nothing behind.

Deleting a folder, a base or a file therefore also works while storage-service is down.

- `DeleteFolder` (`internal/services/appauth/storage.go`) takes an optional `force` query parameter, default `false`:

  `DELETE /api/v1/base/{id}/app-storage/folders/{name}?force=true`

  | Folder | `force` | Result |
  |---|---|---|
  | Empty | any | Deleted |
  | Has files | missing or `false` | 409 `folder_not_empty`, with the number of files. Nothing is deleted |
  | Has files | `true` | The files, their records, the folder and its grants are deleted |
  | Any | not a boolean | 400 |

  The route stays owner and co-owner only. The folder list now has `file_count`.

### 2.12 Also updated

- `docs/api-platform/openapi.yaml`: the file routes, shown in each base's API docs under "Storage".
- `internal/platform/bodycapture.go`: file contents never reach the log service.
- `internal/middleware/cors.go`: PUT is allowed on the base API.
- The swagger docs, `docs/developer-section/08-storage-api.md`, `docs/ENVIRONMENT_VARIABLES.md` and `CHANGELOG.md`.

### 2.13 Tests

- Links and middleware: `tests/filelink`, `tests/middleware/filelinks_test.go`.
- File route: `tests/handlers/files_test.go`.
- Rules, folder deletion and the size limit: `tests/services/appauth/storage_test.go`.
- File routes, the deletion queue and the migration, against a real Postgres: `tests/platform/storage_db_test.go`. Skipped unless `PLATFORM_TEST_PG_PASSWORD` is set.

---

## 3. base-ui

Images keep loading without changes, because `url` and `thumbnail_url` keep their names. But links now change over time, so **files must be identified by `id`**. Keep `url` only as the fallback for files that aren't uploaded yet (`blob:` previews).

| File | Change |
|---|---|
| `src/components/common/Fields/Attachment.tsx` | The React key and the duplicate check use `id` |
| `src/plugins/GalleryViewPlugin/components/shared/Modals/ImageCarousel.tsx` | The selected image is found by its position |

`AttachmentModal.tsx` needed no change: it compares only files that aren't uploaded yet.

**Download of an export**: the new page `/exports/:jobId` (`src/pages/ExportDownloadPage.tsx`). It asks to log in first and comes back afterwards (`src/utils/returnPath.ts`).

**Deleting a folder** in `src/pages/developer/screens/StorageScreen.tsx`: the first call is without `force`. On 409 `folder_not_empty` it shows the number of files, asks again, and then sends `force=true`. The largest allowed file size is 32 MB.

**Copy link** in `AttachmentPreviewModal.tsx` copies a link that expires, and its label says so.

No change is needed in `GalleryCard.tsx`: it runs `encodeURI` on links, which is safe for the hex signature.

---

## 4. Compose, env and setup scripts

| File | Change |
|---|---|
| `docker-compose.all.yaml`, `docker-compose.all.dev.yaml` | Pass `STORAGE_API_KEY` and `MAX_UPLOAD_SIZE_BYTES` to `sereni-storage-provider` |
| Same | Replace its `ports` with `expose` (8083). The dev file publishes it on `127.0.0.1` only |
| Same | `rustfs-init`: replace `put-bucket-policy` with `delete-bucket-policy` |
| Same | RustFS: stop publishing port 9000; bind the 9001 console to `127.0.0.1`. The dev file publishes 9000 on `127.0.0.1` only |
| `.env.example`, `build/config/.env.example`, `build/scripts/.env.template` | Add the new settings |
| `build/scripts/setup.sh`, `setup.ps1`, `setup.bat`, `setup-y.bat` | Same |
| `build/scripts/sereni-auth-secrets.sh`, `.ps1` | Generate `STORAGE_API_KEY` and `FILE_LINK_SECRET` |
| `nginx.conf` | `client_max_body_size 40m`; the nginx default is 1 MB. Set it in other proxies too |

**Removing the policy from the script isn't enough.** Existing buckets keep the public policy until it is deleted, so the script must delete it.

Installs that use AWS S3 must check their own bucket policy.

---

## 5. Separate repos

### base-sdk

- `client.storage` with `list`, `upload`, `download` and `delete` (`src/services/storage-service.ts`).
- `apiKey` in the client configuration, sent as `X-Api-Key`.
- `asset-service.ts` needs no change.

base-ui uses a packed copy of the SDK (`serenibase-sdk-1.0.0.tgz`) and doesn't need the new methods.

### sereni-base-extended

It includes serenibase as the `upstream` git submodule. Move the submodule to the new version, then set the new variables wherever it is deployed. Its own `docker-compose.yaml` doesn't define the storage services. Its current `upstream` checkout is older than the developer API, so expect a larger update than this change alone.

---

## Rollout order

| Step | What | Safe to undo |
|---|---|---|
| 1 | storage-service: key (warning only when unset), 404s, content type, limit | Yes |
| 2 | serenibase: send the key and content type | Yes |
| 3 | Set `STORAGE_API_KEY` on both | Yes |
| 4 | base-ui: identify files by `id` | Yes |
| 5 | serenibase: signed links, file route, export links, data migration | Needs a database backup |
| 6 | Check attachments, avatars, covers, form banners and exports | |
| 7 | Make the bucket private and close ports 9000 and 8083 | Yes |
| 8 | Turn on the Storage API per base, then release base-sdk | Yes |

Until step 7, anyone who can reach port 9000 can list, read, overwrite and delete every stored file. On an install that is reachable from outside, restrict access to ports 9000 and 8083 now.

## Limits to know about

- Whoever has a file link can open the file until the link expires.
- A member who knows the ID of a file can get a link to it, also when they can't open its record. IDs are random, so they can't be guessed.
- A browser tab that stays open for more than 2 hours may show broken images until the data is loaded again.

## Decisions

| # | Topic | Decision |
|---|---|---|
| 1 | Largest file an app may upload | 32 MB for now, the limit of antivirus-service. It was 1024 MB in the settings. Raise it after the antivirus client streams files instead of holding them in memory |
| 2 | How long file links last | 1 to 2 hours |
| 3 | Deleting a folder that has files | Refused, unless `force=true` is sent (see 2.11) |
| 4 | Downloading an export from the email | Login required |
