---
name: capsa-setup
description: Install and configure capsa — an encrypted memory and knowledge base for AI agents — as an MCP server for this user. Use when the user asks to set up capsa, install capsa, add persistent memory to an agent (Claude Code, Cursor, Cline, OpenCode, Claude Desktop), connect capsa MCP, import an OKF knowledge bundle into capsa, or troubleshoot a capsa server.
---

# capsa setup

capsa keeps an agent's memory and knowledge base — OKF markdown bundles — in
PostgreSQL with pgvector and serves them over MCP. The content is sealed at
rest (AES-256-GCM) and nothing is hosted but the database: one binary, or one
`docker compose up`. When this skill ends the user has: a running server on
loopback, a token in their MCP client, and (optionally) their knowledge
imported and searchable.

Work through the steps in order and verify each one before the next. Ask the
user only where a step says so; everything else is deterministic.

## 0. Preflight (one minute)

Run and read:

```bash
uname -s -m            # OS and arch, for the release asset name
docker info >/dev/null 2>&1 && echo docker:yes || echo docker:no
go version 2>/dev/null || echo go:no
psql --version 2>/dev/null || echo psql:no
printenv | grep -E '^CAPSA_' | sed 's/=.*/=<set>/'   # settings already present
```

Then decide the database, which is the only thing capsa needs from outside:

| the user has... | path |
|---|---|
| Docker, and "just make it work" | **A. Docker Compose** — Postgres + pgvector + capsa in one command |
| a PostgreSQL with pgvector, or a managed one (Supabase, Neon, RDS, Cloud SQL) | **B. Binary + their database** |
| a PostgreSQL *without* pgvector | still **B**: `capsa doctor` tells exactly how to add pgvector to their server, and the superuser creates the extension |
| no Docker at all, no database | **C. Fully native** — the binary, a locally installed PostgreSQL with pgvector, Ollama for embeddings, a service unit to keep it running |

Ask the user which one, in one sentence, unless the answer is obvious. Do not
install PostgreSQL unasked: offer it, or a managed database, and let them
choose. All three paths end in the same steps 2–8.

## 1. Install

### Path A — Docker Compose (recommended for a first setup)

```bash
mkdir -p ~/capsa && cd ~/capsa
curl -fsSLo docker-compose.yml https://raw.githubusercontent.com/svetlovtech/capsa/main/docker-compose.yml
docker compose up -d
docker compose ps            # postgres healthy, capsa running
```

The compose file starts `pgvector/pgvector:pg16` and capsa on
`127.0.0.1:8116`. Settings go in `~/capsa/.env` (see step 2); the compose file
reads `CAPSA_EMBEDDINGS_BASE_URL`, `CAPSA_EMBEDDINGS_API_KEY` and the content
key file from there. The rest of this skill uses `capsa ...` for the CLI: with
compose that is `docker compose exec capsa /capsa ...`, or install the binary
alongside (Path B) and point it at the same database — both talk to the same
Postgres, so the CLI and the server see the same data.

### Path B — Binary

Release assets are named `capsa_<version>_<os>_<arch>.tar.gz` (`.zip` on
Windows): linux amd64/arm64, darwin amd64/arm64 (Apple silicon is arm64),
windows amd64/arm64. Take the latest from
`https://github.com/svetlovtech/capsa/releases/latest`, verify it against
`checksums.txt`, unpack into a directory on `PATH`. With Go 1.27 installed,
`go install github.com/svetlovtech/capsa/cmd/capsa@latest` works too.

The shorter ways, when the user's system has them:

| System | Install |
| --- | --- |
| Linux, macOS | `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh \| sh` (downloads, checks `checksums.txt`, installs to `/usr/local/bin` or `~/.local/bin`; `--version vX.Y.Z`, `--prefix DIR`, `--dry-run`) |
| Debian, Ubuntu | `sudo apt install ./capsa_<version>_linux_amd64.deb` from the release |
| RHEL, Fedora | `sudo dnf install ./capsa_<version>_linux_amd64.rpm` |
| Alpine | `sudo apk add --allow-untrusted ./capsa_<version>_linux_amd64.apk` |
| Windows | `scoop bucket add capsa https://github.com/svetlovtech/capsa` then `scoop install capsa/capsa` |
| macOS | `brew install --cask https://raw.githubusercontent.com/svetlovtech/capsa/main/Casks/capsa.rb` (the binary is not signed with an Apple Developer ID; the cask clears the quarantine flag) |

```bash
capsa version
```

### Path C — fully native (no Docker anywhere)

**PostgreSQL with pgvector, installed on the host.** Install PostgreSQL 13 or
newer, then pgvector for that exact major version:

| OS | PostgreSQL | pgvector |
|---|---|---|
| Debian / Ubuntu | `sudo apt install postgresql-16` (PGDG repo) | `sudo apt install postgresql-16-pgvector` |
| RHEL / Rocky / Alma | PGDG repo, `dnf install postgresql16-server` | `dnf install pgvector_16` |
| macOS | `brew install postgresql@16`, or Postgres.app (pgvector ships inside it) | `brew install pgvector` |
| Windows | the EDB installer, or WSL with the Debian steps | build with Visual Studio's `nmake` from github.com/pgvector/pgvector, or use WSL |

Then create the database and its role. Make the role the **owner** of the
database: on PostgreSQL 15+ only the owner may create tables in `public`, and
capsa creates its own schema:

```sql
-- as the superuser (sudo -u postgres psql, or psql -U postgres)
CREATE USER capsa WITH PASSWORD 'choose-a-password';
CREATE DATABASE capsa OWNER capsa;
-- pgvector is not a "trusted" extension: the superuser enables it once, per database
\c capsa
CREATE EXTENSION IF NOT EXISTS vector;
```

Without the superuser step `capsa doctor --fix` stops at the pgvector check
and says exactly this; the rest (`GRANT`-free, since the role owns the
database) is nothing.

**Embeddings without Docker: Ollama as a native app** (ollama.com — macOS,
Windows, Linux). Pull a 1024-dimension model so it matches the stored vectors:

```bash
ollama pull bge-m3               # or qwen3-embedding:0.6b — check the size first:
ollama show bge-m3 | grep embedding   # must say "embedding length 1024"
```

Then `CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1`,
`CAPSA_EMBEDDINGS_MODEL=bge-m3`, no key. `bge-m3` wants no query instruction:
set `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION=` (empty); the Qwen3 models keep the
default instruction.

**Keep it running without Docker.** Offer a service unit once `capsa serve`
works in the foreground; ask before installing one.

systemd user unit (`~/.config/systemd/user/capsa.service`, then
`systemctl --user daemon-reload && systemctl --user enable --now capsa`;
`loginctl enable-linger "$USER"` so it survives logout):

```ini
[Unit]
Description=capsa — encrypted memory and knowledge base for AI agents
After=network-online.target

[Service]
EnvironmentFile=%h/.config/capsa/.env
ExecStart=%h/.local/bin/capsa serve
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
```

launchd (`~/Library/LaunchAgents/dev.capsa.plist` with
`EnvironmentVariables` holding the settings, `ProgramArguments`
`[capsa, serve]`, `KeepAlive` true, `RunAtLoad` true; then
`launchctl load` it). On Windows, a Task Scheduler entry "at logon" running
`capsa serve`, or the `sc create` wrapper of the user's choice.

## 2. Configure

Settings are environment variables with the `CAPSA_` prefix, or an env file
(a `.env` in the working directory, or the file named by `ENV_FILE`; the file
wins over the environment). Write the env file **next to the data** (the
compose directory, or `~/.config/capsa/.env`), never into a git repository.

| variable | required | value |
|---|---|---|
| `CAPSA_DATABASE_URL` | yes | `postgres://user:password@host:5432/capsa?sslmode=disable` — the database capsa owns; the binary creates and migrates the schema itself |
| `CAPSA_HTTP_ADDR` | no | `127.0.0.1:8116` (loopback). Keep it loopback unless the user runs a reverse proxy with TLS in front |
| `CAPSA_LOG_FORMAT` | no | `text` for a terminal, `json` for a log pipeline |
| `CAPSA_EMBEDDINGS_BASE_URL` | no | see below; empty = vector search off, full-text only |
| `CAPSA_EMBEDDINGS_API_KEY` | no | needed by a hosted provider, never by a local endpoint |
| `CAPSA_RERANK_BASE_URL` (+ `CAPSA_RERANK_API_KEY`, `CAPSA_RERANK_MODEL`, `CAPSA_RERANK_API`) | no | a rerank endpoint; empty = no reranker (see below) |
| `CAPSA_RERANK_CANDIDATES` / `CAPSA_RERANK_MIN_SCORE` | no | 20 / 0 |
| `CAPSA_TASK_LEASE_SECONDS` | no | 900 — how long a claim holds a task; a worker that goes silent loses it once the lease runs out |
| `CAPSA_CONTENT_KEY` | no | the content key, 32 bytes in base64 — see below |

**Embeddings — any OpenAI-compatible `/embeddings` endpoint. Ask the user
which, with these options (the stored vectors are 1024-wide; the `dimensions`
parameter is sent, so MRL models like OpenAI's `text-embedding-3-*` and
Qwen3 fit; a model with another size is refused with a clear message):**

| option | `CAPSA_EMBEDDINGS_BASE_URL` | `CAPSA_EMBEDDINGS_MODEL` | key | notes |
|---|---|---|---|---|
| OpenRouter — one key, every model | `https://openrouter.ai/api/v1` | `qwen/qwen3-embedding-8b` (default, the benchmark winner) or `perplexity/pplx-embed-v2-context-0.6b` (the file-level winner) | `CAPSA_EMBEDDINGS_API_KEY` | fractions of a cent per thousand queries; the provider sees the text it embeds; `CAPSA_EMBEDDINGS_INPUT_TYPE=true` (default) |
| OpenAI | `https://api.openai.com/v1` | `text-embedding-3-small` or `-large` | key | `dimensions=1024` is sent for you |
| Mistral | `https://api.mistral.ai/v1` | `mistral-embed` (1024) | key | |
| Voyage (embeddings) | `https://api.voyageai.com/v1` | `voyage-3` (1024) | key | |
| Ollama — native app or Docker, private | `http://127.0.0.1:11434/v1` | `qwen3-embedding:0.6b` (recommended local) or `bge-m3` (weaker: −8 points of R@5 in our benchmark) | none | `CAPSA_EMBEDDINGS_INPUT_TYPE=false`; `bge-m3` takes no query instruction: `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION=` (empty) |
| Text Embeddings Inference — private, fastest local | `http://127.0.0.1:8080/v1` | whatever TEI serves | none | `CAPSA_EMBEDDINGS_INPUT_TYPE=false` |
| vLLM — private | `http://127.0.0.1:8000/v1` | whatever vLLM serves | none | same |
| none for now | *(empty)* | — | — | search is full-text (Russian and English stemming); stored chunks are embedded by the worker once a provider appears (`capsa index`) |

Check a local model's size before committing to it: `ollama show <model> |
grep embedding` must say 1024. After the first import with embeddings on,
`capsa stats` must show `pending_chunks: 0`; a search through MCP answers
with `"mode": "vector"`.

**Reranker — optional, the second stage of search; recommend it when the
user wants the best quality (in our benchmark +8 points of R@1 over vectors
alone, at ~20 short documents per query).** Any rerank endpoint; the request
shape is inferred from the host unless `CAPSA_RERANK_API` says otherwise:

| provider | `CAPSA_RERANK_BASE_URL` | `CAPSA_RERANK_MODEL` | notes |
|---|---|---|---|
| OpenRouter | `https://openrouter.ai/api/v1` | `qwen/qwen3-reranker` or `voyage/rerank-3-lite` | `CAPSA_RERANK_API_KEY`; generic shape |
| Voyage | `https://api.voyageai.com/v1` | `rerank-3-lite` | `CAPSA_RERANK_API_KEY`; `x-api-key` is sent for you |
| Cohere | `https://api.cohere.com/v2` | `rerank-v4.0-fast` | `CAPSA_RERANK_API_KEY` |
| Jina | `https://api.jina.ai/v1` | `jina-reranker-v2-base-multilingual` | key |
| Text Embeddings Inference (local) | `http://127.0.0.1:8080/v1` | the model TEI serves | no key; e.g. `ghcr.io/huggingface/text-embeddings-inference:cpu-1.8` with `--model-id Qwen/Qwen3-Reranker-0.6B` |
| vLLM (local) | `http://127.0.0.1:8000/v1` | the model vLLM serves | no key |

Ollama has no rerank endpoint, so a local reranker is TEI or vLLM. A CPU
reranker takes seconds per query (tens of seconds with long documents): for a
laptop, recommend the hosted one or none. `CAPSA_RERANK_CANDIDATES` (20) is
how many of the best hits it sees; `CAPSA_RERANK_MIN_SCORE` (0 = off) drops
reranked hits below a relevance. When the reranker fails, search still answers
in the vector order and the result carries `"fallback_reason": "reranker
failed: ..."`. Verify: a search answers with `"mode": "vector+rerank"` and a
`"reranker"` name.

**Content key — explain in two sentences, then let the user choose:**
with a key, everything the agents write is sealed in the database and the key
is the only way back (a lost key is a lost database; keep it in a password
manager before anything is stored). Without a key the content is stored as is.

```bash
capsa keygen      # prints CAPSA_CONTENT_KEY and the warning
```

Prefer `CAPSA_CONTENT_KEY_FILE` pointing at a `chmod 600` file over the
variable (an environment is inherited by every child process; a file is not).
Set the key **before** the first import: rows written without it stay
plaintext until `capsa encrypt --yes` rewrites them (it only counts without `--yes`), which the server logs at every
start. Record where the key lives — the final report must say it.

## 3. Verify the database

```bash
export ENV_FILE=/path/to/.env     # or have the variables in the environment
capsa doctor --fix
```

`doctor` checks, in order: the URL, the connection (it names the exact cause:
wrong password, database missing, `pg_hba.conf`), PostgreSQL ≥ 13, pgvector —
on the server, created in this database, version ≥ 0.7.0 (`halfvec`) — that
this role may create tables, and applies the schema. `--fix` creates the
extension when the server has it and the role may; nothing else is changed.
Every failed check prints a `fix` with the command for the environment (Docker
image, `apt install postgresql-16-pgvector`, Homebrew, managed clouds). When
`"ready": true`, continue.

## 4. Run the server

```bash
capsa serve &            # or: docker compose up -d
capsa ready              # prints ok when /readyz answers
curl -s http://127.0.0.1:8116/healthz
```

Routes: MCP at `/mcp`, admin API at `/api/admin`, health at `/healthz` and
`/readyz`. Everything but health needs a bearer token. For a long-lived
install without Docker, use the service unit from Path C; compose has
`restart: unless-stopped`.

## 5. Tokens

Two kinds, both made once and shown once:

```bash
capsa token create --name admin --scopes admin                       # for /api/admin and /admin/
capsa token create --name <client>-<user> --scopes read,write        # for the MCP client
```

Optional `--bundles kb,ops` limits a token to those bundles. Scopes are
`read`, `write`, `admin`; an MCP client needs `read,write` to remember
things. Hand each secret to the user through the channel they choose
(a password manager, the client's config file) — never into a repository, a
commit, a shared chat log, or a file other users can read. Do not reuse the
admin token in an MCP client.

## 6. Connect the MCP client

Server address `http://127.0.0.1:8116/mcp`, header
`Authorization: Bearer <token>`. Streamable HTTP.

Claude Code:

```bash
claude mcp add --transport http capsa http://127.0.0.1:8116/mcp --header "Authorization: Bearer <token>"
```

Claude Desktop (`claude_desktop_config.json`), Cursor / Windsurf
(`.cursor/mcp.json`), Cline — clients differ on the type name; use what the
client's docs call Streamable HTTP (`"type": "streamable-http"` or `"http"`,
or no type with `"url"`):

```json
{
  "mcpServers": {
    "capsa": {
      "type": "streamable-http",
      "url": "http://127.0.0.1:8116/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

OpenCode (`~/.config/opencode/opencode.json` or the project's `opencode.json`):

```json
{
  "mcp": {
    "capsa": {
      "type": "remote",
      "url": "http://127.0.0.1:8116/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

Then prove it without the client, so a later client problem is the client's:

```bash
curl -s http://127.0.0.1:8116/mcp \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

`tools/list` answers with `memory_search`, `memory_get`, `memory_list`,
`memory_remember`, `memory_put`, `memory_deprecate` and `memory_whoami`. The tools
the user will see:

| tool | does | scope |
|---|---|---|
| `memory_search` | semantic (or full-text) search over current concepts; `bundle`, `type`, `tags`, `limit`, `include_deprecated` | read |
| `memory_get` | one concept by `bundle` + `path`, with content and frontmatter | read |
| `memory_list` | concepts of a bundle by `prefix` | read |
| `memory_remember` | append a raw note to the bundle's episode log — the cheap way to remember | write |
| `memory_put` | store or replace a concept from a markdown document (needs `type:` in the frontmatter) | write |
| `memory_deprecate` | mark a concept deprecated, optionally `superseded_by` another path | write |

## 7. Bring the knowledge in

A bundle is a directory of markdown: each concept file carries YAML
frontmatter with a `type:` (Fact, Decision, Playbook, How-to, Reference —
any string is allowed), an optional `status` (`draft`, `stable`,
`deprecated`), `tags`, and links to other concepts by path. Plain markdown
without frontmatter can be imported too with `--wrap`, which synthesizes the
frontmatter.

```bash
capsa import --dir ~/notes/kb --slug kb            # --prune drops concepts deleted from the directory
capsa stats                                       # concepts stored; pending = chunks still waiting for an embedding
capsa index                                       # embeds pending chunks (needs an embeddings endpoint)
```

Re-importing is cheap: unchanged concepts (same content hash) are skipped,
changed ones get a new version. To get the knowledge back out:
`capsa export --slug kb --dir /tmp/kb` — the same files, plus a regenerated
`index.md`.

## 8. Hand over

End with a short report: what was installed and where, the server address,
**where the content key and the tokens are stored** (not their values), which
embeddings option is active, what was imported, and the one command to check
it is alive (`capsa ready`). Mention the two operations the user will need
eventually: `pg_dump` for backups (the database is the whole state, the key is
not in it) and `capsa encrypt --yes` if content was stored before the key was set.

## Troubleshooting

| symptom | cause | fix |
|---|---|---|
| `401` from `/mcp` | no or malformed `Authorization` header | `Authorization: Bearer <token>` exactly |
| `403` from `/mcp` | token revoked, unknown, or lacking the scope the tool needs | `capsa token create ... --scopes read,write` |
| `403` from `/api/admin` | the token has no `admin` scope | use the admin token |
| doctor: `pgvector ... not installed on this PostgreSQL server` | the server lacks the extension files | the `fix` text names the package per platform; Docker users switch to `pgvector/pgvector:pg16`; then `capsa doctor --fix` |
| doctor: `not created in this database` | extension present, not enabled here | `capsa doctor --fix`; if it fails on privilege (pgvector is not "trusted"), once as a superuser: `CREATE EXTENSION vector;` in the capsa database |
| doctor: `needs 0.7.0 or newer` | old pgvector | upgrade the package, then `ALTER EXTENSION vector UPDATE;` |
| server refuses to start: `sealed but no content key` | the key is missing from the environment | restore `CAPSA_CONTENT_KEY` / `CAPSA_CONTENT_KEY_FILE` — the same key, not a new one |
| server refuses to start: `does not open the stored content` | a different key | find the original key; without it the sealed content is unrecoverable |
| server warns `N content values are still in plaintext` | content was stored before the key was set | `capsa encrypt` (counts), then `capsa encrypt --yes` |
| search finds nothing after an import | no embeddings endpoint → full-text only, or chunks still pending | `capsa stats` shows `pending`; `capsa index`; or set an embeddings endpoint and restart |
| `address already in use` | 8116 taken | `CAPSA_HTTP_ADDR=127.0.0.1:<other port>` |
| server log: `embedding provider failed, searching full-text` | the embeddings endpoint is down, refuses the model, or returns another size | `curl` the endpoint's `/embeddings` with the model name; check `ollama show <model> \| grep embedding` says 1024 |
| search answers `"mode": "vector"` though a reranker is configured, with a `fallback_reason` | the reranker failed (key, model name, endpoint down) | read the reason; `curl -X POST $CAPSA_RERANK_BASE_URL/rerank ...` by hand |
| `embeddings API returned N dimensions, want 1024` | the model's size differs | pick a 1024-dimension model, or a migration is needed before another size can be stored |
| MCP client says the server is unreachable | the server binds loopback and the client runs elsewhere (container, VM, WSL) | expose it deliberately: a reverse proxy with TLS in front, or `CAPSA_HTTP_ADDR=0.0.0.0:8116` on a trusted network — tokens still gate every route |

## Rules for the agent

- Never write a token, the content key, or the database password into a
  repository, a commit message, a log you share, or any file with wider
  permissions than the user's own.
- Never run `capsa decrypt` without the user's explicit yes — it rewrites
  every sealed row back to plaintext (the command itself asks for `--yes`).
- Never generate a content key without telling the user, in the final report,
  exactly where it was stored.
- Default to loopback and to least privilege: a `read,write` token for the
  client, the `admin` token only for administration, `-bundles` when the user
  names one knowledge base.
- Verify each step's output before moving on; when a step fails, show the
  user the exact error and the fix, not a guess.
