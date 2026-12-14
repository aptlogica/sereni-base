# Developer › Documentation

Code flow of the Documentation screen, backend side. UI: base-ui `docs/developer-section/10-documentation.md`.

There are two sets of API docs.

## 1. The base API (what app developers read)

Each base serves its own docs, built from its tables and fields, with no new backend for this screen:

| Route | Handler (`internal/platform`) | What |
|---|---|---|
| `GET /api/v1/{bs}/openapi.json` | `API.openAPISpec` (`openapi.go`) | OpenAPI 3 spec of the base: `docs/api-platform/openapi.yaml` filled in with the base's tables; base management paths only while that feature is on |
| `GET /api/v1/{bs}/docs` | `API.swaggerUI` (`docs_page.go`) | Swagger UI, using the files swaggo/files serves at `/swagger/` |
| `GET /api/v1/{bs}/redoc` | `API.redoc` (`docs_page.go`) | ReDoc 2.1.5 from jsDelivr |

The pages load `./openapi.json`, so they follow the base they are opened for. Docs routes are not written to the
request log (`isDocsRoute`). The Developer › Documentation screen links to and frames these three.

The written quick start is [docs/api-platform/README.md](../api-platform/README.md); the screen's Guide tab follows it.

## 2. The admin API (SereniBase's own routes)

Served at `/swagger/index.html` from `docs/docs.go`, `docs/swagger.json` and `docs/swagger.yaml`, generated from the handler
annotations:

```bash
make swagger
# swag init -g internal/app/app.go -o docs --parseInternal --parseDependency --exclude ./services,./tests
```

- `services/` and `tests/` are excluded: their own `models` packages make `models.ErrorResponse` ambiguous.
- swag must be built with the Go toolchain in use (`go install github.com/swaggo/swag/cmd/swag@v1.16.4`); an older build
  can't parse the standard library (`method must have no type parameters`).
- swag resolves a type named in an annotation through the handler file's imports. A file that names `models.…` or
  `tenant.…` without using the package imports it blank (`_ "…/internal/models"`), as `app_auth.go`, `developer.go`,
  `base_api.go`, `base_api_logs.go`, `primary_key.go`, `table_constraint.go` and `automation.go` now do.
- Host, base path, title and version are set at runtime in `internal/app/app.go` (`docs.SwaggerInfo`).

The regenerated spec adds the Developer routes (tag `Developer`: app-auth, api-keys, app-rules, app-roles, app-users,
app-storage, workspace app-auth settings and app-users) and the routes that were missing from the last generated copy
(base API settings and logs, automations, table constraints, primary key, column tools). The warnings about example values
of a few older DTOs don't stop generation.
