# AGENTS.md — working on capsa

You are a coding agent in the capsa repository. Read this file top to bottom
before the first edit; it is the short list. The long explanations are in
[README.md](README.md) (the product and every setting), [docs/design.md](docs/design.md)
(why it is built this way, what was measured and rejected) and [SECURITY.md](SECURITY.md)
(the threat model). Human-facing contribution rules: [CONTRIBUTING.md](CONTRIBUTING.md).

## 0. Before you start

- **Any Go work** (coding, review, debug, setup): load the `samber/cc-skills-golang@golang-how-to`
  skill first; it routes to the other Go skills the task needs.
- **Installing capsa for a user** (not changing code): use the setup skill
  [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md). Do not improvise an
  install; the skill has the three supported paths and the troubleshooting table.
- **MCP work** (a tool, the transport, the server): load the `mcp-builder`
  skill, and read the protocol revision in force at
  https://modelcontextprotocol.io/specification/ before designing — not the
  text you remember. The revision the server speaks is in §8; its contract —
  the shape of an answer, the catalog per scope and per group, the byte
  budget, every tool, what is pending — is [docs/mcp.md](docs/mcp.md).
- **UI and landing-page work** (`internal/adminui/`, `site/`): load the
  `frontend-design-deslop` skill.
- **Store work on HelixDB** (`internal/helixdb`, `internal/store` on the
  graph): read [docs/helixdb.md](docs/helixdb.md) first — what was read and
  measured on the image, with dates. A page is a native read with one bound,
  never a Cypher `ORDER BY … LIMIT` with a projection; a write is one native
  request whose audit row is its last entry ([journals 028, 029](docs/journal/README.md)).
- **Anything that changes outside the repo** — an SDK's current version, a
  spec revision, a provider's API, a GitHub action's major — is looked up
  (web search, the official page) and the lookup date is written next to the
  claim. It is never recalled from memory; a year-old number is a wrong number.
- Six facts about the model that code and docs must agree on:
  - `memory_remember` is an **append-only episode log**. `memory_search` does not
    search it. It is a queue: `memory_inbox` lists what waits, next to the
    concepts each group of notes is nearest to (suggestions, not decisions); an
    agent consolidates it with `memory_put` or `memory_edit` carrying
    `derived_from`, and `memory_consolidate` marks the notes handled.
    **capsa calls no model** — not in retrieval, not in consolidation; the
    agent decides, and capsa records. `memory_put` is the tool for knowledge
    that must be found later, and its description says so.
  - Retrieval is **vector search + re-scoring, with a word search as the
    fallback**. The cross-encoder reranker (`internal/rerank`) is an opt-in
    second stage behind `CAPSA_RERANK_BASE_URL`, and it judges the best chunk
    of each of the first twenty concepts — never the first twenty chunks
    ([journal 024](docs/journal/024-2026-12-04-the-reranker-judges-documents.md)).
    **No LLM call is in the retrieval path.** The word search is **BM25 through
    pg_search (ParadeDB), a required extension beside pgvector**: the ParadeDB index
    `memory_chunks_search` over `(id, concept_id, heading, text)` is built at
    every start (`database.ensureSearchIndex`), and `store.SearchFTS` matches
    the query's text with `k.text ||| $1` — any term, tokenised by the index's
    default tokeniser (`unicode_words`: word boundaries by UAX #29,
    lowercased, no language named) — and ranks with `pdb.score(k.id)` over the
    one `filterSQL` both modes share. It names no language and it is a
    fallback: measured through the product on the benchmark corpus (75
    questions over 5,758 chunks, 2026-12-04) at 56 % R@5, where the vectors
    find 87 % (`docs/eval/fts_bm25.md`, `docs/eval/agentops_okf.md`).
  - Two concept types carry a meaning in the domain layer: `type: Task` (a
    lifecycle in the OKF `status` field, dependencies in `x-capsa-depends-on`,
    a lease on every claim) and `type: Skill` (the instruction text an agent
    follows, written only under the `skills` scope; a folder, `SKILL.md` and its
    files, written in one transaction). A task's status is outside
    `draft | stable | deprecated`, so a task is not current knowledge:
    `memory_search` and the default `memory_list` never show it, `task_list`
    does. And a claimed task is its holder's to write: no write path changes it
    but the holder's (`docs/tasks-skills.md` §3).
  - **The change feed is the audit log** (`memory_changes` reads it): a write
    without its audit row is a change no agent can see. So **a write commits
    with its audit row or not at all** — the row is the write's last statement,
    written in the write's transaction under the audit lock
    (`pg_advisory_xact_lock(hashtext('capsa:audit'))`), so ids follow commits
    and the feed cannot skip a change. The one best-effort row is a lint run's
    summary (each fixed concept is a `concept.put` of its own). A new write
    path records its row the same way: last, in the transaction, under the lock.
  - **A chunk records the model that made its vector**
    (`memory_chunks.embedding_model`, migration `000005`). A vector another
    *known* model made is never ranked — it is pending until the worker or
    `capsa index` makes it again. One made before the model was recorded keeps
    being ranked (in the common case it is the configured model's) and is
    pending too; `capsa doctor` warns while any remain. A model switch is
    `CAPSA_EMBEDDINGS_MODEL` changed and `capsa index` run, and nothing else.
  - **No write seals anything** (journal 020). capsa stores plaintext and no
    setting takes a key: `CAPSA_CONTENT_KEY` and `CAPSA_CONTENT_KEY_FILE` stop
    every command but `capsa decrypt`, which opens a database 0.1.0 sealed — the
    one thing left of encryption — and refuses without the key that sealed it. A
    value 0.1.0 sealed makes the server refuse to start; a new content column is
    known to the count and to that command's walk (`TestDecryptForgetsNoColumn`).

## 1. What capsa is (30 seconds)

A memory and knowledge base for AI agents. OKF v0.3 markdown bundles
(typed concepts with YAML frontmatter and links) live in PostgreSQL + pgvector
and pg_search (ParadeDB — the word search), two required extensions;
agents reach them over MCP — Streamable HTTP at `/mcp` and stdio (`capsa mcp`),
protocol revision 2026-07-28 — with bearer tokens that carry scopes (`read`,
`write`, `skills`, `admin`) and an optional bundle restriction. What a token
sees is the configured tool groups (`CAPSA_TOOLS`) intersected with its
scopes; no answer is larger than a byte budget. It stores plaintext — there is no
encryption setting (journal 020); the binary carries its schema and migrates at
start. Nothing is hosted but the database. `capsa
lint` checks a bundle directory, or a stored bundle, against the OKF rules
before an import stores it.

Request flow: agent → `internal/bearer` (token → scope) → `internal/mcp` or
`internal/api` (handlers, no logic) → `internal/service` (domain logic, no SQL)
→ `internal/store` (the only place that reads or writes a content column, and the one that opens a value 0.1.0 sealed; all SQL) → PostgreSQL.

## 2. Commands

Run from the repo root. Database tests need a PostgreSQL 15+ with pgvector 0.7+ and pg_search 0.27+
(ParadeDB); **without `DB_PORT` they skip silently — a skip is not a pass.**

```bash
# test database (once): PostgreSQL with pg_search and pgvector
docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=postgres paradedb/paradedb:0.27.1-pg17

export DB="DB_PORT=5432 DB_USER=postgres DB_PASSWORD=postgres"
go build ./... && go vet ./...
env $DB go test -race ./...                 # the whole suite (CI runs it with -shuffle=on -count=1)
env $DB go test -race ./internal/store/ -run TestDecryptForgetsNoColumn -v   # one test
make cover DB_PORT=5432                     # the suite with a profile, the coverage per package and the total
golangci-lint run ./...                      # the CI gate (.golangci.yml; run from the repo root)
golangci-lint fmt ./...                      # gofmt + goimports
make smoke                                   # end-to-end: build, doctor, serve, import, MCP search, export, decrypt
go run ./cmd/capsa lint --dir testdata/smoke # the linter over a directory; no database, exit 0
go run ./cmd/capsa lint --rules              # the registry: 46 ids with their severity
CAPSA_TOKEN=mem_… go run ./cmd/capsa mcp      # the same tools over stdio, as that token (only the protocol on stdout)
scripts/thirdparty.sh                        # every module the binary bundles, with its licence; non-zero on one it does not know
```

`scripts/smoke.sh` takes `CAPSA_BIN` (the binary) and optionally `SMOKE_DB_URL`
(a PostgreSQL to create a scratch database on; otherwise it starts a container).

Try the server by hand:

```bash
CAPSA_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/capsa?sslmode=disable go run ./cmd/capsa doctor --fix
CAPSA_DATABASE_URL=... CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3 CAPSA_EMBEDDINGS_QUERY_INSTRUCTION= go run ./cmd/capsa serve
go run ./cmd/capsa import --dir testdata/smoke --slug smoke     # the tiny OKF bundle of the smoke test
```

Every setting is a `CAPSA_*` variable; `.env.example` documents them all.

## 3. Where things live

| Path | What | Rules |
|---|---|---|
| `cmd/capsa/` | The Cobra CLI, one file per command: `main.go` (exit codes), `root.go` (config, lazy service), `serve.go` (`serve`, `ready`), `doctor.go`, `token.go` (`token create`, `revoke`; `--client` prints a client's entry, over `--transport http\|stdio` — every shape looked up on 2026-12-03), `bundle.go` (`import`, `export` with `--skills`/`-k` and `--yes` on export, `index`, `stats`), `rewrite.go` (`decrypt`: the way out of a 0.1.0 database and the last reader of the key), `mcp.go` (`mcp`, the server over stdio as the token in `CAPSA_TOKEN`, reading the service's configuration like every command — an entry may name an env file through `ENV_FILE`). | Flags take two dashes plus a one-letter shorthand (`StringVarP`/`BoolVarP`). No `os.Exit` inside a command — return errors. Output is indented JSON on stdout (`printJSON`); diagnostics go to stderr. Commands never touch the database: `c.service()`. |
| `cmd/capsa/lint.go` | `capsa lint`: `--dir PATH` or `--slug SLUG`, `--format text\|json\|sarif` (SARIF 2.1.0 for code scanning), `--rules`, `--strict`, `--fix` with `--yes`. | Usage errors through `usagef` before any configuration is read. A directory needs no configuration; a stored bundle goes through `c.service()` and writes as `cli:lint`. `--fix` without `--yes` is a dry run that exits 1 when something would change (the `capsa decrypt` rule). The fixes are line edits by `okf.ApplyFixes`; nothing is re-marshalled. |
| `cmd/capsa/config.go` | `capsa config`: `show` (every setting in effect, secrets masked, no database), `export --out FILE [--redact] [--format env\|json] [--force]` (the shared settings as one `0600` env file for another machine), `check` (there: the database reached, the content checked — a value 0.1.0 sealed fails it). The shared keys live once in `configSettings`; a test binds them to `.env.example` and to a round trip through `LoadConfig`. | Usage errors through `usagef` before any configuration is read. Secrets never reach stdout: without `--redact`, `--out` is required. The content key is no setting and is never printed: `capsa decrypt` reads it alone, and every other command refuses while it is set (`cli.load`). |
| `internal/api/` | Admin REST handlers under `/api/admin`. | Routes only; logic in `service`. |
| `internal/bearer/` | The one auth gate: `Wrap(svc, scope, next)`. | MCP and admin API both go through it. Never authenticate elsewhere. |
| `internal/database/` | The pool (`OpenWithVector`: the vector settings on every pooled connection — `hnsw.ef_search` from `CAPSA_VECTOR_EF_SEARCH`, `hnsw.iterative_scan = strict_order` on pgvector 0.8 or newer — and `searchPlanMode`, custom plans for every statement), embedded migrations (`MigrateUp`: the polled session lock `lockMigrations`, the ledger `schema_migrations`, the two extensions created when the role may, then the two indexes), `ensureVectorIndex` (the HNSW index `memory_chunks_embedding_hnsw`, built `CONCURRENTLY` at start once the table holds `VectorIndexMinRows` — 100,000 — chunks) and `ensureSearchIndex` (the ParadeDB index `memory_chunks_search`, built `CONCURRENTLY` at **every** start when no valid one is there; neither in the ledger, both idempotent), `Doctor` and `search.go` (the pg_search check: on the server, 0.27+, preloaded, created in this database — with the fixes by platform; `RequireSearchExtension` is the same check for `Config.NewRepo`). | The settings are per connection, never per database: capsa does not own the cluster's defaults. A search must never fail for want of the word search index — its operator is an error without it, never a scan — so it is built at the door every process passes, whatever the table holds; the HNSW index only on a primary and past the threshold. |
| `internal/embed/` | `Provider` interface (`Embed`, `Dim`, `Name`), the OpenAI-compatible client (batches of 64 texts, `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` a request — 30 s by default, a batch that runs out of it split in halves down to one text — three attempts on what can change), `cache.go` (`NewCached`: the query vectors, 4 096 entries, keyed by the model's name — it holds vectors, never answers), `failover.go` (the same-model mirror, asked once when the first fails in a way that can change), `NewFake(dim)` for tests. | The fallback is sent the first endpoint's model name, dimensions and prefixes, under its own key: a mirror of another model shows as vectors of the wrong identity, which the per-chunk record refuses and makes again. |
| `internal/httpx/` | JSON/error writers (`{"detail": ...}`), `StatusError`, query parsers. | |
| `internal/mcp/` | The MCP server: `schemas.go` (every input schema, JSON: `additionalProperties: false`, every property described), one file per tool family — `tools.go` (memory, with `memory_edit`, `memory_changes` and the `fields` projection), `consolidation.go` and `consolidation_handlers.go` (the queue: `memory_inbox`, `memory_consolidate`), `tasks.go`, `skills.go`, `lint.go` — each with its tool, its typed input and output structs and its handler; `budget.go` (the byte budget: a window, a marker, a cut page); `cursor.go` (opaque, carrying its listing's filters); `server.go` (one SDK server per scope set, the five groups, the scope check, the house order of `tools/list`). | An output struct is the tool's output schema — the SDK derives it. [docs/mcp.md](docs/mcp.md) is the contract; §4 is the recipe. |
| `internal/rerank/` | The optional cross-encoder stage: `generic` / `voyage` / `cohere` request shapes, `APIForHost`. | Off unless `CAPSA_RERANK_BASE_URL` is set; a failure falls back to the search order. |
| `internal/service/` | Domain logic: import/export, put/deprecate, `Search` (vector → reranker → `lexRerank` → `diversify`; the word search as the fallback: BM25's order and `diversify`, no key-term boost), tokens, indexing, logs. `mayPutType` is the scopes rule of the Skill type — judged on the concept a write replaces as well as on the new file. | No SQL here. The reranker is given the best chunk of each of the first `RerankCandidates` concepts (`onePerConcept`), never the first chunks: the answer is of files ([journal 024](docs/journal/024-2026-12-04-the-reranker-judges-documents.md)). |
| `internal/service/edit.go` | The expected version of a write (`ExpectVersion`, `MustNotExist`, `ErrVersionConflict`, `StoredVersion`), the section edits (`EditConcept` with `Edit{Section, Content, Append, Delete, Rename}`), `derived_from` (`DerivedFrom`, `ErrHumanReviewed`). | `expected_version` means one thing everywhere: absent is no check, `0` creates only, `n` must match. A retried write of unchanged content is a no-op success, never a conflict. A section edit refuses every Task (`ErrTaskBody`); a write that cites episodes refuses a `human-reviewed` concept. |
| `internal/service/changes.go` | The change feed: `Changes(ctx, tok, since *int64, bundle, limit)` over the audit log — `Change{cursor, at, kind, actor, bundle, path, version}`, `ChangePage{changes, next, has_more}`. | Identifiers and versions only. An absent `since` is a baseline at the head; `0` is the beginning. The token's bundle restriction holds as on every read. |
| `internal/service/consolidate.go` | The queue: `Inbox` (the waiting episodes after a cursor, grouped by the likeness of their backlog vectors, each group with its candidates; `mode: time` without a provider), `InboxEpisode`, `Consolidate` (the mark: `applied \| noop \| review`, idempotent, all-or-nothing), `EmbedEpisodes` (the worker's pass). | capsa proposes, the agent decides: no tool here writes a concept and no model is called. The audit row `episode.consolidate` carries identifiers only. |
| `internal/service/tasks.go` | The task transitions around the lease: `TaskCreate`, `ClaimTask`, `ClaimNextTask`, `RenewTask`, `CompleteTask`, `FailTask`, `ReleaseTask`, `ListTasks`, and the janitor `ReleaseExpiredTasks`. | Every transition is a version through `PutConcept`. Only the lease's token renews, completes, fails or releases. The audit detail carries identifiers, never a title, a reason or a body. |
| `internal/service/skills.go` | `ListSkills`, `GetSkill`, `PutSkill` (`expected_version`, `ErrVersionConflict`), `DeprecateSkill`. | A skill is stored under `skills/<name>`; an update keeps the keys `PutSkill` does not know. |
| `internal/service/lint.go` | `LintBundle`, `LintBundleAs`, `FixBundle`, `FixBundleAs` (audit `bundle.lint_fix`), `LintContent`: the service's wrap of the `okf` linter over stored concepts. | Reads through `ListConceptContents`, writes through `PutConcept`, so the one door for content holds. A bundle the token may not read answers `ErrNoBundle`, like an unknown one. |
| `internal/store/` | The pgx repository: all SQL (`store.go`, `search.go`, `log.go`, `tokens.go`, `tasks.go`, `episodes.go`, `skill_files.go`) and the legacy read side (`crypt.go`, `crypt_check.go`, `crypt_rewrite.go`: a value 0.1.0 sealed is opened, counted, and — by `capsa decrypt` — rewritten to plaintext). `UpsertConceptIf` is the one write under `WriteOptions` (the expected version, the lease rule, the audit row — `AuditRow` — and `InTx` for a write that spans statements). | **The only package that reads a content column, and the only one that opens a sealed value.** No write seals: every value is stored as written. SQL is explicit and parameterized, output columns aliased `AS name`. A writer to a bundle takes the bundle's row lock before it locks a concept and holds it to the commit (`LockBundle`), so the whole-bundle edge rebuild never reads under another write. |
| `internal/store/search.go` | The two searches over one `filterSQL`: `SearchVector` (the distance alone, ties ordered in Go) and `SearchFTS` — the word search, `k.text ||| $7` and `ORDER BY pdb.score(k.id) DESC, c.path, c.id, k.ord`: the query's text is a parameter and the index's tokeniser splits it, so no syntax of ours reaches a query parser. | A chunk is indexed from its write: there is no vector to build and no backfill. A word is matched whole — an underscore keeps an identifier one token, text without spaces is one token a character, no prefix, no stemming. |
| `internal/store/episodes.go` | `memory_episodes`' queue: the waiting episodes, their backlog vectors and the models that made them, the sources (`memory_episode_sources`). | The backlog vector is temporary — nulled at the mark — and no column of it is a content column. |
| `internal/store/skill_files.go` | `memory_skill_files`: `skillFilesInTx` (the files written inside the concept's own transaction — `PutSkillWithFiles` wraps the concept and its files in one `InTx`), `ListSkillFiles`, `GetSkillFile`. | A file's content is a content column: never logged; every file is checked before anything is written. |
| `internal/store/tasks.go` | `memory_task_leases`: the atomic claim (`ClaimTask`, one `INSERT … ON CONFLICT DO UPDATE … WHERE lease_until <= now()`), the queue (`ClaimNextReadyTask`, `FOR UPDATE SKIP LOCKED`), `RenewTaskLease`, `ReleaseTaskLease`, the janitor's `ExpireTaskLeases`; `ListHeldTasks` (the tasks a live lease sits on, with their stored file: what an import's graph takes for them); `ListConceptsByType` for the task and skill listings. | The lease row holds no content column. The database clock decides when a lease has run out. |
| `internal/adminui/` | The admin console at `/admin/` (embedded static files; the design notes are `internal/adminui/DESIGN.md`). | No inline scripts or styles (CSP); render API strings with `textContent`. |
| `internal/testdb/` | Scratch databases for tests: `New(t)` (migrated pool), `DSN(t)` (fresh, empty). | |
| `config.go` | Every `CAPSA_*` setting: `Config`, `LoadConfig`, `Validate`, provider constructors, and `Config.NewRepo(ctx, db)` — the door every process passes (`serve`, `mcp`, `import`, `index`…): the check that pg_search is created in *this* database, new enough (`database.RequireSearchExtension`). | `queryInstructionOf` gives an unset `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` what the named model needs. The word search sets nothing: the tokeniser and the ranking are the index's. `Config.NewService` builds the service for the server and for `capsa mcp` alike. |
| `server.go` | `Server`: routes (`/healthz`, `/readyz`, `/mcp`, `/api/admin`, `/admin/`), the startup content check (a value 0.1.0 sealed refuses the start), the worker (the lease janitor always; the pending chunks and the waiting episodes when there is an embeddings provider). | |
| `okf/` | **Public** package: the OKF v0.3 consumer (bundle scan, concept parsing, links, trust tier, the heading chunker), the Task and Skill vocabulary (`tasks.go`), and the linter (`lint.go`, `lint_file.go`, `fix.go`). | Importable by other projects; may import nothing from `internal/`. An exported name is a commitment. |
| `migrations/` | Embedded SQL (`//go:embed *.sql`), `000001`–`000008` today: `000004` a skill's files, `000005` the model per chunk, `000006` the full-text vectors without a language, `000007` the episodes, `000008` the word search (the `tsvector` columns and their GIN index dropped; the ParadeDB index is not in the ledger). | New pairs only; never edit a shipped migration. `CREATE INDEX CONCURRENTLY` cannot be one. |
| `skills/capsa-setup/` | The setup skill for agents. | Keep it in step with the CLI and the settings; every command in it must run. |
| `testdata/smoke/` | Three fictional OKF concepts for the smoke test. | |
| `docs/` | `design.md`, `lint.md` (the linter and its rule table), `tasks-skills.md` (the Task and Skill model, the scopes rule, what is wired), `skills.md` (a skill as a folder and its files), `releases.md` (the distribution chain), `eval/` (benchmark reports), `licenses/` (the licence texts that travel with the tree), `journal/` (the decisions and the cases behind them: `journal/README.md`). | An entry in `journal/` for every decision worth re-reading (rule 11); numbers are never renumbered. A number in a document is measured, and the report or the run is named. |
| `site/` | The landing page, published to svetlovtech.github.io/capsa by `.github/workflows/pages.yml`. | No inline scripts or styles. The fonts under `site/fonts/` are SIL OFL 1.1; their licence is in `docs/licenses/`. |
| `.goreleaser.yml`, `.github/workflows/release.yml`, `server.json` | The release chain: archives, Linux packages, the Scoop manifest and the Homebrew cask (committed back by GoReleaser), the GHCR image, the MCP Registry entry. `docs/releases.md` is the narrative. | One product name, one pitch line, the same asset names everywhere (the README's install table, the skill, the release notes). |

Dependency direction: `cmd/capsa` → `internal/{api,mcp,adminui}` → `internal/service`
→ `internal/store`. `okf/` is imported by `service` and imports nothing internal.

## 4. Recipes — the changes you will actually be asked for

**Add an MCP tool.** 1) `internal/mcp/schemas.go`: a schema constant — the tool's input as JSON Schema, `additionalProperties: false`, every property described, every bound written (`minimum`, `maximum`, `pattern`). 2) In the tool family's file (`tools.go`, `tasks.go`, `skills.go`, `lint.go`): the `*gomcp.Tool` (its description is within 50 words, says what the tool does *not* do, and carries an example only where two arguments must go together — `TestCatalogRatchet` holds the cap and a ceiling per group set; `readOnly` only on reads — `okf_lint` is not one, since `fix: apply` writes), a typed input struct that mirrors the schema and an output struct (the SDK derives the `outputSchema` from it), and a handler `func (s *Server) x(ctx, *gomcp.CallToolRequest, in) (*gomcp.CallToolResult, out, error)`: first `tok, res := s.require(ctx, scope)` and `return res, out, nil` when it refuses; then the service; then `fail("tool", err)` for an error, `invalid("tool", …)` for arguments the schema could not refuse, `nil, out, nil` for the answer. 3) `server.go` `registerTools`: one `add(scopeBit, scope, group, tool.Name, func() { addTool(&order, sdk, tool, s.x) })` in the house order. 4) Tests in `server_test.go` (`newFixture`, `endpoint(t, token)`, `e.must(name, args)` for an answer, `e.fails(name, args)` for an `isError`), including a token without the scope and the listing (`mustNames`). 5) [docs/mcp.md](docs/mcp.md) §6, the README's "MCP tools" row, the row in `skills/capsa-setup/SKILL.md`, the CHANGELOG. A tool that outgrows the byte budget is fitted, never returned whole (`budget.go`); a page takes its cursor from `cursor.go`.

**Add a lint rule.** 1) The registry in `okf/lint.go` (`var registry`): one
`Rule{ID, Name, Severity, Section, Description}` in id order. An id is stable and
never reused: `OKF-E/W/I-nnn` cites the spec, `CAPSA-E/W-nnn` the Task and Skill
model. **An error is non-conformance only (§11.1), or a file that cannot be read
as OKF** — a SHOULD of the spec is a warning, something worth knowing is an info;
a conformant bundle lints to zero errors however ugly it is. 2) The check is a
method of `linter` that calls `l.emit(id, path, line, message, fix)`; `fix` stays
empty unless `okf.ApplyFixes` can make the edit, and a fix is a line edit that is
checked by re-parsing (`okf/fix.go`). 3) Wire it in `LintBundle`, and in
`LintContent` when it needs no neighbours. 4) Tests in `okf/lint_test.go`: a file
that trips the rule and one that does not; `require.Len(t, rules, N)` counts the
registry, so it moves with it. 5) The rule's row in `docs/lint.md`, the counts
under its table, the CHANGELOG.

**Add a setting.** `config.go` (field, `LoadConfig`, `Validate`) and its row in
`configSettings` of `cmd/capsa/config.go` — `capsa config show | export | check` read that
one table — with its scope (`shared`, `local` or `byFile`: what an export carries to
another machine); `.env.example` with a comment — `TestEnvExampleListsOnlyWhatTheServerReads`
fails if a key there is not read, or a read key is missing — `config_test.go`, README
"Configuration", the table in `skills/capsa-setup/SKILL.md`.

**Add a write path** (a service method that stores a concept, an episode, a token, a
bundle). It goes through `UpsertConceptIf` under `WriteOptions` — the expected version,
the lease rule (`ExceptLeaseOf` with the calling token's id whenever the file is a Task),
the scope check before anything is written — and it **records its audit row as its last
statement, in the same transaction** (`WriteOptions.Audit` / `AuditRow`, or `InTx` for a
write that spans statements; `LockBundle` first when it touches a bundle's concepts).
Under the audit lock the ids follow commits, so the feed never skips the change; a row
that cannot be written takes the write back with it. A writer that is a token passes
it; a writer with no token of its own — the CLI's `systemToken`, an import — holds no
lease, so **any live lease** on the task refuses its write (`writeConcept` sets that
rule for it; an import passes it on every file, counts what it leaves as `claimed_left`
and exits 0). A token's rule counts lease rows instead (`leaseGuard`). The one
exception is the janitor, and it is no door: `ExpireTaskLeases` removes the lease
that ran out before the write, which then runs under the same rule
([journal 021](docs/journal/021-2026-12-04-the-lease-invariants-doors.md)).

**Add an admin API route.** The logic as a `service` method first; then
`internal/api/admin.go` `Register` → `route(method, path, handler)` (wrapped with the
admin scope automatically). Respect the token's bundle restriction, which the code
draws in three places: a **read** of a bundle goes through the service (`visible`:
a foreign bundle answers 404 like an unknown one); a **write** into a bundle starts
with `existingBundle(r, slug)` (404 for an unknown bundle — the admin API never
creates one — 403 for one outside a restricted token's list); a route about the
**whole installation** (status, stats, the logs, tokens, bundle creation) starts
with `if !wholeInstallation(w, r) { return }`, which answers 403 to a restricted
token. A route with its own answer has a view type next to its handler, with a
comment (`statusView`), rendered by `respond`; `respond` maps `ErrNoBundle` and
`ErrNotFound` to 404, `ErrForbidden` to 403, the invalid ones to 400, `ErrExists`
to 409, and a 413 or 422 through `httpx.StatusCodeOf` — a service error it does not
know answers 500, so add it there when you add the method. Test in `admin_test.go`
(`adminAPI`, `call`), the restricted token included
(`TestAdminTokenBundleRestriction`); README "Admin page and admin API";
`internal/adminui/static/app.js` if the page should show it.

**Change the schema.** Add `migrations/NNNNNN_name.up.sql` and `.down.sql` (the next
number after the last pair). Both directions must work: `TestMigrationsRoundTrip`
in `internal/store/store_test.go` goes up, down, up.

**Add a column that holds content.** It is stored in plaintext, like every
value. Add it to `contentColumns` (`internal/store/crypt_check.go` — the count
every check reads) and to the walk of `rewriteContent` (`crypt_rewrite.go`),
the one `capsa decrypt` makes over a database 0.1.0 sealed; extend
`TestDecryptForgetsNoColumn` (`crypt_rewrite_test.go`) with its write path and
with the fixture (`sealAs010`): the test reads the columns from the database's
catalogue and fails by name on the list that forgot one.

**Change search.** The filter lives once: `store.Filter` and `filterSQL` in
`internal/store/search.go`; both modes share it. `TestTokenBundleRestrictionHoldsInEverySearchMode`
and the default exclusion of non-current concepts are not negotiable. The word search
names no language: its tokeniser and its ranking are pg_search's (the ParadeDB index
`memory_chunks_search`, built at every start — a change to the index's columns is
`ensureSearchIndex` and a restart, never a migration), and a language's rule never enters
the code. A statement with `pdb.score` runs on a custom plan only (`searchPlanMode`): under
a generic plan pg_search 0.27.1 fails. The vector search orders by the distance alone (the
one form the HNSW index answers) and ranks a chunk only when the configured model made its
vector. Measure before
you claim: `docs/eval/` is the benchmark and the protocol — through the product
(`memory_search`), as `fts_bm25.md` is, not through a spike's own loader — and on one
corpus: `docs/eval/agentops_okf.md` says which report measured which, and no table mixes them.

**Add a CLI command.** One file in `cmd/capsa/`, `newXCmd(c *cli)`, registered in
`newRootCmd` (`root.go`). Usage errors through `usagef` (exit 2); the database
through `c.service()` (opened once, migrated). Tests in the `*_test.go` of the
command's file: `runArgs(t, args...)` runs it the way `main` does and returns
the exit code and the output. README "CLI reference" and the skill.

**Add a dependency.** It runs in the binaries, so its licence travels with them:
`scripts/thirdparty.sh` lists every module the binary bundles with the licence
read from its root, and exits non-zero on a licence it does not recognise or a
`NOTICE` file that is not reproduced byte for byte under
`docs/licenses/notices/<module>/` (`docs/licenses/README.md` has the inventory
and the method). A licence the script has never seen gets a signature in the
script; a `NOTICE` file fails CI until the copy exists — the release ships
`docs/licenses/notices/**` and a generated `THIRD-PARTY.md`.

**Run parallel agents.** One worktree and one branch per agent, cut from the
same commit of `main` (`git worktree add ../capsa-x -b feat/x main`). The
brief of each names every file it owns and every file it must not touch; a
file two agents must change (CHANGELOG.md, `cmd/capsa/root.go`, `config.go`,
`internal/service/service.go`) gets one owner, or "surgical" edits confined
to the lines the others will not touch. Each agent commits in small
Conventional Commits on its own branch and never pushes. The orchestrator
merges the branches with `git merge` one at a time, resolves the conflicts in
the shared files (the `[Unreleased]` list of the CHANGELOG, the `root.AddCommand`
list, the service's methods), and **after a merge, builds and vets before
anything else**: git reports no conflict for a function of one name that two
branches added to two files of one package, and that is a compile error
(2026-12-02: `listOf`, `taskStatuses`, `ctxBG` — journal 013). Then fmt, lint,
the suite with the database, smoke. **A merge is done when build, vet, lint and
the suite are green on the merged tree — not when its last conflict is
resolved.** A merge that breaks a gate is fixed before the next one; a commit
that does not belong is dropped, not repaired. **A worktree is removed only
when its agent's run has ended** — its final report is in, or the session list
says it is idle. A clean tree proves nothing about a running agent: it may be
minutes away from its first write.

## 5. Rules

1. **Never log content, query text or secrets.** Log identifiers (slug, path, token
   name) and counts. A token plaintext, the content key of a 0.1.0 database, concept bodies,
   chunk texts and search queries never reach a log line, an error or an HTTP body.
2. **Content columns are read and written only in `internal/store`.** A value 0.1.0
   sealed is opened there alone; read elsewhere, `enc1:…` passes for text with no error.
3. **Every search mode applies the token's bundle restriction** through
   `store.Filter.BundleIDs`, never in a branch that resolves a bundle name. On reads
   a foreign bundle answers 404 like an unknown one (`visible`); writes stay 403.
4. **Destructive mass operations need `--yes`** (or default to `--dry-run`):
   `capsa decrypt` is the model — without `--yes` it prints
   what it would change and exits 1. `capsa import --prune` stays opt-in; `capsa
   lint --fix` is a dry run without `--yes`.
5. **No write seals anything, and the form 0.1.0 wrote is fixed.**
   `enc1:<key-id>:<base64(nonce||ciphertext)>`, AAD `memory:<table>:<row…>:<column>`,
   is read by the AAD factories only and rewritten by nothing but `capsa decrypt`.
   No setting takes a key: `CAPSA_CONTENT_KEY` and `CAPSA_CONTENT_KEY_FILE` stop
   every command but that one (`cli.load`).
6. **The word search index is there before any search.** A chunk is in it from
   its write, and every process finds the index built at its start (`MigrateUp`);
   anything that needs a chunk's words reads through the store.
7. **No LLM in retrieval; hybrid ranking is never the default.** A failing reranker
   falls back to the search order, never to an error.
8. **Tests**: `-race`, testify, table-driven, no network, no timing, no randomness.
   Database tests use `testdb.New(t)`; embeddings use `embed.NewFake`. A flaky test is
   rewritten or removed, never skipped. A test that tampers with a sealed value
   decodes it and flips a bit: editing a character of its encoding can be a no-op
   (journal 013).
9. **Keep the docs in step** with every flag, variable, tool or route: README,
   `.env.example`, `skills/capsa-setup/SKILL.md`. Add a line under `[Unreleased]` in
   `CHANGELOG.md`.
10. **Commits**: Conventional Commits (`feat:`, `fix:`, `docs:`, `test:`); PRs need
    the CI workflow green.
11. **A journal entry in `docs/journal/` for every decision worth re-reading**:
    a direction taken or rejected, a rule added after an incident, a bug whose
    root cause the fix does not show. Format and numbering: `docs/journal/README.md`.
    A refactor that changes nothing observable is a commit, not an entry.

## 6. Pitfalls

- `.env` in the working directory **wins over the environment** (`godotenv.Overload`);
  `ENV_FILE` names another file. A stale `.env` overrides your exported variables.
- `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` is read with `envInstruction`: an unset value is
  **what the named model needs** — Qwen's instruction for a model of the Qwen3-Embedding
  family, none for any other (`bge-m3` needs nothing set) — an explicitly empty value
  stays empty, and an explicit value is sent as written, its last space included.
  `.env.example` quotes the value on purpose: godotenv turns a `\n` into a newline only
  inside quotes.
- `CAPSA_CONTENT_KEY` and `CAPSA_CONTENT_KEY_FILE` are no settings: while either is
  set, every command but `capsa decrypt` refuses (exit 1) and names the way out.
  For that one command the file must be `chmod 600` and non-empty, it wins over
  the variable, and a repeated-byte or short key is refused.
- The server **refuses to start** on a sealed value — what a 0.1.0 database
  holds — with the count and `capsa decrypt --yes` in the message, and `capsa
  doctor` answers `ready: false` with the same. `capsa decrypt` proves the key
  against the first sealed value of every table before it touches a row; a run
  that fails counts zero, because its transaction goes back whole.
- **There is no encryption** (journals 018 and 020). Say wherever a text first
  mentions it that capsa stores plaintext, and never describe what 0.1.0 had as
  more than it was: the text sealed, the structure and the vectors in a dump
  plaintext, no search by words. The owner read the product as mandatory on
  2026-12-03 and removed it the same evening. A key removed before its database
  was decrypted leaves sealed rows: the key goes back for the one command,
  `capsa decrypt --yes`, and is removed after it.
- `capsa import` without an embeddings endpoint is not an error: chunks stay pending
  (`capsa stats`) until `CAPSA_EMBEDDINGS_BASE_URL` is set and `capsa index` runs. A
  local model on a CPU can be slower than the time an embeddings request gets
  (`CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`, 30 s by default): a batch that runs out of
  it is split in halves down to one text. A chunk the model cannot take even then
  does not end the pass — `IndexPass` tries the failed batch one chunk at a time
  (at most `indexProbe`, 8, before the provider is taken for down), stores the
  rest and leaves that chunk pending, counted as `failed` and named in the
  worker's log line; the pass walks the pending chunks behind a cursor, so the
  next pass tries it again and this one does not. Only a provider that stores
  nothing after eight texts alone ends the import with an error after the bundle
  is stored — the worker's passes end the same way. The split's record is
  [journal 022](docs/journal/022-2026-12-03-a-batch-splits-on-a-timeout.md).
- `capsa import` leaves a claimed task alone: a file that differs from a task a live
  lease sits on is not written, `--prune` does not delete it, and the count is
  `claimed_left` in the document, the paths on stderr, exit 0. An unchanged directory
  already differs from a claimed task — the claim rewrites the status.
- `capsa doctor` has a `warn` status that leaves `ready` true and names what to run:
  chunks with no recorded embedding model (the vectors made before migration `000005` —
  `capsa index`). A value 0.1.0 sealed is a failure, not a warning: `ready: false`,
  and the check names `capsa decrypt`.
- **pg_search is a required extension.** PostgreSQL 15+ with pgvector 0.7+ and
  pg_search 0.27+ (ParadeDB). A database without it is refused at the **first
  connection** with the doctor's own words (`Config.NewRepo`: `serve`, `import`,
  `index`, `mcp`) — and `MigrateUp` creates it before the migrations when the role
  may, so only a role that is not a superuser sees that. `capsa doctor` checks it
  fully: on the server, the version, `shared_preload_libraries` (a superuser's to
  read; a role that may not is not asked), created in this database. The ParadeDB
  image bootstraps both extensions into `template1`: every new database on it has
  them already, and a test that needs a database *without* them takes them out
  (`bare` in `internal/database`'s tests).
- **A prepared statement switches to a generic plan after five executions, and
  under a generic plan pg_search 0.27.1 fails** (`pdb.score must be evaluated by a
  ParadeDB scan`, SQLSTATE 0A000 — paradedb/paradedb #7533, whose fix is not in
  v0.27.1). capsa's pooled connections stay on custom plans (`searchPlanMode`);
  a pool made around `OpenWithVector` loses that, and its sixth word search fails.
- **A concurrent index build waits for every older snapshot**, and a session
  blocked inside `pg_advisory_lock` holds one: the migrations' lock is polled
  (`lockMigrations`), never waited for in a blocking call, or starters together
  fail or never end (journal 023).
- **A word is matched whole.** No prefix, no stemming; an underscore keeps an
  identifier one token (`backend_runet_ip` is found whole, not by `backend`);
  text without spaces is one token a character; a question in one language does
  not find an answer written in another. And the index's statistics are the
  installation's: another bundle carrying the same words weighs a bundle's hits
  down (the restriction still holds). Neither is a bug to fix in the code.
- pg_search keeps a background worker holding an advisory lock in every database
  with its index: a test that counts advisory locks counts capsa's by its key.
- `capsa export` — the plain export and `--skills` alike — refuses a non-empty directory
  (exit 1, nothing written); `--yes` writes into it. A script that expects an overwrite
  passes `--yes` on purpose.
- Exit codes: 0 success, 1 failure, 2 usage error. Bare `capsa` prints help; the
  server is `capsa serve`. `capsa ready` probes loopback only (`READINESS_ADDR`
  overrides).
- `capsa lint --fix` without `--yes` exits 1 when a file would change: a script
  reads that as "nothing was written", which is the point.
- `golangci-lint` must run from the repo root so the repo's `.golangci.yml` applies;
  its `new-from-rev: origin/main` needs a full clone.
- A `read`-scope token gets 401/403 from anything that writes; the admin API needs the
  `admin` scope, and a bundle-restricted admin token sees only its bundles — the
  routes of the whole installation answer 403 (SECURITY.md, "Tokens").
- `write` does not imply `skills` and neither does `admin`: a write of a `type: Skill`
  concept without the `skills` scope is refused in `service.PutConcept`, whatever
  path it takes (`memory_put`, `memory_deprecate`, the admin editor).
- A `verified` event that is added or changed takes `admin`, whatever path the write
  takes; a text that changes under a badge reads as unverified until a person confirms
  it again.
- pgvector is not a "trusted" extension: only a superuser can `CREATE EXTENSION
  vector` — `capsa doctor` says so and prints the exact fix per platform.
- `capsa mcp` needs `CAPSA_TOKEN`: exit 2 without it, exit 1 for a token that is
  not active. It carries the service's configuration (the reranker, the lease, the
  tool groups) because `Config.NewService` builds it, and it reads that configuration
  like every command: an entry names an env file through `ENV_FILE` and so never holds
  a secret of the configuration. The token is in the process's environment, which every child
  process reads — a stdio server gets the least token that suffices.
- **The HNSW index appears past 100,000 chunks.** Below `VectorIndexMinRows` every
  search is an exact scan, 100 % recall, and `CAPSA_VECTOR_EF_SEARCH` does nothing; at
  the first start past the threshold `ensureVectorIndex` builds it
  (`CONCURRENTLY`, about a minute at 10^5 — an estimate from 9.4 s at 16,384), and from
  then on the recall is the index's (93 % of the exact top-10 at 100, 80 % on a corpus
  of near-copies). The index is not in the migration ledger: idempotent at every start.
- A vector made before migration `000005` has no recorded model and **keeps being
  ranked**; it is pending, and `capsa doctor` warns until `capsa index` has made it
  again. A vector another *known* model made is never ranked. Do not "fix" a model
  switch by re-importing — `capsa import` skips unchanged files; `capsa index` is the
  remedy.
- `CAPSA_EMBEDDINGS_FALLBACK_URL` must serve the same model: it is sent the first
  endpoint's name, dimensions and prefixes, and it sees every text the first one does.
  With `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` the second endpoint must accept the field
  too — the field goes on every request, to both.
- A tool of a disabled group (`CAPSA_TOOLS`) is an unknown tool (-32602); a tool
  the token's scopes leave out is refused with the scope it needs. `write` does
  not imply `read` on the listing.
- `CAPSA_TOOLS` with an unknown name is refused at load; `memory` is always on. There
  are five groups — `memory`, `consolidate`, `tasks`, `skills`, `lint` — and the
  `consolidate` one is on by default.
- `memory_changes` with no `since` is a **baseline at the head**: no changes, and
  `next_cursor` the head. A test that wants the history asks `since: 0`.
- Over stdio a client sends `initialize` before any call: a `tools/list` sent first is
  refused as invalid during session initialization. Over HTTP the core is stateless.

## 7. Definition of done

Before you report a change: `golangci-lint fmt ./...` → `golangci-lint run ./...`
(0 issues) → `go vet ./...` → `env $DB go test -race ./...` → `go build ./...`;
`make smoke` when the CLI, the server or the schema changed; `scripts/thirdparty.sh`
when `go.mod` changed; README, `.env.example` and the skill updated; a CHANGELOG
line; a Conventional Commit. CI (`.github/workflows/ci.yml`) runs the same list:
fmt, lint, vet, the suite with a database under `-race -shuffle`, the coverage gate
and the upload, build, smoke, the licences.

## 8. Roadmap — in this order

Details and measurements behind each item: `docs/design.md` ("Phases", "Decisions").

**Done** means on `main`; a reader of the README and design.md is right about it.
Nothing is in flight on 2026-12-03 at the end of the documentation pass for 0.2.0 —
what follows the release is listed as *next*.

1. **The reranker's candidates** — done: the cross-encoder judges the best chunk of
   each of the first 20 concepts, not the first 20 chunks
   ([journal 024](docs/journal/024-2026-12-04-the-reranker-judges-documents.md)); measured
   through the product, 80 → 89 % R@5 with `rerank-3-lite`, and the bge-m3, pplx and
   Voyage arms on the harness (`docs/eval/rerank.md`; the eval issue). **Next: the
   embedding recipe v2**, the concept's title before the chunk's text — 3 to 9
   points of R@5 with no reranker, on four models (`docs/eval/rerank.md`) — and not
   built: it re-embeds every stored chunk, so it comes with an identity of the
   recipe beside the model's (item 12).
2. **`memory_edit` and `memory_changes`** — done: the section edit with
   `expected_version` and `derived_from` (`internal/service/edit.go`), the change feed
   over the audit log (`internal/service/changes.go`, §0's fourth fact),
   `expected_version` and `changed` on every write, `fields` on `memory_search` and
   `memory_list` ([docs/mcp.md](docs/mcp.md) §6).
3. **Embedding model identity** — done: the model recorded per chunk
   (`memory_chunks.embedding_model`, migration `000005`), a vector of another known
   model never ranked and re-embedded by `capsa index` (§0's fifth fact); with it the
   HNSW index past 100,000 chunks (`CAPSA_VECTOR_EF_SEARCH`), the query-vector cache
   and the fallback endpoint. The byte budget on answers, with `truncated`, is
   `CAPSA_MCP_MAX_RESULT_BYTES`.
4. **Files and assets**: content-addressed blobs (zstd), text
   extraction, upload through `internal/store`. A first piece is done: a skill as a
   folder — `<name>/SKILL.md` and its files, stored like every content column and
   written in one transaction with the concept; `capsa import --skills`, `capsa export
   --skills`; `files` on `skill_put` and `file` on `skill_get`;
   `docs/skills.md`. A new content column is known to the count and to the decrypt
   the way §4 says (`TestDecryptForgetsNoColumn` finds one that is not).
5. **Tasks** — done: `type: Task` concepts with `depends_on` edges and an atomic
   claim with a lease (`internal/service/tasks.go`, `internal/store/tasks.go`,
   migration `000003`, the janitor in `server.go`), the tools `task_list`,
   `task_claim` (which also renews), `task_create`, `task_update`, and the admin
   routes (`docs/tasks-skills.md` §5). The lease invariant holds on every write path
   (`docs/tasks-skills.md` §3).
6. **Skills** — done: `type: Skill` concepts with revisions
   (`internal/service/skills.go`), the separate `skills` scope, the tools
   `skill_list`, `skill_get`, `skill_put`, `skill_deprecate`, and the admin
   routes; and a skill as a folder (item 4).
7. **The OKF linter** — done: 46 rules in `okf`, `capsa lint` with `--fix`, the
   service's `LintBundle`/`FixBundle`, the `okf_lint` tool and the admin routes
   (`docs/lint.md`).
8. **MCP revision 2026-07-28** — done on `main`: the official SDK
   (`github.com/modelcontextprotocol/go-sdk`), a stateless core — no sessions;
   `structuredContent` with an `outputSchema`; errors as `isError`;
   `tools/list` filtered by the token's scopes and by `CAPSA_TOOLS`; server
   instructions; a byte budget; twenty tools in five groups. Not built, and not to be
   promised: push — OpenCode's events are the MCP Events extension, whose
   push needs a server's own notification, and the official Go SDK v1.9.0
   cannot send one ([docs/mcp.md](docs/mcp.md) §6a); no private protocol in
   the meantime. Read the specification before
   designing against it (§0): the revision in force is whatever the site says
   that day (2026-07-28 on 2026-12-03), not the one named here.
9. **stdio transport** — done: `capsa mcp` (`cmd/capsa/mcp.go`), carrying the
   service's configuration and reading it like every command (`ENV_FILE` for an
   entry). The MCP Registry `server.json` is published by the `registry` job of
   `.github/workflows/release.yml` (`docs/releases.md`).
10. **Consolidation** — done, the first slice: the agent decides and capsa proposes
    (`memory_remember` → `memory_inbox` → a write with `derived_from` →
    `memory_consolidate`; `internal/service/consolidate.go`, migration `000007`,
    journal 016); capsa calls no model. v0.3 holds the second slice: the restore
    route and reopening an episode (`memory_restore` — no tool restores a version
    today), and the built-in worker behind an opt-in `CAPSA_LLM_BASE_URL` — a
    second caller of the same service methods, and a write path that puts a generative
    model on the plaintext boundary: its paragraph goes into design.md §5,
    SECURITY.md and §0 **before any of its code**.
11. **Encryption — removed in 0.2.0** ([journal 020](docs/journal/020-2026-12-03-encryption-is-removed.md)).
    capsa stores plaintext; the database's protection is the documented one
    (the hardened-PostgreSQL recipe); `capsa decrypt` is the migration out of a
    0.1.0 sealed database and the last reader of the key. Sealed search is not
    built either ([journal 018](docs/journal/018-2026-12-03-the-plaintext-mode-is-the-main-path.md)):
    do not start an in-memory index over sealed vectors, a rotation of the
    vectors or a keyed fingerprint without reversing those entries with a
    measurement. If the requirement for text closed to a DBA returns, it returns
    as a design with its own journal.
12. **v0.3, native loading**: Skills over MCP (`io.modelcontextprotocol/skills`) with
    the thin resource layer it needs, and `capsa skill install` into `.agents/skills/`.
    design.md §7's rejection of MCP resources is reversed *for the Skills extension
    only* when that work starts, with its journal entry. With it the embedding recipe v2
    (the title and the description in the vector), measured against the eval's arms.
13. **Word search as BM25 through pg_search** — done, the owner's decision of
    2026-12-04 ([journal 023](docs/journal/023-2026-12-04-word-search-is-bm25-through-pg-search.md)):
    pg_search a required extension beside pgvector, the ParadeDB index built at every
    start, 56 % R@5 through the product against the `tsvector` search's 24 %
    (`docs/eval/fts_bm25.md`). Not built, and measured against: a hybrid with the
    vectors (on the first experiment's vectors RRF 74–79 % against 87 %; on the
    product's chunks, a chunk-level RRF with the product's own BM25: 80 % against the
    vector order's 75.7 % on the default model, the first place lower and MRR
    unchanged, the same shape on three other models — `docs/eval/rerank.md`), and
    matching the heading (57 % against 56 % — one question). A replica was not
    tested: ParadeDB says the Community index is not physically replicated.
