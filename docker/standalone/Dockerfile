# syntax=docker/dockerfile:1
# capsa-standalone: PostgreSQL and the server in one image — the shortest road
# to a running capsa, for a laptop, a demonstration and a branch's tests. A
# server that stays on the two-container way: the compose file.
#
#   docker build -f docker/standalone/Dockerfile -t capsa-standalone:local .
#   docker run -d --name capsa -p 127.0.0.1:8116:8116 \
#     -e POSTGRES_PASSWORD=… -v capsa-data:/var/lib/postgresql/data \
#     capsa-standalone:local
#
# The base is the database's image by the digest docker-compose.yml and
# scripts/smoke.sh pin (PostgreSQL 17 with pgvector and pg_textsearch); the
# three lines move together. The server's binary is built as Dockerfile builds
# it — the same stage and the same pin — and nothing else is added: no
# supervisor, no shell but the base's own, and the root certificates and the
# user the server runs as, the two additions: every HTTPS call the server
# makes verifies against them, and the build refuses an image without them.
# The entrypoint starts the two (docker/standalone-entrypoint.sh) — PostgreSQL
# as postgres, the server as its own user. The image holds no key and mounts
# no volume of its own: the cluster is the base's $PGDATA.

ARG GO_VERSION=1.27

# ---------------------------------------------------------------------------
# Builder, as Dockerfile's: --platform=$BUILDPLATFORM, so the build runs
# natively and cross-compiles (buildx sets TARGETOS/TARGETARCH).
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src

# Dependencies first: a source change does not invalidate the module download.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X github.com/svetlovtech/capsa.Version=${VERSION}" \
    -o /capsa ./cmd/capsa

# ---------------------------------------------------------------------------
# Runtime: the database's image. Its ENTRYPOINT (the PostgreSQL image's own)
# and its CMD are the entrypoint's to call, not the container's.
#
# The OCI labels describe the image. The workflow passes the version alone
# (the commit it builds); a plain `docker build` gets these, with `dev`.
# ---------------------------------------------------------------------------
FROM ghcr.io/svetlovtech/capsa-pg@sha256:c1b6c601b1d5aa64476d9f9f439f26125406e117710986ec35f267a2dbab3add

ARG VERSION=dev
ARG CAPSA_PG_DIGEST=sha256:c1b6c601b1d5aa64476d9f9f439f26125406e117710986ec35f267a2dbab3add

LABEL org.opencontainers.image.title="capsa-standalone" \
      org.opencontainers.image.description="A memory and knowledge base for AI agents in one container: PostgreSQL 17 with pgvector and pg_textsearch, and the capsa server over MCP." \
      org.opencontainers.image.source="https://github.com/svetlovtech/capsa" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.base.digest="${CAPSA_PG_DIGEST}" \
      org.opencontainers.image.base.name="ghcr.io/svetlovtech/capsa-pg"

# The user the server runs as. The entrypoint starts as root — it launches
# PostgreSQL through the base's own entrypoint, which drops to postgres for
# that process alone — and, the database up, the server as this user through
# gosu, the base's. No USER instruction: a container that runs as another
# user finds the cluster where its image left it. The user is above the
# system range, has no password and no login shell; its home is the server's
# — the server keeps its data under .config/capsa there — made here and
# owned by it. The entrypoint makes the home the user's again where a mount
# brought root's ownership.
RUN groupadd --gid 10001 capsa \
    && useradd --uid 10001 --gid capsa --home-dir /home/capsa --no-create-home \
        --shell /usr/sbin/nologin capsa \
    && install -d -o capsa -g capsa -m 0700 /home/capsa /home/capsa/.config /home/capsa/.config/capsa

# The root certificates. The base image holds the snakeoil pair alone in
# /etc/ssl/certs and no public root, so no HTTPS call verified: the embeddings
# endpoint was not reached, and a search fell back to the words. ssl-cert
# stays: PostgreSQL's own packages depend on it. The version is the base's
# distribution, never a pin: a new root, or one withdrawn, reaches the image
# as the distribution ships it, at every build.
# hadolint ignore=DL3008
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*

# The build refuses an image without the roots. The bundle holds about 150
# certificates as the base ships them; 100 is the floor — under it the store
# is a broken one. An empty or a missing bundle fails the build here.
RUN test -s /etc/ssl/certs/ca-certificates.crt \
    && test "$(grep -c 'BEGIN CERTIFICATE' /etc/ssl/certs/ca-certificates.crt)" -ge 100

# The third-party notices (scripts/thirdparty.sh --notices), when the
# checkout holds one: the release workflow generates it before the build. The
# glob copies nothing when a plain `docker build` runs without it.
COPY THIRD-PARTY.md* /usr/share/doc/capsa/
COPY --from=build /capsa /capsa
COPY --chmod=0755 docker/standalone-entrypoint.sh /usr/local/bin/standalone-entrypoint.sh

# `docker stop` asks PID 1 — the entrypoint — to stop, and it stops the
# server and then PostgreSQL (a fast shutdown). The base stops on SIGINT.
STOPSIGNAL SIGTERM
EXPOSE 8116
# `capsa ready` with the server's defaults: the entrypoint makes them, as
# Docker runs a healthcheck in the environment the container was created with.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/usr/local/bin/standalone-entrypoint.sh", "ready"]
ENTRYPOINT ["/usr/local/bin/standalone-entrypoint.sh"]
CMD []
