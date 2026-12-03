#!/usr/bin/env bash
#
# scripts/smoke.sh — end-to-end smoke test of the capsa binary against a real
# PostgreSQL with pgvector. It works locally and in CI (the CI smoke job calls
# it with CAPSA_BIN pointing at the binary it just built). The first failure
# ends the run with a non-zero status; everything it prints goes to stderr.
#
# What it proves, in order:
#   1. a database is available (a throwaway container, or SMOKE_DB_URL)
#   2. `doctor --fix` prepares a fresh database, and `doctor` agrees
#   3. `serve` starts and `capsa ready` answers (full-text only: no embeddings)
#   4. tokens are minted (admin, agent)
#   5. testdata/smoke is imported as the bundle "smoke"; its chunks stay pending
#   6. memory_search finds a fixture concept through /mcp, and a request
#      without a token is refused with 401
#   7. `export` writes the concept files back byte for byte, and refuses a
#      directory that is not empty without `--yes`
#   7b. a directory of Agent Skills: `import --skills` stores three skills
#      and their six files as the bundle "harbor", `export --skills` writes
#      them back byte for byte
#   8. `encrypt --dry-run` counts, a bare `encrypt` changes nothing, `encrypt
#      --yes` seals the stored content (the enc1: prefix in the database), a
#      different key is refused, `decrypt --yes` opens it again and the
#      full-text search works once more — the skill files are sealed and
#      opened with the rest
#   9. a revoked token is refused (403) and `stats` reflects the run
#  10. the server, the container and the scratch database are removed on exit
#
# Usage:
#   CAPSA_BIN=./bin/capsa scripts/smoke.sh
#   SMOKE_DB_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable \
#     CAPSA_BIN=/tmp/capsa scripts/smoke.sh
#
# Database: without SMOKE_DB_URL a throwaway pgvector/pgvector:pg16 container
# is started on a random loopback port (docker must be available) and removed
# on exit. With SMOKE_DB_URL that instance is used instead: a scratch database
# is created on it (and dropped on exit) when psql is available, otherwise the
# database of the URL is used as it is.
#
# Needs: bash, curl, jq, and docker unless SMOKE_DB_URL is set. psql is
# optional: without it the enc1: check is covered by the CLI's own counts.

set -euo pipefail

# ---------------------------------------------------------------------------
# Settings
# ---------------------------------------------------------------------------
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CAPSA_BIN="${CAPSA_BIN:-$ROOT/bin/capsa}"
case "$CAPSA_BIN" in /*) ;; *) CAPSA_BIN="$PWD/$CAPSA_BIN" ;; esac
FIXTURE="$ROOT/testdata/smoke"
PG_IMAGE="${SMOKE_PG_IMAGE:-pgvector/pgvector:pg16}"
QUERY="${SMOKE_QUERY:-beacon}"
EXPECT_PATH="${SMOKE_EXPECT_PATH:-concepts/harbor-lighthouse}"
READY_TIMEOUT="${READY_TIMEOUT:-20}"   # seconds the server gets to answer `capsa ready`

SERVER_PID=""
SMOKE_CONTAINER=""
SCRATCH_DB=""
MAINT_URL=""
SMOKE_TMP="$(mktemp -d "${TMPDIR:-/tmp}/capsa-smoke.XXXXXX")"

log()  { printf '[smoke] %s\n' "$*" >&2; }
die()  { log "FAIL: $*"; exit 1; }
step() { printf '[smoke] == %s: %s\n' "$1" "$2" >&2; }

# ---------------------------------------------------------------------------
# Cleanup: the server, the scratch database, the container, the temp dir.
# ---------------------------------------------------------------------------
cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  if [ -n "$SERVER_PID" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [ -n "$SCRATCH_DB" ]; then
    if ! psql "$MAINT_URL" -qc "DROP DATABASE \"$SCRATCH_DB\" WITH (FORCE)" >/dev/null 2>&1; then
      log "could not drop the scratch database $SCRATCH_DB: drop it by hand"
    fi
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

# db_count runs one count query and prints it, or nothing when no SQL client
# is available (the CLI counts cover it then).
db_count() { # db_count <sql>
  if [ -n "$SMOKE_CONTAINER" ]; then
    docker exec "$SMOKE_CONTAINER" psql -U postgres -d postgres -tAc "$1"
  elif command -v psql >/dev/null 2>&1; then
    psql "$CAPSA_DATABASE_URL" -tAc "$1"
  else
    log "psql is not available: the enc1: prefix is checked through the CLI counts only"
  fi
}

# sealed_concepts prints how many stored concepts carry the sealed prefix.
sealed_concepts() {
  db_count "select count(*) from memory_concepts where content like 'enc1:%'"
}

# sealed_skill_files is the same count over the files of the skills.
sealed_skill_files() {
  db_count "select count(*) from memory_skill_files where content like 'enc1:%'"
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
unset CAPSA_CONTENT_KEY CAPSA_CONTENT_KEY_FILE CAPSA_EMBEDDINGS_BASE_URL CAPSA_EMBEDDINGS_API_KEY

# ---------------------------------------------------------------------------
# 1. Database
# ---------------------------------------------------------------------------
step 1 "database"
if [ -n "${SMOKE_DB_URL:-}" ]; then
  log "SMOKE_DB_URL is set: using that instance"
  CAPSA_DATABASE_URL="$SMOKE_DB_URL"
  if command -v psql >/dev/null 2>&1; then
    # The instance URL (path and query kept) for the scratch database.
    base="${SMOKE_DB_URL%/*}"
    last="${SMOKE_DB_URL##*/}"
    query=""
    case "$last" in *\?*) query="?${last#*\?}" ;; esac
    MAINT_URL="$base/postgres$query"
    SCRATCH_DB="capsa_smoke_$$"
    if psql "$MAINT_URL" -qc "CREATE DATABASE \"$SCRATCH_DB\"" >/dev/null 2>"$SMOKE_TMP/createdb.err"; then
      log "scratch database $SCRATCH_DB on the instance (dropped on exit)"
      CAPSA_DATABASE_URL="$base/$SCRATCH_DB$query"
    else
      log "could not create a scratch database there ($(tr '\n' ' ' <"$SMOKE_TMP/createdb.err")); using SMOKE_DB_URL as is"
      SCRATCH_DB=""
    fi
  else
    log "psql is not available: using SMOKE_DB_URL as is"
  fi
else
  command -v docker >/dev/null 2>&1 || die "docker is required without SMOKE_DB_URL"
  SMOKE_CONTAINER="capsa-smoke-$$-$RANDOM"
  log "starting $PG_IMAGE as $SMOKE_CONTAINER on a random loopback port"
  docker run -d --rm --name "$SMOKE_CONTAINER" -e POSTGRES_PASSWORD=postgres -p 127.0.0.1::5432 "$PG_IMAGE" >/dev/null
  port="$(docker port "$SMOKE_CONTAINER" 5432/tcp | head -1)"
  port="${port##*:}"
  up=""
  for _ in $(seq 1 60); do
    if docker exec "$SMOKE_CONTAINER" psql -U postgres -d postgres -tAc 'select 1' >/dev/null 2>&1; then
      up=1
      break
    fi
    sleep 0.5
  done
  [ "$up" = 1 ] || die "postgres did not come up in the container"
  CAPSA_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:$port/postgres?sslmode=disable"
fi
export CAPSA_DATABASE_URL
log "database: ${CAPSA_DATABASE_URL#*@}"

# ---------------------------------------------------------------------------
# 2. Doctor
# ---------------------------------------------------------------------------
step 2 "doctor --fix, then doctor"
out="$("$CAPSA_BIN" doctor --fix 2>"$SMOKE_TMP/doctor.err")" || { cat "$SMOKE_TMP/doctor.err" >&2; die "doctor --fix failed"; }
jq -e '.ready == true' <<<"$out" >/dev/null || { printf '%s\n' "$out" >&2; cat "$SMOKE_TMP/doctor.err" >&2; die "doctor --fix did not end with ready true"; }
out="$("$CAPSA_BIN" doctor 2>"$SMOKE_TMP/doctor.err")" || { cat "$SMOKE_TMP/doctor.err" >&2; die "doctor failed"; }
jq -e '.ready == true and all(.checks[]; .status == "ok")' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; cat "$SMOKE_TMP/doctor.err" >&2; die "doctor reports a check that is not ok"; }
log "doctor: ready, $(jq '.checks | length' <<<"$out") checks ok"

# ---------------------------------------------------------------------------
# 3. Server
# ---------------------------------------------------------------------------
step 3 "serve, then ready"
export CAPSA_HTTP_ADDR="127.0.0.1:$(free_port)"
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
jq -e --argjson n 3 '.concepts == $n and .pending_chunks > 0' <<<"$out" >/dev/null \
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
  and (.result.tools | map(.name) | index("memory_put") != null)
  and (.result.tools | all(.outputSchema.type == "object" and .annotations.openWorldHint == false))' >/dev/null \
  || { cat "$SMOKE_TMP/mcp.body" >&2; die "tools/list did not list the agent's tools with output schemas"; }
log "tools: $(rpc_result | jq -c '[.result.tools[].name]')"

search_query "$AGENT_TOKEN"
jq -e --arg p "$EXPECT_PATH" --arg q "$QUERY" '
  (.mode == "fts")
  and (.hits | map(.path) | index($p) != null)
  and (any(.hits[]; .path == $p and (.text | ascii_downcase | contains($q))))
  and (.hits | map(.bundle) | all(. == "smoke"))' <<<"$RESULT" >/dev/null \
  || { printf '%s\n' "$RESULT" >&2; die "memory_search did not return $EXPECT_PATH for \"$QUERY\" through full-text search"; }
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
# 7b. Skills: a folder per skill, its files sealed like every content column
# ---------------------------------------------------------------------------
step 7b "import --skills, export --skills"
SKILLS="$ROOT/testdata/skills"
out="$("$CAPSA_BIN" import --dir "$SKILLS" --slug harbor --skills --index=false)" || die "import --skills failed"
jq -e '.skills == 3 and .files == 6' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "import --skills should store 3 skills and their 6 files"; }
"$CAPSA_BIN" export --slug harbor --dir "$SMOKE_TMP/skills" --skills >/dev/null || die "export --skills failed"
# README.md sits next to the folders and is not a skill; a SKILL.md that
# declares no type comes back with the line the import added.
diff -r --exclude=README.md --exclude=SKILL.md "$SKILLS" "$SMOKE_TMP/skills" || die "the skill files differ from testdata/skills"
[ "$(grep -c '^type: Skill' "$SMOKE_TMP/skills/triage/SKILL.md")" = 1 ] \
  || die "the exported SKILL.md does not carry the type the import added"
log "skills: 3 skills and 6 files; the files are identical to testdata/skills"

# ---------------------------------------------------------------------------
# 8. Encrypt / decrypt
# ---------------------------------------------------------------------------
step 8 "encrypt --dry-run, encrypt --yes, decrypt --yes"
out="$("$CAPSA_BIN" encrypt --dry-run)" || die "encrypt --dry-run failed"
jq -e '.dry_run == true and .plaintext_values > 0 and .sealed_values == 0' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "encrypt --dry-run should count plaintext values only"; }

# One key for the rest of the run: every later command must use the same one.
export CAPSA_CONTENT_KEY="$("$CAPSA_BIN" keygen | jq -r .CAPSA_CONTENT_KEY)"
[ "${#CAPSA_CONTENT_KEY}" -ge 40 ] || die "keygen did not return a content key"

# Without --yes, encrypt only counts: the safety default seals nothing.
# Without --yes it only counts — and exits 1, so a script notices that nothing was sealed.
if out="$("$CAPSA_BIN" encrypt)"; then die "encrypt without --yes must exit 1 after counting"; fi
jq -e '.dry_run == true and .plaintext_values > 0 and .sealed_values == 0' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "encrypt without --yes must only count, not seal"; }

out="$("$CAPSA_BIN" encrypt --yes)" || die "encrypt --yes failed"
jq -e '.values_changed > 0' <<<"$out" >/dev/null || { printf '%s\n' "$out" >&2; die "encrypt --yes changed nothing"; }
out="$("$CAPSA_BIN" encrypt --dry-run)" || die "encrypt --dry-run failed"
jq -e '.plaintext_values == 0 and .sealed_values > 0' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "plaintext values remain after encrypt --yes"; }
sealed="$(sealed_concepts)"
if [ -n "$sealed" ]; then
  [ "$sealed" -gt 0 ] || die "no memory_concepts.content carries the enc1: prefix after encrypt --yes (count $sealed)"
  log "sealed concepts in the database: $sealed"
fi
sealed="$(sealed_skill_files)"
if [ -n "$sealed" ]; then
  [ "$sealed" -eq 6 ] || die "skill files carrying the enc1: prefix after encrypt --yes: $sealed, want 6"
  log "sealed skill files in the database: $sealed"
fi

# A different key is refused before anything is rewritten (both commands prove
# the key against what is sealed); the key of the run stays the same.
other_key="$("$CAPSA_BIN" keygen | jq -r .CAPSA_CONTENT_KEY)"
if CAPSA_CONTENT_KEY="$other_key" "$CAPSA_BIN" decrypt --yes >"$SMOKE_TMP/wrong-key.out" 2>"$SMOKE_TMP/wrong-key.err"; then
  cat "$SMOKE_TMP/wrong-key.out" >&2
  die "decrypt --yes with a different key was not refused"
fi
sealed="$(sealed_concepts)"
if [ -n "$sealed" ]; then
  [ "$sealed" -gt 0 ] || die "the refused decrypt with a different key changed the database"
fi
log "a different key: refused, nothing changed"

out="$("$CAPSA_BIN" decrypt --yes)" || die "decrypt --yes failed"
jq -e '.values_changed > 0' <<<"$out" >/dev/null || { printf '%s\n' "$out" >&2; die "decrypt --yes changed nothing"; }
out="$("$CAPSA_BIN" encrypt --dry-run)" || die "encrypt --dry-run failed"
jq -e '.sealed_values == 0 and .plaintext_values > 0' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "sealed values remain after decrypt --yes"; }
sealed="$(sealed_concepts)"
if [ -n "$sealed" ]; then
  [ "$sealed" -eq 0 ] || die "$sealed memory_concepts.content values still carry the enc1: prefix after decrypt --yes"
fi
sealed="$(sealed_skill_files)"
if [ -n "$sealed" ]; then
  [ "$sealed" -eq 0 ] || die "$sealed skill files still carry the enc1: prefix after decrypt --yes"
fi
# Unsealing rebuilds the full-text index: the search must answer again.
search_query "$AGENT_TOKEN"
jq -e --arg p "$EXPECT_PATH" '(.mode == "fts") and (.hits | map(.path) | index($p) != null)' <<<"$RESULT" >/dev/null \
  || { printf '%s\n' "$RESULT" >&2; die "full-text search did not find $EXPECT_PATH after decrypt"; }
log "search after decrypt: ok"

# ---------------------------------------------------------------------------
# 9. Revoke and stats
# ---------------------------------------------------------------------------
step 9 "token revoke, stats"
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
  and (.queries | map(select((.tool // .Tool) == "memory_search" and ((.calls // .Calls) >= 2))) | length == 1)' <<<"$out" >/dev/null \
  || { printf '%s\n' "$out" >&2; die "stats do not reflect the run"; }
log "stats: $(jq -c '{tokens, bundles: (.bundles | map({slug, concepts, pending_chunks}))}' <<<"$out")"

# ---------------------------------------------------------------------------
# 10. Cleanup runs in the EXIT trap.
# ---------------------------------------------------------------------------
log "OK: the smoke test passed"
