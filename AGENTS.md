# AGENTS.md

Instructions for AI coding agents working in this repository. The human-facing versions are [CONTRIBUTING.md](CONTRIBUTING.md) (setup, conventions) and [docs/design.md](docs/design.md) (why things are the way they are); this file is the short list an agent needs before it edits anything. To *install and configure* capsa for a user (not to work on the code), use the setup skill [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md) — it has the full path: preflight, Docker Compose / binary / fully native installs (PostgreSQL with pgvector on the host, the superuser creating the extension because pgvector is not "trusted", Ollama as a native app, systemd/launchd units), tokens, MCP clients, import, troubleshooting.

## Go development

Before any Go coding, review, debugging, troubleshooting, or setup task, load the `samber/cc-skills-golang@golang-how-to` skill first — it routes to whichever other Go skills the task needs.

## What this is

capsa is an encrypted memory and knowledge base for AI agents: OKF v0.3 markdown bundles in PostgreSQL + pgvector, semantic search over MCP (`/mcp`), an admin REST API (`/api/admin/*`), bearer tokens with scopes, an audit log and a query log. Module `github.com/svetlovtech/capsa`, Go 1.27, stdlib `net/http`, pgx v5, cobra, mark3labs/mcp-go. Nothing is hosted but the database; the binary carries its schema.

Two facts about the model that docs and code must agree on:

- `memory_remember` is an **append-only episode log**. `memory_search` does not search it and nothing consolidates it into concepts yet. `memory_put` is the tool for knowledge that must be found later; the tool description says so.
- Retrieval is vector search (exact cosine scan) + re-scoring, with a full-text fallback. An optional cross-encoder **reranker** (`internal/rerank`, `CAPSA_RERANK_BASE_URL`) re-orders the top candidates when configured; it is off by default. No LLM is in the retrieval path.

## Commands

Run from the repo root. The database tests need a PostgreSQL with pgvector 0.7.0+; without `DB_PORT` they skip silently, so always set it or you will mistake a skip for a pass.

```bash
# database for the tests (once)
docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=postgres pgvector/pgvector:pg16

go build ./...
go vet ./...
DB_PORT=5432 DB_USER=postgres DB_PASSWORD=postgres go test -race ./...
golangci-lint run ./...      # the CI gate (.golangci.yml, new-from-rev: origin/main — needs a full clone)
golangci-lint fmt ./...      # gofmt + goimports

# one package, one test
DB_PORT=5432 DB_USER=postgres DB_PASSWORD=postgres go test -race ./internal/store/ -run TestContentCoverageCanary -v
```

Other test variables: `DB_HOST` (127.0.0.1), `DB_NAME` (postgres), `DB_SSLMODE` (disable). Each database test gets its own scratch database and drops it.

Try the binary locally without Docker:

```bash
go run ./cmd/capsa keygen
CAPSA_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/capsa?sslmode=disable go run ./cmd/capsa doctor --fix
CAPSA_DATABASE_URL=... CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3 CAPSA_EMBEDDINGS_QUERY_INSTRUCTION= go run ./cmd/capsa serve
go run ./cmd/capsa import --dir testdata/smoke --slug smoke     # the tiny OKF bundle of the smoke test
```

## Package map — what belongs where

```
cmd/capsa/          the CLI: main.go (exit codes), root.go (config load, lazy service),
                    serve.go (serve, ready), doctor.go, token.go (token create|revoke), bundle.go
                    (import, export, index, stats), rewrite.go (encrypt, decrypt), keygen.go.
internal/api/       admin HTTP handlers under /api/admin. Routes only; logic in service.
internal/bearer/    the one auth gate (Authorization: Bearer → token → scope). Both the MCP
                    endpoint and the admin API go through Wrap; do not authenticate elsewhere.
internal/database/  pool, embedded migrations (advisory lock, ledger schema_migrations), doctor.
internal/embed/     Provider interface (Embed, Dim, Name), the OpenAI-compatible client, the
                    deterministic fake for tests.
internal/httpx/     JSON/error writers ({"detail": ...}) and query parsers.
internal/mcp/       the Streamable HTTP MCP server and the tool schemas (schemas.go).
internal/rerank/    the optional cross-encoder stage: generic / voyage / cohere request shapes,
                    APIForHost inference. Off unless CAPSA_RERANK_BASE_URL is set.
internal/service/   domain logic: import/export, put/deprecate, search with its full-text
                    fallback and re-scoring, tokens, indexing, logs.
internal/store/     the pgx repository. The ONLY package that opens sealed values (crypt.go,
                    crypt_check.go, crypt_rewrite.go); search.go holds the shared filter;
                    tokens.go, log.go.
internal/testdb/    scratch databases for tests.
config.go           (package capsa) every CAPSA_* setting, LoadConfig, Validate, the content
                    key (file wins over the variable), the provider and repo constructors.
server.go           (package capsa) the routes (/healthz, /readyz, /mcp, /api/admin), the
                    startup content check, the indexing worker.
okf/                PUBLIC package: the OKF v0.3 consumer — bundle scan, concept parsing,
                    links, trust tier, staleness, the heading chunker. Importable by other
                    projects; nothing under okf/ may import internal/.
migrations/         embedded SQL (migrations.go, //go:embed *.sql).
skills/capsa-setup/ the setup skill for AI agents (SKILL.md) — user-facing, keep it in step
                    with the CLI and the settings.
testdata/smoke/     a tiny OKF bundle (three fictional concepts) for the end-to-end test.
docs/               design.md, eval/ (benchmark reports).
```

Rules of the map:

- `internal/` is for everything not meant for importers. The public surface is `okf/` and the root package `capsa` (`Config`, `Server`) for tests; everything else stays internal.
- Commands in `cmd/capsa` do not talk to the database: they call `internal/service`.
- Handlers in `internal/api` and `internal/mcp` do not write SQL: they call `internal/service`.
- `internal/service` does not build SQL: it calls `internal/store`. SQL belongs in `internal/store`, explicit and parameterized, with `AS name` aliases on output columns.
- CLI flags take two dashes, with a one-letter shorthand where one makes sense (`StringVarP`/`BoolVarP`: `--name`/`-n`, `--dir`/`-d`, `--yes`/`-y`). Bare `capsa` prints help; the server is `capsa serve`. Output is indented JSON on stdout via `printJSON`; diagnostics go to stderr.

## Migrations

Migrations are embedded in the binary (`//go:embed *.sql` in `migrations/migrations.go`) and applied by `database.MigrateUp` at every `serve`, and by every CLI command that opens the service. To change the schema:

1. Add a pair `migrations/NNNNNN_name.up.sql` and `migrations/NNNNNN_name.down.sql` (the next number after the last pair; today there are `000001_init` and `000002_chunk_tsv_plain`). Both directions must work: `TestMigrationsRoundTrip` in `internal/store/store_test.go` applies up, then down, then up again.
2. Never edit a migration that has shipped. The ledger is `schema_migrations`; a dirty ledger is reported and never forced.
3. A new column that holds content must be sealed (next section).

## Rules

1. **Never log content, query text or secrets.** Log identifiers (bundle slug, concept path, token name, the key id) and counts. The content key, token plaintexts, concept bodies, chunk texts and search queries never reach a log line, an error message or an HTTP error body. `slog.Warn("capsa: tool call failed", "tool", name, "error", err)` is the pattern — the tool name, not its arguments.
2. **All content reads and writes go through `internal/store`.** It is the only place that opens sealed values (`Repo.open`, `openConcept`, `openHits`, `openPending`, `OpenJSON`). Do not read a content column (`title`, `description`, `frontmatter`, `body`, `content`, `heading`, `text`, `query`) from anywhere else: with a key set you get ciphertext, and nothing fails loudly. Reads of other columns (paths, types, tags, status, ids) are fine anywhere.
3. **Every search mode must apply the token's bundle restriction.** Put it in `store.Filter.BundleIDs` — the shared `filterSQL` — never in the branch that resolves a bundle name. `TestTokenBundleRestrictionHoldsInEverySearchMode` guards this. The same goes for the default exclusion of non-current concepts: `IncludeNotCurrent` is the only switch, and it defaults to off in every mode.
4. **Destructive mass operations default to `--dry-run` or require `--yes`.** `capsa encrypt` and `capsa decrypt` are the model: without `--yes` they print what they would change and exits 1. `capsa encrypt` has `--dry-run` and should be run with it first; `capsa import --prune` deletes concepts — keep it opt-in. Do not add a flag that rewrites or deletes many rows without one of these.
5. **New content columns must be sealed and covered by `TestContentCoverageCanary`.** Write the marker through every write path, then add the column to `CountContent` (`crypt_check.go`), to `rewriteContent` (`crypt_rewrite.go`), to the probes of `proveKey`, and give it an AAD factory next to the others in `store.go`. The canary writes a marker through the store with a key set and then searches every text and jsonb column of the `memory_*` tables for it: a forgotten column fails there, not in production.
6. **Keep the sealed form as it is.** `enc1:<key-id>:<base64(nonce||ciphertext)>`, AAD `memory:<table>:<row...>:<column>`. The prefix is what tells a sealed value from a legacy plaintext one; a second prefix means a migration of every stored value.
7. **Sealed content has no full-text index.** `memory_chunks.tsv` is written by the store from the plaintext before sealing, and is NULL when sealed. Anything that needs the words of a chunk reads it through the store.
8. **No LLM call in the retrieval path, and hybrid ranking is never the default.** Both were measured and lost (docs/design.md, "Decisions"). The reranker is an opt-in stage behind `CAPSA_RERANK_BASE_URL`: a failing reranker falls back to the vector order, never to an error. `memory_remember` stays append-only and unsearched until consolidation exists — do not make `memory_search` read episodes on the side.
9. **Tests with `-race`, testify, table-driven; no network, no timing, no randomness.** Database tests use `testdb.New(t)`; embeddings use `internal/embed/fake.go`. A flaky test is rewritten or removed, never skipped.
10. **Validate after every edit**: `golangci-lint run ./...` and, for the touched package, `DB_PORT=5432 DB_USER=postgres DB_PASSWORD=postgres go test -race ./<package>/`. Before finishing, the full cycle: lint → vet → test → build.
11. **Keep the docs in step.** A new flag, variable, tool or route changes the README (CLI reference, Configuration, MCP tools, Admin API), `.env.example` (`TestEnvExampleListsOnlyWhatTheServerReads` enforces the reverse) and `skills/capsa-setup/SKILL.md`.

## Things that bite

- `.env` wins over the environment (`godotenv.Overload`): a stale `.env` in the working directory overrides your exported `CAPSA_*` variables. `ENV_FILE` names another file.
- `CAPSA_CONTENT_KEY_FILE` must be `chmod 600` and non-empty, else `LoadConfig` fails. `TestContentKeyFromFileWins` checks it.
- `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` is read with `envDefault`, not `envOr`: an explicitly empty value is kept (for `bge-m3`), an unset one falls back to the Qwen3 instruction. Do not "fix" it back to `envOr`.
- Every `CAPSA_*` key in `.env.example` must be read by `LoadConfig`, and nothing else may appear there: `TestEnvExampleListsOnlyWhatTheServerReads`. The reranker keys (`CAPSA_RERANK_*`) belong there once they are read.
- The server refuses to start when sealed content exists and no key is configured, or when the configured key does not open the stored content. In tests, a repo with a key and rows written without it is fine (plaintext is read as is), but the reverse is an error.
- CLI exit codes: 0 success, 1 failure, 2 usage error (unknown flag, missing `--dir`/`--slug`). Return errors; never `os.Exit` inside a command, so deferred cleanup runs. The usage messages in `bundle.go` still say `-dir`/`-slug`; the flags are `--dir`/`--slug`.
- `capsa ready` only probes a loopback address (`READINESS_ADDR` overrides it).
