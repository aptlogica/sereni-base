# Base API: quick start

The base API lets your own apps, sites and scripts read and write the records in a SereniBase base over HTTP. Each base has its own API address. Workspaces, bases, tables and fields are still set up in the SereniBase app; the API works with the data inside them.

> **Every request needs an API key** of the base in the `X-Api-Key` header. Only the docs pages (`/docs`, `/redoc`, `/openapi.json`) are open, and they show table and field names.

- Full reference: [openapi.yaml](openapi.yaml) (OpenAPI 3)
- Design and decisions: [API_PLATFORM_FOUNDATION.md](../API_PLATFORM_FOUNDATION.md)

## 1. Turn it on

1. Enable the API for a base, either:
   - in the app: the base's API settings (**Enable API**, for owners and co-owners), or `POST /api/v1/base/{id}/api/enable`, or
   - at startup: `PUBLIC_API_SEED_WORKSPACES=<workspace-slug>` (comma-separated) enables every base of those workspaces; the log prints each address.
2. Copy the **Base URL** shown in the Developer popup, e.g. `http://localhost:8080/api/v1/bs_8f3k2m9qx7`. The `bs_...` part never changes, even if the base is renamed or the API is turned off and on again.
3. Copy a key from **Developer > API keys**:
   - a **public key** (`pk_live_…`) for apps. Roles & rules decide what it can do, and a table without rules is locked.
   - a **secret key** (`sk_live_…`) for servers. It reads and writes every record, so keep it out of apps. Base management also needs its "schema changes" permission, and user management "manage app users".

```bash
export BASE=http://localhost:8080/api/v1/bs_8f3k2m9qx7
export KEY=sk_live_...
curl "$BASE/tables" -H "X-Api-Key: $KEY"
```

Browser apps can call it from any site: CORS is open for the base API (`Access-Control-Allow-Origin: *`), with no cookies involved. For example, from any page's console:

```js
const res = await fetch("http://localhost:8080/api/v1/bs_8f3k2m9qx7/tables", { headers: { "X-Api-Key": "pk_live_..." } });
console.log(await res.json(), res.headers.get("X-Request-Id"));
```

The examples below leave the key out to stay short: add `-H "X-Api-Key: $KEY"` to each.

### App login

Your app's own users sign up and log in at the base's address. These calls work on every base whose API is on, with no switch of their own, and take the public key.

| Call | Body | Does |
|---|---|---|
| `POST /auth/signup` | `email`, `password`, optional `first_name`, `last_name`, `attributes` | Creates a user, with the base's default roles |
| `POST /auth/login` | `email`, `password` | Returns `access_token` and `refresh_token` |
| `POST /auth/refresh` | `refresh_token` | Returns new tokens |
| `POST /auth/logout` | `refresh_token` | Ends the session |
| `GET /auth/userinfo` | | The user of the access token |
| `GET /auth/user-profile` | | The fields sign-up takes |
| `POST /auth/forgot-password` | `email` | Emails a reset link |
| `POST /auth/resend-verification` | `email` | Emails the verification link again |
| `POST /auth/password` | `token`, `new_password` | Sets a password with a link's token |
| `POST /auth/verify-email` | `token` | Verifies the email with a link's token |

```bash
curl -X POST "$BASE/auth/login" -H "X-Api-Key: pk_live_..." -H "Content-Type: application/json" \
  -d '{"email": "asha@example.com", "password": "..."}'
curl "$BASE/tables/Orders/records" -H "X-Api-Key: pk_live_..." -H "Authorization: Bearer <access_token>"
```

- Emails link to the base's first redirect address (**Developer > Login settings**). Without one, sign-up with email verification and password resets answer `409 no_redirect_address`.
- `expand` and filters such as `Customer.Country` also need read access to the linked table.
- Rules that give **own rows** only limit every read, change and delete to the records the user created; another user's record is `404`. A record gets its owner when it is created by a user whose write rule is own rows. Records made in the app, with a secret key or under a write rule for all rows have no owner. A table with own rows can't be reached through `expand` or a link filter (`403`).

## 2. Find your tables and fields

```bash
curl "$BASE/tables"
curl "$BASE/tables/Orders"          # the table with its fields, types and select options
curl "$BASE/tables/Orders/columns"  # every column: database type, nullable, default, primary key, constraints, meta
```

Link fields only reach tables of the same base: a link to a table in another base is not resolved or expanded. Tables and fields can be named or given by ID (`tbl_...`, `fld_...`). Names are exact and case-sensitive, and URL-encoded in paths (`Sales%20Team`, `In%2FOut`). If two items share a name you get `409 ambiguous_name` with their IDs; IDs always work, and apps that must survive renames should use them. Changes made in the app (fields or tables added, renamed or deleted, the API turned off) apply to the next request.

## 3. Read records

```bash
curl "$BASE/tables/Orders/records?limit=20"
curl "$BASE/tables/Orders/records/rec_0190f1a2b3c47d4e8f50123456789a42"
curl -g "$BASE/tables/Products/records/by-key?key[SKU]=A1&key[Region]=EU"   # primary key SKU + Region
```

A record is always found through the table's primary key columns, never through a column named `id`: the `id` column is only the default key, and a table whose key was changed may not have it at all. With the default primary key, a record is found by its record ID (`rec_0190f1a2b3c47d4e8f50123456789a42`). When the table's primary key was changed to other fields, the record's `id` in responses is its row key (the key value for a one-field key, `k1.…` for several fields) and each record carries a `key` object (`"key": {"SKU": "A1", "Region": "EU"}`). Then:

- One record: `records/A1` for a one-field key, `records/<row key>` (the `id` of a record in a response) for any key, or name each key field: `records/by-key?key[SKU]=A1&key[Region]=EU` (by name or `fld_` ID, in any order; values only need URL encoding, so `_`, `/` and spaces are fine). If `id` is a column of the key, it is a key field like any other: `by-key?key[Uuid]=01a1…&key[id]=01a1…`.
- Link fields and link filters take the linked record's `id` the same way: `rec_…` for a linked table with the default key, otherwise its row key or key value.
- Bulk update: `{"records": [{"key": {"SKU": "A1", "Region": "EU"}, "fields": {...}}]}`.
- Bulk delete: `{"keys": [{"SKU": "A1", "Region": "EU"}]}`.

A missing or extra key field, or a field that isn't part of the key, is a `400` saying which; a key that matches nothing is a `404` (*No record with SKU "A1" and Region "FR".*)

```json
{
  "data": [
    {
      "id": "rec_0190f1a2b3c47d4e8f50123456789a42",
      "fields": {
        "Name": "Asha", "Status": "Active", "Price": 499,
        "Customer": [{ "id": "rec_0190f1a2b3c47d4e8f50123456789a12", "Email": "asha@example.com" }]
      },
      "created_at": "2026-11-03T10:15:00Z",
      "updated_at": "2026-11-03T10:15:00Z"
    }
  ],
  "error": null,
  "meta": { "request_id": "req_6f1c...", "next_cursor": "eyJ2Ijoy...", "has_more": true, "limit": 20 }
}
```

Every response has `data`, `error` and `meta`. Empty fields are `null` (or `[]` for lists). `?keys=id` keys `fields` by field ID instead of name.

### Paging

Pass `meta.next_cursor` back as `cursor`, with the same filter and sort, until `has_more` is `false`:

```bash
curl "$BASE/tables/Orders/records?limit=50&cursor=eyJ2Ijoy..."
```

`limit` is 50 by default and at most 200.

The cursor remembers the last record of the page, and the next page starts after it. Records added or deleted while you page don't make a later page skip or repeat a record: a new record shows up if it sorts after where you are, and a deleted one simply isn't there. Every page is equally fast with the default order (by `id`).

One case can still move a record: if a record's **sort value** changes between pages (for example its Price is edited while you page sorted by Price), it can move past where you are (seen twice) or behind it (not seen). Sorting by `id`, the default, is never affected. For a full copy of a table that is being edited, page without `sort`.

Cursors are opaque: don't build or change them. A cursor sorted by a long text field carries that value, so it gets long; send such queries with `POST /records/query`, where the cursor goes in the body.

### Filter, sort and select

```bash
# Status is Active and Price >= 100, newest first, only two fields
curl -g "$BASE/tables/Orders/records?filter[Status]=Active&filter[Price][gte]=100&sort=-created_at&select=Name,Price"

# Text contains (case-insensitive), a list of values, empty fields, linked records
curl -g "$BASE/tables/Orders/records?filter[Name][contains]=ash"
curl -g "$BASE/tables/Orders/records?filter[Status][in]=Active,Paused"
curl -g "$BASE/tables/Orders/records?filter[Notes][is_null]=true"
curl -g "$BASE/tables/Orders/records?filter[Customer][contains]=rec_0190f1a2b3c47d4e8f50123456789a12"
```

Operators: `eq` (default), `neq`, `gt`, `gte`, `lt`, `lte`, `in`, `contains`, `is_null`. Filters are combined with AND. `sort` takes a comma-separated list; `-` means descending, and the primary key columns are always the last tie-breakers. A field can be listed once, and fields after the whole key is in the sort are ignored (they can't change the order). In `select`, `sort` and `filter`, the names `created_at` and `updated_at` mean the record's own values, and `id` means the `id` column when the table has one (`filter[id]=rec_0190f1a2b3c47d4e8f50123456789a12` with the default key; the plain column value otherwise); a field with one of those names, or with `,`, `[` or `]` in its name, must be given by its `fld_` ID.

A field of the linked records can be filtered on, as `Link.Field` or by a lookup's name: `filter[Customer.Country]=India` and `filter[Customer country]=India` (a lookup of Country) both find orders with at least one customer in India. With `none` or `neq`, records with no linked record match too. At most 1000 linked records may match one such condition (else `400`, narrow it); filters follow one link. Lookups can't be sorted by.

Add `count=true` (`"count": true` in `POST /records/query`) for `meta.total`, the number of records the filter matches on every page. It costs one more query, so ask on the first page only.

Formula fields aren't in the API yet: the app calculates their values, so the value stored on the server can be empty or out of date. They will be added once the server calculates them.

### "Or" and "not" filters

Send a `where` tree to `POST /records/query`. A group matches **all**, **any** or **none** of its conditions, and a condition is a `field`, an `op` (default `eq`) and a `value`:

```bash
# Price at least 100, Status Active or Paused, and not paid; highest price first
curl -X POST "$BASE/tables/Orders/records/query" -H "Content-Type: application/json" -d '{
  "where": {
    "match": "all",
    "conditions": [
      { "field": "Price", "op": "gte", "value": 100 },
      { "match": "any", "conditions": [
          { "field": "Status", "value": "Active" },
          { "field": "Status", "value": "Paused" }
      ]},
      { "match": "none", "conditions": [ { "field": "Paid", "value": true } ] }
    ]
  },
  "sort": ["-Price"],
  "limit": 20
}'
```

- `match` is `all` when left out. Groups can hold groups, up to 5 deep, with at most 50 conditions in all (counted together with any `filter[...]`).
- `in` takes a JSON list: `{"field": "Status", "op": "in", "value": ["Active", "Paused"]}`.
- `{"field": "Notes", "op": "is_null"}` finds empty fields.
- `none` counts an empty field as not matching: `none` of `Price < 100` keeps orders without a price.
- The body also takes `select`, `limit`, `cursor` and `keys`. An empty `select` (`[]`) returns all fields, as when it is left out. Everything is optional: an empty body, a `where` that is `null` or `{}`, or a group without conditions lists every record. The same goes for `?where=`, `?where={}` and a bare `?filter=` on GET. Page with `next_cursor`, sending the same `where` and `sort`.
- The same tree works on `GET` as the URL-encoded `where` parameter, combined with any `filter[...]` using AND.
- `POST /records/query` reads every option from the body. Options in the URL, such as `?filter[Status]=Open` or `?keys=id`, are rejected with `400`, which says where to put them; a `filter[...]` becomes a `where` condition. Other URL parameters (cache busters, tracking tags) are ignored. Use `filter[...]` on `GET`.
- The HTTP `QUERY` method works too: `curl -X QUERY "$BASE/tables/Orders/records/query" ...` takes the same body and gives the same answer. Use whichever your client supports; cursors work across both.
- Mistakes say where they are: `where.conditions[1].conditions[0]: No field named "Staus". Did you mean "Status"?`

### Search

`search` finds records where **every word** of the text is in some text field (text, long text, email, URL, phone, single select), ignoring case. `acme corp` finds "Acme Corporation", "Corp Acme", and a record with "acme" in its Name and "corp" in its Notes:

```bash
curl "$BASE/tables/Orders/records?search=acme"
curl "$BASE/tables/Orders/records?search=acme&filter[Status]=Open"   # both must match
curl "$BASE/tables/Orders/records?search=acme%20corp"                # every word, any order, any field
```

- Combined with `filter[...]` and `where` using AND. In `POST /records/query` send `"search": "acme"`.
- Words are split on spaces only, so `C++` and `e-mail` stay whole, and `acme, corp` looks for `acme,` with its comma. A word given twice is searched once.
- At most 200 characters and 10 words; an empty search lists every record. A cursor belongs to its search: send the same `search` with `cursor`.

### Linked records inline (`expand`)

By default a link field holds only each linked record's `id` (and its lookups). `expand` adds the linked record's fields:

```bash
curl "$BASE/tables/Orders/records?expand=Customer"
curl "$BASE/tables/Orders/records?expand=Customer,Customer.Company"   # two levels
curl "$BASE/tables/Orders/records/rec_0190f1a2b3c47d4e8f50123456789a42?expand=Customer"
```

```json
"Customer": [{ "id": "rec_0190f1a2b3c47d4e8f50123456789a12", "Email": "asha@example.com",
               "fields": { "Name": "Asha", "Company": [{ "id": "rec_0190f1a2b3c47d4e8f50123456789a03", "fields": { "Name": "Acme Group" } }] } }]
```

- Up to 2 levels (`Customer.Company`; a third level is a 400) and 5 link fields per request. The first 100 linked records of each link are expanded, and at most 5,000 in the whole request; the rest keep only their `id`.
- Inside an expanded record, its own link fields hold only `id`s, without lookups, unless you expand them too (`Customer.Company`).
- An expanded field is returned even when `select` leaves it out. In `POST /records/query` send `"expand": ["Customer", "Customer.Company"]`.
- Expanding changes what each record shows, not which records are returned. To filter by a linked record's fields, use `Customer.Country` (see Filters).
- Each expanded field is one extra database query per page, however many records the page has.

### Count, sum and group

`POST /records/aggregate` counts, sums and averages the records a filter selects, optionally grouped. `where` and `search` work as in `POST /records/query`, so both select the same records.

```bash
# Orders and revenue per status and month, in India time
curl -X POST "$BASE/tables/Orders/records/aggregate" -H "Content-Type: application/json" -d '{
  "where": {"field": "Status", "op": "neq", "value": "Cancelled"},
  "group_by": ["Status", {"field": "Ordered at", "by": "month"}],
  "metrics": [{"op": "count"}, {"op": "sum", "field": "Price", "as": "revenue"}],
  "timezone": "Asia/Kolkata",
  "sort": ["-revenue"],
  "limit": 20
}'
```

```json
{
  "data": [
    { "group": { "Status": "Open", "Ordered at": "2026-11-01" }, "values": { "count": 12, "revenue": 1840.5 } },
    { "group": { "Status": null,   "Ordered at": "2026-10-01" }, "values": { "count": 1,  "revenue": 0 } }
  ],
  "meta": { "request_id": "req_…", "next_cursor": null, "has_more": false, "limit": 20 }
}
```

- `metrics` (required, 1 to 10): `count` (records), `count_distinct` (different non-empty values), `sum` and `avg` (number fields, including duration in minutes), `min` and `max` (number, date and date-time fields). `as` names the value; by default it's `count` or `<op>_<field name>`, like `avg_Price`; with `keys=id` it uses the field ID, `avg_fld_…`, so a rename doesn't change it. Use `as` for names you rely on.
- `group_by` (up to 3, each field once): text, email, URL, phone, single select, checkbox, number and date fields, and link, multi-select and lookup fields (below). Dates and date-times can be grouped by `day`, `week` (starting Monday), `month` or `year` with `{"field": …, "by": …}`; date-times, including `created_at` and `updated_at`, must say `by`. A period is returned as its first day.
- `timezone` (default `UTC`) decides which day a date-time belongs to: an order at 19:30 UTC on 30 November is in December with `Asia/Kolkata`.
- Empty values make their own group, `null`, sorted last. Empty text counts as empty and an unchecked checkbox as `false`, as in filters. `sum` of no values is `0`; `avg`, `min` and `max` of no values are `null`.
- Without `group_by` the answer is one group, `{"group": {}, "values": {...}}`, even when nothing matches.
- `sort` takes metric names and `group_by` fields (`-` for descending); by default groups come in order. `limit` (1 to 1000, default 100) is the number of groups; `meta.has_more` says more groups matched. There is no cursor for groups.
- `group_by` also takes **link, multi-select and lookup** fields:

  ```json
  { "group_by": ["Customer"], "metrics": [{ "op": "sum", "field": "Price", "as": "revenue" }], "sort": ["-revenue"], "limit": 10 }
  ```

  A link group is the linked record, `{"id": "rec_0190f1a2b3c47d4e8f50123456789a12"}`, a multi-select group is the option, and a lookup group is the looked-up value, grouped like that field (a looked-up date can use `by`). Records with no links or no options are the `null` group, and so are links to deleted records.
- A record counts once in **each** group it belongs to: an order linked to two customers counts for both, and a task tagged `urgent` and `bug` counts in both groups. So group totals can add up to more than the overall total. With a lookup, an order whose two customers are both in India counts once for India.
- One link or multi-select field per request, since two would multiply the rows; lookups through that same link can be added (`["Customer", "Customer country"]`). Link, multi-select and lookup fields can't be used in `metrics`.
- Long text, JSON, attachments, users, uuid and formula fields can't be grouped or aggregated yet.
- Options go in the body; `QUERY /records/aggregate` works too.

### Query limits

| Limit | Value | Over it |
|---|---|---|
| Conditions per request, `filter[...]` values and `where` conditions together | 50 | `400`: `at most 50 conditions across filter[...] and where.` |
| Values in one `in` | 100; 200 for `id` (one full page of records) | `400`: `filter[Status][in]: in takes at most 100 values.` |
| Sort fields (the `id` tie-breaker added at the end doesn't count) | 5 | `400`: `sort: at most 5 fields.` |
| `where` nesting | 5 deep | `400` |
| `search` | 200 characters, 10 words | `400`: `search: at most 10 words.` |
| `expand` | 2 levels, 5 link fields, 100 linked records per cell, 5,000 per request | `400`; linked records past the limits keep only their `id` |
| Page size (`limit`) | 200 | `400` |
| Aggregate: metrics / `group_by` fields / groups returned | 10 / 3 / 1000 | `400`; past 1000 groups, `meta.has_more` is true |

### Time limit

A read (list, query, aggregate or get one record) that runs longer than 10 seconds is stopped and returns `503 query_timeout`. Narrow the filter or search, expand fewer fields, or ask for a smaller page.

## 4. Write records

```bash
# Create one (201)
curl -X POST "$BASE/tables/Orders/records" -H "Content-Type: application/json" \
  -d '{"fields": {"Name": "Asha", "Status": "Active", "Price": 499, "Customer": ["rec_0190f1a2b3c47d4e8f50123456789a12"]}}'

# Create many (201), up to 100
curl -X POST "$BASE/tables/Orders/records" -H "Content-Type: application/json" \
  -d '{"records": [{"fields": {"Name": "Ravi"}}, {"fields": {"Name": "Meera"}}]}'

# Update one: only the fields sent change
curl -X PATCH "$BASE/tables/Orders/records/rec_0190f1a2b3c47d4e8f50123456789a42" -H "Content-Type: application/json" \
  -d '{"fields": {"Status": "Paused"}}'

# Update many, up to 100
curl -X PATCH "$BASE/tables/Orders/records" -H "Content-Type: application/json" \
  -d '{"records": [{"id": "rec_0190f1a2b3c47d4e8f50123456789a42", "fields": {"Price": 450}}, {"id": "rec_0190f1a2b3c47d4e8f50123456789a43", "fields": {"Price": 120}}]}'

# Delete one, or many (up to 100)
curl -X DELETE "$BASE/tables/Orders/records/rec_0190f1a2b3c47d4e8f50123456789a42"
curl -X POST "$BASE/tables/Orders/records/delete" -H "Content-Type: application/json" \
  -d '{"ids": ["rec_0190f1a2b3c47d4e8f50123456789a43", "rec_0190f1a2b3c47d4e8f50123456789a44"]}'
```

- **All or nothing.** In a bulk request every record is checked first; if any fails, nothing is written and the error lists each problem with the record's `index`. A bulk update or delete with an ID that doesn't exist returns `404` and changes nothing.
- **Unknown fields are rejected**, not ignored, so typos surface. Read-only fields (lookups, attachments, auto UUIDs, created/modified) can't be written. A user field takes a user ID, or an array of user IDs (stored joined with commas); values are stored as given, without any check yet. A user field that holds several users is filtered with `contains` (one user ID) and `is_null`, and can't be sorted by.
- **Link fields** come back as one object per linked record: its `id` plus every lookup through the link, keyed by the looked-up field's name (`"Email"` above); lookups have no key of their own. To write them, send an array of record IDs or of those objects (only `id` is read). They can only be set when writing one record, and the value replaces the field's links.
- **Value formats** per field type are in [section 6 of the design doc](../API_PLATFORM_FOUNDATION.md#6-field-type-mapping). Dates are `"2026-11-03"`, date-times RFC 3339 (returned in UTC), times `"14:15"` (12-hour input like `"2:15 PM"` is also accepted), durations whole minutes.
- **Field settings apply, as in the app.** Select and multi-select values must be one of the field's options. Email, phone and URL fields are checked only when their check is turned on in the field's settings, with the same rules the app uses; with it off, any text is saved. Decimal values are rounded to the field's decimal places, and percent values to 1 decimal. A rating can't be above the field's highest rating.

### Safe retries

Send an `Idempotency-Key` header (up to 255 characters) on POST requests. A retry with the same key and body gets the first response again (with `Idempotent-Replayed: true`) instead of writing twice. The same key with a different body, or while the first request is still running, is `409 conflict`. Keys are kept for 24 hours.

```bash
curl -X POST "$BASE/tables/Orders/records" -H "Content-Type: application/json" \
  -H "Idempotency-Key: order-2026-11-04-001" -d '{"fields": {"Name": "Asha"}}'
```

## Manage app users from your server (user management)

Your **server** can add and list the base's app users, change their roles and block them, for example after a payment or from your own admin page. It is **off by default**:

1. An owner or co-owner turns it on in Developer > Overview (**User management API**), or with `PATCH /api/v1/base/{id}/api/settings` and `{"user_management": {"enabled": true}}`.
2. Make a secret key with "Can manage app users" (`users_manage`). Keys made before don't have it. Any other key gets `403 forbidden`, and while the switch is off every call is `403 feature_disabled`.

> **Warning: block and unblock work on every base of the workspace.** Roles belong to one base, but an app user has one account for the whole workspace. To take away access to this base only, set their roles to `[]`.

| Method and path | What it does | Applies to |
|---|---|---|
| `GET /users` | List users with a role on this base: `search`, `status`, `limit` (100 at most), `cursor` | this base |
| `GET /users/{user}` | One user | this base |
| `POST /users` | Add a user with roles: `{"email", "password" or "invite": true, "roles": ["editor"]}`. Without `roles`: the base's default roles | account: the workspace; roles: this base |
| `PUT /users/{user}/roles` | Set the full list of roles, e.g. `{"roles": ["editor"]}`. Also gives a user their first role here | this base |
| `POST /users/{user}/block` | Sign the user out everywhere and stop sign-in | **the whole workspace** |
| `POST /users/{user}/unblock` | Let the user sign in again | **the whole workspace** |

- Users without a role on this base are `404`, except for `PUT …/roles`.
- A list page can hold fewer users than `limit`, or none. Keep reading until `meta.next_cursor` is null.
- A pending user (invited, or not verified yet) can't be blocked or unblocked: `409 conflict`.
- Rules for Anonymous that also apply to signed-in users, and rules for Authenticated, still hold for a user without roles.
- Sign-up (`/auth/signup`) takes no role, because anyone can call it with the public key. Use `POST /users` from your server.
- `409 user_exists`: the account may come from another base of the workspace. Give it a role with `PUT …/roles`.
- Editing and deleting users is done in Developer > App users.
- Never call this from a browser or a mobile app: it needs a secret key. Check on your server that the person asking may do it.

```bash
curl -X PUT "$BASE/users/5f0c0a52-7d0e-4a5e-9b6e-0d1f3f1f9a11/roles" -H "X-Api-Key: $KEY" \
  -H "Content-Type: application/json" -d '{"roles": ["editor"]}'
```

## 5. Change the schema (base management)

Base management lets your **server** create, change and delete tables, columns, constraints and the primary key. It is **off by default**:

1. An owner or co-owner turns it on for the base in the Developer popup (**Base management API**), or with `PATCH /api/v1/base/{id}/api/settings` and `{"base_management": {"enabled": true}}`.
2. Use a secret key with the "schema changes" permission. Any other key gets `403 forbidden`.
3. Writes are made in the name of the user who turned the feature on (the base owner if that user has left). Only one schema change per base runs at a time (`503 unavailable` if one is still running after 30 seconds).

While the feature is off, the write routes answer `403 feature_disabled`, and the base's `/docs`, `/redoc` and `/openapi.json` do not list them. `GET /tables`, `GET /tables/{table}` and `GET /tables/{table}/columns` are listed under Base management too, so they are hidden with it, but they keep working while it is off, with any key the rules allow to read.

| Method and path | What it does |
|---|---|
| `POST /tables` | Create a table, optionally with `columns` (there is never a default Title column). A failed step removes the half-built table |
| `PATCH /tables/{table}` | Rename or change the description. IDs survive renames |
| `DELETE /tables/{table}` | Delete a table and its records. `409 in_use` lists link columns in other tables that point at it, unless `?force=true` |
| `POST /tables/{table}/columns` | Add a column: `title`, `uidt`, `meta` (also holds `default` and `id_generation`), optional `constraints` (`unique`, `check`) |
| `PATCH /tables/{table}/columns/{column}` | Rename, change options or the type. `?dry_run=true` previews a type change; `409 conversion_not_allowed` lists the allowed types |
| `DELETE /tables/{table}/columns/{column}` | Delete a column. `409 in_use` lists dependents; `?force=true` is needed when it holds data |
| `POST /tables/{table}/columns/reorder` | Move a column `before` or `after` another |
| `GET /tables/{table}/constraints` | List unique and check constraints (`?type=unique` or `check`) |
| `POST /tables/{table}/constraints` | Add a unique constraint or a check constraint with a structured condition |
| `POST /tables/{table}/constraints/check` | Dry run: duplicates, or how many records break a condition |
| `PUT /tables/{table}/constraints/{constraint}` | Change title, columns or condition (the type cannot change) |
| `DELETE /tables/{table}/constraints/{constraint}` | Drop a constraint |
| `GET /tables/{table}/primary-key` | Show the key columns and the possible key columns |
| `PUT /tables/{table}/primary-key` | Set the key to one or more columns: text, email, phone number, url, uuid or number fields (no empty values, unique together), only while the table has no link fields. Once the default `id` is not in the key it is an ordinary field and can be deleted; key columns can't be |

```bash
# Add a column that must be unique and contain an @
curl -X POST "$BASE/tables/Orders/columns" -H "Content-Type: application/json" -d '{
  "title": "Email", "uidt": "email",
  "constraints": { "unique": true,
    "check": { "category": "text", "where": { "all": [ { "column": "Email", "op": "contains", "value": "@" } ] } } }
}'

# A column with a default value (a setting, so in meta)
curl -X POST "$BASE/tables/Orders/columns" -H "Content-Type: application/json" -d '{
  "title": "Status", "uidt": "text", "meta": { "default": "draft" }
}'
```

### Check conditions

A check constraint (`constraints.check.where` on a column, or `check.where` on `POST /tables/{table}/constraints`) takes a condition as JSON. The server compiles it to the SQL inside `CHECK (...)`; nothing you send is run as SQL.

**Groups.** An object with exactly one key holding a non-empty array:

| Key | True when | SQL |
|---|---|---|
| `all` | every item is true | `a AND b` |
| `any` | at least one item is true | `a OR b` |
| `none` | no item is true | `NOT (a OR b)` |

Each item is a condition or another group. Groups nest up to 5 deep, with at most 50 conditions in all.

**Conditions.** `{"column": "Price", "op": "gte", "value": 0}`: `column` is a name or `fld_` ID, then `op`, then `value` where the operator takes one. Any other key is refused.

| `op` | `value` | Works on | Meaning |
|---|---|---|---|
| `eq`, `neq` | string, number or true/false | any column | equal, not equal |
| `gt`, `gte`, `lt`, `lte` | string, number or true/false | any column | greater / less than (or equal) |
| `in` | array of 1 to 100 such values | any column | equals one of them |
| `contains`, `starts_with`, `ends_with` | string (`%`, `_` and `\` match themselves) | text columns only | text match |
| `not_empty` | none | text columns only | not null and not blank |
| `is_null`, `is_not_null` | none | any column | has no value / has a value |

A value for `is_null`, `is_not_null` or `not_empty` is refused; a missing value for the others is refused too. Links and lookups can't be used: they have no value of their own.

```json
{ "all": [
    { "column": "Email", "op": "contains", "value": "@" },
    { "any": [
        { "column": "Status", "op": "in", "value": ["Open", "Paid"] },
        { "column": "Notes",  "op": "not_empty" }
    ] }
] }
```

**Rules.**
- A column's own check (`constraints.check` in `POST /tables/{table}/columns`) can use that column only. For a condition over several columns, use `POST /tables/{table}/constraints`.
- Existing records must already pass. If any breaks the condition, nothing is added and the answer is `422`. `POST /tables/{table}/constraints/check` counts the records that break it without changing anything.
- A wrong part is named by its path in `details`, for example `constraints.check.where.all[1].op`.
- A column with a check can't also have a `default`.
- **A constraint comes back the way you create it.** `GET` returns `title`, `type`, `columns` (names) and, for a check, `check: {category, where, condition}`. Edit those and send them back with `PUT /tables/{table}/constraints/{constraint}`; `id`, `constraint_name`, `status`, `definition` and `check.condition` are read only and ignored. Leave `check` out of a `PUT` to keep the condition. A check made in the app (not through this API) has no `where`, only `condition`.

Rules worth knowing:

- **System columns** (Id, Created Time and the like) cannot be changed, moved or deleted: `403 system_column`.
- **Column types:** the app's `uidt`. `formula`, `attachment` and `user` answer `422 type_not_supported` until the data API can read and write them; `links` and `lookup` are allowed and take no per-column constraints.
- **Default and ID generation are column settings, so they go in `meta`:** `"meta": {"default": "draft"}` and, on a `uuid` column, `"meta": {"id_generation": {"mode": "auto"}}`. `constraints` takes only `unique` and `check`; `default` or `id_generation` there answers `422`. A default can't be combined with `unique` or `check`. `id_generation.backfill: true` (on a change) fills the empty cells of existing records and is not stored. Links and lookups take neither.
- **Check conditions are JSON, never SQL.** See [Check conditions](#check-conditions) below.
- A name that is already taken is `409 conflict`; all validation problems come back together as `422 validation_failed`.
- Schema changes show up in the data API on the next request; the server also rebuilds its cached schema and OpenAPI spec in the background.

## 6. Errors

```json
{
  "data": null,
  "error": {
    "code": "validation_failed",
    "message": "Some fields have invalid values. Nothing was saved.",
    "details": [{ "field": "Price", "issue": "must be a number" }]
  },
  "meta": { "request_id": "req_6f1c..." }
}
```

| Code | HTTP | When |
|---|---|---|
| `bad_request` | 400 | Malformed JSON, a bad query parameter or where tree, a cursor reused with another filter or sort, the same ID twice in a bulk request |
| `not_found` | 404 | Base, table, field or record doesn't exist, or the base's API is off |
| `ambiguous_name` | 409 | A name matches more than one base, table or field (`details` lists their IDs) |
| `conflict` | 409 | Idempotency key reused with a different body, or still running; or the table was busy with other changes (nothing was saved, try again) |
| `payload_too_large` | 413 | More than 100 records in one request |
| `validation_failed` | 422 | Wrong type, unknown field, read-only field, unknown select option, link field in a bulk write, a duplicate key, a failed check constraint, or a table automation that rejected the change (its own message is shown) |
| `rate_limited` | 429 | More than 600 requests per minute for the base; wait `Retry-After` seconds |
| `internal_error` | 500 | Server error; quote `meta.request_id` when reporting it. If an automation on the table failed, the message says so: check the table's automations |
| `query_timeout` | 503 | A read ran longer than 10 seconds and was stopped; narrow the filter or search, expand fewer fields, or ask for a smaller page |
| `schema_changed` | 409 | A field or table used by the request was changed or deleted in the app while the request was being answered; try again |
| `unauthorized` | 401 | No API key, or one that isn't valid for this base |
| `invalid_token` | 401 | The user's access token is wrong or expired; refresh it |
| `invalid_credentials` | 401 | Wrong email or password |
| `forbidden` | 403 | The access rules don't allow this, or the key may not change the schema |
| `feature_disabled` | 403 | Base management is off for this base; turn it on in the Developer settings |
| `system_column` | 403 | System columns can't be changed, moved or deleted |
| `in_use` | 409 | Other tables, constraints or lookups depend on what you are deleting (`details` lists them) |
| `conversion_not_allowed` | 409 | The column's type can't be changed to that type (`details` lists the allowed types) |
| `type_not_supported` | 422 | `formula`, `attachment` and `user` columns can't be created through the API yet |
| `unavailable` | 503 | Another schema change on this base is still running; try again after `Retry-After` |

Every response has an `X-Request-Id` header equal to `meta.request_id`. You can send your own `X-Request-Id` (up to 64 characters of `A-Z a-z 0-9 _ -`) to trace a request through the server logs.
