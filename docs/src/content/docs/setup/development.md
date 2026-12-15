---
title: Development environment
description: Running Telescope from a source checkout
---

## Architecture

Telescope is one Go binary and one React application.

- **Server** — Go (gin, cobra, pgx), in `server/`. Serves the API, the
  prerendered login pages, and the frontend bundle.
- **Frontend** — React 19 with [Gravity UI](https://gravity-ui.com/), in `ui/`.
- **Database** — PostgreSQL, and only PostgreSQL.

A release build embeds the frontend bundle and the auth pages into the binary,
so what ships is a single static file with no runtime dependency on Node. In
development the two run separately: the Go server is a plain API, and Vite
serves the frontend and proxies to it.

Authentication is a session cookie issued by the server. The login, logout and
signup pages are rendered server-side rather than by the SPA, so a reader is
authenticated before any application code loads.

That is the shape in three paragraphs. How it is put together inside — the
layers and their import rules, what owns what, and the rules a change has to
respect — is [Server architecture](/development/architecture/server/).

## Prerequisites

- Go 1.26
- Node.js 26+ and npm 11+ (the version is in `.node-version`)
- Docker, for the development database

## Setup

```sh
# PostgreSQL on localhost:5432, credentials telescope/telescope/telescope.
# Data survives dev-db-down; dev-db-destroy drops the volume; dev-db-reset
# drops it, starts a fresh database and applies the migrations.
make dev-db-up

make migrate-up
```

Nothing else. The encryption key the server requires is created on first use at
`dev/encryption-key`, which is gitignored — `make generate-encryption-key`
creates it explicitly, and deleting the file rotates it.

## Running

Two terminals:

```sh
make run-server   # :9899, config from dev/server-config.yaml
make run-ui       # :5174, proxies to the server
```

Open [http://localhost:5174](http://localhost:5174). Everything the server owns
is proxied through the dev server, so the browser sees a single origin and the
session cookie needs no CORS handling.

The first account is created at `/signup`, and signup closes behind it.

## Checks

```sh
make test              # everything below
make test-server       # Go unit tests + the Postgres integration suite
make typecheck-ui      # tsc --noEmit
make test-ui           # vitest, unit tests only
make fmt               # gofmt + prettier
```

End-to-end tests live in `e2e/` and drive real containers through the axon DAG
runner; see the README there.

## Building

```sh
make build-server          # binary only, with whatever bundle is already embedded
make build-release-server  # rebuilds the UI bundle and the auth pages, then embeds both
make release-server        # build-release-server, then runs the resulting binary
```

`build-server` is the fast path and does **not** rebuild the frontend, which is
why `make test` typechecks it separately: a UI change that is not rebuilt is
invisible to a plain build.

The prerendered auth pages under `server/internal/auth/templates/` are committed,
so a plain build needs no Node at all. Regenerate them with `make
login-template` after changing `ui/src/login/`, and commit the result.

## Documentation

The site you are reading is in `docs/` — Astro with Starlight.

```sh
make run-docs      # local preview
make build-docs
```
