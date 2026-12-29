---
title: Creating a ClickHouse source
description: Step-by-step guide for creating and configuring ClickHouse sources
---

Learn how to create a ClickHouse source to query logs from ClickHouse tables.

## Prerequisites

You need the `global_create_source` permission, and an existing ClickHouse
connection on which you have the `use` permission. See
[Creating a ClickHouse connection](/ui/connection/clickhouse) for setup
instructions.

### Step 0: Open form

Open **Sources** and click **New source**.

### Step 1: Connection

Choose an existing ClickHouse connection from the dropdown and configure:

- **Type** – **Logs**, or **Generic** for a table that holds the values of a
  scope. See [Generic source](/concepts/source#generic)
  - Cannot be changed after creation
- **Database** – Database name in ClickHouse, picked from the databases the
  connection lists
- **Table** – Table name containing your logs, picked from the tables of that
  database

  Both lists are read through the connection's own user, so they show what that
  user can see. A name that is not listed can still be typed and taken as it is;
  when the connection cannot list anything, the fields are plain text inputs.

- **Query settings** – Optional ClickHouse SETTINGS clause appended to all queries
  - Comma-separated key=value pairs (e.g., `max_threads=4, max_memory_usage=10000000000`)
  - Applied to all queries executed on this source
  - Useful for performance tuning
  - `max_execution_time` is not allowed here: the query timeout comes from the source and connection limits, and Telescope sends it with every query
  - See [ClickHouse SETTINGS documentation](https://clickhouse.com/docs/en/operations/settings/settings) for available options
- **Graph in one query up to** – The longest time range that the explorer graph
  reads in one query, 1 hour by default. A longer range is split into
  [several queries](/ui/explorer#a-long-time-range)
  - Choose less for a large table, where one query would reach the timeout
  - Choose more for a small table: the graph then needs fewer queries
- **Parallel graph queries** – How many queries of one split graph run at the
  same time, from 1 to 16, 2 by default
  - Each of them counts towards the [guardrails](/concepts/guardrails#what-counts)

:::tip
The list has only the connections you can use. If the one you need is not
there, ask its owner or an admin for a role with the `use` permission on it, or
[create a new ClickHouse connection](/ui/connection/clickhouse).
:::

### Step 2: Columns

<img src="/_assets/ui/source_columns_light.png" alt="The Columns step of the source form" class="shot-light" />
<img src="/_assets/ui/source_columns_dark.png" alt="The Columns step of the source form" class="shot-dark" />

Add and configure columns for your source.

**Recommended approach:**

The step loads the column definitions from the ClickHouse table when you open
it with an empty list. Click **Autoload columns** to load them again: columns
that are already in the list stay as they are, and only new ones are added.

**Manual configuration:**

Click **Add column** to add columns one by one if autoloading is not available or you want custom configuration.

**Column properties:**

Each column has several properties:

- **Name** – Column name in the database table
- **Display name** – Column name shown in the logs explorer
- **Description** – What the column holds, in plain text, up to 1024
  characters. Autoload fills it from the column comment in ClickHouse; a column
  that is already in the list keeps its own. The explorer shows it when you
  point at the column header, and the query editor shows it beside the column.
- **Type** – Column type based on ClickHouse data type (used to determine eligible time columns)
- **Values** – Comma-separated list of predefined values (for `enum` type only)
- **Autocomplete** – Enable autocompletion for this column in query input
- **Suggest** – Suggest this column in query input
- **Treat as JSON string** – Whether to parse this column as JSON in results
- **Allow in GROUP BY** – Offer this column in **Group by** of the explorer
  graph. Turn it on only for columns with few different values
- **Allow in Facets** – Show the most frequent values of this column in the
  [facets panel](/ui/explorer#facets) of the explorer. The column
  loading turns it on, except for dates and times, numbers with a fraction, and
  columns that hold JSON, an array or a struct. In a `Map` column each key is a
  facet of its own. The form does not offer it for the time column, nor for a
  column that holds JSON, an array or a struct

:::tip[Turn facets off where they do not help]
Each facet column makes the facets query heavier, and it runs on every
**Execute**. Turn **Allow in Facets** off for a column with a different value in
almost every row, such as a trace ID or the text of the message.
:::

### Step 3: Settings

Configure which columns have special roles, and how the source is read:

- **Time column** – Used for filtering logs by time range (required)
  - Should match your ClickHouse table's partition key for optimal performance
  - Eligible column types: `DateTime`, `DateTime64`, `timestamp`, `UInt64`, `Int64`
  - An integer column (`UInt64`, `Int64`) must hold the number of seconds since 1970-01-01 UTC.
    With milliseconds, microseconds or nanoseconds the source is saved, but its
    queries find no rows, and the **Status** tab of the source says so. Use a
    `DateTime64` column for such a table, for example
    `ts DateTime64(9) ALIAS fromUnixTimestamp64Nano(ts_ns)`
- **Date column** – Additional date column if your schema separates date and
  time (optional). Eligible column types: `Date`, `Date32`
  - Telescope filters and sorts by the date first, then by the time
  - When the sorting key of the table has both, choose as the time column the
    one right after the date. With the key `(EventDate, EventTime, Timestamp)`
    it is `EventTime`
- **Order by** – The `ORDER BY` expression of the queries that read the rows
  (optional). Use it when the sorting key of the table is not the time column
  alone. With the key `(toStartOfHour(Timestamp), Timestamp)` it is
  `toStartOfHour(Timestamp) DESC, Timestamp DESC`
  - Empty: the date column and the time column, newest first
- **Severity column** – Used for colored log bars and default graph grouping (optional)
  - Configure this if your logs have a dedicated severity/level column
- **Default chosen columns** – Columns shown by default in the results table (required)
- **Row filter** – A SQL condition that is added to the `WHERE` of every query as
  it is (optional), for example `tenant = 'shop'`. The source then gives only the
  rows that match. Telescope tries it on the table when you save the source. See
  [Row filter](/concepts/source#row-filter)
- **Execute query on open** – Controls whether the query runs when the explorer opens, or the user must press **Execute**
  - A link or a saved view that carries a raw SQL clause never runs on open:
    the clause is shown in the editor and waits for **Execute**, because the
    link or the view may come from someone else
- **Scope** – Columns whose values people choose before they read (optional). See
  [Setting up a scope](/ui/source#setting-up-a-scope)

For a **Generic** source the time column is optional, and there is no severity
column, no order and no scope.

:::caution[Order by must give the newest rows first]
Telescope does not check the expression. It reads the rows from the newest to
the oldest, and these parts depend on that order:

- the row limit: the rows shown are the newest that match;
- a long search, which goes back in time and stops when it has enough rows;
- the next page in the API and in MCP, which goes on from the time of the last
  row.

An expression with another order, for example by a service name, gives rows
that are not the newest, and pages that repeat rows or lose them. The setting
is SQL that goes into the query as it is, so only a person who can edit the
source can set it. See [Security notes](/concepts/source#security-notes).
:::

### Step 4: Naming

Specify source identification:

- **Name** – Human-readable source name (e.g., "Production App Logs", "Staging API Logs")
- **Slug** – The source's address in URLs and the API (`/sources/<slug>`); see
  [Identifiers](/concepts/identifiers)
  - Lowercase letters, digits and hyphens, starting with a letter, up to 63
  - Follows the name until you edit it; left empty, the server builds one
  - Cannot be changed after creation
- **Description** – Optional description explaining what data this source provides

### Step 5: Review

Review your configuration and click **Create** to save the source.

## Best practices

1. **Autoload columns** when possible to ensure accuracy
2. **Use time column** that matches your ClickHouse partition key for optimal query performance
3. **Only expose columns** needed for log analysis to keep the interface clean
4. **Configure severity column** if your logs have severity/level information
5. **Use descriptive names** indicating data type and environment (e.g., "Production App Logs")

## Related documentation

- [Source concepts](/concepts/source) – Understanding sources and their role
- [ClickHouse source details](/concepts/source#clickhouse-source) – Technical details
- [Connection configuration](/ui/connection) – Setting up connections
