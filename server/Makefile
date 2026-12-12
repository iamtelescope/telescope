.PHONY: build release run run-release test test-unit test-integration \
        test-coverage test-db-up test-db-down fmt ui clean-ui auth-templates migrate-up \
        get-gotestsum dev-db-up dev-db-down dev-db-destroy dev-db-reset connect-dev-db \
        generate-encryption-key dev-key

# Tooling -------------------------------------------------------------------
#
# The binary is pure Go (postgres via pgx, no C in the tree), and the
# Dockerfile already builds it with CGO_ENABLED=0. Defaulting it here too
# keeps local builds identical to the shipped one and drops the dependency on
# a working C toolchain -- an Intel Go under Rosetta on an arm64 Mac otherwise
# fails in runtime/cgo asking xcrun for an x86_64 clang that no longer ships.
# `?=` so an explicit CGO_ENABLED=1 in the environment still wins.
#
# It applies to test runs too: client_golang reads process memory on macOS
# only through cgo, so process_resident_memory_bytes is absent from /metrics
# here while Linux (what ships) has it. TestMetrics_PublicAndExposesGoRuntime
# requires it on linux only for that reason.
export CGO_ENABLED ?= 0

# What `telescope version` reports. Passed in rather than derived: the release
# flow decides what a build is called, and a Docker build could not derive it
# anyway -- .dockerignore excludes .git, so there is no repository inside the
# builder. The default says plainly that this is not a release.
VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
VERSION_PKG := github.com/iamtelescope/telescope/internal/version
LDFLAGS     := -X $(VERSION_PKG).Version=$(VERSION) -X $(VERSION_PKG).Commit=$(COMMIT)

# Test runs go through `gotestsum` for nicer per-test output + a
# failed-tests-last summary block. The binary lives in the
# project-local bin/ (gitignored) so it doesn't pollute $GOBIN and
# can be pinned per-checkout.
LOCALBIN          ?= $(shell pwd)/bin
GOTESTSUM         ?= $(LOCALBIN)/gotestsum
GOTESTSUM_VERSION ?= latest
GOTESTSUM_FORMAT  ?= testname
# GO_TEST_FLAGS is forwarded to `go test`; override at the CLI to
# pin a single package or pass `-run`/`-count=1`. `-v` is paired
# with the testname formatter so individual test names render.
export GO_TEST_FLAGS ?= -v

# build compiles only the Go binary. The embedded UI bundle is whatever
# is currently in internal/web/ui/dist/ — placeholder.html alone on a
# clean checkout, the last `make ui` output otherwise. Backend dev
# loops don't pay the npm cost.
build:
	go build -ldflags="$(LDFLAGS)" -o bin/telescope ./cmd/telescope

# release rebuilds everything the binary embeds -- the SPA bundle and the
# server-rendered auth pages -- and then the binary. Nothing it ships is
# left over from a previous checkout state.
release: ui auth-templates build

# auth-templates prerenders login, logout, signup and signup_disabled from
# ui/src/login into internal/auth/templates/.
#
# The output is COMMITTED so plain `build` needs no node, and `release`
# regenerates it so a shipped binary can never carry stale pages. A diff here
# after a release build is real: it means the committed templates were behind
# ui/src/login (or @gravity-ui/uikit moved) -- review it and commit it.
auth-templates:
	cd ../ui && npx vite build --config vite.login.config.ts && node login-dist/render.mjs

# ui rebuilds the React/Gravity bundle and copies it into the embed directory.
#
# Vite is configured to emit assets into static/ (ui/vite.config.ts),
# which is the layout the Go handler serves.
ui: clean-ui
	cd ../ui && npm run build
	mkdir -p internal/web/ui/dist
	cp -R ../ui/dist/. internal/web/ui/dist/
	find internal/web/ui/dist -name '*.map' -delete

# clean-ui removes everything at the top level of the embed dir except
# the version-tracked placeholder.html and .gitkeep. Running it on its own
# returns the tree to the state of a clean checkout.
clean-ui:
	find internal/web/ui/dist -mindepth 1 -maxdepth 1 \
		! -name placeholder.html \
		! -name .gitkeep \
		-exec rm -rf {} +

# Dev database ---------------------------------------------------------------
#
# Persistent Postgres for the local dev loop, managed by
# ../dev/docker-compose-dev.yml. Credentials match dev/server-config.yaml;
# data lives in a named volume so it survives `dev-db-down`. The
# password is exported into `run`/`migrate-up` below so a fresh checkout
# needs no manual env setup — an already-set TELESCOPE_DB_PASSWORD wins.

DEV_DB_PORT     ?= 5432
DEV_DB_USER     ?= telescope
DEV_DB_NAME     ?= telescope
export TELESCOPE_DB_PASSWORD ?= telescope

DEV_COMPOSE = DEV_DB_PORT=$(DEV_DB_PORT) docker compose -f ../dev/docker-compose-dev.yml

dev-db-up:
	$(DEV_COMPOSE) up -d
	@echo "Waiting for Postgres to accept connections..."
	@for i in 1 2 3 4 5 6 7 8 9 10; do \
		$(DEV_COMPOSE) exec -T postgres-dev pg_isready -U $(DEV_DB_USER) -d $(DEV_DB_NAME) >/dev/null 2>&1 && echo "ready" && exit 0; \
		sleep 1; \
	done; \
	echo "ERROR: Postgres did not become ready in 10 s" && exit 1

dev-db-down:
	$(DEV_COMPOSE) down

# Stops the dev Postgres and destroys its data volume, nothing more.
dev-db-destroy:
	$(DEV_COMPOSE) down -v

# Destroys the data volume, starts a fresh dev Postgres and applies the
# migrations: an empty database on the current schema.
dev-db-reset:
	$(MAKE) dev-db-destroy
	$(MAKE) dev-db-up
	$(MAKE) migrate-up

# Opens an interactive psql session inside the dev DB container, so no
# local psql client is needed. Pass one-off SQL with
# `make connect-dev-db PSQL_ARGS='-c "select 1"'`.
PSQL_ARGS ?=

connect-dev-db:
	$(DEV_COMPOSE) exec postgres-dev psql -U $(DEV_DB_USER) -d $(DEV_DB_NAME) $(PSQL_ARGS)

# Dev encryption key -------------------------------------------------------
#
# Local dev keeps its key in a gitignored file so the dev loop needs no
# manual env setup. This is a DEVELOPMENT convenience only — production
# supplies TELESCOPE_ENCRYPTION_KEY from a real secret store.
#
# `dev-key` is idempotent: it generates the file only when missing, so
# re-running it never orphans already-encrypted dev rows. Delete the
# file to rotate.
DEV_ENCRYPTION_KEY_FILE ?= ../dev/encryption-key

dev-key:
	@if [ ! -s "$(DEV_ENCRYPTION_KEY_FILE)" ]; then \
		go run ./cmd/telescope secrets generate-key > "$(DEV_ENCRYPTION_KEY_FILE)"; \
		echo "generated dev encryption key -> $(DEV_ENCRYPTION_KEY_FILE)"; \
	fi

generate-encryption-key: dev-key
	@echo "dev encryption key: $(DEV_ENCRYPTION_KEY_FILE)"
	@echo "(delete the file and re-run to rotate; production uses \`telescope secrets generate-key\`)"

run: build dev-key
	TELESCOPE_CONFIG_FILE=../dev/server-config.yaml \
	TELESCOPE_ENCRYPTION_KEY="$$(cat $(DEV_ENCRYPTION_KEY_FILE))" \
	./bin/telescope serve

# Same as `run`, but against a `release` build -- the real UI bundle and auth
# pages, not the placeholder. For checking a production-shaped binary
# locally without a separate build-then-run step.
run-release: release dev-key
	TELESCOPE_CONFIG_FILE=../dev/server-config.yaml \
	TELESCOPE_ENCRYPTION_KEY="$$(cat $(DEV_ENCRYPTION_KEY_FILE))" \
	./bin/telescope serve

# test is the default coverage target: unit tests + the integration
# suite against the compose-managed Postgres (auto-started via
# `test-db-up`; docker required).
test: test-unit test-integration

# test-unit is the absolute-fastest inner loop: no integration suite,
# no DB, no docker. Use this when iterating on a non-storage change.
test-unit: get-gotestsum
	$(GOTESTSUM) --format $(GOTESTSUM_FORMAT) -- $(GO_TEST_FLAGS) ./internal/... ./cmd/...

# Integration test targets ---------------------------------------------------
#
# The suite runs against the compose-managed Postgres test DB.

TEST_DB_HOST     ?= 127.0.0.1
TEST_DB_PORT     ?= 54329
TEST_DB_USER     ?= telescope_test
TEST_DB_PASSWORD ?= test
TEST_DB_NAME     ?= telescope_test

# `test-integration` depends on `test-db-up` so a fresh checkout can
# `make test-integration` without first remembering to spin the
# Postgres container by hand. `test-db-up` is idempotent
# (docker-compose up -d + pg_isready loop), so re-runs pay only the
# ~1s readiness check. The container is left running for fast
# subsequent runs; tear down with `make test-db-down` when you're
# done.
test-integration: test-db-up get-gotestsum
	@echo "==> integration tests :: postgres"
	TEST_DB_HOST=$(TEST_DB_HOST) \
	TEST_DB_PORT=$(TEST_DB_PORT) \
	TEST_DB_USER=$(TEST_DB_USER) \
	TEST_DB_PASSWORD=$(TEST_DB_PASSWORD) \
	TEST_DB_NAME=$(TEST_DB_NAME) \
	$(GOTESTSUM) --format $(GOTESTSUM_FORMAT) -- -race $(GO_TEST_FLAGS) ./...

test-coverage: get-gotestsum
	$(GOTESTSUM) --format $(GOTESTSUM_FORMAT) -- $(GO_TEST_FLAGS) -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -20

test-db-up:
	docker compose -f ../dev/docker-compose-test.yml up -d
	@echo "Waiting for Postgres to accept connections..."
	@for i in 1 2 3 4 5 6 7 8 9 10; do \
		docker compose -f ../dev/docker-compose-test.yml exec -T postgres-test pg_isready -U $(TEST_DB_USER) -d $(TEST_DB_NAME) >/dev/null 2>&1 && echo "ready" && exit 0; \
		sleep 1; \
	done; \
	echo "ERROR: Postgres did not become ready in 10 s" && exit 1

test-db-down:
	docker compose -f ../dev/docker-compose-test.yml down -v

fmt:
	gofmt -w .
	go vet ./...

migrate-up: build dev-key
	TELESCOPE_CONFIG_FILE=../dev/server-config.yaml \
	TELESCOPE_ENCRYPTION_KEY="$$(cat $(DEV_ENCRYPTION_KEY_FILE))" \
	./bin/telescope migrate up

# get-gotestsum lazily installs gotestsum into the project-local
# bin/ (gitignored). Re-runs are a noop once the binary exists —
# bump GOTESTSUM_VERSION + delete the binary to upgrade.
get-gotestsum:
	@if [ ! -x "$(GOTESTSUM)" ]; then \
		mkdir -p "$(LOCALBIN)"; \
		echo "==> installing gotestsum@$(GOTESTSUM_VERSION) -> $(GOTESTSUM)"; \
		GOBIN="$(LOCALBIN)" go install gotest.tools/gotestsum@$(GOTESTSUM_VERSION); \
	fi
