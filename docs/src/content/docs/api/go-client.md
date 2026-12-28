---
title: Go client
description: The Go package for the public API - connecting, paging, reading logs, errors and retries.
---

`github.com/iamtelescope/telescope/api/client` is a thin layer over the
[public gRPC API](/api). It connects and sends the token, gives every
method a short name, pages through lists and logs for you, turns log values
into plain Go values and errors into a Go type. Requests and responses are the
API's own messages from `telescope/v1`, so everything in the API reference
applies as it is.

```sh
go get github.com/iamtelescope/telescope/api
```

## Connecting

```go
import (
	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

c, err := client.New("telescope.example.com:9900", client.WithToken("tlsc_..."))
if err != nil {
	return err
}
defer c.Close()

me, err := c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
```

The connection uses TLS with the system's root certificates. For a server
without TLS, such as one on your own machine, add `client.WithInsecure()`;
without it, the token is never sent over plaintext.

| Option                                           | What it does                                                                                   |
| ------------------------------------------------ | ---------------------------------------------------------------------------------------------- |
| `WithToken(token)`                               | Sends `authorization: Bearer <token>` with every call                                          |
| `WithTokenSource(func(ctx) (string, error))`     | Asks for the token before every call, for a token that is renewed while the client lives       |
| `WithInsecure()`                                 | Plaintext HTTP/2, no TLS                                                                       |
| `WithTLSConfig(cfg)`                             | Your own `*tls.Config`: a private CA, a client certificate                                     |
| `WithInterceptor(i)`, `WithStreamInterceptor(i)` | gRPC interceptors, in the order given                                                          |
| `WithDialOptions(opts...)`                       | Any `grpc.DialOption`, for example `grpc.WithStatsHandler(otelgrpc.NewClientHandler())`        |
| `WithUserAgent(ua)`                              | Put in front of `telescope-go/<version>`                                                       |
| `WithLogger(logger)`                             | One `slog` record per call: method, duration, code; `ERROR` when the call failed, else `DEBUG` |
| `WithKeepalive()`                                | Pings every 30 s, so a dropped connection is found before the next call                        |
| `WithRetryPolicy()`                              | Retries a read that failed with `UNAVAILABLE` or on a guardrail, see [Retries](#retries)       |

The client reads a response of up to 32 MiB, which is enough for the answer to
a full list of 10000 role bindings; the default of gRPC, 4 MiB, is not. A
client in another language raises its own limit for such lists. Another value:
`WithDialOptions(grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(n)))`.

`client.NewFromConn(conn)` wraps a connection you made yourself, for example
one over `bufconn` in a test. `Close` then leaves that connection open.

## Methods

Each service is a field of the client, and each method takes the API's
request message and returns its response:

| Field             | Methods                                                                                                                                                                                                                                                                                                                                                                                     |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Identity`        | `WhoAmI`, `Version`                                                                                                                                                                                                                                                                                                                                                                         |
| `Connections`     | `List`, `ListAll`, `Get`, `Create`, `Update`, `Delete`, `Test`, `ListDatabases`, `ListDatabasesAll`, `ListTables`, `ListTablesAll`, `GetTable`, `Status`                                                                                                                                                                                                                                    |
| `Sources`         | `List`, `ListAll`, `Get`, `Create`, `Update`, `Delete`, `Status`, `KubernetesMetadataStatus`                                                                                                                                                                                                                                                                                                |
| `SavedViews`      | `List`, `ListAll`, `Get`, `Create`, `Update`, `Delete`                                                                                                                                                                                                                                                                                                                                      |
| `Query`           | `Logs`, `LogsAll`, `Histogram`, `Facets`, `ColumnKeys`, `ScopeValues`, `KubernetesScope`, `KubernetesStreams`, `KubernetesStreamsAll`, `DockerContainers`, `DockerContainersAll`, `ColumnValues`, `Validate`, `Tail`, `TailAll`                                                                                                                                                             |
| `Access`          | `List`, `ListAll`, `Grant`, `Revoke`, `ListGrantable`, `ListGrantableAll`, `ListSubjects`, `ListSubjectsAll`, `Set`, `SetManager`                                                                                                                                                                                                                                                           |
| `Roles`           | `List`, `ListAll`, `Get`, `Create`, `Update`, `Delete`, `ListPermissions`, `ListPermissionsAll`                                                                                                                                                                                                                                                                                             |
| `Users`           | `List`, `ListAll`, `Get`, `Create`, `SetActive`, `SetManager`, `RegenerateInvite`                                                                                                                                                                                                                                                                                                           |
| `Groups`          | `List`, `ListAll`, `Get`, `Create`, `Update`, `Delete`, `ListMembers`, `ListMembersAll`, `AddMembers`, `RemoveMembers`, `SetMembers`                                                                                                                                                                                                                                                        |
| `ServiceAccounts` | `List`, `ListAll`, `Get`, `Create`, `Update`, `Delete`, `ListTokens`, `ListTokensAll`, `CreateToken`, `DeleteToken`, `Orphaned`                                                                                                                                                                                                                                                             |
| `Tokens`          | `List`, `ListAll`, `Create`, `Delete`, `ListPermissions`, `ListPermissionsAll`                                                                                                                                                                                                                                                                                                              |
| `Guardrails`      | `Get`, `GetDefaults`, `Update`, `List`, `ListAll`, `ListUsage`, `ListUsageAll`, `Quota`, `ListOverrides`, `ListOverridesAll`, `GetOverride`, `CreateOverride`, `UpdateOverride`, `DeleteOverride`, `GetSystem`, `UpdateSystem`, `ListSystemOverrides`, `ListSystemOverridesAll`, `GetSystemOverride`, `CreateSystemOverride`, `UpdateSystemOverride`, `DeleteSystemOverride`, `SystemQuota` |
| `OAuthGrants`     | `List`, `ListAll`, `Get`, `Update`, `Delete`                                                                                                                                                                                                                                                                                                                                                |
| `SystemSettings`  | `Get`, `Update`                                                                                                                                                                                                                                                                                                                                                                             |
| `Audit`           | `List`, `ListAll`, `FilterSchema`                                                                                                                                                                                                                                                                                                                                                           |

```go
src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: "app-logs"})
```

A method whose API call returns nothing returns only an `error`. Every method
also takes `grpc.CallOption`s. The generated client is there too, as `Srv`:
`c.Sources.Srv.GetSource(...)`.

`Invoke` calls any method by its full name, with the same errors and retries,
for a tool that finds the methods at run time, as `telescopectl api` does.
`NewStream` does the same for a streaming method:

```go
var reply telescopev1.Source
err := c.Invoke(ctx, "/telescope.v1.SourceService/GetSource",
	&telescopev1.GetSourceRequest{Slug: "app-logs"}, &reply)
```

## Lists

`List` returns one page, exactly as the API does. `ListAll` returns every item
across all pages as an `iter.Seq2`; it sends the request again with each
`next_page_token` and stops at the last page. Page size and filters are taken
from the request, and so is a `page_token`, to start from the middle.

```go
for src, err := range c.Sources.ListAll(ctx, &telescopev1.ListSourcesRequest{Filter: `name ~ "app"`}) {
	if err != nil {
		return err
	}
	fmt.Println(src.GetSlug())
}
```

Leaving the loop early stops the paging.

## Logs

`Query.LogsAll` reads every row of a [log query](/api#reading-logs)
as the data source holds it while it pages (see
[what paging guarantees](/api#reading-logs) about late rows),
page after page, until the server says there are no more:

```go
req := &telescopev1.QueryLogsRequest{
	Source: "app-logs",
	Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
		Columns: proto.String("time, level, body"),
		Query:   "level='error'",
	}},
	Start: "now-1h",
}
for row, err := range c.Query.LogsAll(ctx, req) {
	if err != nil {
		return err
	}
	level, _ := row.Get("level")
	fmt.Println(row.Time, level, row.Map())
}
```

A row has its `Time`, the `Columns` of its page and its `Values`, already
turned into Go values; `Raw` is the row as it came. `query.ValueOf` does the
same for one `Value`, for code that reads pages with `Query.Logs`:

| `Value`        | Go                                           |
| -------------- | -------------------------------------------- |
| `null_value`   | `nil`                                        |
| `string_value` | `string`                                     |
| `bool_value`   | `bool`                                       |
| `int_value`    | `int64`                                      |
| `uint_value`   | `uint64` - a ClickHouse `UInt64` stays whole |
| `double_value` | `float64`                                    |
| `bytes_value`  | `[]byte`                                     |
| `time_value`   | `time.Time`, in UTC                          |
| `list_value`   | `[]any`                                      |
| `map_value`    | `map[string]any`                             |

**Incomplete results are an error by default.** If a page comes with
[warnings](/api#warnings), `LogsAll` still yields every row and then
ends with a `*query.IncompleteError` that lists them. To accept incomplete
results, handle the warnings yourself; then there is no error:

```go
c.Query.LogsAll(ctx, req, query.OnWarning(func(w *telescopev1.QueryWarning) {
	log.Printf("incomplete: %s", w.GetMessage())
}))
```

`Query.Histogram` is a single call: its response already holds every interval.

## Following logs

`Query.TailAll` follows a [stream of logs](/api#following-logs) and yields
each row and each gap:

```go
req := &telescopev1.TailLogsRequest{
	Source: "app-logs",
	Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{
		Columns: proto.String("time, level, body"),
		Query:   "level='error'",
	}},
	Start: "now-5m",
}
for item, err := range c.Query.TailAll(ctx, req) {
	if err != nil {
		return err
	}
	if item.Gap != nil {
		log.Printf("skipped: %s", item.Gap.GetMessage())
		continue
	}
	fmt.Println(item.Row.Time, item.Row.Map())
}
```

When the server ends the stream with `UNAVAILABLE` - after
`tail.max_duration`, or when it restarts - `TailAll` opens it again from the
last `resume_token`, so no row comes twice. A row
[written late](/api#rows-written-late) can come after newer ones. It waits 1 s before the first
new try and twice as long before each next one, up to 30 s, and stops after
5 tries in a row that got no message; `query.TailReconnects(n)` changes the
count, and `0` turns it off. Any other error ends the loop. Stop the stream
by leaving the loop or by cancelling `ctx`. `Query.Tail` gives the raw
stream, for code that reads the events itself.

## Errors

A failed call returns a `*client.Error`:

| Field         | What it holds                                                                                          |
| ------------- | ------------------------------------------------------------------------------------------------------ |
| `Code`        | The gRPC status code                                                                                   |
| `Message`     | The status message                                                                                     |
| `Reason`      | The [error reason](/api#errors), when the server sent one                                              |
| `Metadata`    | The reason's metadata, such as `source_count`                                                          |
| `Fields`      | For `INVALID_ARGUMENT`: each wrong field by its path in the request, and what is wrong with it         |
| `Diagnostics` | For a query that fails the [check](/api#checking-a-query): each problem, with its code and where it is |
| `Quota`       | For a [guardrail](/api#guardrails): which limit, as `Subject` and `Description`                        |
| `RetryAfter`  | For a rate limit: how long until a query fits again                                                    |

Its text has all of that, for example
`telescope: InvalidArgument: invalid request: start: Expected an RFC 3339 time...`.

```go
_, err := c.Sources.Get(ctx, req)
switch {
case errors.Is(err, client.ErrNotFound):
	// no such source, or you cannot read it
case errors.Is(err, client.ErrDataSource):
	// the data source behind a query failed it
case errors.Is(err, client.ErrQuotaExceeded):
	// a guardrail refused the query; e.RetryAfter says when a rate frees up
case errors.Is(err, client.ErrEtagMismatch):
	// the object changed after you read it; read it again
}

var e *client.Error
if errors.As(err, &e) {
	for path, problem := range e.Fields {
		fmt.Println(path, problem)
	}
}
```

There is an `Err...` value for each status code, and `client.IsReason(err,
reason)` checks any reason. The gRPC status is still there:
`status.Code(err)` works as with a plain gRPC client. Errors from calls made
through `Srv` are converted too, while your own interceptors see the
original gRPC error.

## Retries

`WithRetryPolicy()` retries only calls that change nothing - `Get…`, `List…`,
`QueryLogs`, `QueryHistogram`, `QueryFacets`, `QueryColumnKeys`, `QueryScopeValues`, `QueryKubernetesScope`, `QueryKubernetesStreams`, `QueryDockerContainers`, `QueryColumnValues`, `ValidateQuery`, `WhoAmi` - and never a create, an update, a
delete, a grant or any other change: an `UNAVAILABLE` can come after the
server committed the change and only the reply was lost, and a second try
would create it twice, or issue a token whose secret you never saw. The one
exception is a change that the system guardrail `api_rate_per_user` refused:
the server checks it before it starts the call, so nothing has happened, and
the policy waits and sends the change again. After an
`UNAVAILABLE` on a change, read the object back to see whether it happened.
A stream (`TailLogs`) is not retried by the policy; `TailAll` opens it again
from its resume token.

For a read, it retries a call that failed with `UNAVAILABLE` - the server
or the network was down - up to 4 attempts in all, waiting a random time of up
to 0.1 s, then 0.2 s, 0.4 s, at most 2 s. A call is never retried when the
data source failed the query (reason `DATA_SOURCE_ERROR`): sending it again
would run the same query again.

A query refused by a [guardrail](/api#guardrails) is retried too. One
over a concurrency limit is retried like `UNAVAILABLE`: slots free up within
seconds. One over a rate waits exactly as long as the server said, but only
when that is at most 30 s and fits in the call's deadline; otherwise the
error comes back at once, with `RetryAfter` set, for you to decide.
`ErrQuotaExceeded` matches only a limit: a bare `RESOURCE_EXHAUSTED`, such as
a message over the gRPC size limit, is never retried.

An `ABORTED` call (`ErrEtagMismatch`) is never retried: the object changed,
and only you can tell whether your change still applies.

## Testing your code

Each service takes the generated client interface: `sources.New(srv)` from
`github.com/iamtelescope/telescope/api/client/service/sources` builds one around
your own fake of `telescopev1.SourceServiceClient`. To test against a fake
server instead, serve it over `bufconn` and connect with
`client.NewFromConn`. The package ships no mocks; generate them with the tool
you already use.
