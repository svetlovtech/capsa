# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Tasks as concepts of `type: Task` in the domain layer: the lifecycle in the OKF `status` field (`open`, `in_progress`, `done`, `failed`, `cancelled`), dependencies as the extension key `x-capsa-depends-on` (concept ids; `depends_on` edges, with `blocks` derived from them), and an atomic claim with a lease — `INSERT … ON CONFLICT DO UPDATE … WHERE lease_until <= now()` — so two agents racing for a task get exactly one winner. `ClaimNextTask` is the work queue (`FOR UPDATE SKIP LOCKED`: two workers never take the same task). Service methods: `TaskCreate`, `ClaimTask`, `ClaimNextTask`, `RenewTask`, `CompleteTask`, `FailTask`, `ReleaseTask`, `ListTasks`, `ReleaseExpiredTasks`. Tasks are not current knowledge and keep out of `memory_search` and the default `memory_list`.
- Migration `000003_tasks`: `memory_task_leases` (no content in it, so nothing sealed). Both directions work.
- A lease janitor in the server's worker: an `in_progress` task whose lease ran out — or whose worker died — goes back to `open` as a version of `process:lease-janitor`. It runs at start and at every `CAPSA_INDEX_INTERVAL_SECONDS`, also without an embeddings provider.
- `CAPSA_TASK_LEASE_SECONDS` (default 900, must be greater than 0): how long a claim holds a task.
- Skills as concepts of `type: Skill` with `name` and `description` — the keys of an Agent Skills `SKILL.md` — stored under `skills/<name>`: `ListSkills`, `GetSkill`, `PutSkill` (with `expected_version`, `ErrVersionConflict`; an update keeps unknown keys), `DeprecateSkill`.
- The `skills` scope (`capsa token create --scopes …,skills`): writing a Skill needs it, `write` alone does not imply it and neither does `admin`; `skills` alone writes nothing else.
- `docs/tasks-skills.md`: the model, the scopes rule, the service API, and the MCP tools and admin routes to wire.

### Changed

- `memory_put` of a `type: Skill` concept is refused (`ErrForbidden`) from a token without the `skills` scope; a token with `skills` but without `write` may put Skills only.
- `memory_put` parses the file before it resolves the bundle, so a file that is not a concept no longer leaves an empty bundle behind.
- The worker no longer returns early when no embeddings provider is configured.

## [0.1.0] - 2026-12-02

First public preview.

### Added

- `capsa serve`: one binary over one PostgreSQL database (pgvector 0.7.0 or newer for `halfvec`). The schema is embedded and migrated at every start, under an advisory lock so replicas can start together. Bare `capsa` prints help.
- MCP server at `/mcp` (Streamable HTTP, stateless) with seven tools: `memory_search`, `memory_get`, `memory_list`, `memory_remember`, `memory_put`, `memory_deprecate`, `memory_whoami`. Every answer is JSON text.
- Admin REST API under `/api/admin`: bundles, concepts, episodes, tokens, stats, the query log and the audit log.
- Health routes: `/healthz` (process) and `/readyz` (database).
- Bearer tokens with `read`, `write` and `admin` scopes and an optional bundle restriction; the plaintext is shown once and only its SHA-256 is stored. `capsa token create --name X --scopes read,write [--bundles a,b]`, `capsa token revoke --name X`.
- OKF v0.3 bundles in and out: `capsa import --dir DIR --slug SLUG [--prune] [--index] [--wrap]` and `capsa export --slug SLUG --dir DIR`. Concepts are stored verbatim, versioned, chunked by headings (700–1400 bytes) and embedded as `halfvec(1024)`.
- Semantic search with an exact cosine scan, filters on bundle, type, tags and status, a key-term boost, at most two chunks per concept in the first five results, and a full-text fallback when the embedding provider is unavailable. Non-current concepts (deprecated, unknown status) are excluded unless asked for.
- `memory_remember`: an append-only episode log of raw notes. It is not searched by `memory_search` and nothing consolidates it yet; `memory_put` is the tool for knowledge that must be found later.
- Embeddings through any OpenAI-compatible `/embeddings` endpoint — OpenRouter (default model `qwen/qwen3-embedding-8b`), Ollama, Text Embeddings Inference, OpenAI — at 1024 dimensions; other sizes are refused with a clear message. An empty base URL turns vector search off.
- Optional reranker stage: a cross-encoder over HTTP re-orders the top vector candidates (`CAPSA_RERANK_BASE_URL`, `_API_KEY`, `_MODEL`, `_API` = generic | voyage | cohere, `_CANDIDATES` = 20, `_MIN_SCORE` = 0 off); the answer reports `"mode": "vector+rerank"`, and a failing reranker falls back to the vector order.
- Content sealing at rest: AES-256-GCM per value, bound to its row and column, in the existing text columns. `capsa keygen`, `capsa encrypt --dry-run`, `capsa decrypt --yes`. The server refuses a wrong key, or sealed content without a key, at startup.
- `capsa doctor --fix`: checks the URL, the connection, the PostgreSQL version, pgvector, the role's privileges and the schema, and creates the pgvector extension when the role may.
- `capsa ready` (the container healthcheck), `capsa index`, `capsa stats`, `capsa version`.
- Settings from `CAPSA_*` environment variables or a `.env` file (the file wins); `.env.example` documents every key.
- An indexing worker that embeds the chunks a write or an import left pending while the embeddings endpoint was down.
- A query log and an audit log behind every search and every write.
- A setup skill for AI agents, `skills/capsa-setup/SKILL.md`: preflight, three install paths (Docker Compose, binary, fully native with PostgreSQL + pgvector on the host and Ollama as a native app), tokens, MCP clients, import, hand-over, troubleshooting.
- Retrieval benchmark over 75 blind questions on a real OKF bundle: `docs/eval/`.
