---
title: Source configuration
description: Learn how to create and configure sources using existing connections in Telescope
---

Sources define how to access and interpret data from external systems. To create a source, you reference an existing [Connection](/concepts/connection) and add data-specific configuration on top.

## Source kinds

Telescope supports several kinds of sources, each with different configuration requirements:

- **[ClickHouse source](/ui/source/clickhouse)**
- **[StarRocks source](/ui/source/starrocks)**
- **[Kubernetes source](/ui/source/kubernetes)**
- **[Docker source](/ui/source/docker)**

## Common concepts

### Connections

All sources require an existing connection. You must have the `use` permission
on the connection to create a source on it.

See [Connection configuration](/ui/connection) for setup instructions.

### Severity rules (Docker/Kubernetes only)

Docker and Kubernetes sources support **severity rules** to extract and normalize severity from log message bodies.

**UI overview:**

The severity rules editor is on the **Settings** step of the source form. It has
two sections:

#### Severity extraction

Define rules to extract severity from the log message body. Click **Add rule** to create a new extraction rule.

For each rule, configure:

- **Rule type**: Choose the extraction method
  - **Field** – Extract from JSON structure using comma-separated path
  - **Regex** – Extract using regular expression pattern matching

**For Field rules:**

- **Path** – Comma-separated path to the severity key (e.g., `level` or `log,level`)
  - Each path segment navigates one level deeper in the JSON structure
  - Example: `log,level` accesses `obj.log.level` in the JSON

**For Regex rules:**

- **Regex pattern** – Regular expression to match severity (e.g., `\[(\w+)\]`)
- **Capture group** – Which capture group to extract (0 = full match, 1+ = capture groups)
- **Case-insensitive** – Toggle to ignore case when matching pattern

**Evaluation order:**
Extraction rules are evaluated top-to-bottom. The first rule that successfully extracts a value wins, and remaining rules are skipped. Order your rules from most specific to most general. When no rule extracts a value, the severity is `UNKNOWN`.

#### Severity remapping

Map extracted values to normalized severity levels. Click **Add mapping** to create a new remapping rule.

**Add defaults** adds mappings for the common names of the levels, all
case-insensitive. A default whose pattern is already in the list is not added
again, and your own mappings stay as they are, above the new ones:

| Pattern             | Severity   |
| ------------------- | ---------- |
| `trace`             | `TRACE`    |
| `debug`             | `DEBUG`    |
| `info\|information` | `INFO`     |
| `warn\|warning`     | `WARN`     |
| `error\|err`        | `ERROR`    |
| `crit\|critical`    | `CRITICAL` |
| `fatal`             | `FATAL`    |

Mappings change what an extraction rule found. Without an extraction rule there
is nothing to map, and the form says so.

For each mapping, configure:

- The pattern (left box) – Regex pattern that must match the whole extracted
  value (e.g., `warn.*` matches "warn" and "warning")
- The severity (right list) – One of the standard levels, each with its color:
  UNKNOWN (purple), FATAL, ERROR and CRITICAL (red), WARN (yellow), INFO
  (light blue), DEBUG (green), TRACE (teal)
- **Case-insensitive** – Toggle to ignore case when matching pattern

**Evaluation order:**
Remap rules are also evaluated top-to-bottom. The first pattern that matches wins. If no pattern matches, the extracted value is used as-is.

**Example configuration:**

Here's a simple configuration for JSON logs with nested severity:

**Extraction rules:**

1. Field rule: Path = `log,level`
2. Regex rule: Pattern = `level=(\w+)`, Capture group = 1

**Remap rules:**

1. Pattern = `error`, Value = `ERROR`, Case-insensitive = `true`
2. Pattern = `warn.*`, Value = `WARN`, Case-insensitive = `true`

This configuration:

- First tries JSON extraction from the nested `log.level` key
- Falls back to regex extraction from `level=ERROR` format
- Normalizes "error", "Error", "ERROR" to "ERROR"
- Normalizes "warn", "warning", "WARN" to "WARN"

For detailed examples and patterns, see [Severity rules by example](/howto/severity-rules).

### Columns

The **Columns** step has a card for each column. A closed card shows five settings
as icons: **Autocomplete**, **Suggest**, **Treat as JSON string**, **Allow in GROUP
BY** and **Allow in Facets**. Click an icon to change its setting, or the header to
open the card with all the settings of the column. A column that cannot be a facet
has no icon for it.

The search above the list looks in the names of the columns. A column with an error,
or one that you changed, stays in the list, whatever you search for.

### Setting up a scope

<img src="/_assets/ui/source_scope_light.png" alt="Two scope fields in the form of a source" class="shot-light" />
<img src="/_assets/ui/source_scope_dark.png" alt="Two scope fields in the form of a source" class="shot-dark" />

A ClickHouse or StarRocks source can have [scope fields](/concepts/source#scope-fields):
columns whose values people choose before they read the logs. They are on the
**Settings** step of the source form. Click **Add field** for each column and
configure:

- **Column** – The column of the logs to filter by. The time and date columns
  cannot be used
- **Values** – Where the values to choose from come from:
  - **From a generic source** – A column of a
    [generic source](/concepts/source#generic). Create that source first
  - **A fixed list** – The values you type here, separated by commas. People can
    choose only these
  - **Typed by hand** – There is no list, people type the values
- **Required** – Without a value the logs are not read
- **Allow other values** – People can type a value that is not among the offered
  ones. It is there for a generic source and for a fixed list
  - With a fixed list, Telescope then takes values that are not in the list
  - With a generic source, this only shows or hides the **Add** button of the
    explorer. Telescope does not compare a value with the generic source, so a
    read through a link or the API takes any value with or without the setting

A field with values from a generic source has more settings:

- **Source of the values** – The generic source. You need `read` and `use` on it
- **Column of that source** – The column that holds the values. Its name can
  differ from the column of the logs
- **Case of the values** – **Lower case** or **Upper case**, when the generic
  source writes the values in another case than the logs do
- **Depends on** – Another field, above this one and with the same generic
  source. The values offered here are then only the ones found beside the values
  chosen there, for example the services of the chosen region
- **Filter of that source** – A [query](/ui/explorer/query) that limits the rows
  of the generic source, for example `env = "prod"`

## Editing sources

To edit a source, open its page and click **Edit**. The form has the same
steps as the form that creates a source. The slug is read-only.

:::warning[Connection kind restriction]
When editing a source, you cannot change to a connection of a different kind.
The connection list shows only connections of the kind of the source
(ClickHouse, StarRocks, Docker, or Kubernetes): another kind has other columns.
:::

## Viewing source details

<img src="/_assets/ui/source_light.png" alt="The page of a ClickHouse source" class="shot-light" />
<img src="/_assets/ui/source_dark.png" alt="The page of a ClickHouse source" class="shot-dark" />

In the **Sources** list, click the name of a source. Its page has the buttons
**Explore** (needs `use`), **Edit** and **Delete**, and these tabs:

- **Overview**
  - **Common** – name, slug, description
  - **Target** – kind, the connection (a link to its page) and the settings of
    the kind: database and table for ClickHouse and StarRocks, the selectors
    and **Max streams** for Kubernetes
  - **Settings** – time, date and severity columns, default chosen columns,
    **Execute query on open**; for Docker and Kubernetes, the severity rules
  - **Scope** – the scope fields, when the source has them
  - **Columns** – the table of configured columns

- **Access control** (needs `grant`)
  - The users, service accounts and groups with a role on this source, and the
    controls to grant and revoke roles. The built-in source roles are
    **Owner**, **Editor**, **Viewer**, **User**, **Raw query user** and
    **Auditor** — see [Built-in roles](/concepts/roles#built-in-roles)

- **Guardrails**
  - The query limits of the source — see [Guardrails](/concepts/guardrails)

- **Status**, and for Kubernetes **Collected** and **Collector** – see below

- **History** (needs `view_history`)
  - The changes made to the source — see [Audit log](/concepts/audit-log)

### Status

<img src="/_assets/ui/kubernetes_status_light.png" alt="The Status tab of a Kubernetes source" class="shot-light" />
<img src="/_assets/ui/kubernetes_status_dark.png" alt="The Status tab of a Kubernetes source" class="shot-dark" />

The **Status** tab shows what Telescope holds for the source at this moment,
and what the database behind it says about itself. It is for the person who
keeps the source working, so it needs the `edit` permission on the source. A
connection has the same tab, which needs `edit` on the connection.

Nothing on this tab is collected in the background. Telescope reads the
database when you open the tab and when you press **Refresh**, with one
connection that it closes after, and waits no more than 3 seconds.

The first line is a row of tiles, for a fast answer to "does it work":

| Tile                                    | Meaning                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| --------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **ClickHouse**                          | **Reachable** when Telescope opened a connection to the database just now, **Unreachable** when it could not                                                                                                                                                                                                                                                                                                                             |
| **Connection pool**                     | **Open**, or **Closed**, which is normal: no query used it for some time. **Error** when the replica could not open it the last time                                                                                                                                                                                                                                                                                                     |
| **In-flight queries (Telescope)**       | Queries to this source that run now, and the limit of queries at one time when the source has one: `18 of 20`. Yellow from 80% of the limit, red at the limit. Counted in the database of Telescope, so it is for all replicas of Telescope together. Only the total: who runs the queries is on the Guardrails tab                                                                                                                      |
| **In-flight queries (ClickHouse)**      | How many queries of the account of the connection ClickHouse itself runs now, from `system.processes`. Only the number: queries of other accounts are not counted, and no query text is shown. The account needs `SELECT` on `system.processes`; without it the tile says `no access`. If this number stays above **In-flight queries (Telescope)** for a long time, queries stay in ClickHouse after Telescope stopped waiting for them |
| **In-flight queries of the connection** | On a source, when its connection has a limit of its own: the same numbers for the whole connection                                                                                                                                                                                                                                                                                                                                       |

**Connection pool** (ClickHouse and StarRocks) is the pool of connections to
the database. Each replica of Telescope has its own pool, and the page shows
the pool of the replica that answered, with its name. With more than one
replica a refresh can show another one. For a full picture of all replicas use
the [metrics](/setup/monitoring). The section shows how many connections are in
use and free, the most the pool opens, the time of the last query, and the last
connection error with its time.

The other sections come from the database. Each one is read on its own: when
the account of the connection may not read something, that section says so and
the others are still there.

For ClickHouse:

- **Server** – the version, the uptime and the account that Telescope uses.
- **Limits of the account in ClickHouse** – `readonly`, `max_execution_time`,
  `max_memory_usage`, `max_concurrent_queries_for_user`, `max_rows_to_read`,
  `max_bytes_to_read` and `max_result_rows`, as ClickHouse applies them to the
  account. Telescope does not set these limits: an administrator of ClickHouse
  does, and here you can see the result.
- **Table** (a source only) – the engine, the number of rows, the size, the
  sorting key and the partition key. The **Time column** row says if the time
  column of the source is in the sorting key. If it is in neither key, each
  query reads the whole table, and the row has the mark **Warning**. The row has
  the same mark when an integer time column holds milliseconds, microseconds or
  nanoseconds: Telescope reads it as seconds, so queries find no rows.
- **The last hour** – four charts by minute, each in a block of its own, from
  `system.query_log`: the number of queries and how many failed, the median
  and the 95th percentile of the duration, the bytes read, and the memory of the largest query. Only `SELECT`
  queries of the account of the connection to tables of data are counted; for
  a source, only the queries to its table. Inserts are not counted. If another
  program reads with the same account, its queries are counted too, so give
  Telescope an account of its own. The account needs `SELECT` on
  `system.query_log`. In a cluster this is the log of the one server that
  answered.

For StarRocks and Docker the tab shows the version of the server.

Kubernetes sources have one more section on this tab, **Metadata collection**,
reporting the health of the background metadata collection that source depends
on. That section is readable by anyone with `read` on the source, including
people who never query the source.

**Collector** is the state of the worker filling this source's metadata, read
from the lease it holds while working — not from configuration, which only says
where collection is _supposed_ to happen:

| Label           | Meaning                                                     |
| --------------- | ----------------------------------------------------------- |
| **Running**     | A collector holds the lease and is renewing it              |
| **Stopped**     | A lease exists but has gone unrenewed — its owner went away |
| **Not running** | No lease at all: nothing has ever collected this source     |

Next to it is when the collector last reported, rounded to something honest
("12 minutes ago"), so a collector that died overnight is visible here before
anyone notices stale pods in the explorer.

**Contexts** shows how many of the source's contexts have been collected, with
counts of those still pending and those unreachable. **Collected by** is the
server process that holds the lease, and **Lease renewed** is when it last did
so.

The table under it has a row for each context:

- **State** – **Ready**, **Syncing**, **Not started**, **Error** (never collected),
  **Degraded** (collected before and failing now, so its data gets old), or
  **Pending** (nothing collected yet under the present configuration).
- **Synced** – when the context was last listed in full. Changes after that come
  as events and do not move this time.
- **Namespaces**, **Pods**, **Containers** – how many are stored. Zero until the
  context is **Ready** or **Degraded**: what is stored before that can be older
  than the filters of the source.
- **Error** – the reason: an expired token, a certificate that is not accepted, a
  cluster that refuses the connection. The address of the cluster and the files
  of the server are not in it; the server log has them.

See [Metadata collection](/concepts/metadata-collection) for what the collector
does and how to run it as its own process.

### Collected and Collector

A Kubernetes source has two more tabs, for anyone with `read` on it. Both read
the database of Telescope and ask no cluster. **Refresh** on these tabs, and on
the table of contexts of the **Status** tab, reads it again.

- **Collected** – the pods that the collector holds, with the context, namespace,
  phase, node and workload of each. The filter above the table searches all of
  these. Only contexts that are **Ready** or **Degraded** are here. A pod that is
  missing here cannot be found in the explorer either: look
  at the state of its context, and at the namespace settings and pod selectors of
  the source.
- **Collector** – for each context, how many times a watch failed (**Watch
  failures**), how many times a write to the database failed (**Write failures**),
  and when the cluster last sent something (**Last event**). The counters start
  from zero when the configuration of the source changes. A few failures are
  normal, because a watch that fails is opened again; a number that grows is not.

## Source permissions

Access to a source comes from roles on the source, independent of its
connection. See [Roles and permissions](/concepts/roles) for every role and
permission.

### Permission requirements

| What you want to do            | Required permissions                                                    |
| ------------------------------ | ----------------------------------------------------------------------- |
| See the source in the list     | `read` on the source                                                    |
| Create a new source            | `global_create_source` AND `use` on the connection                      |
| Edit source configuration      | `edit` on the source                                                    |
| See the Status tab             | `edit` on the source; for the collection of a Kubernetes source, `read` |
| See Collected and Collector    | `read` on the source                                                    |
| Query logs from the source     | `read` AND `use` on the source                                          |
| Use raw SQL conditions         | `raw_query` on the source                                               |
| Save views for all its readers | `manage_saved_views` on the source                                      |
| Delete the source              | `delete` on the source                                                  |
| Grant access to others         | `grant` on the source                                                   |

A global permission stands for the same permission on every source:
`global_edit_source` is `edit` on each of them.

:::note
Creating a source requires two permissions:

1. the global permission **`global_create_source`**
2. **`use`** on the connection you want to use

`use` on a connection alone is not sufficient to create sources.
:::

## Managed by another tool

A source that a tool such as Terraform manages has a **Managed by terraform**
banner on its page, and Telescope asks **Change anyway?** before it saves a
change to it. It works as for a
[connection](/ui/connection#managed-by-another-tool), **Remove from terraform
management** included.

## Deleting sources

To delete a source, open its page and click **Delete**.

:::tip
Deleting a source does **not** delete the underlying connection. The connection remains available for other sources or for creating new sources.
:::

## Best practices

1. **Naming**
   - Use descriptive names indicating data type and environment
   - Examples: "Production App Logs", "Staging API Logs", "Audit Trail"

2. **Connection selection**
   - Reuse existing connections when accessing the same system
   - Create separate sources for different databases/tables on the same connection

3. **Column configuration**
   - Only expose columns needed for log analysis
   - Configure severity column/rules if your logs have severity information

4. **Access control**
   - Grant minimum required permissions
   - Give the **User** role to people who need to query logs
   - Give `raw_query` (the **Raw query user** role) to trusted users only

## Related documentation

- [Source concepts](/concepts/source) – Technical details about sources
- [Connection configuration](/ui/connection) – How to create and manage connections
- [Authentication & authorization](/concepts/auth) – Permission model details
