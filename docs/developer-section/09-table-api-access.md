# Table settings › API access

Code flow of screen 9, backend side. UI: base-ui `docs/developer-section/09-table-api-access.md`.

No new backend. The section is Roles & rules for one table:

- `GET /api/v1/base/{id}/app-auth`: is the API on (else the section links to Developer).
- `GET /api/v1/base/{id}/app-rules`: roles, and the table's cells (`cells[role][table_id]`).
- `PUT /api/v1/base/{id}/app-rules` with changes of `kind: table, target: <table_id>` only.

Same validation and errors as [04-roles-rules.md](04-roles-rules.md). Owners and co-owners only.
