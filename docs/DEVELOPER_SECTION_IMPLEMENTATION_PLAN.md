# Workspace Developer and sereni-auth: implementation plan

How to build "SereniBase auth and Developer section: full plan" on the current code. Nothing here is built yet.

Work is split into pull requests (PRs) that can be merged and tested one at a time. Line counts include tests, are estimates from reading the code, and can move by about a quarter either way.

## Decisions

"Proposed" rows are technical choices to confirm in review of the first PR that uses them.

| # | Topic | Decision | Status |
|---|---|---|---|
| 1 | Realms | One per workspace (`ws_…`), one client per base (`bs_…`), as today | Decided, subject to the load test |
| 2 | Turning off the workspace Developer | SereniBase refuses requests at once, and sereni-auth gets real disable and enable calls. Never use realm delete for this | Decided |
| 3 | Which app users may use an app | A workspace setting, **App access**: every app, only apps where the user has a role, or none until chosen. Existing workspaces start on "every app", new ones on "none until chosen" | Decided |
| 4 | Anonymous rules and users without app access | A signed-in user without access gets 403. Anonymous rules don't apply to them | Decided |
| 5 | Access-role check | A new `required_roles` field on `verify-token`, so one call checks access and the table rule | Proposed |
| 6 | Phase order | As in the full plan: 0, 1, 2, 3, 4, 5 | Decided |
| 7 | SereniBase users who never sign in during the switch | Set-password link after 30 days, then the old auth service is turned off | Decided |
| 8 | Linking a SereniBase user to sereni-auth | Use the existing, unused `users.external_id` (uuid) instead of a new `auth_subject` column | Proposed |
| 9 | If the load test fails | Several sereni-auth servers, with workspaces spread over them. Keep one realm per workspace | Decided |
| 10 | Secret keys while the workspace Developer is off | They stop working too. Turning it on again brings the same keys back | Decided |

## Summary

| Phase | What ships | PRs | Lines | Repositories |
|---|---|---|---|---|
| 0 | Load test, and a go or no-go on one realm per workspace | 1 | 400 | sereni-auth |
| 1 | A token works only in its own app, and only for users with access | 4 | 1,450 | sereni-auth, sereni-base, base-ui |
| 2 | Workspace Developer | 6 | 5,600 | sereni-base, base-ui |
| 3 | Bulk import of app users | 2 | 2,300 | sereni-base, base-ui |
| 4 | The 6 SereniBase roles | 2 | 1,000 | sereni-base, base-ui |
| 5 | SereniBase sign-in on sereni-auth | 4 | 3,200 | sereni-base, base-ui |
| Any time | Own-rows rules, allowed origins | 2 | 1,070 | sereni-base |
| Before production | Realm-limited service keys | 1 | 500 | sereni-auth |
| | **Total** | **22** | **about 15,500** | |

## Until phase 5: tokens in the auth-service log

sereni-auth replaces auth-service (jwt-provider) in phase 5, and no feature work is planned there. Until then, auth-service still issues every dashboard token, and `internal/handlers/auth_handler.go:107` prints each one to its log. Removing that one line now is optional but recommended. Either way, check that stored logs don't hold live tokens.

## Phase 0: load test

The full plan for the test is in [SERENI_AUTH_LOAD_TEST_PLAN.md](SERENI_AUTH_LOAD_TEST_PLAN.md).

**PR 0.1 (sereni-auth).** A script that creates 500 realms, 10,000 users and runs 300 logins a minute, then reports login, `verify-token` and admin-call times and the restart time.

**Go when** (proposed limits):
- login p95 is under 1 second and `verify-token` p95 under 50 ms
- creating a realm stays under 10 seconds at 500 realms
- a restart with 500 realms takes under 5 minutes

**If it fails,** use several sereni-auth servers. The test result gives the number of realms per server. This adds about 300 lines to phase 1: a server column in `workspace_auth_realm`, one client per server in `providers/sereniauth`, and a rule that places new workspaces. A workspace stays on its server; moving one is not covered.

## Phase 1: sign-in per app

### PR 1.1: sereni-auth calls

- `POST /realms/{realm}/disable` and `/enable`, using the existing `SetRealmEnabled`. They never schedule a deletion. Today only `DELETE` disables a realm, and it deletes the realm for good after 30 days.
- `POST /realms/{realm}/applications/{client_id}/disable` and `/enable`. `verify-token` refuses tokens of a disabled application.
- `required_roles` on `verify-token`: the user must hold at least one of these application roles as well as pass `author`. A new refusal code, `app_access_required`, tells it apart from a rule refusal. It works with a token and with `user_id` (Test as user).

Files: `internal/handler/auth.go`, `admin_realms.go`, `internal/router/router.go`, `internal/access`, `internal/providers/auth/keycloak/clients.go`.

### PR 1.2: access role and one shared check (sereni-base)

- Create an access role, `app-access`, in every application (`createApplication` in `appauth/service.go`). Reserve the name in `validRoleName`, and hide it from the rules grid and role lists.
- Add one helper in `appauth/requests.go` that every `verify-token` call goes through. It fills in `application`, adds `required_roles` from the App access setting, and fails if `application` is empty. `rule` and `TestAccess` use it. A CI check blocks other callers.
- In `decide`, an `app_access_required` refusal is final: anonymous rules are not tried.
- `SignIn`: after login, make the same check. Without it, end the new session and answer 403 "You don't have access to this app".
- `Refresh`, `SignOut` and `UserInfo`: refuse a token issued for another app.

`application` already comes from the key in practice: `CheckKey` refuses a key of another base. This PR adds the tests that keep it so.

### PR 1.3: the App access setting (sereni-base)

A new column, `app_access`, in `workspace_auth_settings`, changed with the existing `PATCH /workspace/{id}/app-auth/settings`. SereniBase keeps it, because a sereni-auth realm has no such setting.

| Value | Who may use an app | Sent as `required_roles` |
|---|---|---|
| `every_app` | Every active user of the workspace, as today | Nothing |
| `with_role` | Users with `app-access` or any custom role in that app | `app-access` and the custom roles |
| `chosen` | Users given access to that app | `app-access` |

- The setting is read on each request, so a change applies to existing and new users at once, and no migration job is needed.
- **Existing workspaces start on `every_app`**, so the release locks nobody out. New workspaces start on `chosen`.
- `with_role` arrives with PR 2.3, which adds the workspace's list of roles. Until then the API refuses that value.
- Changing to a stricter value can lock people out. The answer first says how many users would lose access, and the owner can give them access in the same step. That is a background job that can be repeated safely.

### PR 1.4: app access in the UI (base-ui)

The App access setting in Login settings, with the warning before a stricter value. Show and change a user's apps on their detail screen.

**Done when**
- App A's token on App B returns 401 `wrong_audience`.
- A user without access gets 403 at sign-in and on every route, also when anonymous rules would allow the call.
- App A's refresh token is refused with App B's key.
- Users who existed before the release can still use their apps.
- Each App access value is tested for a user with and without access.

## Phase 2: workspace Developer

### PR 2.1: turn on and off (sereni-base)

| Route | What it does |
|---|---|
| `GET /workspace/{id}/app-auth` | Status, and the list of bases with on or off |
| `POST /workspace/{id}/app-auth` | Turn on: realm, then a client for each base in `base_ids`. A failed base doesn't undo the others |
| `DELETE /workspace/{id}/app-auth` | Turn off. Users, roles and rules are kept |

- Split `enableRealm` from `enable`, so the realm no longer comes with the first base.
- **Keep settings when turning on again.** Today `enableRealm` sends `DefaultRealmSettings()` whenever the realm exists, which would overwrite saved password, session and profile settings. Send defaults only for a realm that never reached "on".
- **Close the side doors.** `POST /base/{id}/api/enable`, `POST /base/{id}/app-auth`, `EnsureLogins` at start-up and `SeedAPIBases` must not turn anything on in a workspace that is off.
- Workspaces whose realm is already "on" stay on. Workspaces with a base API but no realm get one once, at upgrade.
- Base API requests are refused while the workspace is off, including those with a secret key.

### PR 2.2: deletes (sereni-base)

- Deleting a base deletes its client. Read `client_id` before the delete: the `base_auth_app` row goes with the base.
- Deleting a workspace schedules its realm for deletion (30 days).
- A failed call must not block the delete. Save it and retry at start-up.

### PR 2.3: roles once per workspace (sereni-base)

- Turn on the `with_role` value of App access.
- New table `workspace_app_role` (workspace, name, description), the source of truth. Each client holds a copy.
- Move `/base/{id}/app-roles` to `/workspace/{id}/app-roles`. Create, rename and delete run on every client. A client that fails is marked pending and retried by "Sync now", as grants are today.
- **Upgrade:** the workspace gets every role name found in its bases. A role missing from a base is added there without rules, so nobody gains access. If descriptions differ, the oldest base's is kept.
- `PUT /workspace/{id}/app-users/{uid}/roles` takes roles and either every app or a list of apps. Roles users hold today are not changed.
- Rules stay per base. `GET /workspace/{id}/app-rules` returns them grouped by base, loading one base at a time, because `loadGrid` makes a call for each role.

### PR 2.4: settings, sessions and access (sereni-base)

- Move default roles and allowed origins to the workspace. Redirect URLs stay per app. On upgrade, combine the origins of all bases, but leave the list empty (every origin) if any base that is on has none. Keep default roles per base until an owner saves the workspace setting, because combining them could give new users more than today.
- Label each session with its app.
- Let the workspace's maintainers use the workspace Developer routes, checked against that workspace.

### PR 2.5: workspace screens (base-ui)

Developer button on Home, turn-on screen, Bases list, Login settings, Roles & rules by base, App users, Test as user, Documentation. Reuse the screens in `src/pages/developer/screens`, with a workspace route beside `DEVELOPER_ROUTE`.

### PR 2.6: base screens and badges (base-ui)

Hide Developer in `BaseMenu.tsx` and `HeaderMembers.tsx` until the workspace is on. Show a read-only access table and a link back to the workspace. Add API badges to the workspace switcher, Developer button and Owner Settings.

**Done when**
- A new workspace can be turned on with two bases, and a user created once can be given a role in both.
- Turning off and on again keeps users, roles, rules and login settings.
- No route turns on a base in a workspace that is off.
- A maintainer of workspace A gets 403 on workspace B.

## Phase 3: bulk import

Owners, co-owners and workspace maintainers can import. Maintainers get Developer access in PR 2.4, so this does not wait for phase 4.

**PR 3.1 (sereni-base)**
- Table `app_user_import`, and the three routes in the full plan.
- Scan first with `ScanReader`, as `import_service.ScanFile` does. A threat or an unreachable scanner rejects the file.
- Limits from settings: 5 MB and 1,000 rows by default.
- Create 5 users at a time. Save the result of each row, so a restart continues instead of starting again.
- Invites go through the email outbox, with a limit per minute.
- Escape cells starting with `=`, `+`, `-` or `@` in the result file.
- Audit: the `global_audit_logs` table exists, but nothing writes to it. This PR adds the first writer.

**PR 3.2 (base-ui)**
- Template download, upload, preview with row errors, progress and result file.

**Done when** 1,000 rows import across a server restart without duplicate users or invites, and an infected file is refused before it is read.

## Phase 4: SereniBase roles

The six roles exist already (`constant.go`, with `user` as "no access"), so this phase changes rules, not names.

**PR 4.1 (sereni-base)**
- A person has either a workspace role or base roles in a workspace, never both. Refuse mixed requests. For existing mixed memberships the workspace role wins; list them in the log before changing anything.
- Base Maintainers can view the base Developer but not make keys.
- Read-only roles can no longer read API logs (`GET /base/{id}/api/logs` is open to every member today).
- Workspace maintainers can create keys in their own workspaces.

**PR 4.2 (base-ui)**
- One dropdown per workspace in Add Users: Workspace Maintainer, Read only or Specific bases, with one row per base. "Add Members" opens it with that base chosen.

**Done when** there is a test for every cell of the role table in the full plan.

## Phase 5: SereniBase sign-in

Release this phase on its own. It affects every dashboard user.

**PR 5.1: provider.** A sereni-auth version of `Login`, `RefreshToken` and `ValidateToken`, chosen with `AUTH_PROVIDER`. The `Login` request needs the password, which the interface doesn't carry today. Tokens are checked locally with cached keys: signature, issuer, expiry, type and audience. Create the `platform` realm and the `serenibase-dashboard` application at start-up.

**PR 5.2: moving users.** On sign-in, check the local hash, create the user in sereni-auth, and save its ID in `external_id`. From then on sereni-auth checks the password. The local hash stays until PR 5.4. If any step fails, the user still signs in the old way. Start with a loose password policy: passwords that are valid today must not be refused during the move.

**PR 5.3: account flows.** Owner sign-up (also `scripts/register_owner.go`), invites, email check, forgot, reset and change password.

**PR 5.4: switch and clean up.** Accept both tokens during the switch. After 30 days, send set-password links to users who have not moved. Once the switch is confirmed, clear all local hashes, remove the `jwt-provider` service from the compose files and the `AUTH_URL` and `AUTH_JWT_*` settings, and stop deploying auth-service.

- The answers of `/auth/login` and `/auth/refresh` stay the same: base-ui, `base-sdk` and `serenibase-cli` depend on them.
- **Rollback works until the hashes are cleared.** A user who changed their password after moving would need a reset, because the old hash has the old password.

**Done when**
- A user signs in before, during and after the switch with the same password.
- App tokens are refused on the dashboard, and dashboard tokens on the base API.
- Signed-in users keep working for a short time when sereni-auth is down.

## Any time

- **Own rows:** add `created_by_app_user`, fill it on create, and filter by it in records, aggregate, expand and linked filters. Rows that exist already have no owner, so "own rows" users won't see them.
- **Allowed origins:** check them per base in `middleware/cors.go`. A preflight carries no API key, so look the base up from the URL. An empty list keeps allowing every origin, as today.

## Risks

| Risk | What we do |
|---|---|
| The load test fails | It runs first; several servers keep the design |
| Current app users are locked out | Existing workspaces start on "every app"; a stricter value warns first |
| Copies of a role get out of step | One source of truth, a pending state and "Sync now" |
| Extra load on every request | `required_roles` avoids a second call |
| Nobody can sign in to SereniBase | Both sign-ins work during the switch, and hashes are kept until it is confirmed |

## Not in this plan

Several bases in one app (phase 6), and bulk create-user in sereni-auth. Import works without it.
