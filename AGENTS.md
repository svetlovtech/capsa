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
- **Anything that changes outside the repo** — an SDK's current version, a
  spec revision, a provider's API, a GitHub action's major — is looked up
  (web search, the official page) and the lookup date is written next to the
  claim. It is never recalled from memory; a year-old number is a wrong number.
- Four facts about the model that code and docs must agree on:
  - `memory_remember` is an **append-only episode log**. `memory_search` does not
    search it and nothing consolidates it yet. `memory_put` is the tool for
    knowledge that must be found later, and its description says so.
  - Retrieval is **vector search + re-scoring, with a full-text fallback**. The
    cross-encoder reranker (`internal/rerank`) is an opt-in second stage behind
    `CAPSA_RERANK_BASE_URL`. **No LLM call is in the retrieval path.**
  - Two concept types carry a meaning in the domain layer: `type: Task` (a
    lifecycle in the OKF `status` field, dependencies in `x-capsa-depends-on`,
    a lease on every claim) and `type: Skill` (the instruction text an agent
    follows, written only under the `skills` scope). A task's status is outside
    `draft | stable | deprecated`, so a task is not current knowledge:
    `memory_search` and the default `memory_list` never show it, `task_list`
    does.
  - **The change feed is the audit log** (2026-12-03; `memory_changes` is
    written and waits for the service's `Changes`, §8): a write without its
    audit row is a change no agent can see. So a write commits with its audit row or not at all. On
    `main` today the concept, import and bundle paths fail the write when the
    audit row fails; the task and skill transitions (`auditWrite`), `Remember`
    and `CreateToken` drop the failure and commit — journal 008 lists the two
    policies. A new write path records its audit row in the same transaction
    as the write, and does not follow the second group.

## 1. What capsa is (30 seconds)

An encrypted memory and knowledge base for AI agents. OKF v0.3 markdown bundles
(typed concepts with YAML frontmatter and links) live in PostgreSQL + pgvector;
agents reach them over MCP — Streamable HTTP at `/mcp` and stdio (`capsa mcp`),
protocol revision 2026-07-28 — with bearer tokens that carry scopes (`read`,
`write`, `skills`, `admin`) and an optional bundle restriction. What a token
sees is the configured tool groups (`CAPSA_TOOLS`) intersected with its
scopes; no answer is larger than a byte budget. Content is sealed with AES-256-GCM per value; the binary carries
its schema and migrates at start. Nothing is hosted but the database. `capsa
lint` checks a bundle directory, or a stored bundle, against the OKF rules
before an import stores it.

Request flow: agent → `internal/bearer` (token → scope) → `internal/mcp` or
`internal/api` (handlers, no logic) → `internal/service` (domain logic, no SQL)
→ `internal/store` (the only place that opens sealed values; all SQL) → PostgreSQL.

## 2. Commands

Run from the repo root. Database tests need a PostgreSQL with pgvector 0.7+;
**without `DB_PORT` they skip silently — a skip is not a pass.**

```bash
# test database (once)
docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=postgres pgvector/pgvector:pg16

export DB="DB_PORT=5432 DB_USER=postgres DB_PASSWORD=postgres"
go build ./... && go vet ./...
env $DB go test -race ./...                 # the whole suite (CI runs it with -shuffle=on -count=1)
env $DB go test -race ./internal/store/ -run TestContentCoverageCanary -v   # one test
make cover DB_PORT=5432                     # the suite with a profile, the coverage per package and the total
golangci-lint run ./...                      # the CI gate (.golangci.yml; run from the repo root)
golangci-lint fmt ./...                      # gofmt + goimports
make smoke                                   # end-to-end: build, doctor, serve, import, MCP search, encrypt/decrypt
go run ./cmd/capsa lint --dir testdata/smoke # the linter over a directory; no database, exit 0
go run ./cmd/capsa lint --rules              # the registry: 46 ids with their severity
CAPSA_TOKEN=mem_… go run ./cmd/capsa mcp      # the same tools over stdio, as that token (only the protocol on stdout)
scripts/thirdparty.sh                        # every module the binary bundles, with its licence; non-zero on one it does not know
```

`scripts/smoke.sh` takes `CAPSA_BIN` (the binary) and optionally `SMOKE_DB_URL`
(a PostgreSQL to create a scratch database on; otherwise it starts a container).

Try the server by hand:

```bash
go run ./cmd/capsa keygen
CAPSA_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/capsa?sslmode=disable go run ./cmd/capsa doctor --fix
CAPSA_DATABASE_URL=... CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3 CAPSA_EMBEDDINGS_QUERY_INSTRUCTION= go run ./cmd/capsa serve
go run ./cmd/capsa import --dir testdata/smoke --slug smoke     # the tiny OKF bundle of the smoke test
```

Every setting is a `CAPSA_*` variable; `.env.example` documents them all.

## 3. Where things live

| Path | What | Rules |
|---|---|---|
| `cmd/capsa/` | The Cobra CLI, one file per command: `main.go` (exit codes), `root.go` (config, lazy service), `serve.go` (`serve`, `ready`), `doctor.go`, `token.go` (`token create`, `revoke`; `--client` prints a client's entry, over `--transport http|stdio` — every shape looked up on 2026-12-03), `bundle.go` (`import`, `export`, `index`, `stats`), `rewrite.go` (`encrypt`, `decrypt`), `keygen.go`, `mcp.go` (`mcp`, the server over stdio as the token in `CAPSA_TOKEN`). | Flags take two dashes plus a one-letter shorthand (`StringVarP`/`BoolVarP`). No `os.Exit` inside a command — return errors. Output is indented JSON on stdout (`printJSON`); diagnostics go to stderr. Commands never touch the database: `c.service()`. |
| `cmd/capsa/lint.go` | `capsa lint`: `--dir PATH` or `--slug SLUG`, `--format text\|json\|sarif` (SARIF 2.1.0 for code scanning), `--rules`, `--strict`, `--fix` with `--yes`. | Usage errors through `usagef` before any configuration is read. A directory needs no configuration; a stored bundle goes through `c.service()` and writes as `cli:lint`. `--fix` without `--yes` is a dry run that exits 1 when something would change (the `capsa encrypt` rule). The fixes are line edits by `okf.ApplyFixes`; nothing is re-marshalled. |
| `cmd/capsa/config.go` | `capsa config`: `show` (every setting in effect, secrets masked, no database), `export --out FILE [--redact] [--format env\|json] [--force]` (the shared settings as one `0600` env file for another machine), `check` (there: the database reached, the content checked against the key). The shared keys live once in `configSettings`; a test binds them to `.env.example` and to a round trip through `LoadConfig`. | Usage errors through `usagef` before any configuration is read. Secrets never reach stdout: without `--redact`, `--out` is required. The content key is printed into the export file and nowhere else. |
| `internal/api/` | Admin REST handlers under `/api/admin`. | Routes only; logic in `service`. |
| `internal/bearer/` | The one auth gate: `Wrap(svc, scope, next)`. | MCP and admin API both go through it. Never authenticate elsewhere. |
| `internal/database/` | Pool, embedded migrations (`MigrateUp`, advisory lock, ledger `schema_migrations`), `Doctor`. | |
| `internal/embed/` | `Provider` interface (`Embed`, `Dim`, `Name`), the OpenAI-compatible client, `NewFake(dim)` for tests. | |
| `internal/httpx/` | JSON/error writers (`{"detail": ...}`), `StatusError`, query parsers. | |
| `internal/mcp/` | The MCP server: `schemas.go` (every input schema, JSON: `additionalProperties: false`, every property described), one file per tool family — `tools.go` (memory), `tasks.go`, `skills.go`, `lint.go` — each with its tool, its typed input and output structs and its handler; `budget.go` (the byte budget: a window, a marker, a cut page); `cursor.go` (opaque, carrying its listing's filters); `server.go` (one SDK server per scope set, the groups, the scope check, the house order of `tools/list`). | An output struct is the tool's output schema — the SDK derives it. [docs/mcp.md](docs/mcp.md) is the contract; §4 is the recipe. |
| `internal/rerank/` | The optional cross-encoder stage: `generic` / `voyage` / `cohere` request shapes, `APIForHost`. | Off unless `CAPSA_RERANK_BASE_URL` is set; a failure falls back to the search order. |
| `internal/service/` | Domain logic: import/export, put/deprecate, `Search` (vector → reranker → `lexRerank` → `diversify`, full-text fallback), tokens, indexing, logs. `mayPutType` is the scopes rule of the Skill type. | No SQL here. |
| `internal/service/tasks.go` | The task transitions around the lease: `TaskCreate`, `ClaimTask`, `ClaimNextTask`, `RenewTask`, `CompleteTask`, `FailTask`, `ReleaseTask`, `ListTasks`, and the janitor `ReleaseExpiredTasks`. | Every transition is a version through `PutConcept`. Only the lease's token renews, completes, fails or releases. The audit detail carries identifiers, never a title, a reason or a body. |
| `internal/service/skills.go` | `ListSkills`, `GetSkill`, `PutSkill` (`expected_version`, `ErrVersionConflict`), `DeprecateSkill`. | A skill is stored under `skills/<name>`; an update keeps the keys `PutSkill` does not know. |
| `internal/service/lint.go` | `LintBundle`, `LintBundleAs`, `FixBundle`, `FixBundleAs` (audit `bundle.lint_fix`), `LintContent`: the service's wrap of the `okf` linter over stored concepts. | Reads through `ListConceptContents`, writes through `PutConcept`, so the sealing rules hold. A bundle the token may not read answers `ErrNoBundle`, like an unknown one. |
| `internal/store/` | The pgx repository: all SQL (`store.go`, `search.go`, `log.go`, `tokens.go`, `tasks.go`) and content sealing (`crypt.go`, `crypt_check.go`, `crypt_rewrite.go`). | **The only package that opens sealed values.** SQL is explicit and parameterized, output columns aliased `AS name`. |
| `internal/store/tasks.go` | `memory_task_leases`: the atomic claim (`ClaimTask`, one `INSERT … ON CONFLICT DO UPDATE … WHERE lease_until <= now()`), the queue (`ClaimNextReadyTask`, `FOR UPDATE SKIP LOCKED`), `RenewTaskLease`, `ReleaseTaskLease`, the janitor's `ExpireTaskLeases`; `ListConceptsByType` for the task and skill listings. | The lease row holds no content, so nothing in it is sealed. The database clock decides when a lease has run out. |
| `internal/adminui/` | The admin console at `/admin/` (embedded static files; the design notes are `internal/adminui/DESIGN.md`). | No inline scripts or styles (CSP); render API strings with `textContent`. |
| `internal/testdb/` | Scratch databases for tests: `New(t)` (migrated pool), `DSN(t)` (fresh, empty). | |
| `config.go` | Every `CAPSA_*` setting: `Config`, `LoadConfig`, `Validate`, the content key, provider constructors. | |
| `server.go` | `Server`: routes (`/healthz`, `/readyz`, `/mcp`, `/api/admin`, `/admin/`), the startup content check, the worker (the lease janitor always; pending chunks when there is an embeddings provider). | |
| `okf/` | **Public** package: the OKF v0.3 consumer (bundle scan, concept parsing, links, trust tier, the heading chunker), the Task and Skill vocabulary (`tasks.go`), and the linter (`lint.go`, `lint_file.go`, `fix.go`). | Importable by other projects; may import nothing from `internal/`. An exported name is a commitment. |
| `migrations/` | Embedded SQL (`//go:embed *.sql`). | New pairs only; never edit a shipped migration. |
| `skills/capsa-setup/` | The setup skill for agents. | Keep it in step with the CLI and the settings; every command in it must run. |
| `testdata/smoke/` | Three fictional OKF concepts for the smoke test. | |
| `docs/` | `design.md`, `lint.md` (the linter and its rule table), `tasks-skills.md` (the Task and Skill model, the scopes rule, what is wired), `skills.md` (a skill as a folder and its sealed files), `releases.md` (the distribution chain), `eval/` (benchmark reports), `licenses/` (the licence texts that travel with the tree), `journal/` (the decisions and the cases behind them: `journal/README.md`). | An entry in `journal/` for every decision worth re-reading (rule 11); numbers are never renumbered. A number in a document is measured, and the report or the run is named. |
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

**Add a setting.** `config.go` (field, `LoadConfig`, `Validate`), `.env.example`
with a comment — `TestEnvExampleListsOnlyWhatTheServerReads` fails if a key there is
not read, or a read key is missing — `config_test.go`, README "Configuration", the
table in `skills/capsa-setup/SKILL.md`.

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

**Add a column that holds content.** It must be sealed: an AAD factory next to
the others in `store.go`; write it through `r.seal`/`r.box.SealJSON`; read it
through `r.open`/`r.box.OpenJSON`; list it in `CountContent` (`crypt_check.go`),
`rewriteContent` and the probes of `proveKey` (`crypt_rewrite.go`, `crypt_check.go`);
extend `TestContentCoverageCanary`, which writes a marker through every path and
fails if any text or jsonb column of the `memory_*` tables holds it.

**Change search.** The filter lives once: `store.Filter` and `filterSQL` in
`internal/store/search.go`; both modes share it. `TestTokenBundleRestrictionHoldsInEverySearchMode`
and the default exclusion of non-current concepts are not negotiable. Measure before
you claim: `docs/eval/` is the benchmark and the protocol.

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
   name, key id) and counts. A token plaintext, the content key, concept bodies,
   chunk texts and search queries never reach a log line, an error or an HTTP body.
2. **Content columns are read and written only in `internal/store`.** Elsewhere you
   get ciphertext with no error.
3. **Every search mode applies the token's bundle restriction** through
   `store.Filter.BundleIDs`, never in a branch that resolves a bundle name. On reads
   a foreign bundle answers 404 like an unknown one (`visible`); writes stay 403.
4. **Destructive mass operations need `--yes`** (or default to `--dry-run`):
   `capsa encrypt` and `capsa decrypt` are the model — without `--yes` they print
   what they would change and exit 1. `capsa import --prune` stays opt-in; `capsa
   lint --fix` is a dry run without `--yes`.
5. **The sealed form is fixed**: `enc1:<key-id>:<base64(nonce||ciphertext)>`, AAD
   `memory:<table>:<row…>:<column>`, built by the AAD factories only.
6. **Sealed content has no full-text index.** `memory_chunks.tsv` is NULL when
   sealed; anything that needs a chunk's words reads through the store.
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
- `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` is read with `envDefault`: an explicitly empty
  value stays empty (`bge-m3` wants none), an unset one gets the Qwen3 instruction.
- `CAPSA_CONTENT_KEY_FILE` must be `chmod 600` and non-empty; the file wins over the
  variable; a repeated-byte or short key is refused.
- The server **refuses to start** when sealed content exists without a key, or the key
  does not open it. `capsa encrypt`/`decrypt` prove the key before touching a row.
- Encryption is optional and off by default — say so wherever a text first mentions it;
  the owner read the product as mandatory on 2026-12-03. Turning it off is `capsa
  decrypt --yes` first, the key removed from the environment second: while a key is
  configured, new rows are sealed again, and a key removed first leaves sealed rows the
  server refuses to start on.
- `capsa import` without an embeddings endpoint is not an error: chunks stay pending
  (`capsa stats`) until `CAPSA_EMBEDDINGS_BASE_URL` is set and `capsa index` runs.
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
- pgvector is not a "trusted" extension: only a superuser can `CREATE EXTENSION
  vector` — `capsa doctor` says so and prints the exact fix per platform.
- `capsa mcp` needs `CAPSA_TOKEN`: exit 2 without it, exit 1 for a token that is
  not active. The variable is in the process's environment, which every child
  process reads — a stdio server gets the least token that suffices.
- A tool of a disabled group (`CAPSA_TOOLS`) is an unknown tool (-32602); a tool
  the token's scopes leave out is refused with the scope it needs. `write` does
  not imply `read` on the listing.
- `CAPSA_TOOLS` with an unknown name is refused at load; `memory` is always on.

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

**In flight** means a branch was being written on 2026-12-03 and nothing was
merged yet: read it as *planned*, never as done — the README and design.md
are right until the merge lands and says so in the CHANGELOG.

1. **Reranker evaluation arm** in `docs/eval`: the stage exists (`internal/rerank`),
   the numbers for it do not — no report under `docs/eval/` measures a reranker.
2. **`memory_edit`** — in flight: the tool, its schema and its tests are written
   (`internal/mcp/tools.go`, `schemas.go`) and registered once the service has
   `EditConcept`; with it `expected_version` on `memory_put` and
   `memory_deprecate` (the service's `ExpectVersion`). Until then neither
   argument is advertised ([docs/mcp.md](docs/mcp.md) §9).
3. **Embedding model identity** — in flight: record the model per chunk and
   re-embed on change — a second 1024-dimension model today mixes vectors
   silently. (The byte budget on answers, with `truncated`, is on `main`:
   `CAPSA_MCP_MAX_RESULT_BYTES`.)
4. **Files and assets**: content-addressed blobs (zstd, sealed), text
   extraction, upload through `internal/store`. A first piece is in flight on
   `feat/skill-folders`: a skill as a folder — `<name>/SKILL.md` and its files,
   sealed like every content column; `capsa import --skills`, `capsa export
   --skills`; `files` on `skill_put` and `file` on `skill_get`;
   `docs/skills.md`. A new content column is sealed the way §4 says
   (`TestContentCoverageCanary` finds one that is not).
5. **Tasks** — done: `type: Task` concepts with `depends_on` edges and an atomic
   claim with a lease (`internal/service/tasks.go`, `internal/store/tasks.go`,
   migration `000003`, the janitor in `server.go`), the tools `task_list`,
   `task_claim` (which also renews), `task_create`, `task_update`, and the admin
   routes (`docs/tasks-skills.md` §5).
6. **Skills** — done: `type: Skill` concepts with revisions
   (`internal/service/skills.go`), the separate `skills` scope, the tools
   `skill_list`, `skill_get`, `skill_put`, `skill_deprecate`, and the admin
   routes. In flight: a skill as a folder (item 4).
7. **The OKF linter** — done: 46 rules in `okf`, `capsa lint` with `--fix`, the
   service's `LintBundle`/`FixBundle`, the `okf_lint` tool and the admin routes
   (`docs/lint.md`).
8. **MCP revision 2026-07-28** — done on `main`: the official SDK
   (`github.com/modelcontextprotocol/go-sdk`), a stateless core — no sessions;
   `structuredContent` with an `outputSchema`; errors as `isError`;
   `tools/list` filtered by the token's scopes and by `CAPSA_TOOLS`; server
   instructions; a byte budget. In flight, phase 3 of the same branch: the
   change feed `memory_changes` (§0's third fact). Not built, and not to be
   promised: push — OpenCode's events are the MCP Events extension, whose
   push needs a server's own notification, and the official Go SDK v1.9.0
   cannot send one ([docs/mcp.md](docs/mcp.md) §6a); no private protocol in
   the meantime. Read the specification before
   designing against it (§0): the revision in force is whatever the site says
   that day (2026-07-28 on 2026-12-03), not the one named here.
9. **stdio transport** — done: `capsa mcp` (`cmd/capsa/mcp.go`). The MCP
   Registry `server.json` is published by the `registry` job of
   `.github/workflows/release.yml` (`docs/releases.md`).
