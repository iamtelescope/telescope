---
title: 'Config and lifecycle'
description: 'How the config file is read, what happens at boot and at shutdown, and where the serve and migrate lifecycles part.'
---

How the server reads its config, what happens at boot, what happens at shutdown, and where the boundary between the `serve` and `migrate` lifecycles lives.

## Config

YAML, loaded from a path supplied by either the `--config` flag or the
`TELESCOPE_CONFIG_FILE` env var. The keys are in
[Config file options](/setup/config); this page is about how the file is read.

### The schema

[`internal/config/config.schema.json`](https://github.com/iamtelescope/telescope/blob/main/server/internal/config/config.schema.json)
is a JSON Schema (draft 2020-12) of the file, written by hand and embedded in
the binary with `go:embed`. It is the description of the config: each key has
its type, its description, its default and its range there. `telescope config
schema` prints it.

`config.Load` checks every file against it before the server does anything
else. The steps of `Load`, in order:

1. `!env NAME` tags are replaced by the values of the variables.
2. A key that was removed gets an error that names what replaced it
   (`rejectRemovedKeys`).
3. The file is checked against the schema. The check collects all problems,
   not only the first one, and each names its key:
   `http.adress: unknown key; did you mean http.addr?`.
4. The file is decoded into `Config` with `KnownFields(true)`. If the decode
   fails, the problems of step 3 are the error.
5. Defaults are applied and `validate()` runs. It holds the rules a schema
   cannot say: a key that depends on another key, an address that must be
   different from another one, a URL that must parse. Its messages carry hints
   (`telescope secrets generate-key`), so they come before the problems of
   step 3.
6. If step 3 found problems and nothing before refused the file, they are the
   error.

A key with no value (`auth:` and nothing after it) is the same as no key, in
the schema check as in the decode.

The check is the server's own code in `schema.go`, not a general JSON Schema
library: the messages are for a person who reads the log of a server that did
not start. It knows the keywords the schema uses and refuses to load a schema
with any other one, so a keyword can not be in the file and stay unchecked.

### What keeps the schema true

Tests in `internal/config`, all part of `make test-server`:

- `TestSchema_HasTheKeysAndTypesOfTheConfig` - the schema and the `Config`
  struct name the same keys with the same types. A new field without a schema
  entry fails, and so does the reverse.
- `TestSchema_DefaultsAreWhatTheServerApplies` - each `default` in the schema
  is the value the server has after it loads a minimal file.
- `TestSchema_EveryKeyIsDescribed` - no key without a description.
- `TestSchema_TheServerAndAReferenceValidatorAgree` - the server's check and
  `google/jsonschema-go` give the same verdict on a set of files, so the file
  means the same thing to an editor as to the server.
- `TestHelmChart_HasEveryKeyOfTheConfigSchema` - each key of the schema is
  under `config.*` in `helm/values.schema.json`, or in the list of keys the
  chart sets from values of its own.
- `TestDocs_TheExampleConfigLoads` - the example in `setup/config.mdx` is a
  file the server starts with.

To add a key: the field in the struct, the entry in `config.schema.json`, the
row in `setup/config.mdx`, and the chart (`values.yaml`, `values.schema.json`,
`templates/configmap.yaml`). The tests name what is missing.

### Compatibility

From 1.0 the file is a public contract. Within one major version a key is only
added, always with a default that keeps the old behaviour; a key is not
renamed, not removed, and its type and meaning do not change. A removed key
(next major version) stays in `rejectRemovedKeys` with a message that says
what to write instead. The file has no version field: the binary carries its
schema, and an unknown key is an error.

### Secrets

The Postgres password is **never** in the YAML file. It comes from the env var `TELESCOPE_DB_PASSWORD`, read at boot by every command that opens the database: `serve` and `worker run` (in `openStore` of `internal/app`), `migrate` and `user`. It is always required; empty/unset → process exits non-zero before binding the port.

The Postgres DSN is assembled from the `database` block plus the password from
the environment -
[`Config.BuildDSN`](https://github.com/iamtelescope/telescope/blob/main/server/internal/config/config.go).
It is built through `net/url` rather than by formatting a string, so
`url.UserPassword` percent-escapes the password: `@`, `:`, `/` and unicode all
survive a password that contains them.

### Env vars (full list)

The variables the binary reads by name:

| Var                                                  | Read by                                                 | Purpose                                                                       |
| ---------------------------------------------------- | ------------------------------------------------------- | ----------------------------------------------------------------------------- |
| `TELESCOPE_CONFIG_FILE`                              | every command that loads the config, when no `--config` | Path to YAML config                                                           |
| `TELESCOPE_DB_PASSWORD`                              | every command that opens the database                   | Postgres password. Required                                                   |
| `TELESCOPE_OLD_ENCRYPTION_KEY`                       | `secrets rotate`                                        | The key that the stored secrets are moved away from                           |
| `TELESCOPE_DEV_REQUEST_DELAY`                        | `serve`                                                 | Development only: a duration to sleep before every request                    |
| `OTEL_*`                                             | every command that builds the `Runtime`                 | Tracing - see [Observability](/development/architecture/server/observability) |
| `KUBERNETES_SERVICE_HOST`, `KUBERNETES_SERVICE_PORT` | the Kubernetes in-cluster mode                          | Set by Kubernetes in a pod; they tell the server it runs in a cluster         |

Any other variable is read only because the config file names it with `!env`. The encryption key is the usual one: `encryption.local.key: !env TELESCOPE_ENCRYPTION_KEY`.

A command fails fast when a variable it needs is missing.

## Two lifecycles

```
cmd/telescope/
  main.go         # cobra root
  serve.go        # `telescope serve`
  worker.go       # `telescope worker {run,list}`
  migrate.go      # `telescope migrate {up,down,status}`
  user.go         # `telescope user {create,set-password,grant-admin,deactivate}`
  serviceaccount.go # `telescope service-account token`
  secrets.go      # `telescope secrets {generate-key,rotate}`
  auth.go         # `telescope auth rebind-issuer`
  config.go       # `telescope config schema`
  version.go      # `telescope version`
```

`serve` and `migrate` are the two that matter for an installation, and they share nothing at run time. `worker run` is the `serve` lifecycle cut short - see [Background workers](/development/architecture/server/background-workers).

### `serve`

The long-running process. Composition root: `internal/app/` (`runtime.go`, `app.go`). Sequence:

1. Install a JSON logger at `info`, so the config errors have somewhere to go.
2. Load config via `config.Load(configPath)`, then build the logger the config asks for (`log.level`, `log.format`).
3. Set up `signal.NotifyContext(ctx, SIGINT, SIGTERM)` - `ctx` cancels on first signal.
4. `app.NewApplication(ctx, cfg, logger)`:
   - `app.NewRuntime` first: set up tracing, build the cipher from the `encryption` block and check it, then open the store. `openStore` reads `TELESCOPE_DB_PASSWORD` (fail if empty) and calls `store/postgres.OpenWith`, which dials `pgxpool` and pings, bounded by `context.WithTimeout(ctx, 10*time.Second)` so an unreachable DB exits within ~10s. The `Runtime` also holds the secret resolver and the worker registry.
   - Make sure the groups that the auth providers name exist, and bind the OIDC issuers (`prepareAuthProviders`).
   - Build the UI handler, the auth handler, the domain services and one handler per area, then the gin engine (`web.NewRouter`).
   - Build `*http.Server` with `ReadHeaderTimeout: 5s`, `ReadTimeout: 30s`, `WriteTimeout: 60s`, `IdleTimeout: 120s`, `MaxHeaderBytes: 1 MiB`.
   - Build the gRPC server (none when `grpc.addr` is empty) and bind the ops listener (none when `ops.addr` is empty).
   - Any error after the `Runtime` exists closes it before the return.
5. `defer application.Close()` - always closes the store and flushes tracing, even if `Run` was never reached or `Shutdown` failed.
6. `application.Run()` in a goroutine; writes to `runErr` channel. `Run` starts the in-process background workers, the gRPC server and the ops server, each in a goroutine, then serves HTTP. `defer close(runDone)` inside `Run` so `Shutdown` can wait.
7. Block on `select { case <-runErr: ...; case <-ctx.Done(): "shutdown signal received, draining" }`.
8. On signal: `stop()` the signal context, arm `forceExitOnSecondSignal` (operator escape hatch - second SIGINT/SIGTERM force-exits with `os.Exit(1)`), then `application.Drain()` and wait `http.shutdown_delay`, then `application.Shutdown(shutdownCtx)` with a 30s timeout.
9. `Shutdown` stops the HTTP server and the gRPC server in parallel, then the ops server, then cancels the background workers and waits for them, **then waits on `<-runDone`** so the listener has actually exited before the caller proceeds. The pool stays open while handlers drain.
10. After `Shutdown` returns, the deferred `Close()` releases the store.

This three-phase teardown (`Run` / `Shutdown` / `Close`) exists so the store isn't yanked out from under in-flight requests when `Shutdown` returns on timeout, and so it's always released even on the startup-error path where `Shutdown` is never reached.

Code: [`server/internal/app/app.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/app/app.go), [`server/cmd/telescope/serve.go`](https://github.com/iamtelescope/telescope/blob/main/server/cmd/telescope/serve.go).

### `migrate`

A separate, short-lived lifecycle. Subcommands: `up`, `down`, `status`. Each:

1. Loads config (same path as serve).
2. Reads `TELESCOPE_DB_PASSWORD`, opens `sql.Open("pgx", cfg.BuildDSN(password))`, sets goose dialect to `postgres`.
3. `db.PingContext(cmd.Context())` - fails fast if the DB unreachable.
4. `goose.UpContext(cmd.Context(), db, migrationsDir)` (or DownContext / StatusContext).
5. `defer db.Close()`.

`database/sql` is the only API goose accepts, which is why this is the **only** place that reaches Telescope's own database through `database/sql`. It uses `pgx` as a `database/sql` driver via the `pgx/v5/stdlib` adapter.

`migrate` installs no signal handler: `cmd.Context()` is the root context of the command. SIGINT or SIGTERM ends the process at once, the connection closes, and Postgres rolls back the transaction of the migration that was running.

The migrations directory is resolved via `os.Executable()/../migrations/postgres` (works with the `make build-server` layout where the binary is in `server/bin/`), with a CWD-relative `./migrations/postgres` fallback (and a warning log that says to pass `--migrations-dir`).

Why `migrate` is its own composition root: migrations are short-lived, single-purpose, and don't share runtime state (the store, the cipher, the services) with the serve lifecycle. Coupling them through `internal/app/` would force a dummy initialization for the unused parts. See [Layers and import rules](/development/architecture/server/layering#two-lifecycles-one-tree).

Code: [`server/cmd/telescope/migrate.go`](https://github.com/iamtelescope/telescope/blob/main/server/cmd/telescope/migrate.go).

## Boot ordering - the contract

If you change anything in `app.NewRuntime` or `app.NewApplication`, preserve these invariants:

1. **Env-var checks before the database.** `openStore` reads `TELESCOPE_DB_PASSWORD` and fails before it dials. Operators get a clear "missing X" instead of a confusing connect timeout.
2. **Bounded init timeouts.** Pool init + ping run inside `context.WithTimeout(ctx, 10*time.Second)`. Without this, pgx defaults govern and the "fail-fast" promise breaks.
3. **The `Runtime` is closed on every error path.** `OpenWith` closes its own pool when the ping fails. After `NewRuntime` returns, every error return of `NewApplication` calls `rt.Close()`; on success the caller defers `Close`. Don't add a path that leaks.
4. **HTTP server timeouts set explicitly.** `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout` are all set. Without `WriteTimeout` you have a slow-loris on the response body; without `IdleTimeout` keep-alive connections accumulate.
5. **Composition order: tracing → cipher → store → auth providers → handlers and services → router → `http.Server` → gRPC server → ops listener.** Each step depends on an earlier one. If you reorder, justify it.
6. **Ports are bound or checked before `Run`.** The ops listener is bound in `NewApplication`, so a busy port fails the start.

## Shutdown ordering - the contract

1. **Cancel the signal context first** (`stop()`) so a second signal doesn't propagate to the same handler.
2. **Arm force-exit** before any blocking work, so an impatient operator can break out.
3. **Drain** - `application.Drain()` makes `/readyz` answer 503 (`common.Readiness`, which the router pings instead of the store) and sets gRPC health to `NOT_SERVING`. Nothing else changes: every request is still served. Then the process waits `http.shutdown_delay` (0 by default), the time a load balancer or kube-proxy needs to see the failing probe and stop sending traffic. Without it, the listener closes while the pod is still in the endpoints and new connections are refused.
4. **HTTP and gRPC shutdown with one deadline** - `http.Server.Shutdown(ctx)` stops accepting new connections and waits for in-flight requests to drain; the gRPC server does the same in parallel. The ops server stops after them.
5. **Background workers stop** - their context is cancelled, and `Shutdown` waits for them until the deadline, so a worker releases its leases.
6. **Wait for `<-runDone`** so the listener goroutine has actually returned before the caller proceeds (the store is still open at this point).
7. **Store close** happens via the deferred `application.Close()` - runs after `Shutdown` returns, regardless of whether it succeeded or timed out.

If `Shutdown` returns `context.DeadlineExceeded`, the runDone wait still completes (the listener was already closed), and the store still gets closed via `defer`. The exit code is non-zero in that case so a supervisor can flag the dirty shutdown.

## Logger

Built from `log.level` and `log.format` by `observability.NewLogger` in `serve`, `worker` and `migrate` once the config is loaded, and installed with `slog.SetDefault`; before that a JSON logger at `info` stands in. It is passed to `app.NewApplication` and down to the middlewares and handlers that take one; code that has none may write through `slog.Default()` and lands in the same stream. A record written with a request's context carries its `request_id` (and `trace_id` when traced) without being told - see [Observability](/development/architecture/server/observability).

## Operator gotchas

- **HTTPS without `public_base_url`** sends the session and CSRF cookies without `Secure`: the `Secure` flag follows the scheme of `http.public_base_url`, and the server cannot tell a reverse proxy terminating TLS from a plaintext deployment. Behind an HTTPS proxy, always set `public_base_url`. The removed key `http.cookie_secure` is a startup error that says so.
- **Sliding expiry** is not implemented. Sessions die at exactly `created_at + 14 days`, regardless of activity.
- **Concurrent `migrate up`** is safe (goose v3 takes a Postgres advisory session lock by default). Two pods racing on rollout serialize.
- **A second SIGTERM force-exits.** If your supervisor sends `kill -TERM` twice in quick succession, in-flight requests drop. The graceful-drain budget is `http.shutdown_delay` plus 30s; supervisors should respect it (in Kubernetes, `terminationGracePeriodSeconds`).
