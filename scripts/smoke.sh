#!/usr/bin/env bash
#
# scripts/smoke.sh — end-to-end smoke test of the capsa binary against a real
# PostgreSQL server. It works locally and in CI (the CI smoke job calls it with
# CAPSA_BIN pointing at the binary it just built). The first failure ends the
# run with a non-zero status; everything it prints goes to stderr.
#
# What it proves, in order:
#   1. a PostgreSQL server with the vector and pg_textsearch extensions is
#      available (a throwaway container, or SMOKE_DATABASE_URL)
#   2. `doctor --fix` applies the ledger of a fresh database, and `doctor`
#      agrees
#   3. `serve` starts and `capsa ready` answers (words only: no embeddings)
#   4. tokens are minted (admin, agent — the agent's with a life of 30 days);
#      a wrong --expires is a usage error, and mints nothing
#   5. a dry run names the concepts an import would create and writes nothing;
#      testdata/smoke is then imported as the bundle "smoke", as the dry run
#      said, and its chunks stay pending
#   6. memory_search finds a fixture concept through /mcp, and a request
#      without a token is refused with 401; a token made for an account is cut
#      by its grant at the next request
#   7. `export` writes the concept files back byte for byte, and refuses a
#      directory that is not empty without `--yes`
#   8. `import` and `export` against the running server (`CAPSA_SERVER_URL`,
#      no database) carry the bundle: the export over HTTP is the export of
#      the database, file for file
#   9. `capsa mcp` as the bridge carries stdio to the running server:
#      tools/list asked over the bridge is the door's answer, a refused
#      token is exit 1 naming CAPSA_TOKEN
#  10. a revoked token is refused (403) and `stats` reflects the run (three tokens)
#  11. the server, the container and the temp dir are removed on exit
#
# Usage:
#   CAPSA_BIN=./bin/capsa scripts/smoke.sh
#   SMOKE_DATABASE_URL=postgres://capsa:pw@127.0.0.1:5432/capsa?sslmode=disable \
#     CAPSA_BIN=/tmp/capsa scripts/smoke.sh
#
# Server: without SMOKE_DATABASE_URL a throwaway ghcr.io/svetlovtech/capsa-pg
# container — pinned by its digest, as docker-compose.yml pins it — is started
# on a random loopback port and removed on exit. The preload line goes on the
# server's command, and the first start's init script creates both extensions:
# a superuser's act the container does, so no hand is wanted for it. Its data
# lives only in the container: everything it holds is the smoke test's, lost
# with the container.
# With SMOKE_DATABASE_URL that server is used as it is: nothing here empties
# it, so the bundles, the logins and the token names it holds before the run
# must not collide with this run's ("smoke", "reader", "admin", "agent",
# "member").
#
# A client of the server names it alone (step 8): CAPSA_DATABASE_URL empty
# stands over what an env file would set, as the token does over the agent's.
# Needs: bash, curl, jq, and docker unless SMOKE_DATABASE_URL is set.

set -euo pipefail

# ---------------------------------------------------------------------------
# Settings
# ---------------------------------------------------------------------------
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CAPSA_BIN="${CAPSA_BIN:-$ROOT/bin/capsa}"
case "$CAPSA_BIN" in /*) ;; *) CAPSA_BIN="$PWD/$CAPSA_BIN" ;; esac
FIXTURE="$ROOT/testdata/smoke"
# The digest as docker-compose.yml pins it: one image everywhere.
DB_IMAGE="${SMOKE_DATABASE_IMAGE:-ghcr.io/svetlovtech/capsa-pg@sha256:c1b6c601b1d5aa64476d9f9f439f26125406e117710986ec35f267a2dbab3add}"
DB_USER="${SMOKE_DATABASE_USER:-capsa}"
DB_NAME="${SMOKE_DATABASE_NAME:-capsa}"
QUERY="${SMOKE_QUERY:-beacon}"
EXPECT_PATH="${SMOKE_EXPECT_PATH:-concepts/harbor-lighthouse}"
READY_TIMEOUT="${READY_TIMEOUT:-60}"   # seconds the database gets to become ready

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

# wait_container_pg polls until the postgres server inside a container answers
# pg_isready over TCP. A TCP connect to the published port says nothing: the
# port is bound as soon as the container starts, and docker's proxy accepts the
# connection while initdb and the entrypoint's temporary server are still
# running (that server listens on the unix socket alone, so the TCP probe
# reaches only the real server).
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

# whoami_scopes runs memory_whoami with the given token and prints the scopes
# it answers, as JSON: the rights of the token as read at that request.
whoami_scopes() { # whoami_scopes <token>
  local status
  status="$(mcp "$1" tools/call '{"name":"memory_whoami","arguments":{}}')" || die "the request to $BASE/mcp failed"
  [ "$status" = 200 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "memory_whoami answered HTTP $status, want 200"; }
  rpc_result | jq -c 'if .error then error(.error | tostring) else (.result.content[0].text | fromjson | .scopes) end' \
    || die "memory_whoami returned no tool result: $(head -c 400 "$SMOKE_TMP/mcp.body")"
}

# search_query runs memory_search for QUERY in the bundle smoke with the given
# token — the passage asked for by fields: a search answers a listing without it —,
# prints the HTTP status and leaves the parsed result (the text of the tool
# answer, as JSON) in RESULT.
search_query() { # search_query <token|"">
  local status
  status="$(mcp "$1" tools/call "$(jq -cn --arg q "$QUERY" '{name:"memory_search",arguments:{query:$q,bundle:"smoke",fields:["path","bundle","text"]}}')")" \
    || die "the request to $BASE/mcp failed"
  [ "$status" = 200 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "memory_search answered HTTP $status, want 200"; }
  RESULT="$(rpc_result | jq -r 'if .error then error(.error | tostring) else .result.content[0].text end')" \
    || die "memory_search returned no tool result: $(head -c 400 "$SMOKE_TMP/mcp.body")"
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
# 1. PostgreSQL server
# ---------------------------------------------------------------------------
step 1 "PostgreSQL server"
if [ -n "${SMOKE_DATABASE_URL:-}" ]; then
  log "SMOKE_DATABASE_URL is set: using that server"
  CAPSA_DATABASE_URL="$SMOKE_DATABASE_URL"
else
  command -v docker >/dev/null 2>&1 || die "docker is required without SMOKE_DATABASE_URL"
  SMOKE_CONTAINER="capsa-smoke-$$-$RANDOM"
  DB_PASSWORD="smoke-$SMOKE_CONTAINER"
  log "starting the database image as $SMOKE_CONTAINER on a random loopback port"
  docker run -d --rm --name "$SMOKE_CONTAINER" \
    -e POSTGRES_DB="$DB_NAME" -e POSTGRES_USER="$DB_USER" -e POSTGRES_PASSWORD="$DB_PASSWORD" \
    -p 127.0.0.1::5432 \
    "$DB_IMAGE" \
    /bin/bash -c 'printf "CREATE EXTENSION IF NOT EXISTS vector;\nCREATE EXTENSION IF NOT EXISTS pg_stat_statements;\nCREATE EXTENSION IF NOT EXISTS pg_textsearch;\n" > /docker-entrypoint-initdb.d/capsa-extensions.sql; exec docker-entrypoint.sh postgres -c shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain -c pg_stat_statements.track_utility=off -c auto_explain.log_parameter_max_length=0 -c auto_explain.log_min_duration=-1' >/dev/null
  port="$(docker port "$SMOKE_CONTAINER" 5432/tcp | head -1)"
  port="${port##*:}"
  wait_container_pg "$SMOKE_CONTAINER" "$DB_USER" "$DB_NAME"
  CAPSA_DATABASE_URL="postgres://$DB_USER:$DB_PASSWORD@127.0.0.1:$port/$DB_NAME?sslmode=disable"
fi
export CAPSA_DATABASE_URL
log "database: PostgreSQL ready on 127.0.0.1:${port:-its published port}"

# ---------------------------------------------------------------------------
# 2. Doctor
# ---------------------------------------------------------------------------
step 2 "doctor --fix, then doctor"
out="$("$CAPSA_BIN" doctor --fix 2>"$SMOKE_TMP/doctor.err")" || { cat "$SMOKE_TMP/doctor.err" >&2; die "doctor --fix failed"; }
jq -e '.ready == true' <<<"$out" >/dev/null || { printf '%s\n' "$out" >&2; cat "$SMOKE_TMP/doctor.err" >&2; die "doctor --fix did not end with ready true"; }
out="$("$CAPSA_BIN" doctor 2>"$SMOKE_TMP/doctor.err")" || { cat "$SMOKE_TMP/doctor.err" >&2; die "doctor failed"; }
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
AGENT_OUT="$("$CAPSA_BIN" token create --name agent --scopes read,write --expires 30d)" \
  || die "token create --expires 30d failed"
AGENT_TOKEN="$(jq -r .token <<<"$AGENT_OUT")"
jq -e '.expires_at | type == "string"' <<<"$AGENT_OUT" >/dev/null \
  || die "token create --expires did not say when the token runs out"
case "$ADMIN_TOKEN$AGENT_TOKEN" in
  sk-capsa-*sk-capsa-*) ;;
  *) die "token create did not return two tokens" ;;
esac
code=0
"$CAPSA_BIN" token create --name never --expires soon >/dev/null 2>&1 || code=$?
[ "$code" = 2 ] || die "token create --expires soon exited $code, want 2 (a usage error)"
[ "$("$CAPSA_BIN" token list | jq length)" = 2 ] || die "a refused --expires left a token behind"
log "tokens: admin (admin), agent (read,write, a life of 30 days)"

# ---------------------------------------------------------------------------
# 5. Import
# ---------------------------------------------------------------------------
step 5 "import $FIXTURE as the bundle smoke"
# The dry run first: it names the concepts the import would create and writes
# nothing, and exits 1 because something would change.
if out="$("$CAPSA_BIN" import --dir "$FIXTURE" --slug smoke --dry-run)"; then
  die "the dry run exited 0 although the import would change something"
fi
jq -e --argjson n 3 '.dry_run == true and .created == $n and (.paths.created.paths | length) == $n' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "the dry run did not name the 3 concepts the import would create"; }
log "dry run: $(jq -c '{dry_run, created}' <<<"$out")"
planned="$(jq '.created' <<<"$out")"

# --index=false: with no embeddings endpoint the chunks stay pending; asking
# for the embedding step here would only fail.
out="$("$CAPSA_BIN" import --dir "$FIXTURE" --slug smoke --index=false)" || die "import failed"
jq -e --argjson n 3 --argjson p "$planned" '.concepts == $n and .created == $p and .pending_chunks > 0 and .complete == true' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "import did not store the 3 concepts the dry run named, with pending chunks"; }
log "imported: $(jq -c '{concepts, created, edges, pending_chunks}' <<<"$out")"
# The same directory again: the dry run finds nothing to change and exits 0.
"$CAPSA_BIN" import --dir "$FIXTURE" --slug smoke --dry-run >/dev/null \
  || die "the dry run of a stored bundle did not exit 0 as nothing would change"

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
# Every tool answers an object and is of the closed world — but memory_attach, a call to the open world: the file
# comes from outside.
rpc_result | jq -e '(.result.tools | map(.name) | index("memory_search") != null)
  and (.result.tools | map(.name) | index("memory_store") != null)
  and (.result.tools | all(.outputSchema.type == "object"))
  and (.result.tools | map(select(.annotations.openWorldHint != false) | .name) == ["memory_attach"])' >/dev/null \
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

# /metrics answers the counts of the process as Prometheus reads them: on loopback alone, with no token.
status="$(curl -sS --max-time 20 -o "$SMOKE_TMP/metrics.body" -w '%{http_code}' "$BASE/metrics")" \
  || die "the request to $BASE/metrics failed"
[ "$status" = 200 ] || { cat "$SMOKE_TMP/metrics.body" >&2; die "/metrics answered HTTP $status, want 200"; }
first="$(head -n 1 "$SMOKE_TMP/metrics.body")"
[ "$first" = "# HELP capsa_go_goroutines Number of goroutines that currently exist." ] \
  || { head -n 3 "$SMOKE_TMP/metrics.body" >&2; die "/metrics did not begin with the goroutines' HELP"; }
log "metrics: $first"
log "no token: HTTP 401"

# A token made for an account is never above it. A member writes in the bundle
# through their token; the grant is lowered to read, and the very next request of
# the same token sees the write cut. The password is made for the run and goes
# nowhere: it is read from the standard input.
READER_PASSWORD="smoke-reader-$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
"$CAPSA_BIN" user add --login reader --password-stdin --role user --bundles smoke:write <<<"$READER_PASSWORD" >/dev/null \
  || die "user add failed"
MEMBER_OUT="$("$CAPSA_BIN" token create --name member --for reader --scopes read,write)" || die "token create --for failed"
[ "$(jq -r .user_login <<<"$MEMBER_OUT")" = reader ] || die "token create --for did not name the account"
MEMBER_TOKEN="$(jq -r .token <<<"$MEMBER_OUT")"
[ "$(whoami_scopes "$MEMBER_TOKEN")" = '["read","write"]' ] \
  || { cat "$SMOKE_TMP/mcp.body" >&2; die "a token made for a member at write was not given read and write"; }
"$CAPSA_BIN" user bundles reader smoke:read >/dev/null || die "user bundles failed"
[ "$(whoami_scopes "$MEMBER_TOKEN")" = '["read"]' ] \
  || { cat "$SMOKE_TMP/mcp.body" >&2; die "the token kept write after its account was lowered to read"; }
log "token for an account: read,write while the member writes; read once the grant is read"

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
# 8. Import and export over HTTP
# ---------------------------------------------------------------------------
step 8 "import and export through the server's /api/v1"
# The same commands against the running server: its address and the agent's
# token, and no database in their environment. The pending chunks are the
# server's worker's — nothing is embedded here — so --index stays as it is.
client() { CAPSA_DATABASE_URL='' CAPSA_SERVER_URL="$BASE" CAPSA_TOKEN="$AGENT_TOKEN" "$CAPSA_BIN" "$@"; }
out="$(client import --dir "$FIXTURE" --slug smoke)" || die "import over HTTP failed"
jq -e --argjson n 3 '.concepts == $n and .created == 0 and .complete == true and .indexing == "server"' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "import over HTTP did not answer the import's document for the 3 stored concepts"; }
log "import over HTTP: $(jq -c '{concepts, created, indexing}' <<<"$out")"
client export --slug smoke --dir "$SMOKE_TMP/export-http" >/dev/null || die "export over HTTP failed"
# The export of the database's door and the server's are the same files,
# index.md among them.
diff -r "$SMOKE_TMP/export" "$SMOKE_TMP/export-http" || die "the export over HTTP differs from the export of the database"
# The directory rule is the command's own, asked before any request.
if client export --slug smoke --dir "$SMOKE_TMP/export-http" >/dev/null 2>&1; then
  die "export over HTTP into a non-empty directory must be refused without --yes"
fi
log "export over HTTP: identical to the export of the database, a non-empty directory refused"

# ---------------------------------------------------------------------------
# 9. The bridge: capsa mcp carries stdio to the server
# ---------------------------------------------------------------------------
step 9 "capsa mcp as the bridge: stdio carried to /mcp"
# One request over the bridge's stdin, the way a client of the revision sends
# it. The stream stays open until the answer is read: the end of stdin ends the
# bridge, and a call in flight is dropped with it. Then the end of stdin ends
# the command with success.
ASKED='{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"smoke","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}'
: > "$SMOKE_TMP/bridge.out"
coproc BRIDGE { timeout 60 env CAPSA_DATABASE_URL='' CAPSA_SERVER_URL="$BASE" CAPSA_TOKEN="$AGENT_TOKEN" \
    "$CAPSA_BIN" mcp 2> "$SMOKE_TMP/bridge.err"; }
# The pid is saved at once: the shell forgets BRIDGE_PID once it has reaped the
# coprocess, and the end of the stream may end it first. A coprocess that is
# already gone leaves nothing to wait for, and the answer is the refusal below.
BRIDGE_PROC="${BRIDGE_PID:-}"
# The stream's write end, by its descriptor: a name without brackets, for shellcheck's parser too.
BRIDGE_WRITE="${BRIDGE[1]}"
printf '%s\n' "$ASKED" >&"$BRIDGE_WRITE"
if read -r -t 60 ANSWER <&"${BRIDGE[0]}"; then printf '%s\n' "$ANSWER" > "$SMOKE_TMP/bridge.out"; fi
exec {BRIDGE_WRITE}>&-
BRIDGE_STATUS=1 # a coprocess already gone: nothing is waited for
if [ -n "$BRIDGE_PROC" ]; then
  BRIDGE_STATUS=0
  wait "$BRIDGE_PROC" || BRIDGE_STATUS=$?
fi
if [ "$BRIDGE_STATUS" -ne 0 ]; then
  cat "$SMOKE_TMP/bridge.err" >&2
  die "the bridge did not end with success at the end of stdin"
fi
jq -e '.jsonrpc == "2.0" and .id == 1 and (.result.tools | map(.name) | index("memory_search") != null)' \
  < "$SMOKE_TMP/bridge.out" >/dev/null \
  || { cat "$SMOKE_TMP/bridge.err" "$SMOKE_TMP/bridge.out" >&2; die "the bridge did not answer tools/list with the door's catalog"; }
log "bridge: tools/list answered with the door's catalog, stdin's end ended it with success"
# A token the server refuses: the ping of the start fails — exit 1, the
# setting named, the token never echoed.
if printf '' | timeout 60 env CAPSA_DATABASE_URL='' CAPSA_SERVER_URL="$BASE" CAPSA_TOKEN='sk-capsa-not-a-token' \
    "$CAPSA_BIN" mcp > "$SMOKE_TMP/bridge-refused.out" 2> "$SMOKE_TMP/bridge-refused.err"; then
  die "a token the server refuses must end the bridge with exit 1"
fi
grep -q "CAPSA_TOKEN is not an active token" "$SMOKE_TMP/bridge-refused.err" \
  || { cat "$SMOKE_TMP/bridge-refused.err" >&2; die "the refused token was not named as inactive"; }
if grep -q "sk-capsa-not-a-token" "$SMOKE_TMP/bridge-refused.err" "$SMOKE_TMP/bridge-refused.out"; then
  die "the bridge echoed the refused token"
fi
log "bridge: a refused token is exit 1 naming CAPSA_TOKEN, never echoed"

# ---------------------------------------------------------------------------
# 10. Revoke and stats
# ---------------------------------------------------------------------------
step 10 "token revoke, stats"
"$CAPSA_BIN" token revoke --name agent >/dev/null || die "token revoke failed"
status="$(mcp "$AGENT_TOKEN" tools/call '{"name":"memory_search","arguments":{"query":"x","bundle":"smoke"}}')" \
  || die "the request to $BASE/mcp failed"
[ "$status" = 403 ] || { cat "$SMOKE_TMP/mcp.body" >&2; die "the revoked token got HTTP $status, want 403"; }
log "revoked token: HTTP 403"

out="$("$CAPSA_BIN" stats)" || die "stats failed"
# The query aggregates are keyed per tool; the JSON names of that struct are
# its field names today (Tool, Calls) and may become snake_case: accept both.
jq -e '
  (.tokens == 3)
  and (.bundles | map(select(.slug == "smoke" and .concepts == 3 and .pending_chunks > 0)) | length == 1)
  and (.queries | map(select((.tool // .Tool) == "memory_search" and ((.calls // .Calls) >= 1))) | length == 1)' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "stats do not reflect the run"; }
log "stats: $(jq -c '{tokens, bundles: (.bundles | map({slug, concepts, pending_chunks}))}' <<<"$out")"

# ---------------------------------------------------------------------------
# 11. Cleanup runs in the EXIT trap.
# ---------------------------------------------------------------------------
log "OK: the smoke test passed"
