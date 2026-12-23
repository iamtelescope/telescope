---
title: 'Data access'
description: 'One store interface, one Postgres driver, and where transactions and driver errors are allowed to live.'
---

Telescope's Go server is **store-agnostic at the call site** and **driver-specific only at the package boundary**. The domain services, the auth subsystem and `rbac` hold a `store.Store` interface, or a narrower interface of their own; the concrete impl is the Postgres store, opened unconditionally at boot.

One backend ships:

- **Postgres** - `pgx`/`pgxpool` + `scany`. Native Postgres types, structured `*pgconn.PgError`, server-managed pool.

`goose` runs the migrations. Outside `cmd/telescope/migrate.go`, no code reaches Telescope's own database through `database/sql` - the `Store` interface is the only surface to it.

## The store package layout

```
internal/store/
  store.go          # Store interface + driver-neutral errors
  users.go          # User struct (and the ProviderLocal constant)
  sessions.go       # Session struct
  sources.go        # ... one file per entity: connections, groups, roles,
                    #     role_bindings, guardrails, saved_views, api_tokens,
                    #     service_accounts, oauth, audit, lease, k8s, system
  listing.go        # Visibility and the page window that list methods take
  postgres/
    store.go        # Store + Open + OpenWith + Ping + Close + WithTx + CreateFirstUser
    users.go        # implementations of Store's user methods
    sessions.go     # implementations of Store's session methods
    ...             # one file per entity, as above
    listing.go      # SQL helpers for paged lists
    errors.go       # mapErr - translates pgx + pgconn errors to store sentinels
```

Code: [`server/internal/store/`](https://github.com/iamtelescope/telescope/blob/main/server/internal/store/).

**One file per entity at the top level** (`users.go`, `sessions.go`, ...) - these files hold the public data structs and any constants tied to them. The driver package has the SQL of each entity in a file of the same name. Every entity follows the pattern: a struct and a group of interface methods at the top level, the implementation underneath.

## The `Store` interface

One interface, in
[`store.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/store/store.go),
grouped by entity: users, sessions, groups, roles, role bindings, connections,
sources, guardrails, saved views, API tokens, service accounts, OAuth, the
audit log, login attempts, leases, Kubernetes metadata, system settings. It is
long and it grows with every feature, which is why it is not reproduced here.

Two properties are worth knowing without reading it:

- **It is flat.** No per-entity sub-interfaces; a call site reads
  `store.GetUserByID(ctx, id)`. Domains that only need a handful of methods
  declare their own narrow interface instead - see
  [Adding a feature](/development/architecture/server/adding-features).
- **Concurrency-sensitive operations get their own method**, rather than being
  assembled from two calls at the call site. `CreateFirstUser` and
  `CreateSavedViewWithinLimit` are the examples: each does its check and its
  write inside one transaction, under a Postgres advisory lock.

## Error mapping at the boundary

The driver translates its native errors into store-level sentinels:

| Sentinel                   | Trigger                                               |
| -------------------------- | ----------------------------------------------------- |
| `store.ErrNotFound`        | `pgx.ErrNoRows`                                       |
| `store.ErrUsernameTaken`   | `pgconn.PgError` code `23505` on `users_username_key` |
| `store.ErrFirstUserExists` | returned by `CreateFirstUser` after count-in-tx       |

The auth handler uses `errors.Is(err, store.ErrUsernameTaken)` - no driver imports at the call site.

If you add a constraint that should map to a typed error, update `store/postgres/errors.go` to detect it.

## Atomic primitives - first-user signup

The signup handler creates the first user (and ONLY the first user) atomically. Concurrent signup attempts must produce exactly one user; the rest must see "signup disabled".

The driver implements `Store.CreateFirstUser` with a Postgres serialization primitive: `BEGIN`, `pg_advisory_xact_lock(<fixed key>)`, `SELECT count(*) FROM users`, optional `INSERT`, `COMMIT`. The advisory lock serializes concurrent callers; the count-inside-lock closes the TOCTOU.

The handler sees a single `Store.CreateFirstUser(ctx, in CreateUserParams) (User, error)` call. The race-protection mechanism is invisible. The handler makes the call inside its own transaction (`audit.InTx`), so the lock is held until the admin binding and the audit records of the signup are committed with the user.

## Guardrails - counters in Postgres

Guardrails - the limits on queries to sources (`domain/guardrails`) - keep their settings in `guardrails` and their live state in two more tables. Every connection and every source has exactly one `guardrails` row: `CreateConnection` and `CreateSource` insert it in the same statement as the entity, with the defaults from `store.DefaultQueryTimeoutMS` and `store.DefaultSourceMaxConcurrentPerUser`. Anything else that inserts a source or a connection - the `testutil` fixtures do - must insert the row too, or reads from that entity fail. NULL means no limit, except `timeout_ms`, which is always set.

- `guardrail_leases` - one row per query in flight. Concurrency is the count of live rows (`expires_at > now()`); a lease expires after the query's timeout plus 30s, so a replica that dies mid-query frees its slots on its own.
- `guardrail_rate_state` - GCRA: one timestamp (`tat`) per rate key, moved by a single conditional `INSERT … ON CONFLICT DO UPDATE … WHERE … RETURNING`. No row back means the request is over its rate. A `tat` in the past is the same as no row, so the table needs no cleanup.

`Store.AcquireQuery` is one transaction: read both limit rows (a window over the stricter `max_time_range` is refused right there, before anything is locked or spent), `pg_advisory_xact_lock` on each configured concurrency key in a fixed order (connection all, connection user, source all, source user - one order everywhere, so no deadlocks), count the live leases, move the GCRA rows, insert the lease. The statements after the first read go out as one `pgx.Batch`. Any rejection rolls the whole transaction back, so a query refused on concurrency does not spend rate, and one refused on rate leaves no lease. Expired leases of the connection are swept on the way when the count sees them; there is no cleanup worker.

Both counter tables are `UNLOGGED` and have **no foreign keys**, on purpose. A crash or a failover empties them, which only resets the counters. A foreign key would make every lease insert take a key-share lock on the same `sources` row from hundreds of concurrent transactions - multixact churn on one row. Deleting a source or a connection deletes its counters in the same statement instead (`DeleteSourceBySlug`, `DeleteConnection`).

System guardrails - limits on calls to Telescope itself - have their own tables. `system_guardrails` and `system_settings` hold exactly one row each (`id BOOLEAN PRIMARY KEY CHECK (id)`), inserted by the migration; `system_guardrail_overrides` has one row per subject. `Store.AcquireSystemCall` is **one statement**, because it runs on every API call: a CTE reads the limit in effect (`coalesce(override, everyone)`, with `0` in an override meaning no limit) and the same conditional GCRA upsert moves the row in `system_rate_state`, keyed by operation (`api`, `mcp`) and subject. With no limit set it writes nothing. `system_rate_state` is `UNLOGGED` with no foreign key, like the other counters; `DeleteUser` and a change to an override delete the subject's rows.

`domain/settings` reads `system_settings` through a 5 second cache per process for `IsMCPAllowed`, the check MCP makes on every call; the process that changes a setting replaces its own cached value at once. The system limits are not cached.

**Overrides** live in `guardrail_overrides`: one row per subject (a user or a service account) and connection or source, with its own per-user values - `NULL` is as on the entity, `0` is no limit. They are config, not counters, so they have ordinary foreign keys with `ON DELETE CASCADE`. The first read of `AcquireQuery` joins them in (`effectiveGuardrailsSQL`): each per-user value of a layer is `NULLIF(coalesce(o.x, l.x), 0)`, so what comes back is the same `store.Guardrails` per layer as without an override, and nothing after it changes. An override replaces values on its own layer only - one on a source never lifts a limit of the connection. `bypass_shared` drops that layer's limits on everyone from the checks but not from the counting: the lease is inserted as usual, and the shared GCRA row is moved by `gcraCountOnlySQL`, which has no condition and stops at one full period ahead, so the subject's queries use up the room of everyone else without being refused and without locking them out for longer than a period. `GuardrailQuota` and the usage list read through the same join.

Measured (`TEST_LOAD=1`, `TestAcquireQuery_Load`): 300 acquires a second into one connection with all four limits set, 100 users - p50 1.2ms, p99 2.2ms.

## scany

The driver uses `github.com/georgysavva/scany/v2/pgxscan` for struct scanning:

```go
var u store.User
err := pgxscan.Get(ctx, q, &u, `SELECT ... FROM users WHERE id = $1`, id)
```

Joined queries destructure into embedded structs via aliased column names - see [`store/postgres/sessions.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/store/postgres/sessions.go).

## Transactions - `WithTx`

`Store.WithTx(ctx context.Context, fn func(tx Store) error) error` is the general transaction primitive. The driver rebinds the inner `Store` to a transaction-scoped value: a wrapper that swaps `*pgxpool.Pool` for `pgx.Tx` in the internal `querier`.

Callers see `Store` either way; transaction scope stays a parameter, not a context-stashed thing. A nested `WithTx` - on a `Store` that is already bound to a transaction - joins the outer transaction: returning from it commits nothing.

`Store.AfterCommit(fn)` runs `fn` once the **outermost** transaction has committed, and never if it rolls back; outside a transaction it runs `fn` at once. Use it for anything that must not happen for a change that may still be undone - the audit log's export line uses it. The hooks run in order, after `Commit` returns.

`audit.InTx` wraps `WithTx` with a deadline (`audit.MaxTxDuration`, 30 s) for transactions that write audit records: the audit log's settled listing relies on no such transaction outliving that bound.

`Store.KeepIf(ctx, fn)` runs `fn` inside a savepoint of the current transaction and keeps its writes only when `fn` returns `true`; on `false` or an error they are rolled back, `AfterCommit` hooks added inside included. An update uses it when it can tell a change from no change only after the write: it writes, reads the row back, and keeps the write only if the `etag` moved.

A change that needs a right of the caller over others - a grant, a revoke, a change of members - reads that right inside the transaction, after the locks and with a fresh `rbac.WithRoleBook`: `rolebinding.GrantAs` and `RevokeAs` take a `rolebinding.Authority` and do it for every kind of resource. A check made before the locks only saves work for a caller who is refused anyway; it decides nothing, because the caller can lose the role, or the role can gain a permission, while the transaction waits.

The locks have one order. `tx.LockServiceAccountGraph` comes before the lock of a group or a user row in every path that later adds a member to a group, sign-in included; the lock of a list of bindings (`role_bindings:<kind>:<id>`) comes before the rows of the roles it grants, and those before the graph lock. A path in another order can deadlock with these.

A whole list (`SetRoleBindings`, `SetGroupMembers`) is written in bulk: `GrantRoleBindings` and `RevokeRoleBindings` send one statement for all the rows, and `InsertAuditEvents` sends its statements in one `pgx.Batch`. A round trip per entry does not fit a list of 10000 into the 30 s of `audit.InTx`.

With `conditional.WithValidateOnly` in the context, `audit.InTx` runs `fn` and then always rolls back: every check runs and nothing is saved, so `AfterCommit` hooks never fire. Anything a service does after `InTx` that is not in the database - a cache, a notification - must be an `AfterCommit` hook or must check `conditional.ValidateOnly`.

## Etags

Each row a client can change has an `etag`: the SHA-256 of the row as JSON, without `updated_at` and the columns that change on their own (`etagColumn` in `store/postgres`). The store computes it in SQL with every read of the row, so every write, from any interface, changes it, and no migration or counter is needed. A service checks the `etag` the caller sent with `conditional.Check` against the row it read with a lock (`FOR UPDATE`) in the same transaction; a mismatch is `conditional.ErrEtagMismatch`, which the gRPC layer turns into `ABORTED` with reason `ETAG_MISMATCH`.

## Manager labels

A row a declarative tool can own has a `managed_by` column: the label of the tool, empty when none. The `managed` package holds the rule. A service checks it in the same transaction, after the lock and the `etag`: `managed.Next(ctx, stored, sent)` for an update (a request that names the label in its `update_mask` sets it and, when it is the stored one, is not checked; to clear a label is a change like any other and is checked; one that leaves it out keeps it and is checked; one without an `update_mask`, marked with `managed.WithImplied` by the gRPC interceptor, is checked even with the stored label, because a read object sent back carries it), `managed.Check(ctx, stored)` for a delete or another change. A refusal is `*managed.ElsewhereError`, which gRPC turns into `FAILED_PRECONDITION` with reason `MANAGED_ELSEWHERE`, `/ui/v1` into an envelope with `data.managed.manager` (`webresp.Internal`), and MCP into a sentence for the agent. The caller confirms with `managed.WithIgnore` on the context: from `ignore_manager` in gRPC, from the header `X-Telescope-Ignore-Manager` on `/ui/v1` (`webresp.IgnoreManager`), from the tool argument `ignore_manager` in MCP. A new service whose objects have the column follows the same steps, and its audit projection carries the label as `manager` (`managed.Audit`).

`CreateFirstUser` is implemented on top of `WithTx`. A service never opens a `pgx` transaction itself: it calls an intent-named primitive on `Store` (like `CreateFirstUser`), or it runs its steps in `WithTx` - through `audit.InTx` when the change is audited.

## Migrations

Tool: `goose` (v3). Files live at `server/migrations/postgres/<NNNNN>_<name>.sql`.

```
server/migrations/
  postgres/
    00001_initial_schema.sql
```

`00001_initial_schema.sql` is the schema of the first release. Every schema
change after it is a new migration with the next ordinal, and a released
migration is never edited, renumbered or squashed - goose state in deployed
databases depends on it.

### Dialect conventions

Migrations use native Postgres types and features throughout:

| Feature                                        | Convention                            |
| ---------------------------------------------- | ------------------------------------- |
| Auto id                                        | `BIGINT GENERATED ALWAYS AS IDENTITY` |
| JSON                                           | `JSONB` (queryable, indexable)        |
| Booleans                                       | `BOOLEAN`                             |
| Timestamps                                     | `TIMESTAMPTZ DEFAULT now()`           |
| Placeholders                                   | `$1, $2, ...`                         |
| Functional unique indexes (e.g. `lower(name)`) | supported - use where appropriate     |

FK constraints are enforced always - the one deliberate exception is the guardrail counters above; `ALTER TABLE ADD CONSTRAINT` / `ALTER COLUMN SET NOT NULL` backfills on pre-existing columns are fine in a later migration.

A migration that changes a table in use starts with `SET LOCAL lock_timeout = '10s'`: a change that waits for its lock blocks every query behind it, so it is better to fail and run again.

### Running migrations

`make migrate-up` from `server/` (or the project root, which forwards) opens a `*sql.DB` via `pgx/v5/stdlib` and runs `goose.UpContext` against `server/migrations/postgres/`. The runner is `cmd/telescope/migrate.go`. Override the directory with `--migrations-dir=<path>`.

Concurrent `migrate up` is safe (goose v3 takes an advisory session lock by default).

## Why these driver choices

**Postgres via pgx + scany.** `pgx` is the native Postgres driver: Postgres types, typed errors (`*pgconn.PgError`), its own pool, batches. `scany` scans rows into structs and does nothing else. The build stays `CGO_ENABLED=0` pure Go - pgx needs no cgo.

## Forbidden

- `database/sql` for Telescope's own database from any code outside `cmd/telescope/migrate.go`. The store interface is the only allowed surface to it. (The ClickHouse and StarRocks adapters use `database/sql` for the databases they read logs from.)
- Importing the driver package (`store/postgres`) from anywhere except `internal/app/`, `internal/testutil/` and `cmd/telescope/user.go`, which opens the store for the `telescope user` commands. Everyone else holds `store.Store`.
- `lib/pq`. pgx is the only Postgres driver in the binary.
- ORMs (gorm, ent, bun). Raw SQL only.
- Per-entity repositories (`UserRepository`, `SourceRepository`). The flat `Store` interface holds.
- Stuffing the store, a pool, or a tx into `context.Context`.
- Calling store methods from a transport (`web`, `grpcapi`, `mcpapi`). A transport goes through `domain`; it may name the row types and error values of `store` and nothing more. One handler does more: `whoami` in `web/handlers/users` reads the groups and the global permissions of the caller through a narrow `WhoamiStore` interface. The callers of the store are the domain services, `internal/auth`, `internal/rbac`, the background workers and the `user` and `secrets` commands.
