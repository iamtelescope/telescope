---
title: 'Observability'
description: 'The server log, Prometheus metrics and OpenTelemetry tracing, all wired to cost nothing when unused.'
---

Three surfaces: the server log, Prometheus metrics at `/metrics` on the ops address and OpenTelemetry tracing (off by default). Metrics and tracing are wired so they cost nothing when unused - turn them on per environment via env var or scrape config.

## Logging

One `*slog.Logger`, built by `observability.NewLogger` from `log.level` and `log.format` (`json` or `text`) and installed with `slog.SetDefault` by `serve`, `worker` and `migrate` as soon as the config is loaded. Before that, and in the `user` and `secrets` commands, a JSON logger at `info` stands in. Code that has no logger handed to it may write through `slog.Default()`; it lands in the same stream.

The handler `NewLogger` wraps adds two things from the context of every record written with one (`LogAttrs(ctx, …)`, `InfoContext`, …):

- `request_id` - put there by `middleware.RequestID` (HTTP, from `X-Request-ID` or new) and by the gRPC meta interceptor (from `x-request-id` or new), with `common.WithRequestID`; read with `common.RequestIDFrom`. Both return it in the response header, and the audit log stores the same id. Do not add `request_id` to a record by hand.
- `trace_id` and `span_id` - only when the span is sampled. With no exporter the SDK still mints trace ids under `NeverSample`; logging them would point at traces that do not exist.

So a line written deep in a domain service is tied to its request as long as it is written with the request's `ctx`. Durations go in as `observability.DurationMS`: `duration_ms`, a float, never `slog.Duration` (nanoseconds in JSON).

## Metrics - `/metrics` on the ops address

`/metrics` is served by a second HTTP server of its own, `observability.OpsServer`, on `ops.addr` - never on the main port. Empty `ops.addr` (the default) starts no ops server, and the process exposes no metrics at all. `ListenOps` binds the port when the application is built, so a busy port fails the start rather than the first scrape. `serve` runs it beside the main server and stops it in `Shutdown`; `telescope worker run <name>` runs one too, so an external worker has its own metrics - give each process its own `ops.addr`. The ops server answers `GET /metrics` and nothing else, without authentication and outside every middleware: the boundary is the network, the port is never published.

It serves the default Prometheus registry through `promhttp.Handler()`: Go runtime (`go_*`) and process (`process_*`) metrics, and Telescope's own. Every one of Telescope's metrics is listed, with its type, labels and help text, on [Monitoring](/setup/monitoring): the list is generated from `observability.Documented()` by `TestMetricsDocs_ListEveryMetric` in `internal/app` (it imports every package that defines a metric), rerun with `TELESCOPE_UPDATE_DOCS=1`.

Where they are recorded:

| Metrics                              | Where                                                                                                                                                                                                   |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `telescope_build_info`               | `observability/buildinfo.go`                                                                                                                                                                            |
| `telescope_http_*`                   | `web/middleware/metrics.go`, by route template; an unknown route is `unmatched`, a non-standard method `other`                                                                                          |
| `grpc_server_*`                      | `grpcapi/metrics.go`, first in both interceptor chains so refused calls count too; `go-grpc-prometheus` names, so its dashboards work                                                                   |
| `telescope_db_pool_*`                | `observability/pool.go`, read from `pgxpool.Stat()` at scrape time; `app` points it at the pool it opens, so `store` does not import `observability`                                                    |
| `telescope_source_*`                 | `domain/sources/fetch.go`: every read goes through `start` / `fail` / `end` of a `fetchRun`, which counts its outcome once and times it; a read a guardrail refuses is counted in `start` and not timed |
| `telescope_guardrail_refusals_total` | `guardrails.Acquire`, beside the `QuotaError` / `WindowError` it returns                                                                                                                                |
| `telescope_k8s_poller_*`             | `kubernetes/poller_metrics.go`: the state gauge follows `setState`, failures are counted where the list/watch and the flush fail; a context's state series go when its worker stops                     |
| `telescope_worker_*`                 | `background.CountRun`, called by a periodic worker after each run (the audit cleaner)                                                                                                                   |
| `telescope_logins_total`             | `auth/metrics.go`: the login form through `logAuthSuccess` / `logAuthFailure`, GitHub and OIDC through `ProviderSignIn`                                                                                 |

### Adding a metric

Define it in a `metrics.go` beside the code that records it, with `observability.CounterVec`, `GaugeVec` or `HistogramVec`: they register it in the default registry and enter it in the catalogue the Monitoring page is generated from. Give it a `Help` that reads as documentation, then regenerate the page. Label values must come from a bounded set: a route template, a kind, a slug of a source or connection, a status. Never a user, a token, a raw path or a query - that is both a leak and a series per request.

## Tracing - OpenTelemetry

Tracer provider lives in [`internal/observability/`](https://github.com/iamtelescope/telescope/blob/main/server/internal/observability/observability.go). `observability.Setup` runs at boot in `app.NewRuntime`, so `serve` and `worker run` both have it; `Close` flushes pending spans.

### Behavior

| Environment                             | Provider behavior                                                                                                                                                                                      |
| --------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `OTEL_EXPORTER_OTLP_ENDPOINT` **unset** | No exporter. Sampler set to `NeverSample()` - span construction is skipped entirely. The OTel API still works (`tracer.Start` returns a valid no-op span) so instrumentation code is correct but free. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` **set**   | OTLP HTTP exporter attached via `BatchSpanProcessor`. Default OTel SDK environment variables apply for tuning: sampler, batch sizes, timeouts, additional resource attributes.                         |

The propagator is W3C TraceContext only, so spans join upstream traces and propagate downstream. Baggage is not propagated: Telescope does not use it, and `otelgin` and `otelgrpc` would parse the `baggage` header of every request before authentication. Do not add `propagation.Baggage{}` back.

### HTTP instrumentation

The gin router uses [`otelgin.Middleware`](https://pkg.go.dev/go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin) as its outermost middleware so the root span wraps the whole request (including `RequestID`, `Recovery`, etc.). The probe endpoints `/healthz` and `/readyz` are filtered out (`untraced` in `web/router.go`) to keep probe traffic from flooding the exporter. `/metrics` is on the ops server, which has no tracing middleware.

### gRPC instrumentation

The gRPC server takes `otelgrpc.NewServerHandler()` as its stats handler (`grpcapi/server.go`), so every call has a server span.

### Adding domain spans

The spans that exist are the HTTP and gRPC server spans; no domain service starts a span of its own. To add one in `internal/domain/<feature>/service.go`, wrap a call that crosses a meaningful boundary:

```go
import "go.opentelemetry.io/otel"

var tracer = otel.Tracer("internal/domain/users")

func (s *service) GetByID(ctx context.Context, id int64) (store.User, error) {
    ctx, span := tracer.Start(ctx, "users.GetByID")
    defer span.End()
    return s.store.GetUserByID(ctx, id)
}
```

Store-level spans (one per SQL call) are intentionally **not** wired: without a backend that collects traces they are noise.

### Env vars worth knowing

These are stock OTel SDK env vars. The full list is in the [OTel spec](https://opentelemetry.io/docs/specs/otel/configuration/sdk-environment-variables/).

| Var                           | Purpose                                                                                                                                               |
| ----------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Turns OTLP HTTP exporter on. Required to actually emit spans.                                                                                         |
| `OTEL_EXPORTER_OTLP_HEADERS`  | Auth headers for the collector (e.g. `Authorization=Bearer …`).                                                                                       |
| `OTEL_SERVICE_NAME`           | Override the service name attribute (default: `telescope`).                                                                                           |
| `OTEL_RESOURCE_ATTRIBUTES`    | Extra resource attrs (e.g. `deployment.environment=prod,service.namespace=infra`).                                                                    |
| `OTEL_TRACES_SAMPLER`         | Sampler choice when exporter is on. Default is parent-based always-on; set to `traceidratio` + `OTEL_TRACES_SAMPLER_ARG=0.05` to sample 5% of traces. |

Put the collector's credentials in `OTEL_EXPORTER_OTLP_HEADERS`, never in the endpoint URL. The `otel tracing enabled` line at boot logs the endpoint's scheme and host only (`observability.Endpoint`), so userinfo, path and query stay out of the log - and an endpoint that does not parse into a scheme and a host is not logged at all. The exporter is not trusted with a bad value either: when `url.Parse` fails, the OTel SDK logs the raw input through its own logger. So `Setup` parses `OTEL_EXPORTER_OTLP_ENDPOINT` and `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` first and refuses to start with an error that names the variable, not its value. Keep it that way: never log the raw value.

### Forbidden / nits

- Don't log `trace_id` or `request_id` manually. Write with `ctx` and the handler adds them.
- Don't instrument `/healthz` / `/readyz` (kept in `untraced` for a reason).
- Don't reach for `otel.SetTracerProvider` from anywhere except `internal/observability/`. The composition root is the only place that touches the global.
