---
title: Creating a Docker source
description: Step-by-step guide for creating and configuring Docker sources
---

Learn how to create a Docker source to stream logs from containers.

## Prerequisites

You need the `global_create_source` permission, and an existing Docker
connection on which you have the `use` permission. See
[Creating a Docker connection](/ui/connection/docker) for setup instructions.

### Step 0: Open form

Open **Sources** and click **New source**.

### Step 1: Connection

Choose an existing Docker connection from the dropdown.

:::tip
The list has only the connections you can use. If the one you need is not
there, ask its owner or an admin for a role with the `use` permission on it, or
[create a new Docker connection](/ui/connection/docker).
:::

### Step 2: Columns

Review the predefined column list:

- Docker sources have a fixed, predefined list of available columns
- The column list cannot be modified (no adding or removing columns)
- Each column has a short default description. You can change it in the
  column's **Description** field; leave the field empty to get the default
  back. The explorer shows it when you point at the column header
- **Allow in Facets** puts a column in the [facets panel](/ui/explorer#facets)
  of the explorer. A new source has it on for `severity`, `container_name`,
  `stream` and `status`

### Step 3: Settings

Configure source settings:

- **Time column** – Always `time`; the field is read-only
- **Default chosen columns** – Select which columns are displayed by default in
  the explorer (time column is always included). The form starts with `stream`,
  `container_name`, `body`
- **Row filter** – A FlyQL expression that every row must match, together with
  the query (optional), for example `container_name = 'api'`. See
  [Row filter](/concepts/source#row-filter)
- **Severity extraction** and **Severity remapping** – Rules to extract and normalize severity from log messages
  - See [Severity rules concept](/concepts/severity-rules) for understanding how they work
  - See [Severity rules by example](/howto/severity-rules) for configuration examples
- **Execute query on open** – Controls whether the query runs when the explorer
  opens, or the user must press **Execute**

### Step 4: Naming

Specify source identification:

- **Name** – Human-readable source name (e.g., "Production Docker Logs")
- **Slug** – The source's address in URLs and the API (`/sources/<slug>`); see
  [Identifiers](/concepts/identifiers)
  - Lowercase letters, digits and hyphens, starting with a letter, up to 63
  - Follows the name until you edit it; left empty, the server builds one
  - Cannot be changed after creation
- **Description** – Optional description of what logs this source provides

### Step 5: Review

Review your configuration and click **Create** to save the source.

## Memory use

:::caution
A query of a Docker source holds in memory every log line that the containers
wrote in the time range. The row limit does not make this smaller. A wide time
range or a very long log line can use all the memory of the Telescope process,
and that takes it away from every user at once.
:::

This comes from how Docker serves logs, not from a choice in Telescope. A
database receives the whole query and gives back only the rows of the answer.
The Docker API can not do that:

- **One container for each request.** There is no request for the logs of all
  containers. Telescope opens one stream for each container.
- **No filter on the server.** The API has no query language. To apply your
  query, Telescope must read each line and examine it.
- **No order across containers.** Each stream is in time order, but the newest
  100 rows of ten containers can come from any of them. Telescope must have the
  lines of all streams before it can sort them and cut to the row limit.
- **No counts.** The histogram needs the number of matching lines for each
  interval of the whole time range. The API does not count; Telescope counts the
  lines it read.

For this reason a ClickHouse or StarRocks source reads rows one at a time and
stops at a size limit, and a Docker source can not.

Keep time ranges narrow, set the [guardrails](/concepts/guardrails) **Longest
time range** and **Concurrent, per user**, and give the Telescope container a
memory limit, so that a query that is too large ends in a restart of Telescope
and not in a host with no memory.

## Best practices

1. **Configure severity rules** to enable colored log bars and severity-based grouping
2. **Use descriptive names** indicating environment and purpose
3. **Select minimal default columns** to keep the interface clean

## Related documentation

- [Docker source details](/concepts/source#docker-source) – Technical details
- [Severity rules](/concepts/severity-rules) – Understanding severity extraction
- [Connection configuration](/ui/connection) – Setting up Docker connections
