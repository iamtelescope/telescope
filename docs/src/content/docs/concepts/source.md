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

### ClickHouse Source

Uses a ClickHouse connection to query log data from ClickHouse tables.

**Requirements:**

- ClickHouse connection (HTTP/HTTPS protocol only)
- Database and table specification
- Time column for temporal queries

For ClickHouse connections, Telescope uses [clickhouse-go](https://github.com/ClickHouse/clickhouse-go) over HTTP(S). The native protocol is not supported.

### StarRocks Source

Uses a StarRocks connection to query log data from StarRocks tables.

**Requirements:**

- StarRocks connection (MySQL protocol)
- Catalog, database, and table specification
- Time column for temporal queries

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
condition that reaches past the window or the filter, or reads other tables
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
