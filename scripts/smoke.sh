#!/usr/bin/env bash
#
# scripts/smoke.sh — end-to-end smoke test of the capsa binary against a real
# HelixDB server. It works locally and in CI (the CI smoke job calls it with
# CAPSA_BIN pointing at the binary it just built). The first failure ends the
# run with a non-zero status; everything it prints goes to stderr.
#
# What it proves, in order:
#   1. a HelixDB server is available (a throwaway container, or SMOKE_HELIX_URL)
#   2. `doctor --fix` builds the indexes of a fresh graph, and `doctor` agrees
#      (a throwaway server keeps its data in memory: its storage check warns)
#   3. `serve` starts and `capsa ready` answers (words only: no embeddings)
#   4. tokens are minted (admin, agent)
#   5. testdata/smoke is imported as the bundle "smoke"; its chunks stay pending
#   6. memory_search finds a fixture concept through /mcp, and a request
#      without a token is refused with 401
#   7. `export` writes the concept files back byte for byte, and refuses a
#      directory that is not empty without `--yes`
#   7b. over /api/v1 the export of the bundle answers one archive with the
#      same files, and the import of what it exported changes nothing and
#      writes no row
#   8. a revoked token is refused (403) and `stats` reflects the run
#   9. the server, the container and the temp dir are removed on exit
#
# Usage:
#   CAPSA_BIN=./bin/capsa scripts/smoke.sh
#   SMOKE_HELIX_URL=http://127.0.0.1:6969 CAPSA_BIN=/tmp/capsa scripts/smoke.sh
#
# Server: without SMOKE_HELIX_URL a throwaway ghcr.io/helixdb/helixdb
# container — the tag capsa is tested on — is started on a random loopback
# port (docker must be available) and removed on exit. It keeps its data in
# memory: everything it holds is the smoke test's, lost with the container.
# With SMOKE_HELIX_URL that server is used as it is: its graph is emptied by
# nothing here, so the bundles it holds before the run must not collide with
# "smoke".
#
# Needs: bash, curl, jq, and docker unless SMOKE_HELIX_URL is set.

set -euo pipefail

# ---------------------------------------------------------------------------
# Settings
# ---------------------------------------------------------------------------
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CAPSA_BIN="${CAPSA_BIN:-$ROOT/bin/capsa}"
case "$CAPSA_BIN" in /*) ;; *) CAPSA_BIN="$PWD/$CAPSA_BIN" ;; esac
FIXTURE="$ROOT/testdata/smoke"
HELIX_IMAGE="${SMOKE_HELIX_IMAGE:-ghcr.io/helixdb/helixdb:v0.0.21}"
QUERY="${SMOKE_QUERY:-beacon}"
EXPECT_PATH="${SMOKE_EXPECT_PATH:-concepts/harbor-lighthouse}"
READY_TIMEOUT="${READY_TIMEOUT:-20}"   # seconds the server gets to answer `capsa ready`

SERVER_PID=""
SMOKE_CONTAINER=""
SMOKE_TMP="$(mktemp -d "${TMPDIR:-/tmp}/capsa-smoke.XXXXXX")"

log()  { printf '[smoke] %s\n' "$*" >&2; }
die()  { log "FAIL: $*"; exit 1; }
step() { printf '[smoke] == %s: %s\n' "$1" "$2" >&2; }

# ---------------------------------------------------------------------------
# Cleanup: the server process, the container, the temp dir.
# ---------------------------------------------------------------------------
cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  if [ -n "$SERVER_PID" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [ -n "$SMOKE_CONTAINER" ]; then
    docker rm -f "$SMOKE_CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ "$rc" -ne 0 ]; then
    log "exiting with status $rc"
    if [ -s "$SMOKE_TMP/serve.err" ]; then
      log "server log:"
      sed 's/^/    | /' "$SMOKE_TMP/serve.err" >&2 || true
    fi
  fi
  rm -rf "$SMOKE_TMP"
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

# wait_ready polls a HelixDB /readyz until it answers 200.
wait_ready() { # wait_ready <url>
  local url="$1" _
  for _ in $(seq 1 $(( READY_TIMEOUT * 4 ))); do
    if [ "$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 "$url/readyz" 2>/dev/null)" = 200 ]; then
      return 0
    fi
    sleep 0.25
  done
  die "the server at $url did not answer /readyz within ${READY_TIMEOUT}s"
}

# mcp posts one JSON-RPC request to /mcp and prints the HTTP status; the body
# lands in $SMOKE_TMP/mcp.body. An empty token sends no Authorization header.
# The request speaks the 2026-07-28 revision: the protocol version and the
# method travel in headers and in _meta, stateless — no session, no handshake.
mcp() { # mcp <token|""> <method> <params>
  local token="$1" method="$2" params="$3" body name
  body="$(jq -cn --arg m "$method" --argjson p "$params" \
    '{jsonrpc:"2.0",id:1,method:$m,params:($p + {_meta:{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{name:"smoke",version:"0"},"io.modelcontextprotocol/clientCapabilities":{}}})}')"
  name="$method"
  [ "$method" != tools/call ] || name="$(jq -r '.name' <<<"$params")"
  if [ -n "$token" ]; then
    curl -sS --max-time 20 -o "$SMOKE_TMP/mcp.body" -w '%{http_code}' -X POST "$BASE/mcp" \
      -H "Authorization: Bearer $token" -H "Content-Type: application/json" \
      -H "Mcp-Method: $method" -H "Mcp-Name: $name" -H "MCP-Protocol-Version: 2026-07-28" \
      -H "Accept: application/json, text/event-stream" --data "$body"
  else
    curl -sS --max-time 20 -o "$SMOKE_TMP/mcp.body" -w '%{http_code}' -X POST "$BASE/mcp" \
      -H "Content-Type: application/json" \
      -H "Mcp-Method: $method" -H "Mcp-Name: $name" -H "MCP-Protocol-Version: 2026-07-28" \
      -H "Accept: application/json, text/event-stream" --data "$body"
  fi
}

# rpc_result prints the JSON-RPC response object of the last mcp call: the
# body itself when it is JSON, or the `data:` line of a Server-Sent Events
# answer.
rpc_result() {
  if head -c1 "$SMOKE_TMP/mcp.body" | grep -q '{'; then
    cat "$SMOKE_TMP/mcp.body"
  else
    grep '^data:' "$SMOKE_TMP/mcp.body" | sed 's/^data: *//' | jq -c 'select(.id == 1)'
  fi
}

# search_query runs memory_search for QUERY in the bundle smoke with the given
# token, prints the HTTP status and leaves the parsed result (the text of the
# tool answer, as JSON) in RESULT.
search_query() { # search_query <token|"">
  local status
  status="$(mcp "$1" tools/call "$(jq -cn --arg q "$QUERY" '{name:"memory_search",arguments:{query:$q,bundle:"smoke"}}')")" \
    || die "the request to $BASE/mcp failed"
  [ "$status" = 200 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "memory_search answered HTTP $status, want 200"; }
  RESULT="$(rpc_result | jq -r 'if .error then error(.error | tostring) else .result.content[0].text end')" \
    || die "memory_search returned no tool result: $(head -c 400 "$SMOKE_TMP/mcp.body")"
}

# feed_rows prints how many rows the change feed of the bundle smoke holds,
# read from its beginning through memory_changes.
feed_rows() { # feed_rows <token>
  local status
  status="$(mcp "$1" tools/call '{"name":"memory_changes","arguments":{"since":0,"bundle":"smoke"}}')" \
    || die "the request to $BASE/mcp failed"
  [ "$status" = 200 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "memory_changes answered HTTP $status, want 200"; }
  rpc_result | jq -r 'if .error then error(.error | tostring) else .result.content[0].text end' \
    || die "memory_changes returned no tool result: $(head -c 400 "$SMOKE_TMP/mcp.body")"
}

# ---------------------------------------------------------------------------
# Preflight
# ---------------------------------------------------------------------------
for tool in curl jq; do
  command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
done
[ -x "$CAPSA_BIN" ] || die "capsa binary not found or not executable: $CAPSA_BIN (set CAPSA_BIN)"
[ -f "$FIXTURE/index.md" ] || die "fixture not found: $FIXTURE"
log "capsa binary: $CAPSA_BIN (version $("$CAPSA_BIN" version 2>/dev/null || echo unknown))"

# The settings of the run. ENV_FILE names an env file that does not exist: a
# developer's .env in the working directory would otherwise win over these.
export ENV_FILE="$SMOKE_TMP/no.env"
export CAPSA_LOG_FORMAT=text CAPSA_LOG_LEVEL=info
unset CAPSA_EMBEDDINGS_BASE_URL CAPSA_EMBEDDINGS_API_KEY

# ---------------------------------------------------------------------------
# 1. HelixDB server
# ---------------------------------------------------------------------------
step 1 "HelixDB server"
if [ -n "${SMOKE_HELIX_URL:-}" ]; then
  log "SMOKE_HELIX_URL is set: using that server"
  CAPSA_HELIX_URL="$SMOKE_HELIX_URL"
  wait_ready "$CAPSA_HELIX_URL"
else
  command -v docker >/dev/null 2>&1 || die "docker is required without SMOKE_HELIX_URL"
  SMOKE_CONTAINER="capsa-smoke-$$-$RANDOM"
  log "starting $HELIX_IMAGE as $SMOKE_CONTAINER on a random loopback port"
  docker run -d --rm --name "$SMOKE_CONTAINER" \
    -e HELIX_WAL_FLUSH_INTERVAL_MS=1 -e HELIX_TELEMETRY_LEVEL=off -e DO_NOT_TRACK=1 \
    -p 127.0.0.1::8080 "$HELIX_IMAGE" >/dev/null
  port="$(docker port "$SMOKE_CONTAINER" 8080/tcp | head -1)"
  port="${port##*:}"
  CAPSA_HELIX_URL="http://127.0.0.1:$port"
  wait_ready "$CAPSA_HELIX_URL"
fi
export CAPSA_HELIX_URL
log "server: $CAPSA_HELIX_URL ($(curl -sS "$CAPSA_HELIX_URL/readyz" | jq -r '.mode, .storage' | tr '\n' ' ')no data dir)"

# ---------------------------------------------------------------------------
# 2. Doctor
# ---------------------------------------------------------------------------
step 2 "doctor --fix, then doctor"
out="$("$CAPSA_BIN" doctor --fix 2>"$SMOKE_TMP/doctor.err")" || { cat "$SMOKE_TMP/doctor.err" >&2; die "doctor --fix failed"; }
jq -e '.ready == true' <<<"$out" >/dev/null || { printf '%s\n' "$out" >&2; cat "$SMOKE_TMP/doctor.err" >&2; die "doctor --fix did not end with ready true"; }
out="$("$CAPSA_BIN" doctor 2>"$SMOKE_TMP/doctor.err")" || { cat "$SMOKE_TMP/doctor.err" >&2; die "doctor failed"; }
# A throwaway server keeps its data in memory: its storage check warns, and
# the warning is the doctor's own advice (HELIX_DATA_DIR), not a failure.
jq -e '.ready == true and all(.checks[]; .status != "failed")' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; cat "$SMOKE_TMP/doctor.err" >&2; die "doctor reports a failed check"; }
log "doctor: ready, $(jq '[.checks[] | select(.status == "ok")] | length' <<<"$out") ok, $(jq '[.checks[] | select(.status == "warn")] | length' <<<"$out") warn"

# ---------------------------------------------------------------------------
# 3. Server
# ---------------------------------------------------------------------------
step 3 "serve, then ready"
CAPSA_HTTP_ADDR="127.0.0.1:$(free_port)"
export CAPSA_HTTP_ADDR
BASE="http://$CAPSA_HTTP_ADDR"
"$CAPSA_BIN" serve >"$SMOKE_TMP/serve.out" 2>"$SMOKE_TMP/serve.err" &
SERVER_PID=$!
ready=""
for _ in $(seq 1 $((READY_TIMEOUT * 2))); do
  if "$CAPSA_BIN" ready >/dev/null 2>&1; then
    ready=1
    break
  fi
  kill -0 "$SERVER_PID" 2>/dev/null || break
  sleep 0.5
done
[ "$ready" = 1 ] || die "the server did not answer 'capsa ready' within ${READY_TIMEOUT}s"
log "server ready on $BASE"

# ---------------------------------------------------------------------------
# 4. Tokens
# ---------------------------------------------------------------------------
step 4 "token create (admin, agent)"
ADMIN_TOKEN="$("$CAPSA_BIN" token create --name admin --scopes admin | jq -r .token)"
AGENT_TOKEN="$("$CAPSA_BIN" token create --name agent --scopes read,write | jq -r .token)"
case "$ADMIN_TOKEN$AGENT_TOKEN" in
  mem_*mem_*) ;;
  *) die "token create did not return two tokens" ;;
esac
log "tokens: admin (admin), agent (read,write)"

# ---------------------------------------------------------------------------
# 5. Import
# ---------------------------------------------------------------------------
step 5 "import $FIXTURE as the bundle smoke"
# --index=false: with no embeddings endpoint the chunks stay pending; asking
# for the embedding step here would only fail.
out="$("$CAPSA_BIN" import --dir "$FIXTURE" --slug smoke --index=false)" || die "import failed"
jq -e --argjson n 3 '.concepts == $n and .pending_chunks > 0 and .complete == true' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "import did not store 3 concepts with pending chunks"; }
log "imported: $(jq -c '{concepts, created, edges, pending_chunks}' <<<"$out")"

# ---------------------------------------------------------------------------
# 6. Search over MCP
# ---------------------------------------------------------------------------
step 6 "memory_search over /mcp"
# The revision's entry point: no handshake, one request, the catalog cached.
status="$(mcp "$AGENT_TOKEN" server/discover '{}')" || die "the request to $BASE/mcp failed"
[ "$status" = 200 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "server/discover answered HTTP $status, want 200"; }
rpc_result | jq -e '.result.resultType == "complete" and .result.ttlMs > 0 and .result.cacheScope == "private"
  and (.result.supportedVersions | index("2026-07-28") != null) and (.result.instructions | length > 0)' >/dev/null \
  || { cat "$SMOKE_TMP/mcp.body" >&2; die "server/discover did not answer the 2026-07-28 shape"; }
log "discover: $(rpc_result | jq -c '{versions: .result.supportedVersions, ttlMs: .result.ttlMs}')"
status="$(mcp "$AGENT_TOKEN" tools/list '{}')" || die "the request to $BASE/mcp failed"
[ "$status" = 200 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "tools/list answered HTTP $status, want 200"; }
rpc_result | jq -e '(.result.tools | map(.name) | index("memory_search") != null)
  and (.result.tools | map(.name) | index("memory_store") != null)
  and (.result.tools | all(.outputSchema.type == "object" and .annotations.openWorldHint == false))' >/dev/null \
  || { cat "$SMOKE_TMP/mcp.body" >&2; die "tools/list did not list the agent's tools with output schemas"; }
log "tools: $(rpc_result | jq -c '[.result.tools[].name]')"

search_query "$AGENT_TOKEN"
jq -e --arg p "$EXPECT_PATH" --arg q "$QUERY" '
  (.mode == "fts")
  and (.hits | map(.path) | index($p) != null)
  and (any(.hits[]; .path == $p and (.text | ascii_downcase | contains($q))))
  and (.hits | map(.bundle) | all(. == "smoke"))' <<<"$RESULT" >/dev/null \
  || { printf '%s\n' "$RESULT" >&2; die "memory_search did not return $EXPECT_PATH for \"$QUERY\" through the word search"; }
log "search: $(jq -c '{mode, hits: (.hits | map(.path))}' <<<"$RESULT")"

status="$(mcp "" tools/call '{"name":"memory_search","arguments":{"query":"x","bundle":"smoke"}}')" \
  || die "the request to $BASE/mcp failed"
[ "$status" = 401 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "a request without a token got HTTP $status, want 401"; }
log "no token: HTTP 401"

# ---------------------------------------------------------------------------
# 7. Export
# ---------------------------------------------------------------------------
step 7 "export, compared with the fixture"
"$CAPSA_BIN" export --slug smoke --dir "$SMOKE_TMP/export" >/dev/null || die "export failed"
# index.md is regenerated from the bundle metadata: not part of the comparison.
diff -r --exclude=index.md "$FIXTURE" "$SMOKE_TMP/export" || die "the export differs from the fixture"
log "export: the concept files are identical to testdata/smoke"
# Rule 4: a directory that is not empty is refused without --yes, and --yes
# writes into it.
if "$CAPSA_BIN" export --slug smoke --dir "$SMOKE_TMP/export" >/dev/null 2>&1; then
  die "export into a non-empty directory must be refused without --yes"
fi
"$CAPSA_BIN" export --slug smoke --dir "$SMOKE_TMP/export" --yes >/dev/null || die "export --yes failed"

# ---------------------------------------------------------------------------
# 7b. Import and export over /api/v1: a script's door, and no tool's
# ---------------------------------------------------------------------------
step 7b "export and import over /api/v1"
# The export answers one gzip'd tar archive: the files `export` wrote into a
# directory, the generated index.md among them, byte for byte.
status="$(curl -sS --max-time 60 -o "$SMOKE_TMP/api-export.tar.gz" -w '%{http_code}' \
  -H "Authorization: Bearer $AGENT_TOKEN" "$BASE/api/v1/bundles/smoke/export")" \
  || die "the export over $BASE/api/v1 failed"
[ "$status" = 200 ] || die "the export over /api/v1 answered HTTP $status, want 200"
mkdir "$SMOKE_TMP/api-export"
tar -xzf "$SMOKE_TMP/api-export.tar.gz" -C "$SMOKE_TMP/api-export" || die "the export over /api/v1 is not a gzip'd tar archive"
diff -r "$SMOKE_TMP/export" "$SMOKE_TMP/api-export" || die "the archive over /api/v1 differs from what capsa export writes"
log "export over /api/v1: the archive holds what capsa export writes, index.md among them"

# The import of what was exported changes nothing and writes no row: a script
# sends each file as a part named by its path in the bundle.
before="$(feed_rows "$AGENT_TOKEN")"
parts=()
while IFS= read -r -d '' file; do
  parts+=(-F "${file#"$SMOKE_TMP/api-export/"}=@$file")
done < <(find "$SMOKE_TMP/api-export" -type f -print0 | sort -z)
out="$(curl -sS --max-time 60 -X POST -H "Authorization: Bearer $AGENT_TOKEN" "${parts[@]}" \
  "$BASE/api/v1/bundles/smoke/import")" || die "the import over $BASE/api/v1 failed"
jq -e '(.concepts == 3) and (.created == 0) and (.updated == 0) and (.unchanged == 3) and (.complete == true)' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "the import over /api/v1 did not find its three files unchanged"; }
[ "$(feed_rows "$AGENT_TOKEN")" = "$before" ] || die "the import over /api/v1 wrote a row though nothing changed"
log "import over /api/v1: $(jq -c '{concepts, unchanged, complete}' <<<"$out"), and no row"

# ---------------------------------------------------------------------------
# 8. Revoke and stats
# ---------------------------------------------------------------------------
step 8 "token revoke, stats"
"$CAPSA_BIN" token revoke --name agent >/dev/null || die "token revoke failed"
status="$(mcp "$AGENT_TOKEN" tools/call '{"name":"memory_search","arguments":{"query":"x","bundle":"smoke"}}')" \
  || die "the request to $BASE/mcp failed"
[ "$status" = 403 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "the revoked token got HTTP $status, want 403"; }
log "revoked token: HTTP 403"

out="$("$CAPSA_BIN" stats)" || die "stats failed"
# The query aggregates are keyed per tool; the JSON names of that struct are
# its field names today (Tool, Calls) and may become snake_case: accept both.
jq -e '
  (.tokens == 2)
  and (.bundles | map(select(.slug == "smoke" and .concepts == 3 and .pending_chunks > 0)) | length == 1)
  and (.queries | map(select((.tool // .Tool) == "memory_search" and ((.calls // .Calls) >= 1))) | length == 1)' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "stats do not reflect the run"; }
log "stats: $(jq -c '{tokens, bundles: (.bundles | map({slug, concepts, pending_chunks}))}' <<<"$out")"

# ---------------------------------------------------------------------------
# 9. Cleanup runs in the EXIT trap.
# ---------------------------------------------------------------------------
log "OK: the smoke test passed"
