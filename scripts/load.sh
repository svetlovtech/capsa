#!/usr/bin/env bash
#
# scripts/load.sh — the load of capsa's door /mcp: the k6 script over the
# profiles of the tokens (scripts/load/k6-mcp.js), run in the grafana/k6 image
# pinned by its digest, against testdata/smoke imported. Everything it prints
# goes to stderr except k6's own summary; the first failure ends the run with a
# non-zero status. k6 exits 99 when a threshold failed, and that status is the
# run's.
#
# Two ways, as scripts/smoke.sh has them:
#   - a throwaway installation (the default): a PostgreSQL container of the
#     image docker-compose.yml pins, `doctor --fix`, `serve` on a random
#     loopback port, one token of read and write, testdata/smoke as the bundle
#     "smoke", then k6 from the host's network. The token is minted for the run
#     and handed to k6's container as its environment: never printed, never on
#     a command line the process list shows, gone with the installation.
#   - a server of your own: CAPSA_SERVER_URL names it and K6_TOKEN is its
#     bearer with read and write (a usage error without one). The bundle
#     K6_BUNDLE names (smoke by default) must hold testdata/smoke there: the
#     reader reads its three documents. Nothing is started and nothing is
#     stopped; what the run wrote stays in that server.
#
# The load: READER_VUS readers and CURATOR_VUS curators (3 and 2 by default:
# five workers), ramped in ten seconds, DURATION (1m by default) at the full
# count, five seconds down. The threshold is the p95 of a search under a
# second; the summary names the p95 of every tool, and K6_SEARCH_MODE (word,
# vector, hybrid) asks the search in one mode — unset, the server's default.
# The whole summary is written as JSON to LOAD_SUMMARY (bin/load-summary.json
# by default): the metrics alone — no answer, no concept, no token.
#
# Usage:
#   make load                                   # the throwaway installation
#   make load READER_VUS=5 CURATOR_VUS=0 DURATION=2m
#   CAPSA_SERVER_URL=http://127.0.0.1:8116 K6_TOKEN=sk-capsa-… make load
#
# Needs: bash, curl, jq, docker (the image of k6, and the database's without
# CAPSA_SERVER_URL) and the capsa binary (CAPSA_BIN, bin/capsa by default).

set -euo pipefail

# ---------------------------------------------------------------------------
# Settings
# ---------------------------------------------------------------------------
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CAPSA_BIN="${CAPSA_BIN:-$ROOT/bin/capsa}"
case "$CAPSA_BIN" in /*) ;; *) CAPSA_BIN="$PWD/$CAPSA_BIN" ;; esac
FIXTURE="$ROOT/testdata/smoke"
LOAD_DIR="$ROOT/scripts/load"
# The k6 image by its digest, as the workflows pin an action: v2.4.0 (read on
# Docker Hub on 2026-12-31). The tag beside the digest names the release; the
# digest alone is what runs.
K6_IMAGE="${K6_IMAGE:-grafana/k6@sha256:3d8e5c7f1d53ec59408c2ffbd9943602a0985ffcbd4a2430ec00f3ffca89796e}"
# The database image as docker-compose.yml and scripts/smoke.sh pin it.
DB_IMAGE="${LOAD_DATABASE_IMAGE:-ghcr.io/svetlovtech/capsa-pg@sha256:c1b6c601b1d5aa64476d9f9f439f26125406e117710986ec35f267a2dbab3add}"
DB_USER="${LOAD_DATABASE_USER:-capsa}"
DB_NAME="${LOAD_DATABASE_NAME:-capsa}"
READY_TIMEOUT="${READY_TIMEOUT:-60}"   # seconds the database and the server get
export READER_VUS="${READER_VUS:-3}" CURATOR_VUS="${CURATOR_VUS:-2}" DURATION="${DURATION:-1m}"
export K6_BUNDLE="${K6_BUNDLE:-smoke}" K6_SEARCH_MODE="${K6_SEARCH_MODE:-}" THINK="${THINK:-1}"
LOAD_SUMMARY="${LOAD_SUMMARY:-bin/load-summary.json}"
case "$LOAD_SUMMARY" in /*) ;; *) LOAD_SUMMARY="$PWD/$LOAD_SUMMARY" ;; esac

SERVER_PID=""
LOAD_CONTAINER=""
LOAD_TMP="$(mktemp -d "${TMPDIR:-/tmp}/capsa-load.XXXXXX")"

log()  { printf '[load] %s\n' "$*" >&2; }
die()  { log "FAIL: $*"; exit 1; }
step() { printf '[load] == %s: %s\n' "$1" "$2" >&2; }

# ---------------------------------------------------------------------------
# Cleanup: the server process, the container, the temp dir — by what this run
# started: the pid it wrote down and the container it named, never a pattern.
# ---------------------------------------------------------------------------
# Invoked by the EXIT trap below; never by name.
# shellcheck disable=SC2329
cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  if [ -n "$SERVER_PID" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [ -n "$LOAD_CONTAINER" ]; then
    docker rm -f "$LOAD_CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ "$rc" -ne 0 ] && [ -s "$LOAD_TMP/serve.err" ]; then
    log "server log:"
    sed 's/^/    | /' "$LOAD_TMP/serve.err" >&2 || true
  fi
  # The directory holds this run's files alone: the token's are removed first.
  rm -f "$LOAD_TMP/out"/* "$LOAD_TMP"/* 2>/dev/null || true
  rmdir "$LOAD_TMP/out" "$LOAD_TMP" 2>/dev/null || true
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# free_port prints a loopback TCP port nothing listens on right now.
free_port() {
  if command -v python3 >/dev/null 2>&1; then
    python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'
    return
  fi
  local port _
  for _ in $(seq 1 20); do
    port=$(( 20000 + RANDOM % 20000 ))
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
      echo "$port"
      return
    fi
  done
  die "no free loopback port found"
}

# wait_container_pg polls until the postgres server inside a container answers
# pg_isready over TCP — a TCP connect says nothing, as scripts/smoke.sh says.
wait_container_pg() { # wait_container_pg <container> <user> <database>
  local container="$1" user="$2" database="$3" _
  for _ in $(seq 1 $(( READY_TIMEOUT * 4 ))); do
    if docker exec "$container" pg_isready -h 127.0.0.1 -U "$user" -d "$database" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.25
  done
  die "the database container did not become ready within ${READY_TIMEOUT}s"
}

# ---------------------------------------------------------------------------
# Preflight
# ---------------------------------------------------------------------------
for tool in curl jq docker; do
  command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
done
[ -f "$LOAD_DIR/k6-mcp.js" ] || die "k6 script not found: $LOAD_DIR/k6-mcp.js"
log "k6 image: $K6_IMAGE ($(docker run --rm "$K6_IMAGE" version 2>/dev/null | head -1 || echo not pulled))"
export ENV_FILE="$LOAD_TMP/no.env"
export CAPSA_LOG_FORMAT=text CAPSA_LOG_LEVEL=warn
unset CAPSA_EMBEDDINGS_BASE_URL CAPSA_EMBEDDINGS_API_KEY

if [ -n "${CAPSA_SERVER_URL:-}" ]; then
  # A server of the caller's: its door alone, and its token is the caller's.
  [ -n "${K6_TOKEN:-}" ] || die "K6_TOKEN is required with CAPSA_SERVER_URL: a bearer with read and write"
  BASE="${CAPSA_SERVER_URL%/}"
  CAPSA_DATABASE_URL=""
  step 1 "the server $BASE, named by CAPSA_SERVER_URL"
else
  # ---------------------------------------------------------------------------
  # 1. PostgreSQL server
  # ---------------------------------------------------------------------------
  step 1 "PostgreSQL server"
  LOAD_CONTAINER="capsa-load-$$-$RANDOM"
  DB_PASSWORD="load-$LOAD_CONTAINER"
  log "starting the database image as $LOAD_CONTAINER on a random loopback port"
  docker run -d --rm --name "$LOAD_CONTAINER" \
    -e POSTGRES_DB="$DB_NAME" -e POSTGRES_USER="$DB_USER" -e POSTGRES_PASSWORD="$DB_PASSWORD" \
    -p 127.0.0.1::5432 \
    "$DB_IMAGE" \
    /bin/bash -c 'printf "CREATE EXTENSION IF NOT EXISTS vector;\nCREATE EXTENSION IF NOT EXISTS pg_stat_statements;\nCREATE EXTENSION IF NOT EXISTS pg_textsearch;\n" > /docker-entrypoint-initdb.d/capsa-extensions.sql; exec docker-entrypoint.sh postgres -c shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain -c pg_stat_statements.track_utility=off -c auto_explain.log_parameter_max_length=0 -c auto_explain.log_min_duration=-1' >/dev/null
  port="$(docker port "$LOAD_CONTAINER" 5432/tcp | head -1)"
  port="${port##*:}"
  wait_container_pg "$LOAD_CONTAINER" "$DB_USER" "$DB_NAME"
  export CAPSA_DATABASE_URL="postgres://$DB_USER:$DB_PASSWORD@127.0.0.1:$port/$DB_NAME?sslmode=disable"
  log "database: PostgreSQL ready on 127.0.0.1:$port"

  # -------------------------------------------------------------------------
  # 2. Doctor, 3. the server
  # -------------------------------------------------------------------------
  step 2 "doctor --fix"
  out="$("$CAPSA_BIN" doctor --fix 2>"$LOAD_TMP/doctor.err")" || { cat "$LOAD_TMP/doctor.err" >&2; die "doctor --fix failed"; }
  jq -e '.ready == true' <<<"$out" >/dev/null || { printf '%s\n' "$out" >&2; die "doctor --fix did not end with ready true"; }
  step 3 "serve, then ready"
  CAPSA_HTTP_ADDR="127.0.0.1:$(free_port)"
  export CAPSA_HTTP_ADDR
  BASE="http://$CAPSA_HTTP_ADDR"
  "$CAPSA_BIN" serve >"$LOAD_TMP/serve.out" 2>"$LOAD_TMP/serve.err" &
  SERVER_PID=$!
  ready=""
  for _ in $(seq 1 $(( READY_TIMEOUT * 2 ))); do
    if "$CAPSA_BIN" ready >/dev/null 2>&1; then ready=1; break; fi
    kill -0 "$SERVER_PID" 2>/dev/null || break
    sleep 0.5
  done
  [ "$ready" = 1 ] || die "the server did not answer 'capsa ready' within ${READY_TIMEOUT}s"
  log "server ready on $BASE"

  # -------------------------------------------------------------------------
  # 4. A token, 5. the bundle
  # -------------------------------------------------------------------------
  step 4 "token create (read, write)"
  # The token lives in a file of the temp dir, mode 0600, read by the line
  # that hands it to k6: never echoed, never on a command line.
  (umask 077; "$CAPSA_BIN" token create --name k6 --scopes read,write | jq -r .token >"$LOAD_TMP/token")
  case "$(head -c 9 "$LOAD_TMP/token")" in sk-capsa-) ;; *) die "token create did not return a token" ;; esac
  K6_TOKEN="$(cat "$LOAD_TMP/token")"
  export K6_TOKEN
  rm -f "$LOAD_TMP/token"
  step 5 "import $FIXTURE as the bundle $K6_BUNDLE"
  [ "$K6_BUNDLE" = smoke ] || die "a throwaway installation imports testdata/smoke as smoke alone: K6_BUNDLE names another bundle"
  out="$("$CAPSA_BIN" import --dir "$FIXTURE" --slug smoke --index=false)" || die "import failed"
  jq -e '.concepts == 3 and .complete == true' <<<"$out" >/dev/null \
    || { printf '%s\n' "$out" >&2; die "import did not store the 3 concepts of the fixture"; }
  log "imported: $(jq -c '{concepts, pending_chunks}' <<<"$out")"
fi

# ---------------------------------------------------------------------------
# 6. k6, in the image pinned by its digest
# ---------------------------------------------------------------------------
step 6 "k6: $READER_VUS readers, $CURATOR_VUS curators, $DURATION at the full count"
mkdir -p "$LOAD_TMP/out" "$(dirname "$LOAD_SUMMARY")"
# k6's image runs as a user of its own: the summary's directory is the one
# place of this run's temp dir it may write to.
chmod 777 "$LOAD_TMP/out"
# The script is mounted read-only and the summary's directory read-write; the
# token travels in the environment of the container (K6_TOKEN is exported
# above), the network is the host's — the server listens on the loopback. k6's
# summary goes to stdout; its progress and its errors to stderr. k6 exits 99
# when a threshold failed: that status is the run's.
export K6_BASE_URL="$BASE" K6_SUMMARY=/out/summary.json
rc=0
docker run --rm --network host \
  -v "$LOAD_DIR:/load:ro" -v "$LOAD_TMP/out:/out" \
  -e K6_BASE_URL -e K6_TOKEN -e K6_BUNDLE -e K6_SEARCH_MODE -e K6_SUMMARY \
  -e READER_VUS -e CURATOR_VUS -e DURATION -e THINK \
  "$K6_IMAGE" run /load/k6-mcp.js || rc=$?
if [ -s "$LOAD_TMP/out/summary.json" ]; then
  cp "$LOAD_TMP/out/summary.json" "$LOAD_SUMMARY"
  log "summary: $LOAD_SUMMARY ($(nproc) cores, $(awk '/MemTotal/ { printf "%.1f GB", $2 / 1048576 }' /proc/meminfo) of memory, k6 on the host's network)"
fi
case "$rc" in
  0) log "thresholds held" ;;
  99) log "a threshold failed (k6 exit 99)" ;;
  *) log "k6 exited $rc" ;;
esac
exit "$rc"
