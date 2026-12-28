# syntax=docker/dockerfile:1
# capsa — a self-contained image: the binary and nothing else. The store is
# PostgreSQL 17 with pgvector and pg_textsearch: one database named by
# CAPSA_DATABASE_URL (the image `ghcr.io/svetlovtech/capsa-db` is what capsa
# is tested on). The image mounts nothing and holds no key.
#
#   docker build -t capsa:local .
#   docker build --build-arg VERSION=v1.2.3 -t ghcr.io/svetlovtech/capsa:1.2.3 .
#
# Run (CAPSA_DATABASE_URL is the only required setting: one PostgreSQL
# database; the ledger is applied at every start):
#   docker run --rm -p 127.0.0.1:8116:8116 \
#     -e CAPSA_DATABASE_URL=postgres://user:pass@host:5432/capsa \
#     capsa:local

ARG GO_VERSION=1.27

# ---------------------------------------------------------------------------
# Builder. --platform=$BUILDPLATFORM: the build runs natively and cross-
# compiles with GOOS/GOARCH (buildx sets TARGETOS/TARGETARCH) instead of
# emulating the target under QEMU. The digest is the manifest list's (the
# index over the platforms), looked up on 2026-12-28 from the registry.
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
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
# Runtime: distroless static (ca-certificates included), nonroot user
# (65532), no shell, no package manager. The digest is the manifest list's
# (the index over the platforms), looked up on 2026-12-28 from the registry.
#
# The OCI labels describe the image. release.yml computes the same labels
# with docker/metadata-action and passes them to the build, which wins over
# the defaults here; a plain `docker build` (README, `make image`) gets these.
# ---------------------------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG VERSION=dev
LABEL org.opencontainers.image.title="capsa" \
      org.opencontainers.image.description="A memory and knowledge base for AI agents: OKF markdown in PostgreSQL (pgvector, pg_textsearch), searched by meaning and by words, served over MCP." \
      org.opencontainers.image.source="https://github.com/svetlovtech/capsa" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}"
# The third-party notices (scripts/thirdparty.sh --notices), when the
# checkout holds one: the release workflow generates it before the build. The
# glob copies nothing when a plain `docker build` runs without it.
COPY THIRD-PARTY.md* /usr/share/doc/capsa/
COPY --from=build /capsa /capsa
ENV CAPSA_HTTP_ADDR=:8116
EXPOSE 8116
# `capsa ready` probes /readyz on the loopback; it needs CAPSA_DATABASE_URL
# set like the server does (the configuration is validated before any command).
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/capsa", "ready"]
ENTRYPOINT ["/capsa"]
CMD ["serve"]
