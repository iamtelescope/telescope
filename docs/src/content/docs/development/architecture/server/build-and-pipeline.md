---
title: 'Build and pipeline'
description: 'What make does, how the frontend bundle lands in the binary, and what ships.'
---

What `make` does, what `go build` does, how the React UI lands in the binary, and how to ship.

## The Makefiles

Two files cooperate:

- `server/Makefile` - Go build, test, fmt, run, migrate, UI integration. The "real" Makefile.
- `Makefile` (repo root) - forwards `run-server`, `build-server`, `build-release-server`, `release-server`, `migrate-up`, `test-server`, `login-template` and the `dev-db-*` targets into `server/Makefile`, and owns the targets that are not the Go build: `run-ui` / `build-ui` (the app's Vite project), `run-docs` / `build-docs` (the Astro site), `proto`, `test-e2e`, `fmt`.

From the project root, both work:

```sh
make run-server          # forwards to: make -C server run
make -C server run       # equivalent
```

## Targets (`server/Makefile`)

| Target           | Depends on                   | What it does                                                                                                                                                                                                       |
| ---------------- | ---------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `build`          | -                            | `go build -o bin/telescope ./cmd/telescope`, with the version and the commit in `-ldflags`. Embeds whatever's in `internal/web/ui/dist/` (placeholder by default). **Does NOT trigger npm.**                       |
| `release`        | `ui auth-templates build`    | Production binary with a freshly built bundle **and** freshly prerendered auth pages.                                                                                                                              |
| `ui`             | `clean-ui`                   | Builds the React bundle (`cd ../ui && npm run build`), copies into the embed dir, strips source maps.                                                                                                              |
| `auth-templates` | -                            | Prerenders the login/logout/signup pages from `ui/src/login` into `internal/auth/templates/`. The output is committed, so a plain `build` needs no Node at all.                                                    |
| `clean-ui`       | -                            | Removes everything in `internal/web/ui/dist/` except `placeholder.html` and `.gitkeep`.                                                                                                                            |
| `run`            | `build dev-key`              | Starts the server with `TELESCOPE_CONFIG_FILE=../dev/server-config.yaml` and the development encryption key.                                                                                                       |
| `run-release`    | `release dev-key`            | The same, on a `release` build.                                                                                                                                                                                    |
| `migrate-up`     | `build dev-key`              | Runs `./bin/telescope migrate up` against the same dev config.                                                                                                                                                     |
| `dev-key`        | -                            | Creates `dev/encryption-key` when it is missing (`telescope secrets generate-key`). The file is ignored by git.                                                                                                    |
| `test`           | `test-unit test-integration` | Unit tests + the Postgres integration suite. The integration half starts the compose-managed Postgres (`dev/docker-compose-test.yml`; docker required). A bare `go test` without `TEST_DB_HOST` skips those tests. |
| `fmt`            | -                            | `gofmt -w .` then `go vet ./...`.                                                                                                                                                                                  |

### The decoupling principle

`build` does **not** depend on `ui`. Backend dev loops (`make run`, `make migrate-up`, `make test`) never invoke npm and don't require Node.js to be installed. The bundle is built only when explicitly triggered by `make ui` or `make release`.

**Consequence:** `make build` ships whatever's in `dist/` - the placeholder if you never ran `make ui`, the last `make ui` output otherwise. For ship builds, use `make release` (which depends on `ui` and re-runs it every time, so the embedded bundle is always fresh).

A `build: ui` dependency would make every `make run` rebuild the entire frontend. Don't add it.

## The UI embed pipeline

```
ui/                                        React source
  vite.config.ts                           emits dist/, assets under static/
  vite.login.config.ts                     the separate prerender build for the auth pages
  package.json
  src/

server/internal/web/ui/                    Go embed surface
  embed.go                                 //go:embed all:dist
  handler.go                               Handler, RegisterRoutes, NoRoute fallback
  dist/
    placeholder.html                       COMMITTED, served when no real bundle was built
    .gitkeep                               Keeps the dir tracked across clean-ui
```

### `make ui` flow

```
make ui
  → make clean-ui                          (remove top-level entries except placeholder + .gitkeep)
  → cd ../ui && npm run build              (vite - produces ui/dist/)
  → mkdir -p internal/web/ui/dist
  → cp -R ../ui/dist/. internal/web/ui/dist/
  → find internal/web/ui/dist -name '*.map' -delete   (strip source maps from binary)
```

**`clean-ui` runs first** so stale chunks from a previous build (renamed hashed bundles, removed assets) cannot linger and end up shipped. `cp -R` does NOT prune dst files absent from src; without `clean-ui` first, the binary would accumulate orphan files that surface in any `/static/` listing.

**Source maps stripped post-copy** because they balloon the binary by MBs without serving production traffic.

### Why a committed placeholder

`//go:embed all:dist` is evaluated at compile time and fails if the pattern matches no files. The committed placeholder + `.gitkeep` keep the package compilable on a clean checkout, which means CI doesn't need a Node.js step to compile the Go server. The placeholder is a few KB - tolerable to ship in the binary if a deployment forgets to run `make ui`.

The placeholder is plain HTML (no JS) telling the operator that no bundle was built into this binary.

### `.gitignore` pattern (`server/.gitignore`)

```
internal/web/ui/dist/*
!internal/web/ui/dist/.gitkeep
!internal/web/ui/dist/placeholder.html
```

Ignores the populated dist tree; preserves the placeholder + `.gitkeep` as tracked.

The placeholder is a file of its own and not `dist/index.html`: `make ui` writes `index.html`, and a tracked file at that path would show as modified in `git status` after every build. `dist/index.html` is ignored like the rest of the build output, and the handler serves `placeholder.html` only when there is no `index.html`.

## Dev workflow

Two paths, depending on what you're working on:

### Backend work

```sh
make dev-db-up                             # the development Postgres (docker)
make migrate-up                            # bring DB schema up to date
make run-server                            # start the Go server (no npm)
```

The server binds `:9899`. The embedded UI is the placeholder unless you've run `make -C server ui` before. That does not matter for backend work: you call `/ui/v1/*` with curl or through the Vite dev server's proxy (next), and the gRPC API on `grpc.addr`.

### Frontend work

```sh
make run-server                            # start Go server on :9899
make run-ui                                # Vite dev server on :5174, proxies to :9899
```

Vite serves the frontend with HMR. Your browser hits `:5174` and everything the
server owns is proxied through it, so the browser sees a single origin and the
session cookie needs no CORS handling. **Do not** try to use the Go server's
embedded UI for frontend work; the embed is built into the binary and won't
reflect source changes.

The proxy target and the port come from `VITE_BACKEND_URL` and `VITE_UI_PORT`,
which the root Makefile sets from `BACKEND_URL` and `UI_PORT` - override either
on the command line.

### Production-like local test

```sh
make release-server                        # build with the real UI embedded, then run it
```

Now `:9899/` serves the real bundle from the binary. No dev server in the picture. `make build-release-server` does the build alone; the binary is `server/bin/telescope` and needs `TELESCOPE_CONFIG_FILE`, `TELESCOPE_DB_PASSWORD` and the encryption key that the config names.

## Direct dependencies (`go.mod`)

```
github.com/spf13/cobra             CLI
github.com/gin-gonic/gin           HTTP
github.com/jackc/pgx/v5            Postgres (+ pgxpool, stdlib, pgconn)
github.com/georgysavva/scany/v2    row scanning (pgxscan)
github.com/pressly/goose/v3        migrations
gopkg.in/yaml.v3                   config
golang.org/x/crypto                argon2
golang.org/x/term                  password prompts in `telescope user`
golang.org/x/oauth2                GitHub + OIDC
github.com/coreos/go-oidc/v3       OIDC providers
github.com/iamtelescope/flyql/golang/v2   the query language
github.com/iamtelescope/telescope/api  the gRPC contract (replace => ../api)
google.golang.org/grpc (+ otelgrpc)    the public API
github.com/modelcontextprotocol/go-sdk the MCP endpoint
github.com/google/jsonschema-go        MCP tool schemas; reference validator in config tests
github.com/ClickHouse/clickhouse-go/v2  ClickHouse datasource
github.com/go-sql-driver/mysql     StarRocks datasource (MySQL protocol)
github.com/docker/docker           Docker datasource
k8s.io/{api,apimachinery,client-go}    Kubernetes datasource + poller
github.com/prometheus/client_golang    /metrics
go.opentelemetry.io/otel (+ sdk, otlptracehttp, otelgin)   tracing
github.com/google/uuid
github.com/stretchr/testify        tests only
```

Each datasource drags in its own client, which is most of this list. Adding a
runtime dep beyond that pattern deserves a hard look - each one is attack
surface and a maintenance commitment.

`go.mod` declares Go 1.27.

## Goose specifics

| Filename pattern   | `<NNNNN>_<name>.sql` (5-digit zero-padded)                                                                                        |
| ------------------ | --------------------------------------------------------------------------------------------------------------------------------- |
| Up section         | `-- +goose Up` then plain DDL                                                                                                     |
| Down section       | `-- +goose Down` then inverse DDL with `IF EXISTS` guards                                                                         |
| StatementBegin/End | Only for single statements with internal semicolons (functions, triggers, anonymous DO blocks). NOT for plain CREATE TABLE/INDEX. |
| Concurrent runs    | Safe - goose v3 takes a Postgres advisory session lock by default                                                                 |
| Interruption       | No signal handler: SIGINT or SIGTERM ends the process, and Postgres rolls back the migration that was running                     |

Code: [`server/migrations/postgres/`](https://github.com/iamtelescope/telescope/blob/main/server/migrations/postgres/), runner: [`server/cmd/telescope/migrate.go`](https://github.com/iamtelescope/telescope/blob/main/server/cmd/telescope/migrate.go). `00001_initial_schema.sql` is the schema of the first release; a released migration is never edited or renumbered, since deployed goose state depends on it.

## Release

A release is started by hand, and by nothing else: on the Actions tab, run
[`.github/workflows/release.yml`](https://github.com/iamtelescope/telescope/blob/main/.github/workflows/release.yml)
with the version. A tag, a push and a merge release nothing. A stable version,
`X.Y.Z`, must be run on `main`; a pre-release, `X.Y.Z-rc.1`, may be run on any
branch, so a version can be tried before `main`, the README and the docs site
change. Nothing in the tree is edited for it: the version is what was typed.

One thing is done by hand before a stable version: in
[`changelog.md`](https://github.com/iamtelescope/telescope/blob/main/docs/src/content/docs/changelog.md)
the entry `## Unreleased` gets its date as the heading and the line
`Version: **X.Y.Z**`, like the entries under it.

The workflow first refuses what it must not release: a version that is not
SemVer, a version that has a tag already, a stable version on a branch other
than `main`, a version with no entry in the changelog. Then it does these
things, each only if the one before passed:

1. Runs the jobs of `ci.yml` on the commit it releases.
2. Builds the image for `linux/amd64` and `linux/arm64` with `VERSION` and
   `COMMIT`, and pushes `ghcr.io/iamtelescope/telescope:X.Y.Z`. A version
   without a `-suffix` also moves `latest`.
3. Packages `helm/` with `--version X.Y.Z --app-version X.Y.Z` and pushes it
   to `oci://ghcr.io/iamtelescope/charts`. `Chart.yaml` in the tree keeps the
   placeholders `0.0.0-dev` and `latest`.
4. Builds the binary for Linux and macOS, `amd64` and `arm64`, each into an
   archive `telescope-X.Y.Z-<os>-<arch>.tar.gz` with `bin/telescope` and
   `migrations/` next to it, and a file of SHA-256 checksums.
5. Builds `telescopectl` with the same version: an archive for Linux, macOS
   and Windows, `amd64` and `arm64` (`telescopectl-X.Y.Z-<os>-<arch>.tar.gz`,
   `.zip` for Windows), a `.deb` and an `.rpm` for Linux made by nfpm from
   [`cli/nfpm.yaml`](https://github.com/iamtelescope/telescope/blob/main/cli/nfpm.yaml),
   and a file of their SHA-256 checksums. The packages are not signed: they
   are files of the release, not a package repository. The Linux binaries go
   into the image `ghcr.io/iamtelescope/telescopectl:X.Y.Z`
   ([`cli/Dockerfile`](https://github.com/iamtelescope/telescope/blob/main/cli/Dockerfile)),
   so the image holds the same binary as the archive. `go install` is not a
   way to get `telescopectl`: `cli/go.mod` takes `api/` from the tree with
   `replace`.
6. For a stable version only, publishes the documentation site: it calls
   [`.github/workflows/docs.yml`](https://github.com/iamtelescope/telescope/blob/main/.github/workflows/docs.yml),
   which builds `docs/` into two images. `ghcr.io/iamtelescope/docs/telescope`
   has no analytics at all. `docs/telescope-private` is the same pages with the
   Google Analytics tag, and is the image the site runs; the measurement id
   comes from the repository variable `DOCS_GA_MEASUREMENT_ID`.
7. Makes the tags `vX.Y.Z` and `api/vX.Y.Z` (the second is what
   `go get github.com/iamtelescope/telescope/api@vX.Y.Z` reads) and creates the
   GitHub release with the archives attached. The tags come last, so a release
   that failed on the way can be run again with the same version. The text of
   the release is the entry of the version in the changelog
   ([`.github/scripts/release-notes.mjs`](https://github.com/iamtelescope/telescope/blob/main/.github/scripts/release-notes.mjs)
   writes it the way GitHub renders it), then how to pull the image and
   install the chart. A version with a `-suffix` is a pre-release: it takes
   the entry `Unreleased`, is not marked as the latest, and points to the
   documentation in the tree at the tag, because the docs site describes the
   latest stable version.
8. For a stable version only, writes the Homebrew formula of `telescopectl`
   ([`.github/scripts/homebrew-formula.mjs`](https://github.com/iamtelescope/telescope/blob/main/.github/scripts/homebrew-formula.mjs),
   from the checksums of the archives) to `Formula/telescopectl.rb` in
   `iamtelescope/homebrew-tap`. It pushes with the deploy key in the secret
   `HOMEBREW_TAP_DEPLOY_KEY`, which can write to that repository only, and
   fails if the secret is not set.

Nothing else publishes the site: not a push to `main`, not a pre-release. To
correct a page between two releases, start `docs.yml` by hand from the Actions
tab.

So the binary (`telescope version`), the image tag, the chart version and its
`appVersion` are one value from one place. The chart goes after the image, so
no chart names an image that cannot be pulled.

The first two stages of the `Dockerfile` run on the platform of the build
machine and cross-compile (`GOOS`/`GOARCH` from BuildKit's `TARGETOS` and
`TARGETARCH`); only the last stage runs under emulation for `arm64`.

## What's NOT here

- **Stripped local binaries**. `make build` is for dev and keeps symbols; the `Dockerfile` builds with `-trimpath -ldflags="-s -w"` and stamps version + commit.
- **`go generate`**. It is not used. The generated files in the tree come from two make targets, and both results are committed: `make proto` (buf, the gRPC code in `api/gen/go`) and `make login-template` (the auth pages).
