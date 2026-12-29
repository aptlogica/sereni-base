# Developer › Logs & usage

Code flow of screen 7, backend side. UI: base-ui `docs/developer-section/07-logs-usage.md`.

No new backend: the screen uses the base API log routes that already exist.

| Route | Answer |
|---|---|
| `GET /api/v1/base/{id}/api/logs?level&status&method&table&search&start&end&limit&direction&cursor` | sereni-log's `{query, count, entries, next_cursor}` as it is |
| `GET /api/v1/base/{id}/api/logs/count` (same filters, no paging) | `{query, count, start, end}` |

Owners, co-owners and maintainers of the base's workspace can read them (`NewObjectRoleGuard([owner, co-owner, maintainer], …, baseParam)`); read-only and base-level members get `UnauthorizedAccess`. Each entry's `fields` are
`platform.LogFields`: method, path, route template (`api`), status, duration_ms, request_id, table, error_code,
error_message, friendly, suggestion, record_count and, when captured, request and response bodies.

For a 403 the entry also has the reason (which rule is missing, or that the website isn't allowed). Only people who can read
the logs see it; the app gets a general message.

## Audit records

`internal/services/audit` records who changed settings, keys, roles, rules, app users and tables: user, or API key for changes
through the base API, time, request ID and the changed values, with secrets removed. `Events` maps the routes; a router test
fails when a new route that changes something is neither listed there nor left out on purpose. Records are kept for 90 days in
`global_audit_logs`. There is no screen for them yet. Changes to records are not audited.

Usage per day is computed by the UI with count calls (all, status=403, level=error) per day window.
