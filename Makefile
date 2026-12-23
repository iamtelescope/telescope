.PHONY: help test-e2e-kind test-e2e-starrocks run-ui build-ui typecheck-ui test-ui fmt-ui fmt login-template \
        run-docs build-docs \
        run-server build-server build-release-server release-server migrate-up \
        test test-server test-server-unit test-integration-server test-api \
        test-db-up test-db-down docker-build-server \
        dev-db-up dev-db-down dev-db-destroy dev-db-reset connect-dev-db \
        dev-logs-up dev-logs-down dev-logs-reset dev-logs-status \
        dev-logs-logs connect-dev-logs \
        generate-encryption-key update-docs-screenshots \
        fmt-docs fmt-e2e test-e2e test-e2e-ui clean-e2e proto lint-proto \
        build-cli test-cli fmt-cli

# Get the absolute path to the project root
ROOT_DIR := $(shell pwd)

# Default ports
SERVER_PORT ?= 9899
UI_PORT ?= 5174

# Server URL for the UI dev proxy
BACKEND_URL = http://127.0.0.1:$(SERVER_PORT)

help:
	@echo "Available commands:"
	@echo "  make run-server                        - Run the Telescope server (config: dev/server-config.yaml)"
	@echo "  make run-ui [UI_PORT=5174]             - Run the UI dev server (proxies to :$(SERVER_PORT))"
	@echo "  make typecheck-ui                      - Typecheck the UI (tsc --noEmit)"
	@echo "  make test-ui                           - Unit tests for the UI (vitest)"
	@echo "  make test-e2e [WORKFLOW=...]           - Run every end-to-end pipeline (docker; builds the server image first)"
	@echo "    E2E_REPORT=short E2E_LOG=<file>      - Only print ok or err; the whole output goes to <file>"
	@echo "  make test-e2e-starrocks                - A StarRocks source on a real StarRocks (a 9 GB image)"
	@echo "  make test-e2e-ui                       - Same, with the axon web view"
	@echo "  make clean-e2e                         - Remove e2e task binaries and leftover docker resources"
	@echo "  make build-ui                          - Build the UI bundle (not embedded)"
	@echo "  make run-docs                          - Run the documentation site locally (astro dev)"
	@echo "  make build-docs                        - Build the documentation site"
	@echo "  make update-docs-screenshots           - Run the e2e suite and refresh reviewed docs screenshots"
	@echo "  make login-template                    - Regenerate the Gravity-styled auth pages (commit the result)"
	@echo "  make build-server                      - Build the server binary (placeholder UI)"
	@echo "  make build-release-server              - Build UI bundle + auth pages + server binary (everything embedded)"
	@echo "  make release-server                    - build-release-server, then run the resulting binary"
	@echo "  make dev-db-up                         - Start the persistent dev Postgres (localhost:5432, telescope/telescope)"
	@echo "  make dev-db-down                       - Stop the dev Postgres (data is kept)"
	@echo "  make dev-db-destroy                    - Stop the dev Postgres and delete its data volume"
	@echo "  make dev-db-reset                      - Delete the dev Postgres data, start it fresh and apply the migrations"
	@echo "  make connect-dev-db                    - Open a psql shell on the dev Postgres"
	@echo "  make dev-logs-up                       - Start ClickHouse + Vector streaming synthetic logs (localhost:8124)"
	@echo "  make dev-logs-status                   - Row count, severity mix and a sample of the stream"
	@echo "  make dev-logs-logs                     - Tail the Vector agent's output"
	@echo "  make dev-logs-down                     - Stop the log stack (data is kept)"
	@echo "  make dev-logs-reset                    - Stop the log stack and delete its data volume"
	@echo "  make connect-dev-logs                  - Open a clickhouse-client shell on the log database"
	@echo "  make generate-encryption-key           - Create the dev encryption key at dev/encryption-key if missing"
	@echo "  make migrate-up                        - Apply database migrations"
	@echo "  make proto                             - Format, lint and regenerate the public gRPC contract in api/ (needs buf)"
	@echo "  make test-api                          - Go client tests (api/client)"
	@echo "  make build-cli                         - Build telescopectl into cli/bin/telescopectl"
	@echo "  make test-cli                          - telescopectl tests (unit, structural, golden, testscript)"
	@echo "  make lint-proto                        - Check the contract against the AIP rules (api-linter, api/api-linter.yaml)"
	@echo "  make fmt                               - Format everything: server, cli, ui, docs and e2e"
	@echo "  make fmt-ui                            - Format the frontend only (prettier)"
	@echo "  make fmt-docs                          - Format the documentation only (prettier)"
	@echo "  make fmt-e2e                           - Format the e2e suite only (gofmt + vet + prettier)"
	@echo "  make test                              - Everything: server suites + UI typecheck and unit tests"
	@echo "  make test-server                       - Unit tests + postgres integration suite (docker)"
	@echo "  make docker-build-server               - Build the Docker image (telescope-server:dev)"

# The public API contract. Generated Go code is committed, so a plain server
# build needs no buf; the plugins are pinned as tools in api/go.mod.
proto: lint-proto
	cd api && buf format -w
	cd api && buf lint
	cd api && buf generate

# api-linter reads the imports (googleapis) from a buf image, so the only
# tool a developer needs is still buf; the linter is pinned in api/go.mod.
lint-proto:
	cd api && buf build -o .api-linter-image.binpb
	cd api && go tool api-linter --set-exit-status --config api-linter.yaml \
		-I proto --descriptor-set-in .api-linter-image.binpb \
		$$(cd proto && find telescope -name '*.proto' | sort); \
		status=$$?; rm -f .api-linter-image.binpb; exit $$status

run-ui:
	@echo "Starting the UI on port $(UI_PORT) with server proxy at $(BACKEND_URL)..."
	cd ui && \
	VITE_BACKEND_URL=$(BACKEND_URL) VITE_UI_PORT=$(UI_PORT) npm run dev

# `make build-server` embeds whatever is already in the embed dir, so nothing
# in the fast build path typechecks ui -- this is the guard against it
# silently accumulating type errors.
# The frontend had no formatter for a long time and the conventions in
# CLAUDE.md were held by hand -- which is why running a bare `prettier` used to
# reformat unrelated code, with its own defaults instead of the project's.
# .prettierrc now encodes them.
fmt-ui:
	cd ui && npm run format

fmt-docs:
	cd docs && npm run format

fmt-e2e:
	$(MAKE) -C e2e fmt

# Every tree, so "format the repo" is one command rather than four people's
# habits.
fmt-cli:
	$(MAKE) -C cli fmt

fmt:
	$(MAKE) -C server fmt
	$(MAKE) fmt-cli
	$(MAKE) fmt-ui
	$(MAKE) fmt-docs
	$(MAKE) fmt-e2e

typecheck-ui:
	cd ui && npm run typecheck

test-ui:
	cd ui && npm test

build-ui:
	cd ui && npm run build

# The documentation site, moved in from the separate telescope-docs repository
# so a change and the documentation of it land together. Its own npm project --
# Astro, unrelated to the app's Vite build.
run-docs:
	cd docs && npm run dev

build-docs:
	cd docs && npm run build

# Runs the e2e suite and copies the screenshots it takes into
# docs/public/_assets. See the Screenshots section of e2e/README.md.
update-docs-screenshots:
	$(MAKE) -C e2e update-docs-screenshots

# The end-to-end suite: real containers driven by the axon runner, so it builds
# the server image first and takes minutes rather than seconds. Runs every
# pipeline (full, ui-journey, shutdown, oidc-mapping, terraform); WORKFLOW=workflows/<one>.yaml runs
# just that one. Pass runner flags via FLAGS. SKIP_SERVER_BUILD=1 reuses the
# image you already built.
#
# E2E_REPORT=short writes the whole run, stdout and stderr, to the file named
# by E2E_LOG and prints one line: "e2e: ok" or "e2e: err", with the pipeline
# that failed. For a caller that wants the result without the output, such as
# an agent that reads the log only when the run fails:
#
#   E2E_REPORT=short E2E_LOG=/tmp/e2e.log make test-e2e
E2E_REPORT ?= full

define e2e_run
	@if [ "$(E2E_REPORT)" = "short" ]; then \
		if [ -z "$(E2E_LOG)" ]; then echo "E2E_REPORT=short needs E2E_LOG=<file> for the run's output"; exit 2; fi; \
		mkdir -p "$$(dirname "$(E2E_LOG)")"; \
		if $(MAKE) -C e2e $(1) > "$(E2E_LOG)" 2>&1; then \
			echo "e2e: ok (log: $(E2E_LOG))"; \
		else \
			failed=$$(grep '^==> ' "$(E2E_LOG)" | tail -n 1 | cut -c5-); \
			echo "e2e: err$${failed:+ in $$failed} (log: $(E2E_LOG))"; \
			exit 1; \
		fi; \
	elif [ "$(E2E_REPORT)" = "full" ]; then \
		$(MAKE) -C e2e $(1); \
	else \
		echo "E2E_REPORT must be full or short, not $(E2E_REPORT)"; exit 2; \
	fi
endef

test-e2e:
	$(call e2e_run,run)

# Telescope in a kind cluster through its Helm chart: reads the cluster's own
# logs, then a helm upgrade under load must not fail a single call. Separate
# from test-e2e: slow, and needs kind, kubectl and helm. SKIP_SERVER_BUILD=1
# reuses the image you already built.
test-e2e-kind:
	$(call e2e_run,run-kind)

# A StarRocks source on a real StarRocks: rows, filters, histogram, the timeout
# of a source, a caller that leaves, the budget of bytes. Separate from
# test-e2e: the StarRocks image is about 9 GB and holds about 2 GB of memory.
# SKIP_SERVER_BUILD=1 reuses the image you already built.
test-e2e-starrocks:
	$(call e2e_run,run-starrocks)

# The same run with the axon web view alongside the console output.
test-e2e-ui:
	$(MAKE) -C e2e run-ui

# Remove built task binaries and any containers, networks and volumes the suite
# created.
clean-e2e:
	$(MAKE) -C e2e clean

# Regenerates every server-rendered auth page (login, logout, signup and
# signup_disabled) in server/internal/auth/templates/ by prerendering the
# Gravity pages to static HTML. The OUTPUT IS COMMITTED, so the Go build never
# needs node -- run this only after changing ui/src/login/ or upgrading
# @gravity-ui/uikit, then commit the regenerated templates.
login-template:
	$(MAKE) -C server auth-templates

# ----------------------------------------------------------------------------
# Server targets — forward to server/Makefile so the server can be driven
# from the project root.
# ----------------------------------------------------------------------------

build-server:
	$(MAKE) -C server build

run-server:
	$(MAKE) -C server run

migrate-up:
	$(MAKE) -C server migrate-up

# Persistent dev Postgres (dev/docker-compose-dev.yml) — matches the
# credentials in dev/server-config.yaml. Data survives dev-db-down;
# dev-db-destroy drops the volume; dev-db-reset drops it, starts it again
# and migrates.
dev-db-up:
	$(MAKE) -C server dev-db-up

dev-db-down:
	$(MAKE) -C server dev-db-down

dev-db-destroy:
	$(MAKE) -C server dev-db-destroy

dev-db-reset:
	$(MAKE) -C server dev-db-reset

connect-dev-db:
	$(MAKE) -C server connect-dev-db

# ----------------------------------------------------------------------------
# Local log stream (dev/docker-compose-logs.yml)
#
# ClickHouse + a Vector agent writing synthetic OTel logs continuously, so the
# explorer can be worked on against moving data. Optional and heavier than the
# dev Postgres, hence its own compose file and targets.
# ----------------------------------------------------------------------------

LOGS_COMPOSE = docker compose -f dev/docker-compose-logs.yml
CH_QUERY = $(LOGS_COMPOSE) exec -T clickhouse clickhouse-client --query

dev-logs-up:
	$(LOGS_COMPOSE) up -d
	@echo "Waiting for ClickHouse..."
	@for i in $$(seq 1 45); do \
		$(CH_QUERY) "SELECT 1" >/dev/null 2>&1 && break; \
		sleep 1; \
	done
	@echo "Waiting for the first rows from Vector..."
	@for i in $$(seq 1 45); do \
		n=$$($(CH_QUERY) "SELECT count() FROM logs.otel_logs" 2>/dev/null || echo 0); \
		[ "$$n" -gt 0 ] 2>/dev/null && echo "streaming ($$n rows)" && exit 0; \
		sleep 1; \
	done; \
	echo "No rows yet — check 'make dev-logs-logs'"; exit 1
	@echo ""
	@echo "Point a Telescope ClickHouse connection at:"
	@echo "  host localhost  port $(or $(DEV_CH_HTTP_PORT),8124)  user telescope  password telescope"
	@echo "  database logs   table otel_logs"

dev-logs-down:
	$(LOGS_COMPOSE) down

# Drops the data volume — the next dev-logs-up replays init.sql into an
# empty database.
dev-logs-reset:
	$(LOGS_COMPOSE) down -v

# Row count, ingest rate and a sample, to confirm the stream is alive.
dev-logs-status:
	@$(CH_QUERY) "SELECT count() AS rows, min(Timestamp) AS oldest, max(Timestamp) AS newest FROM logs.otel_logs FORMAT Vertical"
	@$(CH_QUERY) "SELECT SeverityText, count() AS n FROM logs.otel_logs GROUP BY SeverityText ORDER BY n DESC FORMAT PrettyCompactMonoBlock"
	@$(CH_QUERY) "SELECT Timestamp, SeverityText, ServiceName, Body FROM logs.otel_logs ORDER BY Timestamp DESC LIMIT 5 FORMAT PrettyCompactMonoBlock"

dev-logs-logs:
	$(LOGS_COMPOSE) logs --tail 50 vector

# Interactive clickhouse-client inside the container, so no local client is
# needed. One-off SQL: make connect-dev-logs CH_ARGS='--query "SELECT 1"'
connect-dev-logs:
	$(LOGS_COMPOSE) exec clickhouse clickhouse-client --database logs $(CH_ARGS)

# Creates the gitignored dev key at dev/encryption-key if it is missing.
# run-server and migrate-up depend on it, so the dev loop needs no env
# setup. Development only — production supplies the key from a secret store.
generate-encryption-key:
	@$(MAKE) -s --no-print-directory -C server generate-encryption-key

# Builds the UI bundle, copies it into the embed dir, then builds the
# Go binary. Use this for a binary that contains the real UI.
build-release-server:
	$(MAKE) -C server release

# build-release-server, then run the binary it produced -- a production-shaped
# server (real UI, real auth pages) in one command instead of a build then a
# separate run-server.
release-server:
	$(MAKE) -C server run-release

# Everything that can fail before a commit.
#
# The UI half is a typecheck (`tsc --noEmit`) and the vitest unit tests. The
# browser specs are a part of the e2e suite, not of this target.
#
# Server first: it is the half that catches real bugs, and it is the slower of
# the two, so a failure surfaces before npm has been asked to start.
test: test-server test-api test-cli typecheck-ui test-ui

test-server:
	$(MAKE) -C server test

# The Go client in api/client, against fake servers over bufconn.
test-api:
	cd api && go test -race ./...

build-cli:
	$(MAKE) -C cli build

test-cli:
	$(MAKE) -C cli test

# Fast inner loop — Go unit tests only, no integration suite.
test-server-unit:
	$(MAKE) -C server test-unit

# Builds the Docker image (UI bundle + static Go binary). The :dev tag is
# what e2e/workflows/full.yaml runs.
# VERSION/COMMIT reach the build as args -- the image cannot derive them, see
# the Dockerfile. `make docker-build-server VERSION=1.2.3` stamps a real
# one; the default marks the image as an unversioned dev build.
VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)

docker-build-server:
	docker build -t telescope-server:dev \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) .

# Run the integration tests against Postgres. Auto-starts the
# Postgres test container via the underlying `test-db-up` prereq;
# the container is left running afterwards (tear down with
# `make test-db-down`).
test-integration-server:
	$(MAKE) -C server test-integration

test-db-up:
	$(MAKE) -C server test-db-up

test-db-down:
	$(MAKE) -C server test-db-down
