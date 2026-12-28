---
title: 'Adding a feature'
description: 'The recipe for landing a change in the Go server, by the shape of the feature.'
---

The recipe for landing a new feature in the Go server, by feature shape. If your feature doesn't fit any shape below, that's a signal - talk it through before writing code.

## Reference implementation

The `users` domain is a small example of this recipe. Follow its file layout when you add a feature:

- Domain service: [`server/internal/domain/users/service.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/domain/users/service.go) + [`service_test.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/domain/users/service_test.go) (with an inline fake store).
- HTTP handler: [`server/internal/web/handlers/users/handler.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/web/handlers/users/handler.go) - exposes `GET /ui/v1/auth/whoami` and the user actions under `/ui/v1/rbac/users`. Its `whoami` is the one handler that also reads through a store interface (`WhoamiStore`); do not copy that part.
- Wiring: [`server/internal/app/deps_users.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/app/deps_users.go).
- Router mount: [`server/internal/web/router.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/web/router.go) calls `usersHandler.RegisterRoutes(engine)` after `RequireAuth`.
- End-to-end test: [`server/integration/whoami_test.go`](https://github.com/iamtelescope/telescope/blob/main/server/integration/whoami_test.go).

Copy this shape for new features; the rest of this doc explains the _why_ behind each piece.

## The default recipe (CRUD-shaped feature)

For a feature that owns an entity and exposes HTTP endpoints to manage it (e.g. "sources", "connections", "saved views"):

1. **Add the entity to `internal/store/<entity>.go`** - one new file. Define the struct mirroring the DB columns and the params structs; add the `Get/List/Create/Update/Delete` methods to the `Store` interface in `store.go`, and implement them in `internal/store/postgres/<entity>.go`. See [Data access](/development/architecture/server/data-access) for the conventions.

2. **Add the domain package at `internal/domain/<feature>/`** - usually two files:
   - `service.go` - `Service` interface + unexported `service` struct that implements it. The service holds dependencies: the store (`store.Store`, or an interface of its own with the methods it calls), the `audit.Recorder`, plus any sibling-domain `Service` interfaces it needs.
   - `convert.go` - converters between `store.<Entity>` and the domain's own types. The service takes and returns Go structs, never `json.RawMessage`: a `jsonb` column is decoded here, on the way out of the store, and encoded here on the way in. See [The domain does not know the wire format](/development/architecture/server/layering#the-domain-does-not-know-the-wire-format).

3. **Add the HTTP handler at `internal/web/handlers/<feature>/handler.go`** - a `Handler` struct holding the domain service, built by `NewHandler(svc)`. Expose the method `func (h *Handler) RegisterRoutes(r gin.IRouter)`, which makes the handler a `web.Routes`. Handlers do request decoding, call the service, and shape the response. Anything that exists only for this transport's format - accepting a list as comma-separated text, rejecting a key in the wrong object - lives here, not in the service. They may import `store` for its row types and error values, and call no store method; they do not touch `pgxpool` and do not contain business logic.

4. **Add wiring in `internal/app/deps_<feature>.go`** - one new file. Constructs the service (passing the store and any sibling services) and constructs the HTTP handler (passing the service). Keeps `app.go` short.

5. **Mount in `internal/web/router.go`** - pass the handler to `web.NewRouter` and add it to the list whose `RegisterRoutes(engine)` runs after `RequireAuth`. A handler that also has public routes implements `web.PublicRoutes` (`RegisterPublicRoutes`); those are registered before `RequireAuth`.

6. **Add a goose migration in `server/migrations/postgres/`** - `<NNNNN>_<descriptor>.sql` with `-- +goose Up` and `-- +goose Down` sections. Use the next free ordinal; never edit or renumber a released migration - deployed goose state depends on it.

That's it. Six files (often less if the feature is small).

### An update is a patch the domain applies

`Update` takes the input and a `patch.Mask` of the fields it names, never a
whole object the caller assembled from a read. Inside its transaction it locks
the row, builds the current input from it, copies the masked fields in an
`applyPatch` of its own, then validates, authorizes, writes and audits the
result. The web handler passes `patch.All()`; the gRPC handler translates
`update_mask` into domain paths. See [Layering](/development/architecture/server/layering).

### Every change is audited

A feature that changes Telescope's own settings records each change in the
[audit log](/concepts/audit-log), in the same transaction as the change. The
domain owns the transaction:

- **Run the change in `audit.InTx(ctx, store, fn)`** and do every write
  through the `tx` it hands you. Read the old state under a row lock in that
  transaction (`Get…ForUpdate`, `Lock…`), write, then record.
- **Record with the `audit.Recorder`** the service is built with:
  `Change(ctx, tx, event, old, new)` takes two projections and stores only the
  fields that differ (and nothing at all when none do); `Record` stores an
  event with no diff, such as a role grant. A projection is a small struct
  written for the audit log, never the store row or the API type: secrets go
  in as `audit.Secret`, lists of objects carry `audit:"key=…"`.
- **Pick the action from the catalog** in `domain/audit/actions.go`, adding
  one there when the change is new. The target is the top-level object - a
  connection, source, user, service account or group - and anything nested
  goes in `details`.
- **Write down what goes with a delete.** Before deleting, read what the
  cascade will take - role bindings, memberships, overrides, token scopes -
  and record each in its owner's history with the cause as `reason`. Finish
  with `recorder.Deleted` so the cleaner knows the object is gone.
- **Record refusals.** Where the service checks a permission before a change,
  pass the error to `recorder.Refuse` with the action and target it was
  about. `rbac.Require*` and `rbac.Deny` give the error its reason (`role`,
  `token_scope`, `not_visible`); a coverage refusal carries `not_covered`.

### A new permission is described where it is declared

A permission is added to `rbac.Catalog` with a description and the list of
operations it allows, in the words a reader of the documentation would use.
That list is the one reference: the role form shows it, `ListPermissions`
serves it, and [Roles and permissions](/concepts/roles) is generated from it.
`TestCatalog_EveryPermissionSaysWhatItAllows` fails on a permission without
operations, and `TestRoleDocs_AreGeneratedFromTheCatalogue` on a page that has
drifted from the catalogue - rerun it with `TELESCOPE_UPDATE_DOCS=1`. A new
permission joins no custom role; say so in the changelog, and say which
built-in roles gain it.

Two tests hold the line. `TestEveryStoreWriteIsAuditedOrExempt` fails on a new
`store.Store` method that writes until it is listed as audited (with its
action) or exempt (with why). `TestGRPC_EveryTelescopeMethodHasARule` fails on
a new gRPC method that changes something until a caller without rights is
shown to leave exactly one refusal.

### Naming conventions to respect

- The service interface is `Service`, not `<Feature>Service`. The package qualifier disambiguates: `sources.Service`, `users.Service`. Concrete implementation is the unexported `service`.
- The store file is named for the entity it owns: `store/sources.go`, not `store/source_repo.go` or `store/sources_repository.go`.
- The handler file is `internal/web/handlers/<feature>/handler.go`. The package name is `<feature>` (e.g. `package sources`); when collisions happen with other layers, importers alias.
- An entity people address gets a `slug`, checked and generated by `internal/common/slug.go` - never a local regex. It is set on create and no `Update` changes it; a different slug on update is a field error (`common.SlugImmutableMessage`). The database carries a `CHECK` on the format. See [Identifiers](/concepts/identifiers).
- Routes address entities by slug, not by id: `/ui/v1/<things>/:slug`. A database id never crosses the transport in either direction - not in a path, a request body or a response; `integration/no_numeric_ids_test.go` walks the read endpoints to hold that. A reference to another object is its slug, or a username for a person. A static segment never sits where a slug does - `/<things>/new` would shadow a thing called `new`. When a collection needs one, it goes under `-`, which no slug can be: `/<things>/-/new`. Pages under a slug (`/<things>/:slug/edit`) are fine. The same rule holds for the UI routes.
- The wiring file is `internal/app/deps_<feature>.go` (not `wire_*.go` - that name is reserved-feeling because of `google/wire`).

### Response envelope

Every `/ui/v1/*` JSON response is wrapped in the `response.UIResponse` envelope. The React SPA is written against this shape:

```go
import "github.com/iamtelescope/telescope/internal/response"

// success - payload under .data
c.JSON(http.StatusOK, response.New().WithData(payload))

// validation failure - fields under .validation.fields AND
// .validation.columns (both populated identically; some forms of
// the SPA read .columns and some read .fields)
c.JSON(http.StatusOK, response.New().MarkInvalid(
    map[string]string{"username": "is required"}, nil))

// app-level / infrastructure failure - error under .errors,
// result=false. NOTE the HTTP 200: see "200-not-5xx" below.
c.JSON(http.StatusOK, response.New().MarkFailed(err))

// resource not found (record doesn't exist) - same shape,
// also HTTP 200 (NOT 404 for record-level misses)
c.JSON(http.StatusOK, response.New().MarkFailedMessage("user not found"))

// auth missing - middleware-level 401 with the envelope
c.AbortWithStatusJSON(http.StatusUnauthorized,
    response.New().MarkFailedMessage("authentication required"))

// permission denied - 403 with the envelope
c.AbortWithStatusJSON(http.StatusForbidden,
    response.New().MarkFailedMessage("insufficient permissions"))
```

The envelope is initialized so empty slices/maps marshal as `[]`/`{}`, never `null`. See [`internal/response/response.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/response/response.go) and the [`rbac` handler](https://github.com/iamtelescope/telescope/blob/main/server/internal/web/handlers/rbac/handler.go) for the canonical usage.

### 200-not-5xx for application errors

Handler-detected errors return **HTTP 200** with `{result: false, errors: [...]}`. 5xx is reserved for panics caught by the Recovery middleware (and other genuinely catastrophic failures the framework throws before the handler runs).

The SPA's HTTP client at [`ui/src/api/http.ts`](https://github.com/iamtelescope/telescope/blob/main/ui/src/api/http.ts) treats a non-2xx response as a transport failure and never reads its body. So a handler that returns `500 + {errors:["DB is down"]}` shows up in the UI as a bare status code with the structured payload dropped. App-level failures are HTTP 200 with `result:false` - that is the contract the SPA is written against.

What still returns 4xx (and why):

- **401 from `auth.RequireAuth` middleware** - session is missing; the SPA's auth flow handles this as "go to /login" rather than a domain error.
- **403 from the `/ui/v1/rbac` and `/ui/v1/service-accounts` handlers** - the domain refused the caller (`ErrForbidden`: a missing `global_read_user`, `global_read_group`, `grant_global_role` and the rest); the body is the envelope with `insufficient permissions`.
- **404 from `ui.NoRoute`** - the URL itself doesn't match any registered handler; not a handler-level signal.

What does NOT return 4xx, even when it might feel natural:

- "Record not found" (group missing, user missing) → 200 + `errors:["group not found"]`.
- "Bad client input" (malformed JSON) → 200 + `errors:["invalid request body"]`.
- "Validation failed" → 200 + `validation.columns:{name:"…"}` (and the parallel `.fields`).

### Forbidden shortcuts

- **Don't put business logic in handlers.** They orchestrate; the service computes. Even a one-liner like "look up by slug and return" goes through the service so the next caller (gRPC, MCP, a worker, a test) gets the same path.
- **Don't have the handler take `*pgxpool.Pool`.** It takes the service.
- **Don't share the service struct across packages.** Each domain owns its own.
- **Don't return raw `gin.H{...}` for `/ui/v1/*`.** Use `response.UIResponse` so the SPA's contract holds.

## Variation: new data-source kind

Adding a new data-source kind (e.g. "Loki"):

1. Add the adapter under `internal/domain/datasources/<kind>/`.
2. Implement the `datasources.DataSource` interface
   (`internal/domain/datasources/datasource.go`) and register the kind from the
   package's `init()` with `datasources.Register("<kind>", New())`.
3. Import the package blank from `internal/app/deps_services.go`, which is where
   the existing kinds are pulled in for their registration side effect.
4. Add the kind's configuration structs: one in `internal/domain/connections`
   and one in `internal/domain/sources`, each implementing that package's
   `Data` interface, with a case in its `NewData` and in its `validateData`.
   The JSON tags are the stored form, and the adapter reads the same keys.
   The handlers need nothing: they decode into whatever `NewData` returns.
5. Skip the store + migration steps - an adapter owns no tables. A kind that
   needs cached metadata is the exception: the Kubernetes one has its own tables
   and a background worker, see [Background workers](/development/architecture/server/background-workers).

### What a read takes

`FetchData`, `FetchGraphData`, `FetchFacets` and `FetchDataAndGraph` take a
`datasources.ReadInput`: the columns expression, the FlyQL query, the raw
query, the context columns, the limit, the graph's group-by and step, and a
`TimeRange` of two absolute times. The adapter never sees JSON or a relative
time. The `/ui/v1` handler decodes the body and turns `now-15m` or a number of
milliseconds into a time (`domain/sources.ParseTimeRange`, one parser for every
kind and for saved views); the domain service checks the required fields.

The range is `[From, To)` - the start is in, the end is out - and an adapter
must keep it exactly:

- SQL sources filter with `time >= from AND time < to`, never `BETWEEN`.
  ClickHouse takes nanoseconds (`fromUnixTimestamp64Nano`); StarRocks keeps
  microseconds, so both ends are rounded up to the next whole microsecond
  (`FromMicroCeil`, `ToMicroCeil`), which is the same set of rows.
- Sources that read a stream ask for a wider window when their API is coarser
  (`FromSecondFloor`, `ToSecondCeil`) and then drop every row outside it with
  `TimeRange.Contains`.

### What a read returns

`FetchData` returns a `datasources.ReadResult` (`internal/domain/datasources/read.go`),
not the explorer's JSON. The adapter fills it and nothing else:

- `Columns` - every column of the source, in a fixed order, with its native
  type (`Type`) and whether it is a text column holding JSON (`JSONString`).
- `Rows` - newest first (oldest first when `ReadInput.OldestFirst` is set, see
  [Streams](#streams)). `Time` is the full timestamp of the row, nanoseconds
  included; `Values` follows `Columns` and holds the driver's own Go values -
  `uint64`, `time.Time`, maps, `nil` - never a pre-rendered string. A
  `JSONString` column stays a string here.
- `QueryColumns` - the request's columns expression, parsed against the source.
- `SeverityColumn` - the column the severity is read from.
- `Failures` - for kinds that read several streams (Docker, Kubernetes): how
  many were tried, how many failed, the first error. Empty means complete.
- `Matched` - how many rows matched before the limit, when the adapter knows it.
- `StoppedAt` - the time ran out here: the rows before it were not searched. The
  explorer says so, and the next page goes on from it.

`Next` and `Warnings` are not for the adapter: the paging fills them, see
[Pages](#pages).

ClickHouse reads the rows in windows, from the newest: 5 minutes, then each
three times the one before, until it has `Limit` rows or the range ends
(`newestWindows`). The rows are the same as of one query over the range, but a
busy table is not read whole for the first page. The time limit is one for all
the windows. A window that runs out of time ends the read with `StoppedAt` when
there are rows already, and with an error when there are none.

Two layers read it:

- **`/ui/v1`** (`web/handlers/sources/explorer_rows.go`) builds the explorer
  form - `{time, severity, data}` per row and the `message` text. JSON in a
  `JSONString` column is parsed there, with numbers kept exact. The browser
  then applies the column transformers itself.
- **The API** calls `datasources.Project` (`project.go`): it takes the
  columns expression, resolves each column and its path (`labels.app`,
  `body.items.0.sku`), parses JSON the same way, applies the transformers from
  `datasources/transformers` and names the column by its alias.

The web layer reaches these types through `domain/sources` (`read.go`), not
`domain/datasources` directly.

### What a histogram returns

`FetchGraphData` returns a `datasources.Histogram` (`histogram.go`): the
non-empty intervals only, each `{Time, Group, Count}`, plus `Grouped`, `Total`
and `Failures`. The adapter does not choose the interval: `ReadInput.Step` is
set by the domain (`AutoStep`, about 150 intervals on Grafana's ladder of round
steps, or the API caller's own, checked by `ValidateStep`). An interval starts
at a whole multiple of the step from the Unix epoch, in UTC - SQL sources work
it out as `intDiv(milliseconds, step) * step`, stream sources count rows with
`HistogramCounter`. `Group` is the value as text through `GroupLabel`; an
empty value, a missing key and SQL `NULL` are all `nil`.

- **`/ui/v1`** (`explorerGraphView`) builds the explorer form:
  `{timestamps, data, total}`, with the series names `Rows` (not split) and
  `__none__` (no value).
- **The API** (`domain/query.Dense`) fills in the empty intervals and orders
  the series.

### What facets return

`FetchFacets` returns a `datasources.Facets` (`facets.go`): the rows that match
(`Total`) and, for each column in `ReadInput.FacetColumns`, its values with the
most rows. The domain chooses the columns - only the source's columns with
`facet` set, never the time column, never JSON, an array or a struct
(`Facetable`) - and the limit (`FacetValueLimit`, 100 by default, 10 000 at
most; over 1000 only for one column, or one key of a `Map`). Every column is counted under the whole filter.

- SQL sources run one `UNION ALL` query: a first branch for the total, then
  one `GROUP BY` branch per column that asks for `limit + 1` values, so the
  extra row says the column has more. The value is cast to text in SQL.
- A `Map` column (`FacetByKey`) is one branch for all its keys: the pairs are
  unfolded and grouped by key and value, and window functions over the groups
  cut the values of each key and the number of keys (`FacetKeyLimit`, 200). It
  gives a `FacetColumn` for each key, with `Key` set and `Other` of the rows
  that have the key; `Facets.MoreKeys` names a column with more keys. Rows go
  through `FacetCollector`, which both SQL adapters share.
- Stream sources count the rows they read with `FacetCounter`, before the
  limit of the page. `FetchDataAndGraph` fills `DataAndGraph.Facets` from the
  same pass when the source has facet columns, so the explorer needs no second
  read for Docker and Kubernetes.
- `FacetSearch` keeps the values with a text in them, case ignored, and
  `FacetKey` one key of a `Map` column. Under a search `Other` is the rows of
  the matches alone: the branch sums them with a window function before the cut.
  With `FacetSearchLike` the search is the FlyQL `ilike` on the value
  (`FacetSearchLike` in `facets.go`): the SQL adapters put it through their
  FlyQL generator, `FacetSearchMatcher` through the FlyQL matcher. Do not build
  a LIKE pattern by hand.
- `RowFacets` counts the facets of rows already read, for `ReadInput.RowFacets`
  on `/data`: string, integer and bool values, and `Map` columns of them; a
  column with other values is left out.
- With `ReadInput.FacetWindows` the domain (`sources/facets.go`
  `windowedFacets`) counts the range in parts, back from `FacetAnchor`, each
  part three times longer (`NextFacetWindow`), and merges them
  (`MergeFacets`). It stops at the range start, at a failed part (`Stopped`),
  or at `FacetsBudget`: a part after the first one runs under that deadline and
  is left out when it misses it. The whole count is one guardrail query.
- `AllFacetValues`, which `/ui/v1` sets, lifts the default limit for stream
  sources: they have every value in memory already. An SQL source ignores it.
- Every adapter ends a column with `FinishFacet`: values ordered by count, then
  by value, `nil` last; cut to the limit with `Truncated`; `Other` is the rows
  not shown.

A read of facets is the guardrail operation `facets`.

### Pages

Every read of logs is a page (`datasources/page.go`). An adapter needs nothing
extra for it: paging is built on `FetchData` and the `[From, To)` window. The
callers share one core, `readGroups`, so a page of the explorer and a page of
the API end at the same row:

- **The first page of the explorer** - `ReadFirstPage` for `/data` and
  `ReadFirstPageAndGraph` for `/data-and-graph`. The limit is the one of the
  query and the rows are not projected: the browser needs them whole.
- **The next pages of the explorer** - `/data/next`, which is **Load more**. It goes
  through `domain/query.ReadLogs` with `WholeRows`, and `ReadWholeRows` reads the
  page as the first one is read, up to `MaxReadBytes`.
- **A page of the API and of MCP** - `ReadPage`, through `ReadLogs`. It projects
  the rows and cuts the page to `MaxPageBytes`, for a gRPC message.

The token of the next page is `domain/query/page_token.go`, one for gRPC and
`/ui/v1`. It holds the time range, the position and a fingerprint of the
source, the query, the raw query, the columns, the context columns and the
saved view. A caller sends the query again with the token. `DecodePageToken`
refuses a token of another query (`ErrForeignPageToken`) before anything is
read, so a token gives no rights: they are checked on the query as usual.

- A page is newest first and never splits a timestamp: if the last row has time
  `t`, every row with time `t` is in this page.
- The next page is the same read with the window ending at `t`
  (`Position.Before`) - everything not yet returned is older than `t`. Nothing
  is kept on the server.
- When a full page comes back, the rows at `t` are read again as their own
  window, `[t, t+1ns)`. An adapter that reads the whole window anyway (Docker,
  Kubernetes) says so with `ReadsWholeWindow() bool`; it is then asked once for
  `PageSize + MaxPageSize` rows and the page is cut in memory.
- A page holds at most `MaxPageSize` (10 000) rows and about `MaxPageBytes`
  (3.5 MB, estimated after projection by `RowSize`). It is cut at the last whole
  timestamp that fits. A single timestamp bigger than that is cut and the rest
  of it skipped, with a `TIME_GROUP_TRUNCATED` warning; failed streams give
  `STREAMS_FAILED`.
- `Next == nil` is the only end. A short page with a `Next` is not the end.

`clickhouse` and `starrocks` are the closest pair to copy from: same shape, one
speaks HTTP and the other the MySQL protocol.

### Streams

`TailLogs` (`domain/query/tail.go`) follows a source in one of two ways:

- **Poll.** A kind that is not a `datasources.Follower` (ClickHouse,
  StarRocks) is read every `tail.poll_interval` through `sources.Tail.Poll`:
  `FetchData` over `[cursor, now]` with `ReadInput.OldestFirst` set. The
  adapter must then give the rows oldest first (`readOrder`) and read the
  range as one window (`datasources.ReadWindows`), not from the newest. The
  first read after each tick starts `tail.lookback` before the cursor, to find
  rows written late; `sentRows` (`tail_sent.go`) keeps a hash of each row sent
  in that time and skips it. It holds at most 1000 rows or 4 MiB, and all rows
  of the newest time. The resume token has only the cursor.
- **Follow.** A kind that implements `datasources.Follower` (Docker,
  Kubernetes) keeps its own connections open: `Follow(ctx, src, connData,
FollowInput, FollowSink)` sends rows per stream to `sink.Rows` and problems
  to `sink.Gap`, and returns when `ctx` ends. It lists its targets again on a
  timer, stops at `FollowInput.MaxTargets` with a `targets_limit` gap, and
  starts each stream from its cursor in `FollowInput.Cursors` (or `Start`).
  `datasources.Batch` groups the rows of a stream every 200 ms or 500 rows.

A cursor (`datasources.StreamCursor`) is a time and how many rows of that time
were sent. `CursorTracker` moves it, `CursorFilter` skips what it already
covers, so a source whose API rounds the start (Kubernetes `sinceTime` is in
seconds) gives no row twice. The resume token is the cursors, the start and
the saved view's version, with a fingerprint of the request.

One goroutine (`tailService.loop`) owns the gRPC send: rows, gaps,
heartbeats, the recheck of the token and the rights every `tail.recheck` (30 s by default)
(`auth.RecheckToken`, `ResolveForFetch`), the renewal of the stream lease
(`guardrails.StreamGrant.Renew`), `tail.max_duration` and the shutdown
(`TailService.Drain`, called by `grpcapi.Server.Shutdown`). The producers
write to a buffered channel through the `emitter`, which applies the bytes
budget and turns a full channel into a `slow_client` gap. The lease is
renewed in the recheck, so `tail.recheck` is at most `1m`, well under the
90 s of `guardrails.StreamLeaseTTL`.

The loop hands each event to a send goroutine and starts the next one only
when that send is done, so there is never more than one send. While a send
waits on a client that does not read, the loop still runs the recheck, the
lease renewal and the timers. A failed recheck returns from the handler at
once; gRPC then closes the stream and the waiting send returns with an error.
A normal end (`max_duration`, shutdown, the producer done) waits at most
`tailSlowWait` for the send before it returns.

The recheck resolves the rights with a new `rbac.WithRoleBook`, because the
role book of the stream's context was filled when the stream opened and would
keep a custom role as it was then. Before it sends a row or a heartbeat, the
loop runs a recheck that is due, so no row goes out more than `tail.recheck` after a
good check. A failed recheck ends the stream without
sending what is still in the channel. The `sources.Tail` keeps the ids and
etags of the source and the connection it was prepared from; a recheck that
finds others ends the stream with `ErrStreamEnded`, so the client opens it
again on the new target, with the rights checked for it. The poll limit takes at most
`tailMaxSeen` rows of the cursor's time, whatever the resume token says.

## Variation: read-only / no-DB feature

Endpoints like `/ui/v1/version` and `/ui/v1/config`:

1. Skip the store + migration steps.
2. There may be no domain service at all: the `version` handler reads `internal/version`, and the `config` handler is built from values of the running config.
3. Steps 3-5 (handler, wiring, router) are unchanged.

`/healthz` and `/readyz` are slightly different because they're cross-cutting infrastructure probes, not features - they live directly in `web/router.go` rather than getting their own domain package.

## Variation: middleware-only feature

Examples: the request id, the body limit, the access log.

1. No `domain/`, no `store/` (unless the middleware persists state).
2. Add the middleware under `internal/web/middleware/`.
3. Register it in `web/router.go` in the right order.

Pay attention to the existing middleware order (see [HTTP layer](/development/architecture/server/http-layer)). Where you put it matters: middleware registered with `engine.Use()` after route registration only applies to routes registered after the call.

## Variation: cross-domain dependency

Your feature's service needs something another package owns - a sibling domain's
service, the store, the secret resolver.

1. Don't import the provider's concrete types. Declare, in your own package, an
   interface with exactly the methods you call, and take it as a constructor
   parameter.
2. Wire the dependency in `app/deps_<feature>.go` - the composition root is the
   only place that touches concrete types from more than one area.

```go
// in your own package, not the provider's
type SourcesLookup interface {
    GetByID(ctx context.Context, id int64) (sources.Source, error)
}

func NewService(sources SourcesLookup) Service { ... }
```

This is the consumer-defined interface, and it is what keeps your package
independent of the provider's evolution: you declare what you need, no more, and
a method added on the other side cannot reach you. Every domain here does it -
[`domain/sources`](https://github.com/iamtelescope/telescope/blob/main/server/internal/domain/sources/service.go)
declares its own `Store` and `SecretResolver` rather than taking the store's
full interface.

## Variation: feature that adds a new auth provider

For a new sign-in method:

1. Add a package under `internal/auth/` with the handler routes, as `auth/github` (`GET /login/github`, `GET /login/github/callback`) and `auth/oidc` do.
2. Call `auth.ProviderSignIn` with an `auth.ProviderIdentity` - the IDP-specific code turns the IDP's answer into that identity; the shared path makes or finds the `store.User` row, syncs the groups, records the audit rows and issues the session.
3. New users get a row with the appropriate `provider` and `provider_user_id` (see [Auth and sessions](/development/architecture/server/auth-and-sessions)).
4. There is no account linking: a username that is taken gets a suffix. Linking an existing user to a second IDP is its own design question; talk it through before writing code.

## Spec or no spec?

For features with non-trivial design choices (an auth provider, a schema change that touches existing tables, anything cross-cutting), write the reasoning down where it will be read again: the commit message, the pull request, or a section in these docs. A decision that exists only in a chat log gets re-litigated.

For obviously-shaped features (a CRUD slice that follows the recipe above, a small utility helper), one-shot implementation is fine. The PR description carries the rationale.

When in doubt, spec. The cost of writing a 1500-token spec is small; the cost of a misshapen feature spreading through the codebase is large.

## Things that go wrong

A few patterns to flag and fix:

- **Service constructed in the handler.** Construction is composition root work. Handlers receive constructed services.
- **Cross-domain import of concrete types.** Pull the dep through an interface; wire in `app/`.
- **`pgxpool` reference in `web/`.** Use `common.Pinger`-style narrow interface, supply concrete from `app/`.
- **Migration without a `-- +goose Down`.** Down may be a no-op (`SELECT 1;`), but it must exist so partially-rolled-back environments can recover.
- **Storing user FK as an unconstrained `BIGINT`** when there's already a `users` table to point at. Add the FK constraint in the same migration that creates the column.
- **Handler returning HTML for a `/ui/v1/*` path.** These paths return the JSON envelope. The auth subsystem does this for unauthenticated requests; a handler does it for everything else.
- **A write outside `audit.InTx`, or through the store instead of the `tx`.** The record and the change must commit or roll back together.
- **Logging the password / session key / hash.** Auth-related fields are never in logs. Use slog field names like `user_id`, `username`, never `password` or `token`.
