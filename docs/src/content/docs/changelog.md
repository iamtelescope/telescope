---
title: Changelog
---

## 2026.12.29

Version: **1.4.0**

:::caution[Before you go back to an older version]

Version 1.3.0 and older do not know the row filter: a source that has one gives
all its rows there, and a save of the source removes the filter. If row filters
keep readers apart, take away the access to those sources first.

:::

### Sources

- A source has the setting **Row filter**: a condition that is added to every
  read, so the source gives only the rows that match. It is SQL for ClickHouse
  and StarRocks, checked on the table when you save it, and FlyQL for Docker and
  Kubernetes. It is in the API, MCP and `telescopectl` (`--row-filter`) too. See
  [Row filter](/concepts/source#row-filter).

## 2026.12.29

Version: **1.3.0**

:::caution[Caution]

This release requires database migrations to be run. See
[Database migrations](/howto/migrations) for instructions.

:::

### Security

- A user who can read the logs of a source could stop the whole server with a
  live stream, if a ClickHouse table had a `Map` column with `JSON` or a 128-bit
  or 256-bit integer in it. Now such a column is read, and a failure ends the
  stream only.

### Kubernetes

- **Show contexts** in the form of a Kubernetes connection in **Kubeconfig** mode
  lists every context of the kubeconfig and marks the ones that the filter
  keeps. It asks no cluster. A context is tested by itself, or all matched ones
  after a confirmation. **Include** and **Exclude** add chips that narrow the
  filter. The review step says how many contexts match. This replaces **Test connectivity**
  in this mode.
- **Show namespaces** in the form of a Kubernetes source shows which namespaces
  the settings on the screen keep in each context, before you save.
- The **Status** tab of a Kubernetes source lists each context with its state,
  the time of its last full listing, the number of namespaces, pods and
  containers, and its error, also for a context that was collected before and
  fails now. It names the server process that collects.
- Two new tabs of a Kubernetes source: **Collected**, the pods that the collector
  holds, and **Collector**, the failures of each context and the time of its last
  event.
- Logs of init containers, sidecars and ephemeral containers are read. Each is a
  stream of its own, so a scope can now hold more streams than before: if a
  query is refused, narrow the scope or raise **Max streams**.
- After a restart of a container, the log of the run before it is read too.
- A live stream reads containers that finished between two looks at the cluster,
  such as those of a short Job.
- A container that has not started yet no longer counts as a failed read, and a
  pod that was deleted during a query is named as deleted. See
  [Which logs can be read](/howto/kubernetes#which-logs-can-be-read).

### Queries

- `|int` and `|float` compare a value that is text as a number:
  `LogAttributes.status|int >= 500`. They work in the filter and in the columns, for
  every kind of source (FlyQL 2.3.0). See
  [Numbers in text](/ui/explorer/query#numbers-in-text).
- An `in` list after a transformer works: `message|len in [1, 2]`. Before, it was
  an error.
- A text that is not a number is refused before the query runs when a transformer
  gives a number, as in `message|len = 'abc'`.

### ClickHouse

- The **Status** tab of a source warns when an integer time column holds
  milliseconds, microseconds or nanoseconds. Telescope reads such a column as
  seconds, so the queries of the source find no rows.
- The values of a `JSON` column are shown. Before, the web interface and MCP gave
  `{}`, the API and the CLI gave an unreadable text, and a path in the column,
  such as `attributes.http.status`, was empty. The same is fixed for the types
  `Variant` and `Dynamic`.
- The editor suggests the keys of a `JSON` column.
- A `Map` column with `JSON`, `Int128`, `Int256`, `UInt128` or `UInt256` in it is
  read. Before, a query of such a source failed. A column that holds such a map
  inside another type, such as `Array(Map(String, JSON))`, still cannot be read,
  and the error names it.

### Live streams

- A stream on a ClickHouse or StarRocks source sends rows that were written late.
  Before, a row with a time before the last one sent was lost, with no notice.
  The new option `tail.lookback` (default `10s`) says how late a row can be. Such
  a row comes after newer ones. See
  [Rows written late](/api#rows-written-late).
- More than 11,000 rows with one timestamp no longer hold a stream: it goes on
  from now and says so with a gap.

### Docker

- The list of containers has the running ones first, as the API and the CLI say.
  Before, they were last.
- A log line longer than 16 KB is one row, up to 1 MiB. Before, it came as several
  rows, and JSON in it was not read. In a container with a terminal, extra
  timestamps stood inside such a line.
- The documentation lists every request that a proxy in front of the Docker
  daemon must allow. A live stream needs `GET /containers/{id}/json`, which was
  missing.

### Web interface

- **Load more** under the table of the explorer adds the next, older rows of the
  query that ran, without a new graph or new facets. See
  [Load more](/ui/explorer#load-more).
- The web interface loads no font from Google any more. It loads nothing from
  other sites.
- A menu beside the name of a source in the explorer opens the source, its
  form, its access control and its status.
- **Add defaults** in the severity rules of a source adds mappings for the
  common names of the levels, and only those that are missing. The form says
  when mappings do nothing because there is no extraction rule.
- **Use default kubeconfig** in the form of a Kubernetes connection fills in the
  first path that the server config allows.
- The audit log shows an icon for how a change came in. For a call to the API,
  it names telescopectl and the Terraform provider by their User-Agent. The open
  record stays marked in the table.
- The page of a role says what each permission allows in full, in columns of its
  own. Long lists of permissions are folded, with **show N more**.
- A column in the form of a source opens with a click anywhere on its header.
- Side panels have a visible edge in the dark theme, and the text of a table
  lines up with the heading above it.
- A wide table scrolls sideways in its own frame, not with the page.
- Dates have one format everywhere, `2026-12-23 14:05:09`, in the time zone of
  the browser. A tooltip gives the distance, UTC and the name of the zone.
- The audit log sorts by any column, and the names of objects in it are links.
  **Reset to default** in **Columns** brings the first set of columns back.
- The page of a user and the members of a group show where an account signs in:
  local, GitHub or the OIDC provider. A GitHub account links to its profile after
  its next sign-in. In a group this needs the permission `global_read_user`.
- **Managed by** is a column of its own in every list. **Remove from ...
  management** removes the label of the tool from an object or a role binding.
- A closed column in the form of a source shows its settings as icons that you
  can click, and a search narrows the list of columns.

### CLI

- `unmanage` removes the label of the tool that manages an object:
  `telescopectl source unmanage SLUG`. Every kind of object with a label has it.
  `binding list -o wide` shows the label and the `uid` of a binding.
- `diff` right after `apply` finds no difference. Before, it showed the defaults
  that the server fills in and its order of columns as changes. When the server
  cannot work out the result, `diff` says why and compares the file as it is
  written.

### MCP

- The tools that create or change an object, and `grant_role`, take `manager`.
  An empty one removes the label. The new tools `set_user_manager` and
  `set_role_binding_manager` do the same for a user and a role binding.

## 2026.12.23

Version: **1.2.0**

:::caution[Caution]

This release requires database migrations to be run. See
[Database migrations](/howto/migrations) for instructions.

:::

### Security

- A connection no longer shows `kubeconfig_hash`, the SHA-256 of its stored
  kubeconfig. Anyone who could read the connection could use it to test
  guesses of a weak secret in the kubeconfig offline. The migration deletes the
  stored hashes. The field stays in the gRPC API, deprecated and always empty.
- A grant, a revoke and a change of a group's members check the caller's rights
  again inside the transaction that makes the change. Before, a caller whose
  role was taken away at the same moment could still finish the change.
- A permission refused in a dry run (`validate_only`) is in the audit log. A
  dry run of a connection no longer shows whether a sent secret is the stored
  one.

### API

- A user of an OIDC provider cannot be added by hand to a group that the
  `group_mapping` of the provider names, or removed from it, in any interface:
  the next sign-in would undo it. Service accounts, local users and users of
  other providers can.
- The `etag` of most objects changes once with this upgrade. An `etag` read
  before it gives one `ABORTED`: read the object again.
- The Go client reads responses of up to 32 MiB instead of 4.
- A connection shows `secret_states`: for each set secret, an opaque
  `revision` and the time it last changed. A new value gets a new revision;
  the same value sent again keeps it. The web interface shows the time.
  While servers of the old and the new version run side by side, a value
  changed through the old one keeps its revision.
- A role binding and a group membership have a `uid`. `GrantRole` and
  `AddGroupMembers` take `require_new` to fail with `ALREADY_EXISTS` instead
  of returning what is there; `RevokeRole` and `RemoveGroupMembers` take the
  `uid` to remove only that grant or membership.
- `SetRoleBindings` and `SetGroupMembers` make a whole list exact in one
  transaction, with the `revision` that `ListRoleBindings` and
  `ListGroupMembers` now return, and `validate_only` to see what would
  change. They refuse a list that takes away the caller's own right to change
  it, and a group whose members come from OIDC, which a group shows as
  `oidc_managed`. A list takes up to 10000 entries.
- New error reasons: `ALREADY_EXISTS`, `REVISION_MISMATCH`, `LOSES_ACCESS`,
  `OIDC_MANAGED_GROUP`. Every create of something that is already there
  gives `ALREADY_EXISTS`, with its old status code.
- A user has an `etag`, which `SetUserActive` and `RegenerateInvite` take. A
  sign-in does not change it.
- An OAuth grant has a `uid` and an `etag`, which `UpdateOAuthGrant` and
  `DeleteOAuthGrant` take.
- `DeleteToken` and `DeleteServiceAccountToken` take the token's `uid`, so a
  token made again with the same slug is not deleted by mistake.
- `GetDefaultGuardrails` returns the guardrails a new connection or source
  starts with.
- `CreateUser` takes `active`: with false, the user cannot sign in until
  `SetUserActive` activates them.
- The field errors of `UpdateGuardrails` name the field of the request:
  `guardrails.timeout`, not `limits.timeout`.
- A malformed `uid` in `RevokeRole` and `RemoveGroupMembers` is
  `INVALID_ARGUMENT`.
- The retry policy of the Go client also sends a change again when the server
  refused it for the API rate, before it started.
- `CreateServiceAccount` with `active` false fails with `INVALID_ARGUMENT`
  instead of making an active account. Make it inactive with
  `UpdateServiceAccount`.
- `UpdateOAuthGrant` with an `expire_time` after the end the grant was approved
  with fails with `INVALID_ARGUMENT` instead of moving it to that end. No
  `expire_time` still means that end.
- Objects have a `manager`: the label of the tool that manages them, such as
  Terraform. A change or a delete of an object with a label fails with the new
  reason `MANAGED_ELSEWHERE`, unless the call sets `ignore_manager` or names the
  same label in its `update_mask`. To clear a label needs `ignore_manager` too.
  `SetUserManager` and `SetRoleBindingManager` set the label of a
  user and of a role binding. The members of a group with a label change only
  with `ignore_manager`. See [Managed objects](/api#managed-objects).

### Managed objects

- The web interface says which tool manages an object: connections, sources,
  roles, groups, users, service accounts, saved views, guardrails, overrides,
  system settings and role bindings. It asks before it changes or deletes any
  such object.
- `telescopectl` asks on a terminal; without one, it needs
  `--ignore-manager`. `--force` of `apply` and `edit` does not confirm it. A
  manifest has no `manager`: the label is for the tool that manages the object.
- An MCP tool changes such an object only with `ignore_manager`. The tools
  show the label as `manager`.

## 2026.12.21

Version: **1.1.0**

:::caution[Caution]

This release requires database migrations to be run. See
[Database migrations](/howto/migrations) for instructions.

:::

### API

- The gRPC API can do all that the web interface does, so a script or a
  command line tool needs no other way in. New methods:
  - `TestConnection` tests settings that are not saved, alone or over a stored
    connection with its secrets. For Kubernetes it names the matched contexts.
  - `GetConnectionStatus`, `GetSourceStatus` and
    `GetKubernetesMetadataStatus` show the state of a connection, a source and
    the collector of Kubernetes pods.
  - `QueryColumnValues` lists the values of a column, for completion.
  - `QueryKubernetesStreams` lists the containers a Kubernetes read goes to,
    and `QueryDockerContainers` the containers of a Docker daemon.
  - `ListGrantableRoles` tells which roles the caller can grant on a resource.
  - `ListSubjects` lists the users, groups or service accounts to pick for a
    grant, by name only. A caller who may grant a role somewhere can use it
    without the global permission to read users or groups.
  - `GetOrphanedServiceAccounts` tells which service accounts a change would
    leave without an active owner.
  - `ListGuardrails` lists the guardrails of every connection and source.
  - `GetAuditFilterSchema` lists the fields of the audit log filter.
- A connection, a source, a saved view and a service account show the
  caller's `permissions` on it.
- Every object you can change has an `etag`. Send it with an update or a
  delete, and if the object changed after you read it, the call fails with
  `ABORTED` and nothing is written.
- Create, update and delete take `validate_only`: the server makes every check,
  permissions included, and saves nothing. With `unchecked_secrets` a dry run
  of a connection counts the named secrets as sent without their values.
- An update that changes nothing writes nothing: no audit event and no new
  `etag`. A password sent again with the same value is no change.
- A field named in `update_mask` without a value gets what create would give
  it. `UpdateServiceAccount` with `active` in the mask and no value now makes
  the account active; it used to disable it.
- `CreateSavedView` keeps the `slug` it is given, and refuses one the source
  already has with `ALREADY_EXISTS`. Without a slug the server still builds
  one from the name.
- The Go client takes `WithTokenSource`, which asks for the token before every
  call, for a token that is renewed while the client lives.
- The Go client has `Invoke` and `NewStream`: a call of any method by its full
  name, with the same errors and retries as the typed methods.
- A field the server shows only once, such as the secret of a new key or an
  invite code, has the field option `(telescope.v1.output_secret)` in
  `telescope/v1/field.proto`, and a method that issues it has the method option
  `(telescope.v1.issues_secret)`, so that a client can find both itself.
- See [gRPC API](/api).

### telescopectl

- New command line client `telescopectl`: everything the web interface does,
  over the gRPC API, for people, scripts and AI agents. It signs in with the
  browser, a code typed on another device, or an API key. It comes in the
  release with the same version as the server: Homebrew
  (`brew install iamtelescope/tap/telescopectl`), archives for Linux, macOS
  and Windows, deb and rpm, and the image
  `ghcr.io/iamtelescope/telescopectl`. See [telescopectl](/cli).

### Sign-in

- New server keys `grpc.public_url` (the gRPC address that clients are told)
  and `grpc.allow_insecure_public_url` (an `http://` address on a host that is
  not loopback, for a test stand). The sign-in of `telescopectl` is off until
  `grpc.public_url` is set. The Helm chart has them as `grpc.publicUrl` and
  `grpc.allowInsecurePublicUrl`. See [grpc](/setup/config#grpc).
- The sign-in with a code typed on another device is off until
  `oauth.device_flow.enabled` is set, and ends after
  `oauth.device_flow.max_ttl` (default `168h`) at the latest. See
  [Sign-in with a code](/setup/config#sign-in-with-a-code).
- An OAuth token of `telescopectl` works on the gRPC API only, and a token of
  an MCP client does not work on gRPC. The sign-ins of `telescopectl` are in
  the audit log as `user.cli_login.*`; a refused change of a sign-in is there
  too.
- `OAuthGrantService` lists, changes and ends your own sign-ins of MCP clients
  and of `telescopectl`. It and **Settings → MCP connections** now need
  `manage_own_tokens`, so a scoped key cannot manage them.
- A client whose answer to a refresh was lost can send the old refresh token
  again within `oauth.refresh_reuse_window` (default `30s`). Before, any
  repeat ended the connection.
- A sign-in limited to some sources ends when the last of them is deleted.
  Before, it was left with no source, and a change of its name made it a
  sign-in for every source. Such sign-ins are ended on upgrade.

### Live log streams

- New gRPC method `TailLogs` follows the logs of a source as they are written,
  like `tail -f`. It works on every kind: ClickHouse and StarRocks are read
  every `tail.poll_interval`, Docker and Kubernetes follow the logs of each
  container. Rows that the stream skips come as a gap with the reason. Every
  message has a resume token, and a stream opened again from it gives no row
  twice and loses none. The Go client's `TailAll` opens it again by itself.
  See [Following logs](/api#following-logs).
- A stream checks the token, the rights of its caller and the source every
  `tail.recheck` (default `30s`) and ends when the rights are gone. A change of
  the source or of its connection ends it with `UNAVAILABLE`; the client opens
  it again on the new target.
- New guardrails: `max_streams` and `max_streams_per_user` (open streams; a
  new source allows 3 per user), `max_stream_bytes_per_minute` and
  `max_stream_targets` (containers or pods one stream follows; 50 on a new
  source). Existing sources get the same values. See
  [Guardrails](/concepts/guardrails).

### Configuration

- The OAuth keys moved from `mcp.oauth` to their own block, `oauth`, since they
  serve `telescopectl` too. `mcp.oauth` still works until 2.0, with a warning
  in the log at each start; setting both is an error. The Helm chart has the
  block as `config.oauth`, and `config.mcp.oauth` still works too. See
  [oauth](/setup/config#oauth).
- New block `tail` with `max_duration` (default `1h`), `poll_interval`
  (default `2s`), `heartbeat` (default `15s`) and `recheck` (default `30s`)
  for live log streams. The Helm chart has it as `config.tail`. See
  [tail](/setup/config#tail).

### Dependencies

- The server and `telescopectl` are built with Go `1.27.5` and
  `golang.org/x/net` `0.64.0`; the server takes `andybalholm/brotli` `1.2.7`.

## 2026.12.18

Version: **1.0.3**

### ClickHouse and StarRocks

- The log rows of a busy table come much faster. Telescope now searches from the
  newest rows back, first 5 minutes and then longer and longer periods, and
  stops when it has enough rows. Before, one query read the whole time range.
- When the time limit of a query ends and some rows are found, the explorer shows
  them and says how far the search went. Before, it showed only the error. In
  gRPC and MCP the next page goes on from that time.
- On ClickHouse, the rows are sorted by the **Date column** of the source too,
  not only by the time column.
- On ClickHouse, a graph with a **Group by** reads the table once, not twice.
- The graph of a long time range does not fail as a whole at the query timeout.
  The explorer splits it into several queries and fills it in from the newest
  logs to the oldest. If one query fails, the counted part stays, and **Retry**
  goes on from there. See
  [A long time range](/ui/explorer#a-long-time-range).
- A source has two new settings for this: **Graph in one query up to** (1 hour by
  default) and **Parallel graph queries** (2 by default).
- A source can have **scope** fields: columns whose values people choose before
  they read, for a table that must not be read whole. A field can be required.
  Its values can be offered in lower or upper case, when the logs write them in
  another case than the source of the values. A field can allow values that
  are not among the offered ones.
  See [Scope](/concepts/source#scope).
- A source has the setting **Order by**: the `ORDER BY` expression of the
  queries that read the rows, for a table whose sorting key is not the time
  column alone, for example `toStartOfHour(ts) DESC, ts DESC`. It must give the
  newest rows first. See
  [ClickHouse source](/ui/source/clickhouse#step-3-settings). Thanks to
  [den-crane](https://github.com/den-crane) for the initial idea!
- A source has a type, **logs** or **generic**. A generic source is a table that
  holds the values of scope fields. It does not open in the explorer. All
  sources made before are of the type logs.
- **Check your rate limits.** Each query of a split graph counts towards the
  [guardrails](/concepts/guardrails#what-counts). A search over a long range is
  now about 15 queries, not 2. A source without a rate limit needs no change.

### API and MCP

- In gRPC, `Source` has `type`, and `ClickHouseSource` and `StarRocksSource` have
  `scope`, `order_by`, `graph_window` and `graph_parallel_queries`. The new method
  `QueryScopeValues` lists the values of a scope field. The MCP tools for
  sources have the same fields, and the new tool is `list_scope_values`.
- The clusters, namespaces and workloads of a Kubernetes source can be listed,
  with a FlyQL filter: `QueryKubernetesScope` in gRPC, `list_kubernetes_scope` in
  MCP. Before, an agent had to guess the paths of `scope`.
- `UpdateSource` with `clickhouse` or `starrocks` in the mask replaces the whole
  branch, so it resets the new fields that a client does not send. Name single
  fields, such as `clickhouse.table`, to keep them.

### Explorer

- A new **Diagnostics** panel shows how the rows and the graph of the last search
  were read: each query, its duration, rows and time window. Its buttons show
  the number of queries and the time they took. It is for ClickHouse and
  StarRocks sources. See [Diagnostics](/ui/explorer#diagnostics).
- A new permission, `view_request_diagnostics`, adds the SQL of your own queries,
  and their `query_id` on ClickHouse, to the panel. The source role **Owner** and
  the global role **Admin** have it. A custom role needs it added.
- The limits of the source moved from the **Rate limit** button to the **Limits**
  tab of the panel. A warning sign appears above the rows when a rate limit is
  nearly used up.
- The dark theme shows **Execute** in orange when the query is changed and not
  run yet, the same as the light one. All main buttons of the dark theme have a
  light label.
- The filter field in the scope panel of a Kubernetes source is no longer cut
  off when the panel opens.

### Server

- A new setting, `datasources.clickhouse.log_queries`, writes the SQL of each
  query to a ClickHouse source, and its time, to the server log. It is off by
  default: the SQL has the values that users search for. See
  [SQL of ClickHouse queries in the log](/setup/config#sql-of-clickhouse-queries-in-the-log).
- A new metric, `telescope_source_sql_queries`, shows how many SQL queries one
  read from a ClickHouse or StarRocks source sends.
- `telescope_source_queries_total` has a new outcome, `partial`: the time ran out,
  and the rows found before that were returned. An alert on `timeout` does not
  count these reads.
- A new command, `telescope service-account token <slug> --role <role>`,
  prints a new API token of a service account, and makes the account with the
  global role if it is missing. A new Telescope gets its first token this way,
  with no person and no UI. See
  [The first token, from the command line](/concepts/service-accounts#the-first-token-from-the-command-line).

### Facets

- The explorer has a [facets panel](/ui/explorer#facets) at the left of the
  table: the most frequent values of chosen columns and the rows of each, for
  the time range and the filter. A selected value narrows the rows and the
  graph on **Execute** and shows under the query editor; **Move to query**
  adds the selected values to the query filter. The panel can be hidden and
  made wider; the browser keeps both for each source.
- A column of a source has a new flag, **Allow in Facets** (`facet` in the
  gRPC `Column`). When the columns of a ClickHouse or StarRocks table are
  loaded, it is on, except for dates and times, numbers with a fraction, JSON,
  arrays and structs. A new Docker source has it on for `severity`,
  `container_name`, `stream` and `status`; a new Kubernetes source for
  `severity`, `context`, `namespace`, `container`, `node` and `status`. Sources
  made before keep their columns as they are. The flag is refused on the time
  column and on a column that holds JSON, an array or a struct, and the form of
  a source does not offer it there.
- In ClickHouse and StarRocks the panel shows the facets of the rows on the
  page at once. Then the server counts the time range in parts, from those rows
  back, for 10 seconds at most, and the panel shows how far the count went.
  **Count more** continues. With values selected, each value shows its rows
  under the selection and all its rows, such as `15 / 30`.
- A column of ClickHouse and StarRocks loads 100 values, and more on request, up
  to 10 000; its search finds the values that are not loaded too. A column of
  Docker and Kubernetes has every value.
- A `Map` column of ClickHouse and StarRocks gives one facet for each of its
  keys, up to 200 of them: in the explorer, in gRPC and in MCP.
- The search of a facet can take a pattern, `45%58`, as the FlyQL `ilike`: the
  gear button of the panel has the mode **Like**.
- gRPC: `QueryService.QueryFacets` gives the same counts, for a query or a
  saved view, up to 10 000 values of a column, with a search in the values
  (`search_mode` for a pattern) and a second count under `narrow_query`. It
  counts the whole range in one query.
- MCP: the tool `list_facets` gives the top values of every facet column in
  one call, with the argument `search_mode` for a pattern.
- Guardrails: a read of facets is the operation `facets`. A new source starts
  with 15 concurrent queries per user, not 10: the explorer now sends three
  queries at once - the rows, the graph and the facets. Sources made before
  keep their limit.

### Graph

- A graph with a **Group by** shows up to 1000 values, not 100. The rows of the
  other values stay in **Others**.
- gRPC: `max_groups` of `QueryHistogram` takes up to 1000. Not set, it is still 100.

### Fixes

- The forms of a source and of a connection check each step on **Next**, and a
  refused save says what is wrong. Before, some errors - a column that cannot
  be a facet, a timeout in the query settings - were not shown at all.
- Every other form now shows an error of the server that has no field in the
  form. A saved view that could not be saved or deleted no longer says so under
  the title "Success".
- StarRocks: a query with `ilike` failed with a syntax error, because StarRocks
  has no `ILIKE`. It now works (FlyQL 2.2.0).
- Docker and Kubernetes: `%` and `_` in `like` and `ilike` now match a line
  break too, as in ClickHouse and StarRocks. A message of more than one line,
  such as a stack trace, can give a different result than before.
- A query that compares a number column with text that is not a number, such
  as `status = "abc"`, is now refused with an error under the query. Before,
  the database refused it.
- The graph of the explorer no longer stops with the error
  `n.values is not a function` when it is drawn again after a new query.

## 2026.12.16

Version: **1.0.2**

### Fixes

- ClickHouse: the graph with a **Group by** works on a `Distributed` table of
  more than one shard. Before, ClickHouse refused its query with
  `Double-distributed IN/JOIN subqueries is denied`. `QueryHistogram` in gRPC
  and `count_logs` in MCP had the same error.

## 2026.12.15

Version: **1.0.1**

### Security

- A person with `edit` on a Kubernetes connection could switch it into the
  kubeconfig mode, or into the in-cluster mode, and so get the rights of the
  server process or of its pod. Such a switch now needs
  `global_create_connection`, the same right as to create the connection.
- A ClickHouse server could stop Telescope with a crafted compressed (zstd)
  answer. The compression library is updated.
- An OIDC provider could make the sign-in fail with crafted keys or tokens. The
  JOSE library is updated.
- The Docker source uses the Docker client of the Moby project
  (`github.com/moby/moby/client`). The old module also held the code of the
  Docker daemon, with security issues that will not be fixed there. Nothing
  changes in how the source works.
- The web interface has a newer DOMPurify, which the query editor uses, and a
  newer React Router.

## 2026.12.13

Version: **1.0.0**

Telescope 1.0. The server is rewritten in Go, a single static binary with the
interface inside, and the interface in React and TypeScript on
[Gravity UI](https://gravity-ui.com/). The Python server and the Vue interface
of 0.0.x are gone.

:::caution[Not an upgrade in place]
1.0 does not read the database or the config file of 0.0.x. It is a new
installation, set up again. See
[Upgrading from 0.0.x](/howto/upgrading-from-0-0-x) for the steps, for
everything that is different, and for why the rewrite was done.
:::

From this version on the releases follow [SemVer](/concepts/releases), and the
config file, the gRPC API and the database schema stay compatible within a
major version.

### Three ways to work with Telescope

- **Web interface**, new: every list is paged, searched and sorted by the
  server; light and dark themes.
- **[gRPC API](/api)**, new, on a port of its own (`grpc.addr`, default
  `:9900`): every entity, log queries (`QueryLogs`, `QueryHistogram`,
  `QueryColumnKeys`, `ValidateQuery`), FlyQL [filters](/api/filters) on every
  list, and a [Go client](/api/go-client). It replaces `/api/v1`.
- **[MCP](/concepts/mcp-tools)**, new, at `/mcp`: the same actions as tools for
  AI agents, with an API key or through Telescope's own OAuth server. See
  [Connecting an MCP client](/setup/mcp-clients),
  [Exploring logs with an agent](/concepts/mcp-explore-logs) and
  [MCP connections](/concepts/mcp-connections).

### Access

- **Sign-in through any OpenID Connect provider**, a list of them, with
  required claims and with the groups of the provider mapped to Telescope
  groups. Okta is now one of them. See
  [Sign in with an OIDC provider](/howto/oidc).
- **No superuser.** Admin rights are a role binding like any other. See
  [First user](/concepts/auth#first-user).
- **Custom roles** from a catalogue of fine permissions, next to the built-in
  roles (`tlsc-…`). Nobody grants more than they hold. See
  [Roles and permissions](/concepts/roles).
- **Service accounts** for automation, with owners of their own, and **API
  tokens** that can be limited to named objects and permissions and that
  expire. See [Service accounts and API tokens](/concepts/service-accounts).
- **One identifier format**, the slug, for sources, connections, groups,
  service accounts and tokens. See [Identifiers](/concepts/identifiers).
- **Audit log** of every change, sign-in and refusal, written in the same
  transaction as the change. See [Audit log](/concepts/audit-log).

### Connections and sources

- **Connection credentials are encrypted at rest** and returned by no API. A
  change of the address of a connection needs its secrets again.
  `telescope secrets rotate` moves everything to a new key. See
  [Connections](/concepts/connection) and [Security](/concepts/security).
- **Kubernetes connections by cluster credentials or from inside the
  cluster**, next to the kubeconfig mode, which now has a switch and a list of
  allowed paths in the server config. See
  [Creating a Kubernetes connection](/ui/connection/kubernetes).
- **Kubernetes sources have a scope panel** over metadata that a background
  poller keeps in PostgreSQL, and a query on `namespace`, `pod` or `labels`
  narrows what is read. See
  [Metadata collection](/concepts/metadata-collection).
- **The source form lists the databases, tables and columns** that a
  ClickHouse or StarRocks connection can see, with column comments as
  descriptions.
- **A Status tab** on connections and sources: queries that run now, the
  connection pool, and what the database says about itself. See
  [Status](/ui/source#status).
- **StarRocks**: values keep their types, integer time columns work, and
  StarRocks 3.3 is supported.

### Queries

- **Guardrails**: limits on queries at one time, rate, time range and duration
  for a connection and a source, with overrides for one user or service
  account; and system guardrails on calls to the API and to MCP. See
  [Guardrails](/concepts/guardrails).
- **A query is checked before it runs**, with a code, a message and a position
  for each problem.
- **A dropped query stops in the database**: ClickHouse and StarRocks do not
  run on after the user left.
- **Connection pools** for ClickHouse and StarRocks, and a size limit on what
  one read holds in memory.
- **The end of a time range is not included**, on every kind of source, and
  the histogram uses one step rule everywhere, with at most 100 groups.
- **FlyQL 2.1.**

### Operation

- **A config file with a JSON Schema**, checked before the server starts;
  `telescope config schema` prints it. See
  [Config file options](/setup/config).
- **Prometheus metrics** on a separate ops port, `/healthz` and `/readyz`,
  graceful shutdown for load balancers, and a structured log with request ids.
  See [Monitoring](/setup/monitoring).
- **Helm chart** at `oci://ghcr.io/iamtelescope/charts/telescope`, with the
  version of the server: locked-down pod defaults, a values schema that refuses
  unknown keys, an optional NetworkPolicy and ServiceMonitor. See
  [Kubernetes with Helm](/setup/kubernetes).
- **Images for `linux/amd64` and `linux/arm64`.**
- **CLI**: `telescope user grant-admin`, `user deactivate`,
  `secrets generate-key`, `secrets rotate`, `auth rebind-issuer`,
  `worker run`, `config schema`.

## 2026.05.08

Version: **0.0.27**

Changes:

- **New FlyQL editors**: Replaced the internal Monaco-based query and columns editors with the standalone [flyql](https://flyql.dev) packages. Brings inline diagnostics, smarter suggestions, and async JSON key discovery.
- **Renderers (`highlight`, `hl`, `href`) now require an `as alias` separator**. The old flat syntax `payload|json|highlight` is rejected — write `payload|json as p|highlight` instead. Transformers (the segment between the column and `as alias`) are unchanged.

:::caution[Breaking change — renderer syntax]

If any saved views or source default-column expressions chain a renderer directly after a transformer (`message|json|highlight`, `payload|hl`, etc.), they need to be edited to insert an `as alias` clause: `message|json as m|highlight`. Untouched expressions will fail to parse and the columns editor will flag them.

:::

:::caution[Caution]

This release requires database migrations to be run. See [Database migrations](/howto/migrations) for instructions.

:::

Related documentation:

- [Query Input documentation](/ui/explorer/query)
- [Columns Input documentation](/ui/explorer/columns)

## 2026.03.15

Version: **0.0.26**

Changes:

- **StarRocks source support**: Added support for querying logs from StarRocks databases, including TLS connections, external catalogs, and query hints. Thanks to [plangdale-roblox](https://github.com/plangdale-roblox)!
- **Bugfix**: Fixed `base_url` handling — removed absolute fetch calls to allow relative fetches from custom base URLs. Thanks to [Toocky](https://github.com/Toocky)!
- **Bugfix**: Fixed FlyQL `to_sql` call using legacy `fields` instead of `columns` for ClickHouse sources

Related issues:

- [ISSUE-92](https://github.com/iamtelescope/telescope/issues/92)

Notes:

:::caution[Caution]

This release requires database migrations to be run. See [Database migrations](/howto/migrations) for instructions.

:::

## 2026.02.19

Version: **0.0.25**

Changes:

- **Bugfix**: Fixed FlyQL filtering for ClickHouse sources
- **Bugfix**: Fixed `base_url` handling ([#92](https://github.com/iamtelescope/telescope/issues/92))

## 2026.02.16

Version: **0.0.24**

Changes:

- **Kubernetes log source support**: Added support for querying logs for pods and containers directly from Kubernetes API. Thanks to [Toocky](https://github.com/Toocky) for initial implementation!
- **FlyQL syntax update**: Dot notation for JSON paths, `in`/`not in` operators, truthy/falsy checks - see [Query Input documentation](/ui/explorer/query) for details
- **Bugfix**: Fixed datetime range picker bug - see https://github.com/iamtelescope/telescope/issues/68

Notes:

:::caution[FlyQL breaking changes]

**Migration required**: All existing queries using nested JSON paths must be updated to use the new dot notation. E.g. `labels:app` → `labels.app`

Please read the [Query Input documentation](/ui/explorer/query) for full details.

:::

**Motivation for changing JSON path syntax**

- Dot notation (`.`) is the standard path separator in most query languages and JSON path specifications (JSONPath, jq, etc.), making FlyQL more intuitive for users familiar with these tools.
- Colon notation (`:`) was non-standard and could be confused with other syntax elements like namespacing or key-value pairs in Kubernetes contexts.
- The change aligns FlyQL with common conventions, reducing the learning curve and improving readability of complex queries.

Related issues:

- [ISSUE-73](https://github.com/iamtelescope/telescope/issues/73)
- [ISSUE-71](https://github.com/iamtelescope/telescope/issues/71)

Related documentation:

- [Kubernetes log source setup guide](/howto/kubernetes)
- [Query Input - FlyQL changes](/ui/explorer/query)

## 2025.11.07

Version: **0.0.23**

:::danger
This release contains a bug in datetime range picker, see https://github.com/iamtelescope/telescope/issues/68
:::

Changes:

- **Okta authentication support**: Added OAuth 2.0 integration with Okta
  - Support for PKCE (Proof Key for Code Exchange) for enhanced security
  - Configurable OAuth scopes
  - Automatic user group assignment upon first login
  - Configurable Okta base URL for different Okta tenants
- **Emergency local login**: Added `local_login_secret_path` for backdoor local authentication when forced SSO is enabled (e.g., `/login/emergency-abc123`). Renamed to `local_login_path` in a later release.
- **UI improvements**:
  - Username truncation in sidebar with tooltip for long usernames/emails (>20 characters)
  - Added logout button to user profile page
  - Display authentication provider (local/github/okta) under username in sidebar
- **Configuration enhancements**:
  - Explicit `SECURE_PROXY_SSL_HEADER` configuration support for HTTPS detection behind proxies

:::caution[Configuration breaking change]

The `force_github_auth` configuration option has been **removed** and replaced with `force_auth_provider` to support multiple OAuth providers.

**Migration required**: if you are using `force_github_auth: true`, you must update your configuration to `force_auth_provider: "github"`.

:::

Related documentation:

- [Authentication & Authorization](/concepts/auth)
- [Configuration Options](/setup/config)

## 2025.11.06

Version: **0.0.22**

:::danger
This release contains a bug in datetime range picker, see https://github.com/iamtelescope/telescope/issues/68
:::

Changes:

- Added support for setting `base_url` to put telescope behind reverse proxy with custom URL prefixes. Thanks to [Toocky](https://github.com/Toocky)!

Related issues:

- [ISSUE-29](https://github.com/iamtelescope/telescope/issues/29)

## 2025.11.04

Version: **0.0.21**

:::danger
This release contains a bug in datetime range picker, see https://github.com/iamtelescope/telescope/issues/68
:::

Changes:

- **Connection Separation**: Connections are now independent, reusable entities separate from Sources
  - Connections can be shared across multiple sources
  - Database and table specifications moved from Connection to Source configuration (ClickHouse only)
  - Independent RBAC permission models for Connections and Sources
  - Connection roles: Owner, Editor, Viewer, User
  - Connections cannot be deleted while in use by sources
- **Layout Redesign**: Replaced two-pane layout with collapsible left sidebar navigation
- Datetime picker now supports timezone selection. Thanks to [patridu](https://github.com/patridu)!

Related issues:

- [ISSUE-33](https://github.com/iamtelescope/telescope/issues/33)

:::caution[Caution]

This release requires database migrations to be run.

:::

## 2025.07.04

Version: **0.0.20**

Changes:

- Bugfix: `ca_certs` missing parameter for clickhouse-connect (#50)

:::caution[Caution]

This release requires database migrations to be run.

:::

## 2025.06.26

Version: **0.0.19**

Changes:

- Telescope has migrated to [`clickhouse-connect`](https://github.com/ClickHouse/clickhouse-connect) and now communicates with ClickHouse server exclusively over the HTTP(S) interface.
- Support for the native protocol (`clickhouse-driver`) has been removed.
- `JSON` ClickHouse data type is now supported
- FlyQL now supports **whitespace around operators**. Expressions like `key = value` are valid now (previously only `key=value` was allowed).
- FlyQL now supports **typed keys**, such as `jsonfield.user-agent = 'firefox'`.
- FlyQL now supports **quoted JSON paths** to handle special characters like dots. Example: `jsonfield.'my.key.with.dots'.path = 123`.

Notes:

:::caution

After this update, **all ClickHouse sources must use HTTP(S) ports**.  
Telescope no longer supports the native ClickHouse protocol.  
**All existing sources must be manually reconfigured** to use an HTTP(S) endpoint (typically port `8123` for HTTP and `8443` for HTTPS).  
Failure to do so will result in connection errors.

:::

**Motivation for dropping native protocol support**

- `clickhouse-connect` is the officially supported driver by ClickHouse Inc., ensuring long-term support and faster access to new ClickHouse features.
- In Telescope's workload profile — primarily log browsing and filtering — the performance difference for `SELECT` queries is negligible, as result sets are typically small (≤10,000 rows).
- Simplifies deployment by eliminating native dependencies and improves compatibility with managed environments and cloud infrastructure.

## 2025.05.18

Version: **0.0.18**
Changes:

- Implemented saved views
- Small bugfixes & improvements

Related issues:

- [ISSUE-3](https://github.com/iamtelescope/telescope/issues/3)

Notes:

:::caution

This release requires database migrations to be run.

:::

## 2025.04.20

Version: **0.0.17**
Changes:

- Implemented token-based authentication (API tokens) as a foundation for future API access
- Bugfixed data section border misalignment in the Explorer. Thanks to [meirdev](https://github.com/meirdev)!

Related issues:

- [ISSUE-24](https://github.com/iamtelescope/telescope/issues/24)

Notes:

:::caution

This release requires database migrations to be run.

:::

## 2025.04.08

Version: **0.0.16**
Changes:

- Added various options for SSL-based ClickHouse connections
- Added the ability to disable authentication via the config file

Notes:

:::caution

This release requires database migrations to be run.

:::

## 2025.04.01

Version: **0.0.15**
Changes:

- Added Docker as a new source kind
- Redesigned source list
- Added toggle to show/hide filters on the explorer page
- Fixed bug in date range selector when using the graph
- Fixed bug where the show/hide graph option wasn’t preserved on reload

Notes:

:::caution

This release requires database migrations to be run.

:::

## 2025.03.19

Version: **0.0.14**

Changes:

- The source time field now supports UInt64, Int64, and timestamp ClickHouse types. Thanks to [Zerg1996](https://github.com/Zerg1996)!

Related issues:

- [ISSUE-13](https://github.com/iamtelescope/telescope/issues/13)

## 2025.03.15

Version: **0.0.13**

Changes:

- Added config option to force github authentication on login page

## 2025.03.11

Version: **0.0.12**
Changes:

- Explorer UI update: query settings and chart settings have been moved into separate dropdown menus to improve usability and reduce interface clutter.
- Added a placeholder for the raw query editor and made various style adjustments

## 2025.03.10 +

Version: **0.0.11**
Changes:

- Added support for raw SQL `WHERE` statements

Related issues:

- [ISSUE-5](https://github.com/iamtelescope/telescope/issues/5)

## 2025.03.10

Version: **0.0.10**
Changes:

- Added support for custom fields in the "Group By" option on graphs.
- Changed data loading behavior: now, when making a new request, the old data remains on the screen until the new data is fully loaded.
- Bugfix for a mismatch between time values in graphs and data tables (caused by differences between UTC and non-UTC timestamps).

Related issues:

- [ISSUE-4](https://github.com/iamtelescope/telescope/issues/4)

Notes:

:::caution

This release requires database migrations to be run.

:::

## 2025.02.27

Version: **0.0.9**

Changes:

- Make the source severity field optional.

Related issues:

- [ISSUE-6](https://github.com/iamtelescope/telescope/issues/6)

## 2025.02.24

Version: **0.0.8**

Changes:

- Bugfix for non-UTC time fields in ClickHouse
- Bugfix for specifying time with histogram range selection

## 2025.02.19

Version: **0.0.7**

Changes:

- Cosmetic login screen update.

## 2025.02.18

Version: **0.0.6**

Changes:

- Fixed monaco editor static files.

## 2025.02.17

Version: **0.0.5**

Changes:

- Fixed a bug inside fields parser.
- Updated modifiers docs.
- Added naive support for Map & Array ClickHouse types.
- Added new modifiers:
  - [href](./ui/explorer/fields.md#href), for dynamically creating HTML links.
  - [format](./ui/explorer/fields.md#format), for pretty formatting of SQL or JSON data.
  - [highlight](./ui/explorer/fields.md#highlight), for syntax highlighting of SQL or JSON data.

## 2025.02.13

Version: **0.0.4**

Changes:

- Fixed default JSON renderer to handle unserializable objects properly.

## 2025.02.13

Version: **0.0.3**

Changes:

- Added placeholders for fields and query inputs based on source fields.

## 2025.02.12

Version: **0.0.2**

Changes:

- Initial release
