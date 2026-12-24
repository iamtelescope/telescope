---
title: MCP tools
description: The tools an MCP client gets from Telescope - what each one does, what it needs, and how much of the model's context its description takes
---

An MCP client works in Telescope through **tools**. The server at `/mcp` gives
each client its own list: a tool is in the list only when the token can use it
on at least one object. See [MCP connections](/concepts/mcp-connections) for
how a client gets a token, and the
[security model](/concepts/security) for what a token can reach.

## How the tools answer

- **The answer is JSON text.** A list tool returns `items`, `total` and, while
  there is more, `next_offset`.
- **Lists take four arguments:** `limit` (50 by default, 200 at most),
  `offset`, `filter` and `order_by`. The filter is the same FlyQL filter as in
  the [public API](/api/filters).
- **A list is short, a `get_` is full.** A list returns a summary of each
  object. The tool `get_…` returns the whole object.
- **No secret goes through a tool.** A tool takes no password, key or token,
  and returns none. A connection is read with the names of its stored secrets.
- **An answer has a size limit** of 128 KiB. A larger answer is refused whole,
  with a message that says to ask for less.
- **An error is a sentence for the model.** It says what is wrong and, when it
  can, what to do. It holds no internal detail.

## What a tool can change

- **Sources and saved views** are created, changed and deleted in full.
- **A change gives only what changes.** `update_…` takes the fields to change;
  the others stay as they are.
- **Connections are made without secrets.** `create_connection` makes a Docker
  connection, a Kubernetes connection that uses the cluster Telescope runs in,
  or a ClickHouse or StarRocks connection that needs no password. A connection
  that needs a password, a key, a token or a kubeconfig is made by a person in
  the web interface.
- **A connection with stored secrets does not move.** `update_connection`
  refuses a change of the host, the port, the TLS settings or the CA certificate
  when the connection has stored secrets. The permission `retarget` does not
  change that: it does not work through MCP.
- **`test_connection` tests what is stored.** It takes a slug and nothing else.

## Access through tools

- **Roles, groups and role bindings** are read and changed in full:
  `create_role`, `create_group`, `add_group_members`, `grant_role`,
  `revoke_role` and the others.
- **The same rule as everywhere:** nobody gives more than they hold. A role
  made or given through a tool can hold only permissions that the owner of the
  connection holds there.
- **Users are read and disabled, not made.** A new user gets an invite code,
  and a new invite is a secret. A person makes users in the web interface.
- **Service accounts are made, keys are not.** `create_service_account` makes
  the account. Its keys, and your own keys, are listed and deleted through
  tools; a key is made in the web interface, because its secret is shown once.
- **A consent set does not hold these.** The sets **Explore** and **Manage** of
  an [MCP connection](/concepts/mcp-connections) never hold the permissions for
  roles, groups, users, service accounts and keys. Only an API key made for it
  reaches these tools.

## Limits, settings and the audit log through tools

- **Guardrails are read and changed in full**, on a connection, on a source and
  for the whole system, with the overrides of each. The same permissions apply
  as in the web interface.
- **There is no special rule for the agent itself.** A key that holds
  `manage_system_guardrails` can raise the MCP limit of its own owner. A key
  that holds `manage_system_settings` can set who may use MCP, also to `off`:
  then MCP stops for everybody, this agent included, and a person turns it on
  again in the web interface. Give these permissions only to a key that needs
  them.
- **Every such change is in the audit log**, with `via` set to `mcp` and the
  slug of the key.
- **A consent set does not hold the system permissions.** The set **Manage**
  holds `manage_guardrails` on the connections and sources it names, and
  nothing for the system limits, the system settings or the whole audit log.
- **`list_audit_events`** reads the whole log, the history of one object, or
  the own history of the owner of the connection (`mine`). It reads 24 hours
  back when no time range is given.

## Log rows through tools

`query_logs` returns the rows of one source, the newest first. The agent must
name the columns, or a saved view that has them: the tool does not use the
default columns of the source, because each column costs context.

- **The form of the answer.** `columns` names the columns once. Each row in
  `rows` is a list of values in the same order. An integer above 2^53 is a
  string, bytes are base64, a time is RFC 3339 in UTC.
- **Two limits.** The answer stops at `limit` rows or at `max_bytes` bytes of
  rows, the one that comes first. The defaults are 50 rows and 32 KiB, the
  maximums 500 rows and 128 KiB (`mcp.logs` in the config). A connection, a
  source or an override can lower the maximums; `get_quota` shows the values
  for a source. `limited_by` says which limit stopped the answer.
- **The row limit is soft, the byte limit is hard.** Rows with one timestamp
  stay together, so that the cursor loses no row. When many rows have the same
  timestamp, an answer can have more rows than `limit`, and more than the
  maximum of the source. The answer never has more bytes of rows than
  `max_bytes`. To limit what an agent can take in one answer, set the bytes.
- **The cursor.** When `has_more` is true, the same arguments with `cursor`
  return older rows. The cursor keeps the time range of the first call, so
  `now` does not move between pages. A cursor does not work with other
  arguments. Rows with one timestamp stay together; when more of them exist
  than fit, the answer says so, and the cursor does not return the rest.
- **Long values.** A value longer than 2000 characters is cut. The cut value
  ends with the number of characters shown and the full length.
- **The time range.** `time_range` gives the range that was read, in UTC, and
  `server_time` the time of the server.
- **An empty answer.** `empty_reason` is `no_data_in_time_range`,
  `the_query_matched_nothing` or `unknown`. To know which, Telescope reads
  one row of the time range without the query. That read counts against the
  guardrails of the source. The reason is `unknown` when a part of the source
  did not answer or a guardrail stopped that read.
- **The link.** `link` opens the same query in the web interface. It is
  there when `http.public_base_url` is set and the link is at most 2048
  bytes. An answer to a raw query has no
  link.
- **Context columns.** A Docker and a Kubernetes source have context
  columns: they choose what part of the source is read. `get_source` names
  them with a description, in `context_columns`. A Docker source has
  `container`. A Kubernetes source has `scope` (paths
  `context:namespace:workload:container`, `*` for any value) and
  `containers_flyql_filter`. A name the source does not have is refused, and
  so is a scope path that does not have four parts.
- **An error of the database.** When the database refuses a query, the tool
  returns the message of the database and its error name, with a hint for the
  usual causes: a value of the wrong type, a regular expression that is not
  valid. The answer has no SQL, no address and no version of the database.
- **Raw queries.** The `raw_query` argument is in the schema of the tool only
  for a caller who has `raw_query` on some source. Telescope checks the
  permission on the source again when the tool is called.

`count_logs` returns counts in place of rows. See
[Exploring logs with an agent](/concepts/mcp-explore-logs).

The server log line of a call of `query_logs` has the source, the number of
rows and the names of the columns. It has no query text and no log content. Only
the setting
[`datasources.clickhouse.log_queries`](/setup/config#sql-of-clickhouse-queries-in-the-log),
off by default, writes the SQL, in lines of its own.

## The tools

The list is generated from the server. Each line gives the tool, what it does
to the data (reads, changes or deletes), the permission that puts it into the
list of a client, and its **context**: the size of what the client puts into
the model's context for the tool - its name, title, description and input
schema. The token count is an estimate (four bytes for one token).

<!-- generated: mcp tools -->

- `whoami` (reads): Who am I. Needs nothing. Context: 339 bytes, ~84 tokens.
- `get_version` (reads): Server version. Needs nothing. Context: 115 bytes, ~28 tokens.
- `list_sources` (reads): List sources. Needs `read` or `use` on a source. Context: 1282 bytes, ~320 tokens.
- `get_source` (reads): Get a source. Needs `read` on a source. Context: 533 bytes, ~133 tokens.
- `create_source` (changes): Create a source. Needs the global permission `global_create_source`. Context: 7461 bytes, ~1865 tokens.
- `update_source` (changes): Change a source. Needs `edit` on a source. Context: 6658 bytes, ~1664 tokens.
- `delete_source` (deletes): Delete a source. Needs `delete` on a source. Context: 431 bytes, ~107 tokens.
- `list_saved_views` (reads): List saved views. Needs `read` or `use` on a source. Context: 892 bytes, ~223 tokens.
- `get_saved_view` (reads): Get a saved view. Needs `read` or `use` on a source. Context: 396 bytes, ~99 tokens.
- `create_saved_view` (changes): Create a saved view. Needs `manage_saved_views` on a source, or the global permission `manage_own_saved_views` with `read` on a source. Context: 1662 bytes, ~415 tokens.
- `update_saved_view` (changes): Change a saved view. Needs `manage_saved_views` on a source, or the global permission `manage_own_saved_views` with `read` on a source. Context: 1117 bytes, ~279 tokens.
- `delete_saved_view` (deletes): Delete a saved view. Needs `manage_saved_views` on a source, or the global permission `manage_own_saved_views` with `read` on a source. Context: 492 bytes, ~123 tokens.
- `list_connections` (reads): List connections. Needs `read` or `use` on a connection. Context: 1092 bytes, ~273 tokens.
- `get_connection` (reads): Get a connection. Needs `read` on a connection. Context: 346 bytes, ~86 tokens.
- `create_connection` (changes): Create a connection. Needs the global permission `global_create_connection`. Context: 2208 bytes, ~552 tokens.
- `update_connection` (changes): Change a connection. Needs `edit` on a connection. Context: 2295 bytes, ~573 tokens.
- `delete_connection` (deletes): Delete a connection. Needs `delete` on a connection. Context: 425 bytes, ~106 tokens.
- `test_connection` (reads): Test a connection. Needs `edit` on a connection. Context: 319 bytes, ~79 tokens.
- `list_connection_databases` (reads): List the databases of a connection. Needs `use` on a connection. Context: 425 bytes, ~106 tokens.
- `list_connection_tables` (reads): List the tables of a database. Needs `use` on a connection. Context: 499 bytes, ~124 tokens.
- `get_connection_table` (reads): Get the columns of a table. Needs `use` on a connection. Context: 617 bytes, ~154 tokens.
- `get_quota` (reads): Limits on a source. Needs `read` or `use` on a source. Context: 380 bytes, ~95 tokens.
- `list_roles` (reads): List roles. Needs the global permission `global_read_role`, or `grant` on a source, a connection or a service account. Context: 804 bytes, ~201 tokens.
- `get_role` (reads): Get a role. Needs the global permission `global_read_role`, or `grant` on a source, a connection or a service account. Context: 293 bytes, ~73 tokens.
- `list_permissions` (reads): List permissions. Needs the global permission `global_read_role`, or `grant` on a source, a connection or a service account. Context: 330 bytes, ~82 tokens.
- `create_role` (changes): Create a role. Needs the global permission `global_create_role`. Context: 902 bytes, ~225 tokens.
- `update_role` (changes): Change a role. Needs the global permission `global_edit_role`. Context: 910 bytes, ~227 tokens.
- `delete_role` (deletes): Delete a role. Needs the global permission `global_delete_role`. Context: 493 bytes, ~123 tokens.
- `list_groups` (reads): List groups. Needs the global permission `global_read_group`. Context: 682 bytes, ~170 tokens.
- `get_group` (reads): Get a group. Needs the global permission `global_read_group`. Context: 259 bytes, ~64 tokens.
- `list_group_members` (reads): List the members of a group. Needs the global permission `global_read_group`. Context: 671 bytes, ~167 tokens.
- `create_group` (changes): Create a group. Needs the global permission `global_create_group`. Context: 518 bytes, ~129 tokens.
- `update_group` (changes): Rename a group. Needs the global permission `global_edit_group`. Context: 601 bytes, ~150 tokens.
- `delete_group` (deletes): Delete a group. Needs the global permission `global_delete_group`. Context: 421 bytes, ~105 tokens.
- `add_group_members` (changes): Add members to a group. Needs the global permission `global_manage_members_group`. Context: 917 bytes, ~229 tokens.
- `remove_group_members` (deletes): Remove members from a group. Needs the global permission `global_manage_members_group`. Context: 835 bytes, ~208 tokens.
- `list_role_bindings` (reads): List role bindings. Needs the global permission `grant_global_role`, or `grant` on a source, a connection or a service account. Context: 1206 bytes, ~301 tokens.
- `grant_role` (changes): Give a role. Needs the global permission `grant_global_role`, or `grant` on a source, a connection or a service account. Context: 1127 bytes, ~281 tokens.
- `revoke_role` (deletes): Take a role away. Needs the global permission `grant_global_role`, or `grant` on a source, a connection or a service account. Context: 951 bytes, ~237 tokens.
- `set_role_binding_manager` (changes): Set who manages a role binding. Needs the global permission `grant_global_role`, or `grant` on a source, a connection or a service account. Context: 1256 bytes, ~314 tokens.
- `list_users` (reads): List users. Needs the global permission `global_read_user`. Context: 621 bytes, ~155 tokens.
- `get_user` (reads): Get a user. Needs the global permission `global_read_user`. Context: 290 bytes, ~72 tokens.
- `set_user_active` (changes): Disable or enable a user. Needs the global permission `global_edit_user`. Context: 614 bytes, ~153 tokens.
- `set_user_manager` (changes): Set who manages a user. Needs the global permission `global_edit_user`. Context: 704 bytes, ~176 tokens.
- `list_service_accounts` (reads): List service accounts. Needs `read` on a service account. Context: 744 bytes, ~186 tokens.
- `get_service_account` (reads): Get a service account. Needs `read` on a service account. Context: 299 bytes, ~74 tokens.
- `create_service_account` (changes): Create a service account. Needs the global permission `global_create_service_account`. Context: 698 bytes, ~174 tokens.
- `update_service_account` (changes): Change a service account. Needs `edit` on a service account. Context: 807 bytes, ~201 tokens.
- `delete_service_account` (deletes): Delete a service account. Needs `delete` on a service account. Context: 452 bytes, ~113 tokens.
- `list_service_account_keys` (reads): List the keys of a service account. Needs `read` on a service account. Context: 938 bytes, ~234 tokens.
- `delete_service_account_key` (deletes): Delete a key of a service account. Needs `manage_tokens` on a service account. Context: 416 bytes, ~104 tokens.
- `list_keys` (reads): List my API keys. Needs the global permission `manage_own_tokens`. Context: 798 bytes, ~199 tokens.
- `delete_key` (deletes): Delete one of my API keys. Needs the global permission `manage_own_tokens`. Context: 358 bytes, ~89 tokens.
- `list_key_permissions` (reads): List what a key can be scoped to. Needs the global permission `manage_own_tokens`. Context: 333 bytes, ~83 tokens.
- `get_guardrails` (reads): Get the guardrails of a connection or source. Needs `read` on the source or the connection. Context: 609 bytes, ~152 tokens.
- `update_guardrails` (changes): Change the guardrails of a connection or source. Needs `manage_guardrails` on a source or a connection. Context: 2843 bytes, ~710 tokens.
- `list_guardrail_usage` (reads): List the guardrail counters in use. Needs the global permission `view_guardrail_usage`. Context: 1012 bytes, ~253 tokens.
- `list_guardrail_overrides` (reads): List guardrail overrides. Needs `manage_guardrails` on a source or a connection, or the global permission `view_guardrail_usage`. Context: 1136 bytes, ~284 tokens.
- `get_guardrail_override` (reads): Get a guardrail override. Needs `manage_guardrails` on a source or a connection, or the global permission `view_guardrail_usage`. Context: 650 bytes, ~162 tokens.
- `create_guardrail_override` (changes): Create a guardrail override. Needs `manage_guardrails` on a source or a connection. Context: 2471 bytes, ~617 tokens.
- `update_guardrail_override` (changes): Change a guardrail override. Needs `manage_guardrails` on a source or a connection. Context: 2725 bytes, ~681 tokens.
- `delete_guardrail_override` (deletes): Delete a guardrail override. Needs `manage_guardrails` on a source or a connection. Context: 806 bytes, ~201 tokens.
- `get_system_quota` (reads): My limits on calls. Needs nothing. Context: 225 bytes, ~56 tokens.
- `get_system_guardrails` (reads): Get the system guardrails. Needs the global permission `manage_system_guardrails` or `view_guardrail_usage`. Context: 264 bytes, ~66 tokens.
- `update_system_guardrails` (changes): Change the system guardrails. Needs the global permission `manage_system_guardrails`. Context: 1443 bytes, ~360 tokens.
- `list_system_guardrail_overrides` (reads): List system guardrail overrides. Needs the global permission `manage_system_guardrails` or `view_guardrail_usage`. Context: 649 bytes, ~162 tokens.
- `get_system_guardrail_override` (reads): Get a system guardrail override. Needs the global permission `manage_system_guardrails` or `view_guardrail_usage`. Context: 431 bytes, ~107 tokens.
- `create_system_guardrail_override` (changes): Create a system guardrail override. Needs the global permission `manage_system_guardrails`. Context: 1373 bytes, ~343 tokens.
- `update_system_guardrail_override` (changes): Change a system guardrail override. Needs the global permission `manage_system_guardrails`. Context: 1663 bytes, ~415 tokens.
- `delete_system_guardrail_override` (deletes): Delete a system guardrail override. Needs the global permission `manage_system_guardrails`. Context: 626 bytes, ~156 tokens.
- `get_system_settings` (reads): Get the system settings. Needs the global permission `manage_system_settings`. Context: 222 bytes, ~55 tokens.
- `update_system_settings` (deletes): Change the system settings. Needs the global permission `manage_system_settings`. Context: 720 bytes, ~180 tokens.
- `list_audit_events` (reads): List audit events. Needs the global permission `view_audit_log` for the whole log; the global permission `view_own_history` for the own history; `view_history` on an object for its history. Context: 1370 bytes, ~342 tokens.
- `get_flyql_reference` (reads): FlyQL reference. Needs `read` or `use` on a source. Context: 435 bytes, ~108 tokens.
- `validate_query` (reads): Check a query. Needs `read` on a source. Context: 741 bytes, ~185 tokens.
- `list_column_keys` (reads): List the keys inside a column. Needs `use` on a source. Context: 1160 bytes, ~290 tokens.
- `list_scope_values` (reads): List the values of a scope field. Needs `use` on a source. Context: 841 bytes, ~210 tokens.
- `list_kubernetes_scope` (reads): List what a Kubernetes source can read. Needs `use` on a source. Context: 1078 bytes, ~269 tokens.
- `query_logs` (reads): Read log rows. Needs `use` on a source; the argument raw_query needs `raw_query`. Context: 2253 bytes, ~563 tokens.
- `count_logs` (reads): Count log rows. Needs `use` on a source; the argument raw_query needs `raw_query`. Context: 2598 bytes, ~649 tokens.
- `list_facets` (reads): List the top values of columns. Needs `use` on a source; the argument raw_query needs `raw_query`. Context: 2711 bytes, ~677 tokens.
- `revoke_current_token` (deletes): Revoke this connection. Needs nothing. Context: 344 bytes, ~86 tokens.

All 82 tools together: 84631 bytes, ~21157 tokens.

<!-- end of generated mcp tools -->
