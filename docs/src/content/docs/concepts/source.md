---
title: Source
description: Understand how Sources work in Telescope and their relationship with Connections
---

A **Source** is an object that defines how to access and interpret data from an external system. Sources reference [Connections](/concepts/connection) for connectivity and add data-specific configuration on top.

While a [Connection](/concepts/connection) handles the technical connectivity (host, credentials, SSL), a Source defines:

- **Which data to access** (database, table, container filters)
- **Column mappings** (which columns to query, their types, display names)
- **Special column roles** (time column, severity column)
- **Query capabilities** (autocomplete, suggestions, raw queries)
- **Access permissions** (who can read/use/edit the source)

## Source components

### Connection Reference

Every source references exactly one connection. The connection provides:

- Technical connectivity parameters
- Authentication credentials
- Protocol configuration

:::note
For ClickHouse and StarRocks sources, the database and table are specified in the **Source** configuration, not in the Connection. This allows multiple sources to use the same connection while accessing different databases or tables.
:::

### Data Location (ClickHouse / StarRocks)

For ClickHouse sources:

- **`database`** – Which database to query
- **`table`** – Which table contains the data

For StarRocks sources:

- **`catalog`** – Which catalog to use (default: `default_catalog` for internal tables)
- **`database`** – Which database to query
- **`table`** – Which table contains the data

### Column Configuration

Sources define which columns from the underlying data should be exposed:

- Column names and display aliases
- Column descriptions: what each column holds, for people and for API clients
- Data types
- Autocomplete and suggestion settings
- JSON string handling
- Enum values

### Special Columns

- **Time Column** – Used for time-range queries in the explorer
- **Date Column** – An optional date column next to the time column
  (ClickHouse and StarRocks)
- **Severity Column** – Used for colored log bars and default grouping
- **Default Chosen Columns** – Columns shown by default in results

## Source Types

The **type** of a source says what its data is. It is chosen when the source is
created, and cannot be changed after.

| Type        | Data                       | Kinds                 | Opens in the explorer |
| ----------- | -------------------------- | --------------------- | --------------------- |
| **Logs**    | Log rows, each with a time | All                   | Yes                   |
| **Generic** | A table of any other data  | ClickHouse, StarRocks | No                    |

### Logs

The usual type: rows that people search in the explorer, the API and MCP. A
logs source needs a time column. It can have a severity column, raw queries,
saved views and a [scope](#scope).

### Generic

A table that does not hold logs, for example a list of services and their
regions. It needs no time column, and has no severity and no raw queries.

At this time, a generic source has one use: it gives the values for the
[scope fields](#scope-fields) of logs sources.

- Who reads the logs needs no rights on the generic source: they see only the
  values of the column that the scope names.
- Who sets up the scope needs `read` and `use` on the generic source.
- A generic source that a scope uses cannot be deleted.

## Source Kinds

The **kind** of a source says where its data is. The kind comes from the
connection.

### ClickHouse Source

Uses a ClickHouse connection to query log data from ClickHouse tables.

**Requirements:**

- ClickHouse connection (HTTP/HTTPS protocol only)
- Database and table specification
- Time column for temporal queries

For ClickHouse connections, Telescope uses [clickhouse-go](https://github.com/ClickHouse/clickhouse-go) over HTTP(S). The native protocol is not supported.

It can have a [scope](#scope), and its type can be [generic](#generic).

### StarRocks Source

Uses a StarRocks connection to query log data from StarRocks tables.

**Requirements:**

- StarRocks connection (MySQL protocol)
- Catalog, database, and table specification
- Time column for temporal queries

It can have a [scope](#scope), and its type can be [generic](#generic).

StarRocks sources support the **catalog** concept, allowing queries against both internal (native) tables and external catalogs (Hive, Iceberg, Hudi, etc.). Query hints can be configured to tune performance via StarRocks `SET_VAR()` syntax.

:::note
For StarRocks sources, the catalog, database, and table are specified in the **Source** configuration, not in the Connection. This allows multiple sources to use the same connection while accessing different catalogs, databases, or tables.
:::

### Docker Source

Uses a Docker connection to stream logs from containers.

**Requirements:**

- Docker connection (local or remote socket)
- Predefined column set

**Limitations:**

- The column list is fixed: columns cannot be added, removed or renamed
- The time column is always `time`

:::note[Log message structure]
Docker container logs arrive as plain text strings. Telescope normalizes them by wrapping each log line in a JSON structure with a `body` column containing the original log message. For example, the log string `[ERROR] Connection failed` becomes `{"body": "[ERROR] Connection failed"}`. This normalization allows [Severity Rules](/concepts/severity-rules) to extract severity from the message text using JSON paths or regex patterns.

Docker cuts a line longer than 16 KB into pieces. Telescope puts them together again, so such a line is one row, up to 1 MiB. A longer line is shown as several rows with the same time.
:::

### Kubernetes Source

Uses a Kubernetes connection to query logs from pods and containers via the Kubernetes API.

**Requirements:**

- Kubernetes connection, in any of its
  [auth modes](/concepts/connection#kubernetes-connection): cluster
  credentials, kubeconfig or in-cluster
- Namespace and pod selectors on the source itself

**Features:**

- Multi-context and multi-namespace support
- Source-level pod scope (Kubernetes label and field selectors)
- Per-query scope selection down to individual containers
- Rich metadata (pod labels, container names, node information)
- Predefined column set with Kubernetes-specific metadata

:::note[Log message structure]
Kubernetes pod logs arrive as plain text strings from the Kubernetes API. Similar to Docker sources, Telescope normalizes them by wrapping each log line in a JSON structure with a `body` column containing the original message. This allows [Severity Rules](/concepts/severity-rules) to extract severity from the log text.
:::

See the [Kubernetes Setup Guide](/howto/kubernetes) for detailed setup instructions.

## Scope

A **scope** is what people choose before they read the logs, apart from the
query. Use it for data that must not be read whole.

| Kind                  | Scope                                                        |
| --------------------- | ------------------------------------------------------------ |
| ClickHouse, StarRocks | The scope fields that the source names                       |
| Kubernetes            | Built in: the clusters, namespaces, workloads and containers |
| Docker                | Built in: the containers                                     |

Scope is not access control: a person can choose any value. Access is given on
the source.

### Scope fields

A **scope field** is a column whose values people choose. An example is the
region, when the table is split between servers by region. See
[Setting up a scope](/ui/source#setting-up-a-scope).

- The chosen values are added to every read of the table: the rows, the graph,
  autocomplete, the keys of JSON columns and raw queries.
- A **required** field without a value stops the read before it reaches the
  database. This is the same in the explorer, the API and MCP.
- The values to choose from come from a fixed list, or from a column of a
  [generic source](#generic). A field can also take any value, with no list.
- A field with a list can allow other values: people then type a value that the
  list does not have.
- A column of the scope cannot be used in the query: choose its values in the
  scope. Saved views that use it there stop working, so Telescope shows how many
  there are when you save the source.
- If the generic source writes the same names in another case than the logs do,
  set **Case of the values**: `EU-West` is then offered, and searched for in the
  logs, as `eu-west`. The column of the logs is compared as it is, so its index
  still works. For any other difference, make a view in the database and use it
  as the generic source.

## Row filter

A **row filter** is a condition in the settings of a source. Telescope adds it
to every read, so the source gives only the rows that match. Use it to make a
source of one part of a table or of a connection: one service, one tenant, one
environment.

| Kind                  | Syntax                                                                  |
| --------------------- | ----------------------------------------------------------------------- |
| ClickHouse, StarRocks | A SQL condition, put into the `WHERE` as it is, in parentheses          |
| Docker, Kubernetes    | A [FlyQL](/concepts/querying) expression over the columns of the source |

- It applies to the rows, the graph, the facets, the live stream, autocomplete
  and raw queries, in the explorer, the API and MCP. A generic source can have
  one too: a scope then offers only the values of the matching rows.
- For ClickHouse and StarRocks, Telescope tries the condition on the table when
  you save it, and refuses one that the database does not accept. It is tried
  again when the connection, the database or the table changes, not when another
  setting does. The database must therefore answer at that moment.
- Telescope checks that the condition works, not that it says what you mean.
  Look at the rows after you set it.
- For Docker and Kubernetes it filters log rows only. The lists of containers,
  namespaces and pods still show every object that the source can see.

The explorer does not show that a source has a row filter. These people can see
the text:

- who can `read` the source, in its settings;
- who has `view_request_diagnostics`, in the SQL of a query.

Only a person with `edit` can set, change or remove it. To set or change it on a
ClickHouse or StarRocks source, `use` on the source is needed too: the condition
runs in the database when it is saved.

:::caution[A row filter is not a security boundary]
A person with `raw_query` can, on purpose, write a condition that goes around
the row filter, and a person with `edit` can remove it. To keep tenants apart,
give the readers neither `raw_query` nor `edit`, or limit the database user of
the connection to the rows it may read.
:::

## Source as RBAC Entity

Sources act as independent RBAC entities, allowing fine-grained access control:

- Assign roles to users and groups
- Control who can read, edit, use, or delete the source
- Grant raw query permissions independently
- Manage access separately from the underlying connection

See [Source Roles](/concepts/roles#built-in-roles) for details.

### Raw queries

A raw query is a SQL condition in the data source's own dialect, added to the
search for ClickHouse and StarRocks sources. Telescope puts it in parentheses
after the time window and the FlyQL filter:
`WHERE <window> AND (<filter>) AND (<raw>)`, so `a OR b` narrows the search as
written. Telescope does not parse it: it is meant for people who are trusted
with the data source. Someone who holds `raw_query` can, on purpose, write a
condition that reaches past the window, the filter or the
[row filter](#row-filter) of the source, or reads other tables
through a subquery. The database user of the connection is what limits what
they can read; the [guardrails](/concepts/guardrails) still apply.

## Connection vs Source Permissions

Both Connections and Sources have independent permission models:

| Permission Level | Controls                              | Example                                                |
| ---------------- | ------------------------------------- | ------------------------------------------------------ |
| **Connection**   | Who can use the connection in sources | Alice can create sources using "Prod DB" connection    |
| **Source**       | Who can query data from the source    | Bob can query logs but can't edit source configuration |

A user needs:

1. **`global_create_source`, and `use` on the connection** – To create a
   source using that connection
2. **`read` and `use` on the source** – To query logs from that source

## Security notes

:::caution[Give the database user the least privileges]
The roles, the scope and the guardrails of a source limit what a person can do
through Telescope. They are not the boundary of the database. For a ClickHouse
or a StarRocks source, some settings and permissions put text into the SQL as
it is:

- a person with `raw_query` writes a SQL condition, and it can read other
  tables through a subquery;
- a person who can edit the source sets the database, the table, the
  **Order by** expression, the [row filter](#row-filter) and the query
  settings. The row filter is SQL that runs in the database when the source is
  saved, too.

The database user of the connection is what limits all of them. Give it
read-only access, and only to the tables that Telescope must read. Do not use
an administrator account, and use a separate database user for each connection
whose data must stay apart.
:::

## Relationship Diagram

```
Connection (Prod ClickHouse)
    ├── host: clickhouse.prod.com
    ├── credentials: ***
    └── ssl: enabled
         │
         ├─> Source A (Application Logs)
         │   ├── database: logs_db
         │   ├── table: app_logs
         │   └── columns: timestamp, level, message...
         │
         └─> Source B (Audit Logs)
             ├── database: audit_db
             ├── table: audit_trail
             └── columns: event_time, user_id, action...
```

## Source Lifecycle

1. **Creation**: User selects a connection they have the `use` permission on
2. **Configuration**: Specify database/table, load the columns from the table
   and choose the time column
3. **Usage**: Query logs through the explorer
4. **Updates**: Modify configuration (requires the `edit` permission)
5. **Deletion**: Remove source (does not delete the connection)

## Best Practices

1. **Naming**: Use descriptive names indicating data type (e.g., "Production App Logs", "Staging API Logs")
2. **Column Selection**: Only expose columns needed for log analysis
3. **Time Column**: Use the time/date column that matches your table's partition key for optimal query performance
4. **Severity Column**: Configure if your logs have severity/level information
5. **Connection Reuse**: Share connections across sources when appropriate
6. **Access Control**: Grant minimum required permissions

## Related Concepts

- [Connection](/concepts/connection) – Technical connectivity layer
- [Roles and permissions](/concepts/roles) – Permission model
- [Querying](/concepts/querying) – How to query data from sources
