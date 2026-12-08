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
  install; the skill is a checklist around `capsa init`, and the failures an
  installer meets are in [docs/troubleshooting.md](docs/troubleshooting.md).
- **MCP work** (a tool, the transport, the server): load the `mcp-builder`
  skill, and read the protocol revision in force at
  https://modelcontextprotocol.io/specification/ before designing — not the
  text you remember. The revision the server speaks is in §8; its contract —
  the shape of an answer, the catalog per scope and per group, the byte
  budget, every tool, what is pending — is [docs/mcp.md](docs/mcp.md).
- **UI and landing-page work** (`internal/adminui/`, `site/`): load the
  `frontend-design-deslop` skill. The console is a React application: a
  change to `internal/adminui/ui/` is followed by `npm run build` there and a
  commit of `internal/adminui/static/` (§3, the row of `internal/adminui/`).
- **Store work on HelixDB** (`internal/helixdb`, `internal/store` on the
  graph): read [docs/helixdb.md](docs/helixdb.md) first — what was read and
  measured on the image, with dates. A page is a native read with one bound,
  never a Cypher `ORDER BY … LIMIT` with a projection; a write is one native
  request whose audit row is its last entry.
- **Anything that changes outside the repo** — an SDK's current version, a
  spec revision, a provider's API, a GitHub action's major — is looked up
  (web search, the official page) and the lookup date is written next to the
  claim. It is never recalled from memory; a year-old number is a wrong number.
- **A GitHub Action is pinned to its commit**, with its release beside it —
  `uses: owner/action@<commit> # vX.Y.Z` — and every `actions/checkout` sets
  `persist-credentials: false`: no workflow pushes with the checkout's token.
  Dependabot moves a pin when a release comes. A new `uses:` is written pinned,
  and the `Workflows` workflow (actionlint and zizmor) is red on one that is not.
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
    ([the benchmark](docs/benchmark.md)).
    **No LLM call is in the retrieval path.** The word search is **BM25 on the
    engine's own index over a chunk's text**: every chunk is in it from its
    write (no vector to build, no backfill), and `store.SearchFTS` matches the
    query's terms — the engine's tokeniser, no language named: lowercased runs
    of Unicode letters and digits, everything else separating terms (`_`, `-`
    and an apostrophe split an identifier, camelCase is not split, a run of
    Han or kana characters is one term), no stemming, no prefix, the terms
    ORed, the heading not matched, ranked over the one filter both modes
    share. It names no language and it is a fallback. **Its recall on the
    graph is 58.6 % R@5 and MRR@10 0.419** — through the product, 75 questions,
    2026-12-05 ([the benchmark](docs/benchmark.md), "The search modes on the graph").
  - One concept type carries a meaning in the domain layer: `type: Task` (a
    lifecycle in the OKF `status` field, dependencies in `x-capsa-depends-on`,
    a lease on every claim). A task's status is outside
    `draft | stable | deprecated`, so a task is not current knowledge:
    `memory_search` and the default `memory_list` never show it, `task_list`
    does. And a claimed task is its holder's to write: no write path changes it
    but the holder's (`docs/tasks.md` §3). A stored `type: Skill` concept is an
    ordinary one — the Skill feature left capsa on 2026-12-06
    — and the name `skills` (a scope, a tool
    group) is refused as removed, never silently.
  - **The change feed is the audit log** (`memory_changes` reads it): a write
    without its audit row is a change no agent can see. So **a write carries
    its audit row or not at all** — a write is one request, the row is its
    last entry, under the same lane: a refused write writes no row, and a
    request commits whole. The row's number comes from a counter grown inside
    the request, so ids follow commits and the feed cannot skip a change. The
    one best-effort row is a lint run's summary (each fixed concept is a
    `concept.put` of its own). A sequence of requests — an import, a relink
    pass — has no transaction across it: its audit row carries `complete:
    false` when the run failed after it changed something. A new write path
    records its row the same way: last, in the request, under the lane.
  - **A chunk records the model that made its vector** (a chunk's
    `embedding_model`). A vector another
    *known* model made is never ranked — it is pending until the worker or
    `capsa index` makes it again. One made before the model was recorded keeps
    being ranked (in the common case it is the configured model's) and is
    pending too; `capsa stats` counts them as `stale_embeddings`. A model switch is
    `CAPSA_EMBEDDINGS_MODEL` changed and `capsa index` run, and nothing else.
  - **No write seals anything**. capsa stores plaintext and no
    setting takes a key: there is none to give. Episodes, tokens, the audit
    log and the query log have no export.

## 1. What capsa is (30 seconds)

A memory and knowledge base for AI agents. OKF v0.3 markdown bundles
(typed concepts with YAML frontmatter and links) live in **HelixDB**, a graph
database with a vector index and BM25 over the chunks' text — one server, named
by `CAPSA_HELIX_URL`, that only capsa talks to (the graph's shape is the package
comment of `internal/helixdb/schema.go`); agents reach them over MCP —
Streamable HTTP at `/mcp` and stdio (`capsa mcp`),
protocol revision 2026-07-28 — with bearer tokens that carry scopes (`read`,
`write`, `admin`) and an optional bundle restriction. What a token
sees is the configured tool groups (`CAPSA_TOOLS`) intersected with its
scopes; no answer is larger than a byte budget. It stores plaintext — there is no
encryption setting; the binary builds a missing index of its
graph at start. Nothing is hosted
but the database. A person signs into the console with a login and a password:
`capsa user add` makes a user, `POST /api/admin/login` answers a session in an
`HttpOnly` cookie that **the admin API alone** reads — `/mcp` never reads a
cookie, and a test pins it — and the console, its files and the routes of the
login answer a loopback peer alone (404 from any other). `capsa
lint` checks a bundle directory, or a stored bundle, against the OKF rules
before an import stores it.

Request flow: agent → `internal/bearer` (token → scope; on the admin API the
session's cookie is admitted the same way) → `internal/mcp` or
`internal/api` (handlers, no logic) → `internal/service` (domain logic; it never
speaks to the graph) → `internal/store` (the only place that reads or writes
content, and the only one that builds a request) → `internal/helixdb` (the
client of one server) → HelixDB.

## 2. Commands

Run from the repo root. **Tests come in four kinds (§5, rule 8)** and the commands
differ by what they need started. A skip is not a pass.

```bash
go build ./... && go vet ./...
go test -race ./okf/ ./internal/embed/ ./internal/rerank/ ./internal/httpx/ ./internal/adminui/   # the unit packages: no server, nothing to start
go test -race ./...                         # unit + server tests (CI: the Test job, -shuffle=on -count=1). testdb starts a HelixDB (v0.0.21) per test binary — from the pinned image (Docker), HELIX_BIN or HELIX_URL; without one they skip
HELIX_URL=http://127.0.0.1:6969 go test -race -count=1 ./internal/helixdb/ -run '^TestLive'   # the live tests (CI: the Live tests job): a server that is already running, a throwaway
go test -race ./internal/store/ -run TestSearchFTSMatchesWordsAsTheIndexTokenises -v   # one test
make cover                                  # the suite with a profile, the coverage per package and the total
golangci-lint run ./...                     # the CI gate (.golangci.yml; run from the repo root)
golangci-lint fmt ./...                     # gofmt + goimports
make smoke                                  # end-to-end: build, doctor, serve, import, MCP search, export
go run ./cmd/capsa lint --dir testdata/smoke # the linter over a directory; no server, exit 0
go run ./cmd/capsa lint --rules              # the registry: 51 ids with their severity
CAPSA_TOKEN=mem_… go run ./cmd/capsa mcp      # the same tools over stdio, as that token (only the protocol on stdout)
scripts/thirdparty.sh                        # every module the binary bundles, with its licence; non-zero on one it does not know
```

`scripts/smoke.sh` takes `CAPSA_BIN` (the binary) and optionally `SMOKE_HELIX_URL`
(a HelixDB server used as it is — nothing in it is emptied, so no bundle of it may be
named `smoke` or `harbor`; otherwise it starts a throwaway container of the pinned image).

Try the server by hand:

```bash
CAPSA_HELIX_URL=http://127.0.0.1:6969 go run ./cmd/capsa doctor --fix   # a server: `docker compose up -d helix` runs one there
CAPSA_HELIX_URL=http://127.0.0.1:6969 CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3 CAPSA_EMBEDDINGS_QUERY_INSTRUCTION= go run ./cmd/capsa serve
go run ./cmd/capsa import --dir testdata/smoke --slug smoke     # the tiny OKF bundle of the smoke test
```

Every setting is a `CAPSA_*` variable; `.env.example` documents them all.

## 3. Where things live

| Path | What | Rules |
|---|---|---|
| `cmd/capsa/` | The Cobra CLI, one file per command: `main.go` (exit codes), `root.go` (config, lazy service), `serve.go` (`serve`, `ready`), `doctor.go`, `user.go` (`user add` — the password twice from the tty, or `--password-stdin`; it rides no flag and reaches no output —, `user list`, `passwd`, `disable`, `enable`; no token of its own, the audit actor `cli:user`), `token.go` (`token create`, `revoke`; `--client` prints a client's entry, over `--transport http\|stdio` — every shape looked up on 2026-12-03; `--apply` runs the client's own command for the entry — opencode, claude-code, codex —, read anew the day it was written), `bundle.go` (`import` — `--exclude` leaves what its patterns name out of the directory, and beside `--prune` it needs `--yes` —, `export` with `--yes`, and `--vectors` — the sidecar `.capsa/vectors.jsonl.gz`, which the `import` takes before its indexing step when its identity is the configured one —, `index`, `stats`), `init.go` (`init`: the home's env file, `0600`, written first — a server started by Compose from the two compose files the root package embeds, or named by `--helix` and waited for —, the console's login, two tokens, an import, a client; a usage error before anything is written, a step that fails leaves what stands and the document says where it stopped), `mcp.go` (`mcp`, the server over stdio as the token in `CAPSA_TOKEN`, reading the service's configuration like every command — an entry may name an env file through `ENV_FILE`). | Flags take two dashes plus a one-letter shorthand (`StringVarP`/`BoolVarP`). No `os.Exit` inside a command — return errors. Output is indented JSON on stdout (`printJSON`); diagnostics go to stderr. Commands never touch the graph: `c.service()`. |
| `cmd/capsa/lint.go` | `capsa lint`: `--dir PATH` or `--slug SLUG`, `--format text\|json\|sarif` (SARIF 2.1.0 for code scanning), `--rules`, `--exclude PATTERN` (with `--dir`: the import's patterns; the lint, its hygiene and a `--fix` read one scan), `--strict`, `--fix` with `--yes`; with `--dir` or `--slug` a lint that is not a fix carries the hygiene of the bundle — the counts by folder, by type and by writer, the unknown keys, the most wanted missing targets, and of a stored bundle alone the backlog — from the one grouping (`okf.HygieneOf`): printed after the verdict, `hygiene` in the JSON. | Usage errors through `usagef` before any configuration is read. A directory needs no configuration; a stored bundle goes through `c.service()` and writes as `cli:lint`. `--fix` without `--yes` is a dry run that exits 1 when something would change. The fixes are line edits by `okf.ApplyFixes`; nothing is re-marshalled. |
| `cmd/capsa/config.go` | `capsa config`: `show` (every setting in effect, secrets masked, no server), `export --out FILE [--redact] [--format env\|json] [--force]` (the shared settings as one `0600` env file for another machine), `check` (there: the server reached and ready, its indexes built). The shared keys live once in `configSettings`; a test binds them to `.env.example` and to a round trip through `LoadConfig`. | Usage errors through `usagef` before any configuration is read. Secrets never reach stdout: without `--redact`, `--out` is required. `CAPSA_HELIX_URL` is masked wherever capsa quotes it: an address may carry a password. |
| `internal/api/` | Admin REST handlers under `/api/admin`, the HTTP API for automations under `/api/v1` (`v1.go`: the one table of routes both doors mount, and the index; `openapi.go`: the OpenAPI document built from the table and the handlers' types — [docs/api.md](docs/api.md)), and the login's three routes (`login.go`: `POST /login`, `POST /logout`, `GET /me`). The admin handlers sit one file per resource — `bundles.go`, `concepts.go`, `search.go`, `status.go`, `episodes.go`, `tokens.go`, `lint.go`, `hygiene.go`, `tasks.go` — mounted by `admin.go` (`Register`, and the checks the handlers share: `wholeInstallation`, `existingBundle`); `keys.go` holds the strings the handlers, the table and the document repeat. | Routes only; logic in `service`. A route is a line of `routes()`; the document is generated and never edited (`TestOpenAPIDocument`). The login's routes are outside the bearer: mounted through `bearer.MountLoopbackOnly` (`loopback.go`), and the login under the origin check too. |
| `internal/bearer/` | The one auth gate: `Wrap(svc, scope, next)` — and `WrapAdmin` for the admin API alone (`gate.go`): a bearer as on `/mcp`, or the session's cookie through `Service.SessionToken`, from the console's own origin (`SameOrigin`) and from loopback (`Loopback`, the TCP peer — never a header) alone; `LoopbackOnly` — 404 to any other peer, the mux's own not-found, answered before the method match — `MountLoopbackOnly` and `LoopbackRoutes` (`loopback.go`: the six loopback-only routes, each mounted with a method-less twin of its pattern, so that a wrong method names no hidden route; the gate takes an `Observer` and `RefusalLog` writes a refusal as one line a minute — the peer's address and the route's name), `SetSessionCookie`, `Peer`. | MCP and admin API both go through it. Never authenticate elsewhere. `/mcp` keeps `Wrap` and reads no cookie — `internal/mcp/cookie_test.go` pins it. A bearer is exempt from the origin check; a session carries the `admin` scope alone and no bundle restriction. |
| `internal/helixdb/` | The door to one HelixDB server: `Client.Exec` (an operation-tree request), `Client.Cypher` (one statement), `RetryPolicy` (a conflicting write — 409 — is sent again, a bounded number of times; an unknown outcome never is), `Ensure(ctx, dim)` (the graph's indexes: a missing one is built at every process's start; one that exists with another definition is refused) and `Indexes(dim)`. The graph's contract — every label, property and index — is the package comment of `schema.go`, the one place a label or an index is defined. | It speaks to the server and nothing else: the shape of the graph and every request live in `internal/store`. Nothing is sent that was not measured first ([docs/helixdb.md](docs/helixdb.md)). |
| `internal/embed/` | `Provider` interface (`Embed`, `Dim`, `Name`), the OpenAI-compatible client (batches of 64 texts, `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` a request — 30 s by default, a batch that runs out of it split in halves down to one text — three attempts on what can change), `cache.go` (`NewCached`: the query vectors, 4 096 entries, keyed by the model's name — it holds vectors, never answers), `failover.go` (the same-model mirror, asked once when the first fails in a way that can change), `NewFake(dim)` for tests. | The fallback is sent the first endpoint's model name, dimensions and prefixes, under its own key: a mirror of another model shows as vectors of the wrong identity, which the per-chunk record refuses and makes again. |
| `internal/httpx/` | JSON/error writers (`{"detail": ...}`), `StatusError`, query parsers. | |
| `internal/mcp/` | The MCP server: `schemas.go` (every input schema, JSON: `additionalProperties: false`, every property described), one file per tool family — `tools.go` (memory, with `memory_edit`, `memory_changes` — opened by a cursor or by `since_time`, a time; both given is refused — `memory_store` of a new path answering `near`, the concepts nearest to it so a writer updates instead of writing beside, and the `fields` projection), `consolidation.go` and `consolidation_handlers.go` (the queue: `memory_inbox`, `memory_consolidate`), `tasks.go`, `lint.go`, `health.go` (`memory_health`: the hygiene of a bundle, or a line a bundle, over `service.Hygiene`), and `literal.go` (the `literal` group's `memory_grep`, off by default) — each with its tool, its typed input and output structs and its handler; `errors.go` (the tools' errors and the scope check: `require`, `fail`); `budget.go` (the byte budget: a window, a marker, a cut page); `cursor.go` (opaque, carrying its listing's filters); `server.go` (one SDK server per scope set, the groups, the scope check, the house order of `tools/list`). | An output struct is the tool's output schema — the SDK derives it. [docs/mcp.md](docs/mcp.md) is the contract; §4 is the recipe. |
| `internal/rerank/` | The optional cross-encoder stage: `generic` / `voyage` / `cohere` request shapes, `APIForHost`. | Off unless `CAPSA_RERANK_BASE_URL` is set; a failure falls back to the search order. |
| `internal/service/` | Domain logic: import/export, put/deprecate (`near.go`: `NearOf`, the concepts nearest to a concept a write created — a read of its own after the write, never inside its request, and unlogged), `Search` (vector → reranker → `lexRerank` → `diversify`; the word search as the fallback: BM25's order and `diversify`, no key-term boost), the hygiene of a stored bundle (`hygiene.go`: one lint of the bundle, grouped by `okf.HygieneOf` as a directory's lint is — the counts by folder, by type and by writer — beside the backlog, the queue being the store's; the answer is of counts and identifiers), tokens, indexing, logs, and `users.go` — the console's login: PBKDF2-HMAC-SHA256 at 600,000, the throttle (per login and per peer, in memory, an injectable clock), `Login`, `SessionToken` (ONE read), `Logout`, `ExpireSessions`, and `AddUser` with its company for the command line. `mayWrite` is the service's own check of the write scope, at every door that writes a concept. | It never speaks to the graph: every request goes through `internal/store`. The reranker is given the best chunk of each of the first `RerankCandidates` concepts (`onePerConcept`), never the first chunks: the answer is of files — and `diversify` keeps one chunk of a concept among the first eight hits, so the page `memory_search` answers by default holds eight distinct files whenever the answer has them. |
| `internal/service/edit.go`, `write_options.go`, `derived_from.go` | The section edits (`edit.go`: `EditConcept` with `Edit{Section, Content, Append, Delete, Rename}`), the expected version of a write (`write_options.go`: `ExpectVersion`, `MustNotExist`, `ErrVersionConflict`, `StoredVersion`), `derived_from` (`derived_from.go`: `DerivedFrom`, `ErrHumanReviewed`). | `expected_version` means one thing everywhere: absent is no check, `0` creates only, `n` must match. A retried write of unchanged content is a no-op success, never a conflict. A section edit refuses every Task (`ErrTaskBody`); a write that cites episodes refuses a `human-reviewed` concept. |
| `internal/service/changes.go` | The change feed: `Changes(ctx, tok, since *int64, bundle, limit)` over the audit log, and `ChangesAt(ctx, tok, at, bundle, limit)` — the same feed opened at a time, its cursor the store's `FirstChangeSince` — `Change{cursor, at, kind, actor, bundle, path, version}`, `ChangePage{changes, next, has_more}`. | Identifiers and versions only. An absent `since` is a baseline at the head; `0` is the beginning. `since_time` serves a client that kept no cursor: the head is read before the seek, and a time no row is at or after answers the baseline's page. The token's bundle restriction holds as on every read. |
| `internal/service/consolidate.go`, `inbox.go`, `episode_vectors.go` | The mark: `Consolidate` (`applied \| noop \| review`, idempotent, all-or-nothing) in `consolidate.go`; the queue as an agent reads it (`inbox.go`: `Inbox` — the waiting episodes after a cursor, grouped by the likeness of their backlog vectors, each group with its candidates; `mode: time` without a provider; `InboxEpisode`); the worker's pass `EmbedEpisodes` (`episode_vectors.go`). | capsa proposes, the agent decides: no tool here writes a concept and no model is called. The audit row `episode.consolidate` carries identifiers only. |
| `internal/service/tasks.go`, `task_*.go` | The task transitions around the lease: `tasks.go` the shared views and inputs; `task_create.go` (`TaskCreate`), `task_claim.go` (`ClaimTask`, `ClaimNextTask`, `RenewTask`, `ReleaseTask`), `task_close.go` (`CompleteTask`, `FailTask`), `task_list.go` (`ListTasks`), `task_janitor.go` (`ReleaseExpiredTasks`); `task_caller.go` who is calling, `task_notes.go` the notes written under a claim. | Every transition is a version through `PutConcept`. Only the lease's token renews, completes, fails or releases. The audit detail carries identifiers, never a title, a reason or a body. |
| `internal/service/lint.go` | `LintBundle`, `LintBundleAs`, `FixBundle`, `FixBundleAs` (audit `bundle.lint_fix`), `LintContent`: the service's wrap of the `okf` linter over stored concepts. | Reads through `ListConceptContents`, writes through `PutConcept`, so the one door for content holds. A bundle the token may not read answers `ErrNoBundle`, like an unknown one. |
| `internal/store/` | The store on the graph, one file per family — `bundles.go`, `concepts.go` (the reads) beside `concepts_write.go` (the one write) and `concepts_delete.go` (the prune), `chunks.go` beside the `chunk_*.go` (the vectors, the model adopt, the counts), `versions.go`, `links_read.go`, `relink.go`, `listings.go`, `search.go`, `audit.go` (the log, and `FirstChangeSince` — its seek by a time), `seek.go` (the seek by a time: `seekByTime`, a binary search over a label's counter, each probe a hit of the `seq` index — no index of a time is in the contract), `querylog.go`, `tokens.go`, `tasks.go` (the claim, the renew, the release) beside the `task_*.go` (the leases' reads, the queue, the rank, the janitor, the notes), `episodes.go` beside the `episode_*.go` (the queue, the backlog vectors, the cites, the windows) — over `repo.go` (`Repo`, `New`, the errors), `types.go`, `page.go` (a native page), `write.go` (a native write request and its lanes), `decode.go` (nodes into Go), `lease.go` (the lease predicates), `props.go` (the graph's names that more than one family reads) and `doc.go` (the contract: the graph, the twelve rules). `UpsertConceptIf` is the one write under `WriteOptions` (the expected version, the lease rule, the audit row — `AuditRow` — and, with it, the chunks, the links, `derived_from`). | **The only package that reads or writes content, and the only one that builds a request.** No write seals: every value is stored as written. A write is one request whose audit row is its last entry; a page is a native read with one bound (doc.go). There is no transaction across requests and no lock: what needs several is a sequence, and its audit row says whether it completed. `unbounded.go` — the whole-label reads that stand (`WholeLabelReads`, a label and its reason), read by `capsa doctor` and by the service's diagnostics test; `missing_index.go` — the engine's `queries.missing_indexes`, line by line, read by the doctor too; a limit bounds a read only when it stands before the order, and the two listings (`ListBundles`, `ListTokens`) are bounded so. |
| `internal/store/search.go` | The two searches over one filter: `SearchVector` (the traversal bundle → concepts → chunks with a vector search) and `SearchFTS` — the word search, BM25 on the engine's index over a chunk's text: the query's text is a parameter and the engine's tokeniser splits it, so no syntax of ours reaches a query parser. | A chunk is indexed from its write: there is no vector to build and no backfill. The word search names no language (§0). A chunk is ranked in `vector` mode only when the configured model made its vector. |
| `internal/store/episodes.go`, `episode_*.go` | The `Episode` nodes: `episodes.go` the node itself (the write, the list); `episode_queue.go` the queue — the waiting episodes and the mark; `episode_vectors.go` the backlog vectors and the models that made them; `episode_cites.go` the `CITES` edges — written by the concept write (`WriteOptions.DerivedFrom`), only read here; `episode_window.go` the log between two times (`EpisodesInWindow`: its first row by the seek, every page on `seq`); `episode_log_window.go` the console's page inside a window (`EpisodeLogInWindow`: two seeks bound the counter's span, ONE read and the citations' between them, the filters Go's). | The backlog vector is temporary — removed at the mark — and none of it is content. A page inside a window is bounded by the counter between two seeks — it costs the window's width, not its distance from the head — and is complete only while the counter and the clock rise together (§6). |
| `internal/store/tasks.go`, `task_*.go` | The lease is four properties of a `Task` concept: the atomic claim (`tasks.go`: `ClaimTask`, one guarded request — the lane: an open task with no live lease, or one that ran out, on the server's clock) with `RenewTaskLease`, `ReleaseTaskLease`; `task_queue.go` the queue (`ClaimNextReadyTask`); `task_leases.go` the leases' reads (`ListHeldTasks`); `task_janitor.go` the janitor's `ExpireTaskLeases` (bounded by `limit` a call); `task_rank.go` the rank; `task_notes.go` the notes under a claim; `ListConceptsByType` for the task listing. | The server's clock decides when a lease has run out. A zombie task (in progress, no lease) is returned to every replica that reads it, and only the service's expected-version write lets one land. |
| `internal/adminui/` | The admin console at `/admin/`: a React application — the sources in `ui/`, the committed bundle in `static/` (what the binary embeds) — the application alone: the old page and its mount `/admin/legacy/` are gone; the design notes are `internal/adminui/DESIGN.md`. | The page is built with `npm run build` in `ui/` (Vite; Node v22): it writes `static/` and the hash of `ui/` beside it, and a test fails on a bundle that does not match its sources — so `go build` and CI need no Node, only a change to the page does. The CSP is what it was: no inline script, no inline style (React's styles go through the CSSOM, never a `style` attribute), no CDN, no source map; API strings are text nodes. |
| `internal/testdb/` | The tests' HelixDB: `New(t)` (a client of an empty graph with every index built), `Another(t, …)` (a second server), `Main(m)` — every package that uses it carries `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`. | One server per test binary, its graph emptied before every test: never `t.Parallel()` with it. Without `HELIX_URL`, `HELIX_BIN` or Docker a test skips — a skip is not a pass. |
| `config.go` | Every `CAPSA_*` setting: `Config`, `LoadConfig`, `Validate`, provider constructors, and `Config.NewClient()` with `Config.NewRepo(ctx, client)` — the door every process passes (`serve`, `mcp`, `import`, `index`…): the graph's indexes, built when missing, refused when one exists with another definition. | `queryInstructionOf` gives an unset `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` what the named model needs. The word search sets nothing: the tokeniser and the ranking are the engine's. `Config.NewService` builds the service for the server and for `capsa mcp` alike. |
| `server.go` | `Server`: routes (`/healthz`, `/readyz`, `/mcp`, `/api/admin`, `/api/v1`, `/admin/`, and `/` — 302 to the console from loopback), the line at start when the bind is not loopback's (`noteConsoleLoopback`), the relink pass at start (every bundle's links are made again once — a path created while the server was down gets its edges), the worker (the lease janitor always; the pending chunks and the waiting episodes when there is an embeddings provider). | |
| `okf/` | **Public** package: the OKF v0.3 consumer (bundle scan — `ScanBundleOptions.Exclude`, `exclude.go`: a name at any depth, a directory with its tree, no `!`, no `**` —, concept parsing, links, trust tier, the heading chunker), the Task vocabulary (`tasks.go`), the linter (`lint.go`, `lint_file.go`, `fix.go`) and `hygiene.go` (`HygieneOf`: the grouping of a bundle's hygiene — a pure function of a lint report and the concepts' facts (`FactsOf`); a directory and a stored bundle answer the same `HygieneSummary`). | Importable by other projects; may import nothing from `internal/`. An exported name is a commitment. |
| `skills/capsa-setup/` | The setup skill for agents. | Keep it in step with the CLI and the settings; every command in it must run. |
| `testdata/smoke/` | Three fictional OKF concepts for the smoke test. | |
| `docs/` | `benchmark.md` (the method and every figure the README quotes, each with its day and its conditions), `design.md`, `helixdb.md` (what was read and measured on the engine's image, with dates), `mcp.md` and `api.md` (the two contracts), `lint.md` (the linter and its rule table), `tasks.md` (the Task model and what is wired), `releases.md` (the distribution chain), `hardening.md`, `licenses/` (the licence texts that travel with the tree), `media/`. | Every figure the README quotes is held by `benchmark.md`, and a test pins it (`TestReadmeQuotesTheBenchmark`); no number is rounded anew. A number in a document is measured, and the document names its day. Nothing in the tree names a step, a lane or a run's report (rule 11). |
| `site/` | The landing page, published to svetlovtech.github.io/capsa by `.github/workflows/pages.yml`. | No inline scripts or styles. The fonts under `site/fonts/` are SIL OFL 1.1; their licence is in `docs/licenses/`. |
| `.goreleaser.yml`, `.github/workflows/release.yml`, `server.json` | The release chain: archives, Linux packages, the Scoop manifest and the Homebrew cask (committed back by GoReleaser), the GHCR image, the MCP Registry entry. `docs/releases.md` is the narrative. | One product name, one pitch line, the same asset names everywhere (the README's install table, the skill, the release notes). |

Dependency direction: `cmd/capsa` → `internal/{api,mcp,adminui}` → `internal/service`
→ `internal/store`. `okf/` is imported by `service` and imports nothing internal.

## 4. Recipes — the changes you will actually be asked for

**Add an MCP tool.** 1) `internal/mcp/schemas.go`: a schema constant — the tool's input as JSON Schema, `additionalProperties: false`, every property described, every bound written (`minimum`, `maximum`, `pattern`). 2) In the tool family's file (`tools.go`, `tasks.go`, `lint.go`): the `*gomcp.Tool` (its description is within 50 words, says what the tool does *not* do, and carries an example only where two arguments must go together — `TestCatalogRatchet` holds the cap and a ceiling per group set; `readOnly` only on reads — `okf_lint` is not one, since `fix: apply` writes), a typed input struct that mirrors the schema and an output struct (the SDK derives the `outputSchema` from it), and a handler `func (s *Server) x(ctx, *gomcp.CallToolRequest, in) (*gomcp.CallToolResult, out, error)`: first `tok, res := s.require(ctx, scope)` and `return res, out, nil` when it refuses; then the service; then `fail("tool", err)` for an error, `invalid("tool", …)` for arguments the schema could not refuse, `nil, out, nil` for the answer. 3) `server.go` `registerTools`: one `add(scopeBit, scope, group, tool.Name, func() { addTool(&order, sdk, tool, s.x) })` in the house order. 4) Tests in `server_test.go` (`newFixture`, `endpoint(t, token)`, `e.must(name, args)` for an answer, `e.fails(name, args)` for an `isError`), including a token without the scope and the listing (`mustNames`). 5) [docs/mcp.md](docs/mcp.md) §6, the README's "MCP tools" row, the row in `skills/capsa-setup/SKILL.md`, the CHANGELOG. A tool that outgrows the byte budget is fitted, never returned whole (`budget.go`); a page takes its cursor from `cursor.go`.

**Add a lint rule.** 1) The registry in `okf/lint.go` (`var registry`): one
`Rule{ID, Name, Severity, Section, Description}` in id order. An id is stable and
never reused: `OKF-E/W/I-nnn` cites the spec, `CAPSA-E/W/I-nnn` the Task
model or capsa's hygiene (`capsa: hygiene`). **An error is non-conformance only (§11.1), or a file that cannot be read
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
bundle). A concept goes through `UpsertConceptIf` under `WriteOptions` — the expected
version, the lease rule (`ExceptLeaseOf` with the calling token's id whenever the file
is a Task), the scope check before anything is written — and the store **records its
audit row as the request's last entry, under the same lane**: a refused write writes
no row, and a row that cannot be written takes the write back with it. There is no
transaction across requests and no lock (`InTx`, `LockBundle` and `ConceptForUpdate`
are gone): a write that needs several requests is a sequence — an import, a relink
pass, an indexer's pass — written unawaited with ONE awaited write at its end, and a
record of where it stopped (the import's audit row carries `complete: false` when a
run failed after it changed something; the prune runs only after every write
succeeded). A writer with no token of its own — the CLI's `systemToken`, an import —
holds no lease, so **any live lease** on the task refuses its write (`writeConcept`
sets that rule for it; an import passes it on every file, counts what it leaves as
`claimed_left` and exits 0); a token's write is refused by a lease of ANOTHER token,
ran out or not. The one
exception is the janitor, and it is no door: `ExpireTaskLeases` removes the lease
that ran out before the write, which then runs under the same rule.

**Add an admin API route.** The logic as a `service` method first; then
one line of the table in `internal/api/v1.go` `routes()` — `adminOnly(method, pattern,
handler)` for the admin API alone, or `both(method, pattern, scope, handler, &opDoc{…})`
when `/api/v1` has it too, behind the least scope that fits it — and `Register`
(`admin.go`) mounts the line where it belongs: under `/api/admin` behind the admin
scope automatically (through `bearer.WrapAdmin`: a bearer, or the session's cookie),
under `/api/v1` behind a bearer alone. A line `/api/v1` has changes the document:
`go test ./internal/api/ -run TestOpenAPIDocument -update-openapi`, its diff read
([docs/api.md](docs/api.md)). The login's three routes (`login.go`: `login`, `logout`, `me`) are the
one exception: outside the bearer, inside `bearer.LoopbackOnly`, and the login
under the origin check (`fromConsoleOrigin`) too — a new route of the console is
not. Respect the token's bundle restriction, which the code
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
`internal/adminui/ui/src/` — then `npm run build` in `internal/adminui/ui` and a
commit of `internal/adminui/static/` — if the page should show it.

**Change the schema.** The graph has no migration ledger: a label, a property or an
index is added to the contract in the package comment of `internal/helixdb/schema.go`
and to `Indexes(dim)` beside it, and `Ensure` builds a missing index at the next
start. A property that is absent is not there (never null), so a new one needs no
backfill: the code that reads it takes its absence as the default, and a test pins
that. An index that exists with another definition is refused, never dropped: that is
a person's decision, and `capsa doctor` names it.

**Add a property that holds content.** It is stored in plaintext, like every value,
and only `internal/store` reads or writes it: the decode of a node (`decode.go`) and
the one request that writes it. A test pins that no log line, no error and no answer
carries it.

**Change search.** The filter lives once: `store.Filter` and the one prefilter both
searches share in `internal/store/search.go` — the token's restriction is the start of
the traversal (`bundle_id is_in …`), tags go through `HAS_TAG` edges.
`TestTokenBundleRestrictionHoldsInEverySearchMode`
and the default exclusion of non-current concepts are not negotiable. The word search
names no language: its tokeniser and its ranking are the engine's (§0), and a
language's rule never enters the code — the opt-in `CAPSA_FTS_NORM` (§0) is the one
exception, off the path by default. Each search is one read request; its error
carries the server's code, never its message (rule 1). The vector search ranks a
chunk only when the configured model made its vector. Measure before
you claim: [the benchmark](docs/benchmark.md) is the method and the figures — measured
through the product (`memory_search`), never through a spike's own loader — and on one
corpus: no table mixes two stores, and the rows before the graph stand under their own
heading. **The graph's figures are there** — measured 2026-12-05: the
vectors 80.0 % R@5, 90.0 % with `rerank-3-lite`, the word search 58.6 % — and a number
for the graph is written only after it is measured on it. A new figure goes into it with
its day and its conditions, and the README quotes it from there (`TestReadmeQuotesTheBenchmark`). `capsa eval run` asks the
questions through the service — the call `memory_search` makes, in process — and
writes the JSON that `capsa eval compare` sets against the last run, exiting 1 on a
drop (README, "Measure"). The presets (`cheap`, `best`) are a table of the same document.

**Add a CLI command.** One file in `cmd/capsa/`, `newXCmd(c *cli)`, registered in
`newRootCmd` (`root.go`). Usage errors through `usagef` (exit 2); the server
through `c.service()` (opened once, its indexes ensured). Tests in the `*_test.go` of the
command's file: `runArgs(t, args...)` runs it the way `main` does and returns
the exit code and the output. README "CLI reference" and the skill.

**Add a dependency.** It runs in the binaries, so its licence travels with them:
`scripts/thirdparty.sh` lists every module the binary bundles with the licence
read from its root, and exits non-zero on a licence it does not recognise or a
`NOTICE` file that is not reproduced byte for byte under
`docs/licenses/notices/<module>/` (`docs/licenses/README.md` has the inventory
and the method). A licence the script has never seen gets a signature in the
script; a `NOTICE` file fails CI until the copy exists — the release ships
`docs/licenses/notices/**` and a generated `THIRD-PARTY.md`. The HelixDB
image's tag is the container's line (v0.0.N), not the engine's version: when
the tag moves, the release whose notes name it («Default the CLI to Docker
v0.0.N») is looked up, and the engine's version in the person-facing texts
(the README, CONTRIBUTING, the env template, the Dockerfile's comment,
`server.json`, the setup skill, the landing) moves in the same pull request.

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
(2026-12-02: `listOf`, `taskStatuses`, `ctxBG`). Then fmt, lint,
the suite with a server, smoke. **A merge is done when build, vet, lint and
the suite are green on the merged tree — not when its last conflict is
resolved.** A merge that breaks a gate is fixed before the next one; a commit
that does not belong is dropped, not repaired. **A worktree is removed only
when its agent's run has ended** — its final report is in, or the session list
says it is idle. A clean tree proves nothing about a running agent: it may be
minutes away from its first write.

## 5. Rules

1. **Never log content, query text or secrets.** Log identifiers (slug, path, token
   name) and counts. A token plaintext, concept bodies,
   chunk texts and search queries never reach a log line, an error or an HTTP body.
2. **Content is read and written only in `internal/store`**, and it is the only
   package that speaks to the graph; the service and the transports never do.
3. **Every search mode applies the token's bundle restriction** through
   `store.Filter.BundleIDs`, never in a branch that resolves a bundle name. On reads
   a foreign bundle answers 404 like an unknown one (`visible`); writes stay 403.
4. **Destructive mass operations need `--yes`** (or default to `--dry-run`):
   `capsa lint --fix` is the model — without `--yes` nothing is written and
   a file that would change makes it exit 1. `capsa import --prune` stays
   opt-in, and `--exclude` beside it needs `--yes` (an excluded path is not in the
   directory as capsa reads it, and prune would delete its concepts); `capsa
   export` refuses a non-empty directory without `--yes`.
5. **No write seals anything.** capsa stores plaintext; there is no key and no
   setting that takes one.
6. **The word search index is there before any search.** A chunk is in it from
   its write, and every process finds the graph's indexes built at its start
   (`Config.NewRepo` through `helixdb.Ensure`);
   anything that needs a chunk's words reads through the store.
7. **No LLM in retrieval; hybrid ranking is never the default.** A failing reranker
   falls back to the search order, never to an error.
8. **Tests come in kinds, and a test says its kind by what it calls — never by its
   name alone** (`TestLive*` is the one name that is a kind):
   - **Unit** — no server: the logic under an interface, `embed.NewFake` for the
     embeddings, `httptest` for an HTTP client. Nothing to start; a unit test never
     imports `internal/testdb`.
   - **With the test server** — `testdb.New(t)`, or `testdb.Another(t, …)` for a
     second one: an empty graph with every index built, on a server the test binary
     owns, emptied before every test — never `t.Parallel()` with it — and the
     package carries `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`.
     Without a server (§2) the test SKIPS, and a skip is not a pass.
   - **Live** — `TestLive*`, in `internal/helixdb` alone: what the *engine* does
     with a request (an index's semantics, a retry, a timestamp, the diagnostics).
     They need a server that is already running, named by `HELIX_URL`, and they are
     destructive on it — one empties the whole graph — so it is a throwaway. Where
     `HELIX_URL` is unset they skip, silently green: CI runs them in the `Live tests`
     job and fails on a skip.
   - **Over private material** — skip without it, on purpose (`TestX1KeptAnswers`:
     `X1_KEPT_DIR`, `X1_QUESTIONS`): the benchmark is private; such a test never
     runs on a runner and never carries the material.
   In every kind: `-race`, testify, table-driven; no network beyond the loopback
   a test's own server listens on; no timing a slow machine can break (a test that
   measures an interval — `TestAnUnawaitedSequenceEndsInOneInterval` — runs on a
   server of its own, with the interval it names, and bounds wide enough to say so
   in a comment); no randomness; a flaky test is rewritten or removed, never
   skipped. **A new test is
   a unit test unless what it checks is the server's answer**; the kinds are not
   mixed in one test — a test with the server does not also stub what the server
   would answer.
9. **Keep the docs in step** with every flag, variable, tool or route: README,
   `.env.example`, `skills/capsa-setup/SKILL.md`. Add a line under `[Unreleased]` in
   `CHANGELOG.md`.
10. **Commits**: Conventional Commits (`feat:`, `fix:`, `docs:`, `test:`); PRs need
    the CI workflow green.
11. **A decision worth re-reading is recorded outside the repository** — by the
    orchestrator, who keeps the work's record — **and the public repository says
    its why in the commit, the document and the test**: a direction taken or
    rejected, a rule added after an incident, a bug whose root cause the fix does
    not show. Nothing in the tree names a step, a lane or a run's report. A
    refactor that changes nothing observable is a commit, not a document.

## 6. Pitfalls

The messages an installer meets, each with its cause and its fix, are in
[docs/troubleshooting.md](docs/troubleshooting.md); the setup skill keeps the ten that come first.

- **A green `go test ./...` proves what ran, not what was skipped.** Without Docker,
  `HELIX_BIN` or `HELIX_URL` the server tests skip; the live tests skip wherever
  `HELIX_URL` is unset. Count them before calling a suite green, with the exit
  status of `go test` kept — never through a pipe, whose status is `grep`'s:
  `go test -race -json ./... > suite.json; echo "go test exit=$?"; grep -c
  '"Action":"skip"' suite.json`.
- `.env` in the working directory **wins over the environment** (`godotenv.Overload`);
  `ENV_FILE` names another file. A stale `.env` overrides your exported variables.
- `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` is read with `envInstruction`: an unset value is
  **what the named model needs** — Qwen's instruction for a model of the Qwen3-Embedding
  family, none for any other (`bge-m3` needs nothing set) — an explicitly empty value
  stays empty, and an explicit value is sent as written, its last space included.
  `.env.example` quotes the value on purpose: godotenv turns a `\n` into a newline only
  inside quotes.
- **There is no encryption**. Say wherever a text
  first mentions storage that capsa stores plaintext, and that no key and no
  setting takes one.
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
  is stored — the worker's passes end the same way.
- `capsa import` leaves a claimed task alone: a file that differs from a task a live
  lease sits on is not written, `--prune` does not delete it, and the count is
  `claimed_left` in the document, the paths on stderr, exit 0. An unchanged directory
  already differs from a claimed task — the claim rewrites the status.
- `capsa import --exclude` leaves what its patterns name out of the directory as capsa reads
  it: never linted, never stored, counted `excluded`. A concept of an excluded path that is
  already stored stays without `--prune`; with `--prune` the flag needs `--yes`, and it goes.
- `capsa doctor` has a `warn` status that leaves `ready` true and names what to run:
  a server that keeps every write in memory only (`storage`: all of it is lost when
  the server stops — give it `HELIX_DATA_DIR`, a volume), and what the server's own
  diagnostics report (`/v2/diagnostics`: a query without the index it wants —
  under `queries.missing_indexes`, a line whose label and property the
  contract indexes names what builds it, any other names nothing to run: the
  seek by a time needs no index). A
  server that does not answer, and an index that exists with another definition, are
  failures: `ready: false`.
- **The sidecar is taken by the identity that made it.** `capsa export --vectors` writes
  `.capsa/vectors.jsonl.gz` beside the files — the vectors the configured identity made, with the
  hashes of the bytes each was made from — and `capsa import` takes a record only where the identity
  is its own and both hashes equal the very bytes it stored; another model, recipe or width: skipped,
  and the chunks are pending as without it. A model switch is still `capsa index`.
- **A word is matched whole.** No prefix, no stemming; the engine's tokeniser
  splits an identifier at `_` and `-` and a word at an apostrophe
  (`backend_runet_ip` is three terms, not one — `backend` finds it), camelCase
  is not split, a run of Han or kana characters is one term; a question in one
  language does not find an answer written in another. And the index's
  statistics are the installation's: another bundle carrying the same words
  weighs a bundle's hits down (the restriction still holds). Neither is a bug
  to fix in the code.
- `capsa export` refuses a non-empty directory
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
- On the admin API four answers look alike and differ. **401**: no credentials, a
  session that ran out or belongs to a disabled user (its cookie is cleared), or a
  session cookie from outside loopback. **403**: a token without the scope, or a
  session cookie from another origin (`Sec-Fetch-Site` is neither `same-origin` nor
  `none`, and `Origin`'s host is not `Host`) — the session is left untouched, and the
  login route itself is under that check. **404**: `/admin/`, its files, the
  login's routes and the root to a peer that is not loopback — each one line at
  `warn` in the log (the peer's address and the route's name, at most one a
  minute), and one line at `info` at start when the bind is not loopback's; from
  loopback `/` answers 302 to `/admin/`. **429**: a login throttled — four
  failures of one login or one peer inside a minute, `Retry-After: 60`, the password
  not hashed. A bearer is exempt from the origin check, and `/mcp` reads no cookie:
  a request to `/mcp` with a cookie and no bearer is 401. Behind the operator's
  proxy every browser is one peer to the throttle (a trusted-proxy setting is the
  owner's to rule on).
- `skills` is a removed scope and a removed tool group: `capsa token create
  --scopes …,skills` and `CAPSA_TOOLS=…,skills` are refused as unknown, and the
  message says the scope or the group was removed. A token whose stored scopes
  still carry `skills` is not locked out — the gate ignores a scope that no
  longer exists. A stored `type: Skill` concept is an ordinary concept: read,
  searched, listed, exported and edited like any other; its files are served by
  nothing.
- A `verified` event that is added or changed takes `admin`, whatever path the write
  takes; a text that changes under a badge reads as unverified until a person confirms
  it again.
- `capsa mcp` needs `CAPSA_TOKEN`: exit 2 without it, exit 1 for a token that is
  not active. It carries the service's configuration (the reranker, the lease, the
  tool groups) because `Config.NewService` builds it, and it reads that configuration
  like every command: an entry names an env file through `ENV_FILE` and so never holds
  a secret of the configuration. The token is in the process's environment, which every child
  process reads — a stdio server gets the least token that suffices.
- **The vector indexes are the engine's**, built at every start with the provider's
  width and none without a provider. Their recall on the graph is **measured at one
  scale** — 5,758 chunks: 80.0 % R@5, the same 56 of the 70 answerable questions as
  the exact scan found ([the benchmark](docs/benchmark.md), 2026-12-05); another scale is not
  measured. The figures of the store before it (an exact scan under 100,000 chunks,
  93 % of the exact top-10 past them) are history, not a promise about the graph, and
  `CAPSA_VECTOR_EF_SEARCH` is no setting.
- A vector with no recorded model (made before the model was kept per chunk) **keeps being
  ranked**; it is pending, and `capsa stats` counts it as `stale_embeddings` until `capsa index` has made it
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
  are four groups on by default — `memory`, `consolidate`, `tasks`, `lint` — and
  `literal`, off by default, is the fifth; the `consolidate` one is on by default.
- `memory_changes` with no `since` is a **baseline at the head**: no changes, and
  `next_cursor` the head. A test that wants the history asks `since: 0`.
- A page through the seek is **not complete after the server's clock stepped
  back** — the read from the head was: a window of the episodes can miss a row
  whose time is inside it, one written just before the step or just after it,
  and a feed opened at a time skips a change written just before the step;
  the rows the read reaches are kept by their own time. The tests beside
  `internal/store/seek.go` and `episode_log_window.go` pin what it answers,
  and [docs/helixdb.md](docs/helixdb.md) §3 says it ("What the read assumes")
  under the ruling the seek stands on — the binary search, and no index.
- Over stdio a client sends `initialize` before any call: a `tools/list` sent first is
  refused as invalid during session initialization. Over HTTP the core is stateless.

## 7. Definition of done

Before you report a change: `golangci-lint fmt ./...` → `golangci-lint run ./...`
(0 issues) → `go vet ./...` → `go test -race ./...` with a server configured, the skips counted
   (§2) → `go build ./...`;
`make smoke` when the CLI, the server or the schema changed; `scripts/thirdparty.sh`
when `go.mod` changed; README, `.env.example` and the skill updated; a CHANGELOG
line; a Conventional Commit. CI (`.github/workflows/ci.yml`) runs the same list:
fmt, lint, vet, the suite with a server under `-race -shuffle`, the coverage gate
and the upload, build, smoke, the licences; a change under `.github/workflows/`
or in `dependabot.yml` passes the `Workflows` workflow too (actionlint, zizmor).

## 8. Roadmap — in this order

Details and measurements behind each item: `docs/design.md` ("Phases", "Decisions").

**Done** means on `main`; a reader of the README and design.md is right about it.
Nothing is in flight on 2026-12-07, at the release of 0.3.0 —
what follows the release is listed as *next*.

1. **The reranker's candidates** — done: the cross-encoder judges the best chunk of
   each of the first 20 concepts, not the first 20 chunks; measured through the
   product, 80 → 89 % R@5 with `rerank-3-lite`, and the bge-m3, pplx and
   Voyage arms ([the benchmark](docs/benchmark.md), "The store before the graph"). **The
   embedding recipe `v2` is shipped** (0.2.0): the concept's title goes before the
   chunk's text, it is the default (`CAPSA_EMBEDDINGS_RECIPE`, `service.RecipeV2`), and
   the recipe is a part of every chunk vector's identity beside the model's — a switch
   makes every stored chunk vector again (`capsa index`); an episode's backlog vector
   carries none. Measured through the product on the former
   default model, with no reranker: 88.6 % R@5 against 80.0 % for `v1`; the cross-encoder
   over `v2` measured 85.7 % — below it ([the benchmark](docs/benchmark.md), the recipes
   table); on the default model `v2` measures 84.3 % (the presets). **The reranker is
   not adopted** (the owner's decision of 2026-12-07): it stays opt-in and off by
   default.
2. **`memory_edit` and `memory_changes`** — done: the section edit with
   `expected_version` and `derived_from` (`internal/service/edit.go` with
   `write_options.go` and `derived_from.go`), the change feed
   over the audit log (`internal/service/changes.go`, §0's fourth fact),
   `expected_version` and `changed` on every write, `fields` on `memory_search` and
   `memory_list` ([docs/mcp.md](docs/mcp.md) §6).
3. **Embedding model identity** — done: the model recorded per chunk
   (a chunk's `embedding_model`), a vector of another known
   model never ranked and re-embedded by `capsa index` (§0's fifth fact); with it the
   query-vector cache and the fallback endpoint. The byte budget on answers, with `truncated`, is
   `CAPSA_MCP_MAX_RESULT_BYTES`.
4. **Files and assets**: content-addressed blobs (zstd), text
   extraction, upload through `internal/store`. A first piece was done — a skill
   as a folder, its files stored with the concept — and left with the Skill
   feature on 2026-12-06; nothing is built.
5. **Tasks** — done: `type: Task` concepts with `depends_on` edges and an atomic
   claim with a lease (`internal/service/task_*.go`, `internal/store/tasks.go`
   and its `task_*.go`, the janitor in `server.go`), the tools `task_list`,
   `task_claim` (which also renews), `task_create`, `task_update`, `task_note` (the
   journal under a claim), and the admin routes (`docs/tasks.md` §5). The lease
   invariant holds on every write path
   (`docs/tasks.md` §3).
6. **Skills** — left on 2026-12-06: built before anyone asked for it, the whole
   feature went — its four tools, its scope, its type and its rules, its files,
   its routes, its flags. It may return as the
   standard MCP extension of item 12, and nothing of the old implementation is
   kept for that. A stored `type: Skill` concept stays as an ordinary concept.
7. **The OKF linter** — done: 51 rules in `okf`, `capsa lint` with `--fix`, the
   service's `LintBundle`/`FixBundle`, the `okf_lint` tool and the admin routes
   (`docs/lint.md`).
8. **MCP revision 2026-07-28** — done on `main`: the official SDK
   (`github.com/modelcontextprotocol/go-sdk`), a stateless core — no sessions;
   `structuredContent` with an `outputSchema`; errors as `isError`;
   `tools/list` filtered by the token's scopes and by `CAPSA_TOOLS`; server
   instructions; a byte budget; eighteen tools in four groups. Not built, and not to be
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
    `memory_consolidate`; `internal/service/consolidate.go`);
    capsa calls no model. The second slice is not in 0.3.0 and has no
    version of its own yet: the restore route and reopening an episode
    (`memory_restore` — no tool restores a version today), and the built-in worker
    behind an opt-in `CAPSA_LLM_BASE_URL` — a second caller of the same service methods, and a write path that puts a generative
    model on the plaintext boundary: its paragraph goes into design.md §5,
    SECURITY.md and §0 **before any of its code**.
11. **No encryption**.
    capsa stores plaintext; the graph's protection is the documented one
    (a server on loopback or behind a proxy, an encrypted volume, encrypted
    backups), and no key and no setting takes one. Sealed search is not built
    either, and a return of the requirement for text closed to a DBA is a design of
    its own: its own document, its own commit, its own tests.
12. **Native loading, after 0.3.0**: Skills over MCP (`io.modelcontextprotocol/skills`) —
    if anyone asks for them — with
    the thin resource layer it needs, and `capsa skill install` into `.agents/skills/`.
    design.md §7's rejection of MCP resources is reversed *for the Skills extension
    only* when that work starts, with a commit that says why.
13. **Word search as BM25** — done: it is the engine's own index over a chunk's
    text. The numbers on record — 56 % R@5 through the product against the
    `tsvector` search's 24 % ([the benchmark](docs/benchmark.md), "The store before
    the graph") — were measured before the graph; **on the graph it finds 58.6 % R@5
    and MRR@10 0.419** (2026-12-05, the benchmark's "The search modes on the graph").
    Not built, and measured against before the graph: a hybrid with the vectors (a
    chunk-level RRF at 80 % against the vector order's 75.7 % on the default model of
    that day, `qwen3-embedding-8b`; on the graph the fusion is below the vectors — the
    benchmark) and matching the heading (57 % against 56 % — one question).
