# Workspace Developer and sereni-auth: feature changes per repository

Covers only the features the plan adds or changes, per repository. The load test, line counts and technical detail are in [DEVELOPER_SECTION_IMPLEMENTATION_PLAN.md](DEVELOPER_SECTION_IMPLEMENTATION_PLAN.md) and [SERENI_AUTH_LOAD_TEST_PLAN.md](SERENI_AUTH_LOAD_TEST_PLAN.md).

A feature that needs both an API and a screen appears in both sereni-base and base-ui.

| Repository | What it is | Features |
|---|---|---|
| sereni-base | Backend API | 34 |
| base-ui | Dashboard screens | 17 |
| sereni-auth (sereni-auth-provider) | Sign-in service | 4 |

## sereni-base

### App users and app access
1. **A token works only in its own app.** A token from App A is refused in App B, including at refresh, sign-out and user info.
2. **App access setting (per workspace):** every app, only apps where the user has a role, or none until chosen. Existing workspaces start on "every app", new ones on "none until chosen".
3. **Access check at sign-in and on every request.** A user without access gets "You don't have access to this app" (403), even where Anonymous rules would allow the request.
4. **Lock-out count before a stricter setting:** the API says how many users would lose access, and can give them access in the same step.
5. **A user's apps** can be read and changed through the API.

### Workspace Developer
6. **Turn on app login for the workspace,** with the bases to turn on. More bases can be turned on later.
7. **Turn off the workspace Developer.** The whole base API stops at once, secret keys included. Users, roles, rules, settings and keys come back when it is turned on again.
8. **No other way to turn a base on** while the workspace is off: not the base's own API switch, start-up jobs or seeding.
9. **Roles made once per workspace** and kept the same in every app. Existing roles are merged at upgrade without giving anyone new access.
10. **Rules grouped by base** for the whole workspace. Rules are still set per base.
11. **Give roles to a user** in every app or in chosen apps.
12. **Workspace login settings:**
    - Default roles and allowed origins apply to the whole workspace.
    - Redirect URLs stay per app.
13. **Sessions show which app** they belong to.
14. **Workspace maintainers** can use the workspace Developer, not only owners and co-owners.
15. **Test as user** works across the workspace.
16. **Deleting a base or workspace** also removes its app or realm in sereni-auth. A realm is kept for 30 days before it is deleted for good.

### Bulk import of app users
17. **Import users** from CSV or JSON:
    - antivirus scan
    - row checks and preview
    - background import that survives restarts
    - invite emails
    - result file
    - audit log entry

### SereniBase roles
18. **Workspace role or base roles, never both** for one person in one workspace.
19. **Add Members on a base** gives Base Maintainer or Base Read only.
20. **Base Maintainers** can view the base Developer but can't create keys.
21. **Read-only roles** lose access to API logs.
22. **Workspace maintainers** can create keys in their own workspaces.

### SereniBase sign-in
23. **Dashboard users sign in through sereni-auth** with the same password, moved at their next sign-in.
24. **Owner sign-up** through sereni-auth.
25. **Invites** through sereni-auth.
26. **Email check** through sereni-auth.
27. **Forgot, reset and change password** through sereni-auth.
28. **Set-password email** after 30 days for users who never signed in during the switch.
29. **Dashboard and app tokens are kept apart:** each is refused on the other side.
30. **Signed-in users keep working** through a short sereni-auth outage.
31. **The answers of `/auth/login` and `/auth/refresh` stay the same,** so base-ui, base-sdk and serenibase-cli keep working.
32. **sereni-auth replaces auth-service** (jwt-provider) for dashboard sign-in:
    - remove the `jwt-provider` service from `docker-compose.all.yaml` and `docker-compose.all.dev.yaml`
    - remove the `AUTH_URL` and `AUTH_JWT_*` settings from config and `.env.example`
    - stop deploying the `services/auth-service` repository (sereni-jwt-provider)

    No feature work is planned in auth-service itself.

### Any time
33. **Own-rows rules work.** (Built. Before, they always gave 403.)
34. **Allowed origins are enforced** on the base API. (Built.) An empty list still allows every origin.

## base-ui

### App access
1. **App access setting** in Login settings, with the lock-out warning before a stricter value.
2. **A user's apps** shown and changed on their detail screen.
3. **"You don't have access to this app"** message where app sign-in is shown.

### Workspace Developer
4. **Developer button on Home.** It shows "Off" until turned on.
5. **Turn-on screen:** choose which bases become apps.
6. **Bases list:** turn bases on and off later.
7. **Turn-off control,** with a warning that the whole base API stops, secret keys included.
8. **Workspace screens:**
   - Overview
   - Login settings
   - Roles & rules grouped by base
   - App users
   - Test as user
   - Documentation

### Base Developer
9. **Hidden until the workspace Developer is on:** no Developer menu item and no `</>` button.
10. **Read-only access table** on each base, with a link back to the workspace Developer.

### API badges
11. **API badges** on:
    - the workspace switcher
    - the Developer button
    - Owner Settings › Workspaces

### Bulk import
12. **Import users button** beside "+ Add user".
13. **Import flow:**
    - template download
    - upload
    - preview with row errors
    - progress
    - result file

### SereniBase roles
14. **Add Users:** one dropdown per workspace (Workspace Maintainer, Read only or Specific bases, with a row per base).
15. **Add Members on a base** opens Add Users with that base chosen.

### SereniBase sign-in
16. **Set-password page** for the email sent to users who never moved.
17. **New sign-in error messages** for the switch.

## sereni-auth

Needed by the features above. Its copy inside sereni-base, at `services/sereni-auth`, is a separate repository.

1. **Disable and enable a realm** without deleting it. Today the only way to disable one also deletes it after 30 days.
2. **Disable and enable one app,** so its tokens stop working at once.
3. **Check app access and the table rule in one call** (`required_roles` on `verify-token`).
4. **Service keys limited to one realm,** needed before production.
