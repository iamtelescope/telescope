---
title: 'List endpoints'
description: 'How lists are paged, searched and sorted on the server, and which layer owns which part of it.'
---

Every list the UI reads is paged, searched and sorted by the server: sources,
connections, users and groups, saved views, API tokens, and the role bindings
of a source or a connection. Sources are the reference implementation; the
others follow the same recipe.

## The `/ui/v1` contract

```
GET /ui/v1/sources?limit=25&offset=50&q=prod&sort=slug&order=desc
```

| Parameter | Meaning                                                                                                                           | Default |
| --------- | --------------------------------------------------------------------------------------------------------------------------------- | ------- |
| `limit`   | Page size. `0` means the default; above `200` clamps.                                                                             | `25`    |
| `offset`  | Rows to skip. Must not be negative.                                                                                               | `0`     |
| `q`       | Quick search, case-insensitive substring. ≤ 256 chars.                                                                            | none    |
| `sort`    | Sources accept `name`, `slug`, `kind`, `type`, `connection`, `description`, `created_at` or `updated_at`. API names, not columns. | `name`  |
| `order`   | `asc` or `desc`.                                                                                                                  | `asc`   |

An entity may add its own typed filters:

- Sources and connections take `access=use` to keep only the rows the caller
  can query or bind a source to (the default, `read`, is everything visible).
- Connections take `kind=<clickhouse|starrocks|docker|kubernetes>`, validated
  against the registered datasource kinds.

Connections sort by `name`, `slug`, `kind`, `description`, `created_at` or
`updated_at`.

Roles (`/ui/v1/rbac/roles`) are built-in ones from code and custom ones from
the `roles` table, at most a few hundred per kind, so the page is cut in memory:
the kinds the caller may see, `q` on the name and the slug, `kind` for one kind,
sort by `type` (the default: kind, then slug), `name`, `slug` or
`binding_count`. The grant pickers do not page: `grantable-roles` on a source,
a connection or a service account, and `/ui/v1/rbac/grantable-roles` for global
roles, answer every role of the kind with whether the caller may grant it there
and, if not, the permissions they lack.

Users and groups (`/ui/v1/rbac/users`, `/ui/v1/rbac/groups`, and the open
`simple-users` / `simple-groups` used by pickers) have no per-row visibility:
the full lists are gated as a whole on `global_read_user` and
`global_read_group`. The simple ones open with the same permission, or with
`grant` on any source, connection or service account, or `manage_guardrails` on
any source or connection - whoever has a picker to fill. Users sort by `username`, `first_name`,
`last_name`, `is_active` or `last_login` (never-logged-in users count as the
oldest) and `q` matches username, first name, last name and the full name
(`first last`). Groups sort by `name`, `slug`, `user_count`, `created_at` or
`updated_at`, and `q` matches the name.

Only the gated user list also matches `q` against the names of a user's groups.
The open `simple-users` does not: there, a search by group name would tell
anyone who is in which group.

A group - in the list and in `GET /ui/v1/rbac/groups/:slug` alike - carries the
count of its members, not the members. They are paged on their own:
`GET /ui/v1/rbac/groups/:slug/members`, gated on `global_read_group` like the
group,
sorting by the user keys and `joined_at`, `q` matching username, first, last and
full name. A missing group is "group not found", not an empty page.

`/ui/v1/rbac/users` also takes `exclude_group=<slug>`, which leaves that group's
members out - the candidates the "add to group" picker offers. The open
`simple-users` does not: there it would tell anyone who is in which group.

The open lists sort only by what they show: `simple-users` by `username`,
`first_name` or `last_name`, `simple-groups` by `name`. Ordering by a field
that is not in the response - `last_login`, `is_active`, `user_count` - would
reveal it through the order of the rows.

The rest:

- **Saved views** (`/ui/v1/sources/:slug/saved-views`) come in a fixed order -
  the caller's own first, then the source's, then other people's shared ones,
  by name within each - so `sort` takes only `name`. `q` matches the name,
  description and the columns and query the view restores. The visibility rule
  is the same SQL clause the single lookup uses.
- **API tokens** (`/ui/v1/auth/api-tokens`) are always the caller's own; `sort`
  takes `name`, `slug` or `created`, `q` matches the name. A service account's
  (`/ui/v1/service-accounts/:slug/tokens`) are the same list for that account,
  gated on `read` on it.
- **Role bindings** (`/ui/v1/{sources,connections}/:slug/role-bindings`) need
  `subject=user`, `subject=group` or `subject=service_account` - one table per
  kind, each paged on its own. `user` lists people only; accounts have their
  own table. `sort` takes `name`, `role` or `created_at`; `q` matches the subject's name (and
  a user's full name) and the role. Listing them still needs `grant` on the
  object, checked before anything else.
- **Service accounts** (`/ui/v1/service-accounts`) are filtered per row like
  sources: `read` on the account, through a binding or the global
  `global_read_service_account`. `sort` takes `name`, `created` or `last_used`
  (the latest use of any of its tokens; never-used sorts as the oldest), `q`
  matches the name and description. `mine=true` keeps the accounts the caller
  holds a role on, directly or through a group. It uses
  `rbac.ServiceAccountBindingVisibility`, which ignores global permissions -
  otherwise "mine" for an admin would be every account.

  A row carries owner **counts** (`owner_users`, `owner_groups`,
  `owner_accounts`), not the owners: an account can have any number of them,
  and they are paged on the account's own role-binding list. There is no
  "no active owner" filter: whether anyone stands behind an account is a
  recursion down its chain of owners, too much for every row of every page.
  `has_active_owner` is on the single account (`GET .../:slug`) only.

- **An account's role bindings** (`/ui/v1/service-accounts/:slug/role-bindings`)
  take `subject=user`, `subject=group` or `subject=service_account` and need
  `grant` on the account, like the source and connection lists.
- **An account's grants** (`/ui/v1/service-accounts/:slug/grants`) are what the
  account itself holds: one `UNION ALL` over global, source and connection
  bindings and group membership, paged as one list. Gated on `read`. `sort`
  takes `kind`, `object` or `role`; `q` matches the object's name and slug and
  the role.
- **The audit log** (`/ui/v1/audit`, `/audit/mine`, `/audit/history/:kind/:name`) takes `sort`, the name of a field of
  its filter, and `order`. Each order ends with the time, newest first, and the
  `id`. A field that the caller is not shown (`ip`, `user_agent`) is refused as a
  sort key, like an unknown one: the order of the rows would tell its value.
- **Collected pods** (`/ui/v1/sources/:slug/collected-pods`) are what the
  collector of a Kubernetes source holds. Gated on `read` on the source. `sort`
  takes `context`, `namespace`, `pod`, `phase`, `node` or `workload`; `q` matches
  all six.
- `simple-users` takes `kind=service_account` for the picker that grants a role
  to an account; without it, it lists people only.

The `orphaned-service-accounts` endpoints are not pages: each returns the names
of the accounts an action would leave without an active owner, for the warning
in its confirmation (see
[Service-account graph](/development/architecture/server/auth-and-sessions#service-account-graph)).

- `/ui/v1/rbac/users/:username/orphaned-service-accounts` and
  `/ui/v1/rbac/groups/:slug/orphaned-service-accounts` - deactivating the
  user, deleting the group. Gated on `global_edit_user` and
  `global_delete_group`, like the actions that ask.
- `/ui/v1/service-accounts/:slug/orphaned-service-accounts` - `disable=true`
  (gated on `edit`), or one `owner=<kind>:<name>` per owner binding about to be
  revoked together (gated on `grant`). Accounts the caller cannot read are
  counted in `hidden`, not named.

The answer is the usual envelope with one page in `data`:

```json
{ "result": true, "data": { "items": [ ... ], "total": 340 } }
```

`total` counts every row matching the search and access filter, across all
pages. Invalid values for recognized parameters - a non-integer or negative
limit, a negative offset, an unknown sort key, `order=up`, an unknown access
value or an overlong search - produce HTTP 200, `result: false`, and the reason
in `errors`. Unknown query parameter names are ignored. Empty values use the
defaults.

This contract is the UI's, and it is offset-based on purpose: a person wants
numbered pages, "51-100 of 340" and a page they can link to.

The public API is gRPC, paging by opaque `page_token` and `next_page_token`
(AIP-158) - the shape a program expects when it walks a list end to end. It calls the same domain `ListPage` methods, with
the token wrapping the offset; that is why the transport format is kept out of
the domain (see below). Instead of `q` and a fixed sort, it narrows and sorts
with a FlyQL `filter` and an `order_by` over the object's fields - see
[Filters](#filters).

## The seam: who knows what

Transport parsing, domain validation and SQL construction have separate
owners. Changes that preserve their typed contracts can stay within one layer.

| Concern                                    | Owner              | Package                   |
| ------------------------------------------ | ------------------ | ------------------------- |
| Query-string format, `{items, total}`      | the handler        | `internal/web/weblist`    |
| Defaults, clamps, sort-key validation      | the domain service | `internal/domain/listing` |
| What the caller may see                    | RBAC               | `internal/rbac`           |
| SQL: predicates, ordering, the page window | the store          | `internal/store/postgres` |

- The handler only parses (`weblist.Parse`) and shapes the response
  (`weblist.NewPage`). It knows nothing about SQL or permissions.
- The domain takes a typed query (`sources.ListQuery`: search, access, sort,
  page), normalises it with `listing.Page.Normalize`,
  `listing.NormalizeSearch` and `listing.SortKey`, and returns
  `listing.Result[T]{Items, Total}`. It knows nothing about HTTP.
- The store gets its own parameter struct (`store.SourceListParams`) and a
  `store.Visibility`. `store` imports no domain service and no `listing`
  types; the domain translates.

What the separation gives:

- **Each transport** has its own parser and response shape and calls the same
  domain method. The gRPC API does this: its page token wraps an offset, so
  it has offset semantics.
- **Keyset pagination** is not implemented. The window is `Limit`/`Offset`; a
  cursor needs other page types in the domain and the store.
- **A new filter field** is one line in the list's field definitions (see
  [Filters](#filters)). There is no generic `map[string]any` filter.

## Visibility belongs in SQL

The rule that makes paging correct: **never filter by permission in Go after a
`LIMIT`.** Doing so yields short pages and a `total` that counts rows the caller
cannot see. Visibility is a `WHERE` clause.

`rbac.SourceVisibility(ctx, store, caller, perm)` turns the caller's grants into
a `store.Visibility`:

- If a global role grants the permission, `All: true` - no clause at all.
- Otherwise the source roles that grant it, plus the caller's id and group ids.
  The store turns that into
  `s.id IN (SELECT source_id FROM source_role_bindings WHERE role = ANY($roles) AND (user_id = $user OR group_id = ANY($groups)))`.
- No role grants it: `FALSE`.

Once the page is fetched, the full permission set is computed for **that page's
rows only** (`ComputeSourcePermissionsBulk` on at most `limit` ids), which is
what the UI uses to decide which actions to offer.

The roles that grant a permission are the built-in ones of `rbac.Roles` and
the custom ones of the `roles` table (`rolesGranting`).

## Search

`q` is a quick search: the trimmed string matched with `ILIKE` against a fixed
set of columns (sources: name, slug, kind, description). This is literal text
search, not FlyQL. `/ui/v1` has no structured filter; the gRPC API has one,
see [Filters](#filters).

- **Values only ever travel as parameters.** The pattern is built in Go and
  passed as `$N`; nothing the client sends is concatenated into SQL.
- **LIKE wildcards are escaped.** `\`, `%` and `_` are escaped and every clause
  carries `ESCAPE '\'`, so `a_b` finds `a_b` and not `axb`, and `50%` means the
  three characters.
- **The length limit counts characters, not bytes** (`utf8.RuneCountInString`),
  so a 256-character search in any script is accepted.
- **Only search what the caller can see.** Searching a related object's field
  the caller may not be allowed to read turns the result count into an oracle
  for it. Sources do not search the connection name for that reason. The sort
  by `connection` uses the name of the connection only when the caller can read
  it: a connection the caller cannot read sorts as no connection.

### Ranking

With a search, rows are ranked before the requested order: an exact match on
slug or name first (case-insensitive), then those starting with the search, then
the rest. The requested sort applies within each rank, and `id` breaks ties.

This puts exact matches ahead of prefix and substring matches, which helps
pickers that show only the first page. Names can repeat: if exact matches
exceed the page size, some still fall on later pages.

## Sorting

- Sort keys are API names (`name`, `slug`, `kind`, `created_at`), validated against the
  entity's list in the domain (`listing.SortKey`). An unknown key is rejected,
  never passed through.
- The store maps a key to a column with a `switch` over typed constants
  (`store.SourceSort`). No client-supplied text ever reaches `ORDER BY`.
- Every order ends with `id ASC` as a tiebreaker, even for descending sorts.
  This gives deterministic page boundaries for an unchanged dataset. Inserts,
  deletes and updates between requests can still shift offset-based pages,
  causing a row to be repeated or skipped while browsing.
- `name` and `description` sort by the lower-case value (`lower(s.name)`);
  `slug`, `kind` and `type` sort directly by their columns using the database's
  text ordering.

## Filters

The public API filters every list with FlyQL. `internal/domain/filtering`
holds the machinery; each list declares its fields once, next to its domain
(`sources.Filter`, `rbac.UserFilter`, `rolebinding.Filter(object)`):

```go
filtering.Field{Name: "kind", Column: "s.kind", Type: "text",
	Values: filtering.Enum("CONNECTION_KIND_", "clickhouse", "starrocks", "docker", "kubernetes")}
```

- `Name` is the field's name in the proto message - what the client reads in
  the response is what it filters by. A nested message is a dotted name
  (`subject.kind`), built into FlyQL's nested columns.
- `Column` is the SQL expression, with the list query's alias: a column, a
  subquery (`token_count`), or a constant (`resource.kind` of a binding list
  that is one kind).
- `Type` is the PostgreSQL type the generator compares by.
- `Values` maps an enum's proto value names to the stored values; the literal
  is translated after parsing, so the column stays bare and indexed.
- `Nullable` compares through `coalesce`, because proto3 shows a NULL as
  empty and `""` must find it.

`Set.Compile(filter, orderBy, hidden...)` gives the domain a `WHERE` fragment
and an order column; the store ANDs the fragment, in parentheses, to the
visibility and ends the order with its usual tiebreak. A field the caller is
not shown (the audit log's `ip` without `view_audit_log`) is passed as hidden:
it is unknown to that caller, in the filter, in `order_by` and in the error's
list of known fields - otherwise the filter would tell the value anyway. A
field computed from what the caller may see (a source's `connection`) is
computed the same way in SQL, in a subquery the filter reads from.

A list that is not in SQL (roles, token permissions) uses `Set.Keep`: the same
checks, then FlyQL's matcher over records built from the proto reply.

Three tests keep the definitions honest:

- `filteringtest.MatchesProto` - every field exists in the message with a
  compatible type, enum values match, and every field of the message is
  either filterable or listed as not;
- `filteringtest.FindsByEveryField` - an item read over gRPC is found by each
  of its fields with the value exactly as read;
- `grpcapi.TestFilters_EveryListTakesOne` - every `List` RPC takes `filter`
  and `order_by` and has definitions; the same registry generates
  [API list filters](/api/filters), and a test fails when the page is
  out of date (`TELESCOPE_UPDATE_DOCS=1` rewrites it).

## Paging

- `LIMIT`/`OFFSET`, both as parameters. Large offsets still require the database
  to skip rows; this implementation does not provide keyset pagination.
- `total` is a separate `SELECT count(*)` with the same `WHERE`. Not
  `COUNT(*) OVER()`: that returns no rows, and so no total, once the offset is
  past the end.
- Count and page reads are separate statements without a shared snapshot; a
  concurrent change can make `total` and `items` disagree. If the count is zero,
  the store returns immediately without a page query.
- An offset past the end returns no items and the matching count, which is how
  the UI notices and steps back to the last page (page 1 for an empty list).

## Related objects

A source - in the list and in `GET /ui/v1/sources/:slug` alike - embeds
`connection: {slug, name}`, so neither the source table nor the source page
fetches a connection list to name it.

An embedded object follows its own permissions: the connection is included only
if the caller can read it, and is `null` otherwise, even though the source itself
is visible.

## Internal callers

Code that needs every row - the Kubernetes poller enumerating sources - keeps
an unpaged store method (`ListSources`). Nothing else reads a whole table on a
person's behalf.

## The UI side

Tables consume this contract through `useServerList`, dropdowns and drawers
through `useRemoteSearch`. Both, and what they keep in the URL and in
`localStorage`, are described in [UI: Lists](/development/architecture/ui/lists).

## Adding paging to an entity

1. **Store:** a `<Entity>ListParams` with `Visibility`, `Search`, a typed sort,
   `Desc` and `Window`; a `<Entity>Sort` constant per key; a
   `List<Entity>Page` built from the helpers in `store/postgres/listing.go`
   (`visibilityClause`, `searchClause`, `searchRank`, `whereSQL`, `orderSQL`,
   `windowSQL`).
2. **RBAC:** a `<Entity>Visibility` like `SourceVisibility`, if the entity is
   permission-scoped.
3. **Domain:** a typed `ListQuery`, the allowed sort keys, and a `ListPage`
   method that normalises, resolves visibility, calls the store and computes
   per-row permissions for the page.
4. **Handler:** `weblist.Parse` → `ListPage` → `weblist.NewPage`, with
   `weblist.RespondInvalid` for parameter errors.
5. **UI:** see [UI: Lists](/development/architecture/ui/lists#adding-a-list).
6. **API filter:** field definitions next to the domain, `Compile` in
   `ListPage`, `Where` and `OrderColumn` on the store params; an entry in
   `grpcapi/filters_test.go`'s registry, then `TELESCOPE_UPDATE_DOCS=1` for
   the page; a `FindsByEveryField` integration test.
7. **Tests:** an integration test against Postgres covering visibility (direct
   and via a group), pages covering the set exactly once, an offset past the
   end, LIKE wildcards taken literally, and invalid parameters; and a case in
   the browser suite's `e2e/browser/specs/pagination.spec.ts`, which holds
   every pagination test.
