---
title: Creating a Kubernetes source
description: Step-by-step guide for creating and configuring Kubernetes sources
---

Learn how to create a Kubernetes source to query logs from pods and containers via the Kubernetes API.

## Prerequisites

You need the `global_create_source` permission, and an existing Kubernetes
connection on which you have the `use` permission. See
[Creating a Kubernetes connection](/ui/connection/kubernetes) for connection
setup instructions.

### Step 0: Open form

Open **Sources** and click **New source**.

### Step 1: Connection

Choose an existing Kubernetes connection from the dropdown and configure namespace filtering:

:::tip
The list has only the connections you can use. If the one you need is not
there, ask its owner or an admin for a role with the `use` permission on it, or
[create a new Kubernetes connection](/ui/connection/kubernetes).
:::

**Namespace filtering (optional):**

Configure which namespaces are available:

- **Namespace label selector** – Filter namespaces by labels using [Kubernetes label selector syntax](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#label-selectors) (e.g., `env=production`)
- **Namespace field selector** – Filter namespaces by fields using [Kubernetes field selector syntax](https://kubernetes.io/docs/concepts/overview/working-with-objects/field-selectors/) (e.g., `metadata.name=default`)
- **Namespace FlyQL filter** – Use FlyQL expressions for complex namespace
  filtering. The keys are those of the namespace object, for example
  `metadata.name ~ prod or metadata.name = default`

:::note[Namespace filtering differences]

- **Namespace label selector** and **Namespace field selector** use **Kubernetes API syntax** ([label selectors](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#label-selectors), [field selectors](https://kubernetes.io/docs/concepts/overview/working-with-objects/field-selectors/)) and are sent directly to the Kubernetes API for server-side filtering.
- **Namespace FlyQL filter** is applied after retrieving data from Kubernetes API on the full [namespace object](https://kubernetes.io/docs/reference/kubernetes-api/cluster-resources/namespace-v1/) (client-side filtering).
  :::

**Pod filtering (optional):**

Restrict which pods this source collects at all:

- **Pod label selector** – [Kubernetes label selector syntax](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#label-selectors) (e.g., `app=api,tier!=batch`)
- **Pod field selector** – [Kubernetes field selector syntax](https://kubernetes.io/docs/concepts/overview/working-with-objects/field-selectors/) (e.g., `status.phase=Running`)

Both are sent to the Kubernetes API by the background metadata collector, so
excluded pods are never gathered and never stored. This is source-level scope,
not a query filter: a pod excluded here cannot be reached from this source at
all. To narrow a single query instead, use the [scope panel](/howto/kubernetes#scope-selection) or the [Containers filter](/howto/kubernetes#container-filtering).

**Max streams (default 50):**

The most log streams a single query from this source may read. Kubernetes serves
logs one stream per container and has no batch endpoint, so this is the number
of connections one run opens against the cluster. A query resolving to more is
refused before any of them is made, and the explorer says so before you press
Execute.

A condition in the query on `context`, `namespace`, `pod`, `container`, `node`,
`status`, `labels` or `annotations` narrows the streams too: Telescope knows
these values for each container before it reads a log, so it reads only the
containers that the condition can match, and only they count against the limit.
For example `namespace=shop and body~'error'` reads the containers of `shop`
only. A condition that a row can pass without it, such as
`namespace=shop or body~'error'`, narrows nothing.

This is deliberately low. A selection that resolves to thousands of streams is
nearly always a mis-click, and the cost of it lands on the cluster's apiserver
rather than on the person who made it — so raising the ceiling is a per-source
decision someone has to take on purpose.

It is a different setting from the connection's **Max concurrent requests**,
which bounds how many of a run's requests are in flight at once. That one is
about pacing, and is usually owned by whoever administers the connection; this
one is about how much a single query is allowed to ask for at all.

### Step 2: Columns

Review the predefined column list:

- Kubernetes sources have a fixed, predefined list of available columns
- The column list cannot be modified (no adding or removing columns)
- Each column has a short default description. You can change it in the
  column's **Description** field; leave the field empty to get the default
  back. The explorer shows it when you point at the column header
- **Allow in Facets** puts a column in the [facets panel](/ui/explorer#facets)
  of the explorer. A new source has it on for `severity`, `context`,
  `namespace`, `container`, `node` and `status`

**Available columns:**

| Column        | Type     | Description                                              |
| ------------- | -------- | -------------------------------------------------------- |
| `time`        | datetime | Timestamp of the log entry                               |
| `severity`    | string   | Extracted severity level (configured via severity rules) |
| `context`     | string   | Kubernetes context name                                  |
| `namespace`   | string   | Kubernetes namespace                                     |
| `pod`         | string   | Name of the pod                                          |
| `container`   | string   | Name of the container                                    |
| `node`        | string   | Name of the node hosting the pod                         |
| `labels`      | json     | Pod labels as JSON object                                |
| `annotations` | json     | Pod annotations as JSON object                           |
| `body`        | json     | Log message content (normalized from container output)   |
| `status`      | string   | Pod status (Running, Pending, etc.)                      |

### Step 3: Settings

Configure source settings:

- **Time column** – Always `time`; the field is read-only
- **Default chosen columns** – Select which columns are displayed by default in
  the explorer (time column is always included). The form starts with `pod`,
  `container`, `body`
- **Row filter** – A FlyQL expression that every row must match, together with
  the query (optional), for example `namespace = 'shop'`. See
  [Row filter](/concepts/source#row-filter)
- **Severity extraction** and **Severity remapping** – Rules to extract and normalize severity from log messages
  - See [Severity rules concept](/concepts/severity-rules) for understanding how they work
  - See [Severity rules by example](/howto/severity-rules) for configuration examples
- **Execute query on open** – Controls whether the query runs when the explorer
  opens, or the user must press **Execute**

### Step 4: Naming

Specify source identification:

- **Name** – Human-readable source name (e.g., "Production K8s Logs")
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
A query of a Kubernetes source holds in memory every log line that the selected
containers wrote from the start of the time range until now. The row limit does
not make this smaller. Keep the time range narrow and the scope small.
:::

This comes from how Kubernetes serves logs, not from a choice in Telescope. A
database receives the whole query and gives back only the rows of the answer.
The Kubernetes API can not do that:

- **One container for each request.** There is no request for "the logs of this
  namespace". Telescope opens one stream for each container, up to **Max
  streams**.
- **No filter on the server.** The API has no query language. To apply your
  query, Telescope must read each line and examine it.
- **Only a start time.** A request can say "since", but not "until". When the
  time range ends an hour ago, the API still sends everything up to now, and
  Telescope drops the lines after the end.
- **No order across containers.** Each stream is in time order, but the newest
  100 rows of 50 containers can come from any of them. Telescope must have the
  lines of all streams before it can sort them and cut to the row limit.
- **No counts.** The histogram needs the number of matching lines for each
  interval of the whole time range. The API does not count; Telescope counts the
  lines it read.

For this reason a ClickHouse or StarRocks source reads rows one at a time and
stops at a size limit, and a Kubernetes source can not: there is nothing to stop
early that would still give a correct answer.

What bounds the memory of one query:

- the time range, and the [guardrail](/concepts/guardrails) **Longest time
  range**;
- **Max streams** of the source;
- the scope of the query: the [scope panel](/howto/kubernetes#scope-selection),
  the [Containers filter](/howto/kubernetes#container-filtering), and conditions
  on `namespace`, `pod` or `container` in the query;
- the guardrails **Concurrent, everyone** and **Concurrent, per user**, which
  bound how many such queries run together.

Give the Telescope container a memory limit, so that a query that is too large
ends in a restart of Telescope and not in a host with no memory.

## Best practices

1. **Use namespace filters** to limit scope and improve performance
2. **Configure severity rules** to enable colored log bars and severity-based grouping
3. **Use descriptive names** indicating environment and purpose
4. **Select minimal default columns** to keep the interface clean (you can always add more when querying)

## Related documentation

- [Kubernetes setup guide](/howto/kubernetes) – Complete guide for Kubernetes log setup
- [Kubernetes source details](/concepts/source#kubernetes-source) – Technical details
- [Severity rules](/concepts/severity-rules) – Understanding severity extraction
- [Scope selection](/howto/kubernetes#scope-selection) – Narrowing a single query
