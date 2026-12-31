# Roles and table access: today, target and gap

What SereniBase roles can do today, what we want, what is left to do, and what happens to existing data.

This is about people who sign in to SereniBase. The users of apps built on a base have their own roles (Developer section) and are not affected.

## Summary

| Question | Answer |
|---|---|
| What is missing today? | Roles are fixed, and a role on a base covers **every** table in it. |
| What do we want? | Our own roles, with `none`, `read` or `write` access per table. Today's roles stay as the default roles. |
| How big is the gap? | **Backend:** built and tested on `feat/workspace-developer`, not committed or released; two small items are left. **UI:** not started; this is most of the remaining work. |
| Do old records need a migration script? | **No.** One new, empty table is created when the server starts. No existing row changes. |
| Do existing users lose or gain access? | No. They keep their role and its permissions. |
| What is the main risk? | Giving someone a custom role before the UI supports it: the UI hides the base from them. |

"Today" below means the last commit, without the new backend work.

## 1. Today

A user gets one of seven fixed roles, on the whole system, a workspace or a base.

```mermaid
flowchart TD
    U([User]) --> R{Role}
    R -->|"owner, co-owner"| S["Whole system"]
    R -->|"maintainer, workspace-read"| W["One workspace<br/>and all its bases"]
    R -->|"base-member, base-read"| B["One base"]
    R -->|"user"| N["Own profile only"]
    B --> T1["Orders"]
    B --> T2["Customers"]
    B --> T3["Salaries"]
```

**The problem:** a salesperson who needs Orders gets `base-member`, and can then also open and edit Salaries.

## 2. What we want

The same salesperson gets a role made for the job, called "Sales" here.

```mermaid
flowchart TD
    U([User]) --> R{Role on the base}
    R -->|"default role, e.g. base-member"| ALL["All tables, as today"]
    R -->|"custom role, e.g. Sales"| G["Access per table"]
    G -->|write| T1["Orders<br/>see and edit records"]
    G -->|read| T2["Customers<br/>see records"]
    G -->|none| T3["Salaries<br/>hidden"]
```

| Access | See table, records, views | Add, change, delete records and views | Change columns, create or delete tables, export the base |
|---|:---:|:---:|:---:|
| `none` | No | No | No |
| `read` | Yes | No | No |
| `write` | Yes | Yes | No |

- Each custom role has a default access for tables that are not listed, including tables added later.
- A custom role belongs to one workspace. Only owners and co-owners can create, change or delete it.
- Default roles can't be changed or deleted.

### How a request on a table is checked

```mermaid
flowchart TD
    A["Request on a table"] --> C{"Custom role on this base?"}
    C -->|No| E{"Does a default role<br/>allow it?"}
    C -->|Yes| D{"Does its access to<br/>this table allow it?"}
    D -->|Yes| OK["Allowed"]
    D -->|No| F{"Does a system or<br/>workspace role allow it?"}
    E -->|Yes| OK
    E -->|No| NO["Denied"]
    F -->|Yes| OK
    F -->|No| NO
```

## 3. Database

Only `role_table_access` is new. The other tables keep their columns. (`models` is where SereniBase stores its tables.)

```mermaid
erDiagram
    users ||--o{ access_members : "has"
    access_roles ||--o{ access_members : "given in"
    access_roles ||--o{ role_permissions : "has"
    permissions ||--o{ role_permissions : "used in"
    access_roles ||--o{ role_table_access : "NEW"
    models |o--o{ role_table_access : "NEW"

    access_roles {
        uuid id
        varchar name
        varchar scope_level "system, workspace or base"
        varchar workspace_id "empty for default roles"
    }
    access_members {
        varchar user_id
        varchar role_id
        varchar scope_type
        varchar scope_id "workspace or base"
    }
    role_permissions {
        uuid role_id
        uuid permission_id
    }
    role_table_access {
        uuid role_id
        varchar model_id "empty = all other tables"
        varchar access "none, read or write"
    }
```

The "Sales" role is stored as three rows:

| role_id | model_id | access |
|---|---|---|
| Sales | *(empty)* | `none` |
| Sales | Orders | `write` |
| Sales | Customers | `read` |

## 4. The gap

| # | What we need | Today | Status |
|---|---|---|---|
| 1 | Store access per table | Missing | Built, not released |
| 2 | API to list, create, change and delete roles | Missing | Built, not released |
| 3 | Check access per table on each request | Checks the base only | Built, not released |
| 4 | Hide tables with `none` from the table list | Shows all tables | Built, not released |
| 5 | Give a custom role to a user on a base | Only `base-member` and `base-read` | Built, not released |
| 6 | Tell the UI the signed-in user's access to each table | Missing | **To do**, backend |
| 7 | Check the table when editing or deleting a unique key or check constraint | Anyone who may change some table can do it on any table | **To do**, backend; an existing problem |
| 8 | Open a base with a custom role in the UI | Only known role names are accepted | **To do**, UI |
| 9 | Show or hide edit buttons per table | Per base, by role name | **To do**, UI |
| 10 | Choose custom roles when adding or editing members | Two fixed choices | **To do**, UI |
| 11 | Screen to manage roles and their table access | Missing | **To do**, UI |

Item 6 comes before item 9: users with a custom role can't read the role list, so the UI can't work out their access itself.

## 5. How much has to change

| Part | Size | What |
|---|---|---|
| Database | Small | 1 new table |
| Backend, built | Medium | 4 new and 14 changed code files; 2 new and 6 changed test files |
| Backend, to do | Small | Items 6 and 7 |
| UI, to do | **Large** | Items 8 to 11: about 13 files with fixed base role names, and a new screen |
| Existing records | None | |

Where the UI work is, in the `base-ui` repository:

| Item | Files |
|---|---|
| 8. Open the base | `hooks/useBaseAccess.ts`, `pages/HomePage.tsx`, `components/common/Breadcrumb.tsx` |
| 9. Buttons per table | `hooks/useBaseAccess.ts`, and the grid, form, kanban, calendar, gallery and Gantt views and record windows that use it |
| 10. Role choices | `AddBaseMembersModal.tsx`, `AssignUserToWorkspaceModal.tsx`, `AddUserModal.tsx`, `WorkspaceItem.tsx` |
| 10. Role names in lists | `MembersTable.tsx`, `UserTable.tsx`, `roleDisplay.ts`, `types/roles.ts` |
| 11. New screen | Role list, and a table with `none`, `read` and `write` for each table |

## 6. Existing records and migration

**No migration script is needed.**

| Existing data | What happens |
|---|---|
| Default roles and their permissions | Unchanged |
| Users and their roles | Unchanged |
| Workspaces, bases, tables and records | Unchanged |
| `role_table_access` | Created empty when the server starts |

A role without rows in `role_table_access` works as it does today, so there is nothing to fill in. To limit an existing user, give them a custom role on the base; it replaces their old role there. As today, giving a role on a base also removes the user's role on that workspace, if they have one.

### Check before the release

Run this on each database. It only reads.

```sql
-- Expected: no rows. The new code treats a role with a workspace_id as a custom role.
SELECT id, name, scope_level, workspace_id
FROM public.access_roles
WHERE workspace_id IS NOT NULL;
```

The local development database was checked this way: it has only the seven default roles. Staging and production still have to be checked.

### Check after the server has started

```sql
-- Expected: role_table_access. Empty means the table was not created.
SELECT to_regclass('public.role_table_access');
```

**Don't skip this one.** If the table can't be created, the server only logs an error and still starts. Users with a role on a base, default roles included, are then refused on its tables.

## 7. Release order

```mermaid
flowchart LR
    A["Back up and check<br/>the database"] --> B["Release backend<br/>on all servers"]
    B --> C["Check the<br/>new table exists"]
    C --> D["Release UI"]
    D --> E["Try one role<br/>with a test user"]
    E --> F["Give custom roles<br/>to users"]
```

The backend can go first: until someone creates a custom role, table access for existing users stays the same.

### Going back to the old version

- **No custom roles given yet:** go back at any time. The new table can stay; the old version ignores it.
- **Custom roles in use: change those users first.** The old version doesn't know about access per table. It would give them the role's highest access on **all** tables of the base, hidden ones included.

This lists who has to be changed. It only reads.

```sql
SELECT m.user_id, m.scope_id AS base_id, r.name AS role
FROM public.access_members m
JOIN public.access_roles r ON r.id::text = m.role_id
WHERE r.workspace_id IS NOT NULL;
```

## 8. Limits and decisions

| Topic | Now | To decide |
|---|---|---|
| Linked records | A table the user can read also shows the values it links to in a hidden table. With `write`, the user can change those links. | Is this acceptable, or must they be hidden before release? |
| Role names | Unique in the whole installation, so two workspaces can't both have "Sales". | Is this acceptable? |
| Access levels | Only `none`, `read` and `write`. | Do we need more, such as "add but not delete"? The suggestion is to start with three. |

## See also

- [Role access guide](ROLE_ACCESS_GUIDE.md): permissions of each default role, and the API for custom roles
