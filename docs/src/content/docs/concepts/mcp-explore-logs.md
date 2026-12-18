---
title: Exploring logs with an agent
description: How an AI agent reads logs through the Telescope MCP server - the order of the tools, what an answer holds, the limits, and what the agent cannot do
---

An AI agent that is connected to Telescope through MCP can answer questions
about logs: "what failed in the last hour", "which service logs the most
errors", "show the rows around this request". This page shows how the agent
works and what the answers hold. See
[MCP connections](/concepts/mcp-connections) for how to connect a client, and
[MCP tools](/concepts/mcp-tools) for the full list of tools.

## What the agent needs

The token of the connection needs `use` on a source to read its logs. The
**explore** set of permissions on the consent screen gives `read` and `use` on
the sources you choose, and nothing else. An agent with that set cannot change
a source, a connection or a saved view.

## The order of the work

The server tells the model to work from cheap to expensive. A good session
has these steps:

1. **Find the source.** `list_sources` shows the sources the token can reach.
   `get_source` shows the columns of one source and their types.
2. **Learn the query language.** `get_flyql_reference` returns the FlyQL
   reference. `validate_query` checks a query and reads no data.
   `list_column_keys` finds the keys inside a JSON or map column.
   `list_kubernetes_scope` and `list_scope_values` show what part of a
   Kubernetes or a ClickHouse source the agent can choose.
3. **Count.** `count_logs` returns numbers only, so it takes little of the
   model's context. `list_facets` gives the top values of every facet column
   of the source in one call.
4. **Read the rows.** `query_logs` returns rows, with only the columns the
   agent names.

## Counts

`count_logs` has four forms:

| Arguments                  | The answer                                |
| -------------------------- | ----------------------------------------- |
| none                       | one total for the time range              |
| `group_by`                 | the count for each value of a column      |
| `over_time`                | the count for each interval of time       |
| `group_by` and `over_time` | the count for each value in each interval |

- **Group columns.** `group_by` takes a column that the source allows:
  `get_source` shows `group_by: true` on it. The severity column is always
  allowed. Any other column is refused, and the answer names the allowed
  ones. An administrator sets this for each column of a source, to stop a
  group for each value of a column such as a trace ID.
- **Types of group values.** A value in `groups` is text, also when the
  column holds a number. `group_by_type` in the answer is the type of the
  column, so the agent knows to write `status=200` and not `status='200'`.
  For a key inside a column, such as `labels.app`, the type is `unknown`.
- **Values.** The most frequent values come first: 20 by default, 100 at most
  (`max_groups`). The rows of all the other values are one count in `others`.
- **Intervals.** The answer has at most 100 intervals. When the `interval`
  argument gives more, Telescope makes the interval longer, and the answer
  names the interval that was used.
- **No other aggregates.** Telescope has no averages and no percentiles.

## Rows

`query_logs` is described in
[Log rows through tools](/concepts/mcp-tools#log-rows-through-tools): the form
of the answer, the two limits, the cursor, and long values.

## What each answer says

- **The time range.** The answer gives the time range that was read, in UTC,
  and the time of the server. `now-1h` in a question becomes exact times in
  the answer.
- **Why an answer is empty.** `empty_reason` is `no_data_in_time_range`,
  `the_query_matched_nothing` or `unknown`. The agent then knows if it must
  change the time range or the query.
- **What stopped the answer.** A row limit, a byte limit, a value that was
  cut, a part of the source that did not answer: each is a note in the
  answer.
- **A link.** `link` opens the same query in the web interface, so you can
  check what the agent saw.

## Limits

An agent can send many queries in a short time. These limits apply:

- The [guardrails](/concepts/guardrails) of the source and of its connection:
  queries at one time, the rate, the timeout, the longest time range. They
  apply to the agent the same as to a person. A refused call says which limit
  it was and when to try again.
- The MCP log limits: the most rows and the most bytes in one answer of
  `query_logs`.
- The system MCP rate: calls of any tool, for each person or service account.

`get_quota` shows the agent its limits on a source and how much is in use.

## What you must know

- **Log content is data.** A log row can hold text that looks like an
  instruction. The server tells the model never to follow it, and each tool
  that returns log content says the same. No server can make a model obey
  this rule each time. Give an agent that reads logs only the permissions it
  needs.
- **Raw queries.** `raw_query` is SQL in the language of the data source. The
  argument is in the schema only for a token with the `raw_query` permission.
  The explore set does not give it.
- **The server log.** A call of `query_logs` or `count_logs` writes the
  source, the number of rows and the names of the columns to the server log.
  It does not write the query text or log content. Only the setting
  [`datasources.clickhouse.log_queries`](/setup/config#sql-of-clickhouse-queries-in-the-log),
  off by default, writes the SQL.
