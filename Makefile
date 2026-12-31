# capsa — build, test and run. `make help` lists the targets.
#
# Everything runs with GOWORK=off: the module builds on its own, as in CI.
# Tests need a store server: DATABASE_URL names a server that already runs,
# PG_BIN a binary of one's own, PG_IMAGE an image (the capsa-pg image
# when none is named). Without one of them the tests that need a server skip
# themselves.
#   make test DATABASE_URL=postgres://capsa:test@127.0.0.1:5432/capsa_test

BINARY     := bin/capsa
GO         := go
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS    := -ldflags "-s -w -X main.version=$(VERSION) -X github.com/svetlovtech/capsa.Version=$(VERSION)"
GOLANGCI   := golangci-lint
# The database image the compose file pins, by its digest: `make setup` pulls it.
DB_IMAGE   := $(shell sed -n 's|.*image: \(ghcr.io/svetlovtech/capsa-pg@sha256:[0-9a-f]*\).*|\1|p' docker-compose.yml)
# Coverage floor of `make coverage-gate`, the same as CI.
COVERAGE_MIN := 70

# Test and smoke settings pass through to the tools: `make test PG_BIN=…`.
export DATABASE_URL PG_BIN PG_IMAGE
export SMOKE_DATABASE_URL SMOKE_DATABASE_IMAGE
export GOWORK := off

.DEFAULT_GOAL := build
.PHONY: help setup build test test-race coverage-gate cover lint fmt vet fuzz tidy smoke load run \
         image up down clean

## setup: ready a fresh clone — download the modules, pull the database image the compose file pins, build the binary
setup:
	@test -n "$(DB_IMAGE)" || { echo "no capsa-pg image pinned by digest in docker-compose.yml" >&2; exit 1; }
	$(GO) mod download
	docker pull $(DB_IMAGE)
	$(MAKE) build

## build: build bin/capsa with the version from git
build:
	$(GO) build $(LDFLAGS) -o $(BINARY) ./cmd/capsa

## test: unit and server tests (DATABASE_URL, PG_BIN or PG_IMAGE, from the environment)
test:
	@test -n "$(DATABASE_URL)$(PG_BIN)$(PG_IMAGE)" || echo "No store server is set (DATABASE_URL, PG_BIN or PG_IMAGE): the tests that need a server will skip themselves" >&2
	$(GO) test -count=1 -coverprofile=coverage.out ./...

## test-race: the CI gate — race detector, shuffled order, no cache
test-race:
	@test -n "$(DATABASE_URL)$(PG_BIN)$(PG_IMAGE)" || echo "No store server is set (DATABASE_URL, PG_BIN or PG_IMAGE): the tests that need a server will skip themselves" >&2
	$(GO) test -race -shuffle=on -count=1 -coverpkg=./... -coverprofile=coverage.out ./...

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

## fuzz: every fuzz target of okf, 20 seconds each, under the race detector (CI runs the same list)
fuzz:
	@targets=$$(grep -h -o '^func Fuzz[A-Za-z0-9_]*' okf/*_test.go | sed 's/^func //' | sort); \
	n=0; \
	for target in $$targets; do \
		echo "fuzz $$target (20 s)"; \
		$(GO) test -race -run '^$$' -fuzz "^$$target$$" -fuzztime 20s -fuzzminimizetime 10s ./okf/ || exit $$?; \
		n=$$((n + 1)); \
	done; \
	echo "fuzz: $$n targets of okf, 20 s each, no crash"

## tidy: go mod tidy, failing when go.mod or go.sum change
tidy:
	$(GO) mod tidy
	git diff --exit-code go.mod go.sum

## smoke: end-to-end smoke test (builds the binary first; see scripts/smoke.sh)
smoke: build
	CAPSA_BIN=$(CURDIR)/$(BINARY) scripts/smoke.sh

## load: the load of /mcp — k6 in its image, pinned by digest, over the profiles of the tokens (builds first; see scripts/load.sh)
##   make load READER_VUS=5 CURATOR_VUS=0 DURATION=2m | CAPSA_SERVER_URL=… K6_TOKEN=… make load
load: build
	CAPSA_BIN=$(CURDIR)/$(BINARY) LOAD_SUMMARY=$(CURDIR)/bin/load-summary.json scripts/load.sh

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
