# AGENTS.md — working on capsa

You are a coding agent in the capsa repository. Read this file before the first
edit. The long explanations are in [README.md](README.md) (the product and every
setting), [docs/design.md](docs/design.md) (why it is built this way) and
[SECURITY.md](SECURITY.md) (the threat model). The rules for people:
[CONTRIBUTING.md](CONTRIBUTING.md).

## 0. Before you start

- **Any Go work** (coding, review, debug, setup): load the `samber/cc-skills-golang@golang-how-to`
  skill first.
- **Installing capsa for a user**: follow [skills/capsa-setup/SKILL.md](skills/capsa-setup/SKILL.md),
  never an improvisation. The failures an installer meets: [docs/troubleshooting.md](docs/troubleshooting.md).
- **MCP work** (a tool, the transport, the server): load the `mcp-builder` skill
  and read the revision in force at
  https://modelcontextprotocol.io/specification/ — never the text you remember.
  The contract: [docs/mcp.md](docs/mcp.md).
- **UI and landing-page work** (`internal/adminui/`, `site/`): load the
  `frontend-design-deslop` skill. A change to `internal/adminui/ui/` is followed
  by `npm run build` there and a commit of `internal/adminui/static/`.
- **Anything that changes outside the repo** — an SDK's version, a spec
  revision, a provider's API, a GitHub action's major — is looked up, and the
  lookup date is written beside the claim. It is never recalled from memory.
- **A GitHub Action is pinned to its commit**, with its release beside it —
  `uses: owner/action@<commit> # vX.Y.Z` — and every `actions/checkout` sets
  `persist-credentials: false`: no workflow pushes with the checkout's token.
  Dependabot moves a pin. A new `uses:` is written pinned; the `Workflows`
  workflow (actionlint, zizmor) is red on one that is not.
- Nine facts about the model that code and docs must agree on:
  1. **capsa calls no model** — not in retrieval, not on a write. An agent
     stores while the session lives — `memory_store`, a draft when its place is
     unsure, a task through `task_create` — and capsa records; nothing waits for
     a later pass. **capsa is the store**: an agent writes a concept, a task and
     a task's note into it with its tools, and never a file to import later;
     `capsa import` is a way in once and `capsa export` a way out. `memory_store`
     is the tool for knowledge that must be found later, and its description
     says so.
  2. Retrieval is **the hybrid of the vector and the word search by default** —
     both legs asked at once under the one filter, fused by reciprocal rank at
     k = 60, one copy in `internal/service`; `memory_search` takes `mode`
     (`hybrid`, the default, `vector`, `word`). Without a provider, or when it
     fails, the word search answers alone and `fallback_reason` says why. The
     cross-encoder reranker (`internal/rerank`) is an opt-in second stage
     behind `CAPSA_RERANK_BASE_URL` — once configured, on for the words and off
     for the vectors and the hybrid (`CAPSA_RERANK_WORDS`,
     `CAPSA_RERANK_VECTOR`) — and judges the best chunk of each of the first
     twenty concepts, never the first twenty chunks
     ([the benchmark](docs/benchmark.md)). **No LLM call is
     in the retrieval path.** The word search is **a BM25 by pg_textsearch,
     under `simple`**: every chunk is in its index from its write (no vector, no
     backfill), the terms ORed. **The normalised words are on by default**
     (`CAPSA_FTS_NORM`): a chunk's heading and text are stored normalised — and,
     for a concept's first chunk alone, its title before them — lower
     case, `ё` → `е`, a Russian, an English, a French, a Spanish or an Arabic
     word reduced to its stem by the product's own stemmers, and a Latin
     identifier cut at its case boundaries and where a digit meets a letter
     (`memoryList` is `memory list`), and a run of Han characters cut into
     its overlapping pairs (`公共图书馆` is `公共 共图 图书 书馆`)
     — under an index of their own, and `store.SearchFTS` asks of it with a query
     made the same way. **While a chunk of the database waits for its words —
     written with the setting off, by the first rule, or by the rule before an
     upgrade that changed it — the search reads a chunk's text as written, so a
     stored base answers from its texts until the worker has given it its words
     page by page, and in that window the forms a stemmer joins are not found; `capsa
     index` makes them now**; the worker of `capsa serve` makes the waiting chunks'
     words, and nobody runs a command for it. The setting is the database's,
     alike on every process that writes into it: the store asks again at a
     search only while its last answer is that no chunk waits, so for up to
     thirty seconds a process with it on does not find, by the word search, a
     chunk a process with it off has written — then through its text until a
     pass has made its words; an answer that a chunk waits stands until this
     process asks again, and a process with no worker reads the
     text until it restarts, losing no hit. `0` is the word search over the
     text: no stemming, no prefix, a word matched whole, the heading not matched.
     **Its recall through the product on PostgreSQL is 60.0 % R@5 and MRR@10 0.427
     under the default (2026-12-12), and 52.9 % and 0.375 with
     `CAPSA_FTS_NORM=0` (2026-12-11)** — 75
     questions ([the benchmark](docs/benchmark.md)).
     **When the words find nothing, the nearest words answer** — in the hybrid,
     when neither leg does: the chunks nearest to the query by trigram
     similarity (`pg_trgm`, `word_similarity()` at 0.6) over the normalised
     words, at most twenty, and the answer is marked `fallback: "similar"`; a
     word is matched whole whenever the words find something. On the set of one
     word one letter off, the gold stands within five on 7.1 % where none did,
     against 12.9 % for the same terms spelled right (2026-12-12,
     [the benchmark](docs/benchmark.md)).
  3. `type: Task` carries a meaning in the domain layer (a lifecycle in the OKF
     `status` field, dependencies in `x-capsa-depends-on`, an addressee in
     `x-capsa-assign` — the login of an account of the installation: `task_list`
     by it over every bundle the token reads, `task_claim next` passing over
     another account's — and a lease on every claim). A task's status is
     outside `draft | stable | deprecated`, so it is not current knowledge:
     `memory_search` and the default `memory_list` never show it; `task_list`
     does. A claimed task is its holder's to write: no
     write path changes it but the holder's ([docs/tasks.md](docs/tasks.md) §3).
     A stored `type: Skill` concept is an ordinary one; the name `skills` (a
     scope, a tool group) is refused as removed, never silently.
  4. **The change feed is the audit log** (`memory_changes` reads it). **A write
     carries its audit row or not at all**: one request, the row its last entry
     under the same condition — a refused write writes no row, a request commits
     whole. The row's number is the greatest standing plus one, read under an
     advisory lock that lives to the commit (`nextAuditNumber`,
     `internal/store/postgres/audit_write.go`), so the feed cannot skip a
     change. The one best-effort row is a lint run's
     summary. A sequence of requests (an import, a relink pass) has no
     transaction across it: its audit row carries `complete: false` when the run
     failed after it changed something, and an import that changed nothing writes
     no row. A new write path records its row the same way.
  5. A chunk records the model that made its vector (`embedding_model`). A
     vector another *known* model made is never ranked: it is pending until the
     worker or `capsa index` makes it again. One made before the model was
     recorded keeps being ranked and is pending too (`stale_embeddings` in
     `capsa stats`). A model switch is `CAPSA_EMBEDDINGS_MODEL` changed and
     `capsa index` run, and nothing else.
  6. **No setting takes a key**: there is none to give. Tokens, the audit log
     and the query log have no export.
  7. **A concept's reads are counts of use: they rank nothing.** A show in a
     search's answer and a direct read at a door grow one row of `concept_reads`
     — counts and stamps, no text, no audit row — answered on `memory_get` and
     on a row of `memory_list`, which sorts and filters by them; no statement of
     a search names the table.
  8. **A plugin off is a feature gone, and its data stays.** A plugin
     (`internal/plugin`, a leaf: the registry) is keyed by its tool group: off,
     the group's tools are unknown (-32602), its routes (`.of(group)`) answer
     404 naming the plugin, its section leaves the rail and the worker's passes
     of it stand. Two sources say what is on — `CAPSA_PLUGINS` (set: the whole
     truth, 409 to the console) and the table of the console's rows — under the
     one rule, `plugin.Resolve`; a process holds the answer in memory, reads the
     table at the first ask and once a tick, never on a request. A task stays a
     concept ([docs/plugins.md](docs/plugins.md)).
 9. **A deleted concept is in the trash.** A delete hides a concept and takes
     nothing: `concepts.deleted_at` names the instant, and every read of the
     store stands under the one predicate `deleted_at IS NULL` — a concept in
     the trash answers `ErrNotFound` on every door and in every tool, as an
     unknown one, and in the searches an index orders its concept is read
     behind its chunk, so the index serves the order. Its row, its versions,
     its chunks and its links stay: `POST /bundles/{slug}/restore/{path}` on
     both HTTP doors brings it back, and a write of its path makes it live.
     The worker's `purge-trash` pass deletes for good a concept in the trash
     older than `CAPSA_TRASH_DAYS` (30 by default, 1 to 3650) — its chunks, its
     links and its versions with it, an audit row each, and the bytes of its
     asset leave the file store once no row of any database cites them — as a
     replaced file's and a deleted base's do at their door, and as the worker's
     `sweep-files` pass takes what a door left (`internal/service/files_release.go`);
     a concept a live lease sits on waits (`worker.go`, `internal/service/trash.go`).
     `memory_restore` brings one back before that.

## 1. What capsa is

A personal memory and knowledge base for AI agents — for one person or a small
team and their agents, not a service for many. OKF v0.3 markdown bundles (typed
concepts with YAML frontmatter and links) live in bases, in **PostgreSQL** —
PostgreSQL 17 with pgvector and pg_textsearch, that only capsa talks to: the home
is the database `CAPSA_DATABASE_URL` names and holds the installation, and a base
lives in the home or in a database of its own (`CAPSA_DATABASE_PER_BASE`, on by
default). The store's contract is
[docs/postgresql.md](docs/postgresql.md), and the schema's ledger is applied at
every start. Agents reach them over MCP —
Streamable HTTP at `/mcp` and stdio (`capsa mcp`), protocol revision
2026-07-28 — with bearer tokens that carry scopes (`read`, `write`, `admin`)
and, optionally, a restriction by base. What a token sees is the configured tool
groups (`CAPSA_TOOLS`) intersected with its scopes; no answer is larger than a
byte budget. Nothing is hosted but the database. The console: `capsa user add`
makes a user, `POST /api/admin/login` answers a session in an `HttpOnly` cookie
that **the admin API alone** reads (`/mcp` never reads a cookie; a test pins
it), and the console, its files and the routes of the login answer a loopback
peer under a loopback name in `Host` alone (404 from any other); `GET /metrics`,
the counts of the process as Prometheus reads them, answers the same peer alone. `capsa hub` is one door to several servers: `CAPSA_SERVERS_FILE` names them, a call names its server as `server`, and the hub carries it there alone and answers as that server answered ([docs/hub.md](docs/hub.md)); it opens no database and has no token of its own.

Request flow: agent → `internal/bearer` (token → scope; the session's cookie on
the admin API) → `internal/mcp` or `internal/api` (handlers, no logic) →
`internal/service` (domain logic; it never speaks to the database) →
`internal/store` (the contract: the types, the errors, the cursors, `Store`) →
`internal/store/postgres` (the one implementation, the only package that speaks
to the database) → PostgreSQL.

## 2. Commands

Run from the repo root. Tests come in four kinds (§5, rule 8). A skip is not a
pass: a list run without a server skips the tests that need one.

```bash
make setup                         # a fresh clone: the modules, the database image the compose file pins, the binary
go build ./... && go vet ./...
go test -race ./okf/ ./internal/embed/ ./internal/rerank/ ./internal/httpx/ ./internal/adminui/ ./internal/mcp/hub/   # the unit packages: no server
go test -race ./internal/mcp/                # with the test server: its TestMain (internal/mcp/main_test.go) hands the run to testdb, which starts a PostgreSQL per test binary — from DATABASE_URL, PG_BIN or PG_IMAGE; without one its tests skip
go test -race ./...                         # unit + server tests. testdb starts a PostgreSQL per test binary — from DATABASE_URL, PG_BIN or PG_IMAGE (Docker); without one they skip
go test -race -count=1 -p 1 ./internal/store/postgres/  # the tests on PostgreSQL: testdb starts a server from DATABASE_URL, PG_BIN or PG_IMAGE; without one they skip (docs/postgresql.md §2)
go test -race -count=1 -p 1 ./internal/store/ ./internal/store/postgres/ ./internal/store/storetest/ ./internal/testdb/   # the store's suite: one of PG_IMAGE, PG_BIN, DATABASE_URL names the server; without one nothing skips, and a skip is not a pass
go test -race -count=1 -p 1 ./internal/store/postgres/ -run TestSuiteSearch -v   # one family of the store's suite over the PostgreSQL store
make cover                                  # the suite with a profile
golangci-lint run ./...                     # the CI gate (.golangci.yml; from the repo root)
golangci-lint fmt ./...                     # gofmt + goimports
make smoke                                  # end-to-end: build, doctor, serve, import, MCP search, export
go run ./cmd/capsa lint --dir testdata/smoke # the linter over a directory; no server, exit 0
go run ./cmd/capsa lint --rules              # the registry: 64 ids with their severity
CAPSA_SERVERS_FILE=servers.json go run ./cmd/capsa hub   # several servers behind one door: a call names its server
CAPSA_SERVERS_FILE=servers.json go run ./cmd/capsa hub --check   # one JSON object a server: reached, token
CAPSA_SERVER_URL=http://127.0.0.1:8116 CAPSA_TOKEN=sk-capsa-… go run ./cmd/capsa mcp   # the bridge: stdio carried to that server's /mcp, as that token
scripts/thirdparty.sh                        # every module the binary bundles, with its licence
```

`scripts/smoke.sh` takes `CAPSA_BIN` and optionally `SMOKE_DATABASE_URL` (a
database used as it is — nothing in it is emptied, so no bundle of it may be
named `smoke` or `harbor`; without it a throwaway container of the pinned image
is started). By hand, with a database named in `CAPSA_DATABASE_URL`
(`docker compose up -d` starts the compose file's, once the shell or the clone's `.env` carries `CAPSA_DATABASE_PASSWORD` — the file refuses to start without it; `capsa init --docker` writes one):

```bash
CAPSA_DATABASE_URL=postgres://…/capsa go run ./cmd/capsa doctor --fix
CAPSA_DATABASE_URL=postgres://…/capsa CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1 CAPSA_EMBEDDINGS_MODEL=bge-m3 CAPSA_EMBEDDINGS_QUERY_INSTRUCTION= go run ./cmd/capsa serve
go run ./cmd/capsa import --dir testdata/smoke --slug smoke
```

Every setting is a `CAPSA_*` variable; `.env.example` documents them all.

## 3. Where things live

| Path | What | Rules |
|---|---|---|
| `cmd/capsa/` | The Cobra CLI, one file per command: `main.go` (exit codes), `root.go` (config, lazy service), `serve.go` (`serve`, `ready`), `serve_start.go` (`serve start`, `serve stop`, under `serve`: the server of this home in a session of its own — started and waited until it answers, stopped and waited for its end), `doctor.go`, `user.go` (`user add`, `list`, `passwd`, `role`, `bundles`, `disable`, `enable`), `token.go` (`token create`, `list`, `revoke`; a revoke frees the name for the next token, the node keeps it as `called`; `--client` prints a client's entry over `--transport http\|stdio` — opencode, claude-code, codex — and `--apply` runs it; over `stdio` the entry is the bridge's, the one `capsa init` writes: `CAPSA_SERVER_URL`, `CAPSA_TOKEN` and `CAPSA_DATABASE_URL` empty, no `ENV_FILE`; `--hub NAME` prints beside the token a server's line for the hub's file — the name, the base address and the variable to set the token to — checked by the file's own rules before the token is made, and never beside `--client` or `--transport`; `--webhook URL` names a token's webhook — the rule of the address is the service's, and the secret is shown the once), `bundle.go` (`import` with `--exclude`, `--prune` and `--dry-run` — the import read as a plan, `internal/service/import_dry.go`, nothing written —, `export` — `--vectors` adds the sidecar, taken by an import of the same identity —, `index`, `stats`), `init.go` (`init`: the env file first, `0600`; a usage error before anything is written; a failed step leaves what stands), `hook.go` (`hook session-start`, `hook pre-compact` — with `--summary`, the instruction for a compaction summary; both fail open), `backup.go` (`backup` with `--out` and `--yes`, `restore FILE`: into empty databases alone — every database through the store's own package, never a service; both span the home, every database the configuration names and every base's database the registry names — a base's database the server lacks is made from the template before anything is loaded), `migrate.go` (`migrate-bases` with `--slug`, `--dry-run` and `--yes`: the home's bases of an older installation move into a database each, one at a time, through `(*Service).MigrateBases`; a dry run without `--yes`; refused while `CAPSA_DATABASE_PER_BASE` is off), `mcp.go` (`mcp`: the bridge — the stdio binding carried to the server `CAPSA_SERVER_URL` names, as the token in `CAPSA_TOKEN`; the process's environment names the server first, else an env file — with the environment's, no file overrides the two values and a database that an env file names is no second door —, a server not named anywhere is a usage error, a database named alone or nothing at all alike, and a database named too is refused, one door at a time — `internal/mcp/hub/bridge.go`, on the SDK's client transport, every message as it came and one `ping` before stdin is read), `hub.go` (`hub`: the door of the servers `CAPSA_SERVERS_FILE` names — one to sixteen, each with the token of the variable its `token_env` names, never in the file; the file is read as the bridge finds its server; a call carries `server`, taken out before it is posted, and the server's answer is written as it came; `--check` asks each server and prints one JSON object a server; [docs/hub.md](docs/hub.md)), `transfer.go` (the client of the API's two operations that carry a bundle: the door read as `capsa mcp` reads it — the environment's server before any file, else an env file's — `import` and `export` walk through `/api/v1` — the directory streamed from the walk as the route's archive, an export's archive unpacked through an `os.Root` and written with the service's own writes, `internal/service/export_files.go`; the same flags, the same document, the same exit codes), `plugin.go` (`plugin`: `list` prints the plugins' statuses, and `on ID` and `off ID` turn one and print its status — the console's switches from the command line, through the service; no flag, no door to a server; the audit actor `cli:plugin`), `get.go` (`get BUNDLE PATH...`: the current file of each path on stdout, one after another under a line naming each — the one command whose stdout is content by design; `--section`, `--limit-bytes`, `--frontmatter=false`, `--json` the same reads as one array; read as the token in `CAPSA_TOKEN`, where the database is, as `capsa hook` reads; a path not found is exit 1 with the others printed), `example.go` (`example`: writes a small OKF bundle to try capsa with), `eval.go` (`eval`: `score`, `compare`, `run` — retrieval measured through the product: `run` asks a question set of the search and scores the answers, `score` scores a kept answer, `compare` sets one scored document against another, with a gate), `watch.go` (`watch`: a client of a server, as `capsa import` is — a folder's Markdown goes to the server's store as the folder changes). | Flags take two dashes plus a one-letter shorthand (`StringVarP`/`BoolVarP`). No `os.Exit` inside a command — return errors. JSON on stdout (`printJSON`), diagnostics on stderr. Commands never speak to the database: `c.service()`. `user add`: the password twice from the tty, or `--password-stdin` — never a flag, never an output; no token of its own, the audit actor `cli:user`. `--client`'s shape is looked up anew the day it is written. `cli.load` makes the process's meter (`Config.Meter`), `cli.wire` binds it to the repository and `cli.close` flushes it at the command's end — `capsa mcp`'s too. |
| `cmd/capsa/lint.go` | `capsa lint`: `--dir PATH` or `--slug SLUG`, `--format text\|json\|sarif`, `--rules`, `--exclude PATTERN`, `--strict`, `--fix` with `--yes`. A lint that is not a fix prints the bundle's hygiene (`okf.HygieneOf`). | Usage errors through `usagef` before any configuration is read. A directory needs no configuration; a stored bundle goes through `c.service()` and writes as `cli:lint`. `--fix` without `--yes` is a dry run that exits 1 when something would change. The fixes are line edits by `okf.ApplyFixes`; nothing is re-marshalled. |
| `cmd/capsa/config.go` | `capsa config`: `show` (secrets masked, no server), `export --out FILE [--redact] [--format env\|json] [--force]`, `check`. The shared keys live once in `configSettings`; the table is its rows, read whole by `show` and by `export`, and a list of named databases is one key (`dsnList`), masked entry by entry. | Usage errors through `usagef` first. Secrets never reach stdout: without `--redact`, `--out` is required. The user information of an address is masked wherever capsa quotes it, by `httpx.MaskUserInfo`: under `***` in `show`, under `<password>` in a redacted export, which names the setting as one to put back. |
| `internal/api/` | Admin REST handlers under `/api/admin`, the HTTP API for automations under `/api/v1` (`v1.go`: the routes and the index; `openapi.go`: [docs/api.md](docs/api.md)), the login's three routes (`login.go`: `POST /login`, `POST /logout`, `GET /me`). One file per resource — `bundles.go`, `concepts.go`, `search.go`, `curator.go` (the curator's two writes of the admin API alone: `verifyConcept`, a document confirmed current; `mergeConcept`) — the route takes the excluded paths, the source and the generated range as the tool does (`pathAndSource`, `generatedRange`) —, `status.go`, `usage.go` (`GET /api/admin/usage`: the providers' use over the days asked — whole-installation data, 403 to a restricted token), `update.go`, `tokens.go`, `lint.go`, `hygiene.go`, `tasks.go`, `transfer.go` (a bundle's import and export as a tar archive in gzip: `POST …/import` unpacks the body into a private temporary directory and runs the local import; `GET …/export` streams it), `files.go` (the Document's door: a file in as the whole body, its source back by its hash), `assets.go` (a file uploaded as an asset, and its read door: the row by the concept's path, the bytes with `content=1`), `users.go` (the six routes of the users, `adminOnly`), `owner.go` (the six lines of an owner of a base, `consoleOnly(…).byOwner()`, and the door `owning`), `hooks.go` (Dropbox's webhook — `GET` and `POST /api/v1/hooks/dropbox`, the table's open class `openRoute`: no bearer, no session, not loopback-only, the one routes of the API a caller without a token reaches; the signature under a connection's secret is the credential, and `gates` mounts an open line behind no gate) — mounted by `admin.go` (`Register`, `wholeInstallation`, `existingBundle`); `keys.go` holds the repeated strings. A route is a line of `routes()` in one of four classes: `adminOnly` (the admin API alone), `both` (both doors), `consoleOnly` — a line of the console alone: under `/api/admin`, behind its scope for a session through `bearer.WrapAdminAs`, on `/api/v1` never and in its document never — and `openRoute`, a line a provider calls: on `/api/v1` alone, behind no gate, with no `security` in its document. A plugin's rows are its package's — built for the door through `Routes` (`routes_seam.go`: `Route`, `OnBoth`, `OnConsole`, `Doc`, `Query`) and joined at their place in the table by `extensionRoutes`: the tasks' eighteen (`internal/ext/tasks/routes.go`). | Routes only; logic in `service`. The document is generated and never edited (`TestOpenAPIDocument`). The login's routes are outside the bearer, mounted through `bearer.MountLoopbackOnly` (`loopback.go`), and the login is under the origin check too. |
| `internal/bearer/` | The one auth gate: `Wrap(tokens, scope, next)` and `WrapAdminAs(tokens, console, scope, sessionScope, next)` — the agent tokens and the console's login, two unexported interfaces (`bearer.go`); `MountLoopbackOnly`, `LoopbackRoutes` (the seven loopback-only routes, each with a method-less twin of its pattern), `refusalLog` (`loopback.go`), `SetSessionCookie`, `peer`, `loopbackHost`, `LoopbackName` (`gate.go`); `ClientAddr` (`trusted.go`), the client's address behind a proxy named in `CAPSA_TRUSTED_PROXIES`, for the key of the login's throttle alone. | MCP and admin API both go through it; never authenticate elsewhere. `/mcp` keeps `Wrap` and reads no cookie (`internal/mcp/cookie_test.go`). A session's cookie is admitted on the admin API alone, from the console's own origin and from loopback (the TCP peer — never a header). A bearer is exempt from the origin check; a session carries the `admin` scope alone and no restriction. A refusal is one line a minute for each kind, by the peer and by the name, at `warn`: the peer's address and the route's name. The loopback-only routes answer a loopback peer under a loopback name in `Host` alone (`loopbackHost`): another name gets the mux's own 404. |
| `internal/embed/` | `Provider` (`Embed`, `Dim`, `Name`), the OpenAI-compatible client (batches of 64 texts, `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`, three attempts on what can change), `cache.go` (`NewCached`: the query vectors, keyed by the model's name — it holds vectors, never answers), `failover.go` (the same-model mirror), `image.go` (`ImageEmbedder`: a picture's vector by `EmbedImage`, declared by the model's name and asked of a `Provider` through `ImageEmbedderOf`; batches under the model's count and byte bounds, the packed int8 answer decoded), `internal/embed/embedtest` (`embedtest.NewFake(dim)`: the test double, of which the package's own tests keep a copy, since a test of the package cannot import it); every HTTP exchange is reported to the meter once it has returned (`OpenAIConfig.Report`). | The fallback is sent the first endpoint's model name, dimensions and prefixes, under its own key: a mirror of another model shows as vectors of the wrong identity, which the per-chunk record refuses. |
| `internal/filestore/` | The file store of a bundle's assets: `Store` (`Put`, `Open`, `Stat`, `Delete`) and `Local`, a directory under `CAPSA_FILES_DIR` — content-addressed `<dir>/<aa>/<bb>/<sha256>`, written to a temporary name in the same directory and renamed, through an `os.Root`; and `S3` (`s3.go`, `Open`, `Check`, `Options`): the one bucket `CAPSA_S3_BUCKET` names — the object under `aa/bb/<sha256>` through the AWS SDK for Go v2's `service/s3` alone, the credentials the two settings and no chain of the SDK's; `Open` answers the store by the settings, one an installation: the bucket, else the directory, both refused by name, neither `ErrNoStore`. | A leaf: nothing of a request reaches a path — the name is the hash and nothing else (`store.ErrBlobInvalid` before a path is made); a `Put` of a hash the store holds writes nothing; a stream over `CAPSA_FILE_MAX_MB`, or not what its hash names, is refused whole and nothing stays — on S3 before anything is sent to the bucket, and under its hash as its checksum too; the service's message never leaves the package — a `callError` is the call and the status. A Document's source is not here: its bytes stay in the database (`blobs`). The store's protection is the host's — a directory's permissions, a bucket's policy on S3 ([docs/hardening.md](docs/hardening.md)). |
| `internal/source/` | The sources — a provider's folder followed ([docs/files.md](docs/files.md) §3): the one interface `Source` (`Changes` behind a cursor, `Fetch` by a ref), the envelope of a listing's cursor (`WrapListing`, `UnwrapListing`: the pages of a listing — a first pass's, or the one an invalidated cursor starts again inside the same call — answer theirs in it; a cursor without it is the source's own), `Registry` (the providers by name), `Options.Takes` (the connection's mime types) and `RefreshGrant` (the refresh grant at a token endpoint: the access token in memory for its lifetime — the one step the providers share), `NewClient` (the client a source talks by: the default transport's clone, thirty seconds for the headers, no `Client.Timeout` — a body is bounded by its context alone, for a file that needed longer was cut at the read door), `gdrive/` over the `changes` collection with its fake `gdrivetest`, and `dropbox/` over `list_folder` and `list_folder/continue` with its fake `dropboxtest`, and `yandex/` over the folder's listing by the modified time — polled, no webhook — with its fake `yandextest`. A provider with a webhook stands an `Inbox` beside its `Source` — `Account`, `Verify`, `Accounts` — as Dropbox does: a notification's body names accounts alone, and its `X-Dropbox-Signature` is the HMAC-SHA256 of the body under the application's secret. | A leaf: the standard library and its HTTP client alone — no store, no service. A source's error carries a status alone — never a body, a credential or a file's name; the client talks to the provider's documented hosts alone. The bytes are fetched on demand at the read door (`service.OpenAsset`), never in the pass. |
| `internal/feedsignal/` | The change feed's wake: `New()`, `(*Signal).Ping()`, `(*Signal).Wake()`. | A leaf: the repository pings it after a write (`repo.SetWake`) and the event streams' reader waits on it. A wake says that something changed and never what — the rows are read from the feed. A nil `Signal` is nobody's: `Ping` does nothing, `Wake` never yields. |
| `sdk/` | The contract between the core and its plugins ([docs/plugins-contract.md](docs/plugins-contract.md)): `Extension` (one required method, `Rules`), `Hosted` (the Host handed after construction), `Host` (the seven offers — `Put`, `BundleFor`, `FilterFor`, `Audit`, `Embed`, `Wake`, `Fit` — each with its invariant), `TypeRule`, and the types that cross (`Caller`, `Bundle`, `Filter`, `WriteOptions`, `WriteResult`, `Detail`, `AuditRow`, `Embedder`); `compat_test.go` is the compatibility file. | It imports `okf` and the standard library alone — a test holds it to that — and no `go.mod` of its own: versioned with the binary, no tag. A type that crosses is grown, never reshaped; the contract grows through optional interfaces declared by the doors (`ToolGroup` in `internal/mcp`, `Passes` in `internal/worker`, `Routes` in `internal/api`, `Settings` in the registry), never by a method of `Extension`. A name added to the sdk is named in the compatibility file in the same pull request (`TestTheCompatibilityFileNamesTheContract`). |
| `sdk/sdctest/` | The conformance suite of the contract (§3 of the contract's page): a fake `Host` (bundles, versions, the leases of the leased types, the audit rows, the byte budget) and a fake `Extension`; `Conform(t, ext)` — checks 2–6 and 9 against the fake, a plugin's own test; `Run(t, Checks{Host, Log, Bundle, Leased, Budget, SeatLease})` — checks 3–6 over any `Host`, the core's over its service; `Rules`, `NoTextInLog`. | A test helper: it imports the sdk, `okf` and testify. The fake models the contract and nothing of the core beyond it; the core's `TestBuiltInsConform` reads 1–2 over `plugin.All` and runs every registered extension through `Conform`; the checks 7 and 8 are the doors' tests. |
| `internal/plugin/` | The registry of the plugins — features the process can run without: `Info` (`ID`, `Title`, `Summary`, `Default`, `Group`, `Section`), `All`, `Tasks`, `Lookup`, `OfGroup`, `Parse` (`CAPSA_PLUGINS`), `ParseGroups` (`CAPSA_TOOLS` and a token's groups), `GroupNames` (every name a group list may hold: the built-ins', `core`, `literal` and the group of every registered plugin — the service's `TokenGroups` is this list, and every door that reads a group list reads it), `DefaultGroups` (the default selection: the built-ins on by default and the group of a plugin whose `Default` is true) and `Resolve`, the rule of a plugin's state, pure; `entry` (`Info` and its `Ext`, set by `Attach` — the composition root's call, which replaces and never appends), `Register`/`Unregister`, `Extension`, `Rules` (the type rules of every registered extension, kept from the start), and `Settings`/`Setting` — declared only. | A leaf: it imports the sdk and nothing else of capsa's, so the configuration, the service and the transports read one registry. An id is stable and lower case. |
| `internal/httpx/` | JSON/error writers (`{"detail": ...}`), `StatusError`, query parsers; `TrustedProxies` and its parser `ParseTrustedProxies` (`trusted.go`): the list of IP addresses and CIDR ranges that `CAPSA_TRUSTED_PROXIES` and `CAPSA_FETCH_ALLOW` are written as — the login's throttle (`ClientAddr` in `internal/bearer`) and the fetch's allow-list (`internal/fetch`) read it from here, so a client of the network imports no gate. `MaskUserInfo` (`mask.go`): the one function that masks the user information of an address — the user name and the password alike — under a mark; every door that quotes an address calls it (`capsa config`'s `show`, `export` and `check`, the doctor's report, a refusal of the reranker's address, the installer's summary, `Database.String`). | |
| `internal/worker/` | The worker's door — the model of `internal/mcp/door.go`: `Pass` (the row of the worker's list: `Name`, `Plugin`, `Stamp`, `Bound`, `Run` and `Place`), `Place` (`Head` — the janitors' block, before every core row; `Start` — the first tick alone, between the relink and the notice; `Tail`, the zero value — after the core's rows), `Due` and `Interval`, the three constructors — `NewJanitor`, `NewStartPass`, `NewPass`, none taking a plugin's id —, `Passes` (`Passes(door Door) []Pass`: the rows are built at every call for the door given) and `Door` (`Service`, `Log`, `Failed`, `Stopped`, `Silenced` — the root's three helpers behind it, unchanged). | A leaf: it imports `internal/service` and the standard library alone — the root imports the plugins, so a root's wrapper would be a name no plugin can spell; a test holds it to that. The root (`worker.go`) keeps `workerPass` and `Pass` as aliases of the leaf's row, joins the rows by their `Place` and sets each row's `Plugin` from the registry's entry; nothing is sorted. |
| `internal/mcp/` | The MCP server: `schemas.go` (every input schema: `additionalProperties: false`, every property described), one file per tool family — the definitions of twelve tools with their annotations in `tools.go` (with the names the answers share, the bounds and refusals of `where`, and `memory_whoami`, whose types and handler stay there: the server reads `effective`), their handlers in the family's file: `tools_search.go` (`memory_search`), `tools_get.go` (`memory_get`), `tools_list.go` (`memory_list`), `links.go` (`memory_links`), `tools_write.go` (`memory_store`, `memory_edit`, `memory_deprecate`, `memory_restore`, `memory_move`, `memory_merge` — one family: they share `writeOptions` and the linter's answer), `tools_changes.go` (`memory_changes`); `context.go` (`memory_context`), `door.go` (`Door`: the needs of a handler at the door that mounts it — a plugin's rows are built with it), `lint.go` (`okf_lint`, and the lint family's counts and refusals: `lintCounts`, `lintErrors`, `lintRefusal`, `findingLines`, `plural`), `health.go`, `attach.go` (`memory_attach`), `files.go` (`memory_file`), `literal.go` (`memory_grep`, off by default), `tools_table.go` (the table a catalog is registered from: one row a tool — its group, the core flag, its scope's bit and its registration; `registerTools` walks it, an extension's rows after the built-ins'), and `stdio.go` (the stdio bindings' names, kept at the door over `internal/mcp/hub/`: a type an alias, the error a var of the same value, the functions vars over the hub's) beside `errors.go` (`require`, `fail`), `budget.go`, `cursor.go`, `server.go`, and the Events extension over the change feed — `events.go` (`events/list`, `events/poll`), `events_reader.go` (the one reader of the feed), `events_stream.go` (`events/stream`, on `/mcp` alone). | An output struct is the tool's output schema — the SDK derives it. The instructions are the agreement (`server.go`): nine rules every client reads (eight to a token without the task tools, seven to a read token), a rule that names a tool only to a scope set whose catalog has it (the task's needs `task_create`, the store's `memory_store`), and the file of `CAPSA_INSTRUCTIONS_FILE` stands after it, never in its place. [docs/mcp.md](docs/mcp.md) is the contract; §4 is the recipe. A frame carries identifiers only, and a stream's token is looked up again before every delivery (§6a). |
| `internal/mcp/hub/` | The stdio bindings over one loop, package `hub`: `hub.go`, `hub_fan.go`, `hub_page.go`, `hub_file.go` — `capsa hub`, several servers behind one door: the bridge's loop over a connection to each, a call routed by `server` and the catalog as the union ([docs/hub.md](docs/hub.md)) — and `bridge.go`, the bridge of `capsa mcp` (one server), whose `*bridge` takes two methods in `hub.go` (`neverLeftOf`, `takeCall`); `shared.go` declares what the door keeps by name (`DefaultMaxResultBytes`, the three headers of who is working, `FitRowsTo`). | It names no package of `internal/mcp` (the direction is `internal/mcp` → `internal/mcp/hub`): the SDK's `jsonrpc` and `mcp`, the standard library, `sdk` and `service`'s `Caller` alone. It opens no database and has no token of its own — a token is handed to it by the caller, `cmd/capsa` alone reading the environment — and nothing of the protocol reaches its logger. The door and `cmd/capsa` read it through `internal/mcp/stdio.go`, under the names they always did; its tests need no server. |
| `internal/ext/tasks/` | The Tasks plugin, compiled in: `tasks.go` (`Plugin`: its `Rules()` — the Task's rule — and `Tools(door mcp.Door)`, the plugin's five rows through `mcp.ToolGroup`, and the assertions of `api.Routes` and `worker.Passes`), `routes.go` (its eighteen rows behind `api.Routes` — thirteen `OnBoth`, five `OnConsole` — naming the door's handlers, which stay `internal/api`'s until the handlers' move), `passes.go` (its two rows of the worker's list — the lease janitor in the janitors' block, the ranks' fill at the start — behind `worker.Passes`, built for the door that joins them), `tools.go` (the five handlers and their types, methods of one `tools` a mount, over the service), `context.go` (a claim's context), `schemas.go`. | It imports the sdk, `okf`, the door (`internal/mcp`), the routes' door (`internal/api`), the worker's door (`internal/worker`), the store's types, the SDK a handler's signature is written in and — while the domain stands there — `internal/service`; never a sibling plugin, and never the store's task family but through the service (`TestTheTasksPluginImportsAloneWhatItsContractAllows`). The handlers' text, the descriptions and the schemas' bytes are the MCP contract (`TestCatalogKeptBytes`): a moved line is the same line. |
| `internal/updatecheck/` | The release check: `New(current, on, …)`, `(*Checker).Check`, `.latest`, `.State`, `.Run`, `newer`, `RetryAfter`. | The one call capsa makes on its own to a third party: one GET of GitHub's latest release, no token, no body, the running version in the `User-Agent`. `capsa serve` alone runs its schedule (a minute after the start, then once a day); never `capsa mcp`, never a test — a Config built by hand is off, and a test sets the clock, the client and the address. A failure is a class (`timeout`, `unreachable`, `status`, `shape`), never an error to a user and never a line above `debug`. |
| `internal/rerank/` | The optional cross-encoder stage: `APIForHost`. | Off unless `CAPSA_RERANK_BASE_URL` is set, then on for the words and off for the vectors (`CAPSA_RERANK_WORDS`, `CAPSA_RERANK_VECTOR`); one call is bounded by `CAPSA_RERANK_TIMEOUT_SECONDS` (30 s); a failure falls back to the search order. Every HTTP exchange is reported to the meter once it has returned (`Config.Report`). |
| `internal/usage/` | `Call`, `role`, `kind`, `Reporter`, `Send`, `HostOf`; the `Meter` (`meter.go`: `NewMeter`, `Bind`, `Report`, `Flush`, `Close`, `Held`). | One call per HTTP exchange, reported by the client that sent it once it has returned: a batch split in two is two, a retried request's failure is a call that failed, the fallback's is on its own host, and a cached query sends nothing and counts nothing. The endpoint's host alone — never the user info of an address. The tokens are the provider's own: a call whose answer reports none is counted under `no_usage` and adds none. The meter holds its deltas and grows the rows in one unawaited request ten seconds after its last flush, and once more before the process ends; a failed flush is held again and is one log line of counts. `Config.Meter` is made once per process in `cli.load`; a `Config` built by hand has none and counts nothing. |
| `internal/service/` | Domain logic: a concept's reads (`reads.go`: `Reads`, `ListConceptsByReads`, `shownBatches` — counts of use, ranked by none), an asset's read (`assets_read.go`: `GetAsset` by the concept's path, `OpenAsset` by the hash alone, `AssetURL`), a file's bytes leaving the store (`files_release.go`: `releaseFiles` after a door freed a hash, `SweepFiles` — the worker's `sweep-files` pass; a hash is asked of every database before the file store's `Delete`, and a blob put within the hour is never taken), a picture's embedding (`index_images.go`: the pictures' step of `IndexPass`, a page after the texts' - judged by the capability, the type, the size and the bytes; the reason in the row's `unembedded`), import/export (`export_files.go` gives the client of the HTTP API the export's directory rule and writes), put/deprecate (`near.go`: `NearOf`), a token's webhook (`webhook.go`: the rule of the address, the secret and the signature; `webhook_pass.go`: the delivery — the worker's pass behind a cursor the token keeps, a write waiting for no post; `token_webhook.go`: the webhook at a mint, and an administrator's set and clear), a family retired by a filter (`deprecate_many.go`: `DeprecateMany` — a dry run counts and names the first paths; the confirm deprecates each concept through `DeprecateConcept`, its own version and row, at most 200, a Task never), a document confirmed current (`confirm.go`: `ConfirmCurrent` — a `verified` event spliced into the frontmatter under the guard of a frontmatter edit, `stale_after` renewed for a year where the document was stale, the same login the same day a no-op, the row `concept.verify`), `Search` (the hybrid's two legs, fused — the default; the reranker; `diversify`; `lexRerank` in the `vector` mode alone), the near pass (`near_pass.go`: `NearPass`, `NearPassAll`, `NearWaiting`, `NearEdges`), the hygiene of a stored bundle (`hygiene.go`), tokens, indexing, logs, the providers' use as the route answers it (`usage.go`: `Usage`, the rows of the days asked and their sums per role and kind, `usd` at the operator's price), `users.go` (the console's login: PBKDF2-HMAC-SHA256 at 600,000, the throttle, `Login`, `SessionToken` (ONE read; the token is named by the login the session carries), `Logout`, `ExpireSessions`, `AddUser`) — the login's and the tokens' methods stand on `console` (`users.go`) and `tokens` (`tokens.go`), reached through `*Service`'s `Console()` and `Tokens()` — no forwarder stands on it, and a nil service answers nil from them — the two types hold what they read — three families of the store, the logger, their two settings and their seams — and reach `*Service` through three one-method interfaces alone; the search's twenty-one methods stand on `search` (`search.go`) — the home's store, the provider, the logger, their seven settings and the bases' setting, and their seven crosses behind one-method interfaces — and `*Service` keeps `Search` as its one forwarder; the journal's nine methods stand on `journal` (`journal.go`) — the home's store, the logger and the journal's own two counters — and `*Service` keeps its eight names as one-statement forwarders: the ledger of the answers' bytes is among them — `FoldJournal` sums a page of the journal into `answer_ledger` (a day in UTC, a tool, a token's id, the slug the call named; the watermark `journal:` among the counters, the query log's fold's shape) and `AnswerBytes` answers the calls and the bytes by tool over to-day and the seven days it ends, carried by `memory_health` with no bundle (`bytes`, `more_tools`: at most eight lines) and by the status route's `answer_bytes` — counts alone, never a text; the worker's `fold-journal` stands before `prune-journal`, and the retention deletes a tool's folded rows alone — a route's go by their age; the query log's eight methods stand on `queryLog` (`querylog.go`, `querylog_misses.go`) — the home's store, the logger and ONE one-method interface for its one cross — and `*Service` keeps its six names as one-statement forwarders; the connections of a base (`connections.go`: the five doors and the pass `sync-connections`; `asset_fetch.go`: the fetch on demand; `connection_wake.go`: `WakeConnections`, a provider's webhook — in every database the provider's active connections are the candidates, each one's secret verifies the signature before the body is read, the ones whose account is named are due at once with no row), and `connection_relist.go`: `reconcileListing` — the assets a whole listing did not name go the way a page's deletion goes, once the listing's last page landed and never after a partial one; a page of them a turn while they are more than a page, the number on the row meanwhile, and `mayWrite`, the write-scope check at every tool and route that writes a concept, and `writable` (`scopes.go`), the bundle's policy beside it: `x-capsa-write: read_only` refuses every write but the import's, before any read. The store's sentinels the doors ask are named in `errors.go` — `ErrVersionConflict` among them — an alias a sentinel: one value under two names; the doors ask no `store.Err*`. | It holds `store.Store`, the interface, and never the concrete repository. It never speaks to the database. `NearOf` is a read of its own after the write, never inside its request, and unlogged. The near pass asks no provider and no model. The reranker gets the best chunk of each of the first `RerankCandidates` concepts (`onePerConcept`); `diversify` keeps one chunk of a concept among the first eight hits. |
| `internal/service/edit.go`, `write_options.go`, `write_list.go` | `EditConcept` (`Edit{Section, Content, Append, Delete, Rename, Move, Under}`); `ExpectVersion`, `MustNotExist`, `StoredVersion`; `PutConcepts` — a list in one transaction through the store's `UpsertConceptsIn`, `ItemError` naming the item. | `expected_version` means one thing everywhere: absent is no check, `0` creates only, `n` must match — on an item of a list as on a single write, and one refused item stores none. A retried write of unchanged content is a no-op success, never a conflict. A section edit refuses every Task (`ErrTaskBody`). |
| `internal/service/rows.go` | `chunkInputs`, `linkInputs`, `conceptRow`: a parsed concept onto the rows the store takes — the concept, its chunks, its links — and the links made again from the stored files (`relinkBundleWith`). | |
| `internal/service/changes.go` | The change feed: `Changes(ctx, tok, since *int64, bundle, limit)`, `changesAt(ctx, tok, at, bundle, limit)`, `Change`, `ChangePage`. | Identifiers and versions only. An absent `since` is a baseline at the head; `0` is the beginning. A time no row is at or after answers the baseline's page. The token's restriction by base holds as on every read. |
| `internal/service/tasks.go`, `task_*.go` | The task transitions around the lease: `TaskCreate`, `ClaimTask`, `ClaimNextTask`, `RenewTask`, `ReleaseTask`, `CompleteTask`, `FailTask`, `ListTasks`, `ReleaseExpiredTasks`; `task_caller.go`, `task_notes.go`, `task_receipt.go`. | Every transition is a version through `PutConcept`. Only the lease's token renews, completes, fails or releases. The audit detail carries identifiers, never a title, a reason or a body. |
| `internal/service/lint.go` | `LintBundle`, `lintBundleAs`, `FixBundle`, `FixBundleAs` (audit `bundle.lint_fix`), `LintContent`. | Reads through `ListConceptContents`, writes through `PutConcept`. A bundle the token may not read answers `ErrNoBundle`, like an unknown one. |
| `internal/store/` | The store's contract: `Store` (`store.go`) — the composition of the families' interfaces, exported beside it (`AuditLog` to `EvalCases`, one a family), so a consumer asks for the few it calls —, `type_rules.go` (`TypeRules`: the table of the types' rules — the core's for the Task, then the registered plugins' — from which the store builds its two lists at the open, the statuses that are current knowledge and the types whose concepts never are, and every read asks them as parameters), `reads.go` (`Reads`, `ReadDelta`, `ReadQuery`, `ReadCursor` — counts of use, no text), the types (`types.go`, and one file per family beside them — `bundles.go`, `connections.go`, `chunks.go`, `tasks.go`, `tokens.go`, `usage.go`, `users.go`, `versions.go`, `assets.go` (`AssetInput`, `Asset`, the states and the kinds of an asset; `WriteOptions.Asset` carries a row to its concept's own write), and the rest), the errors (`errors.go`). `upsertConceptIf` is the one write, under `WriteOptions`; a result is the store's answer when it stands without an error. | The service holds this interface and never the concrete store. Every value crosses it as written. |
| `internal/store/postgres/search.go` | The two searches over one filter: `SearchVector` and `SearchFTS` (the word search: the query's text is a parameter; pg_textsearch's tokeniser splits it), declared on `store.Store`, and `ListConceptPaths` (`listings.go`): the rows a `Filter` keeps — the path, the version, the status and the type — in path order, with their count, and by `Filter.Statuses` the concepts a status stands at — the stale filter asked of the row, never a Task. | A chunk is indexed from its write. The word search names no language (§0). A chunk is ranked in `vector` mode only when the configured model made its vector. |
| `internal/store/usage.go`, `internal/store/postgres/usage.go` | The usage rows: `GrowUsage` (the meter's sink — every delta in ONE request, sent unawaited: a row is looked up by its key and grown where it stands, made with the delta where it does not) and `UsageRows` (one page: the days asked, the newest first). | A row is a day, role, kind, model and host with counts — names and numbers, never a text. It is no audit row, grows no counter and is in no change feed: a write that records use (the one exception). Two writers leave the sum of their deltas: a conflicting request is sent again whole. |
| `internal/store/tasks.go`, `task_*.go`, `internal/store/postgres/task_*.go` | The lease is four properties of a `Task` concept: `ClaimTaskRowBy` (one guarded request), `RenewTaskLease`, `ReleaseTaskLease`, `ClaimNextReadyTaskIn`, `ExpireTaskLeases`, the rank, the notes. | The server's clock decides when a lease has run out. A zombie task (in progress, no lease) is returned to every replica that reads it, and only the expected-version write lets one land. |
| `internal/store/postgres/` | The store on PostgreSQL — the one implementation of `store.Store`. `New` applies the ledger (`Load`, `Apply` — the table `schema_migrations`, every migration in one transaction with its row) and the migrations in `migrations/` (`0001` holds every table). The families: bundles, concepts and their versions and chunks, the two searches and the word normalisation, the links, the literal lines, the near edges, tasks and their leases, the audit and the feed, the query log, the usage, the tokens, the users, the assets — a row under a concept of the type Asset, written in the concept's own request (`assets.go`, `0028`) — and the one write is one transaction, `auditRow` (`audit_write.go`) the one function that writes a row of the feed, called last by every write that carries one. The contract: [docs/postgresql.md](docs/postgresql.md). | The driver is `github.com/jackc/pgx/v5` through `database/sql`. `Apply` refuses a ledger that stands ahead of the binary and an applied migration whose file changed; a migration that fails leaves nothing of itself. A server's message never leaves the package: every error is the package's own, made by the SQLSTATE (`errors.go`). |
| `internal/store/storetest/` | The store's suite: black-box tests over `store.Store`, one function by family (`Core`, `CoreAudit`, …), each in a file of its own and run from an implementation's test file with a `factory` that gives an empty store. | A test seeds through the interface alone and asserts through its answers alone. Never `t.Parallel()`. A family lifts its tests here as they are, and calls its function in a test file beside the store. |
| `Dockerfile.db` | The database image `ghcr.io/svetlovtech/capsa-pg` (its name before, `ghcr.io/svetlovtech/capsa-db`, is its alias until a release says it is gone): PostgreSQL 17 with pgvector and pg_textsearch, and their NOTICE inside; for linux/amd64 and linux/arm64, each built on its own runner. | CI builds it from the tree for the tests; `.github/workflows/db-image.yml` pushes it when the file, the NOTICE or the workflow changes on `main` ([docs/postgresql.md](docs/postgresql.md) §1). |
| `internal/adminui/` | The admin console at `/admin/`: a React application — the sources in `ui/`, the committed bundle in `static/` (what the binary embeds). The design notes are `internal/adminui/DESIGN.md`. | The page is built with `npm run build` in `ui/` (Vite; Node v22): it writes `static/` and the hash of `ui/` beside it, and a test fails on a bundle that does not match its sources. The page's own tests (`npm test` in `ui/`, `node --test`) are run by CI on every push (the `console` job of `ci.yml`); the build stays a developer's act. The CSP: no inline script, no inline style (React's styles go through the CSSOM, never a `style` attribute), no CDN, no source map; API strings are text nodes. |
| `internal/metrics/` | The counts of one process, written as Prometheus reads them — the text format by hand, no client library: `registry` (`Counters`, `Histograms`, `Gauge` over `Label{Name, Values}`), `Default()` (one a process), `Body()` / `Handler()`, `ContentType`, `MaxBody` (1 MiB). | A label takes a fixed set of values written in the code — a route's pattern, a tool's name, a search's mode, a class — never a value of a request: `With` answers nil for one no label declared and counts it in `capsa_metrics_undeclared_total`. `GET /metrics` answers it to a loopback peer alone, through `bearer.MountLoopbackOnly`. |
| `server.go` | `server`: the routes (`/healthz`, `/readyz`, `/mcp`, `/api/admin`, `/api/v1`, `/admin/`, `/` — 302 to the console from loopback, `/metrics` — the process's counts, loopback alone), every request counted (`counted`, `measured`), the relink pass at start, the worker (`worker.go`: its passes are a list — a pass a row, its cadence by its stamp, under its own bound, a plugin's rows its own behind `worker.Passes` (`internal/worker`), joined where the list is built at the place their constructor said — the lease janitor, the tasks' row, first; chunks and a page of near edges when there is an embeddings provider), and the change feed's wake (`repo.SetWake`, the MCP server's `Options.Wake`) and the meter bound to the repository (`wire`).  The release check runs from `RunWorker` on a schedule of its own (`internal/updatecheck`); `wire` builds it. |
| `okf/` | **Public** package: the OKF v0.3 consumer (the bundle scan with `ScanBundleOptions.Exclude`: a name at any depth, a directory with its tree, no `!`, no `**`), the Task vocabulary, the linter (`lint.go`, `fix.go`), `manifest.go` (`ParseManifest`: capsa's keys in a bundle's `index.md`) and `hygiene.go` (`HygieneOf`, `FactsOf`). | Importable by other projects; may import nothing from `internal/`. An exported name is a commitment. |
| `internal/testdb/` | The tests' PostgreSQL (`pg.go`): `NewPG(tb)` gives a test an empty database of its own, dropped when the test ends; `Main(m)` — every package that uses it carries `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`. | One server per test binary: never `t.Parallel()` with it. The server comes from `DATABASE_URL` (adopted), `PG_BIN` (a child process) or `PG_IMAGE` (a container); without one of the three the test skips — a skip is not a pass ([docs/postgresql.md](docs/postgresql.md) §2). A server the package starts runs with `fsync=off` and its log bounded (`max_wal_size=32MB`): the cluster of the root package's tests stood at 103 MB after the suite on the server's defaults, the log 99 % of its growth, and at 55 MB with the bound; under the suite it passed 127–276 MB on the defaults and 90–203 MB with the bound, 67–88 % of it the databases the suite makes; each suite's best run with the bound stands within the spread of its runs on the defaults or under it, the cli 7.8 % and the service 8.7 % slower against the defaults' one best run (2026-12-13); a server given keeps its own settings. |
| `llms.txt` | The page a web chat reads first, by the convention of llmstxt.org (v2.1, read 2026-12-11): one H1, a blockquote, sections of links — what capsa is and what it is not. The Pages workflow copies it into `site/` at deploy. | Its shape is held and its links are walked by the root package's tests over the files git knows — a tracked one and a new one not yet added, never an ignored one; it carries no digit, so no figure and no release's number can age there; `site/llms.txt` is never committed — the root's is the one copy. |
| `config.go` | Every `CAPSA_*` setting: `Config`, `LoadConfig`, `Validate`. | `queryInstructionOf` gives an unset `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` what the named model needs. The word search sets nothing: the tokeniser and the ranking are the engine's. `UpdateCheck` is on unless `CAPSA_UPDATE_CHECK` is `off`: the one setting that makes capsa call a third party on its own. The two prices (`CAPSA_EMBEDDINGS_USD_PER_MTOK`, `CAPSA_RERANK_USD_PER_MTOK`) are the operator's, in USD per million tokens: unset they are nil and the tokens stand alone. `Config.Databases` is the table `CAPSA_DATABASES` names: `name=address`, an address a connection string in the URL form; the home — the database `CAPSA_DATABASE_URL` names — holds the installation, and the other databases the table names are meant for content: nothing is stored in or read from one yet; `capsa config check` asks each of them. `TrustedProxies` is off unless `CAPSA_TRUSTED_PROXIES` is set: a list of IP addresses and CIDR ranges, the peers whose `X-Forwarded-For` names the client to the login's throttle. |
| `wiring.go` | The constructors of the composition root: `Config.NewProvider`, `Config.newReranker`, `Config.NewLogger`, `Config.NewService` and `Config.NewStore(ctx)` (the schema's ledger: applied at every start; a ledger ahead of the binary, or an applied file that changed, is refused by name), and under them the door of a database: `EnsureTemplate`, `StandTemplate`, `openDatabase`, `openStore`, `doorWord`. | The settings themselves and their validation stay in `config.go`; `Validate` asks `newReranker` alone of this file; the embeddings endpoint's rules are `embed`'s (`OpenAIConfig.Validate`), asked from `config.go` under their settings' names. |
| `skills/` | `capsa-setup`, `capsa-resume`, `capsa-checkpoint`, `capsa-curate`. | Keep them in step with the CLI, the tools and the settings; every command in the setup skill must run, and every tool a skill names is in the catalog (`TestSkillsAreHeldToTheCatalog`). |
| `testdata/smoke/` | Three fictional OKF concepts for the smoke test. | |
| `docs/` | `benchmark.md` (every figure the README quotes, with its day), `design.md`, `postgresql.md` (the contract of the store on PostgreSQL, a section for every family), `mcp.md` and `api.md` (the two contracts), `hub.md` (several servers behind one door), `plugins-contract.md` (the builder's page of the plugins: the one interface, `Host`, the sdk, the conformance suite, the seams in their order and the migration of the tasks as it landed) and `plugins.md` (the person's page: the setting, the catalogue and the two routes), `lint.md`, `tasks.md`, `files.md` (a Document and its source: where it travels and how the console opens it; and the design of a bundle's files — assets, their file stores, the sources, the connections, ingestion and the doors — read by the steps that build it, no code), `hooks.md` (the two hooks, and what each host does with what they print), `glossary.md` (one page names every term, each with a link to the page that says more), `releases.md`, `hardening.md`, `licenses/`, `media/`. | A figure the README quotes is held by `benchmark.md` (`TestReadmeQuotesTheBenchmark`); no number is rounded anew. A number in a document is measured, and the document names its day. Nothing in the tree names a step, a lane or a run's report (rule 11). |
| `site/` | The landing page, published by `.github/workflows/pages.yml`. | No inline scripts or styles. The fonts are SIL OFL 1.1; their licence is in `docs/licenses/`. |
| `.goreleaser.yml`, `.github/workflows/release.yml`, `.github/workflows/standalone-image.yml`, `server.json` | The release chain ([docs/releases.md](docs/releases.md)). | One product name, one pitch line, the same asset names everywhere. A `v*` tag runs the all-in-one image's workflow beside the Release workflow — its legs are written once: the tag's tags go on `capsa-standalone` by the rule of the server's image, and the registry job waits for nothing of it. |

Dependency direction: `cmd/capsa` → `internal/{api,mcp,adminui}` → `internal/service`
→ `internal/store`. `okf/` is imported by `service` and imports nothing internal. `sdk/` is the contract between the core and its plugins: it imports `okf` and the
standard library alone, the service implements its `Host`, and `internal/plugin` imports it and nothing else of capsa's.

## 4. Recipes

**Add an MCP tool.** 1) `internal/mcp/schemas.go`: a schema constant — JSON Schema,
`additionalProperties: false`, every property described, every bound written.
2) In two files of the package: the `*gomcp.Tool` with its annotations in `tools.go`, beside the other definitions, and the typed input struct, the output struct and the handler in the family's file (`tools_search.go`, `tools_get.go`, `tools_list.go`, `links.go`, `tools_write.go`, `tools_changes.go`; `context.go`, `health.go`, `attach.go`, `files.go`, `literal.go` and `lint.go` keep a definition beside its handler, as they stand; a plugin's tools in its own package, their rows built with `Gated` for the door's `Door` — `internal/ext/tasks/tools.go`). The `*gomcp.Tool`
(a `title` of a few words, not its name; description within 50 words, saying when to reach for the tool and what it
does not do, with an example only where two arguments go together; `TestCatalogRatchet` holds both; `readOnly`
only on reads — not on `okf_lint`, whose `fix: apply` writes), a typed input
struct that mirrors the schema, an output struct (the SDK derives the
`outputSchema`), and a handler `func (s *Server) x(ctx, *gomcp.CallToolRequest,
in) (*gomcp.CallToolResult, out, error)`: first `tok, res := s.require(ctx,
scope)` and `return res, out, nil` when it refuses; then the service; then
`fail("tool", err)` for an error, `invalid("tool", …)` for what the schema could
not refuse, `nil, out, nil` for the answer. 3) `tools_table.go` `toolLines`: one
row (`gated(toolLine{tool, group, core, scope}, handler)`, the scope's bit alone) in the order of `tools/list`.
4) Tests in `server_test.go` (`newFixture`, `endpoint(t, token)`, `e.must`,
`e.fails`), with a token without the scope and the listing (`mustNames`).
5) [docs/mcp.md](docs/mcp.md) §6, the README's "MCP tools" row, the row in
`skills/capsa-setup/SKILL.md`, the CHANGELOG. An answer over the byte budget is
fitted, never returned whole (`budget.go`); a page takes its cursor from `cursor.go`.

**Add a lint rule.** 1) The registry in `okf/lint.go`: one
`Rule{ID, Name, Severity, Section, Description}` in id order; an id is stable and
never reused (`OKF-E/W/I-nnn` cites the spec, `CAPSA-E/W/I-nnn` the Task model or
capsa's hygiene). An error is non-conformance only, or a file that cannot be read
as OKF; a SHOULD is a warning; a conformant bundle lints to zero errors however
ugly it is. 2) A method of `linter` that calls `l.emit(id, path, line, message,
fix)`; `fix` only when `okf.ApplyFixes` can make the line edit, checked by
re-parsing (`okf/fix.go`). 3) Wire it in `LintBundle`, and in `LintContent` when
it needs no neighbours. 4) Tests in `okf/lint_test.go`: a file that trips the
rule and one that does not; `require.Len(t, rules, N)` counts the registry.
5) Its row in `docs/lint.md` and the counts under that table; the CHANGELOG.

**Add a setting.** `config.go` (field, `LoadConfig`, `Validate`); its row in
`configSettings` of `cmd/capsa/config.go` — `capsa config` reads that one table —
with its scope (`shared`, `local` or `byFile`: what an export carries to another
machine); `.env.example` with a comment (`TestEnvExampleListsOnlyWhatTheServerReads`);
`config_test.go`; README "Configuration"; the table in `skills/capsa-setup/SKILL.md`.

**Add a write path** (a service method that stores a concept, a
token, a bundle). A method of the store that another package calls is added to
`store.Store`, the interface the service holds — and implemented on PostgreSQL in the same pull
request (`internal/store/postgres`). A concept goes through `upsertConceptIf` under `WriteOptions`
— the expected version, the lease rule (`ExceptLeaseOf` with the calling token's
id whenever the file is a Task), the scope check before anything is written —
and the store records its audit row as the request's last entry, under the same
condition: a refused write writes no row, and a row that cannot be written takes
the write back with it. A list of concepts goes through `UpsertConceptsIn` the same
way — one transaction, each item under its own `WriteOptions` with its own audit row,
and one refused item stores none (`internal/service/write_list.go`: `PutConcepts`). A
write that needs several requests is a sequence,
written unawaited with ONE awaited write at its end and a record of where it
stopped (`complete: false` on a failed import; the prune only after every write
succeeded). An import's row is written when the run changed something — a
concept, the bundle's own record, a link that became an edge; a run that
changed nothing writes no row and ends with the relink's last request awaited.
A concept's unchanged put is the other way: it writes its row, whose detail
says nothing changed, and the feed hides it (`audit_write.go`: `detailChanged`).
An unchanged put of a connection asset whose asset state and listing mark are
unchanged writes no row at all: the unchanged lane skips the row there
(`concepts_write.go`, `renewAsset`).
A writer with no token of its own (the CLI's `systemToken`, an
import) holds no lease, so any live lease refuses its write (`writeConcept` sets
that rule; an import counts what it leaves as `claimed_left` and exits 0); a
token's write is refused by a lease of ANOTHER token, ran out or not. The janitor
alone removes the lease that ran out before the write, which then runs under the
same rule.

**Add an admin API route.** The logic as a `service` method first; then one line
of `routes()` in `internal/api/v1.go` — `adminOnly(…)`, or `both(…)` with its
`opDoc` when `/api/v1` has it too, behind the least scope that fits it — and
`Register` (`admin.go`) mounts it: `/api/admin` behind the admin scope through
`bearer.WrapAdminAs`, `/api/v1` behind a bearer alone. A line of the console alone is `consoleOnly(…)`: under `/api/admin` through `bearer.WrapAdminAs` — a session's scope from its grants; a bearer through `bearer.WrapAdminEither` — and on `/api/v1` never, in its document never. A line of an owner of the base it names is `consoleOnly(…).byOwner()`: a console line a bearer reaches by `admin` alone, inside whose gate stands the door `owning` (`owner.go`) — an owner of the base or an administrator goes through, a member below `owner` is 403 naming the level — and the handler passes the standing the door left in the request (`standingOf`) to the service, where the bounds are. A line `/api/v1` has changes
the document: `go test ./internal/api/ -run TestOpenAPIDocument -update-openapi`,
its diff read. The login's routes (`login.go`) are the exception: outside the
bearer, mounted through `bearer.MountLoopbackOnly`, under the origin check
(`fromConsoleOrigin`). The restriction by base in three places: a read goes
through the service (`visible`: 404 for a foreign bundle, like an unknown one);
a write starts with `existingBundle(r, slug)` (404 for an unknown bundle — the
admin API never creates one — and the same 404 for a foreign one) — the
helper's one call is the service's `BundleForRow`, the store's one row by the
slug under the token's restriction, never the listing, and the sdk's
`BundleFor` is the same read; a route about
the whole installation starts with `wholeInstallation(w, r)` (403 to a
restricted token). A view type next to
its handler (`statusView`) is rendered by `respond`, which maps `ErrNoBundle`
and `ErrNotFound` to 404, `ErrForbidden` to 403, the invalid ones to 400,
`ErrExists` to 409 and a 413 or 422 through `httpx.StatusCodeOf` — a service
error it does not know is a 500, so add it there. Test in `admin_test.go`
(`adminAPI`, `call`), the restricted token included
(`TestAdminTokenBundleRestriction`); README "Admin page and admin API";
`internal/adminui/ui/src/` — then `npm run build` in `internal/adminui/ui` and a
commit of `internal/adminui/static/` — if the page shows it. A body that is a
stream and not JSON — an archive — is asked for by its content type (415 for
another) and read once, never held whole: its bounds are constants of the
package, named in the document, and nothing of the body reaches a log line
(`transfer.go` is the model). A line of the table gets its line in the matrix of
rights the day it is added — `matrixOf` in `internal/api/matrix_test.go`, a row
in `docs/roles.md`: `TestTheMatrixOfRights` refuses a route without one. A plugin's row is never a line of the core's literal: it is the plugin's package's, given through `Routes(door *Handler) []Route` (`routes_seam.go`) and joined at its place in the table by `extensionRoutes` — the tasks' eighteen are (`internal/ext/tasks/routes.go`).

**Change the schema.** The schema is the binary's: a migration file
`NNNN_name.sql` under `internal/store/postgres/migrations/`, embedded in it,
applied by the ledger at a start. A file that is applied is never edited: the
ledger refuses a changed one. An index that exists with another definition is
refused, never dropped: that is a person's decision, and `capsa doctor` names
it. The one exception is the vector index: when the database has none at the
provider's width it is dropped and built again at that width, and a start that
finds it there changes nothing — with no width configured, nothing is built
(`ensureVectorIndex`, `internal/store/postgres/search_vector.go`). The word
indexes follow a setting the same way: a store opened with `CAPSA_FTS_K1` and
`CAPSA_FTS_B` builds `chunks_by_words` again where it stands at another pair of
BM25's parameters, and the index of the normalised words where that setting is
on; a store opened without a pair touches neither (`fts_params.go`).

**Add a property that holds content.** Only `internal/store/postgres` reads or
writes it: the column, plaintext, in the one place the row is written and in the
reads that answer it. A test pins that no log line, no error and no answer
carries it.

**Change search.** The filter lives once: `store.Filter` and the one prefilter —
the token's restriction stands in the SQL of both searches from the first bound.
`TestTokenBundleRestrictionHoldsInEverySearchMode` and the default exclusion of
non-current concepts are not negotiable. The word search names no language:
pg_textsearch runs under `simple`, and a language's rule never enters the code;
the normalisation of `CAPSA_FTS_NORM`, on by default — the product's own
stemmers, of Russian, of English, of French, of Spanish and of Arabic, and
its cut of a run of Han characters into pairs — is the one exception. Each
search is one query; its error carries the SQLSTATE class alone, never the
server's message (rule 1).
Measure before you claim, through the product (`memory_search`), never through a
spike's own loader, and on one corpus: [docs/benchmark.md](docs/benchmark.md).
The store on PostgreSQL is measured the same way, and its figures stand in the
same document with their day: the word search 52.9 % R@5 and MRR@10 0.375 with
`CAPSA_FTS_NORM=0`, and 60.0 % and 0.427 under the default (2026-12-12), and
the vector search's on the part of SciFact the CI gate asks — R@5 86.7 % (2026-12-17). A
number is written only after it is measured, with its day and its conditions,
and the README quotes it from there (`TestReadmeQuotesTheBenchmark`).
`capsa eval run` writes the JSON that `capsa eval compare` sets against the last
run, exiting 1 on a drop (README, "Measure").

**Add a CLI command.** One file in `cmd/capsa/`, `newXCmd(c *cli)`, registered
in `newRootCmd` (`root.go`). Usage errors through `usagef` (exit 2); the server
through `c.service()`, opened once. Tests in the command's `*_test.go`
(`runArgs(t, args...)` runs it as `main` does). README "CLI reference" and the
skill.

**Add a dependency.** It runs in the binaries, so its licence travels with them:
`scripts/thirdparty.sh` lists every module the binary bundles with its licence
and exits non-zero on one it does not recognise or on a `NOTICE` file not
reproduced under `docs/licenses/notices/<module>/` (`docs/licenses/README.md`);
the release ships a generated `THIRD-PARTY.md`. A licence it has never seen gets
a signature in the script. The database image's tag (`ghcr.io/svetlovtech/capsa-pg`)
is the container's line (17): when it moves, the engine's version in the
person-facing texts (the
README, CONTRIBUTING, the env template, the Dockerfile's comment, `server.json`,
the setup skill, the landing) moves in the same pull request.

**Add a plugin.** 1) `internal/plugin`: one `Info` in `All` — an id, stable and lower case; the tool group it owns; the console section it gives; its default — and its line in the catalogue of [docs/plugins.md](docs/plugins.md); and the composition root attaches its extension — `plugin.Attach(id, ext)` in `Config.NewService`, the one call that gives the entry its `Ext`: an entry without one joins no door. 2) Its tools are its package's rows, built with `Gated` for the door's `Door` (`Tools(door)`); its routes are its package's, through `Routes(door)`, joined by `extensionRoutes`; its passes are its rows behind `Passes(door)`, left out of the worker's list while the plugin is off; the hook's brief asks `PluginOn`; and the console's section carries `plugin: '<id>'` — `internal/ext/tasks` is the model: nothing is written for the plugin alone — every door reads the registry. 3) The kinds it adds are enumerated wherever `git grep -n 'task\.claim'` names them. 4) The tests of «off»: `tools/list` without its tools, a call to one -32602, its routes 404 on both doors, the index of `/api/v1` without their lines, the rail without the section, the pass that does not run — and on again in the same process; `capsa doctor` names it among the on. 5) The README's «Plugins», `docs/glossary.md`, the CHANGELOG.

**Run parallel agents.** One worktree and one branch per agent, cut from the
same commit of `main`. Each brief names the files it owns and the files it must
not touch; a shared file (CHANGELOG.md, `cmd/capsa/root.go`, `config.go`,
`internal/service/service.go`) gets one owner, or edits confined to lines the
others will not touch. Small Conventional Commits, never pushed by an agent. The
orchestrator merges one branch at a time, resolves the conflicts in the shared
files, and builds and vets before anything else: a function of one name added to
two files of one package is a compile error git does not report. Then fmt, lint,
the suite with a server, smoke. A merge is done when they are green on the merged
tree; a merge that breaks a gate is fixed before the next one, and a commit that
does not belong is dropped, not repaired. A worktree is removed only when its
agent's run has ended — a clean tree proves nothing about a running one.

## 5. Rules

1. **Never log content, query text or secrets.** Log identifiers (slug, path,
   token name) and counts. A token, a concept body, a chunk text and a search
   query never reach a log line, an error or an HTTP body.
2. **Content is read and written only in `internal/store/postgres`**, the only
   package that speaks to the database; the service and the transports never do.
3. **Every search mode applies the token's restriction by base** through
   `store.Filter.BundleIDs`, never in a branch that resolves a bundle name. A
   foreign bundle answers as an unknown one on every route and every tool, a
   read and a write alike (`visible`, the service's one check): the token
   learns no slug it was not given.
4. **Destructive mass operations need `--yes`** (or default to `--dry-run`):
   `capsa lint --fix` is the model — nothing is written without `--yes`. `capsa
   import --prune` is opt-in and asks `--yes` above a tenth of a bundle;
   `--exclude` beside it needs `--yes` (prune would delete an excluded
   concept); `capsa export` refuses a non-empty directory without `--yes`.
5. **No setting takes a key.** Storage is described by its protection, never
   by the absence of one: a document that mentions storage says how the data is
   protected, with a link to `docs/hardening.md`, or says nothing.
6. **The word search index is there before any search.** The BM25 index is over
   the chunk's text column and is created with its table; a chunk is in it from
   its write, and anything that needs a chunk's words reads through the store.
7. **No LLM in retrieval; the hybrid of the vectors and the words is the
   search's default** ([docs/design.md](docs/design.md) §7). A failing reranker
   falls back to the search order, never to an error.
8. **Tests come in kinds, and a test says its kind by what it calls — never by
   its name alone**:
   - Unit — no server: the logic under an interface, `embedtest.NewFake`,
     `httptest`. A unit test never imports `internal/testdb`. A fuzz target
     (`FuzzX`, its seeds by `f.Add`) is a unit test.
   - With the test server — `testdb.NewPG(t)` gives the store's tests an empty
     database; never `t.Parallel()`; the package carries
     `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`. Without a server
     (§2) it skips, and a skip is not a pass.
   - Live — the end-to-end test over a server the run starts and stops:
     `make smoke` (the `smoke` job of `ci.yml`: doctor, serve, tokens, import,
     an MCP search, export, revoke). A script, not a Go test; its first
     failure ends the run.
   - Over private material — skips without it, on purpose (`X1_KEPT_DIR`,
     `X1_QUESTIONS`): such a test never runs on a runner and never carries the
     material.

   In every kind of Go test: `-race`, testify, table-driven; no network beyond
   the loopback a test's own server listens on; no timing a slow machine can
   break (a test that measures an interval runs on a server of its own and says
   so in a comment); no randomness; a flaky test is rewritten or removed, never
   skipped. The one exception is CI's own: the three platform legs
   (`cli-platforms` in `ci.yml`) test without `-race`, built as the release
   builds them — `CGO_ENABLED=0`, and the race detector needs cgo; Linux under
   `-race` is the Test job.
   A new test is a unit test unless it checks the server's answer, and the kinds
   are never mixed in one test.
9. **Keep the docs in step** with every flag, variable, tool or route: README,
   `.env.example`, `skills/capsa-setup/SKILL.md`. The documents say bundle, base
   and corpus as [docs/glossary.md](docs/glossary.md) does — one word for one
   thing. Add a line under `[Unreleased]` in `CHANGELOG.md`.
10. **Commits**: Conventional Commits (`feat:`, `fix:`, `docs:`, `test:`); PRs
    need the CI workflow green.
11. **A decision worth re-reading is recorded outside the repository**, and the
    public repository says its why in the commit, the document and the test: a
    direction taken or rejected, a rule added after an incident, a bug whose root
    cause the fix does not show. Nothing in the tree names a step, a lane or a
    run's report. A refactor that changes nothing observable is a commit, not a
    document.
12. **Plain words.** A comment says why; a document says a fact once; no
    history, no step and no date in a comment — a measurement keeps its day;
    short sentences; no metaphor for a technical thing.

## 6. Pitfalls

The installer's messages, each with its cause and its fix: [docs/troubleshooting.md](docs/troubleshooting.md).

- A green `go test ./...` proves what ran, not what was skipped — the server
  tests skip without `DATABASE_URL`, `PG_BIN` or `PG_IMAGE`. Count the skips
  with the exit status of `go test` kept,
  never through a pipe: `go test -race -json ./... > suite.json; echo "go test
  exit=$?"; grep -c '"Action":"skip"' suite.json`.
- The order of the env files (`capsa.EnvFileOf`): the file `ENV_FILE` names, else `.env` in the working
  directory — each wins over the environment (`godotenv.Overload`) —, else the default home's
  (`~/.config/capsa/.env`), over which the environment wins (`godotenv.Load`): a `CAPSA_` setting exported
  for one command does what it says. The working directory's `.env` is read only when the running user
  owns it and neither group nor other may write it — a link never (`ownedByUser` in `config.go`, the
  owner and the write bits asked on Unix builds; a build for another system reads a regular file that
  is no link without them); one that is not is left unread, the command goes on with the environment
  and the home's file, and one line on stderr says so, once a process. The file is opened once and
  asked what the rule asks of its name, and the same opened file is parsed: what is read is what was
  checked (`loadHere` in `config.go`). Where the working directory is the home's own, its `.env` IS the
  home's file: passing the checks it is read as the working directory's, over the environment; refused
  by them it is read as the home's, under the environment, without the notice. The file `ENV_FILE` names and
  the home's are asked nothing: a person named the one and made the other. A home made with `--home`
  elsewhere is looked for by no command.
- `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` unset is what the named model needs
  (Qwen3-Embedding's instruction, none for any other); explicitly empty stays
  empty; a value is sent as written, its last space included. `.env.example`
  quotes it on purpose: godotenv turns a `\n` into a newline only inside quotes.
- Storage is described by its protection, never by the absence of one (rule 5).
- `capsa import` without an embeddings endpoint is not an error: chunks stay
  pending until `CAPSA_EMBEDDINGS_BASE_URL` is set and `capsa index` runs. A
  batch that runs out of `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` (30 s) is split in
  halves down to one text. A chunk the model cannot take is left pending and
  tried by the next pass (`indexProbe`, 8); only a provider that stores nothing
  after eight texts alone ends the import with an error.
- `capsa import` stores a file only over what the last import wrote. A concept
  changed in capsa stands when its file did not (`kept`); when both changed,
  the file is a conflict, named on stderr, and `--yes` takes it. A file a live
  lease keeps from being written is counted `claimed_left`, exit 0. `--prune`
  takes back only what an import gave: a concept written in capsa since stays,
  counted `kept_native`. Without `--yes` it deletes at most a tenth of what an
  import gave: above it the files are stored, nothing is deleted, and the
  command exits 1 naming what would go. `--exclude` leaves its patterns out:
  never linted, never stored, counted `excluded`; with `--prune` it needs
  `--yes`.
- `capsa import --dry-run` is the import read as a plan and writes nothing: every file by the same comparison the import makes when it writes, and with `--prune` what it would take and whether the tenth would refuse it. It exits 1 when a concept would be created, updated or pruned, the bundle's own record change, or a prune be refused; a file kept or in conflict is no change. `edges` and `pending_chunks` are the bundle's as it stands — a plan relinks nothing and embeds nothing.
- `capsa doctor`: a `warn` leaves `ready` true and names what to run — a role
  that may not create in its schema (a ledger at the head runs without it), a
  database whose storage has fsync off, the console's rows of the plugins that
  could not be read (the defaults named). A server that does not answer, and an
  index that exists with another definition — the vector index excepted: it is
  built again when none of the provider's width stands —, are failures: `ready: false`.
- With `CAPSA_FTS_NORM=0` a word is matched whole: no prefix, no stemming
  (`backend` finds `backend_runet_ip`). Under the default a Russian word or an
  English word is
  found by its stem, in any case or form, and an identifier is cut at its
  boundaries — a lower-case letter before an upper-case one, a digit beside a
  letter — so `memoryList` is found by `list` and `bge3` by `3`. A
  question in one language does not find an answer in another. The statistics
  are the whole index's, and no bundle lost by it where it was measured
  (2026-12-11, [the benchmark](docs/benchmark.md)); a restricted search walks
  the whole index with the bundle as a filter on its rows. None of it is a bug
  to fix in the code.
- The sidecar is taken by the identity that made it. `capsa export --vectors` writes
  `.capsa/vectors.jsonl.gz` beside the files, and `capsa import` takes a record only where
  the identity is its own and both hashes equal the bytes it stored. Another model, recipe
  or width: skipped, the chunks pending as without it. A model switch is still `capsa index`.
- `capsa export` refuses a non-empty directory (exit 1); `--yes` writes into it.
  `capsa lint --fix` without `--yes` exits 1 when a file would change.
- Exit codes: 0 success, 1 failure, 2 usage error. Bare `capsa` prints help;
  `capsa ready` probes loopback only (`READINESS_ADDR` overrides).
- `golangci-lint` runs from the repo root; `new-from-rev: origin/main` needs a
  full clone — a shallow one reports nothing, which looks like a pass.
- A `read`-scope token gets 401/403 from anything that writes; the admin API
  needs `admin`; a restricted admin token gets 403 from the routes of the
  whole installation ([SECURITY.md](SECURITY.md)).
- A bundle whose manifest says `x-capsa-write: read_only` is written by `capsa
  import` alone: every other write is refused with `ErrReadOnly` before any
  read, and the admin API answers 403. To change the bundle, change its files
  and import them; an import whose manifest lacks the key makes it writable.
- On the admin API: 401 — no credentials, a session that ran out or belongs to a
  disabled user (its cookie is cleared), or a session cookie from outside
  loopback. 403 — a token without the scope, or a cookie from another origin
  (`Sec-Fetch-Site` neither `same-origin` nor `none`): the session is left
  untouched, and the login route is under that check too. 404 — `/admin/`, its
  files, the login's routes and the root to a peer that is not loopback and to
  a loopback peer under a name in `Host` that is not loopback's, whatever the
  method (the mux's own 404; one `warn` line a minute for each kind; from
  loopback under a loopback name `/` is a 302 to `/admin/`; a proxy on the
  loopback sends a loopback `Host`). 429 — a login throttled: four failures of
  one login or one peer inside a minute, `Retry-After: 60`. `/mcp` reads no
  cookie; behind a proxy every browser is one peer to the throttle — until
  `CAPSA_TRUSTED_PROXIES` names the proxy: then its `X-Forwarded-For` names
  the browser. The setting is off unless set.
- `skills` is a removed scope and tool group: refused as unknown, and a stored
  one is ignored by the gate. A stored `type: Skill` concept is an ordinary
  concept, served by nothing.
- A `verified` event that is added or changed takes `admin`, whatever the path;
  a text that changes under a badge reads as unverified until a person confirms
  it again.
- `capsa mcp` is the bridge to the server `CAPSA_SERVER_URL` names — the one
  door it walks ([docs/mcp.md](docs/mcp.md) §7): every message as it came, and
  one `ping` before stdin is read. Without the setting it is a usage error
  (exit 2) before anything is read — a database named alone, or nothing named
  at all, alike. With a server and a database both named it refuses (exit 2),
  and a command that opens the database answers as with none named. No flag
  skips the verification of `https`, and the bridge sets no timeout of its own.
- With a server named, `capsa import` and `capsa export` walk through
  `/api/v1`: the audit actor is `api:<token name>`, the vectors are not
  carried (the import says so and goes on; `--vectors` on an export is
  exit 2), the chunks left pending are the server's worker's
  (`indexing: "server"`), and the client refreshes no search statistics
  (`analyzed: false`). A symbolic link in the directory refuses the
  import before anything is sent; the import needs `write`, the export
  `read`.
- `capsa mcp` needs `CAPSA_TOKEN` (exit 2 without it, 1 for an inactive one) and reads it
  where it reads `CAPSA_SERVER_URL`: the process's environment first, else an env file. With the
  environment's server, no file overrides the two values and a database that an env file names is
  no second door. `capsa import` and `capsa export` read the door by the same function
  (`throughDoor`), the token following the server, and open the database with no server anywhere.
  The bridge opens no database and builds no service, and sends `CAPSA_SESSION`,
  `CAPSA_HARNESS` and `CAPSA_MACHINE` of its environment as the three headers of who is working.
  The token is in the environment of the bridge, which every child process of the client reads: the
  bridge gets the least token that suffices.
- The vector indexes are pgvector's; one recall of the vector search measured
  through the product stands in [the benchmark](docs/benchmark.md), on the part
  of SciFact the CI gate asks — R@5 86.7 % (2026-12-17,
  [the section](docs/benchmark.md#the-hybrids-arms-on-a-public-sets-part-2026-12-17)) —
  and none on a private corpus, and no figure for pgvector's indexes does.
  `CAPSA_VECTOR_EF_SEARCH` is no setting.
- A vector another *known* model made is never ranked; one with no recorded
  model keeps being ranked and is pending. Do not re-import — `capsa index` is
  the remedy.
- `CAPSA_EMBEDDINGS_FALLBACK_URL` must serve the same model: it is sent the
  first endpoint's name, dimensions and prefixes, and
  `CAPSA_EMBEDDINGS_DATA_COLLECTION` goes on every request, to both.
- `CAPSA_TOOLS`: an unknown name is refused at load; `memory` is always on;
  `memory`, `tasks` and `lint` are on by default, `literal` off. A removed
  group is refused as removed — its name in the message — never silently.
  A tool of a disabled group is unknown (-32602); a tool the scopes leave out is
  refused with the scope it needs; `write` does not imply `read`.
- `CAPSA_PLUGINS`: unset, the console's rows decide and a plugin never set is in
  its default; `none`, no plugin; a list, the whole truth — and
  `PUT /api/admin/plugins/{id}` answers 409. An unknown name is refused at
  load. A plugin that is off is gone — its tools unknown, its routes 404, the
  hook's brief saying so — and its data stays; `CAPSA_TOOLS` naming its group
  changes nothing.
- `memory_changes` with no `since` is a baseline at the head; a test that wants
  the history asks `since: 0`.
- A page is one indexed query with a keyset cursor; the cursor stays opaque
  ([docs/postgresql.md](docs/postgresql.md)).
- Over stdio a client sends `initialize` before any call; over HTTP the core is
  stateless.

## 7. Definition of done

Before you report a change: `golangci-lint fmt ./...` → `golangci-lint run ./...`
(0 issues) → `go vet ./...` → `go test -race ./...` with a server configured, the
skips counted → `go build ./...`; `make smoke` when the CLI, the server or the
schema changed; `scripts/thirdparty.sh` when `go.mod` changed; README,
`.env.example` and the skill updated; a CHANGELOG line; a Conventional Commit.
CI (`.github/workflows/ci.yml`) runs the same list — its two `go test` lines
under `-timeout 15m`: a package that runs past fifteen minutes is ended by
`go test` with every goroutine's stack and the name of the test, and the
`Test` job is bounded at thirty minutes — and the console's own tests
(`npm test` in `internal/adminui/ui`, the `console` job — nothing of the page is
built there), and the `Workflows` workflow (actionlint, zizmor) a change under
`.github/workflows/` or in `dependabot.yml`.

## 8. Roadmap

The details and the measurements: [docs/design.md](docs/design.md). Done means
on `main`.

1. The reranker's candidates — done. The reranker stays opt-in: behind its address, on for the words and off for the vectors.
2. `memory_edit` and `memory_changes` — done.
3. Embedding model identity — done; the byte budget is `CAPSA_MCP_MAX_RESULT_BYTES`.
4. Files and assets — a Document's source is done ([docs/files.md](docs/files.md)): a
    file goes in by the door of files, its bytes in the database under its
    SHA-256, its text a concept. Assets whose bytes live in a file store, a
    connection that follows a folder at a provider, and a picture by a
    multimodal model are designed in the same page's second half and not built.
5. Tasks — done ([docs/tasks.md](docs/tasks.md)).
6. Skills — not built; it may return as the MCP extension of item 12.
7. The OKF linter — done ([docs/lint.md](docs/lint.md)).
8. MCP revision 2026-07-28 — done. Push — done: the Events extension's
   `events/list`, `events/poll` and `events/stream` over the change feed
   ([docs/mcp.md](docs/mcp.md) §6a). The official Go SDK cannot send a server's
   own notification over a session, so the stream is a subscription the client
   opened; a notification outside one is not built and not to be promised, and
   no private protocol is.
9. stdio transport — done (`capsa mcp`).
10. Memory is stored while the session lives — `skills/capsa-checkpoint` is
    the procedure — and no queue is built or planned: the episode log stays
    gone. `memory_move` renames a document and carries every link to it, the
    old path to the trash; `memory_merge` joins two documents — the kept one
    takes the dropped one's blocks, every link to the dropped one finds the
    kept one, and the dropped one is deprecated naming it;
    `memory_restore` brings a concept back from there; a
    version's restore is not planned, by choice: `memory_get` reads a version
    (`version`) and a write stores what was read. capsa forgets nothing; the
    agent curates (`skills/capsa-curate`).
11. The data's protection is the host's: [docs/hardening.md](docs/hardening.md).
12. Native loading, after 0.3.0: Skills over MCP, if anyone asks for them —
    design.md §7's rejection of MCP resources is reversed for that extension
    alone when the work starts, with a commit that says why.
13. Word search as BM25 — done. The hybrid of the vectors and the words is the
    search's default (2026-12-10).
14. Near edges — done: made from the stored vectors, by no model, and answered
    by `memory_get` with `near: true` ([docs/design.md](docs/design.md) §3). The
    console's Map draws them: a control chooses the links or the near edges.
15. The plugin contract — built in part ([docs/plugins-contract.md](docs/plugins-contract.md), §5): the sdk with the registry's registration and the conformance suite; the seams cut in their order — the tools' table, the worker's list, the type's rule as one table, the routes; and four cuts of the tasks behind the contract — the registration, the tools, the routes, the passes. Not built: the domain, the storage, the page and the setting's full effect.
