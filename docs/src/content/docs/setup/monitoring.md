---
title: Monitoring
description: The metrics Telescope exposes, where it exposes them, and what each one counts.
---

Telescope exposes [Prometheus](https://prometheus.io/) metrics on a separate
**ops address**, never on the port users reach. Set
[`ops.addr`](/setup/config#ops), for example `:9901`, and scrape `/metrics`
there. With no `ops.addr` the server exposes no metrics at all.

The ops address has no authentication. Keep it private: reach it from
Prometheus over an internal network, and restrict it with a firewall or a
Kubernetes NetworkPolicy. No metric label names a user, a token or a query;
sources and connections appear by slug.

A background worker started on its own with `telescope worker run <worker>`
serves the same metrics on its own `ops.addr`.

## Probes

Both are on the main HTTP port, need no authentication and say nothing about
the server beyond their status.

- `GET /healthz` answers `200 ok` while the process runs. Use it for liveness.
- `GET /readyz` answers `200 ok` when the server can reach its database, and
  `503 not ready` when it cannot or is shutting down. Use it for readiness and
  for a load balancer's health check. A failure is logged, not returned.
- The gRPC port serves the standard `grpc.health.v1.Health` service, for gRPC
  probes and gRPC-aware balancers.

## Shutting down

On SIGTERM the server first stops looking ready: `/readyz` answers 503 and the
gRPC health status turns `NOT_SERVING`, while every request is still served.
After [`http.shutdown_delay`](/setup/config#http) it closes its ports and gives
the requests in flight up to 30 seconds to finish. Set the delay to a little
more than your balancer needs to notice a failing probe, and give the process
at least the delay plus 30 seconds before it is killed. A second SIGTERM stops
it at once.

## In Kubernetes

The Helm chart in `helm/` sets all of this up:

- `ops.enabled` (default `true`) turns the ops server on at `ops.port` (default
  `9901`) and puts it behind a Service of its own, always of type `ClusterIP`,
  whatever `service.type` is. Its name is the
  [resource name](/setup/kubernetes#resource-names) of the chart with `-ops`
  at the end: `telescope-ops` for `helm install telescope`. The main Service
  never carries the ops port, so a `LoadBalancer` or `NodePort` there does not
  publish the metrics.
- `ops.serviceMonitor.enabled` (default `false`) adds a Prometheus Operator
  `ServiceMonitor` for that Service, scraped every `ops.serviceMonitor.interval`;
  put the label your Prometheus selects on in `ops.serviceMonitor.labels`. It
  needs the operator's CRDs in the cluster.
- The liveness and readiness probes call `/healthz` and `/readyz` on the main
  port.
- `config.http.shutdown_delay` is `10s` and `terminationGracePeriodSeconds` is
  `45`: the delay plus the 30 seconds requests in flight get, with a margin.
  Raise both together.

The chart has no Ingress. When you write one, route the main Service only. The
probes do not need to be routed: the kubelet calls the pod directly. They
reveal nothing if they are, but never route the ops Service.

## Metrics

Besides the standard Go runtime (`go_*`) and process (`process_*`) metrics,
the server exposes these. The list is generated from the server's own
definitions, and a test fails when it drifts from them.

<!-- generated: metrics -->

- `grpc_server_handled_total` (counter; labels `grpc_type`, `grpc_service`, `grpc_method`, `grpc_code`): gRPC calls finished on the server, by status code.
- `grpc_server_handling_seconds` (histogram; labels `grpc_type`, `grpc_service`, `grpc_method`, `grpc_code`): Time to finish a gRPC call on the server, by status code.
- `grpc_server_started_total` (counter; labels `grpc_type`, `grpc_service`, `grpc_method`): gRPC calls started on the server.
- `telescope_build_info` (gauge; labels `version`, `commit`): Always 1. The build this process was made from is in the labels.
- `telescope_datasource_clients` (gauge; labels `kind`): Clients of data sources the server keeps open, by kind. One client is one pool of connections for one Telescope connection.
- `telescope_datasource_connections` (gauge; labels `kind`, `state`): Connections to data sources open in the kept clients, by kind and state: in_use or idle. Updated every few seconds.
- `telescope_db_pool_acquire_seconds_total` (counter): Time spent taking connections from the pool, waits included.
- `telescope_db_pool_acquired_connections` (gauge): Postgres connections in use.
- `telescope_db_pool_acquires_total` (counter): Connections taken from the pool.
- `telescope_db_pool_canceled_acquires_total` (counter): Waits for a connection given up because the request was canceled.
- `telescope_db_pool_connections` (gauge): Postgres connections open, in use or free.
- `telescope_db_pool_idle_connections` (gauge): Postgres connections open and free.
- `telescope_db_pool_max_connections` (gauge): The most Postgres connections the pool opens.
- `telescope_db_pool_waited_acquires_total` (counter): Connections taken from the pool after waiting for one to free up or open.
- `telescope_guardrail_refusals_total` (counter; labels `resource_kind`, `resource`, `limit`): Reads a guardrail refused, by the connection or source whose limit it was and the limit. Calls a system guardrail refused have the resource kind system and no resource.
- `telescope_http_request_duration_seconds` (histogram; labels `route`, `method`): Time to serve an HTTP request, by route template and method.
- `telescope_http_requests_total` (counter; labels `route`, `method`, `code`): HTTP requests served, by route template, method and status code.
- `telescope_k8s_poller_context_state` (gauge; labels `source`, `context`, `state`): 1 for the state a polled Kubernetes context is in, 0 for the others: syncing, ready, degraded or error.
- `telescope_k8s_poller_flush_failures_total` (counter; labels `source`, `context`, `resource`): Writes of polled Kubernetes metadata to the database that failed, by resource.
- `telescope_k8s_poller_last_ready_timestamp_seconds` (gauge; labels `source`, `context`): When a polled Kubernetes context last finished its first full list and became ready, as a Unix time.
- `telescope_k8s_poller_watch_failures_total` (counter; labels `source`, `context`, `resource`): List and watch calls to a Kubernetes context that failed, by resource.
- `telescope_logins_total` (counter; labels `provider`, `outcome`): Sign-ins, by provider and outcome: ok, failed (the credential or the account was refused), throttled (too many attempts) or error (the server could not decide).
- `telescope_mcp_connections_revoked_total` (counter; labels `reason`): OAuth sign-ins revoked, MCP connections and telescopectl both, by reason: user (in the settings or through OAuthGrantService), client (the revocation endpoint), code_replay, device_code_replay or refresh_replay (a spent code, device code or refresh token was shown again). A password reset that revokes tokens is not counted here.
- `telescope_mcp_requests_total` (counter; labels `outcome`): Requests to the MCP endpoint, by outcome: served (passed every check and reached the protocol handler), unauthenticated (no token, or a token that is not accepted), forbidden (MCP is off, or the owner of the token has no permission to use it), rate_limited (the system MCP rate limit), origin (a browser origin that is not allowed), protocol (not the supported protocol revision), method (not a POST) or error (a check could not be made).
- `telescope_mcp_tool_calls_total` (counter; labels `tool`, `outcome`): Calls of MCP tools, by tool and outcome: ok, refused (the tool said no: a permission, a limit, an object that is not there), invalid (the arguments did not fit the tool), timeout, canceled (the client went away), failed (an internal error), panic or unknown (no such tool for this caller; the tool label is then unknown).
- `telescope_mcp_tool_duration_seconds` (histogram; labels `tool`): How long a call of an MCP tool took, by tool.
- `telescope_mcp_tool_response_bytes` (histogram; labels `tool`): The size of the text an MCP tool returned, by tool.
- `telescope_oauth_client_documents_total` (counter; labels `outcome`): Lookups of the metadata document of an OAuth client, by outcome: fetched (loaded and accepted), cached (answered from memory), refused (the address or the document was not accepted), failed (the request was canceled) or busy (too many fetches at once).
- `telescope_oauth_requests_total` (counter; labels `endpoint`, `outcome`): Calls to the OAuth server, by endpoint (authorize, approve, deny, token_code, token_refresh, revoke, device_authorization, device_lookup, device_approve, device_deny, token_device) and outcome: ok, refused (the request or the grant was not accepted), pending (a device code that the user has not answered yet, or a poll that came too soon), throttled or error.
- `telescope_source_queries_total` (counter; labels `source`, `kind`, `operation`, `outcome`): Reads from data sources, by source, kind, operation and outcome: ok, partial (the time ran out and the rows found before that were returned), invalid (the source rejected the query), refused (a guardrail), timeout (nothing was returned), canceled (the caller went away) or error.
- `telescope_source_query_duration_seconds` (histogram; labels `source`, `kind`, `operation`): Time a read from a data source took, by source, kind and operation. Reads a guardrail refused are not timed.
- `telescope_source_sql_queries` (histogram; labels `source`, `kind`, `operation`): SQL queries sent to ClickHouse or StarRocks for one read from a data source, by source, kind and operation. Reads that sent none are not counted.
- `telescope_tail_gaps_total` (counter; labels `reason`): Gaps sent on TailLogs streams, by reason: bytes_limit, slow_client, backlog, stream_failed or targets_limit.
- `telescope_tail_streams_open` (gauge; labels `kind`): Open TailLogs streams, by source kind.
- `telescope_worker_last_success_timestamp_seconds` (gauge; labels `worker`): When a periodic background worker last finished a run without error, as a Unix time.
- `telescope_worker_runs_total` (counter; labels `worker`, `outcome`): Runs of a periodic background worker, by outcome: ok, skipped (another process holds its lease) or error.

<!-- end of generated metrics -->
