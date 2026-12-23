.PHONY: generate load-up load run-kind run-starrocks build-tasks build-browser-image build-server-image run run-ui clean fmt update-docs-screenshots update-website-screenshots

# This suite is just task folders (tasks/) + pipelines (workflows/). It is run by
# the generic axon binary — there is no orchestration code here.

# Regenerate the per-task .pb.go from each task's task.proto.
generate:
	buf generate

# Build every task's src/ into a `task` binary in its folder. The axon runner
# execs these binaries; they must exist before a run.
build-tasks:
	@for d in tasks/*/src; do \
		name=$$(basename $$(dirname $$d)); \
		echo "build $$name"; \
		go build -o tasks/$$name/task ./tasks/$$name/src || exit 1; \
	done

# Build the task binaries, then run the pipelines with the axon runner, one
# after another: full.yaml is the suite, ui-journey.yaml the journey spec, which
# needs a server nobody has signed up to yet and so cannot share full.yaml's,
# shutdown.yaml sends the server SIGTERM and watches it drain and exit,
# oidc-mapping.yaml restarts the server on a changed group_mapping, and
# terraform.yaml runs the released Terraform provider against the server.
# All use the same container names and tear them down, so they run in series,
# and the first failure stops the run. Pick one with
# WORKFLOW=workflows/clickhouse.yaml and pass extra flags via FLAGS, e.g.
# `make run FLAGS="-serve"`.
# -workdir . keeps each task's per-run work dir under the repo (i.e. under $HOME),
# so the config file telescope_container writes there is on a path Docker Desktop
# shares for the bind-mount. The dirs are removed when the run finishes.
WORKFLOWS ?= workflows/full.yaml workflows/ui-journey.yaml workflows/shutdown.yaml workflows/oidc-mapping.yaml workflows/terraform.yaml
ifdef WORKFLOW
WORKFLOWS := $(WORKFLOW)
endif

# How axon is invoked. It is pinned as a tool in go.mod (so `go mod tidy`
# keeps its dependencies) and built from the module cache, where the web UI's
# dist/ is only a .gitkeep -- axon does not commit its build artifact -- so
# this axon has no UI to serve and -serve fails with
# "open index.html: file does not exist".
#
# Point AXON at a binary built from an axon checkout AFTER its `make ui` to get
# the web view:
#
#   make run-ui AXON=/usr/local/bin/axon
#
AXON ?= go tool axon

# The browser test image (Playwright + the runner + the specs). A prerequisite
# of every run rather than a manual step: the docker layer cache makes a no-op
# rebuild nearly free, and a stale image is the failure mode that costs the most
# time to recognise -- the suite fails against code you already fixed.
BROWSER_IMAGE ?= telescope-e2e-browser-tests:dev
build-browser-image:
	docker build -t $(BROWSER_IMAGE) browser

# The server image the suite runs against. Also a prerequisite, for the same
# reason: the SPA and the prerendered auth pages are EMBEDDED in the binary, so
# a UI fix that is not rebuilt is invisible here -- the suite reports a bug you
# already fixed, against a bundle you can no longer see the source of.
#
# Layer-cached, so an untouched tree costs seconds. Set SKIP_SERVER_BUILD=1 when
# you know it is current and want the fastest possible loop.
ifndef SKIP_SERVER_BUILD
SERVER_IMAGE_DEP = build-server-image
endif

build-server-image:
	$(MAKE) -C .. docker-build-server

run: build-tasks build-browser-image $(SERVER_IMAGE_DEP)
	@for w in $(WORKFLOWS); do \
		echo "==> $$w"; \
		$(AXON) -workflow $$w -workdir . $(FLAGS) || exit 1; \
	done

# Run with the web UI alongside the console table. The UI stays up for 30s
# after the run finishes (tweak with FLAGS="-serve-linger 2m", or -1s for
# until-Ctrl-C), then the process exits on its own.
run-ui: build-tasks build-browser-image $(SERVER_IMAGE_DEP)
	@for w in $(WORKFLOWS); do \
		echo "==> $$w"; \
		$(AXON) -workflow $$w -workdir . -serve $(FLAGS) || exit 1; \
	done

# Telescope in a kind cluster, installed with the Helm chart, reading the
# cluster's own logs and rolled out under load (workflows/kind.yaml). Kept out
# of `run`: it creates and deletes a cluster, takes minutes, and needs kind,
# kubectl and helm on the PATH. No browser, so no browser image.
run-kind: build-tasks $(SERVER_IMAGE_DEP)
	$(AXON) -workflow workflows/kind.yaml -workdir . $(FLAGS)

# A StarRocks source on a real StarRocks (workflows/starrocks.yaml). Kept out
# of `run`: the StarRocks image is about 9 GB and holds about 2 GB of memory
# while it runs. No browser, so no browser image.
run-starrocks: build-tasks $(SERVER_IMAGE_DEP)
	@echo "==> workflows/starrocks.yaml"
	$(AXON) -workflow workflows/starrocks.yaml -workdir . $(FLAGS)

# The load test: a measurement run by hand, not a part of `run`. `load-up`
# starts the stand (workflows/load.yaml: ClickHouse with the golden dump,
# Postgres, one Telescope) and leaves it up; `load` runs k6 against it from a
# container on the suite network; `clean` removes the stand.
#
#   make load-up
#   make load MODE=whoami MAX_RATE=2000
#   make load MODE=grpc MAX_RATE=300 RAMP_S=180
#   make load MODE=mixed
#   make clean
#
# MODE is whoami, grpc, mcp or mixed; the rate rises from 1 to MAX_RATE
# requests a second over RAMP_S seconds, and the run stops when the 95th
# percentile passes P95_MS or 5% of the requests fail. See load/load.js.
# k6 exits with 99 when a threshold stops the run, which is the expected end:
# the ceiling was found.
#
# Without more, all the load is one account and the source has no limit on
# queries at one time. To measure with the guardrails on:
#
#   make load MODE=grpc ACCOUNTS=20 PER_USER=2 SOURCE_MAX=20
#
# ACCOUNTS service accounts send the grpc and mcp requests in turn; PER_USER
# and SOURCE_MAX are max_concurrent_per_user and max_concurrent of the source.
# A request that a guardrail refuses is counted apart, not as a failure.
K6_IMAGE ?= grafana/k6:latest
MODE ?= whoami
MAX_RATE ?= 500
RAMP_S ?= 120
P95_MS ?= 1000

# DB_MAX_CONNS, when given to load-up, is database.pool.max_conns of the
# stand's Telescope; without it the server chooses (the number of CPUs).
#
# REPLICAS (1 to 4) starts that many Telescopes on the one Postgres and the
# one ClickHouse, to see what the replicas cost each other there. There is no
# balancer: k6 sends the requests to the replicas in turn. Give the same
# REPLICAS to load-up and to load.
load-up: build-tasks $(SERVER_IMAGE_DEP)
	E2E_DB_MAX_CONNS=$(DB_MAX_CONNS) E2E_REPLICAS=$(REPLICAS) $(AXON) -workflow workflows/load.yaml -workdir . $(FLAGS)

load:
	-docker run --rm --network $(PREFIX) -v $(CURDIR)/load:/load:ro \
		-e MODE=$(MODE) -e MAX_RATE=$(MAX_RATE) -e RAMP_S=$(RAMP_S) -e P95_MS=$(P95_MS) \
		-e ACCOUNTS=$(ACCOUNTS) -e PER_USER=$(PER_USER) -e SOURCE_MAX=$(SOURCE_MAX) -e REPLICAS=$(REPLICAS) \
		$(K6_IMAGE) run --quiet /load/load.js

# gofmt + vet the tasks, and prettier the Playwright specs. The specs are
# formatted with the UI's prettier because this tree's node_modules only ever
# exists inside the Playwright container -- prettier still reads the config
# next to the specs (browser/.prettierrc), so the result matches the rest of
# the repo either way.
fmt:
	gofmt -w .
	go vet ./...
	cd browser && ../../ui/node_modules/.bin/prettier --write .

# Remove built task binaries and any Docker resources the suite created. (On a
# failed run the engine reverts resource-creating tasks automatically; this is
# the explicit cleanup for a successful run or a partial/aborted one.)
PREFIX ?= telescope-e2e
clean:
	rm -f tasks/*/task
	rm -rf shots
	-docker rm -f $(PREFIX)-clickhouse $(PREFIX)-postgres $(PREFIX)-telescope $(PREFIX)-telescope-2 $(PREFIX)-telescope-3 $(PREFIX)-telescope-4 $(PREFIX)-keycloak $(PREFIX)-starrocks $(PREFIX)-docker-proxy $(PREFIX)-log-writer 2>/dev/null
	-docker network rm $(PREFIX) 2>/dev/null
	-kind delete cluster --name $(PREFIX) 2>/dev/null

# Regenerates the documentation screenshots (a full suite run -- see
# workflows/full.yaml, the shots task only runs after the smoke checks pass)
# and copies them into docs/public/_assets: the explorer ones into explorer/,
# the other pages into ui/. The whole explorer also goes to ../screenshots, as
# the picture of the README; screenshots/README.md shows the docs pictures.
#
# A name is in a list because a docs page shows it. Look at the diff before a
# commit: the pictures change with the interface.
DOCS_ASSETS_DIR = ../docs/public/_assets
DOCS_EXPLORER_SHOTS = controls timerange results visualization detailed saved_views scope diagnostics facets
DOCS_UI_SHOTS = connection_new connection source source_columns source_scope guardrails guardrails_override \
	access_control audit_log audit_event service_account mcp_connect mcp_consent \
	kubernetes_scope kubernetes_status

update-docs-screenshots: run
	@for pair in $(addprefix explorer/,$(DOCS_EXPLORER_SHOTS)) $(addprefix ui/,$(DOCS_UI_SHOTS)); do \
		name=$${pair##*/}; \
		for theme in light dark; do \
			f="$${name}_$${theme}.png"; \
			test -f shots/$$f || { echo "missing shots/$$f"; exit 1; }; \
			cp shots/$$f $(DOCS_ASSETS_DIR)/$${pair%/*}/$$f; \
			echo "updated $(DOCS_ASSETS_DIR)/$${pair%/*}/$$f"; \
		done; \
	done
	@cp shots/explorer_light.png ../screenshots/main.png
	@cp shots/explorer_dark.png ../screenshots/main_dark.png
	@echo "updated ../screenshots/main.png and main_dark.png (the picture of the README)"
	@echo "Review the diff (git diff --stat $(DOCS_ASSETS_DIR) ../screenshots) before committing."

# The same idea for the marketing site, which lives in its own repository and
# uses its own names and framings -- see the "Website shots" section of
# browser/specs/shots.spec.ts.
#
# WEBSITE_DIR is overridable because the checkout is not guaranteed to sit
# beside this one:
#
#   make update-website-screenshots WEBSITE_DIR=~/src/website-telescope
#
WEBSITE_DIR ?= ../../website-telescope
WEBSITE_ASSETS_DIR = $(WEBSITE_DIR)/public
WEBSITE_SHOTS = explorer facets_selected

update-website-screenshots: run
	@test -d "$(WEBSITE_ASSETS_DIR)" || { \
		echo "no such directory: $(WEBSITE_ASSETS_DIR)"; \
		echo "pass WEBSITE_DIR=/path/to/website-telescope"; \
		exit 1; \
	}
	@for name in $(WEBSITE_SHOTS); do \
		for theme in light dark; do \
			f="$${name}_$${theme}.png"; \
			test -f shots/$$f || { echo "missing shots/$$f"; exit 1; }; \
			cp shots/$$f $(WEBSITE_ASSETS_DIR)/$$f; \
			echo "updated $(WEBSITE_ASSETS_DIR)/$$f"; \
		done; \
	done
	@echo "Review the diff (git -C $(WEBSITE_DIR) diff --stat public) before committing."
