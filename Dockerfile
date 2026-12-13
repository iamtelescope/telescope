# Telescope — the Go server + embedded React UI.
#
# Build from the repo root (the context must span ui/ and server/):
#
#   docker build -t telescope .

# The first two stages produce files that do not depend on the machine that
# made them (a JS bundle, a cross-compiled Go binary), so they run on the build
# machine's own platform. Only the last stage is per target platform, which
# keeps a multi-platform build out of emulation for everything that is slow.
FROM --platform=$BUILDPLATFORM node:20 AS frontend

WORKDIR /opt/telescope/ui

COPY ui/package*.json ./
RUN npm ci

COPY ui/ .
RUN npm run build

# Mirrors `make release`'s auth-templates step, so the image and a local
# release build prerender the auth pages from the same source rather than the
# image trusting whatever HTML happened to be committed. The generator writes
# into the server tree and refuses to run if it is missing, hence the copy.
COPY server/internal/auth/templates /opt/telescope/server/internal/auth/templates
RUN npx vite build --config vite.login.config.ts && node login-dist/render.mjs


FROM --platform=$BUILDPLATFORM golang:1.26 AS build

WORKDIR /opt/telescope/server

# The public API module sits beside the server (`replace => ../api` in
# server/go.mod), so it has to be in place before the module graph resolves.
COPY api/ /opt/telescope/api/

# Module graph first so dependency downloads cache across source edits.
COPY server/go.mod server/go.sum ./
RUN go mod download

COPY server/ .

# Replicate `make release`'s ui step: the real bundle replaces the
# committed placeholder in the embed directory (a plain `go build`
# without this ships an index.html referencing chunks that don't
# exist), and source maps are dropped like the Makefile does.
COPY --from=frontend /opt/telescope/ui/dist/ internal/web/ui/dist/
RUN find internal/web/ui/dist -name '*.map' -delete

# The auth pages prerendered above, replacing the committed copies.
COPY --from=frontend /opt/telescope/server/internal/auth/templates/ internal/auth/templates/

# What `telescope version` reports. Build args rather than something derived
# here: .dockerignore excludes .git, so there is no repository to ask. An image
# built without them says "dev", which is the truth about an unversioned build.
ARG VERSION=dev
ARG COMMIT=unknown

# Set by BuildKit to the platform the image is for.
ARG TARGETOS
ARG TARGETARCH

# Pure-Go build: no cgo anywhere in the dependency tree, so a static
# binary works and keeps the runtime image glibc-agnostic.
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w \
      -X github.com/iamtelescope/telescope/internal/version.Version=${VERSION} \
      -X github.com/iamtelescope/telescope/internal/version.Commit=${COMMIT}" \
    -o /out/telescope ./cmd/telescope


FROM debian:bookworm-slim AS base

# ca-certificates: TLS to OIDC providers/GitHub/ClickHouse/StarRocks/Kubernetes.
# tzdata: user-facing time rendering in log queries.
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates tzdata && \
    rm -rf /var/lib/apt/lists/*

# Non-root runtime user.
RUN useradd --system --uid 10001 --create-home --home-dir /opt/telescope telescope

WORKDIR /opt/telescope

COPY --from=build /out/telescope /usr/local/bin/telescope
# Goose migrations resolve at <exe-dir>/../migrations/postgres, so
# /usr/local/migrations makes `telescope migrate up` work with no
# --migrations-dir flag.
COPY --from=build /opt/telescope/server/migrations /usr/local/migrations

USER telescope

# gin reads GIN_MODE at startup; without this the server logs a
# debug-mode warning and pays per-request debug formatting.
ENV GIN_MODE=release

# The gRPC API's default port (grpc.addr). The HTTP port has no default --
# http.addr is required in the config -- so it is not declared here.
EXPOSE 9900

# Config comes from TELESCOPE_CONFIG_FILE (mount the YAML and point
# the env var at it). `serve` is the default command; other
# subcommands override it, e.g.:
#   docker run ... <image> migrate up
#   docker run ... <image> user set-password <username>
ENTRYPOINT ["telescope"]
CMD ["serve"]
