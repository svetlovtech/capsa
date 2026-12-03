# capsa

[![CI](https://github.com/svetlovtech/capsa/actions/workflows/ci.yml/badge.svg)](https://github.com/svetlovtech/capsa/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/release/svetlovtech/capsa)](https://github.com/svetlovtech/capsa/releases) [![License](https://img.shields.io/github/license/svetlovtech/capsa)](LICENSE) [![Go](https://img.shields.io/github/go-mod/go-version/svetlovtech/capsa)](https://go.dev/) [![Go Reference](https://pkg.go.dev/badge/github.com/svetlovtech/capsa.svg)](https://pkg.go.dev/github.com/svetlovtech/capsa) [![Codecov](https://codecov.io/gh/svetlovtech/capsa/graph/badge.svg)](https://codecov.io/gh/svetlovtech/capsa)
[![ghcr.io/svetlovtech/capsa:latest](https://img.shields.io/badge/ghcr.io-svetlovtech%2Fcapsa%3Alatest-333333?logo=docker&labelColor=555)](https://github.com/svetlovtech/capsa/pkgs/container/capsa) [![MCP 2026-07-28](https://img.shields.io/badge/MCP-2026--07--28-333333)](https://modelcontextprotocol.io/specification/2026-07-28/) [![PRs welcome](https://img.shields.io/badge/PRs-welcome-00675a)](CONTRIBUTING.md)

**capsa** is an encrypted memory and knowledge base for AI agents. It stores [OKF](https://okf.md) (Open Knowledge Format) markdown bundles in PostgreSQL with pgvector, seals the content at rest with AES-256-GCM, and serves them over MCP (Streamable HTTP at `/mcp`): semantic search by meaning across Russian and English, whole-file reads, versioned writes, tasks with a lease, skills under their own scope, bearer tokens with scopes. Nothing is hosted but the database: the binary carries its schema and talks to any PostgreSQL with pgvector. Landing page: [svetlovtech.github.io/capsa](https://svetlovtech.github.io/capsa/).

## Why capsa

Four choices, each of which is a decision rather than a feature checkbox:

- **Encrypted at rest.** A dump of the database is not a knowledge leak. Concept text, chunks, versions, raw notes and even the agents' search queries are sealed per value, each bound to its row and column. The vectors and the structural columns (paths, types, tags, statuses) stay plaintext so filters still run. See [Security model](#security-model-in-ten-lines) for exactly what that means and what it does not.
- **Postgres only.** No Qdrant, no Redis, no object store. One database to back up, one thing to operate; the vectors sit beside the rows the filters need. Migrations are embedded and applied at start.
- **OKF is the format.** A knowledge base is a directory of typed markdown files with YAML frontmatter and links: readable by agents, diffable by people, exportable 1:1 from the database with `capsa export`. capsa is a consumer of the format, not a lock-in.
- **No LLM in the retrieval path.** A search is an embedding, a cosine scan and a sort: no model call per query, no tokens, milliseconds. Point `CAPSA_EMBEDDINGS_BASE_URL` at a local Ollama or TEI and the text never leaves your host; point it at OpenRouter for the best-measured model. An optional cross-encoder reranker is a second stage you can switch on.

## Get it

| Way | Command | What you get |
| --- | --- | --- |
| GitHub Releases | [releases/latest](https://github.com/svetlovtech/capsa/releases/latest): `capsa_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows), linux/darwin/windows amd64+arm64, an SBOM per archive and `checksums.txt` | The binary, `LICENSE` and `README.md`; unpack into a directory on `PATH` |
| Docker Compose | `git clone https://github.com/svetlovtech/capsa.git && cd capsa && docker compose up -d` | PostgreSQL (pgvector) + capsa on `http://127.0.0.1:8116`; the CLI as `docker compose exec capsa /capsa <command>`; settings in a `.env` next to the compose file |
| `go install` | `go install github.com/svetlovtech/capsa/cmd/capsa@latest` (Go 1.27) | The binary in `$(go env GOPATH)/bin` |
| Container image | `docker pull ghcr.io/svetlovtech/capsa:latest` | The distroless image; it needs a database with pgvector |

Linux packages (`.deb`, `.rpm`, `.apk`), a Scoop manifest, a Homebrew cask and an install script are built by the release chain as of the next release; [docs/releases.md](docs/releases.md) has every system, the asset names and what a release contains. From that release every archive also carries `THIRD-PARTY.md`, the licences and notices of the modules the binary is built from.

You need a PostgreSQL 13 or newer with [pgvector](https://github.com/pgvector/pgvector) 0.7.0 or newer: `halfvec` arrived in 0.7.0. `pgvector/pgvector:pg16` is the easy way; `capsa doctor` tells you what is missing and how to fix it. pgvector is not a "trusted" extension, so a superuser creates it once per database (`capsa doctor --fix` does that when the role may).

Bare `capsa` prints help. The server is `capsa serve`.

### The five-minute path

```bash
# 1. a content key. Put it in a password manager BEFORE anything is sealed with it:
#    a lost key is a lost database.
capsa keygen
# {"CAPSA_CONTENT_KEY": "…", "note": "…"}

# 2. give it to capsa. A chmod 600 file (CAPSA_CONTENT_KEY_FILE) is preferred over the variable.
export CAPSA_CONTENT_KEY='…'            # the value from step 1

# 3. point it at a database and check it; --fix creates the pgvector extension when the role may
export CAPSA_DATABASE_URL='postgres://capsa:capsa@127.0.0.1:5432/capsa?sslmode=disable'
capsa doctor --fix

# 4. an embeddings endpoint. With a key set, full-text search is off, so search needs one.
#    Local (no key, text stays on your host): Ollama
export CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3 CAPSA_EMBEDDINGS_QUERY_INSTRUCTION=
#    Or hosted (OpenRouter, default model):
# export CAPSA_EMBEDDINGS_BASE_URL=https://openrouter.ai/api/v1 CAPSA_EMBEDDINGS_API_KEY=sk-or-…

# 5. run the server: migrations first, then /mcp, /api/admin, /admin/, /healthz, /readyz
capsa serve &

# 6. a token for an agent; the plaintext is shown once
capsa token create --name agent --scopes read,write

# 7. put some knowledge in and make sure it was embedded
capsa import --dir testdata/smoke --slug smoke     # a tiny OKF bundle to try; --wrap also takes plain markdown
capsa stats                                       # pending_chunks should be 0
```

Every setting can also live in a `.env` file in the working directory (copy `.env.example`); **the file wins over the environment.** Hand the whole setup to the agent that will use the memory with [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md): preflight, three install paths (Docker Compose, binary, fully native with PostgreSQL and Ollama on the host and a service unit), tokens, clients, import, troubleshooting.

### Connect an MCP client

The URL is `http://127.0.0.1:8116/mcp`, the header `Authorization: Bearer mem_…`. Claude Code:

```bash
claude mcp add --transport http capsa http://127.0.0.1:8116/mcp --header "Authorization: Bearer mem_…"
```

Claude Desktop, Cursor, Windsurf, Cline: a JSON entry under `mcpServers`. Clients call the transport `http` or `streamable-http`; some take `url` alone.

```json
{
  "mcpServers": {
    "capsa": {
      "type": "http",
      "url": "http://127.0.0.1:8116/mcp",
      "headers": { "Authorization": "Bearer mem_…" }
    }
  }
}
```

OpenCode V2 keeps its servers under `mcp.servers`:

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

`oauth: false` because capsa takes a static bearer token, not an OAuth flow; `{env:CAPSA_TOKEN}` because OpenCode does not expand `$CAPSA_TOKEN`. Then, in the agent's words: *search the memory before you guess.* The tools answer JSON.

A client on the same host can also run the server as a process: `capsa mcp` speaks the same tools over stdio as the one token given in `CAPSA_TOKEN` (with `CAPSA_DATABASE_URL`, as for every command). That is the entry the MCP Registry publishes ([`server.json`](server.json)), and it arrives with the next release.

## How a search answers

One `memory_search`, from the query to the answer. No LLM anywhere on the path; the dashed edge is the fallback when no embedding provider is configured or it fails.

```mermaid
flowchart LR
  Q["query"] --> E["embed the query"]
  E --> V["cosine scan over halfvec(1024)"]
  V --> K["key-term boost: +0.02 per term, cap +0.06"]
  K --> D["at most 2 chunks per concept in the top 5"]
  D --> R{"reranker configured?"}
  R -- yes --> X["cross-encoder re-orders the top 20"]
  R -- no --> A
  X --> A["answer: JSON"]
  E -. "no provider, or it failed" .-> F["full-text fallback, mode fts"]
  F --> A
```

The filter (bundle, type, tags, current concepts only, and the token's bundle restriction) is one `WHERE` clause shared by both modes, so the restriction holds whether or not the request names a bundle. The key-term boost keeps identifiers findable whatever the model makes of them; the per-concept cap keeps one long document from filling the answer. With content sealed the full-text index is off, so the fallback answers empty and the embeddings endpoint is a hard dependency.

### What the agent sees

A real answer for `memory_search` with the query *how does a deployed instance register with the fleet*, over the three concepts of `testdata/smoke`, with `bge-m3` on a local Ollama (a plaintext run; measured 2026-12-03). Two hits and the long text of the first are trimmed here; nothing else is changed.

```json
{
  "mode": "vector",
  "hits": [
    {
      "bundle": "smoke",
      "path": "concepts/harbor-lighthouse",
      "type": "Service",
      "title": "Harbor Lighthouse",
      "description": "The beacon service of the Harbor stack that keeps the registry of every deployed instance.",
      "status": "stable",
      "trust_tier": "human-reviewed",
      "stale": false,
      "heading": "Harbor Lighthouse",
      "text": "The lighthouse is the beacon service of the Harbor monitoring stack. Every\ndeployed instance registers with the lighthouse once a minute, …",
      "score": 0.613495,
      "version": 1
    },
    {"bundle": "smoke", "path": "concepts/deploys", "title": "Deploys", "score": 0.5965346, …},
    {"bundle": "smoke", "path": "concepts/telemetry-pipeline", "title": "Telemetry pipeline", "score": 0.4657294, …}
  ],
  "low_confidence": false
}
```

`score` is the cosine similarity (in `fts` mode it is `ts_rank_cd`; the two are not comparable). `low_confidence` is true for a vector answer with no hits, a best score under 0.3, or a top-two gap under 0.01; it is advisory, because no model abstains on cosine. The agent reads the chunks, then calls `memory_get` for a concept's whole file. A search is logged (query text sealed, mode, latency, result count, top score).

## OKF in 15 lines

A concept is a markdown file with YAML frontmatter. Only `type` is required; the rest is what capsa reads into filters and the reader. This file imports as the concept `harbor-lighthouse` of its bundle:

```markdown
---
type: Service
title: Harbor Lighthouse
description: "The beacon service that keeps the registry of every deployed instance."
status: stable
tags: [harbor, beacon]
generated:
  by: process:deploy-bot
  at: 2026-11-01T10:00:00Z
---

# Harbor Lighthouse

Every deployed instance registers with the lighthouse once a minute.
See [the telemetry pipeline](telemetry-pipeline.md) for who reads the registry.
```

```bash
capsa lint --dir ~/notes/kb                 # 46 rules against OKF v0.3; an error means not conformant
capsa import --dir ~/notes/kb --slug kb      # every .md with a type under the directory
capsa export --slug kb --dir /tmp/kb         # the same files back, plus a generated index.md
```

`status` absent means `stable`; `draft` and `stable` are current knowledge and searchable, `deprecated` is kept for links and history. The trust tier comes from `verified` events (`human:` verifiers make `human-reviewed`, anything else `machine-confirmed`). Links between concepts become a graph that `memory_get` returns as neighbours. Unknown keys and types are kept as written. Plain markdown without frontmatter comes in with `--wrap`, which synthesizes the frontmatter.

```mermaid
flowchart LR
  dir["a directory of OKF markdown"] -->|"capsa lint --dir"| lint["46 rules; an error is<br/>non-conformance only"]
  dir -->|"capsa import --dir --slug"| scan["scan the directory<br/>index.md and log.md are reserved"]
  scan --> counts["lint counts in the import's JSON<br/>never block it"]
  scan --> concepts["memory_concepts<br/>the parsed columns, the frontmatter,<br/>the file verbatim; unchanged files are skipped"]
  concepts --> chunks["memory_chunks<br/>cut by headings, 700 to 1400 bytes"]
  concepts --> edges["memory_edges<br/>one row per link between two concepts"]
  chunks -->|"capsa index, or the worker"| vectors["embeddings, halfvec(1024)"]
  concepts -->|"capsa export --slug --dir"| out["the same files, byte for byte,<br/>plus a regenerated index.md"]
```

A bundle goes in as files and comes back out as the same files. What the database keeps is a projection: parsed columns to filter on, the frontmatter and the file verbatim to export, chunks to search, and the edges between concepts.

## Tasks and skills

Two concept types carry a meaning. A **task** is `type: Task` with its lifecycle in the OKF `status` field and its dependencies in the extension key `x-capsa-depends-on`; two agents that claim the same task get exactly one winner, and a task never stays `in_progress` because a worker died. A **skill** is `type: Skill` with a `name` and a `description` — the keys of an Agent Skills `SKILL.md` — whose body is the instruction text an agent follows; writing one takes the `skills` scope, so an agent cannot rewrite the skills it runs under. A skill is a folder: `<name>/SKILL.md` and the files it needs travel together — UTF-8 text, at most 64 KiB a file and 64 files a skill, binary assets in a later release — and the files are stored with the skill concept and **sealed like every content column**, covered by `capsa encrypt` and `capsa decrypt` and by the startup key check ([docs/skills.md](docs/skills.md) is the reference). Tasks are not current knowledge (their status is outside `draft | stable | deprecated`): `memory_search` and the default `memory_list` leave them out, `task_list` shows them. The model, the scopes rule and what is wired are in [docs/tasks-skills.md](docs/tasks-skills.md).

```mermaid
stateDiagram-v2
  direction LR
  [*] --> open: task_create
  open --> in_progress: task_claim takes the lease
  in_progress --> in_progress: the holder renews the lease, no version
  in_progress --> done: task_update complete
  in_progress --> failed: task_update fail, with a reason
  in_progress --> open: task_update release
  in_progress --> open: the lease ran out, the janitor writes open
  open --> cancelled: memory_put with status cancelled
  done --> [*]
  failed --> [*]
  cancelled --> [*]
  note right of open
    Two agents call task_claim at once: one INSERT wins,
    the other changes nothing and is told the task is claimed.
    Ready means open, every dependency done, no live lease.
  end note
  note right of in_progress
    Every transition is a new version of the concept.
    The lease row holds a token id, a holder and lease_until:
    no content, so nothing sealed.
  end note
```

The lease lasts `CAPSA_TASK_LEASE_SECONDS` (900 by default). The server's worker returns an `in_progress` task whose lease ran out to `open` at start and at every `CAPSA_INDEX_INTERVAL_SECONDS`; a `failed` or `cancelled` dependency blocks the tasks that wait for it until an agent replans.

## MCP tools

Eighteen tools over Streamable HTTP at `/mcp` and over stdio, protocol revision [2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/) (a stateless core: no sessions; structured content with an output schema; a tool's error is an `isError` answer naming the cause). What a token sees in `tools/list` is two filters, an allow-list and a grant: the tool groups the configuration enables — `CAPSA_TOOLS`, among `memory` (nine tools, always on), `tasks` (four), `skills` (four) and `lint` (one); all four by default — and what the token's scopes allow. 0.1.0 shipped the seven `memory_*` tools; the other eleven and the new revision arrive with the next release. Every answer is one JSON object. Paths are OKF concept ids: the bundle-relative file path without `.md` (for example `services/chat`). To add a tool, add a row.

| Tool | Scope | Parameters | Returns |
| --- | --- | --- | --- |
| `memory_search` | `read` | `query` (required), `bundle`, `type`, `tags[]`, `limit` (1–50, default 8; a value below 8 is raised to 8 today), `include_deprecated` | `{mode, hits[], low_confidence, fallback_reason?, reranker?}`; a hit: `bundle`, `path`, `type`, `title`, `description`, `status`, `trust_tier`, `stale`, `heading`, `text`, `score`, `version` |
| `memory_get` | `read` | `bundle`, `path` (both required) | The concept: `content` (the whole file), `type`, `title`, `description`, `tags`, `status`, `trust_tier`, `stale`, `superseded_by`, `version`, and `neighbors` (path, link kind, direction) |
| `memory_list` | `read` | `bundle` (required), `prefix`, `include_deprecated` | `{concepts: […]}`: path, type, title, description, status, version, updated at |
| `memory_put` | `write` | `bundle`, `path`, `content` (all required; the whole file), `expected_version?` | `{bundle, path, version, created, status, trust_tier}`. A new path creates; changed content stores a new version; unchanged content is a no-op. With `expected_version` (the version the caller read; 0 for a concept that must not exist yet) a concept at another version is refused and left alone. **The tool for knowledge the agent must find later.** |
| `memory_edit` | `write` | `bundle`, `path`, `expected_version` (required), `heading` (the section to replace), the section's new text — or no heading, to append at the end | The concept with its new version. A section-level edit of the body: every other byte of the file stays as it was. A concept at another version is refused and left alone. |
| `memory_remember` | `write` | `bundle`, `text` (required; at most 64 KiB) | `{episode_id}`. Appends a raw note to the bundle's episode log: **append-only, and `memory_search` does not search it**; nothing consolidates it yet. For session events and context. |
| `memory_deprecate` | `write` | `bundle`, `path` (required), `superseded_by`, `expected_version?` | `{bundle, path, status, superseded_by, version}`. Rewrites only the `status` and `superseded_by` lines, as a new version. |
| `memory_whoami` | any valid token | none | `{name, scopes, bundles, all_bundles}` |
| `memory_changes` | `read` | `since?` (an opaque cursor; absent means the newest changes), `limit?`, `bundle?` | `{changes: [{cursor, time, kind, bundle, path, version}], next_cursor, has_more}`: the change feed, oldest first — a concept put, edited, deprecated or removed; a task claimed, completed, failed or released; a skill put or deprecated; an import; a bundle deleted — each with the version after the change. Identifiers and versions only, never content. |
| `okf_lint` | `read`; `write` for `fix: "apply"` | `bundle`, `path?` (one concept), `content?` (a draft, with `path` as its id), `fix?`: `none` (the default), `dry_run`, `apply` | The report of the OKF linter — `{errors, warnings, infos, files, findings[]}` with `rule`, `severity`, `path`, `line`, `message` and the `fix` offered — and with `fix`, the fixes applied or proposed. It never refuses a concept and changes nothing unless `fix` is `apply`. |
| `task_create` | `write` | `bundle`, `title` (required), `description?`, `path?` (default `tasks/<slug of the title>`), `depends_on?[]` (ids of tasks of the bundle), `body?` | `{bundle, path, title, status: open, version}`. Creates the task; it does not claim it. |
| `task_list` | `read` | `bundle` (required), `status?`, `prefix?`, `limit?`, `cursor?` | `{tasks: [{path, title, status, version, depends_on[], blocked_by[], ready, lease?{holder, expires_at}}], next_cursor}` |
| `task_claim` | `write` | `bundle` (required) and either `path` (that task) or `next: true` with `prefix?` (the first ready task under it); `holder?` | The claimed task — its `content` is the work — with `holder` and `lease_expires_at`. With `next` and nothing ready, no error and no task. Only the claiming token may update or release it afterwards. |
| `task_update` | `write` | `bundle`, `path` (required), `action`: `complete`, `fail` or `release`, `reason?` (with `fail`, written under `## Outcome` in the body) | `{bundle, path, status, version}` |
| `skill_list` | `read` | `bundle` (required) | `{skills: [{path, name, description, version, updated_at}]}`: the current skills, by name |
| `skill_get` | `read` | `bundle`, `name` (required), `file?` (one file of the skill, by name) | The skill: `content` is the instruction text of its `SKILL.md`; with `file`, that file's text. The files travel with the skill and are sealed like every content column. |
| `skill_put` | `skills` | `bundle`, `name`, `description`, `body` (required), `files?` (by name: UTF-8 text, at most 64 KiB a file and 64 files a skill), `expected_version?` | `{bundle, path, name, version, created}`. Stores it under `skills/<name>` with its files; an update keeps the keys the tool does not know. |
| `skill_deprecate` | `skills` | `bundle`, `name` (required), `superseded_by?` | `{bundle, path, status, superseded_by, version}` |

Scopes: `read` covers the readers (`memory_search`, `memory_get`, `memory_list`, `memory_changes`, `skill_list`, `skill_get`, and the report of `okf_lint`); `write` the writers (`memory_put`, `memory_edit`, `memory_remember`, `memory_deprecate`, the task tools, and `okf_lint` with `fix: "apply"`); `skills` writes Skill concepts (`skill_put`, `skill_deprecate`) — `write` does not imply it and neither does `admin`, and `skills` alone writes nothing else; `admin` is the REST API and the admin page. A tool whose group is disabled, or which the token's scopes do not allow, is not in the token's `tools/list`; a direct call answers an error naming the scope it lacks.

## How an agent learns about changes

Several agents write to one memory, and every client caches what it reads. Three mechanisms keep an agent from working on what is no longer there:

- **The change feed.** `memory_changes` answers what changed since a cursor, oldest first, with `next_cursor` and `has_more` to continue with: each change carries its cursor, time, kind, bundle, path and the version after it — never content. An agent that keeps its last cursor asks for everything since, then fetches the changed paths with `memory_get` and compares versions before it edits. The feed is the audit log, so a write that left no audit row is a change no agent can see.
- **A version on every write.** Every concept carries a `version`, and `memory_put`, `memory_edit` and `memory_deprecate` take `expected_version` — the version the caller last read. A write against a concept that moved on is refused and changes nothing, so two agents cannot overwrite each other silently; the admin console's editor sends the version it opened the same way. A task goes further: only the token that holds its lease updates it.
- **Cache hints.** Results carry cache hints and the tool list a time to live, private to the token, so an edited `CAPSA_TOOLS`, a changed scope or an upgrade is seen within minutes without a restart; over stdio the server also sends the revision's notifications.

The reference is [docs/mcp.md](docs/mcp.md), "How a client learns about changes".

## CLI reference

Cobra: flags take two dashes, with a one-letter shorthand where listed. Every command reads the `CAPSA_*` settings (environment or `.env`). Output is indented JSON on stdout; diagnostics go to stderr. Exit codes: `0` success, `1` failure, `2` usage error. Every command that opens the database applies the migrations first, so `import` works before the server has ever started.

| Command | Flags | What it does |
| --- | --- | --- |
| `capsa` | none | Prints help. |
| `capsa serve` | none | Runs the server: migrations, then `/mcp`, `/api/admin`, `/admin/`, `/healthz`, `/readyz`, and the worker — at start and then every `CAPSA_INDEX_INTERVAL_SECONDS`: the lease janitor always, the pending chunks when there is an embeddings provider — until SIGINT or SIGTERM. |
| `capsa ready` | none | Probes `/readyz` of a running server and prints `ok`; the container healthcheck. Loopback only (`READINESS_ADDR` overrides the address). |
| `capsa doctor` | `--fix` (default false) | Examines the database the way the server will use it: URL, connection, PostgreSQL version (13+), pgvector present, new enough (0.7.0+) and created in this database, the role's privilege to create tables, and the schema. `--fix` creates the pgvector extension when the server has it and the role may; nothing else is changed. Exit 1 when the server cannot start against this database. |
| `capsa token create` | `--name`/`-n`, `--scopes`/`-s` (default `read`; `read,write,admin,skills`), `--bundles`/`-b` (slugs; empty = all) | Creates a token. The secret is shown once. |
| `capsa token revoke` | `--name`/`-n` | Revokes the token with that name. |
| `capsa import` | `--dir`/`-d` and `--slug`/`-s` (required), `--prune`/`-p` (remove concepts the directory no longer holds), `--index`/`-i` (default true: embed the chunks left pending), `--wrap`/`-w` (also import plain markdown as concepts with synthesized frontmatter), `--skills` (the directory is a root of Agent Skills: each `<name>/SKILL.md` and its files becomes a Skill concept, the files sealed like every content column) | Stores a bundle directory. Unchanged concepts (same content hash) are left alone. Reports `concepts, created, updated, unchanged, removed, edges, pending_chunks` and `lint: {errors, warnings}` — what the linter found, which never blocks the import. |
| `capsa export` | `--slug`/`-s` and `--dir`/`-d` (required), `--skills` (write the skills back as `<name>/SKILL.md` folders with their files) | Writes a bundle back as an OKF directory, each concept exactly as stored, plus a generated `index.md`. Files `0600`: plaintext, treat the directory like the key. |
| `capsa lint` | `--dir`/`-d` or `--slug`/`-s` (one of them), `--format`/`-f` (`text`, the default; `json`; `sarif` 2.1.0 for code scanning), `--rules`/`-r`, `--strict`, `--fix`, `--yes`/`-y` | Checks an OKF bundle — a directory (no database needed) or a stored bundle — against OKF v0.3 and the Task and Skill model: 46 rules, and an error is non-conformance only. `--fix` without `--yes` is a dry run: it says what would change and exits 1 when something would; with `--yes` it writes the directory, or a new version of each fixed concept (actor `cli:lint`). Exit 0 without errors; 1 with errors, with warnings under `--strict`, or when a dry run would change something. See [docs/lint.md](docs/lint.md). |
| `capsa index` | none | Embeds every pending chunk. Without an embeddings endpoint it is an error that says how many chunks wait. |
| `capsa stats` | none | Bundles with indexing state, query-log aggregates per tool, token count. |
| `capsa keygen` | none | Prints a fresh content key. Needs no configuration. |
| `capsa encrypt` | `--dry-run`, `--yes`/`-y` | Seals every plaintext content value in place. `--dry-run` counts and exits 0; without `--yes` it counts and exits 1; `--yes` rewrites. Proves the key first. |
| `capsa decrypt` | `--dry-run`, `--yes`/`-y` | The inverse: plaintext back into every row. The same three modes; `--yes` is the only one that writes. |
| `capsa mcp` | none; reads `CAPSA_DATABASE_URL` and `CAPSA_TOKEN` | The MCP server over stdio for a local client: the same tools, as the one token given in the environment. Arrives with the next release. |
| `capsa version`, `capsa --version` | none | Print the version. |

## Configuration

Settings come from the environment with the `CAPSA_` prefix and, when it exists, from a `.env` file in the working directory: **the file wins** (`ENV_FILE` names another file). Copy [.env.example](.env.example) to start. Validation is at load: a wrong value is an error at start, not a silent fallback.

| Variable | Default | Meaning |
| --- | --- | --- |
| `CAPSA_DATABASE_URL` | none (required) | `postgres://user:password@host:5432/capsa?sslmode=…`. The database capsa owns; it needs pgvector. The binary creates and migrates the schema itself. |
| `CAPSA_HTTP_ADDR` | `127.0.0.1:8116` | Where the server listens. Loopback by default: expose it deliberately, behind TLS. |
| `CAPSA_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `CAPSA_LOG_FORMAT` | `text` | `text` for a terminal, `json` for a log pipeline. |
| `CAPSA_EMBEDDINGS_BASE_URL` | *(empty)* | An OpenAI-compatible `/embeddings` base, any provider (see [Embeddings](#embeddings)). **Empty turns vector search off: full-text only** — and with a content key the full-text index is off too, so a key makes the endpoint a hard dependency. |
| `CAPSA_EMBEDDINGS_API_KEY` | *(empty)* | Bearer key for a hosted provider; empty for a local endpoint. |
| `CAPSA_EMBEDDINGS_MODEL` | `qwen/qwen3-embedding-8b` | The winner of the [retrieval benchmark](docs/eval/), and the default whatever the endpoint is: set it for any other provider (OpenRouter is the one that serves this name). Recorded in the bundle's settings; switching the model means re-indexing. |
| `CAPSA_EMBEDDINGS_DIM` | `1024` | Must be `1024`, the stored `halfvec(1024)` width. Other sizes are refused with a clear message. |
| `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` | `Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery: ` | Put before every query (what Qwen3-Embedding expects). **Set it to an empty value for `bge-m3`**, which takes no instruction; e5 wants `query:`. |
| `CAPSA_EMBEDDINGS_DOC_PREFIX` | *(empty)* | Put before every document text (e5 wants `passage:`). |
| `CAPSA_EMBEDDINGS_INPUT_TYPE` | `true` | Sends `input_type: query\|document` with each request. Perplexity's embeddings refuse to answer without it; set `false` for a provider that rejects the field. |
| `CAPSA_INDEX_INTERVAL_SECONDS` | `120` | How often the worker embeds chunks left pending (a write while the embeddings endpoint was down) and returns `in_progress` tasks whose lease ran out to `open`. |
| `CAPSA_TASK_LEASE_SECONDS` | `900` | How long a claim holds a task; must be greater than 0. The database clock decides when a lease has run out. |
| `CAPSA_INSTRUCTIONS_FILE` | *(empty)* | A file with the instructions the MCP server hands a client on connect — what capsa is and how to pick a tool. Empty: the built-in text. Arrives with the next release. |
| `CAPSA_TOOLS` | `memory,tasks,skills,lint` (all four) | The tool groups the MCP server exposes: an allow-list among `memory`, `tasks`, `skills` and `lint`. `memory` is always on; `CAPSA_TOOLS=memory` exposes the nine memory tools and nothing else. A token sees the enabled groups its scopes allow. Arrives with the next release. |
| `CAPSA_RERANK_BASE_URL` | *(empty)* | Optional reranker endpoint, any provider with an HTTP `/rerank` route. Empty: no reranking. See [Reranking](#reranking-optional). |
| `CAPSA_RERANK_API_KEY` | *(empty)* | Key for a hosted reranker; empty for a local one. |
| `CAPSA_RERANK_MODEL` | *(empty)* | The reranker's model name, as the provider spells it. |
| `CAPSA_RERANK_API` | *inferred from the host* | Request shape: `generic`, `voyage` or `cohere`. Inferred: OpenRouter, Jina, vLLM, TEI become `generic`; `api.voyageai.com` `voyage`; `api.cohere.com` `cohere`. |
| `CAPSA_RERANK_CANDIDATES` | `20` | How many top vector candidates the reranker sees. |
| `CAPSA_RERANK_MIN_SCORE` | `0` (off) | Drop reranked candidates below this relevance; `0` keeps everything the provider scored. |
| `CAPSA_CONTENT_KEY` | *(empty)* | The content key: 32 bytes in base64, from `capsa keygen`. Empty stores plaintext. Set it **before** storing anything that must be sealed. |
| `CAPSA_CONTENT_KEY_FILE` | *(empty)* | A file (`chmod 600`) holding the key. Preferred over the variable and wins when both are set. Must be readable by its owner alone and non-empty. |

Two more variables, not server settings: `ENV_FILE` (another env file than `.env`) and `READINESS_ADDR` (what `capsa ready` probes). The tests read `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_HOST`, `DB_NAME`, `DB_SSLMODE`; see [Development](#development).

### Embeddings

Any OpenAI-compatible `/embeddings` endpoint works. The stored vectors are 1024-wide, so the model must produce 1024 dimensions (MRL models take `dimensions: 1024`); other sizes are refused at startup. Vectors of different models are not comparable: switching the model means re-indexing (`capsa import` again).

| Provider | `CAPSA_EMBEDDINGS_BASE_URL` | `CAPSA_EMBEDDINGS_MODEL` | Key | Notes |
| --- | --- | --- | --- | --- |
| OpenRouter | `https://openrouter.ai/api/v1` | `qwen/qwen3-embedding-8b` (default) | yes | The best-measured model (strict R@5 93 %, MRR 0.804). 1024 dims through MRL; keeps the default query instruction. |
| Ollama, native or Docker | `http://127.0.0.1:11434/v1` | `bge-m3` or `qwen3-embedding:0.6b` | no | Both 1024 dims. `bge-m3` takes **no query instruction**: set `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION=` (empty). The Qwen3 model keeps the default. Check with `ollama show <model>`. |
| Text Embeddings Inference | `http://127.0.0.1:8080/v1` | whatever TEI serves | no | Local; no external dependency. |
| OpenAI | `https://api.openai.com/v1` | `text-embedding-3-small` or `-large` | yes | Both take `dimensions: 1024`, which is already the default. |

A local endpoint keeps every chunk text and query on your host; a hosted one sees them.

### Reranking (optional)

With `CAPSA_RERANK_BASE_URL` set, `memory_search` sends its top `CAPSA_RERANK_CANDIDATES` (default 20) vector candidates to the rerank provider, a cross-encoder that scores each chunk against the query, and returns them in the provider's order; the result reports `"mode": "vector+rerank"` and the reranker's name. `CAPSA_RERANK_MIN_SCORE` (default `0`, off) drops candidates the provider scored below it. A failing reranker never fails the search: it falls back to the vector order and the result's `fallback_reason` says so.

The request shape is inferred from the host (`CAPSA_RERANK_API` overrides it). Off by default: vectors alone measured well, a reranker is one more network call per query, and it is a second provider that sees the query and the candidate texts in plaintext. **Ollama has no rerank endpoint**, so a local reranker is TEI or vLLM. The cross-encoder stage has no benchmark report under `docs/eval` yet — expect no measured gain. The measurement on record is an LLM reranker at +2 p.p. R@5 for 5–30 s per query, which is why nothing in the retrieval path calls a model by default.

## Encryption

**The model.** With a key set, every content value is sealed on its way into the database and opened on its way out: AES-256-GCM, a random nonce per value, stored as `enc1:<key-id>:<base64>` in the existing text columns. The associated data binds each value to its row and column, so a ciphertext copied to another row does not open. The key id (8 hex characters of the key's fingerprint) is recorded in every value, which is what makes a rotation possible and a wrong key legible.

| Sealed | Plaintext, by design |
| --- | --- |
| concept `title`, `description`, `frontmatter`, `body`, `content` · version `content` · chunk `heading`, `text` · the files of a skill (their text) · episode `content` · query-log `query` | `path`, `type`, `tags`, `status`, `stale_after`, `trust_tier`, `superseded_by`, bundle `slug`/`title`/`description`, `content_hash`, the *names* of a skill's files, vectors (`embedding`), tokens (hash and prefix), audit log, query-log metadata, task leases (holder and `lease_until`) |

- **The embedding provider sees plaintext; the database does not.** A vector cannot be computed over ciphertext. A local endpoint keeps that text on your host; a hosted one does not. The same goes for the reranker, when on.
- **With a key, full-text search is off.** `memory_chunks.tsv` stores the words of every chunk, which is content; sealed chunks have no `tsv`. Search comes from the vector index only, which makes the embeddings endpoint a hard dependency when content is sealed.
- **Startup refuses a wrong key, or sealed content without a key.** It opens one sealed value of every table before serving. Plaintext rows with a key are a warning with the count, not an error.

```mermaid
flowchart LR
  plain["plaintext rows<br/>no key set"] -->|"capsa encrypt --yes<br/>one transaction, FOR UPDATE on every row"| sealed["sealed rows<br/>enc1:key-id:base64(nonce and ciphertext)"]
  sealed -->|"capsa decrypt --yes"| plain
  sealed --> start["at every start: the key check<br/>opens one sealed value of every table"]
  start -->|"a wrong key, or sealed content and no key"| refuse["the server refuses to start"]
  start -->|"the key opens them"| serve["serves; every read opens its value<br/>with AAD memory:table:row:column"]
  sealed --> dump[("what the database sees: ciphertext for the text;<br/>paths, types, tags, statuses, vectors<br/>and content hashes in the clear")]
```

**Order of operations: key first, then store.**

```bash
capsa keygen                                            # 1. make the key; keep it in a password manager NOW
export CAPSA_CONTENT_KEY_FILE=/etc/capsa/content.key    # 2. a chmod 600 file, preferred over the variable
capsa doctor --fix && capsa serve                       # 3. only now import what must be sealed
```

Rows written before the key existed stay plaintext until `capsa encrypt --yes` rewrites them (the server logs how many are left at every start). A key is never generated implicitly at first start: one that was generated and then lost takes the database with it.

**`capsa encrypt` and `capsa decrypt` are the same command in two directions.** Each proves first that the configured key opens what is already sealed. `--dry-run` counts and exits 0; without `--yes` it prints what it would change and exits 1, so a script notices that nothing was sealed; `--yes` rewrites every remaining value **in one transaction** with `FOR UPDATE` on every table, so a concurrent write waits and then sees the rewritten row instead of being overwritten. A connection that holds content rows for 30 s fails the run with a message, not a half-rewrite. Sealing a chunk sets its `tsv` to NULL; unsealing rebuilds it. Key rotation is the two commands: `decrypt --yes` with the old key, `encrypt --yes` with the new one.

**Backup advice.** Back up the key with the same care as the database, separately from it. A `pg_dump` of a sealed database is still sealed; a dump made while rows were plaintext is not. `capsa export` writes plaintext markdown: treat the output directory as you treat the key file. And again: **a lost key is a lost database.**

## Security model in ten lines

The short form; [SECURITY.md](SECURITY.md) has the threat model, the exact column lists, how tokens are stored, and how to report a vulnerability.

1. Sealing protects against a database or host compromise: a dump, a stolen disk, a leaked backup shows ciphertext, not knowledge.
2. It does not protect the shape of the knowledge base: paths, types, tags, statuses and bundle titles are plaintext, and `incidents/2026-04-churn` says a lot on its own.
3. It does not protect the vectors (a function of the text, stored plaintext) or `content_hash` (confirms a guess).
4. The capsa process holds the key and works with plaintext in memory; anyone who can run code as that user has the key.
5. The embeddings provider sees every chunk and every query in plaintext; the reranker, when on, sees the query and the top candidates. A local endpoint keeps them on your host.
6. Anyone with a valid token reads plaintext: sealing is not access control, tokens are.
7. Tokens are `mem_` plus 32 random base64url characters, shown once, stored as a SHA-256 with the first 12 characters for display; no default token exists, the first is minted with the CLI.
8. Scopes are `read`, `write`, `skills` and `admin`, with an optional bundle restriction that holds in every search mode and on every read and write; a foreign bundle answers 404 on reads, 403 on writes. A bundle-restricted admin token sees its bundles only — the routes of the whole installation answer 403.
9. The server speaks plain HTTP on loopback and has no TLS: expose it only behind a TLS reverse proxy. JSON bodies are capped at 4 MiB; there is no rate limiting.
10. A lost key is a lost database: no escrow, no recovery. Key first, then store.

## Retrieval quality

75 blind questions over a real OKF bundle (899 files): 70 answerable with a gold file each, 5 unanswerable. The questions were written by a separate agent that knew nothing of the retrieval methods; **the question set is not published because it references private documents.** The metric is file-level recall (a hit is a gold file in the top-k) and the bytes an agent reads up to the first hit. Strict gold set, from [docs/eval/models_strict.md](docs/eval/models_strict.md):

| Method | R@1 | R@3 | R@5 | R@10 | MRR@10 | All gold in top 10 | KB read to an answer |
| --- | --- | --- | --- | --- | --- | --- | --- |
| grep, literal | 6 % | 29 % | 37 % | 61 % | 0.224 | 53 % | 420.7 |
| PostgreSQL full-text over chunks | 36 % | 56 % | 69 % | 81 % | 0.495 | 76 % | 7.0 |
| vectors, `bge-m3` (local) | 60 % | 86 % | 91 % | 96 % | 0.727 | 90 % | 3.3 |
| **vectors, `qwen3-embedding-8b` (the default)** | **70 %** | **89 %** | **93 %** | **97 %** | **0.804** | **96 %** | **2.2** |

What it means:

- Dense vectors find what grep cannot: on paraphrased questions R@5 is 87 % for the default against 33 % for grep and 27 % for full-text; on cross-lingual questions 90 % against 20 %. On exact identifiers they lose nothing (93 % against 47 %).
- An agent reads about 2–3 KB to an answer instead of 400 KB.
- No model abstains on cosine: the top-1 similarity of an unanswerable question overlaps that of an answerable one (0.679 against 0.676 for the default). That is why `low_confidence` is advisory and the tool tells the agent to read the chunks.
- Full-text is a fallback (69 % R@5), not a default; a hybrid of the two scored *lower* than vectors alone (89 % R@5, MRR 0.68). An LLM reranker added +2 p.p. R@5 for 5–30 s per query. Those two comparisons come from the notes of the experiment that preceded capsa: the question set is private, and no report under `docs/eval/` holds them.

Lenient gold set (any file containing the answer), from [docs/eval/models_strict_lenient.md](docs/eval/models_strict_lenient.md): grep 50 % R@5, full-text 77 %, `bge-m3` 94 %, the default 96 %. A multimodal candidate that also embeds images, [docs/eval/models_pplx_v2.md](docs/eval/models_pplx_v2.md): 90 % / MRR 0.784. The full comparison of ten models (cost and time per full indexation, paired wins/ties/losses with confidence intervals) is in `docs/eval/`; embedding the whole corpus costs about $0.01.

## Architecture

```mermaid
flowchart LR
  agent["agent<br/>(an MCP client)"] --> bearer["internal/bearer<br/>one gate: token, scopes,<br/>bundle restriction"]
  bearer --> mcp["internal/mcp<br/>/mcp"]
  bearer --> api["internal/api<br/>/api/admin"]
  console["the admin console<br/>/admin/ (static files)"] --> api
  mcp --> svc["internal/service<br/>the domain logic, no SQL"]
  api --> svc
  cli["the capsa CLI<br/>import, lint, encrypt, token"] --> svc
  subgraph boundary["the sealing boundary: the only code that opens a sealed value"]
    store["internal/store<br/>all the SQL; seals on a write, opens on a read"]
  end
  svc --> store
  store --> pg[("PostgreSQL + pgvector<br/>concepts, chunks, versions, edges, leases")]
  svc -. "chunk texts and queries, in plaintext" .-> embed["an embedding provider<br/>Ollama, TEI, OpenRouter"]
  svc -. "the query and the top candidates" .-> rerank["a reranker, optional<br/>TEI, vLLM, Voyage, Cohere"]
```

One process over one database. Every request passes `internal/bearer` once; the handlers hold no logic; the service holds no SQL; and only `internal/store` ever opens a sealed value — which is why a content column read anywhere else returns ciphertext without an error.

```
cmd/capsa/          the CLI (cobra): serve, ready, doctor, token, import, export, index, stats, lint, keygen, encrypt, decrypt
config.go server.go package capsa: CAPSA_* settings + .env, the routes, the startup content check, the worker (lease janitor, pending chunks)
okf/                public OKF v0.3 package: bundle scan, concept parsing, links, trust tier, the heading chunker,
                    the Task and Skill vocabulary, the linter (46 rules) and its fixes
internal/adminui/   the admin console at /admin/: embedded static files, strict CSP, talks to the admin API
internal/api/       admin REST handlers under /api/admin
internal/bearer/    the one auth gate: Authorization: Bearer → token → scope (MCP and admin both)
internal/database/  pool, embedded migrations (advisory lock, schema_migrations), doctor
internal/embed/     Provider interface, OpenAI-compatible client, deterministic fake for tests
internal/httpx/     JSON and error writers, the 4 MiB body cap
internal/mcp/       the MCP server: the tool schemas and the handlers
internal/rerank/    optional cross-encoder stage: generic / voyage / cohere request shapes
internal/service/   domain: import/export, put/deprecate, search + fallback + re-scoring, tasks, skills, lint, tokens, indexing, logs
internal/store/     pgx repository: the only package that opens sealed values; vector and full-text search; task leases
migrations/         embedded SQL, NNNNNN_name.up.sql / .down.sql pairs (three today)
```

Dependencies: pgx v5, golang-migrate v4, the official MCP SDK (`github.com/modelcontextprotocol/go-sdk`, which replaces `mark3labs/mcp-go` in the next release), cobra, testify, `go.yaml.in/yaml/v3`. Stdlib `net/http`, no framework. [`scripts/thirdparty.sh`](scripts/thirdparty.sh) lists every module the binary bundles with its licence; CI fails on one it does not know.

### A write and a read, end to end

A `memory_put`, from the agent's call to the stored row — the order of the writes, and where each value is sealed (the AAD `memory:<table>:<row>:<column>`):

```mermaid
sequenceDiagram
  autonumber
  participant A as agent
  participant S as internal/service
  participant R as internal/store
  participant D as PostgreSQL
  participant E as embedding provider
  A->>S: memory_put(bundle, path, content)
  S->>S: parse the file: refuse one without a type, and a Skill needs the skills scope
  S->>R: upsert the concept
  R->>D: the row, sealed: title, description, frontmatter, body, content<br/>AAD memory:concept:<bundle id>:<path>:<column>
  R->>D: a version row when the content changed<br/>AAD memory:version:<concept id>:<version>:content
  S->>R: replace the chunks
  R->>D: heading and text sealed, AAD memory:chunk:<concept id>:<ord>:<column>,<br/>tsv NULL while sealed
  S->>E: the chunk texts, in plaintext
  E-->>S: vectors, halfvec(1024)
  S->>R: store the embeddings
  Note over S,E: no provider, or it failed: the chunks stay pending,<br/>and the worker embeds them at its next pass
  S->>R: rebuild the edges of the bundle and audit concept.put
  S-->>A: bundle, path, version, created, status, trust_tier
```

A `memory_search`, from the call to the answer — who embeds, where the one filter lives, and where the sealed text is opened:

```mermaid
sequenceDiagram
  autonumber
  participant A as agent
  participant S as internal/service
  participant E as embedding provider
  participant R as internal/store
  participant X as reranker (optional)
  A->>S: memory_search(query, bundle?, type?, tags?)
  S->>E: the query, in plaintext
  E-->>S: the query vector
  S->>R: SearchVector with one filter
  Note over R: the WHERE clause both search modes share: bundle, type, tags,<br/>current concepts only, and the token's bundle restriction
  R->>R: exact cosine scan, LIMIT limit x 4, then open the sealed chunks
  R-->>S: the candidates
  opt a reranker is configured
    S->>X: the query and the top CAPSA_RERANK_CANDIDATES texts
    X-->>S: a relevance score per candidate
  end
  S->>S: the reranker's order, or lexRerank: a key-term boost of 0.02 per term, cap 0.06,<br/>then at most 2 chunks per concept among the first 5, then cut to the limit
  S->>R: one row in the query log (the query sealed) and touch the token
  S-->>A: mode, hits, low_confidence, fallback_reason, reranker
  Note over S,E: no provider, or it failed: the full-text fallback, mode fts
```

### Admin page and admin API

The admin page at `/admin/` is served by the binary (embedded static files, no build step, a CSP without `inline`). It opens with a status strip (health, version, sealed or plaintext, vector search or not, pending chunks), and works by task: browse bundles and read or edit concepts, preview a search exactly as an agent gets it, mint and revoke tokens (the form offers the four scopes), read the query log and the audit log. The token is kept in the browser tab's session storage and sent only as a bearer header. A bundle-restricted admin token gets the sections it may use: Browse and Search.

All routes are under `/api/admin` and need a bearer token with the `admin` scope (`Authorization: Bearer mem_…`). Errors are JSON `{"detail": "…"}`: 401 no header, 403 invalid or revoked token, missing scope, or a bundle-restricted token on a whole-installation route; 404 unknown bundle or row (a bundle outside a restricted token's list reads the same way); 400 invalid concept, path, scope or query; 409 a taken slug or a version conflict; 422 malformed body; 413 body over 4 MiB; 503 token store unavailable.

| Method and path | Body / query | Response |
| --- | --- | --- |
| `GET /api/admin/bundles` | none | Bundles with concept and pending-chunk counts; a restricted token sees its own only. |
| `POST /api/admin/bundles` | `{"slug", "title", "description"}` | 201; creates an empty bundle. |
| `DELETE /api/admin/bundles/{slug}` | none | `{"deleted": "slug"}`: the bundle and everything in it. |
| `GET /api/admin/bundles/{slug}/concepts` | `?prefix=services/`, `?include_deprecated=true` | `{"concepts": [...]}`: path, type, title, description, status, version. |
| `GET /api/admin/bundles/{slug}/concepts/{path...}` | none | One concept: the whole file, neighbours, version, staleness. |
| `PUT /api/admin/bundles/{slug}/concepts/{path...}` | `{"content": "…"}`, optional `"expected_version": N` | Stores the whole file as `memory_put` would, audited as `admin:<token name>`; 201 when created, else 200, with `{bundle, path, version, created, status, trust_tier}`. The bundle must exist (404). With `expected_version` (0 for a concept that must not exist yet) a concept at another version answers 409 and is left alone. |
| `GET /api/admin/bundles/{slug}/episodes` | `?limit=50` (20–200) | `{"episodes": [...]}`: the raw notes, newest first. |
| `GET /api/admin/search` | `?q=` (required), `?bundle=`, `?limit=` (8–50) | The `memory_search` answer: `{mode, hits[], low_confidence, fallback_reason?, reranker?}`, with the admin token as the caller, so its bundle restriction holds. Logged in the query log like any search. |
| `GET /api/admin/status` | none | `{"embeddings": bool, "sealed_values": N, "plaintext_values": M}`: whether vector search is available and how the stored content sits. |
| `GET /api/admin/tokens` | none | `{"tokens": [...]}`: name, prefix, scopes, bundles, last use, revoked at. Never the hash. |
| `POST /api/admin/tokens` | `{"name", "scopes": ["read"], "bundles": ["a","b"]}` | 201 with the plaintext, shown once. |
| `DELETE /api/admin/tokens/{id}` | none | `{"revoked": "id"}`. |
| `GET /api/admin/stats` | none | Bundles, per-tool query aggregates (calls, vector calls, average latency and results, last use), token count. |
| `GET /api/admin/queries` | `?limit=100` (max 1000) | `{"queries": [...]}`: the newest searches. |
| `GET /api/admin/audit` | `?limit=100` (max 1000) | `{"audit": [...]}`: the newest writes. |

The first token cannot come from the API (a fresh database has none): mint it with `capsa token create --name admin --scopes admin`. The linter, the tasks and the skills have no admin routes yet; [docs/lint.md](docs/lint.md) and [docs/tasks-skills.md](docs/tasks-skills.md) name the ones planned.

## Development

```bash
go build ./... && go vet ./...
golangci-lint fmt --diff ./...     # gofmt + goimports: exits 1 on a file it would rewrite
golangci-lint run ./...            # .golangci.yml; the CI gate (new code is linted against origin/main)
scripts/thirdparty.sh              # the licences of what the binary bundles; non-zero on a problem

# the tests need a PostgreSQL with pgvector; without DB_PORT they skip silently: a skip is not a pass
docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=postgres pgvector/pgvector:pg16
DB_PORT=5432 DB_USER=postgres DB_PASSWORD=postgres go test -race -shuffle=on -count=1 ./...
make cover DB_PORT=5432            # the same with a profile: the coverage of every package and the total
make smoke                         # end-to-end: build, doctor, serve, import, MCP search, export, encrypt/decrypt
```

Every database test gets a fresh scratch database and drops it. `testdata/smoke/` is a tiny OKF bundle for the end-to-end smoke test. [CONTRIBUTING.md](CONTRIBUTING.md) has the conventions (testify, table-driven, `-race`, Conventional Commits); [AGENTS.md](AGENTS.md) says the same for coding agents; [docs/design.md](docs/design.md) is the design and the decisions; [docs/journal/](docs/journal) records why things changed.

### A release

```mermaid
flowchart LR
  tag["a tag vX.Y.Z on main"] --> gr["GoReleaser<br/>six archives, checksums.txt, an SBOM each,<br/>six Linux packages, the release notes"]
  gr --> rel[("the GitHub Release<br/>+ capsa.json and Casks/capsa.rb<br/>committed back to main")]
  tag --> img["the image job<br/>linux/amd64 and arm64,<br/>provenance, SBOM, THIRD-PARTY.md"]
  img --> ghcr[("ghcr.io/svetlovtech/capsa<br/>X.Y.Z, X.Y, X, latest")]
  tag --> reg["the registry job<br/>server.json, stamped with the version"]
  img --> reg
  reg --> mcp[("the MCP Registry<br/>io.github.svetlovtech/capsa")]
  main["a push to main"] --> edge["the image job again"] --> ghcr2[("the same image, tag edge")]
```

A tag `vX.Y.Z` on `main` runs `.github/workflows/release.yml`: GoReleaser builds six archives (`.zip` on Windows), six Linux packages (`.deb`, `.rpm`, `.apk`), `checksums.txt`, an SBOM per archive and the release notes, and commits the Scoop manifest and the Homebrew cask back into the repository; the image job pushes the multi-platform image to GHCR; the registry job publishes `server.json` to the MCP Registry. A tag with a pre-release suffix (`v1.2.3-rc1`) publishes a pre-release and skips the cask and the registry entry. The whole chain, and what is still open (a Homebrew tap, signing, winget), is in [docs/releases.md](docs/releases.md).

## Roadmap

**In flight** (a branch was being written on 2026-12-03; none of it is on `main` yet):

- The MCP server on the official SDK, protocol revision 2026-07-28 as a stateless core, and `capsa mcp` over stdio — with the tools `memory_edit`, `memory_changes`, `okf_lint`, `task_create`, `task_list`, `task_claim`, `task_update`, `skill_list`, `skill_get`, `skill_put`, `skill_deprecate`, `expected_version` on `memory_put` and `memory_deprecate`, and the `CAPSA_TOOLS` allow-list of tool groups.
- A skill as a folder: `<name>/SKILL.md` and its files, stored with the skill and sealed like every content column; `capsa import --skills` and `capsa export --skills`; `files` on `skill_put` and `file` on `skill_get`.
- Embedding model identity: record the model per chunk and re-embed on change (a second 1024-dimension model today mixes vectors silently), with a byte budget on results and a `truncated` flag.

**On `main`, waiting for the next release**: tasks with a lease (the domain layer, migration `000003`, the lease janitor); skills under the `skills` scope; the OKF linter (`capsa lint`, 46 rules, and the `lint` counts of `capsa import`); the admin console, the admin routes for search, status and the editor; the distribution chain (packages, Scoop, Homebrew cask, install script, MCP Registry); CI under a 44-linter gate and a 91.4 % coverage of the statements.

**Next, in this order:**

1. The reranker evaluation arm in `docs/eval`: the stage exists, its numbers do not.
2. Files and assets: content-addressed blobs (zstd, sealed), text extraction, upload.
3. Consolidation of the episode log into concepts, and forgetting.
4. The admin routes for tasks, skills and the linter.

## License

[Apache-2.0](LICENSE). Every release carries `THIRD-PARTY.md` with the licences and notices of the modules it bundles ([`scripts/thirdparty.sh`](scripts/thirdparty.sh), [docs/licenses/](docs/licenses/README.md)); the landing page's fonts are under the SIL Open Font License 1.1.
