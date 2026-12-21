.PHONY: build test fmt

export CGO_ENABLED ?= 0

# The same version as the server: one release names both.
VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
VERSION_PKG := github.com/iamtelescope/telescope/cli/internal/version
LDFLAGS     := -X $(VERSION_PKG).Version=$(VERSION) -X $(VERSION_PKG).Commit=$(COMMIT)

build:
	go build -ldflags="$(LDFLAGS)" -o bin/telescopectl ./cmd/telescopectl

# Unit, structural and golden tests, and the testscript scripts that run the
# real binary against a fake gRPC server on loopback. TELESCOPE_UPDATE_GOLDEN=1
# rewrites the golden files of --help and schema.
test:
	go test -race ./...

fmt:
	gofmt -w .
	go vet ./...
