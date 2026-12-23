---
title: 'Layers and import rules'
description: 'The strict-layered shape every other decision follows from, and the import rules that keep it.'
---

The Go server is a strict-layered application. The rules here are load-bearing for every other doc - every other choice (store package shape, web router structure, composition root, auth subsystem placement) follows from them.

## The model

```
web ──────┐             ┌── store
grpcapi ──┼──► domain ──┤
mcpapi ───┘             └── domain/datasources
```

| Layer                | Purpose                                               | What lives here                                                                  |
| -------------------- | ----------------------------------------------------- | -------------------------------------------------------------------------------- |
| `web`                | HTTP transport                                        | Gin engine, middleware, handlers, embedded UI                                    |
| `grpcapi`            | gRPC transport (the public API)                       | Server, interceptors, one service implementation per proto service               |
| `mcpapi`             | MCP transport (`/mcp`, for AI agents)                 | The checks in front of the protocol handler, the protocol server, the tools      |
| `domain`             | Business logic                                        | One package per feature; exposes `Service` interfaces                            |
| `store`              | Postgres data access                                  | One package, one file per entity                                                 |
| `domain/datasources` | External data sources (Telescope's signature concept) | ClickHouse / Docker / K8s / StarRocks adapters behind one `DataSource` interface |

Dependencies flow inward only: `web`, `grpcapi` and `mcpapi` call `domain`, `domain` calls `store` and the datasource adapters. Lower layers know nothing about higher ones.

The adapters live in `internal/domain/datasources/<kind>`. Each kind registers
itself with `datasources.Register` in its `init()`, and `internal/app` imports
the packages for that side effect (`deps_services.go`).

The auth subsystem (`internal/auth/`) sits as a peer of `web` and `domain`. It owns the sign-in pages, the session and CSRF middleware and the token checks. It writes through `store` and records its events with `domain/audit` and `domain/rolebinding`; `web` and `app` import it. Domains read the current user via `common.UserInfo` and do not import `auth/`, with one exception: `domain/users` uses its invite-code helpers (`auth.NewInviteCode`, `auth.HashInviteCode`). See [Auth and sessions](/development/architecture/server/auth-and-sessions).

`internal/rbac` computes permissions. It reads through `store`, takes the caller as a `domain/model.Principal`, and is imported by the domain services, by `auth` and by the transports (for permission names and role data).

## The domain does not know the wire format

A domain service takes and returns Go structs, never `json.RawMessage` from a
request. Decoding the request - JSON for `/ui/v1`, protobuf for the gRPC API,
tool arguments for MCP - is the transport's job, and so is every allowance that exists only
for one client: the wizard's comma-separated column list, a secret key that has
no business inside `data`, the shape of the `secrets` object. Three transports
call the same services, and none has to speak the format of another to do it.

What the domain does serialize is its own storage. Kind-specific configuration
is the clearest case: `connections.Data` and `sources.Data` are sealed
interfaces with one struct per kind (`ClickhouseData`, `DockerData`, ...), and
their JSON tags describe the `jsonb` column. `/ui/v1` decodes straight into
those structs because its wire shape is the same; a transport with another
wire shape has its own type and a converter, and the stored form stays where it
is. `NewData(kind)` gives a transport the empty struct to decode into.

The stored form is always rebuilt from the struct, never copied from the
request. For a connection that is a security property, not tidiness: the
readable half of the record is open to every `connection_read` holder and no
encryption covers it. A copy of the caller's JSON would have to refuse secret
keys by name, and a list of names knows only the spellings in it - Go's decoder
matches field names case-insensitively, so `Password` would pass the list, be
stored in the clear, and be read back as the password. Keeping only the fields
a kind declares closes the whole class, because none of those structs has a
secret field.

Every stored row is read through the struct. A source column's `values` can be
stored as comma-separated text or as a list; the domain's decoder accepts both,
and the query path, which reads the same columns, does too.

## What a transport may allow

Some permissions must not reach every caller who holds them. A transport says
which of them it lets apply, as an argument of the domain call, and the zero
value is "no". There is one: `connections.Retarget`, taken by
`connections.Service.Update` and `services.Service.TestExistingConnection`. The
`/ui/v1` handlers and `grpcapi` pass `RetargetIfPermitted`, so the caller's
`retarget` permission decides; a transport that must never let it apply passes
`RetargetNever`, the zero value. It is an argument rather than a field of
`model.Principal` or of the context so that a new caller cannot get it by
copying a principal, and the compiler shows every call site that has to decide.

## The MCP layer

`internal/mcpapi` is the third transport. It serves `/mcp` on the main HTTP
port with the official `modelcontextprotocol/go-sdk`, Streamable HTTP without
sessions, JSON answers only.

- **Its own checks, then the library.** `Handler.ServeHTTP` runs, in order:
  enabled (`404`), POST only (`405`), `Origin` in `mcp.allowed_origins`
  (`403`), `MCP-Protocol-Version` is `2026-07-28` (`400` with the JSON-RPC
  error the specification names), token (`401`), `settings.IsMCPAllowed`
  (`403`), `guardrails.AcquireSystem` for the MCP counter (`429`). Only then
  the request goes to the library. The library reads the body, with a limit of
  1 MiB.
- **One revision.** The library also speaks older revisions. The header check
  refuses them before the library sees the request, and the server is built
  with `SupportedProtocolVersions` of one entry.
- **No `store`, no `auth`.** `mcpapi.Options` takes two functions,
  `AuthenticateKey` and `AuthenticateOAuth`, wired in `app/deps_mcp.go` to
  `auth.AuthenticateAPIToken` and `auth.AuthenticateOAuthToken`. The wiring
  turns `auth.ErrInvalidToken` into `mcpapi.ErrInvalidToken`: that one is a
  `401`, any other error is a `500`, so a database that is away does not make
  a client throw its token away. `AuthenticateOAuth` is nil when OAuth is off.
- **The route is public for the router.** The handler implements
  `web.PublicRoutes`, so it is registered before `auth.RequireAuth`, and
  `/mcp` is in the CSRF skip list. The session middleware still runs in front
  of it, and the handler ignores what it found: it starts from
  `common.WithUserInfo(ctx, nil)` and takes the caller only from the token.
- **The caller reaches a tool through the context.** The library gives a
  method handler a context that carries the values of the HTTP request, so
  `common.UserInfoFromContext` and `audit.MetaFrom` work inside a tool as they
  do in a gRPC method. The handler sets `audit.Meta.Via` to `mcp`.
- **The library's localhost check is off.** It refuses a request that arrives
  on a loopback address with another `Host`, which is every request behind a
  reverse proxy on the same machine. A browser is stopped by the `Origin`
  check and by the token instead.
- **Answers are never cached.** `Cache-Control: no-store` on every answer; the
  library sets its own value, and a small writer replaces it.

### Adding an MCP tool

A tool is one `mcpapi.NewTool` value. The tools live in
`internal/mcpapi/tools`, one file for each area (`sources.go`,
`connections.go`, …); `tools.All` collects them and `app` passes the list to
`mcpapi.Options.Tools`.

MCP and gRPC are two transports and share no code. A tool is written for MCP:
its own input struct, a call of a domain service, its own answer. It does not
import the proto contract and does not call `grpcapi`. A test in the `tools`
package holds a table with every method of the gRPC contract and, for each, the
name of its tool or the reason it has none; a new RPC fails that test until it
is in the table.

```go
mcpapi.NewTool(mcpapi.ToolSpec{
    Name:        "list_sources",
    Title:       "List sources",
    Description: "…",
    ReadOnly:    true,
    Visible:     holds(rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse),
    Errors:      []mcpapi.ErrorRule{{Match: mcpapi.Is(sources.ErrNotFound), Message: "…"}},
}, func(ctx context.Context, caller model.Principal, in listSourcesInput) (string, error) { … })
```

- **The input is a struct.** The library makes the JSON schema from it (`json`
  and `jsonschema` tags) and refuses arguments that do not fit, unknown fields
  included, before the function runs.
- **The function calls a domain service** with the `caller`, as a gRPC method
  does. The permission check is in the domain. The function returns text.
- **`Visible` is required.** `tools/list` shows a tool only when `Visible`
  says yes for the caller: the rule is "the token can use it on at least one
  object". A call of a hidden tool answers exactly as a call of a tool that
  does not exist. A tool without `Visible`, and a name used twice, are a panic
  at startup.
- **`holds(kind, permissions…)`** is the usual `Visible`. Before the list and
  before each call, `tools.Prepare` asks the domain once for the reach of the
  caller (`users.Service.Reach`): the permissions it has on the server and on
  at least one object of each kind, with the scope of the token applied.
- **The answer is JSON text**, in a form made for a model: a list is
  `{"items": […], "total": N, "next_offset": M}` with `limit` and `offset` as
  arguments, and a list carries less than the matching `get_` tool. An answer
  over 128 KiB is refused whole, with a message that says to ask for less.
- **No secret goes in or out.** An input struct has no secret field, and a test
  checks every schema for one. An answer names the secrets that are stored and
  never holds a value.
- **Marks.** `ReadOnly`, `Destructive` and `Idempotent` become the annotations
  of the tool. A read-only tool is never marked destructive. Every tool is
  marked as closed-world.
- **Errors become text for the model.** In order: `mcpapi.Refuse(…)` (the
  tool's own message), a guardrail `QuotaError` or `TimeoutError` (their own
  text), the deadline of the call, the `Errors` rules of the tool. Anything
  else is logged and answered with one fixed sentence, so no internal detail
  reaches the model. All of these are a result with `isError`, not a protocol
  error.
- **Each call has a deadline** of 50 seconds, under the HTTP write timeout of 60. A client that goes away cancels the call. A panic is recovered: the stack
  goes to the log, the client gets `internal error`.
- **One log line and three metrics per call**: tool, outcome, duration, size
  of the answer, user and token. Never the arguments and never the result.
  `telescope_mcp_tool_calls_total`, `telescope_mcp_tool_duration_seconds`,
  `telescope_mcp_tool_response_bytes`. A name that is not a tool of the caller
  is counted under the tool label `unknown`.

## The gRPC layer

`internal/grpcapi` is the transport of the public API. It has its own page:
[API](/development/architecture/api).

## Import rules (the contract)

Code review enforces these rules; no linter checks them. "Types only" means the result and error types, the error values and the constants of a package, and helpers that only compute: the importer calls nothing in it that does work.

| From → To                                                                                 | Allowed?                  | Notes                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| ----------------------------------------------------------------------------------------- | ------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `web` → `domain`                                                                          | ✓                         | The whole point.                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `web` → `auth`                                                                            | ✓                         | The router mounts the auth middleware and handlers; `web/handlers/oauth` uses the throttle.                                                                                                                                                                                                                                                                                                                                                                                   |
| `web` → `store`                                                                           | types only, one exception | Handlers name row types, kinds and error values (`store.ErrNotFound`, `store.UserKindUser`, `store.AuditEvent`). They hold no `store.Store` and call no store method. The exception is `web/handlers/users`: for `whoami` it declares a `WhoamiStore` interface, which `app/` fills with the store, reads the groups of the caller through it and passes it to `rbac.GlobalPermissionsFor`. For `/readyz`, `web` takes a `common.Pinger`.                                     |
| `web` → `domain/datasources`                                                              | types only                | Result types (`TestConnectionResult`, `FieldErrors`, `SchemaColumn`), and `incluster.Available()` for the app config. Every read goes through `domain`.                                                                                                                                                                                                                                                                                                                       |
| `web` → `pgx` / `pgxpool`                                                                 | ✗                         | Concrete infra never enters web.                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `web` → `common` / `response` / `rbac` / `config` / `observability` / `version`           | ✓                         | Shared packages. `rbac` for permission names and role data; the permission checks are in the domain.                                                                                                                                                                                                                                                                                                                                                                          |
| `grpcapi` → `domain` / `common` / `crypto` / `rbac`                                       | ✓                         | The same services the HTTP handlers call; `crypto.Secret` carries write-only values into the domain.                                                                                                                                                                                                                                                                                                                                                                          |
| `grpcapi` → `store`                                                                       | types only                | `store.AuditEvent` and the user kind constants. The server holds no store.                                                                                                                                                                                                                                                                                                                                                                                                    |
| `grpcapi` → `domain/datasources`                                                          | types only                | Diagnostics, warnings, and the helpers `HasErrors` and `ValidKeys`.                                                                                                                                                                                                                                                                                                                                                                                                           |
| `grpcapi` → `web` / `auth`                                                                | ✗                         | The token check arrives as a function; see [API](/development/architecture/api).                                                                                                                                                                                                                                                                                                                                                                                              |
| `mcpapi` → `domain` / `common` / `rbac`                                                   | ✓                         | The same services again.                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `mcpapi` → `domain/datasources`                                                           | types only                | Diagnostics, warnings, `FieldErrors`, and the helpers `HasErrors` and `ContextColumnsOf`.                                                                                                                                                                                                                                                                                                                                                                                     |
| `mcpapi` → `store` / `web` / `auth`                                                       | ✗                         | The two token checks arrive as functions; see [The MCP layer](#the-mcp-layer). It registers its own route on a `gin.IRouter`, which is not an import of `web`.                                                                                                                                                                                                                                                                                                                |
| `domain` → `store`                                                                        | ✓                         | Read/write entities.                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `domain` → `domain/datasources`                                                           | ✓                         | Run external queries.                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `domain` → `rbac`                                                                         | ✓                         | Every permission check.                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `domain` → sibling `domain` package                                                       | ✓, with a rule            | A sibling **service** is taken as its exported `Service` interface, or as a narrower interface the consumer declares, supplied through the constructor and wired by `app/`. The sibling's exported value types may be used - `services` passes a `connections.Data` and `connections.SecretInput` to the secret resolver. The shared packages `audit`, `conditional`, `managed`, `model`, `listing`, `patch`, `filtering`, `rolebinding` and `txguard` are imported directly. |
| `domain` → `web` / `grpcapi` / `mcpapi`                                                   | ✗                         | The arrow points the other way.                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `domain` → `auth`                                                                         | ✗, one exception          | Read the current user from `common.UserInfoFromContext(ctx)`. `domain/users` imports `auth` for the invite-code helpers (`NewInviteCode`, `HashInviteCode`).                                                                                                                                                                                                                                                                                                                  |
| `auth` → `store` / `rbac` / `common` / `response` / `domain/audit` / `domain/rolebinding` | ✓                         | Sign-in writes users, sessions, group membership and their audit records.                                                                                                                                                                                                                                                                                                                                                                                                     |
| `rbac` → `store` / `common` / `domain/model`                                              | ✓                         | `rbac` reads bindings and roles and takes the caller as a `model.Principal`. From `domain/audit` it uses one constant.                                                                                                                                                                                                                                                                                                                                                        |
| `store` → `internal/`                                                                     | `domain/model` only       | `store.User.Model()` converts a row to a `model.User`. Apart from that `store` imports stdlib + `pgx` + `scany`.                                                                                                                                                                                                                                                                                                                                                              |
| `domain/datasources` → domain services, transports                                        | ✗                         | May import the SDKs of the data sources it talks to. The Kubernetes adapter also imports `store` (the metadata tables) and `background` (leases). `app/` imports the adapter packages for their `init()` registration.                                                                                                                                                                                                                                                        |
| `app/` → anything                                                                         | ✓                         | The composition root is the exception. It wires concrete types from every layer.                                                                                                                                                                                                                                                                                                                                                                                              |
| Anything → `app/`                                                                         | ✗                         | Only `cmd/telescope/` imports it.                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `cmd/telescope/` → any layer                                                              | ✓                         | Entry point. Each subcommand composes what it needs - `worker run` stops at `Runtime`, without the HTTP server; `user` opens the store itself (`store/postgres`) and calls `domain/users`.                                                                                                                                                                                                                                                                                    |
| `common` → `internal/`                                                                    | ✗                         | `common` imports no other package of the server.                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `observability`, `response`, `crypto`, `config`, `version` → `web` / `domain` / `store`   | ✗                         | Utility packages do not depend on application layers.                                                                                                                                                                                                                                                                                                                                                                                                                         |

## The composition root

`internal/app/` is the only place that:

- Opens the store and its `*pgxpool.Pool` (`store/postgres`)
- Builds the cipher and the secret resolver
- Constructs the domain services and hands each one its dependencies
- Builds the handlers of every transport, the gin engine via `web.NewRouter(...)` and the gRPC server
- Wraps the engine in `*http.Server`

It does this in two steps. `NewRuntime` (`runtime.go`) builds what every process needs: tracing, cipher, store, secret resolver, worker registry. `NewApplication` (`app.go`) continues from it with the services and the servers. `telescope worker run` stops at the `Runtime`.

Code: [`server/internal/app/app.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/app/app.go).

The composition root has the only allowed _upward_ import in the codebase. That is intentional: the concrete dependencies of every layer are visible in one package, and you can read the wiring of the application from top to bottom without grep.

The wiring of an area lives in a `deps_<area>.go` file in the same package - same wiring style, shorter files. There is no DI framework.

## Crossing infrastructure boundaries safely

The `web` layer can't import `pgxpool`. But `/readyz` legitimately needs to ping the database. The pattern: define the _minimal_ interface in `internal/common/`, accept it in `web`, supply the implementation from `app/`.

```go
// internal/common/pinger.go - the whole file
type Pinger interface {
    Ping(ctx context.Context) error
}
```

`web.NewRouter` takes a `common.Pinger`; `internal/app` hands it a
`common.Readiness` that wraps the store, and the store pings its pool.

Web stays free of pgx; app supplies the concrete dependency; the interface lives in `common/` so neither layer owns it. Use this same pattern any time `web` (or any other layer) needs a sliver of behavior from infrastructure it shouldn't depend on directly.

## Two lifecycles, one tree

`internal/app/` is the composition root for the long-running processes: `serve` and `worker run`. The `migrate` subcommand is a separate, short-lived process that opens its own `*sql.DB` (via `pgx/v5/stdlib`). It does not import `internal/app/` and does not share the pgxpool of `serve`.

The serve path reaches Telescope's own database through `pgxpool` and does **not** use `database/sql` for it. For that database, `database/sql` is in exactly one place: `migrate` (goose accepts nothing else). The ClickHouse and StarRocks adapters use `database/sql` for the databases they read logs from, which is a different thing.

Both lifecycles read the same `internal/config` types, so YAML and env-var conventions are uniform.

See [Config and lifecycle](/development/architecture/server/config-and-lifecycle) for what each lifecycle does at boot and shutdown.

## Conventions that are not up for grabs

Several of these choices are the opposite of what other layered Go codebases do,
so a newcomer arrives with the wrong reflex. They are decisions, not preferences.

| Choice                  | Telescope                                                                                        |
| ----------------------- | ------------------------------------------------------------------------------------------------ |
| Data-layer name         | `store` - never `metastore`, `db`, `repo` or `dal`                                               |
| SQL stack               | `pgx` + `scany`, Postgres-native; no `sqlx`, no `lib/pq`                                         |
| Transaction propagation | the `tx store.Store` that `Store.WithTx` hands to its function, never injected through `context` |
| Service interface       | an unprefixed `Service` per package, not `<Feature>ServiceInterface`                             |
| Converters              | a `convert.go` per domain, not one central `converter/` package                                  |
| Composition wiring      | `app.go` plus a `deps_*.go` per area, not one large file                                         |
| Transport               | One binary, two ports: HTTP for the UI and MCP, gRPC for the public API                          |
| Data-source adapters    | under `domain/datasources/`, behind one interface and a registry                                 |

The `store` name and the explicit transactions are the two worth
guarding hardest: both have a gravitational pull toward the more common pattern,
and both would take the rest of the layering with them.
