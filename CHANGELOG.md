## [Unreleased]

### Added

**Tasks and skills**

- Tasks as concepts of `type: Task`: the lifecycle in the OKF `status` field (`open`, `in_progress`, `done`, `failed`, `cancelled`), dependencies as the extension key `x-capsa-depends-on` (stored once, as `depends_on` edges; `blocks` is derived), and an atomic claim with a lease — `INSERT … ON CONFLICT DO UPDATE … WHERE lease_until <= now()` — so two agents racing for a task get exactly one winner. `ClaimNextTask` is the work queue (`FOR UPDATE SKIP LOCKED`: two workers never take the same task). Tasks are not current knowledge and stay out of `memory_search` and the default `memory_list`. Migration `000003_tasks`: `memory_task_leases`, which holds no content, so nothing in it is sealed. Service: `TaskCreate`, `ClaimTask`, `ClaimNextTask`, `RenewTask`, `CompleteTask`, `FailTask`, `ReleaseTask`, `ListTasks`, `ReleaseExpiredTasks`.
- A lease janitor in the server's worker: an `in_progress` task whose lease ran out — or whose worker died — goes back to `open` as a version of `process:lease-janitor`, at start and at every `CAPSA_INDEX_INTERVAL_SECONDS`, with or without an embeddings provider. `CAPSA_TASK_LEASE_SECONDS` (default 900, must be greater than 0) is how long a claim holds a task.
- Skills as concepts of `type: Skill` with `name` and `description` — the keys of an Agent Skills `SKILL.md` — stored under `skills/<name>`: `ListSkills`, `GetSkill`, `PutSkill` (with `expected_version`; an update keeps the keys it does not know), `DeprecateSkill`.
- The `skills` scope (`capsa token create --scopes read,write,skills`): writing a Skill needs it; `write` does not imply it and neither does `admin`, and `skills` alone writes nothing else. The rule lives in `service.PutConcept`, so `memory_put` and `memory_deprecate` of a Skill are refused without it too.

**The OKF linter**

- `capsa lint`: checks a bundle directory (`--dir`) or a stored bundle (`--slug`) against OKF v0.3 and the Task and Skill model — 46 rules with stable ids (`OKF-E001`…, `CAPSA-W001`…); an error is non-conformance only, so a conformant bundle lints to zero errors however ugly it is. `--format text|json|sarif` (SARIF 2.1.0 for code scanning), `--rules`, `--strict`, and `--fix`: a dry run by default (exit 1 when something would change), `--yes` writes the directory or a new version of each fixed concept (actor `cli:lint`). The fixes are line edits only and keep every other byte. The engine is public: `okf.LintBundle`, `okf.LintContent`, `okf.ApplyFixes`, `okf.FixContent`, `okf.Rules`. See [docs/lint.md](docs/lint.md).
- Service: `LintBundle`, `LintBundleAs`, `FixBundle`, `FixBundleAs` (audit `bundle.lint_fix`), `LintContent`. `capsa import` reports `lint: {errors, warnings}` — what the linter found; the lint never blocks an import.

**The admin console and the landing page**

- Admin API: `GET /api/admin/search` runs a search with the admin token as the caller (its bundle restriction holds); `PUT /api/admin/bundles/{slug}/concepts/{path...}` stores a concept's whole file with an optional `expected_version` (409 on a mismatch); `GET /api/admin/status` reports whether vector search is available and how many stored content values are sealed.
- The admin console rebuilt: a status strip on Browse (health, version, sealed or plaintext, vector search, pending chunks), browse, a search preview that shows an agent's answer, a reader with a table of contents, an editor whose save carries the version it opened. A bundle-restricted admin token can enter and gets the sections it may use. The token form offers the `skills` scope; the reader shows a task's lifecycle status and a skill's name.
- Landing page `site/`: rebuilt on a design system shared with the console (self-hosted Source Serif 4 and Source Sans 3, OKLCH tokens, a designed dark mode), and it shows capsa running instead of describing it: five step-by-step figures (a concept's fields sealing as a seam is drawn, with sealing as a choice; a copied ciphertext refused by its row binding; a query walking the retrieval path past an absent LLM; two workers racing for one claim until the lease runs out; three agents sharing one memory through the feed and the version check), the five-minute path typed in a terminal, the benchmark as bars, eighteen MCP tools with a scope filter, the security model in ten lines, an Open Graph image, a favicon and JSON-LD. Every figure is complete without JavaScript and under reduced motion, and every sealed value is from a scratch run whose key was discarded. Journal entry 011.

**The MCP server**

- The MCP server on the official Go SDK (`github.com/modelcontextprotocol/go-sdk` v1.9.0; `mark3labs/mcp-go` is gone), speaking revision 2026-07-28 of the protocol: a stateless core at `/mcp` — no sessions, no handshake, `server/discover`, every request carrying its version in `_meta` and the `Mcp-Method`/`Mcp-Name` headers, a foreign `Origin` answered with 403, a legacy `initialize` still served — and the same tools over stdio with `capsa mcp` (one token, from `CAPSA_TOKEN`; a usage error without it). See `docs/mcp.md`.
- Ten tools over the service layer that had no transport: `okf_lint` (a stored bundle, one concept, or a draft; `fix: none | dry_run | apply`), `task_create`, `task_list`, `task_claim` (a path, renewed when the token holds it, or the next ready task — `task: null` when nothing is ready), `task_update` (`complete | fail | release`), `skill_list`, `skill_get`, `skill_put` (`expected_version`), `skill_deprecate`. `memory_get` and `skill_get` take `offset` and `limit`; `memory_list` pages behind an opaque cursor.
- Every tool answers with one object in two serializations: the data in `structuredContent` and the same object as compact JSON in the text — what OpenCode's Code Mode hands the model's code — with an `outputSchema` derived from the code, `readOnlyHint` on the reads, and `isError` answers that name the tool and the cause. A token's `tools/list` holds only the tools its scopes allow, in a fixed order, cached for a minute (`cacheScope: private`); a tool left out is refused with the scope it needs.
- A byte budget on every answer (`CAPSA_MCP_MAX_RESULT_BYTES`, default 32 KiB): a long content comes back as a window with `truncated` and `next_offset`, search chunks are shortened with a marker, a page is cut with its cursor.
- `CAPSA_TOOLS`: the tool groups the server exposes (`memory`, `tasks`, `skills`, `lint`), all by default, `memory` always on.
- `CAPSA_INSTRUCTIONS_FILE`: a file whose text replaces the MCP server's built-in instructions.
- Admin API: `GET /api/admin/bundles/{slug}/lint` and `POST …/lint/fix` (`{"apply": false}` is a dry run); the task routes — `GET|POST …/tasks`, and `POST …/tasks/{claim, claim-next, renew, complete, fail, release}` with the task's `path` in the body; the skill routes — `GET …/skills`, `GET|PUT …/skills/{name}`, `POST …/skills/deprecate`. `respond` maps the service's task and skill errors: the invalid ones to 400, the conflicts to 409.
- `memory_whoami` reports the bundles as slugs, the server's `version` and a `catalog_hash` (the version, the instructions and the tool groups) for telling a changed catalog from a cached one.

**Distribution and licences**

- Linux packages (`.deb`, `.rpm`, `.apk` for amd64 and arm64), a Scoop manifest and a Homebrew cask with every release, an install script ([`scripts/install.sh`](scripts/install.sh): downloads the archive, checks `checksums.txt`, installs to `/usr/local/bin` or `~/.local/bin`), and `server.json` published to the MCP Registry (`io.github.svetlovtech/capsa`). The matrix and what is still open are in [docs/releases.md](docs/releases.md).
- [`scripts/thirdparty.sh`](scripts/thirdparty.sh) lists every module the binary bundles with the licence read from its root, and exits non-zero on a licence it does not know or a `NOTICE` file that is not reproduced under `docs/licenses/notices/`; CI runs it. One was found and is carried: `go.yaml.in/yaml/v3` is MIT for the files ported from libyaml and Apache-2.0 for the rest, and ships a `NOTICE`. Every release archive and package now carries a generated `THIRD-PARTY.md` with the notices, and the image too.
- [`docs/licenses/`](docs/licenses/README.md): the SIL Open Font License 1.1 and the notices of the landing page's two fonts, verified against Adobe's repositories on 2026-12-03.
- The Docker image declares the Open Containers labels (title, description, source, licenses, version), so a plain `docker build` describes the image the way the GHCR image does.
- `make cover`: the test suite with a coverage profile, then the coverage of every package and the total. CI uploads the profile to Codecov after the coverage gate (an upload that fails is not a red build).
- [docs/journal/](docs/journal/README.md): the decisions behind capsa and the cases that taught something, with an index of every number taken.

**Skills as folders**

- A skill is a folder: the `SKILL.md` as the Skill concept and the other files of the folder as skill files of that concept (migration `000004_skill_files`: path, media type, size, SHA-256 and the content, `UNIQUE (concept_id, path)`, gone with the skill). Text only in this release — UTF-8, 64 KiB a file, 64 files a skill; a binary file is refused by path and nothing of the write is stored. A symbolic link is never followed. Format: the Agent Skills specification, read on 2026-12-03.
- A skill file's content is a content column and is sealed like every other: `memory:skill_file:<concept-id>:<path>:content` — a natural key, known before the insert. `capsa encrypt` and `capsa decrypt` rewrite the files, the startup check probes them, and the coverage canary writes a marker through the new path.
- Service: `PutSkillWithFiles` (every file checked before anything is written; a bad file refuses the whole write and the concept does not change), `ListSkillFiles`, `GetSkillFile`, `ImportSkills`, `ExportSkills`; the errors `ErrInvalidSkillFile` and `ErrDirNotEmpty`. The parser is public: `okf.ParseSkillDoc`, `okf.LoadSkillFolder`, `okf.ValidateSkillFile`, `okf.ValidateSkillFiles`, `okf.ValidateSkillFilePath`. See [docs/skills.md](docs/skills.md).
- Audit actions `skill.replace_files` (the count of files, in the write's own transaction) and `bundle.import_skills`.
- `capsa import --skills`/`-k`: a directory of Agent Skills — every subdirectory with a `SKILL.md` becomes a skill under `skills/<name>`, its files sealed with it; `--prune` removes the skills the directory no longer holds. `capsa export --skills`/`-k`: the skills back as folders, byte for byte, into an empty directory — a non-empty one is refused without `--yes`/`-y`.
- `testdata/skills/`: three fictional skills for the round trip, and `docs/journal/014`.

**Documentation**

- README rewritten to be scanned: badges, a table of ways to install, the MCP tools table (one tool per line), the CLI reference with `capsa lint`, the scopes, every setting, a real trimmed tool answer, an OKF file in fifteen lines, the security model in ten lines, and eight mermaid diagrams validated against the code: a search, an import and an export, the architecture with the sealing boundary, a write and a read, encryption at rest, the life of a task, a release.
- `docs/mcp.md`: the MCP contract — the revision in force and why, the shape of an answer, the catalog per scope and per group with its measured bytes, the byte budget, pagination, every tool's parameters and result, the admin routes, how a client learns about changes, and what is pending. Journal entry 003 records the protocol decision.
- [AGENTS.md](AGENTS.md) as the working manual: where the linter, the tasks, the skills and the MCP server live, recipes for a lint rule and for an MCP tool as the code has it, and the "Run parallel agents" recipe with the rules of [journal 013](docs/journal/013-2026-12-03-what-five-clean-branches-did-to-each-other.md).
- [Journal 012](docs/journal/012-2026-12-03-a-contract-before-its-code.md): what this documentation pass decided — a document states what is on `main` or what a contract fixes, a number without a report is removed, a command is run before it is kept — and the case of the two sentences of SECURITY.md.

### Changed

- The lint gate is wider: 44 linters and 21 revive rules, each clean on the whole tree when enabled. CI now runs the first gate of the definition of done too, `golangci-lint fmt` (gofmt and goimports).
- `capsa doctor` asks pgvector's version once; the repository checks the error of every query; the mass rewrite reads each table through one typed helper; a 1024-dimension vector is rendered in 2 allocations instead of 1039. No change in behaviour, output or SQL.
- The test suite covers 90.9 % of the statements (from 74.7 %): the CLI and the test database helper had no tests at all.
- `memory_put` parses the file before it resolves the bundle, so a file that is not a concept no longer leaves an empty bundle behind.
- The worker no longer returns early when no embeddings provider is configured.
- `capsa decrypt` describes its use — turning encryption off, or preparing a key change — and the answer of both rewrites carries `next`: after a decrypt, to stay without encryption, remove the key from the environment and restart, since a row written while a key is configured is sealed again.
- `docker-compose.yml` passes the embeddings model and the reranker settings through, and reaches the host by `host.docker.internal` on Linux too: an Ollama on the host is two lines in the `.env` next to the compose file.
- The README, the setup skill and SECURITY.md say that encryption is optional and off by default — a run without a content key stores plaintext and is a fully supported mode — with the recipe to turn it off in the order that works and the trap of the other order. The owner had read the texts as if encryption were mandatory.
- The MCP wire format: a POST carries `MCP-Protocol-Version`, `Mcp-Method` and `Mcp-Name`, the `_meta` triple of the revision, and `Accept: application/json, text/event-stream`; answers are `application/json` with `resultType: "complete"`. `scripts/smoke.sh` speaks it and checks `server/discover` and `tools/list`.
- `tools/list` answers in a fixed order and is cached for a minute instead of five (`ttlMs: 60000`, `cacheScope: "private"`): an edited `CAPSA_TOOLS` or an upgrade is seen within minutes.
- `.env.example` and the setup skill no longer claim a measured gain for the reranker: `docs/eval` holds no reranker measurement. The skill's Docker Compose path starts from a clone (the compose file builds from the checkout), its tool table is the contract's, and its install rows say when the packages, Scoop and Homebrew become available.
- [SECURITY.md](SECURITY.md) says what a bundle-restricted admin token sees, as the code has it: its bundles only; the routes of the whole installation answer 403; a foreign bundle reads as 404.
- [docs/design.md](docs/design.md) is the state of `main`: the data model with the leases and migration `000003`, the tools and the 29 admin routes, the phases done and in flight, the distribution chain; the README's diagrams have their source there.
- [docs/tasks-skills.md](docs/tasks-skills.md), [docs/lint.md](docs/lint.md) and [docs/releases.md](docs/releases.md) describe the tools, the routes and the release chain as they are built — `releases.md` also says what 0.1.0 shipped and what a pre-release skips (the Scoop manifest and the cask too).
- [CONTRIBUTING.md](CONTRIBUTING.md): the gates as CI runs them, the licences script, the three rules of [journal 013](docs/journal/013-2026-12-03-what-five-clean-branches-did-to-each-other.md) in the worktree section, and four rules specific to this repository.
- `server.json`, the packages, the Scoop manifest, the Homebrew cask, the image label and the GitHub description carry one pitch line.
- `capsa import` prints one JSON document. It printed two when it embedded — `{"embedded": N}` and then the stats — so a script had to take the last one; the count is a field of the stats now (`embedded`), and why nothing was embedded goes to stderr. `capsa index` keeps its one document.

### Fixed

- `capsa import --dir .` (and a bundle root whose own name starts with a dot) scanned nothing and reported an empty bundle; with `--prune` it removed every concept of the bundle. The bundle root is scanned however it was named.
- The gate help text of the admin console named `capsa token create -name admin -scopes admin`, which Cobra reads as `-n ame` and `-s copes`; it says `--name` and `--scopes` now.
- The admin console without JavaScript showed a "Loading" spinner under the notice that JavaScript is needed, and the notice sat at the foot of an empty page: the view is hidden until the script renders a section, and the notice comes first.
- The catalogue switch of the admin console was labelled "Include deprecated" while it was also the only way to see a task in progress, done or failed; it says what it lists.
- `memory_search`'s description, the README and design.md said search works in two languages only — an agent reading it could decide not to search in another language. The vector search works in any language the embedding model covers.
- SECURITY.md said of the stored vectors that they "cannot be read back into text". They can, in part: embedding inversion reconstructs a chunk's text from its vector, and a similarity test against the vectors always answers. The README's security model says the same, and "a dump shows ciphertext, not knowledge" became "ciphertext, not text".
- `capsa export` regenerated `index.md` with paths where the source had titles: the concepts came back 1:1, the index did not. Every link is titled again, as the bundle had it. The file is still regenerated, not stored: the links come in path order, so a hand-ordered index is not byte for byte.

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
