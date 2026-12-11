# capsa — build, test and run. `make help` lists the targets.
#
# Everything runs with GOWORK=off: the module builds on its own, as in CI.
# Tests need a store server. The store's tests on PostgreSQL: DATABASE_URL
# names a server that already runs, PG_BIN a binary of one's own, PG_IMAGE an
# image (the pinned capsa-db image when none is named). The graph's tests:
# HELIX_BIN or HELIX_URL. Without one of them the tests that need a server
# skip themselves.
#   make test DATABASE_URL=postgres://capsa:test@127.0.0.1:5432/capsa_test

BINARY     := bin/capsa
GO         := go
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS    := -ldflags "-s -w -X main.version=$(VERSION) -X github.com/svetlovtech/capsa.Version=$(VERSION)"
GOLANGCI   := golangci-lint
# Coverage floor of `make coverage-gate`, the same as CI.
COVERAGE_MIN := 70

# Test and smoke settings pass through to the tools: `make test PG_BIN=…`.
export HELIX_URL HELIX_BIN
export DATABASE_URL PG_BIN PG_IMAGE
export SMOKE_DATABASE_URL SMOKE_DATABASE_IMAGE
export GOWORK := off

.DEFAULT_GOAL := build
.PHONY: help build test test-race coverage-gate cover lint fmt vet tidy smoke run \
         image up down clean

## build: build bin/capsa with the version from git
build:
	$(GO) build $(LDFLAGS) -o $(BINARY) ./cmd/capsa

## test: unit and server tests (DATABASE_URL, PG_BIN or PG_IMAGE, or HELIX_URL or HELIX_BIN, from the environment)
test:
	@test -n "$(DATABASE_URL)$(PG_BIN)$(PG_IMAGE)" || test -n "$(HELIX_URL)$(HELIX_BIN)" || echo "No store server is set (DATABASE_URL, PG_BIN or PG_IMAGE; HELIX_URL or HELIX_BIN for the graph's tests): the tests that need a server will skip themselves" >&2
	$(GO) test -count=1 -coverprofile=coverage.out ./...

## test-race: the CI gate — race detector, shuffled order, no cache
test-race:
	@test -n "$(DATABASE_URL)$(PG_BIN)$(PG_IMAGE)" || test -n "$(HELIX_URL)$(HELIX_BIN)" || echo "No store server is set (DATABASE_URL, PG_BIN or PG_IMAGE; HELIX_URL or HELIX_BIN for the graph's tests): the tests that need a server will skip themselves" >&2
	$(GO) test -race -shuffle=on -count=1 -coverprofile=coverage.out ./...

## coverage-gate: the CI gate in one target — test-race, then fail below $(COVERAGE_MIN)%
coverage-gate: test-race
	@total=$$($(GO) tool cover -func=coverage.out | awk '/^total:/ { sub(/%/, "", $$3); print $$3 }'); \
	echo "total coverage: $${total}%"; \
	awk -v t="$$total" -v min="$(COVERAGE_MIN)" 'BEGIN { if (t < min) { printf "coverage %s%% is below the %s%% gate\n", t, min; exit 1 } }'

## cover: the suite with a coverage profile, then the coverage of every package and the total
cover: test-race
	@awk 'NR > 1 { pkg = $$1; sub(/\/[^\/]*\.go:.*/, "", pkg); stmts[pkg] += $$2; if ($$3 > 0) hit[pkg] += $$2; all += $$2; if ($$3 > 0) done += $$2 } \
		END { for (pkg in stmts) printf "%6.1f%%  %s\n", 100 * hit[pkg] / stmts[pkg], pkg; printf "%6.1f%%  total\n", 100 * done / all }' coverage.out | sort -k2

## lint: golangci-lint with the repo's .golangci.yml
lint:
	$(GOLANGCI) run ./...

## fmt: gofmt + goimports through golangci-lint (the formatters of .golangci.yml)
fmt:
	$(GOLANGCI) fmt ./...

## vet: go vet
vet:
	$(GO) vet ./...

## tidy: go mod tidy, failing when go.mod or go.sum change
tidy:
	$(GO) mod tidy
	git diff --exit-code go.mod go.sum

## smoke: end-to-end smoke test (builds the binary first; see scripts/smoke.sh)
smoke: build
	CAPSA_BIN=$(CURDIR)/$(BINARY) scripts/smoke.sh

## run: build and start the server (CAPSA_* settings from the environment or .env)
run: build
	./$(BINARY) serve

## image: build the Docker image locally (with the third-party notices)
image:
	scripts/thirdparty.sh --notices > THIRD-PARTY.md
	docker build --build-arg VERSION=$(VERSION) -t capsa:$(VERSION) .

## up: start capsa and its database with docker compose
up:
	docker compose up -d

## down: stop them (add -v to drop the data)
down:
	docker compose down

## clean: remove build and coverage artifacts
clean:
	rm -rf bin dist coverage.out coverage.html

## help: list the targets
help:
	@printf 'capsa make targets (VERSION=%s):\n\n' '$(VERSION)'
	@grep -E '^## [a-z-]+:' $(MAKEFILE_LIST) | sed 's/^## /  /' | awk -F: '{ printf "  %-16s %s\n", $$1, substr($$0, index($$0, ":") + 2) }'
