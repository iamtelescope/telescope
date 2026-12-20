# Telescope

Telescope is a log exploration tool providing a unified interface for querying logs from ClickHouse, Docker, Kubernetes, and StarRocks data sources. Built with a Go server and a React frontend.

## Tech Stack

- **Server**: Go 1.27 (gin, cobra, goose migrations, pgx)
- **Frontend**: React 19 + Gravity UI (`@gravity-ui/uikit`), Vite, CSS Modules, Monaco Editor, react-router
- **Query Language**: FlyQL (custom, from `iamtelescope/flyql`, Go implementation)
- **Auth**: local username+password, GitHub OAuth, generic OIDC (a list of providers)
- **Database**: PostgreSQL (the only supported backend)

## Project Structure

- `server/` - Go server (cmd/telescope binary; internal/: auth, config, domain, grpcapi, rbac, store, web)
- `api/` - the public gRPC contract: `proto/telescope/v1/*.proto` plus the generated Go code in `gen/go`, committed. Its own Go module (`github.com/iamtelescope/telescope/api`), pulled into the server with `replace => ../api`
- `cli/` - `telescopectl`, the command line client of the gRPC API. Its own Go module (`github.com/iamtelescope/telescope/cli`), on `api/` through `replace => ../api`; it never imports `server/`. `docs/src/content/docs/development/architecture/cli/` is its architecture reference - envelope, error and exit codes, agents, how to add a command
- `docs/` - the documentation site (Astro/Starlight), published to docs.iamtelescope.net. `src/content/docs/development/architecture/server/` is the Go server's own architecture reference - layers, import rules, lifecycle, the recipe for adding a feature. Read it before a change that crosses a layer, and update it when one does. `development/architecture/ui/` is the same for `ui/` - page frame, server envelope, URL state, lists, tests
- `ui/` - the frontend; the bundle that ships (see `ui/CLAUDE.md`)
- `tests-data/` - shared test cases that the Go server and the `ui` tests both run (FlyQL-style JSON), e.g. `transformers/`
- `e2e/` - End-to-end suite on the axon DAG runner (Docker-based)
- `dev/` - Local development configs (`server-config.yaml` and variants)
- `helm/` - Kubernetes Helm chart

## Development Commands

```bash
make dev-db-up             # Start the persistent dev Postgres (localhost:5432, telescope/telescope/telescope)
make dev-db-down           # Stop it (data kept in the telescope-dev-pgdata volume)
make dev-db-destroy        # Stop it and drop the data volume
make dev-db-reset          # Drop the data volume, start it fresh and run migrate-up
make connect-dev-db        # psql shell on the dev DB (PSQL_ARGS='-c "select 1"' for one-off SQL)
make run-server            # Run the server (config: dev/server-config.yaml, port 9899)
make run-ui                # Run the UI dev server on port 5174 (proxies to the server)
make typecheck-ui          # tsc --noEmit
make build-server          # Build server binary (embedded UI = committed placeholder)
make build-release-server  # Build UI bundle + auth pages + server binary (everything embedded)
make release-server        # build-release-server, then run the resulting binary
make login-template        # Regenerate the prerendered auth pages (commit the result)
make migrate-up            # Apply database migrations
make proto                 # Format, lint and regenerate the gRPC contract in api/ (needs buf; commit the result)
make test-server           # Unit tests + postgres integration suite (docker)
make build-cli             # Build telescopectl into cli/bin/
make test-cli              # CLI tests (TELESCOPE_UPDATE_GOLDEN=1 rewrites the --help and schema golden files)
make test-e2e              # Every end-to-end pipeline on real containers (WORKFLOW= to run just one)
E2E_REPORT=short E2E_LOG=<file> make test-e2e  # Prints only "e2e: ok" or "e2e: err in <pipeline>"; the whole output goes to <file>. Also for test-e2e-kind
make test-e2e-kind         # Telescope in a kind cluster via the Helm chart, rolled out under load (needs kind, kubectl, helm)
make test-e2e-starrocks    # A StarRocks source on a real StarRocks (a 9 GB image; not a part of test-e2e)
make clean-e2e             # Remove e2e task binaries and leftover docker resources
make docker-build-server   # Build the Docker image (telescope-server:dev)
make fmt                   # Format server, ui and docs
```

## Code Formatting

`make fmt` formats all three trees at once (server, ui, docs).

- **Go**: gofmt
- **Frontend** (prettier): no semicolons, single quotes, print width 120, tab width 4
- **Docs** (prettier): same settings, except Markdown and MDX, which wrap at 80
  with two-space indents and `proseWrap: preserve` - prettier pads table columns
  but never reflows prose, so hand-wrapped paragraphs survive

## Architecture

- **Data sources**: `server/internal/domain/datasources/` - each kind (clickhouse, docker, kubernetes, starrocks) implements the `DataSource` interface
- **FlyQL**: custom query language parsed by the `flyql/golang` library
- **RBAC**: `server/internal/rbac/` + domain services - hierarchical roles (Admin, Owner, Editor, Viewer, etc.) with Global, Connection, and Source level bindings
- **API routes**: gRPC on `grpc.addr` (default `:9900`; public API, `authorization: Bearer tlsc_…`), `/ui/v1/` (frontend-facing API, session auth, no compatibility guarantees)
- **Config**: YAML, loaded via `TELESCOPE_CONFIG_FILE` env var (dev default: `dev/server-config.yaml`); secrets can use `!env VAR` tags; postgres password comes from `TELESCOPE_DB_PASSWORD`
- **Dev knobs**: `TELESCOPE_DEV_REQUEST_DELAY=1s` sleeps before every request (static assets included) so loading states can be looked at. Unset by default; logs a loud warning when on. Never set it for a test run - it turns the 36s integration suite into a nine-minute one.
- **Migrations**: goose SQL files in `server/migrations/postgres`. The pre-release history is squashed into `00001_initial_schema.sql`; after the first release a migration is never edited or renumbered (deployed goose state depends on it); run with `telescope migrate up`
- **Production**: `make build-release-server` rebuilds the `ui` bundle AND the prerendered auth pages, then embeds both into the Go binary; a single static binary serves everything (`make release-server` does the same build, then runs the binary). The `Dockerfile` does the same build. `server/internal/web/ui/dist` tracks only a placeholder - never commit a real build into it; `server/internal/auth/templates/*.html` ARE committed (so plain `build` needs no node) and are regenerated by every release

## Error envelope conventions

- `/ui/v1` handlers return HTTP 200 with `{result:false, errors:[…]}` for app/infra errors, never 5xx - the SPA throws on non-2xx before reading the body
- CSRF: the `csrftoken` cookie is NOT HttpOnly; the SPA reads it via `document.cookie` and sends it in the `X-CSRFToken` header

## Documentation

`docs/` - Astro/Starlight, moved in from the separate `telescope-docs` repository so a
change and the documentation of it can land together.

A release is started by hand and by nothing else: the Actions tab,
`.github/workflows/release.yml`, "Run workflow" with the version (`X.Y.Z` on
`main`; a pre-release `X.Y.Z-rc.1` on any branch, and it never becomes
`latest`). A tag or a push releases nothing; the workflow makes the tags
`vX.Y.Z` and `api/vX.Y.Z` itself, last. It runs the
CI jobs, pushes the image (`ghcr.io/iamtelescope/telescope`) and the chart
(`oci://ghcr.io/iamtelescope/charts/telescope`) with that version, builds the
binaries for Linux and macOS, and makes the GitHub release with them attached.
The text of the release is the entry of the version in
`docs/src/content/docs/changelog.md`: before a stable version, give
`## Unreleased` its date and the line `Version: **X.Y.Z**`, or the release
stops. `helm/Chart.yaml` keeps placeholders - never bump it by hand.

CI builds the docs on every pull request (`.github/workflows/ci.yml`), which is
what catches a renamed page or a broken sidebar slug. The site describes the
latest stable release, so it is published only then:
`.github/workflows/docs.yml` is called by `release.yml` for a stable version,
and can be run by hand to correct a page between releases. It builds
`docs/Dockerfile` twice - `ghcr.io/iamtelescope/docs/telescope`, the open image
with no analytics at all, and `docs/telescope-private`, the same pages with the
Google Analytics tag (the repository variable `DOCS_GA_MEASUREMENT_ID`), which is the
image the site runs.

## Related Repositories

Check if these sibling repos are available locally. If not, ask the user where they are or clone them:
- `../flyql` - FlyQL query language library used for query parsing. Repo: https://github.com/iamtelescope/flyql
