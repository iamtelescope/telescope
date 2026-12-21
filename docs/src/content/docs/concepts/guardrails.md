---
title: Guardrails
description: Limits on queries to a data source - how many at once, how many per period, how long and how wide - set on connections and sources, with per-user overrides, and system limits on calls to Telescope itself
---

A log store answers whoever asks. One dashboard left refreshing, a script in a
loop or an MCP client that keeps asking for more can keep a ClickHouse busy for
everyone else. **Guardrails** are Telescope's limits on the queries it sends to
a data source: how many may run at once, how many may start per period, how
long one may run and how wide a time window it may cover.

Guardrails are set on [connections](/concepts/connection) and on
[sources](/concepts/source), on the **Guardrails** tab of each.

[System guardrails](#system-guardrails) are a separate set: limits on calls to
Telescope itself, not to a data source.

## The limits

<img src="/_assets/ui/guardrails_light.png" alt="The Guardrails tab of a source" class="shot-light" />
<img src="/_assets/ui/guardrails_dark.png" alt="The Guardrails tab of a source" class="shot-dark" />

| Limit                       | What it caps                                                | Range        |
| --------------------------- | ----------------------------------------------------------- | ------------ |
| Concurrent, everyone        | Queries running at once, from everyone together             | 1 to 10 000  |
| Concurrent, per user        | Queries running at once from one person or service account  | 1 to 10 000  |
| Queries per period          | Queries started per period, from everyone together          | see below    |
| Queries per period per user | Queries started per period by one person or service account | see below    |
| Query timeout               | How long one query may run                                  | 1 s to 300 s |
| Longest time range          | The widest time window a query may cover                    | 1 m to 365 d |

Every limit except the timeout can be left unset: it then does not apply. A
query always has a timeout. A new source starts with 15 concurrent queries per
user and a 60 s timeout; a new connection with a 60 s timeout and nothing else.

A rate is so many queries per period - 1 to 1 000 000 per 1 s to 24 h. The
whole allowance can be spent at once and comes back evenly over the period:
60 per 1 m allows 60 queries in a row, then one a second.

"Per user" means per person or service account, across all of its tokens and
sessions together. A second token does not buy a second allowance; a second
service account does.

The timeout is not only Telescope's: it is passed to ClickHouse
(`max_execution_time`) and StarRocks (`query_timeout`), so the source stops the
query on its side too.

## Connection and source together

A query has to pass the limits of its source **and** of its connection. The
stricter one wins: a source with a 300 s timeout on a connection with a 60 s one
runs queries for 60 s at most. Limits on a connection count queries across all
of its sources.

On a source's Guardrails tab, a value that is stricter on the connection says
so under the source's own: _In effect: 30 s, set on connection prod-ch._

## What counts

Everything Telescope asks the data source on someone's behalf counts as one
query: the rows of a search, the histogram, autocomplete, the list of JSON
keys. A search in the explorer on ClickHouse or StarRocks is at least **two**
queries - the rows and the histogram - so a rate of 1 per period refuses the
histogram of the very first search.

On both, the explorer splits the histogram of a long time range into
[several queries](/ui/explorer#a-long-time-range), and each of them counts. The
rows are always one query here, and so is the count of the
[facets](/ui/explorer#facets): the server reads it in parts, but it counts
once. With the default settings of a source, a search over a long range is
about 17 queries:

- **Rate.** Allow about 20 queries for each search that a person is meant to
  run. A rate that is too low stops the histogram before its end. The part that
  is already counted stays on the page.
- **Concurrency.** One search runs as many queries at once as the source has
  **Parallel graph queries**, one more for the rows and one more for the facets:
  4 by default. If you set a high number there, raise the concurrent limit per
  user too.

To get fewer queries, set a longer **Graph in one query up to** on the
source, [ClickHouse](/ui/source/clickhouse#step-1-connection) or
[StarRocks](/ui/source/starrocks#step-1-connection). The histogram over the API
and MCP is always one query.

The longest time range limits the window a search asks for, and the window
of the autocomplete and JSON key lookups that go to the source. A
[raw query](/concepts/source#raw-queries) is SQL Telescope does not parse, so
someone who holds `raw_query` can write one that reaches past the window; the
timeout, the concurrency and the rates still apply to it, as they are kept
outside the SQL.

What Telescope answers from its own data does not count: connection tests,
schema lookups, the [metadata collection](/concepts/metadata-collection)
poller, and the scope lists and autocomplete it serves from its cache.

## Over a limit

A query over a limit is refused at once; there is no queue. The explorer says
which limit and on what:

> Limit reached on source nginx: 2 queries per 1 h per user. Retry in 41 m.

A time range wider than the limit is stopped before the query is sent: the
explorer turns **Execute** off and says why under the time picker. So is a
range whose start is not before its end, and a time outside 1970-01-01 to
2262-01-01: neither can slip under the limit. A refused
autocomplete is not an error: a warning sign appears beside the query field,
and hovering it says which limit stopped the suggestions.

Over the [API](/api#guardrails), a refused query is
`RESOURCE_EXHAUSTED` with a `google.rpc.QuotaFailure` that names the limit and,
for a rate, a `google.rpc.RetryInfo` with the time to wait. A time range that is
too wide is `INVALID_ARGUMENT` on the window's start; a query stopped by the
timeout is `DEADLINE_EXCEEDED` with a message that names it. The
[Go client](/api/go-client#retries) retries a refusal it can wait out.

## Where you stand

Above the results, the explorer has a button that opens **Diagnostics**. Its
**Limits** tab lists every limit on the source and its connection, how much of
each is used, the timeout and the longest time range. It refreshes after every
search, every 15 s while the browser tab is visible, and when you open it.

When less than a fifth of a rate allowance is left, a yellow warning sign
appears beside the button, and a red one when nothing is left. Clicking it opens
the same tab.

Over the API, `GetQuota` answers the same question for a script before it
starts.

## Overrides

<img src="/_assets/ui/guardrails_override_light.png" alt="The form of a new override" class="shot-light" />
<img src="/_assets/ui/guardrails_override_dark.png" alt="The form of a new override" class="shot-dark" />

Some people and service accounts need more than everyone else - a team's
on-call engineer, an export job - and some need less. An **override** gives one
person or service account its own per-user limits on one connection or source:
concurrent queries, queries per period, the timeout and the longest time range.
Each of them is either as on the connection or source, its own value, or no
limit (the timeout always has a value).

- An override replaces values on its own connection or source only. An override
  on a source never lifts a limit of its connection; to give more there, add an
  override on the connection too.
- Limits on everyone still apply - unless the override says **not stopped by the
  limits on everyone**. That is a way in for an administrator when a source is
  overloaded: their queries still count against those limits, so everyone else
  runs out sooner, but are never refused by them. It works on that connection or
  source only.
- Adding, changing or removing an override starts the subject's per-user rate
  allowance afresh on that connection or source.

Overrides are listed on the Guardrails tab of the connection or source, and on
the **Guardrails** tab of the person or service account. Someone with an override
sees it in the explorer: the **Limits** tab says the limits there are their own.

## MCP log limits

An MCP client is a model that reads what Telescope returns, so a log query
through MCP has two more limits: the most rows it may return, and the largest
answer in bytes.

| Limit         | Default | Maximum | Server config                                  |
| ------------- | ------- | ------- | ---------------------------------------------- |
| Rows          | 50      | 500     | `mcp.logs.default_rows`, `mcp.logs.max_rows`   |
| Answer, bytes | 32 KiB  | 128 KiB | `mcp.logs.default_bytes`, `mcp.logs.max_bytes` |

The maximum is set in the [server config](/setup/config#mcp). A connection and
a source can each lower it with **MCP: most rows** and **MCP: largest answer**
(`mcp_logs_max_rows`, `mcp_logs_max_bytes`); they cannot raise it. The lowest
of the connection, the source and the server applies. A value that is not set
is the server's maximum.

The two limits are not equal. The bytes are a hard limit: the rows of one
answer never take more. The rows are a soft limit: rows with one timestamp
stay together, so an answer can have more rows than the limit when many rows
have the same timestamp. The bytes apply to the rows; the rest of an answer
(the names of the columns, the notes, the link) can add up to 32 KiB. To limit
what an agent can take in one answer, set the bytes.

An [override](#overrides) can give one person or service account its own
value on a connection or source, up to the server's maximum. There is no "no
limit" for these two.

They are in the **MCP log queries** group of the Guardrails tab. The largest
answer is typed in KiB. An empty field is the server's maximum, and the form
says what that is.

`GetQuota` shows the values that apply to the caller. They apply to the log
tools of the MCP server; see
[Exploring logs with an agent](/concepts/mcp-explore-logs).

## Live log streams

A live log stream (a tail) stays open and sends new rows as they come. It does
not end like a query, so it has its own limits. They are in the **Live log
streams** group of the Guardrails tab.

| Limit                  | What it caps                                                      | Range          |
| ---------------------- | ----------------------------------------------------------------- | -------------- |
| Open streams, everyone | Streams open at once, from everyone together                      | 1 to 10 000    |
| Open streams, per user | Streams open at once from one person or service account           | 1 to 10 000    |
| Data per stream        | Bytes one stream may send per minute                              | 1 KiB to 1 GiB |
| Containers per stream  | Docker containers or Kubernetes pod containers one stream follows | 1 to 10 000    |

The API names are `max_streams`, `max_streams_per_user`,
`max_stream_bytes_per_minute` and `max_stream_targets`. A new source starts
with 3 open streams per user and 50 containers per stream. A new connection
has no stream limits. As for the other limits, the stricter of the connection
and the source applies.

- **Streams and queries are counted apart.** An open stream does not take a
  place of the concurrent queries, and a running query does not take a place of
  the open streams.
- **Opening a stream counts as one query** against the queries per period.
  What the stream reads after that does not count.
- **A stream over its data limit stays open.** Telescope skips rows until the
  next minute and tells the reader that there is a gap.
- **A stream that starts in the past** asks for a time window, from its start
  to now. The longest time range applies to that window, as to a search.

An [override](#overrides) can give one person or service account its own
open streams per user, data per stream and containers per stream on a
connection or source: as on the resource, its own value, or no limit. **Not
stopped by the limits on everyone** lets the subject past the open streams on
everyone too.

The **Limits** tab of **Diagnostics** and `GetQuota` show the stream counters
with the queries. A stream counter only counts streams. A refused stream is
`RESOURCE_EXHAUSTED` with a `google.rpc.QuotaFailure`, as for a query:

> Limit reached on source nginx: 3 open streams per user. Try again later.

A Telescope replica that stops without closing its streams frees their places
on its own, within 90 s.

## System guardrails

System guardrails limit calls to Telescope itself. There are two, and each is
a rate per person or service account:

| Limit               | What it counts                                          |
| ------------------- | ------------------------------------------------------- |
| `api_rate_per_user` | Calls to the gRPC API and requests of the web interface |
| `mcp_rate_per_user` | Calls to MCP                                            |

Neither is set on a new installation: there is no limit until an administrator
sets one. A rate works as for a data source: 1 to 1 000 000 calls per 1 s to
24 h, the whole allowance can be spent at once and it comes back evenly.

- **One allowance for the API and the web interface.** A call to any gRPC
  method and a request of the web interface spend the same allowance of the
  same person. A second token or a second browser tab does not buy a second
  allowance. Calls to MCP have their own.
- **There is no way around it.** The limit applies to everyone it is set for,
  administrators included, and to every method, including the one that changes
  the limit.
- **Health checks, sign-in pages and static files do not count.** Neither does
  a call without a valid token.
- **A check that fails is a refusal.** When Telescope cannot read the counter,
  the call is refused, not let through.

:::caution[A low API limit stops the web interface]
One page of the web interface makes many requests. An API limit of a few calls
per minute makes the interface unusable for everyone it applies to, and that
includes the page where the limit is changed. If this happens, wait for the
allowance to come back, then raise the limit; or raise it directly in the
database: `UPDATE system_guardrails SET api_rate_requests = NULL,
api_rate_period_ms = NULL`.
:::

A **system override** gives one person or service account its own value of
either limit: a different rate, or no limit. A limit the override does not set
is the one for everyone. There is one override per subject, and a change to it
starts the subject's allowance afresh.

In the web interface they are on the **System** tab of the **Guardrails** page
under **Administration**: the two rates, the overrides, and
[who may use MCP](#who-may-use-mcp). The system override of one person or
service account is also on the **Guardrails** tab of its own page.

A call over a limit is refused at once. The web interface shows one notice,
"Too many requests", with the limit and the time to wait; it does not sign the
person out. Over the API it is `RESOURCE_EXHAUSTED`
with a `google.rpc.QuotaFailure` whose subject is `system/api` or `system/mcp`
and a `google.rpc.RetryInfo`. On the MCP endpoint it is HTTP `429` with a
`Retry-After` header. `GetSystemQuota` shows a caller its own limits
and how much of each is used; the call itself counts as one.

System guardrails need the global `manage_system_guardrails` permission, which
`tlsc-admin` has; `view_guardrail_usage` can read them. Refused calls are not
in the audit log: they are in the server log and in the
`telescope_guardrail_refusals_total` metric, with `resource_kind="system"`.

### Who may use MCP

A system setting, `mcp_access`, says who may use MCP:

- `everyone` - every person and service account. The default.
- `permission` - only those with the global `use_mcp` permission, which
  `tlsc-admin` has. The permission is checked on the owner of the token: the
  scope of a token does not matter, and `use_mcp` cannot be put in a scope.
- `off` - nobody.

A request to `/mcp` from someone who may not use it gets `403`. With
`mcp.enabled: false` in the [server config](/setup/config#mcp) there is no
endpoint at all, whatever this setting says.

It is changed on the **System** tab of the **Guardrails** page, or through
`SystemSettingsService`, with the global `manage_system_settings` permission. A change reaches every server process
within 5 seconds.

## Who sees what

| Who                                                 | Sees                                                                 | Changes                                       |
| --------------------------------------------------- | -------------------------------------------------------------------- | --------------------------------------------- |
| `read` on a connection or source                    | Its guardrails                                                       | -                                             |
| `use` on a source                                   | Their own quota, in the explorer and through `GetQuota`              | -                                             |
| `manage_guardrails` on a connection or source       | Its guardrails and its overrides                                     | Both                                          |
| global `view_guardrail_usage` (`tlsc-admin` has it) | Every override, the **Guardrails** page and what is in use right now | Only where they also have `manage_guardrails` |
| global `manage_system_guardrails` (`tlsc-admin`)    | The system guardrails and their overrides                            | Both                                          |
| global `manage_system_settings` (`tlsc-admin`)      | The system settings                                                  | Them                                          |
| everyone                                            | Their own system quota, through `GetSystemQuota`                     | -                                             |

No one sees another person's override without `manage_guardrails` on that
connection or source, or `view_guardrail_usage`. The built-in owner and editor
roles of a connection or a source carry `manage_guardrails`.

The **Guardrails** page under **Administration** lists the guardrails of every
connection and source, and on its **In use now** tab who holds the running
queries and how much of each rate is spent - a place to look when a source is
slow. Those two tabs need `view_guardrail_usage`. Its **System** tab has the
system guardrails and the MCP setting; the page opens for anyone who may read
one of the three.

## Running it

- **Reverse proxies.** A query may run up to 300 s, and Telescope keeps the
  response open a little longer to say how it ended. A proxy in front of
  Telescope that closes requests sooner cuts long queries off; give the read
  routes at least 330 s.
- **Counters live in Postgres.** The counters of the system guardrails too.
  They are shared by every replica, and survive a Telescope restart. A Postgres crash or failover empties them, which only
  resets them: running queries are forgotten and every rate allowance is full
  again.
- **A replica that dies mid-query** frees that query's slot on its own, after
  the query's timeout plus 30 s.
