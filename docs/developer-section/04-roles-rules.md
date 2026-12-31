# Developer › Roles & rules (and 4b, Storage folders)

Code flow of screens 4 and 4b, backend side. UI: base-ui `docs/developer-section/04-roles-rules.md`.

## Model

Roles are application roles of the base in sereni-auth. `anonymous` and `authenticated` are built in. A cell of the grid is
what a role may do with one table (or folder):

| Cell | Grants held |
|---|---|
| Read all / own / none | `<res>:read` / `<res>:read.own` / neither |
| Write all / own / none | `<res>:write` / `<res>:write.own` / neither |

`<res>` is the table's DB name (`GrantResource`), or `storage.<folder>` for a folder. Granting a table read also attaches
`base:read` (list tables). The grid never names grants on screen.

All routes below are owner or co-owner only. Base routes (`/base/{id}/…`) use `NewObjectRoleGuard([owner, co-owner], …, baseParam)`; workspace routes (`/workspace/{id}/…`) use the same guard with `wsParam`. Every route except Logs needs the API on with app login (`AppAuthNotOn`, 409 `APA_1004`, otherwise). Refusals from sereni-auth keep their status, code and message (`authError` in `internal/services/appauth/common.go`); an unreachable sereni-auth is 502 `APA_1003`.

## Routes

| Route | Service |
|---|---|
| `GET /api/v1/base/{id}/app-rules` | `GetRules` → `dto.AppRules{roles, tables, folders, cells, folder, settings}` |
| `PUT /api/v1/base/{id}/app-rules` `{changes:[{role, kind, target, read, write}]}` | `UpdateRules` → the new grid |
| `POST /api/v1/base/{id}/app-roles` | `CreateRole` |
| `PATCH /api/v1/base/{id}/app-roles/{name}` | `UpdateRole` (rename keeps grants; default_roles follow). `manage_users` and `manage_base: true/false` set the two rights of the Management tab |
| `DELETE /api/v1/base/{id}/app-roles/{name}` | `DeleteRole` (also leaves default_roles) |

Default roles and `anonymous_for_signed_in` are base login settings (`PATCH /base/{id}/app-auth/settings`).

## Management

| Right | Grant | Field | What its users may do |
|---|---|---|---|
| User management | `base:users` | `manage_users` | `/users…`: [05-app-users.md](05-app-users.md#signed-in-managers) |
| Base management | `base:manage` | `manage_base` | Create, change and delete tables, fields, constraints and the primary key, and read which there are. No records |

Held by a custom role of one base. A grant is created when a role first gets it (`setRight`), so bases made earlier need no sync. Built-in roles are refused (400 `builtin_role`), and so is the workspace's role route (400 `management_per_base`).

## Build the grid

```
rules(ref)
├─ loadGrid: ListApplicationRoles, then ListRoleGrants per role (built-in roles first)
└─ rulesOf: base_auth_app.synced_tables (pending = not synced), tables, base_storage_folder, base_auth_settings
            cell = cellOf(held, resource); unsupported tables have no cells
```

## Save

```
PUT /base/{id}/app-rules
└─ UpdateRules
   ├─ loadGrid once, rulesOf for the targets
   ├─ per change: role exists (400 role_not_found), target exists and supported (400 rule_target_not_found),
   │  not pending (409 grants_pending), scope all|own|none (400 invalid_scope),
   │  own never for anonymous (400 own_rows_for_anonymous)
   ├─ diff wanted vs held → remove[role], add[role] (+ base:read for a table read)
   ├─ RemoveRoleGrants first, then AddRoleGrants, in chunks of 100
   └─ answer rules(ref)
```

Role names: 1–40 characters without `:` (400 `invalid_role_name`), not `anonymous`, `authenticated`, `offline_access`,
`uma_authorization` or `default-roles-*` (400 `reserved_role_name`); a taken name is 409 `role_exists`. Built-in roles can't be
renamed, deleted or given to users (400 `builtin_role`).

## Tests

`tests/services/appauth/developer_test.go`: grid building, all→own swap with `base:read`, own refused for Anonymous,
pending tables refused, unknown roles refused.
