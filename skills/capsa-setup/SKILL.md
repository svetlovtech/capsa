---
name: capsa-setup
description: Install and configure capsa — a memory and knowledge base for AI agents — as an MCP server for this user. Use when the user asks to set up capsa, install capsa, add persistent memory to an agent (Claude Code, Cursor, Cline, OpenCode, Claude Desktop), connect capsa MCP, import an OKF knowledge bundle or a directory of skills into capsa, use one capsa database from another machine, or troubleshoot a capsa server.
---

# capsa setup

capsa keeps an agent's memory and knowledge base — OKF markdown bundles — in
PostgreSQL with pgvector and pg_search (ParadeDB) and serves them over MCP: search by meaning and by
words, whole-file reads, writes under a version check, a queue of remembered
notes an agent consolidates, tasks with a lease, skills with their files. It
stores plaintext in the database — there is no encryption setting (it was
removed in 0.2.0; a database that 0.1.0 sealed is opened by `capsa
decrypt`, step 2). Nothing is hosted but the
database: one binary, or one `docker compose up`. When this skill ends the
user has: a running server on loopback, a token in their MCP client, and
(optionally) their knowledge imported and searchable.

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
| Docker, and "just make it work" | **A. Docker Compose** — PostgreSQL (ParadeDB's image: pg_search and pgvector) + capsa in one command |
| a PostgreSQL that already has pg_search 0.27+ and pgvector 0.7+ — PostgreSQL 15+ — or a managed one (Supabase, Neon, RDS, Cloud SQL) | **B. Binary + their database**. Check first that the service carries **pg_search**: capsa does not run without it, and which managed services have it was not verified on 2026-12-04 — read the service's own extension list |
| a PostgreSQL *without* pg_search or pgvector | still **B**: `capsa doctor` tells exactly how to add each to their server — pg_search is a package for PostgreSQL 15+ and must be preloaded by the server — and the superuser creates the extensions |
| no Docker at all, no database | **C. Fully native** — the binary, a locally installed PostgreSQL with pgvector and pg_search, Ollama for embeddings, a service unit to keep it running |

Ask the user which one, in one sentence, unless the answer is obvious. Do not
install PostgreSQL unasked: offer it, or a managed database, and let them
choose. All three paths end in the same steps 2–8.

## 1. Install

### Path A — Docker Compose (recommended for a first setup)

```bash
git clone --depth 1 https://github.com/svetlovtech/capsa.git ~/capsa && cd ~/capsa
docker compose up -d --build     # builds the image from the clone (a Go build: a few minutes the first time)
docker compose ps                # postgres healthy, capsa running
```

The clone is needed: the compose file builds the image from the checkout
(`build: .`), so a directory that holds only `docker-compose.yml` fails with
`failed to read dockerfile`. It starts `paradedb/paradedb:0.27.1-pg17` —
PostgreSQL 17 with pg_search and pgvector, pg_search preloaded — and capsa on
`127.0.0.1:8116`. These settings reach the container from `~/capsa/.env`:
the embeddings block (`CAPSA_EMBEDDINGS_BASE_URL`, `CAPSA_EMBEDDINGS_API_KEY`,
`CAPSA_EMBEDDINGS_MODEL`, `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION`,
`CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`, the fallback pair,
`CAPSA_EMBEDDINGS_DATA_COLLECTION`), the four `CAPSA_RERANK_*`,
`CAPSA_TOOLS`, `CAPSA_VECTOR_EF_SEARCH`,
`CAPSA_TASK_LEASE_SECONDS` and `CAPSA_LOG_LEVEL` — and no other does
(`CAPSA_EMBEDDINGS_DIM`, the document prefix, `CAPSA_RERANK_CANDIDATES` /
`CAPSA_RERANK_MIN_SCORE`, `CAPSA_INDEX_INTERVAL_SECONDS`,
`CAPSA_INSTRUCTIONS_FILE` and `CAPSA_MCP_MAX_RESULT_BYTES` keep the binary's
defaults: one of those needs its own line in the compose file, or the binary
of Path B). An Ollama on the host is reachable from the
container by `host.docker.internal` (on Linux too: the compose file maps
it), so a private, local setup is two lines in that file:

```dotenv
CAPSA_EMBEDDINGS_BASE_URL=http://host.docker.internal:11434/v1
CAPSA_EMBEDDINGS_MODEL=bge-m3
```

The container stores plaintext; nothing in that file can change it.
The rest of this skill uses `capsa ...` for the CLI: with compose that is
`docker compose exec capsa /capsa ...`, or install the binary alongside
(Path B) and point it at the same database — both talk to the same Postgres,
so the CLI and the server see the same data.

### Path B — Binary

Release assets are named `capsa_<version>_<os>_<arch>.tar.gz` (`.zip` on
Windows): linux amd64/arm64, darwin amd64/arm64 (Apple silicon is arm64),
windows amd64/arm64. Take the latest from
`https://github.com/svetlovtech/capsa/releases/latest`, verify it against
`checksums.txt`, unpack into a directory on `PATH`. With Go 1.27 installed,
`go install github.com/svetlovtech/capsa/cmd/capsa@latest` works too.

The shorter ways, when the user's system has them. Check the right column
before you promise a row: the assets of the latest release at
`https://github.com/svetlovtech/capsa/releases/latest`.

| System | Install | Available |
| --- | --- | --- |
| Linux, macOS | `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh \| sh` (downloads the latest archive, checks `checksums.txt`, installs to `/usr/local/bin` or `~/.local/bin`; `--version vX.Y.Z`, `--prefix DIR`, `--dry-run`) | from the release that pushes it — the script is in the tree, and its URL answered 404 on 2026-12-03 (0.1.0 was the latest release) |
| Debian, Ubuntu | `sudo apt install ./capsa_<version>_linux_amd64.deb` from the release | from the first release with Linux packages — 0.1.0 has archives only |
| RHEL, Fedora | `sudo dnf install ./capsa_<version>_linux_amd64.rpm` | the same |
| Alpine | `sudo apk add --allow-untrusted ./capsa_<version>_linux_amd64.apk` | the same |
| Windows | `scoop bucket add capsa https://github.com/svetlovtech/capsa` then `scoop install capsa/capsa` | when `capsa.json` is at the repository root — not before the first release that writes it back |
| macOS | `brew install --cask https://raw.githubusercontent.com/svetlovtech/capsa/main/Casks/capsa.rb` (the binary is not signed with an Apple Developer ID; the cask clears the quarantine flag) | when `Casks/capsa.rb` is at the repository root — the same |

Check before you offer a row of the right column: the release's assets at
`https://github.com/svetlovtech/capsa/releases/latest`, or a 200 from the
manifest URL. If they are not there yet, use the archive.

```bash
capsa version
```

### Path C — fully native (no Docker anywhere)

**PostgreSQL 15 or newer, with pgvector and pg_search, installed on the
host.** capsa needs **PostgreSQL 15+ with pgvector 0.7+ and pg_search 0.27+
(ParadeDB)**, each for that exact major version. pg_search's packages are on
ParadeDB's GitHub Releases (`github.com/paradedb/paradedb/releases`; take the
file of the current release, 0.27.1 on 2026-12-04), and after installing one
the server must load the library: add `pg_search` to `shared_preload_libraries`
in `postgresql.conf` — `SHOW config_file;` names it; keep the libraries
already listed — and restart PostgreSQL (docs.paradedb.com, read 2026-12-04).

| OS | PostgreSQL | pgvector | pg_search |
|---|---|---|---|
| Debian 12/13, Ubuntu 24.04/26.04 | `sudo apt install postgresql-17` (PGDG repo) | `sudo apt install postgresql-17-pgvector` | the `.deb` of the release for the major and the codename — `postgresql-17-pg-search_0.27.1-1PARADEDB-bookworm_amd64.deb` (Debian 12), `-trixie` (13), `-noble` (Ubuntu 24.04), `-resolute` (26.04) — then `sudo apt install -y /tmp/pg_search.deb` |
| RHEL / Rocky / Alma 9 and 10 | PGDG repo, `dnf install postgresql17-server` | `dnf install pgvector_17` | `pg_search_17-0.27.1-1PARADEDB.el9.x86_64.rpm` (`el10` for RHEL 10, `aarch64` for arm64): `sudo dnf install -y /tmp/pg_search.rpm` |
| macOS 15/26, Apple Silicon | Postgres.app (PostgreSQL 18), or a build | ships inside Postgres.app | the `.pkg` of the release for the major — `pg_search@17--0.27.1.arm64_sequoia.pkg` (`tahoe` for 26) — or the installer from Postgres.app's extensions page |
| Windows | the EDB installer, or WSL with the Debian steps | build with Visual Studio's `nmake` from github.com/pgvector/pgvector, or use WSL | ParadeDB publishes no Windows package: WSL with the Debian steps, or a container |

ParadeDB's own image is the shortcut on any of them: a container of
`paradedb/paradedb:0.27.1-pg17` on a loopback port is a PostgreSQL with both
extensions and nothing to install.

Then create the database and its role. Make the role the **owner** of the
database: on PostgreSQL 15+ only the owner may create tables in `public`, and
capsa creates its own schema. The role owns capsa's tables and nothing else,
and the password is stored as SCRAM:

```sql
-- as the superuser (sudo -u postgres psql, or psql -U postgres)
CREATE USER capsa WITH PASSWORD 'choose-a-password';
CREATE DATABASE capsa OWNER capsa;
-- neither extension is "trusted": the superuser enables them once, per database
-- (pg_search brings pgvector with it; it needs pg_search in shared_preload_libraries and a restart first)
\c capsa
CREATE EXTENSION IF NOT EXISTS pg_search CASCADE;
```

Without the superuser step `capsa doctor --fix` stops at the extension checks
and says exactly this; the rest (`GRANT`-free, since the role owns the
database) is nothing. Keep the database on loopback or a Unix socket
(`listen_addresses`, `pg_hba.conf`), and `scram-sha-256` for the password:
capsa is as safe as its PostgreSQL, and the README's "The database's
protection" section has the whole recipe, encrypted backups included —
pgBackRest and WAL-G encrypt nothing unless their cipher setting is on.

**Embeddings without Docker: Ollama as a native app** (ollama.com — macOS,
Windows, Linux). Pull a 1024-dimension model so it matches the stored vectors:

```bash
ollama pull bge-m3               # or qwen3-embedding:0.6b — check the size first:
ollama show bge-m3 | grep embedding   # must say "embedding length 1024"
# without the CLI, the API says the same: bert.embedding_length
curl -s localhost:11434/api/show -d '{"model":"bge-m3"}' | grep -o '"bert.embedding_length":[0-9]*'
```

Then `CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1`,
`CAPSA_EMBEDDINGS_MODEL=bge-m3`, no key. `bge-m3` wants no query instruction
and needs nothing set: leave `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` unset, and
capsa gives each model what it needs (the Qwen3 models get theirs). Warn
about speed when the machine has no GPU: a local model on a CPU can be
slower than the 30 s an embeddings request gets by default (on a CPU-only
Ollama here `bge-m3` took 4–6 s a chunk, 2026-12-03). A batch that runs out
of the time is split in halves down to one text, so the chunks go through a
few at a time; a chunk the model cannot embed in time on its own still ends
an import with `context deadline exceeded`, and `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`
gives more time — the troubleshooting table has the rows.

**Keep it running without Docker.** Offer a service unit once `capsa serve`
works in the foreground; ask before installing one.

systemd user unit (`~/.config/systemd/user/capsa.service`, then
`systemctl --user daemon-reload && systemctl --user enable --now capsa`;
`loginctl enable-linger "$USER"` so it survives logout):

```ini
[Unit]
Description=capsa — memory and knowledge base for AI agents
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
| `CAPSA_EMBEDDINGS_BASE_URL` | no | see below; empty = search on the words alone (the fallback) |
| `CAPSA_EMBEDDINGS_API_KEY` | no | needed by a hosted provider, never by a local endpoint |
| `CAPSA_EMBEDDINGS_MODEL` | no | `qwen/qwen3-embedding-8b` by default; recorded with every vector, so switching it is this changed and `capsa index` run |
| `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` | no | unset: what the named model needs (`bge-m3` gets none, a Qwen3 embedding model gets Qwen's); an explicit value is sent as written |
| `CAPSA_EMBEDDINGS_FALLBACK_URL`, `CAPSA_EMBEDDINGS_FALLBACK_API_KEY` | no | a second endpoint serving the same model, asked once when the first fails in a way that can change; it sees every text the first one does |
| `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` | no | `30`: how long one embeddings request gets, in seconds (at least 1). A batch that runs out of it is split in halves down to one text, so a slow local model embeds a few chunks at a time; raise it for a slow model |
| `CAPSA_EMBEDDINGS_DATA_COLLECTION` | no | `deny` with OpenRouter: asks its providers not to keep the text (a request, not a guarantee); leave empty for any other endpoint |
| `CAPSA_VECTOR_EF_SEARCH` | no | 100: how many candidates the vector index walks; matters from 100,000 chunks on, when the index is built |
| `CAPSA_RERANK_BASE_URL` (+ `CAPSA_RERANK_API_KEY`, `CAPSA_RERANK_MODEL`, `CAPSA_RERANK_API`) | no | a rerank endpoint; empty = no reranker (see below) |
| `CAPSA_RERANK_CANDIDATES` / `CAPSA_RERANK_MIN_SCORE` | no | 20 / 0 |
| `CAPSA_INDEX_INTERVAL_SECONDS` | no | 120 — how often the worker embeds what a write left pending and returns expired task leases |
| `CAPSA_TASK_LEASE_SECONDS` | no | 900 — how long a claim holds a task; an agent that goes silent loses it once the lease runs out |
| `CAPSA_TOOLS` | no | empty = all five tool groups — `memory`, `consolidate`, `tasks`, `skills`, `lint`; `memory` is always on, an unknown name is refused at start, and a token sees the enabled groups its scopes allow. `CAPSA_TOOLS=memory` makes a memory server that is only a memory |
| `CAPSA_MCP_MAX_RESULT_BYTES` | no | 32768 — no MCP answer is larger as JSON; a longer one is cut and says so (`truncated`, `next_offset`, `next_cursor`); at least 1024 |
| `CAPSA_INSTRUCTIONS_FILE` | no | empty = the built-in instructions every client reads; a file must hold something (at most 16 KiB) |

**Embeddings — any OpenAI-compatible `/embeddings` endpoint. Ask the user
which, with these options (the stored vectors are 1024-wide; the `dimensions`
parameter is sent, so MRL models like OpenAI's `text-embedding-3-*` and
Qwen3 fit; a model with another size is refused with a clear message):**

| option | `CAPSA_EMBEDDINGS_BASE_URL` | `CAPSA_EMBEDDINGS_MODEL` | key | notes |
|---|---|---|---|---|
| OpenRouter — one key, every model | `https://openrouter.ai/api/v1` | `qwen/qwen3-embedding-8b` (default, the benchmark winner: strict R@5 93 %) or `perplexity/pplx-embed-v2-context-0.6b` (90 %; also embeds images) | `CAPSA_EMBEDDINGS_API_KEY` | $0.010 per 1M tokens for the default (OpenRouter's catalogue, 2026-12-03); the provider sees the text it embeds — `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` asks it not to keep the text; `CAPSA_EMBEDDINGS_INPUT_TYPE=true` (default) |
| OpenAI | `https://api.openai.com/v1` | `text-embedding-3-small` or `-large` | key | `dimensions=1024` is sent for you |
| Ollama — native app or Docker, private | `http://127.0.0.1:11434/v1` | `bge-m3` (the measured local model: strict R@5 91 %) or `qwen3-embedding:0.6b` (1024 dims; not in the benchmark reports) | none | no query instruction to set; slow on a CPU (above) |
| Text Embeddings Inference — private, fastest local | `http://127.0.0.1:8080/v1` | whatever TEI serves | none | `CAPSA_EMBEDDINGS_INPUT_TYPE=false` if the endpoint rejects the field |
| vLLM — private | `http://127.0.0.1:8000/v1` | whatever vLLM serves | none | same |
| none for now | *(empty)* | — | — | search runs on the words alone, in any script — BM25 through pg_search; a fallback, not a peer: on the benchmark corpus it finds 56 % R@5 where the vectors find 87 % (`docs/eval/agentops_okf.md`). Stored chunks are embedded by the worker once a provider appears (`capsa index`) |

Check a local model's size before committing to it: `ollama show <model> |
grep embedding` must say 1024. After the first import with embeddings on,
`capsa stats` must show `pending_chunks: 0`; a search through MCP answers
with `"mode": "vector"`.

**Reranker — optional, the second stage of search; off by default, and only
when the user asks for it.** The cross-encoder stage has no benchmark report
under `docs/eval`: expect no measured gain, and the provider sees the query
and the candidate texts in plaintext. Any rerank endpoint; the request shape
is inferred from the host unless `CAPSA_RERANK_API` says otherwise:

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
laptop, recommend none. `CAPSA_RERANK_CANDIDATES` (20) is how many concepts
it sees — the best chunk of each; `CAPSA_RERANK_MIN_SCORE` (0 = off) drops reranked hits below a
relevance. When the reranker fails, search still answers in the vector order
and the result carries `"fallback_reason": "reranker failed: ..."`. Verify: a
search answers with `"mode": "vector+rerank"` and a `"reranker"` name.

**Plaintext — and a 0.1.0 key is the one thing to look for.** capsa has no
encryption: say first that the content is stored as plaintext and is as safe
as its PostgreSQL — loopback or a Unix socket, SCRAM, a dedicated role, an
encrypted volume, and backups encrypted by the operator. Then look for what
capsa 0.1.0 ran with: if the environment or the env file still names
`CAPSA_CONTENT_KEY` or `CAPSA_CONTENT_KEY_FILE`, **every command but one
refuses** — `CAPSA_CONTENT_KEY is set: capsa stores plaintext and seals
nothing, and the key is no longer a setting. To leave a database that capsa
0.1.0 sealed, run capsa decrypt --yes with the key that sealed it … then
remove CAPSA_CONTENT_KEY and CAPSA_CONTENT_KEY_FILE … and run this command
again` — and the database may hold sealed rows, which the server refuses to
start on. The one way out, with that key still set:

```bash
capsa decrypt --dry-run   # values_to_change, sealed_values, plaintext_values; exits 0
capsa decrypt --yes       # opens every value; its `next` says the rest
```

`values_to_change: 0` means nothing was sealed: remove both variables and go
on. Above zero, `capsa decrypt --yes` rewrites in one transaction — it proves
the key against the first sealed value of every table first, and a key that
does not open what is stored changes nothing — so run it when agents are
idle. **Then remove both variables** from the environment and the env file:
while one is set, no other command runs. Without the key the rows stay
sealed: say so, do not improvise. Record in the final report that the
installation stores plaintext and is protected by its database's settings.

## 3. Verify the database

```bash
export ENV_FILE=/path/to/.env     # or have the variables in the environment
capsa doctor --fix
```

`doctor` checks, in order: the URL, the connection (it names the exact cause:
wrong password, database missing, `pg_hba.conf`), PostgreSQL ≥ 13, pgvector —
on the server, created in this database, version ≥ 0.7.0 (`halfvec`) —
pg_search — on the server, version ≥ 0.27.0, preloaded by the server
(`shared_preload_libraries`), created in this database — that this role may
create tables, and applies the schema. `--fix` creates an extension when the
server has it and the role may; nothing else is changed. Every failed check
prints a `fix` with the command for the environment: for pg_search the
ParadeDB image, its packages on GitHub Releases, `shared_preload_libraries` and
a restart; for pgvector the `apt`/`dnf`/Homebrew package, managed clouds. A
row with `"status": "warn"` leaves `"ready": true`: read its `fix` (the
troubleshooting table has them). When `"ready": true`, continue.

## 4. Run the server

```bash
capsa serve &            # or: docker compose up -d
capsa ready              # prints ok when /readyz answers
curl -s http://127.0.0.1:8116/healthz
```

Routes: MCP at `/mcp` and over stdio (`capsa mcp`), admin API at
`/api/admin`, the admin console at `/admin/`, health at `/healthz` and
`/readyz`. Everything but health and the
console's static page needs a bearer token. The console works by task — a
status strip (health, version, how the stored content sits, vector search, pending
chunks, the episodes waiting), browsing and editing concepts, a search
preview, the episode queue with its mark, tokens, the query
log and the audit log — and takes the admin token in the browser tab; a
bundle-restricted admin token gets Browse and Search only. The admin API
also has the lint, task and skill routes (`docs/lint.md`,
`docs/tasks-skills.md` §5), which the console does not show yet. For a
long-lived install without Docker, use the service unit from Path C; compose
has `restart: unless-stopped`.

## 5. Tokens

Two kinds, both made once and shown once:

```bash
capsa token create --name admin --scopes admin                       # for /api/admin and /admin/
capsa token create --name <client>-<user> --scopes read,write        # for the MCP client
```

`--client <name>` makes `token create` print the client's entry too, in the
answer's `client_config`: `--client opencode|claude-code|claude-desktop|cursor|codex`,
over HTTP by default (`--transport http`: `--url`, or
`http://<host>:<port>/mcp` from `CAPSA_HTTP_ADDR`) or as a process
(`--transport stdio`: `capsa mcp`, handed the configuration by reference —
the entry carries `ENV_FILE`, the env file in use as an absolute path, and
the token; there must be one: `capsa config export --out FILE` first, a
usage error otherwise — so no secret of the configuration enters a client's file).
`claude-desktop` takes stdio only. Prefer it to the JSON blocks of step 6.

Optional `--bundles kb,ops` limits a token to those bundles. The slugs must
exist already — capsa resolves them to bundle ids at creation and answers
`capsa: bundle not found` otherwise — so a restricted token is minted after
step 7 (the import), or after the bundle is created in the admin console.
Scopes are `read`, `write`, `skills`, `admin`; an MCP client needs
`read,write` to remember things, and `skills` (a separate scope — `write`
does not imply it, and neither does `admin`) only for a client that may
change the skills it runs under. Hand each secret to the user through the channel they choose
(a password manager, the client's config file) — never into a repository, a
commit, a shared chat log, or a file other users can read. Do not reuse the
admin token in an MCP client.

## 6. Connect the MCP client

Server address `http://127.0.0.1:8116/mcp`, header
`Authorization: Bearer <token>`. Streamable HTTP. `capsa token create
--client <name>` (step 5) prints each entry with the token in it; by hand:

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

OpenCode V2 (`~/.config/opencode/opencode.json` or the project's
`opencode.json`) keeps its servers under `mcp.servers`; V1 takes the same
object directly under `mcp`:

```json
{
  "mcp": {
    "servers": {
      "capsa": {
        "type": "remote",
        "url": "http://127.0.0.1:8116/mcp",
        "oauth": false,
        "headers": { "Authorization": "Bearer {env:CAPSA_TOKEN}" }
      }
    }
  }
}
```

A client on the same host can also run the server as a process — `capsa mcp`
over stdio, every call made as the token in `CAPSA_TOKEN` (exit 2 without
it, exit 1 for a token that is not active) and the service's configuration
read as every command reads it. The entry `capsa token create --client
opencode --transport stdio` prints, with `ENV_FILE` set, is this shape:

```json
{
  "mcp": {
    "servers": {
      "capsa": {
        "type": "local",
        "command": ["/usr/local/bin/capsa", "mcp"],
        "environment": { "ENV_FILE": "/home/me/.config/capsa.env", "CAPSA_TOKEN": "<token>" }
      }
    }
  }
}
```

The token is in the process's environment, so give a stdio server the least
token that suffices. Over stdio a client initializes the session before its
first call — a `tools/list` sent first is refused as "invalid during session
initialization"; the clients above do it in their own order.

Then prove it without the client, so a later client problem is the client's:

```bash
curl -s http://127.0.0.1:8116/mcp \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

`tools/list` answers with the tools the configuration enables and the
token's scopes allow: with every group on, a `read,write` token sees 18
tools (20 for every scope, 10 for `read`); with `CAPSA_TOOLS=memory`, 9 for
`read,write`. The catalog is printed into the model's context on every turn
in a Code Mode client: 23 936 B for that `read,write` token with every
group, 26 190 B with every scope, 11 001 B for a memory-only `read,write`
token (measured 2026-12-03), which is the reason to set `CAPSA_TOOLS`. The
tools the user will see:

| tool | does | scope |
|---|---|---|
| `memory_search` | find concepts by meaning — or by words, when no embeddings provider answers (`mode: fts`); `bundle`, `type`, `tags`, `limit`, `include_deprecated`, `fields` (the keys each hit carries: `path`, `score` is the search-then-get pattern) | read |
| `memory_get` | one concept by `bundle` + `path`, with content, frontmatter and neighbours; `offset`, `limit` when the byte budget cut it | read |
| `memory_list` | concepts of a bundle by `prefix`, pages of 100 behind a cursor; `fields` as on the search | read |
| `memory_put` | store or replace a concept from a markdown document (needs `type:` in the frontmatter); `expected_version` (absent: no check, `0`: create only, `n`: must match); `derived_from` names the episodes it consolidates | write |
| `memory_edit` | replace, append, delete or rename one section of a concept by its heading, with `expected_version`; the frontmatter is left as it is; a task is refused | write |
| `memory_deprecate` | mark a concept deprecated, optionally `superseded_by` another path; `expected_version` | write |
| `memory_remember` | append a raw note to the bundle's episode log — the cheap way to remember; not searched; an agent consolidates the queue | write |
| `memory_inbox` | the bundle's waiting episodes, grouped by likeness, each group with its nearest concepts as candidates — suggestions, not decisions; `cursor`, `limit`, or one `episode` with `offset` | read |
| `memory_consolidate` | mark episodes consolidated — `applied` with the `paths` written, `noop`, or `review` with a `task` — so the inbox stops listing them; changes no concept | write |
| `memory_changes` | what changed since a cursor (the audit log's row id) — identifiers and versions only, no content; an absent `since` is a baseline at the head | read |
| `memory_whoami` | this token: name, scopes, bundles, the server's `version` and `catalog_hash` | any valid token |
| `okf_lint` | check a stored bundle, one concept, or a draft against OKF v0.3; `fix: none`, `dry_run` or `apply` | read; `write` for `apply` |
| `task_create` | a task: `title`, `description?`, `path?`, `depends_on?[]`, `body?`, `derived_from?[]` (episodes it comes from) | write |
| `task_list` | a bundle's open tasks by default (`status` for another one, `all` for every): status, dependencies, `ready`, the live lease | read |
| `task_claim` | take the lease of a task by `path` (again, to renew it), or of the next ready one with `next: true` and `prefix?` | write |
| `task_update` | `action: complete`, `fail` or `release`, with `reason?` | write |
| `skill_list` | the current skills of a bundle, by name | read |
| `skill_get` | one skill by `name` — `content` is its `SKILL.md` and `files` its other files; with `file`, that file's text, windowed | read |
| `skill_put` | store or update a skill under `skills/<name>`: `name`, `description`, `body`, `files` (the whole set of its files — omitted leaves them, `[]` removes them), `expected_version?`; one transaction | skills |
| `skill_deprecate` | retire a skill, optionally `superseded_by` | skills |

When several agents write to the same memory, tell the client's agent what
holds today — nothing is pushed, it is all pull (`docs/mcp.md` §6a):
`memory_changes` lists what changed since a cursor, identifiers and
versions only, and the agent refetches those paths and compares versions;
`memory_whoami`'s
`catalog_hash` changes when the server's catalog did — after an upgrade or
an edited `CAPSA_TOOLS` — which means `tools/list` again; and for a client
that should act on a change by itself, an OpenCode automation — a Code Mode
script on an interval that polls and steers the session (the scripts are in
`docs/mcp.md` §6a for the feed and §6b for the inbox, both verified end to
end on 2026-12-03). Server push waits for the SDK; do not promise it.

## 7. Bring the knowledge in

A bundle is a directory of markdown: each concept file carries YAML
frontmatter with a `type:` (Fact, Decision, Playbook, How-to, Reference —
any string is allowed), an optional `status` (`draft`, `stable`,
`deprecated`), `tags`, and links to other concepts by path. Plain markdown
without frontmatter can be imported too with `--wrap`, which synthesizes the
frontmatter. Two types mean more: `type: Task` (a lifecycle in `status`:
open, in_progress, done, failed, cancelled; dependencies in
`x-capsa-depends-on`) and `type: Skill` (`name`, `description`; the body is
the instruction text). A skill is a folder: `<name>/SKILL.md` and the files
it needs travel together (UTF-8 text, at most 64 KiB a file and 64 files a
skill) — so `capsa import --dir <skills-root> --slug SLUG --skills` brings a
directory of Agent Skills in, and `capsa export --slug SLUG --dir DIR
--skills` writes the folders back (`docs/skills.md`).

```bash
capsa lint --dir ~/notes/kb                       # 46 rules against OKF v0.3; an error means not conformant
capsa import --dir ~/notes/kb --slug kb            # --prune drops concepts deleted from the directory
capsa stats                                       # concepts stored; pending = chunks still waiting for an embedding
capsa index                                       # embeds pending chunks (needs an embeddings endpoint)
```

`capsa lint` exits 0 without errors; `capsa lint --dir DIR --fix` is a dry
run that says what it would change and exits 1 when something would (add
`--yes` to write). The import reports `lint: {errors, warnings}` too and is
never blocked by them. A claimed task is left alone: a file that differs
from a task a live lease sits on is not written and `--prune` does not
delete it — the document counts them (`claimed_left`) and stderr names the
paths; import again once they are free. `capsa import` prints one JSON
document: the statistics of the import with its indexing step inside
(`embedded`: how many pending chunks were embedded; `failed`: how many the
provider refused, each tried alone — they stay pending; `pending_chunks`:
how many still wait).
A large bundle on a slow local model: `--index=false` stores it at once and
leaves every chunk pending. Re-importing is cheap: unchanged concepts (same
content hash) are skipped, changed ones get a new version. To get the
knowledge back out: `capsa export --slug kb --dir /tmp/kb` — the same
files, plus a regenerated `index.md`, into an empty directory (a non-empty
one is refused: `--yes` writes into it).

A token limited to the new bundles is minted now, not before: `capsa token
create --name <client>-<user> --scopes read,write --bundles kb`.

**The notes agents remember are a queue, not knowledge.** `memory_remember`
appends raw notes to a bundle's episode log; an agent consolidates them —
reading the queue, writing a draft, an edit or a review task, and marking
the notes handled — with the skill `skills/capsa-consolidate/SKILL.md`. Two
things make it happen:

- Give the skill to the agent that will do the work. It is in the
  repository's `skills/` directory, and `capsa import` stores it as a Skill
  of the bundle (it takes the `skills` scope to write, so no consolidator
  can rewrite it):

  ```bash
  capsa import --dir ~/capsa/skills --slug kb --skills      # capsa-setup and capsa-consolidate, as skills/<name>
  capsa stats                                               # the bundle's skills are concepts
  ```

- Poll the queue on a schedule: an OpenCode automation reads
  `memory_inbox` with `limit: 1` — one small read, `remaining` and
  `oldest_at`, no model call — and steers a session when episodes wait (the
  script is in `docs/mcp.md` §6b). Without a scheduler, consolidation
  happens when the user asks for it.

The token for the pass is `read,write`, never `skills`.

## 8. Hand over

End with a short report: what was installed and where, the server address,
**where the tokens are stored** (not their values), that the content is
stored as plaintext, which embeddings option is active, what was imported,
and the one command to check it is alive (`capsa ready`). Mention the
operation the user will need eventually: backups — an unencrypted backup is
the whole knowledge base in the clear, so the backup tool's cipher must be on
(pgBackRest and WAL-G encrypt nothing by default).

For a second machine on the same database — the user asks for one, or the
client will run elsewhere — the configuration travels as one file:
`capsa config export --out FILE` here (it holds the database password and
the API keys: mode 0600, never into a repository), carry the file and the
binary, then there `ENV_FILE=FILE capsa config check` (the database reached,
nothing sealed left, `"ok": true`; a warning asks to compare the
embeddings block — the model is recorded per chunk, so another model's
vectors are not ranked there and `capsa index` makes them again, but the
instruction and the prefix are not recorded), `ENV_FILE=FILE capsa serve` if
that machine serves too, and `ENV_FILE=FILE capsa token create --client
<name>` for its client — minted where the client runs, since a stdio entry
names that machine's env file.

## Troubleshooting

| symptom | cause | fix |
|---|---|---|
| `401` from `/mcp` | no or malformed `Authorization` header | `Authorization: Bearer <token>` exactly |
| `403` from `/mcp` | token revoked, unknown, or lacking the scope the tool needs | `capsa token create ... --scopes read,write` |
| `403` from `/api/admin` | the token has no `admin` scope | use the admin token |
| `403` from `/api/admin/status`, `/stats`, `/queries`, `/audit`, `/tokens` | the admin token is restricted with `--bundles`: the routes of the whole installation need an unrestricted one | by design; mint `capsa token create --name admin --scopes admin` without `--bundles` for the whole installation |
| doctor: `pgvector ... not installed on this PostgreSQL server` | the server lacks the extension files | the `fix` text names the package per platform; Docker users switch to `paradedb/paradedb:0.27.1-pg17`, which has both; then `capsa doctor --fix` |
| doctor: `the pg_search extension (ParadeDB) is not installed on this PostgreSQL server` | the server lacks pg_search's files — or is older than PostgreSQL 15, where ParadeDB publishes no package | the `fix` text names it by platform: the `.deb` or `.rpm` for the server's major from ParadeDB's GitHub Releases (path C's table has the file names), then `shared_preload_libraries` and a restart; Docker users switch to `paradedb/paradedb:0.27.1-pg17`; then `capsa doctor --fix` |
| doctor: `pg_search ... is on the server, but its library is not preloaded: shared_preload_libraries does not name pg_search` | the package is installed and the server was not told to load it | in `postgresql.conf` (`SHOW config_file;` names it): `shared_preload_libraries = 'pg_search'` — appended to the libraries already listed, never replacing them — then restart PostgreSQL; `capsa doctor --fix` |
| doctor: `not created in this database` (pgvector) | extension present, not enabled here | `capsa doctor --fix`; if it fails on privilege (pgvector is not "trusted"), once as a superuser: `CREATE EXTENSION vector;` in the capsa database |
| doctor: `pg_search ... is on the server but not created in this database` | present, not enabled here | `capsa doctor --fix`; if it fails on privilege (pg_search is not "trusted"), once as a superuser: `CREATE EXTENSION pg_search CASCADE;` in the capsa database — it brings pgvector |
| doctor: `needs 0.7.0 or newer` (pgvector) | old pgvector | upgrade the package, then `ALTER EXTENSION vector UPDATE;` |
| doctor: `pg_search ... capsa needs 0.27.0 or newer` | an old pg_search | install the current package, restart, then `ALTER EXTENSION pg_search UPDATE;` |
| any command exits 1: `... the pg_search extension (ParadeDB) is missing and could not be created (... permission denied ...): install it in the database once, as a superuser — `capsa doctor` names the fix for this server` | the role capsa runs as is not a superuser, and this database has no pg_search — one made before the word search moved to it, on a server that has it | once, as a superuser, in the capsa database: `CREATE EXTENSION pg_search CASCADE;` — then the command again |
| doctor: `"status": "warn"`, `embedding model`: `N chunks have no recorded embedding model; they are ranked as if made by <model>` | the vectors were made before the model was recorded per chunk (an upgrade from 0.1.x) | `capsa index` records it; if the model was changed before the upgrade, run `capsa index` first and search again after. `ready` stays true |
| any command but `capsa decrypt` exits 1: `CAPSA_CONTENT_KEY is set: capsa stores plaintext and seals nothing …` | a content key is still in the environment or the env file — what capsa 0.1.0 ran with; it is no setting | with the key still set, `capsa decrypt --dry-run`: `values_to_change: 0` → remove `CAPSA_CONTENT_KEY` / `CAPSA_CONTENT_KEY_FILE` and go on; above zero → `capsa decrypt --yes`, then remove them |
| server refuses to start, or `capsa doctor` answers `ready: false`: `N content values are sealed; capsa 0.2.0 and later store plaintext only; run capsa decrypt --yes with the key that sealed them …` | a capsa 0.1.0 database that ran with a content key, and the key is not in the environment | put the key that sealed it back for one command: `capsa decrypt --yes`; then remove it and start again |
| `capsa decrypt` exits 1: `decrypt refused: the key does not open the stored content` | a different key | find the original key; without it the sealed content is unrecoverable. Nothing was changed |
| search finds nothing after an import | no embeddings endpoint → the words alone (a fallback), or chunks still pending; and the words are whole — an inflected form, a part of an identifier (`backend_runet_ip` is one token), or a translation of the answer's words is not found | `capsa stats` shows `pending`; `capsa index`; or set an embeddings endpoint for those and restart |
| search answers `"mode": "fts"` though an endpoint is configured, with a `fallback_reason` | the endpoint was down, slow, or refused the model for that call | read the reason; a local model on a CPU may be too slow for the time a request gets (next row) |
| `capsa import` exits 1 with `context deadline exceeded` — or the server logs `indexing pending chunks` with the same error every interval | the model cannot embed *any* chunk within `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` (30 by default): a batch that runs out of the time is split in halves down to one text, the first eight are then tried alone, and when none is stored the provider is taken for down — one slow chunk alone does not end the pass (next row); the bundle is stored, its chunks are pending (on a CPU-only Ollama here `bge-m3` took 4–6 s a chunk, 2026-12-03) | raise `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` for a slow model; or give the model a GPU, use a smaller one (`qwen3-embedding:0.6b`) or a hosted endpoint, then `capsa index` — the worker retries on its own at every `CAPSA_INDEX_INTERVAL_SECONDS` |
| the server logs `chunks the provider did not embed stay pending` with `failed=N paths=[…]`, or `capsa import`'s document shows `"failed": N` | N chunks the model cannot take — alone, after the batch that carried them was split to them — while it embeds the rest; they stay pending, and every pass tries them again, once | by design: everything else is embedded. The provider's reason is in the line (`error=…`): raise `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` for a timeout, or change the chunk's text; `capsa index` exits 1 while any stays pending |
| `capsa index` exits 1: `no embeddings endpoint configured ... N chunks are pending` | no endpoint is set; the document on stdout says `"embedded": 0` | by design; the chunks wait for an endpoint |
| `address already in use` | 8116 taken | `CAPSA_HTTP_ADDR=127.0.0.1:<other port>` |
| server log: `embedding provider failed, searching by words` | the embeddings endpoint is down, refuses the model, or returns another size | `curl` the endpoint's `/embeddings` with the model name; check `ollama show <model> \| grep embedding` says 1024 |
| the endpoint answers `model not found` under Docker Compose | the model name does not reach the container, or the host's Ollama is not reachable from it | in the `.env` next to the compose file: `CAPSA_EMBEDDINGS_BASE_URL=http://host.docker.internal:11434/v1` and `CAPSA_EMBEDDINGS_MODEL=<model>`; both pass through the compose file |
| search answers `"mode": "vector"` though a reranker is configured, with a `fallback_reason` | the reranker failed (key, model name, endpoint down) | read the reason; `curl -X POST $CAPSA_RERANK_BASE_URL/rerank ...` by hand |
| `embeddings API returned N dimensions, want 1024` | the model's size differs | pick a 1024-dimension model, or a migration is needed before another size can be stored |
| `capsa export` exits 1: `directory is not empty: ... holds N entries and nothing was written` | the output directory is not empty — the plain export and `--skills` alike refuse to overwrite silently | an empty directory, or `--yes` to write into it (replacing the files of the same name) |
| `capsa lint --fix` exits 1 | a dry run found something to change; nothing was written | `capsa lint --fix --yes` to write it |
| `capsa lint --fix --yes`, `okf_lint` with `fix: apply` or the admin lint route stop with `fix <path>: the task is held by another token: <path> is held by <holder> until …` | a task of the bundle is claimed: a claimed task is its holder's to write, and the fix writes as a token — or, from the CLI, with none, which holds no lease | by design; the fixes before it stand. The fix lands when the lease ends or is released, or run it as the holder |
| `capsa import` logs `import left claimed tasks alone` and its document shows `"claimed_left": N` | N tasks of the bundle are claimed and the directory's files for them differ — a claim rewrites the status, so an unchanged directory counts too | by design; everything else was imported and the exit is 0. Import again once the tasks are free |
| `capsa lint` prints `error [OKF-E…]` | the bundle is not conformant to OKF v0.3 | read `path:line`; `capsa lint --rules` says what each rule means; `docs/lint.md` has the table |
| `memory_put` answers `writing a Skill needs the "skills" scope` | the token has `write` but not `skills` | by design; `capsa token create ... --scopes read,write,skills` for a client that may change skills |
| `memory_put` answers `... exists, at version N; memory_get it, then put with expected_version N — or another path` | `expected_version: 0` (create only) on a path that is taken | `memory_get` it and put with its version, or choose another path |
| `memory_put` or `memory_edit` answers `... is at version 4, not 3` | a version conflict: the concept moved on since it was read | `memory_get` it, re-apply the change, write with the new version; nothing was changed |
| `memory_put` answers `the task is held by another token: <path> is held by <holder> until …` | the path is a task another token has claimed: while a lease is live, no write changes the task but its holder's | wait for the lease (`CAPSA_TASK_LEASE_SECONDS`, 900 s), or claim it yourself when it is free |
| `memory_edit` answers `... is a task: its body is written by the task tools` | a section edit on a `type: Task` | `task_update` (with a claim) or `task_create` write a task; `memory_edit` never does |
| `memory_put` or `memory_edit` with `derived_from` answers `a human-reviewed concept is not rewritten by a write that cites episodes: <path>; write the new claim as a draft beside it ...` | the write would change a concept a person verified | write a new draft linked to it and a review task (`memory_consolidate` with `outcome: review`), as the answer says |
| `memory_put` answers `a verified event is added or changed, and only an "admin" token writes one` | the file carries a `verified` event that is new or changed, and the token is not an admin | by design: a person's badge is an admin's to write; drop the event from the file |
| `task_claim` answers `task is claimed by another holder` | another token holds a live lease | wait for the lease (`CAPSA_TASK_LEASE_SECONDS`, 900 s), or claim the next ready task |
| `task_update` answers `task is not claimed by this token` | the lease ran out and the server returned the task to `open`, or another token holds it | claim it again, then update |
| `memory_changes` answers `{"changes": [], "next_cursor": N}` on the first call | `since` was absent: a baseline at the head, nothing replayed — not an error | store `next_cursor` and ask again with `since: N`; `since: 0` for the whole history |
| `memory_inbox` answers `"mode": "time"` with a `fallback_reason` | no embeddings provider (or it failed): episodes in time order, one cluster each, no candidates | set an endpoint for clusters and candidates; the agent can still read and consolidate the notes |
| MCP client says the server is unreachable | the server binds loopback and the client runs elsewhere (container, VM, WSL) | expose it deliberately: a reverse proxy with TLS in front, or `CAPSA_HTTP_ADDR=0.0.0.0:8116` on a trusted network — tokens still gate every route |
| `capsa mcp` exits 2: `CAPSA_TOKEN is required` | the stdio server has no token to act as | `capsa token create --name <client>-<user> --scopes read,write`, and set it in the server's environment; never run a stdio server with the admin token |
| `capsa mcp` exits 1: `CAPSA_TOKEN is not an active token` | revoked, unknown, or mistyped | mint a new one; the error never echoes the value |
| a stdio client answers `method "tools/list" is invalid during session initialization` | a request was sent before `initialize` (over stdio the session is initialized first) | the client's own order does it; a hand-made probe sends `initialize` first |
| `capsa token create --transport stdio` exits 2: `a stdio entry points the server at the env file in use, and there is none (ENV_FILE, or .env here)` | a stdio entry names an env file by reference and none is in use | `capsa config export --out FILE`, then run again with `ENV_FILE=FILE` |
| `capsa config check` exits 1 with `content: "sealed"` | the database holds values capsa 0.1.0 sealed: the server refuses to start on them | `capsa decrypt --yes` with the key that sealed them, on a machine that has it (the export does not carry it: it is no setting); then remove the key |
| a tool call answers `this token (…) has no "write" scope` | the token's scopes leave the tool out; the client cached a list from before the token changed | mint the token with the scope it needs; the client runs `tools/list` again |
| a tool call answers `unknown tool "task_list"` | the tool's group is off in `CAPSA_TOOLS` | add the group to `CAPSA_TOOLS` and restart, or drop the tool from the client's instructions |
| the client keeps calling a tool the server no longer offers | a stale catalog: the server was upgraded or `CAPSA_TOOLS` edited | `memory_whoami.catalog_hash` differs from the one the client saw: run `tools/list` again (the list is cached for a minute) |
| an answer ends with `truncated: true` | the byte budget (`CAPSA_MCP_MAX_RESULT_BYTES`) cut it | call again with `next_offset` (a file) or `next_cursor` (a page); raise the setting if the model should see more at once |

## Rules for the agent

- Never write a token, the content key of a 0.1.0 database, or the database
  password into a repository, a commit message, a log you share, or any file with wider
  permissions than the user's own.
- Never run `capsa decrypt` without the user's explicit yes — it rewrites
  every sealed row back to plaintext (the command itself asks for `--yes`).
- Never set a content key: capsa has none to set. The only key you meet is
  the one a 0.1.0 database was sealed with, and it is used once — for
  `capsa decrypt --yes` — and removed.
- Default to loopback and to least privilege: a `read,write` token for the
  client, the `admin` token only for administration, `-bundles` when the user
  names one knowledge base, `skills` only for a client that must change them.
- Say whether the backups are encrypted: an unencrypted backup is the whole
  knowledge base in the clear, and pgBackRest and WAL-G
  encrypt nothing until their cipher setting is on.
- Verify each step's output before moving on; when a step fails, show the
  user the exact error and the fix, not a guess.
