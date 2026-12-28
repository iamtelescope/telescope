# telescope-e2e

End-to-end tests for Telescope, built on the [axon](https://github.com/iamtelescope/axon)
DAG runner.

`workflows/full.yaml` brings up ClickHouse plus the Telescope (Go) server on
one network, wires them together via the gRPC API (connection + source), sweeps
the `/ui/v1` surface with a real browser-style session, and tears everything
down.

`telescope_container` publishes the HTTP port (default `19898`) and the gRPC
port (default `19900`) on the host. The tasks that set the server up —
`create_connection`, `create_source`, `create_demo_sources` — and the gRPC
calls of `query_source`, `service_accounts` and `api_to_ui` use the Go client
from `api/client` (pulled in with `replace => ../api`, connected by
`tele.Dial`) with the admin's token as `authorization: Bearer`. So the suite
runs the client too.

```
network ─┬▶ clickhouse ─▶ prepare ────────────────────────┬──────────────────▶ seed_logs
         │                                                ▼
         └▶ postgres ─▶ telescope ─▶ prepare_telescope ─▶ create_connection ─▶ create_source
                                             │
                                             └▶ throwaway_user

create_source ─┬▶ ui_smoke ───────────────┐
               ├▶ browser_smoke ¹ ────────┼▶ shots ³
               ├▶ create_demo_sources ────┘
               ├▶ query_source ¹
               ├▶ service_accounts
               ├▶ grpc_api
               └▶ api_to_ui ⁴

throwaway_user ─▶ login_limits ²

¹ also takes seed_logs (api_to_ui too)    ² ordered after ui_smoke, browser_smoke and api_to_ui
³ also ordered after grpc_api and api_to_ui, which add rows the shots must not see
⁴ api_to_ui is ordered after browser_smoke: its saved view would show in the
  drawer the pagination spec pages through
```

Node names are the ones in `full.yaml`. Edges come from the task contracts, so
each node also receives whatever it needs from further up — a source task gets
the Telescope container, not only `create_source`. `cleanup` runs after every
leaf; on failure axon's revert tears down instead.

`ui_smoke` logs in with a browser-style session (form login + CSRF) and sweeps
the `/ui/v1` read surface — every GET endpoint plus the ClickHouse query POSTs
(`data`, `graph-data`, `autocomplete`) against the created source, asserting
`200` + `result: true` on each.

`service_accounts` walks automation's path through the shipped binary: it
creates two run-unique accounts, grants one a role on the source and issues it
a token scoped to that source, then calls the gRPC API with nothing but that
token and asserts it authenticates as the account and sees exactly that one
source. The same token then opens the MCP endpoint (`/mcp`) with requests
written by hand: the one protocol revision, the tool list, and the refusals
(no token, a made-up key, GET, an older revision, a browser origin). Disabling the account must turn the token into `UNAUTHENTICATED` and
refuse new tokens.
It also checks the role graph — an account can own another, the reverse grant
is refused as a cycle, a role on itself is refused — and that the warning
before revoking the last person follows the ownership chain. Both accounts are
deleted at the end, pass or fail.

`grpc_api` calls the public gRPC API the way a person at a terminal does: with
`grpcurl` over server reflection, the admin's token in `authorization: Bearer`
metadata, JSON in and out. grpcurl runs in its own container on the suite
network and reaches the server by its container name, not through the
published port. It
checks that reflection lists every service, that a call without a token is
`UNAUTHENTICATED`, and calls every RPC of every service at least once. A
run-unique group goes through members and a role on the source: a repeated
grant returns the stored binding, revoke twice is OK, and the refusals carry
the right codes (`INVALID_ARGUMENT` with the field named, `NOT_FOUND`). The
source is read through `QueryService`: a page of logs with typed columns and a
token for the next page, that token refused with other parameters, a dense
histogram, and a step too fine refused. A
service account gets a role on the source and a token scoped to it, and calls
with nothing but that token: it signs in as the account, sees exactly that one
source, may not read its logs (`read` without `use`), cannot issue a token of
its own, and stops working once revoked. Then
an own token, a connection with a source on it and a saved view on that
source, and a user with an invite each go from create to delete. Everything is deleted at the end,
pass or fail, except the user, which is left deactivated: users are never
deleted.

`api_to_ui` checks that what the gRPC API writes is what the UI reads. It
creates a saved view on the source - FlyQL columns with a comma inside a
transformer, a query for one severity of the seeded rows, their time window,
an empty graph grouping - a user with an invite, a group with that user in it
and viewer on the source, and a service account with viewer on the source. It
reads the view through `QueryService` with the Go client: every row's time and
its `parts` (split on the server), and the histogram total. Then
`browser/specs/api-to-ui.spec.ts`: the explorer opens the view and must send
exactly those columns, that query and no grouping, read the same rows, show
the same `parts` in every row (split in the browser) and count the same
total; the invite code from the API response must buy a password; the user
sees the source; the group page lists the user; the account page shows its
description and its role. The task then revokes the group's role through the
API and runs `api-to-ui-revoked.spec.ts`: the user no longer sees the source.
Everything is deleted at the end, pass or fail, except the user, which is
deactivated.

`tail_clickhouse` and `tail_docker` follow sources live with
`QueryService.TailLogs`. The ClickHouse one works on a table and a source of
its own: rows written before and while the stream is open arrive oldest first,
the FlyQL query keeps out another service, a row written late with an older time
arrives once, the columns come once, a quiet
stream sends heartbeats (the suite's config sets `tail.poll_interval` and
`tail.heartbeat` to their floors), and a stream opened again with the last
`resume_token` gets exactly the rows written in between; a raw query and a
token of another request are `INVALID_ARGUMENT`. The Docker one reaches the
daemon only through `docker_socket_proxy` (tecnativa/docker-socket-proxy, GET
on containers and nothing else; Telescope gets `tcp://…:2375`, never the
socket) and follows the numbered lines of `docker_log_writer`: in order, none
missing, and on from the next one after a resume. It also reads lines longer
than the 16 KB pieces of Docker, from a container with and without a terminal:
each is one row. `starrocks.yaml` has the
same in short (`tail_starrocks`); `kind.yaml` follows the producer pod
(`kind_tail_logs`) and keeps a `TailAll` stream open across the rollout of
`kind_rollout`. `kind_pod_lifecycle` reads what `kubectl logs` still gives:
init, sidecar and ephemeral containers, the run before a restart, and, live, a
pod that ends at once.

`login_limits` goes the other way and checks what the server *refuses*. It
hammers `POST /login` for a throwaway account until the throttle answers `429`,
and asserts the three properties that make it a throttle and not a lockout: the
refusal lands exactly one attempt past the allowance, a success beforehand
resets the counter, and the admin still signs in while that account is blocked.
The limiter keeps its counters in Postgres, so this is also what proves the
table, the migration and the wiring are present in the image rather than only
in the tree. It runs after the sweeps that sign in — they share the per-address
allowance — and its victim is a dedicated user, because throttling is
per-username for fifteen minutes and the admin is needed later.

Container tasks wait for their own readiness (ClickHouse: `SELECT 1`;
Telescope: `/healthz`) — a Done container node means a *ready* service, so
there are no separate await gates in the graph. Teardown is symmetric: on
success the `cleanup` node removes the containers and the network; on failure
axon's revert does the same. `workflows/clickhouse.yaml` deliberately has no
cleanup (it's the dev slice — ClickHouse stays up on :18123 for iteration;
`make clean` sweeps it).

## Requirements

- Go 1.27+
- A working `docker` on PATH
- The Go server image: `make docker-build-server` at the repo root
  (tags `telescope-server:dev`)

## Run

```bash
make run                                   # every pipeline: full, ui-journey, shutdown, oidc-mapping, terraform
make run WORKFLOW=workflows/clickhouse.yaml  # just one
make run-ui                                # + web UI on :9988 (30s linger)
```

From the repository root, `make test-e2e` runs the same thing. With
`E2E_REPORT=short` it prints one line and nothing else, and the whole output,
stdout and stderr, goes to the file in `E2E_LOG`:

```bash
E2E_REPORT=short E2E_LOG=/tmp/e2e.log make test-e2e
# e2e: ok (log: /tmp/e2e.log)
# e2e: err in workflows/ui-journey.yaml (log: /tmp/e2e.log)
```

The exit status is the run's, so a script can branch on it and open the log
only when the run failed.

## Screenshots

The `shots` task of `workflows/full.yaml` drives the shipped UI in the browser
container and writes pictures into `e2e/shots/` (not in git). It runs last and
only after the checks passed, so a picture comes from a build that works.

```bash
make update-docs-screenshots      # a full run, then copy into docs/public/_assets
make update-website-screenshots   # the same for the website checkout
```

The pictures are in `browser/specs/shots.spec.ts`. To add one: write a test
there, add its name to `DOCS_EXPLORER_SHOTS` or `DOCS_UI_SHOTS` in the
`Makefile`, and put the pair on a docs page:

```html
<img src="/_assets/ui/NAME_light.png" alt="..." class="shot-light" />
<img src="/_assets/ui/NAME_dark.png" alt="..." class="shot-dark" />
```

What keeps the pictures the same from run to run:

- **Fixed data.** The logs come from the dump in `fixtures/`
  (`otel_logs.jsonl.zst`), loaded with its own fixed timestamps. A shot opens
  the explorer with an absolute time range in the URL: the server resolves a
  relative range against real time, and the dump is in the past.
- **The container.** Fonts differ between macOS and Linux, so pictures are
  taken in the browser image only.
- **One element.** A shot clips to an element with a `qa` attribute, or to the
  frame of the page. Only the pictures that show the whole application take the
  window.
- **Both themes.** Each shot runs twice and writes `NAME_light.png` and
  `NAME_dark.png`.
- **No motion.** The spec asks for reduced motion and waits for a drawer or a
  dialog to stop before it takes the picture.

Kubernetes screens need no cluster. `create_demo_sources` writes the metadata
tables of its Kubernetes source in Postgres and takes the lease of the
collector, so the server leaves those rows alone. The scope panel and the
Status tab read only those tables; nothing in the shots presses Execute on that
source.

A shot may create what it shows (saved views, a service account, guardrails).
That is safe because the task runs last and the containers are removed after
the run.

## Layout

| path | what |
|------|------|
| `workflows/` | pipeline YAMLs (`full.yaml` = the suite, `ui-journey.yaml` = the journey spec on a server nobody has signed up to, `shutdown.yaml` = SIGTERM and the drain, `oidc-mapping.yaml` = an OIDC `group_mapping` changed between sign-ins, `terraform.yaml` = the Terraform provider from the registry, `clickhouse.yaml` = DB-only slice) |
| `tasks/` | one folder per task: `task.proto` (contract), `task.yaml`, `src/` (built to `./task`) |
| `internal/dock/` | thin `docker` CLI wrapper (network + container lifecycle) |
| `internal/ch/` | minimal ClickHouse client over the HTTP interface |
| `internal/tele/` | Telescope clients: token-auth API POSTs + a session (login/CSRF) client |

## Design notes

- **Proto contracts derive the graph.** A task Input's message-typed fields
  (e.g. `telescope_container.Output telescope`) are dependencies; axon
  auto-wires each to the node providing that Output type. The workflow YAML
  carries only literals (`raw_input`) and the one teardown-ordering edge.
- **Session-real sweeps.** `ui_smoke` drives the same wire contract the SPA
  does: form login, `csrftoken` cookie, `X-CSRFToken` header, SPA-shaped
  query bodies.
- **Revert + cleanup.** Resource-creating tasks implement `Revert` (axon rolls
  back on failure); `make clean` sweeps everything named `telescope-e2e*`.
- **History.** Until the 1.0.0 Go migration this suite ran a second, parallel
  chain against the previous backend and diffed the two implementations'
  normalized responses endpoint by endpoint (parity gate: 21/21 wire-identical).
  That scaffolding was removed once the migration criterion was met; `git log`
  has it if it's ever needed again.
- **Next steps.** Seed `otel_logs` with rows and assert real query results;
  cover mutation flows (rename/grant/revoke/delete) and error paths; add the
  skipped endpoints (`rbac/users/<pk>` via whoami-resolved id).
