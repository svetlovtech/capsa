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
- `make cover`: the test suite with a coverage profile, then the coverage of every package and the total.
- CI uploads the coverage profile to Codecov after the 70 % coverage gate (an upload that fails is not a red build).
- `docs/journal/`: the decisions behind capsa and the cases that taught something, starting with the move out of the private monorepo, why research digests stay out of the repositories, why Apache-2.0 stays, and the slop audit of 2026-12-02.
- The Docker image declares the Open Containers labels (title, description, source, licenses, version), so a plain `docker build` describes the image the way the GHCR image does.
- An OKF linter, `capsa lint`: checks a bundle directory (`--dir`) or a stored bundle (`--slug`) against OKF v0.3 and the capsa Task and Skill model — 46 rules with stable ids (`OKF-E001`…, `CAPSA-W001`…); errors are non-conformance only, so a conformant bundle lints to zero errors however ugly it is. `--format text|json|sarif` (SARIF 2.1.0 for code scanning), `--rules`, `--strict`, and `--fix`: a dry run by default (exit 1 when something would change), `--yes` writes the directory or stores a new version of each fixed concept (actor `cli:lint`). The fixes are line edits only — a `title` from the first heading, a `description` from the first prose line, `okf_version` quoted as written — and keep every other byte. The engine is public: `okf.LintBundle`, `okf.LintContent`, `okf.ApplyFixes`, `okf.FixContent`, `okf.Rules`; `okf.ScanBundleWith` with `ScanBundleOptions{Lenient: true}` collects a file it cannot read in `Bundle.FileErrors` instead of failing the scan. See `docs/lint.md`.
- Service: `LintBundle`, `LintBundleAs`, `FixBundle`, `FixBundleAs` (audit `bundle.lint_fix`), `LintContent` — the API the `okf_lint` tool and the admin route are wired on.
- Admin API: `GET /api/admin/search` runs a search with the admin token as the caller (its bundle restriction holds), `PUT /api/admin/bundles/{slug}/concepts/{path...}` stores a concept's whole file with an optional `expected_version` (409 on a mismatch), and `GET /api/admin/status` reports whether vector search is available and how many stored content values are sealed.
- Admin page: a status strip on Browse (health, version, sealed or plaintext, vector search, pending chunks), a search preview that shows an agent's answer, a reader that renders markdown with a table of contents, and an editor whose save carries the version it opened. A bundle-restricted admin token can now enter the console and gets the sections it may use.
- Landing page: `site/` rebuilt on a design system shared with the admin page (self-hosted Source Serif 4 and Source Sans 3, OKLCH tokens, a designed dark mode), with an Open Graph image, a favicon and JSON-LD.
- Linux packages (`.deb`, `.rpm`, `.apk` for amd64 and arm64), a Scoop manifest and a Homebrew cask with every release, an install script (`scripts/install.sh`: downloads the right archive, checks `checksums.txt`, installs to `/usr/local/bin` or `~/.local/bin`), and `server.json` published to the MCP Registry (`io.github.svetlovtech/capsa`). The distribution matrix and what is still open are in [docs/releases.md](docs/releases.md).
- A skill is a folder: the `SKILL.md` as the Skill concept and the other files of the folder as skill files of that concept (migration `000004_skill_files`: path, media type, size, SHA-256 and the content, `UNIQUE (concept_id, path)`, gone with the skill). Text only in this release — UTF-8, 64 KiB a file, 64 files a skill; a binary file is refused by path and nothing of the write is stored. A symbolic link is never followed. Format: the Agent Skills specification, read on 2026-12-03.
- A skill file's content is a content column and is sealed like every other: `memory:skill_file:<concept-id>:<path>:content` — a natural key, known before the insert. `capsa encrypt` and `capsa decrypt` rewrite the files, the startup check probes them, and the coverage canary writes a marker through the new path.
- Service: `PutSkillWithFiles` (every file checked before anything is written; a bad file refuses the whole write and the concept does not change), `ListSkillFiles`, `GetSkillFile`, `ImportSkills`, `ExportSkills`; the errors `ErrInvalidSkillFile` and `ErrDirNotEmpty`. The parser is public: `okf.ParseSkillDoc`, `okf.LoadSkillFolder`, `okf.ValidateSkillFile`, `okf.ValidateSkillFiles`, `okf.ValidateSkillFilePath`. See [docs/skills.md](docs/skills.md).
- Audit actions `skill.replace_files` (the count of files, in the write's own transaction) and `bundle.import_skills`.
- `capsa import --skills`/`-k`: a directory of Agent Skills — every subdirectory with a `SKILL.md` becomes a skill under `skills/<name>`, its files sealed with it; `--prune` removes the skills the directory no longer holds. `capsa export --skills`/`-k`: the skills back as folders, byte for byte, into an empty directory — a non-empty one is refused without `--yes`/`-y`.
- `testdata/skills/`: three fictional skills for the round trip, and `docs/journal/014`.

### Changed

- The lint gate is wider: twenty-two linters and nineteen more revive rules, each clean on the whole tree when enabled.
- `capsa doctor` asks pgvector's version once; the repository checks the error of every query; the mass rewrite reads each table through one typed helper; a 1024-dimension vector is rendered in 2 allocations instead of 1039. No change in behaviour, output or SQL.
- The test suite covers 91 % of the statements (from 75 %): the CLI and the test database helper had no tests at all.
- `memory_put` of a `type: Skill` concept is refused (`ErrForbidden`) from a token without the `skills` scope; a token with `skills` but without `write` may put Skills only.
- `memory_put` parses the file before it resolves the bundle, so a file that is not a concept no longer leaves an empty bundle behind.
- The worker no longer returns early when no embeddings provider is configured.
- `capsa import` reports `lint: {errors, warnings}` in its JSON — what the linter found in the directory; the lint never blocks an import, and a file that does not parse still stops it as before.
- `capsa import` prints one JSON document. It printed two when it embedded — `{"embedded": N}` and then the stats — so a script had to take the last one; the count is a field of the stats now (`embedded`), and why nothing was embedded goes to stderr. `capsa index` keeps its one document.

### Fixed

- `capsa import --dir .` (and a bundle root whose own name starts with a dot) scanned nothing and reported an empty bundle; with `--prune` it removed every concept of the bundle. The bundle root is scanned however it was named.
- `capsa export` regenerated `index.md` with paths where the source had titles: the concepts came back 1:1, the index did not. Every link is titled again, as the bundle had it. The file is still regenerated, not stored: the links come in path order, so a hand-ordered index is not byte for byte.

### Docs

- README rewritten to be scannable: badges, a table of ways to install, a mermaid diagram of a search, a real trimmed tool answer, an OKF file in fifteen lines, the OpenCode V2 client shape, the security model in ten lines, and a roadmap that names what lands in 0.2.0.
- Design notes for the admin page (`internal/adminui/DESIGN.md`) and the landing page (`site/DESIGN.md`), each with the headless method and its audit.
- Engineering journal `docs/journal/` opened with entry 006.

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
