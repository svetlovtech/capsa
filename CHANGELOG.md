## [Unreleased]

### Added

- **adminui** — the compare of a concept's versions answers what moved: a version chosen in the list is «from» and the current is «to», two picks choose both again, and beside «Side by side» the way «Changes» is a line diff — the frontmatter and the body apart, every line added and every line removed signed in the margin and named to a screen reader, the lines that stand in both folded — with the facts above («v2 → v3 · +4 −1», and which is the newer). Computed in the page, by no model and no dependency; no route of the server changes, and a reader of a base is offered no restore.
- **api** — `GET /bundles/{slug}/review`, on both doors: a page of a stored bundle's review — the candidates `memory_health` answers with `review`, ranked the rare and the grave first — behind `read`, of the group `lint`. `reason` names one reason or `all`; a page is 50 by default and at most 100, and the cursor is refused with another bundle or another reason. Identifiers and figures alone: no title, no description and no line of a body, and `age_days` a figure. An unknown base, and one the caller is not given, are 404 ([docs/api.md](docs/api.md), [docs/roles.md](docs/roles.md)).
- **adminui** — Hygiene's counts name two more figures of a base, as the API answers them: supersession loops — the deprecated concepts of a chain that closes on itself — and links to the deprecated. Under Memory a screen, **Review** (`/review`, `/review/<slug>`): a bundle's review — the six reasons as figures, a filter each, over the candidates, twenty a page and more by the cursor, every path a way to its concept in the catalogue; `age_days` a figure and never a verdict, and the line edits left to Hygiene.

### Fixed

- **adminui** — the Review: an administrator's list is every base, whatever grant `/me` still carries (a member promoted kept it, and the list was cut to it); a reason opened again starts at its first page — the pages read under the one before are let go; the six figures and the two ways stay in the page while the next page is read, and the focus returns to the control that was used (on the last page, to Previous); an address whose slug does not decode is the list, not a blank console; and a candidate's path breaks between its segments alone — a segment is never cut, and one wider than the row scrolls inside it (headless Chromium at 390 and at 360, 2026-12-12: cut 0).
- **api** — `GET /bundles/{slug}/review`: a `limit` that is not a number — a value too large for an int among them — is 400, as one outside 1 to 100 is; it was read as the default.

### Changed

- **skills** — `capsa-curate` starts from one read: `memory_health` with `review: "all"` answers a bundle's candidates ranked by reason, and the pass works through them — a candidate is read once by its reason (an island from its three nearest, in the one `memory_get` with `near: true`; a loop or a link to the deprecated by `okf_lint` with its path; a missing target by a search), where it read the linter's page by rule and an island cost a search and two gets. `okf_lint` is read for what it alone has: the errors and the line edits. On the test's litter the pass to the plan is seven reads from eleven, and fewer bytes; an agent's tokens are not measured. The skill is 90 lines, from 95 ([skills/capsa-curate/SKILL.md](../skills/capsa-curate/SKILL.md)).

## [0.6.0] - 2026-12-12

A minor release on 0.5.2: the word search finds a word by its stem and an identifier by its parts, the console has accounts with a role and bases with members, a token is made for an account and is never above its rights, `capsa mcp` is a bridge to a server, a base can live in a database of its own, and an all-in-one image runs the database and the server in one container.

### Added

- **adminui** — the catalogue of a bundle reads at its width: the base's name, the way back and the filters stand in one row above the two panes, so the first row of the list is seen under the switcher; a row is a title in the sans with its chip at the row's right and its path under them on one line, the path and the chip never a column a narrow pane hides, the list holds thirty-six characters of the mono on one line and scrolls inside its pane, and the document's column is as it was. **The base at a glance** is the right pane on arrival: the base's record, the counts by type and by status, the folders a level at a time — a folder's line sets the prefix — beside the five last changes, and «New concept» kept; a read that fails is one line, the pane standing ([internal/adminui/DESIGN.md](internal/adminui/DESIGN.md)).
- **mcp** — `memory_health` takes `review`: beside a bundle's hygiene, a page of the bundle's review — its candidates, the concepts that carry a finding of one of six rules of the linter (`stale`, `shared_title`, `superseded_loop`, `links_to_deprecated`, `island`, `dangling_link`), ranked the rare and the grave first and then by path. A candidate is a path, a type, a status, a version and, a reason, its rule and its figures — the count of findings and `age_days`, the days since the last write: identifiers alone, no title and no line of a body, and never a verdict. `review` names one reason or `all`, a page is 50 by default and at most 100, the cursor is `memory_list`'s and is refused with another bundle or reason. Without `review` the answer is as it was. One lint — the hygiene's — and one read of each candidate with the content that was linted, and nothing written ([docs/mcp.md](docs/mcp.md) §6, [docs/design.md](docs/design.md) §7).
- **api** — an owner of a base manages it on lines of `/api/admin` — the console's own, on `/api/v1` never: `GET /bundles/{slug}/members`, `PUT` and `DELETE /bundles/{slug}/members/{login}` (one grant in one write, at `read` or at `write`: `owner` is an administrator's to give, and no owner's grant is moved or taken off by an owner's hand), `PATCH /bundles/{slug}` (the title and the description; the slug never changes), `DELETE /bundles/{slug}` under `?confirm=<slug>` (400 without it) and `GET /bundles/{slug}/tokens` (the live tokens restricted to it alone; an owner revokes nobody's token). `GET /journal` answers a session the rows it may read — its own calls and every row of a base it owns — and a bearer every row by `admin` alone. A member below `owner` is 403 on the six, a session given nothing of the base is 404; the audit rows are `member.set`, `member.remove`, `bundle.update` and `bundle.delete`.
- **mcp** — `memory_store` takes a list: `items`, 1 to 16 concepts, stored in ONE request — all or nothing. Each item carries its own `expected_version`, as a single write does, and one refused item stores none, the answer naming its place in the list and its path; the answer is `{bundle, stored[…]}`, an item the single write's answer. The single shape keeps its schema and its answer byte for byte. A base in a database of its own stores the list there ([docs/mcp.md](docs/mcp.md) §6).
- **cli** — `capsa example --dir DIR` writes a small OKF bundle — `index.md` and three fictional concepts, the files the smoke test imports — so a first import needs no clone of the repository: the README's quickstart is install, `capsa example`, `capsa init --docker --bundle … --slug kb --client … --apply`. The directory is made when it is not there; one that holds anything is refused (exit 1) with nothing written, and no file is ever written over. No database and no server is needed. The document names the next command: `capsa import` where the settings name a database, `capsa init --docker` where they name none.
- **cli** — `capsa import --dry-run`: what an import would change, and nothing written — no concept, no chunk, no link, no vector, no audit row, no prune, no request to the embeddings endpoint. Every file of the directory is answered by the comparison the import makes when it writes (`created`, `updated`, `unchanged`, `kept`, `conflicts`, `claimed_left`), and `--prune` lists what it would take and whether the tenth would refuse it; the document is the import's with `dry_run: true` and the paths capped at twenty, the rest counted. The exit status is 0 when nothing would change and 1 when something would, as `lint --fix` reads without `--yes`. The flag rides every form of the import, `--yes` with them.
- **import** — `capsa import --from obsidian` stores an Obsidian vault as a bundle, converted once at the door: a `[[wikilink]]` to a note of the vault becomes a link to its path — by name, without regard to case; an ambiguous name goes to the shortest path and is counted, an unresolved one stays as written and is no edge — a `#tag` of the body goes into the frontmatter's `tags`, a note without `type` is a `Document` and a plain file is wrapped. The linter's rules do not move, the secrets gate stands and the document's `obsidian` counts what was done. The same vault imported again changes nothing, and so does what an export wrote. A directory that holds `.obsidian/`, imported without the flag, is stored as it is read and the document names the flag. Against a server the flag is a usage error (exit 2) before any request: the conversion runs where the database is.
- **store** — a base may live in a database of its own in the PostgreSQL instance: `CAPSA_DATABASE_PER_BASE`, `off` by default — with it off nothing changes on any path. On, the home database keeps the installation (the accounts, the tokens, the registry of bases) and a base's row in the registry names its database; capsa makes the base from the template database `capsa_template`, at the head of the migrations, and drops the database when the base is deleted. The role needs `CREATEDB`. The worker's passes stay on the home's ([docs/postgresql.md](docs/postgresql.md)).
- **tokens** — a token is made for an account and is never above its rights: its scopes, its bases and its tool groups are cut at each request to what the account holds then, read in the one statement that finds the token — a member removed from a base loses it through every token on the very next request. `memory_whoami` answers the rights as read and the account's login. Who makes a token for whom: anyone for themselves through `POST /api/admin/tokens` with a session's cookie, an owner for a member of their base at `read` or `write` (restricted to it, never `admin`), an administrator for any account but another administrator (`capsa token create --for LOGIN`); the installation's tokens stay an administrator's alone, and the token routes answer the session of every account — it lists and revokes its own tokens.
- **mcp** — `capsa mcp` is a bridge: with `CAPSA_SERVER_URL` set, it carries the stdio binding to that server's `/mcp` as the token in `CAPSA_TOKEN`, every message as the Streamable HTTP binding says and every answer as the server wrote it — so a machine without the database reaches the server where it runs
- **search** — with a base in a database of its own, a search that names no base asks the home and every base the token may read, one database after another: each is asked for the candidate width with the one filter — the token's restriction holds in every database —, the lists merge by the score of the mode that answered and are cut once, a hit's key is its base's and its concept's, the nearest words answer in a database whose legs found no row and the union keeps their mark while no database found a row, and at the registry's bound the least recently used store that no request holds is closed before the next database is opened — the open takes the connections the closing freed —, and a database that still cannot be opened is left out and named in the log. The figures of a base are read in its own database, and the pulse asks the home once beside the databases its bases live in; the databases of such a read are found through the registry's own read by its databases, a page at a time — never through the listing, which counts every base and refuses past ten thousand; the store of a base a search names is held to the search's last use, as an import's, and a search or a pulse that names no base holds eight stores at once — the databases are asked in batches, a batch's holds let go before the next is taken —; the hold is taken where the store is answered, so no request closes it before it is taken; the feed stays the home's, a base named or not: the changes of a base in a database of its own are rows of that database's feed, which `memory_changes` does not read — its description says so —, and with no base named the home's bases answer beside the `bundle.delete` rows; a base's making is the audit log's, never a row of the feed. With the setting off no path changes.
- **cli** — `capsa import` and `capsa export` are clients of a server too: with `CAPSA_SERVER_URL` set and no database they walk through the two operations of `/api/v1` that carry a bundle — the same flags, the same document, the same exit codes and the same refusals. The directory is streamed as the route's archive (a symbolic link refuses the import before anything is sent), an export's archive is unpacked through an `os.Root` and written as the local export writes it; the sidecar's vectors are not carried, the chunks left pending are the server's worker's, and `--vectors` is a usage error
- **ci** — the packages that need no server (`cmd/capsa`, the root package, `internal/adminui`, `okf`, `internal/embed`, `internal/rerank`, `internal/httpx`) are tested on Windows, macOS and Linux by the `cli-platforms` job, built as the release builds them (`CGO_ENABLED=0`). The tests that need a server skip there and are counted and named, never passed; the job is red on a failed test and on a package that ran none of its own.
- **store** — a concept's reads are kept: how many times a search's answer showed it, by the leg that placed the hit and with the place it had, how many times it was opened directly, and the time of the last of each — one row a concept, counts and stamps alone. They rank nothing: no search reads them. `memory_get` answers them, `memory_list` sorts and filters by them (`sort`, `order`, `unopened`, `unshown`), the `GET` of one concept on either HTTP door counts an opening, and the admin API's listing orders by them.
- **docs** — `docs/glossary.md`: one page names every term the documents use in passing, each in one to three sentences from those documents with a link to the page that says more; the README links it where «What capsa is» ends, and a test pins that the page holds the fixed list of terms, that each section carries a link, and that the README links it once.
- **test** — every exported entry of `okf` that takes a person's text has a fuzz target, each with its seeds: the chunker, the link text, one file's lint, `ApplyFixes`, and, in `internal/service`, the parser of a created range's bound. `make fuzz` runs every `okf` target for 20 seconds under the race detector, the list CI's fuzz job runs. With bounds of the caller's choosing the chunker had a defect: `okf.ChunkBody` did not return for a line whose first rune was wider than `Max` — the cut consumed nothing and kept allocating. Such a rune is now a piece of its own, never cut: a chunk may be wider than `Max` by less than one rune, and a unit test pins it.
- **init** — `capsa init` at a terminal, with neither `--docker` nor `--database`, asks the way before anything is read of the home or written: what it found of the machine, the port when the one named is taken, a home that holds an env file, and the database — Compose here, or a PostgreSQL server that already exists, whose superuser's address is built in memory from the host, the port, the database, the login and a password read hidden, and reaches no flag, no output and no log. The answers set what the flags set; with a flag, or without a terminal, no question is asked. `q`, the end of the input or an interrupt leave nothing behind (exit 1, the two flags named).
- **users** — a user of the console has a role, `admin` or `user`, and the bundles they may see. An admin is what every user was. A user works in the bundles they are given — reads and writes there, no other, and no route of the whole installation (tokens, users, status, logs, the making and the deleting of a bundle) — and their session is a token with `read` and `write` over those bundles alone: a foreign bundle answers 404, as an unknown one. A user made before the role was recorded is an admin; the last admin is never demoted; a user is given at least one bundle. `capsa user add` takes `--role` and `--bundles`, `capsa user role` and `capsa user bundles` are new, `GET /api/admin/me` answers the role.
- **index** — `capsa import` that created or updated a concept, and `capsa index` that embedded or normalised a chunk, end with `ANALYZE` of the tables the searches' plans read (`chunks`, `concepts`, `bundles`, `tags`, `concept_tags`), so a big import is not planned on statistics of before; the document says `analyzed`, a role that may not run it is one line on stderr and `analyzed: false`, which changes nothing in the command's exit status. The refresh runs on what the command committed, whatever a later step of it does, and a refusal is read from the role's `MAINTAIN` privilege on each table, never from the statistics' stamps — a server with `track_counts` off is not read as refused. The server runs none — autovacuum is its own.
- **eval** — `capsa eval run --restrict` asks every search as a token of the bundle `--slug` names is asked over `/mcp`: what that bundle's agent sees while other bundles are stored beside it; the report's arm carries `restricted: true`. By default a run still asks over every bundle.
- **docs** — `docs/benchmark.md` holds the word search measured beside another bundle (2026-12-11): a bundle loses nothing beside a public corpus of the same language, 3.9 times its size — on the search restricted to the bundle R@5 is higher by four questions — and nothing moves beside a second copy of the corpus. An index of the words for each bundle is not built.
- **users** — a member's grant on a base carries a level: `read`, `write` or `owner` (a grant that stands is at `write`). A session's token is built at each request with the route's base in view — the member's level on a route naming a base, the union of the grants on one naming none — so a base not given is 404, a level below the route is 403 naming the scope, and a level moved is seen at the next request. `capsa user add --bundles` and `capsa user bundles` take `slug:level`, `capsa user bundles LOGIN` lists them, `GET /api/admin/me` answers the bases with their levels and `GET /api/admin/bundles` the caller's level on each. `docs/roles.md` is the matrix of rights, and a test walks the table of the routes with a fixed set of callers.
- **ci** — the packages that need no server (`cmd/capsa`, the root package, `internal/adminui`, `okf`, `internal/embed`, `internal/rerank`, `internal/httpx`, `internal/mcp`) are tested on Windows, macOS and Linux by the `cli-platforms` job, built as the release builds them (`CGO_ENABLED=0`). The tests that need a server skip there and are counted and named, never passed; the job is red on a failed test and on a package that ran none of its own.
- **api** — the OpenAPI document of `/api/v1` is served: `GET /api/openapi.yaml` and `GET /api/openapi.json` answer it to a bearer of any active token and to a signed-in session of the console, and `GET /api/v1` names both paths. The console carries a page **API** that renders the document as the server serves it — a block a group of routes, with its parameters and the schema of its body and its answers — and sends a call with the session; a write or a delete asks first.
- **backup** — `capsa backup` and `capsa restore`: the whole store in one command each. One file holds every database the configuration names, each read in one snapshot, and is written with mode `0600`; a restore goes into empty databases alone, whole or not at all, and counts every table against the backup's manifest before it commits. A database a restore could not replay — a ledger that holds a migration this capsa does not carry or whose file changed, or a table no migration of the ledger makes — refuses the backup by name, and nothing is written. `pg_dump` stays the engine's own way.
- **init** — after the database's question the setup asks the embeddings: a hosted provider (its base URL, a key read hidden and its model, the product's default in brackets), the local model through Docker with its measured price, an OpenAI-compatible server that already runs on this machine, or none for now, said as the lesser search by its figure; then a reranker, off unless chosen. A provider chosen is tried once before it is kept — one text embedded, two texts reranked — and one that does not answer is asked about: keep it anyway, choose again, none for now. A key reaches the env file alone (mode 0600): no command line, no output, no log, no error. `--local-embeddings`, or a base URL of the environment, answers its question.
- **store** — `CAPSA_INDEX_BUILD_MEM`: the memory the build of the vector index takes for itself alone, a size with its unit (`512MB`, `1GB`), in the transaction of the build and nowhere else; unset, the server's own value stands. A build whose graph no longer fits its memory is logged as the engine says it, naming the setting; `docs/postgresql.md` holds the build measured against the memory.
- **docs** — `docs/design.md` opens with «The components»: one Mermaid diagram of what is on `main` — the binary and its routes, PostgreSQL with the two indexes, the agents' clients and the bridge, the embeddings endpoint with its mirror, the optional reranker, the console and the reverse proxy — every arrow read from the code
- **api** — a bundle is imported and exported through the HTTP API: `POST /api/v1/bundles/{slug}/import` takes a tar archive in gzip, unpacks it into a private temporary directory and runs the import a directory on the server's disk gets — the lint and its secret gate, the prune and its `yes`, the audit row as a local import's; `GET /api/v1/bundles/{slug}/export` streams the same archive, every file as `capsa export` writes it, with `.capsa/export.json` first naming the cursor of the next export (`?since=`). Both are on `/api/admin` too; no MCP tool carries a bundle. An import is bounded: 256 MiB as it came and 256 MiB unpacked, 100,000 files, a name of 1,024 bytes.
- **users** — a grant names the tool groups a member may use on a base: `slug:level:groups`, the groups among `memory`, `tasks`, `lint`, `core` and `literal`. A grant that names none has every group of the installation — a grant that stands keeps what it gave. The session's token carries them, and one door holds a caller's groups — a token's own or a grant's — to every route of the admin API and of `/api/v1`: a route of a group the caller does not hold is 403 naming the group, `memory` is never refused, and an administrator's session has every group. `capsa user add --bundles` and `capsa user bundles` take and list `slug:level:groups`; `GET /api/admin/me` and `GET /api/admin/bundles` answer the groups of each grant.
- **users** — the first administrator is a setting: with `CAPSA_ADMIN_PASSWORD` set, every start asserts the account of `CAPSA_ADMIN_LOGIN` (default `admin`) — it exists, is an enabled admin, and its password is the setting's, each correction an audit row of the actor `env:admin` — and while the settings name it, no hand changes it: `capsa user add`, `user passwd`, `user role` and `user disable` refuse on that login naming the setting, and `user enable` succeeds as a no-op. An unset password asserts nothing.
- **tokens** — a token may carry an expiry: `capsa token create --expires 30d` and the admin API's `expires_at` (RFC 3339). A token whose moment has passed is refused as a revoked one is — the gate's one answer, 403 — and `memory_whoami`, the listing and the mint's audit row say when it runs out. An expiry is never edited: revoke the token and mint another. No migration: the life is one more field of the token's row, absent when a token has none.
- **ci** — a failure of the stores' test step names its failing tests and prints each one's own lines (sixty a test, then the count of the rest), the packages' summary lines and the tests that skipped with theirs; the tail of the whole run is printed only when none of that was found in the run's JSON.
- **ci** — the govulncheck job runs the scanner as a tool of the module: a `tool` directive in `go.mod` (`golang.org/x/vuln` v1.11.0), the job runs `go tool govulncheck ./...`, and Dependabot's `gomod` updates move the version — no workflow names one by hand again. `make setup` readies a fresh clone: the modules, a pull of the database image the compose file pins by its digest, and the build; CONTRIBUTING.md's first commands are `make setup`, `make test`, `make lint`.
- **init** — the setup ends with the clients it finds: `claude`, `opencode` and `codex` on the PATH are offered by name, and the entry of each client chosen is the bridge's — `capsa mcp` to this machine's server, no database opened by the client — written by the client's own command on a yes and printed otherwise, to be added by hand; where `claude` is found its plugin is asked after, and a command that fails is said while the run ends well. A systemd user unit is written where systemd answers (Linux) and nowhere else. The run ends on stderr in a person's words: what was made, where the home lies, the line each client's entry leaves (`CAPSA_TOKEN`), and the sentence to say to the agent. For Claude Code the setup puts the agent token into the `env` of its settings — the file's other keys as they were written, mode 0600 — so its entry leaves nothing to set.
- **journal** — a call of an MCP tool and a call of a route of `/api/v1` or `/api/admin` is one row of the journal: the token's id and name, the tool's name or the method and the route's pattern, the slug the call names, the outcome and the wall time — identifiers alone. `GET /api/admin/journal` pages it for an administrator; `CAPSA_JOURNAL_RETENTION_DAYS` (90) keeps it; a token's `last_used_at` moves at most once a minute, on `/mcp` and on either door of the API.
- **docs** — `docs/obsidian.md`: the one page for both directions with an Obsidian vault — a vault imports by `--from obsidian`, converted once, and a bundle exports into a sub-folder of the vault, where every file is a note and every link is one Obsidian follows; after edits there is no sync, in either direction. A test pins that an exported bundle opens as a vault: Markdown alone, frontmatter a YAML mapping makes, every link to a path resolved.
- **serve** — `GET /metrics` answers the counts of the process as Prometheus reads them, to a loopback peer alone — as the console's login is reached — and is written by capsa itself, with no client library: the HTTP requests and their latencies by the pattern of the route, the calls of the tools, the searches and their fallbacks by the door and the mode, the asks for vectors and the query cache, the chunks that wait for a vector and the stale ones, the leases released, the audit rows written, and the goroutines, the memory and the CPU. A label takes a fixed set of values written in the code; nothing a request carries stands in a body.
- **admin** — the console's Activity carries a fourth screen, **Journal** (`/journal`): the calls as the route answers them — at most the last hundred rows newest first, filtered by kind, token and bundle, the figures of the rows shown beside them, «Live» polling from the head while the tab is shown. A row holds identifiers alone; what the accounts changed stays the feed's audit rows.
- **images** — `ghcr.io/svetlovtech/capsa-standalone`: PostgreSQL 17 with pgvector and pg_textsearch and the server in one container, for a laptop, a demonstration and a branch's tests — one command (`docker run … -e POSTGRES_PASSWORD=… -v capsa-data:/var/lib/postgresql/data --stop-timeout 60 ghcr.io/svetlovtech/capsa-standalone:17`), one volume, no account of PostgreSQL to make by hand. The entrypoint starts the database through the image's own, makes the two extensions once a start and runs `capsa serve` beside it under PID 1: `docker stop` ends the server and then PostgreSQL cleanly — the server is bounded at fifteen seconds and killed after them, PostgreSQL waits thirty — the container exits with the server's code, and when either of the two dies the container ends. The command gives the container `--stop-timeout 60`, the time the two are given. The CLI is the entrypoint's (`docker exec capsa /usr/local/bin/standalone-entrypoint.sh …`). The workflow builds the image natively on two legs and proves it on each — start, ready, both extensions, `/mcp`, a clean stop; on `main` it joins them under `sha-<commit>` and `17`, and no version tag is made until the release workflow builds it ([docs/postgresql.md](docs/postgresql.md) §1).
- **api** — nine lines of `/api/admin` answer a member at their level and a token at the line's scope: the search, the pulse, a lease, the map, the board, the form, the move, the edit and the reorder are lines of the console alone — behind `read` or `write`, on `/api/v1` never and in its document never. A session reads at `read` and writes at `write` or `owner`, a base not given being 404 as an unknown one; a bearer reaches them with the scope the line names or with `admin`, as every route of `/api/admin`. The routes of the whole installation stay behind `admin`. `docs/roles.md` says each row; the test that walks the table of the routes rules the lines.
- **api** — the six routes of the users under `/api/admin`: `GET` and `POST /users`, and `PUT /users/{login}/password`, `/role`, `/bundles` and `/disabled` — the command line's calls over HTTP, each one call of the service, with its refusals (one status for one cause) and its audit rows under the caller's name. They are the installation's: an administrator's session or a bearer of the `admin` scope, and nobody else. A user is answered with `login`, `role`, `bases` (each with its level), `created_at` and `disabled_at`, never a hash; a password read from the body reaches no log line, no error and no answer.
- **release** — on a `vX.Y.Z` tag the all-in-one image's workflow runs beside the Release workflow and `ghcr.io/svetlovtech/capsa-standalone` gets the server's image's tags under its name — `X.Y.Z`, `X.Y`, `X`, `latest` and `sha-<commit>`, and a pre-release its version alone: the same two legs, built once, each on its own processor and proved, pushed by digest, every tag put on the one image in one command. The all-in-one image's Dockerfile is under hadolint on every event of the Release workflow; the registry job waits for nothing of it.
- **test** — the digest of the database's image is held to one value in the four lines that name it: the compose file's `capsa-db` service, the smoke script's default, and the all-in-one's Dockerfile in its `FROM` and in the label that names its base. A digest moves in one commit; a commit that moves one of the lines alone is red, and the message names every file.
- **test** — `docker/standalone-entrypoint.sh` has a test of its own, on the script as the tree carries it: a copy under the test's directory, its two paths pointed at stand-ins, run by `go test` where a bash of 4 or newer stands and skipped where none does. It holds the stop paths — a stop while the extensions are made (0, no server launched), two stops a fraction of a second apart (the server's code), a server that ignores `TERM` (137 once the bound has run out) — and the host the probe of the healthcheck is sent to for a wildcard bind. No image is built and nothing is pulled.
- **backup** — a backup holds every base's database the registry names: the home's own snapshot says which base lives outside it, whatever `CAPSA_DATABASE_PER_BASE` says, and each is read after the databases the configuration names — its entry in the manifest marked `base`, a key a reader made before it ignores. An installation with no base outside the home gives the archive it gave before. A base whose row names a database the server does not have ends the backup naming the base, and nothing is written. A restore brings each back where the archive had it — a base's database that stands, empty with the two extensions, is a target as the home is, the home loaded first. One the server lacks is made before anything is loaded, from the template, by a role with `CREATEDB` — a template that is missing is stood first, as a start stands it —; one that may not is refused with what an administrator runs, and nothing is written; what a run made is taken back when it fails; an archive that holds a base is refused where `CAPSA_DATABASE_PER_BASE` is `off`, naming the database.
- **okf** — three lint rules of the memory lifecycle: `OKF-W024` (warning), a supersession that reaches no current concept — `superseded_by` names the concept itself or a chain that closes on itself; `OKF-I015` (info), a current concept's link or mapped field that points at a deprecated one, an edge that stands; and `CAPSA-W003` widened to a Task that depends on a deprecated Task, which the claim never takes while the dependency stands. A bundle's hygiene counts the two OKF rules — `supersession_loops` and `links_to_deprecated` on the summary of the bundle named. The registry has 56 rules ([docs/lint.md](docs/lint.md)).
- **adminui** — the screen **Bases** (`/base`, `/base/<slug>`), the fourth of Memory: the bases the session owns, and on one of them an owner's hand — the members and their levels (one grant in one write), the title and the description, the tokens restricted to the base and a token for a member at `read` or at `write`, and the deletion under the slug typed again. The forms do what the bounds do: `owner` is an administrator's to give, an owner moves no owner's grant and takes none off, their own included; a base not given is never asked and a member below `owner` is told whose hand it is.
- **adminui** — the console knows who is signed in: the rail is drawn by the role `GET /api/admin/me` answers. An administrator sees every section; a user sees the sections in which they work — Today, Search, Memory, Tasks, Activity — and never the Administration, whose routes (`/state`, `/tokens`, `/api`) take them to their first screen, the address giving way to it. The session is read again when the page is shown again and when a route answers 403, so a role or a grant that moved is drawn at the next request and nobody signs in again; the release check is asked of an administrator alone, and the foot names the role in words. A screen asks only what the session is answered: the installation's routes — `/status`, the audit log, the query log, the update check — are an administrator's, and a user's Today, Search, the feed, the Pulse, the Board's poll and the Replay never ask them, each saying in a line what it leaves out. An empty screen leads an administrator to New bundle and tells a user who gives a base; the safe fixes of Hygiene are offered to a session that may write in the bundle. The Board's writes and the reader's editor are offered to a session that may store in the base — at `write` or `owner`, and a grant whose tool groups give the screen's group — and a reader's card is read alone, the board and the page saying in a line who does the write; a base the session is not given is never asked — the catalogue, the map, Hygiene, the Replay and the Board answer it in a line with the way back — and its 404 reads the session again as a 403 does. The Users screen (`/users`, an administrator's) lists the installation's users and makes and changes them — made, the password, the role, the bases each at its level and with the tool groups it names, the door. `ui/src/access.js` holds the rule as pure functions, tried by `npm test`.
- **adminui** — a base deleted from the screen Bases lands on the list with its news, and the session is read again: the screen called a function that was no member of the API object, the throw was caught behind the closed dialog, and the page stayed on the base that was gone. A test holds every `api.name(` of the sources to a member of that object.
- **mcp** — a tool asked for a path the bundle does not hold names the paths near it: `memory_get`, `memory_edit`, `memory_deprecate`, `memory_store` (a version expected of a path that is not there), `okf_lint` with a path and the task tools by path answer `not found: <bundle>/<path>; nearest: <p1> (0.93), <p2> (0.71) — …` — at most three with their similarity by pg_trgm above a floor of 0.5, within 512 bytes; no path near enough, the text is as before. One statement in the store, behind the gate of every read: a token restricted to other bundles is answered as before, and no path of another bundle is named. No index, no setting, no model.
- **store** — with a base in a database of its own, every pass the worker runs goes through the home and every base's database of the registry, one database after another: the pending chunks are embedded in the database they wait in, the near edges, the normalised words, the links and the ranks at a start are made in each, and a lease that ran out is released with its task read and written through the store of its base. A cursor of the near pass is one database's. The counts of what waits are one read a database and the sum, and `capsa index` spans with the passes. The server's start brings every base's database to the head as the home's: one that is not on the server is named and the start goes on. A store's pool opens at most four connections at once, the home's as a base's. A database that cannot be opened is named in the log and the pass goes on; with the setting off no path changes ([docs/postgresql.md](docs/postgresql.md) §4).
- **store** — a base may live in a database of its own in the PostgreSQL instance: `CAPSA_DATABASE_PER_BASE`, `off` by default — with it off nothing changes on any path. On, the home database keeps the installation (the accounts, the tokens, the registry of bases) and a base's row in the registry names its database; capsa makes the base from the template database `capsa_template`, at the head of the migrations, and drops the database when the base is deleted. The role needs `CREATEDB` ([docs/postgresql.md](docs/postgresql.md)).

### Changed

- **cli** — the stdio entry of `capsa token create --client … --transport stdio` is the bridge's, the one `capsa init` writes: `capsa mcp` carried to this machine's server — the address `CAPSA_HTTP_ADDR` names — as the token, with `CAPSA_DATABASE_URL` empty and no `ENV_FILE`. No env file is needed, and the usage error that asked for one is gone. The empty database stands over the home's env file, which names it; a file named by `ENV_FILE`, or a `.env` in the client's working directory, wins over the entry — run the client where neither names the database.
- **users** — a password changed ends every session of the user: `capsa user passwd` writes the new hash and deletes the sessions in one transaction, so a password changed for fear of a leak closes what the old one opened — the console answers 401 to the old cookie and the person signs in again. `--keep-sessions`/`-k` keeps them, for a rotation by a script. The command's answer and the audit row of the change (`user.passwd`) carry how many sessions ended and whether they were kept: never a password, never a hash. No route changes a password: the command line is the door.
- **search** — an identifier written in camelCase is found by its parts under the normalised words: `memoryList` is `memory list`, `HTTPServer` is `http server`, and where a digit meets a letter the term is cut too (`bge3` is `bge 3`). On 1,072 questions made from the identifiers of a corpus the word search's R@5 rose from 19.6 % to 84.1 % and MRR@10 from 0.116 to 0.683; on the seventy-five questions of the benchmark R@5 moved from 58.6 % to 60.0 % and MRR@10 from 0.410 to 0.420, no question lost at five (2026-12-11, `docs/benchmark.md`). A base made by the first rule is made again by the worker's pass or `capsa index`, and until then the word search reads a chunk's text. Nothing changes with `CAPSA_FTS_NORM=0`.
- **search** — the normalised words of the word search are on by default: a Russian word is found by its stem, in any case or form. `CAPSA_FTS_NORM=0` is the word search over a chunk's text as written. After an upgrade the worker of `capsa serve` gives a stored base its normalised words, and until the last chunk has them the search reads the text: nothing is found less than before. The setting is the database's, alike on every process that writes into it: a process with it on finds a chunk written with it off by the word search within thirty seconds, and then through its text until the pass has made its normalised words. `capsa stats` counts the chunks that wait (`words_waiting`).
- **search** — a query over 8,192 characters is no longer refused: it is cut to its first 8,192 characters, on `memory_search` and on both HTTP routes, and the answer names `query_runes` — the length the query had — when it happened. The tool's schema carries `minLength: 1` alone; a query of nothing but space is refused as before.
- **images** — the two images take the names they are known by: the server's is `ghcr.io/svetlovtech/capsa-server` and the database's is `ghcr.io/svetlovtech/capsa-pg`. The names they had first, `ghcr.io/svetlovtech/capsa` and `ghcr.io/svetlovtech/capsa-db`, stand as their aliases — the same image under the same tags, moved by the same workflows — until a release says they are gone. `server.json` names `capsa-server`; the tests, CI and the documents name the new names. The registry job reads the release's image under the name first, as a client logged in to nothing, and stops before anything is stamped when the registry has none — a release built before the rename, dispatched again — naming the copy to make.
- **capsa-db** — the database's image is published for linux/arm64 beside linux/amd64: each is built on the processor it runs on, with no emulation, and the two stand under the same two tags, `17` and `sha-<commit>`, which move only when both are built. A pull request builds each and proves it on its own runner, and pushes nothing.
- **config** — the default home's env file (`~/.config/capsa/.env`) is read when `ENV_FILE` names no file and no `.env` stands in the working directory, and there the environment wins over it: a `CAPSA_` setting exported for one command does what it says. No new shell needs `export ENV_FILE=…` after `capsa init` made the default home; a home made with `--home` elsewhere still gets `ENV_FILE=<home>/.env`. `capsa config show` names the file that was read and its rule, and a stdio client entry carries no `ENV_FILE` when the default home's file is the one in use
- **tokens** — a token minted now begins with `sk-capsa-`: the prefix and 32 random base64url characters, 41 in all, shown once and stored as before by the hash of its whole value. The row keeps the first 16 characters as its `prefix`, and the mint's audit row carries that prefix. A token minted before — the `mem_` shape — authenticates as it did: no door looks at a prefix before the lookup.
- **search** — an English word is reduced to its stem under the normalised words: `running` finds `run`, as the forms of a Russian word find one another — the published Snowball English algorithm, written by hand beside the Russian one, and a query's terms by the same function; a term of letters and digits or of two scripts is left as it was. On the seventy-five questions of the benchmark the word search's R@5 stands at 60.0 % and MRR@10 rises from 0.420 to 0.427, no question lost at five (2026-12-12, `docs/benchmark.md`). A base made by the rule before is made again by the worker's pass or `capsa index`, and until then a chunk is searched as it was.
- **images** — the two images take the names they are known by: the server's is `ghcr.io/svetlovtech/capsa-server` and the database's is `ghcr.io/svetlovtech/capsa-pg`. The names they had first, `ghcr.io/svetlovtech/capsa` and `ghcr.io/svetlovtech/capsa-db`, stand as their aliases — the same image under the same tags, moved by the same workflows — until a release says they are gone. `server.json` names `capsa-server`; `docker-compose.yml`, `scripts/smoke.sh`, the tests, CI and the documents name the new names (`capsa-pg` pinned by its digest). The registry job reads the release's image under the name first, as a client logged in to nothing, and stops before anything is stamped when the registry has none — a release built before the rename, dispatched again — naming the copy to make.
- **docs** — a PDF, a scan or an image is read outside capsa, and the documents say why: extraction differs from one production to the next, so no OCR engine is built in; a tool of the operator's writes Markdown and comes in through `capsa import --dir`, `POST /api/v1/bundles/{slug}/import`, `memory_store` or `PUT /api/v1/bundles/{slug}/concepts/{path}` (the README, `llms.txt`, `docs/design.md`).
- **search** — when the words find nothing, the nearest words answer, and the answer says so. A word is still matched whole whenever the words find something; at zero alone — in the hybrid, when neither leg found a row — the chunks nearest to the query by trigram similarity stand in their place, at most twenty over the normalised words under the same filter, with `fallback: "similar"` on `memory_search` and on both HTTP routes. Measured through the product on seventy-five questions of one word with one letter dropped or doubled (2026-12-12): sixty-nine answered where six did, the right concept within five on 7.1 % where none was, and 12.9 % for the same terms spelled right; each of the five negatives answered too, and the mark is what tells it. Migration `0017` installs `pg_trgm` — a trusted extension, created by the upgrade itself where capsa's role owns the database, and by an administrator before it where the role may not ([docs/postgresql.md](docs/postgresql.md)) — and builds a GIN index over the normalised words: 6,992 kB on the benchmark's corpus, built in 1.77 s at the upgrade. With `CAPSA_FTS_NORM=0` the fallback answers nothing ([the benchmark](docs/benchmark.md)).
- **store** — the near pass asks the vector index. The key of a concept's search — the mean of its chunk vectors — is read by one statement and given to the next as its parameter, the limit is a constant, and the statement runs in a transaction with the three settings of the vector search, so the index goes on past its first candidates until the limit is answered, in the exact order of the distance. Before, the pass read the bundle's chunks whole and sorted them for every concept, whatever the size of the bundle. A test pins the plan on a bundle of 3,000 chunks.
- **cli** — the stdio entry of `capsa token create --client … --transport stdio` is the bridge's, the one `capsa init` writes: `capsa mcp` carried to this machine's server — the address `CAPSA_HTTP_ADDR` names — as the token, with `CAPSA_DATABASE_URL` empty and no `ENV_FILE`. No env file is needed, and the usage error that asked for one is gone. The empty database stands over the home's env file, which names it, and a database that an env file names is no second door while the entry's environment names the server: the client may run anywhere.
- **docs** — why the word search is pg_textsearch's: both extensions are under the PostgreSQL Licence, and ParadeDB's `pg_search` (AGPL-3.0) was measured on the seventy-five before it was left — the decision, the benchmark and the image's page say so.
- **cli** — `capsa import` and `capsa export` read the door as `capsa mcp` does: the first source that names a server decides — the process's environment before any file, else an env file — and the token is read from where the server is. The environment's server makes the two commands the server's clients whatever a file names, so a database that an env file names is no second door for them either; with the server in a file alone the file's token goes with it, and a database beside it is refused as before. With no server anywhere they open the database, and what they store and give is the same bytes.
- **docs** — the landing tells capsa for more than one person: its install block starts with `capsa init` and names the images as the README does (`capsa-server`, `capsa-pg`, `capsa-standalone`); two blocks say how a client reaches a server from any system — over HTTP at `/mcp`, over stdio through the bridge `capsa mcp`, and by the HTTP API with its OpenAPI document — and who works around it: an administrator, the owner of a base, a member at `read` or at `write`, and a token made for an account, `sk-capsa-` and never above its rights. The page says what a row of the journal holds, why the word search is pg_textsearch's and not `pg_search` (AGPL-3.0), and that no OCR engine is built in.

### Fixed

- **tokens** — the mint of a token for an account, by the review of the feature: an owner makes no token for an administrator's account — one was made with the `admin` scope it asked for; an owner's token for a member that names no tool group takes the owner's groups on the bases named met with the member's, never a group the owner lacks; a base named twice is named once; no token is made for an account that holds no base, which would be refused at every request; and what the grants in view share is met as the door reads the lists, so a grant narrowed to `core` leaves a token `core` alone, not the `memory` it excludes; a grant that names no group gives every group and takes nothing from what the others share, so a token on two bases is given no group a grant in view withholds, and an owner's token for a member none the owner lacks on one of them. The README names the administrator's default: no `for` is the installation's token, bound to no account.
- **store** — a test of the store compared the grants of a session with the user's row in one order, and the two reads order them differently: each in the order of its own plan. The test compares the grants as a set; a run in two was red on a runner.
- **init** — the setup's probes and its document match the configuration the service will run: the embeddings probe asks the width and the input type the environment or the env file keeps (the product's defaults when none stands or the value is not one), the reranker's probe sends the request shape `CAPSA_RERANK_API` names over the host's guess and needs a usable score for each text it reranks, «None for now» clears a kept fallback beside the endpoint it belongs to and a rerun keeps the reranker's lines of the old file and the environment, and the stopped document names an address whose host cannot be read instead of stopping for it.
- **init** — the values the setup saves are the ones the service reads. A saved setting of a provider is read once, by the probe and by the env file: the environment's when it is not blank, else the file's, trimmed — so a blank value is no value, and the next source stands (a blank `CAPSA_EMBEDDINGS_DIM` over a file's `768` saves `768`). A width the service refuses — outside 64 to 2000, or not a number — is replaced by the product's width, and the document says so. A key the questions cleared that the environment or the old file names is written empty: an empty value is no fallback. With the default home the environment wins over the file, and the wizard cannot change a shell: the document names each exported setting a later command would read over it — a fallback with no first endpoint, a provider's key, a width, a value the shell holds blank — and says to unset it
- **mcp** — the bridge carries who is working: `CAPSA_SESSION`, `CAPSA_HARNESS` and `CAPSA_MACHINE` of the environment `capsa mcp` runs in go to the server as `X-Capsa-Session`, `X-Capsa-Harness` and `X-Capsa-Machine` on every request, so a task claimed through the bridge names the session, the harness and the machine of its holder as a claim over HTTP does. A variable that is absent or blank sends no header; a value a header cannot carry is not sent, and stderr says so once. The registry entry declares the three as optional. The bridge's server is named by the first source that has it — the process's environment, else an env file: with the environment's, no file overrides its two values, and a database that an env file names is no second door. The code that read the three from the environment at the server's own end is gone.
- **init** — the wizard reads as the service does. The width's bounds are one pair: `EmbeddingsDimBounds` in the root package is what `Validate` refuses a width outside and what `capsa init` saves within — the wizard's own two numbers are gone, and a test pins that the wizard refuses what the service refuses at both ends. `ParseEmbeddingsInputType` is the one reading of input_type: the probe reads the saved value as the service does — the same spellings, no space taken off, empty unset — and sends what the service reads. At its end `capsa init` names the file that wins: when a `.env` stands in the working directory and no `ENV_FILE` names a file, one line says that every command run from there with no `ENV_FILE` reads that file first, not the one the wizard wrote; nothing is moved there. A saved `CAPSA_EMBEDDINGS_INPUT_TYPE` the service refuses is never left standing by a run that ends well: the setup asks on or off and writes the answer in its place; one that comes from the environment stops the setup with a usage error that names the variable, its value and the shell it stands in — nothing written, exit 2 — and without a terminal the run stops the same way, naming the file.
- **images** — a `docker stop` of the all-in-one is answered well in the two windows where it was not. A stop that came while the defaults were made ends before the server is launched, with 0; a stop in the instant of the launch is no longer forwarded there — the entrypoint asks the server again while it waits, so a TERM lost in the launch is followed by another and the server's code is the container's; and the database's address is built one piece by one simple command, since three command substitutions in one word ended bash 5.2 with 2 when a stop came between two of them. The handler of a signal marks the stop and does nothing else, and the loop that watches the two is woken at least every second: a stop recorded just before its wait began — a signal handled already, which ends no wait — is answered within a second, where the container stood until `docker stop` killed it ([docs/postgresql.md](docs/postgresql.md) §1).
- **adminui** — the console read in a browser (1440 and 390, headless Chromium): a heading no longer stands against the action row that ends the section before it — a line of help that ends a section leaves a section's width under it (`--space-6`, 28px), on every screen; on a phone a user of Users is a card, every action reachable and the age on one line; a member below `owner` reads a base's page in the order of every screen, with the way onward to the base's catalogue. On a phone the five wide tables of Hygiene — the list, by folder, by type, by writer and the findings — are cards, a row's key its title and every count named by its column: each was cut inside its card at 390.

### Removed

- **mcp** — `capsa mcp` no longer serves from a database: it is the bridge of a server, named by `CAPSA_SERVER_URL`, and the one door it walks. Without the setting it is a usage error (exit 2), a database named alone or not at all alike; with `CAPSA_DATABASE_URL` named too it refuses, as every door-walking command does. The commands that open the database (`capsa serve`, `doctor`, `token`, `import`, `export`, `lint`, `index`, `stats`) run where the database is, unchanged.

## [0.5.2] - 2026-12-11

A patch release on 0.5.1: a server that already preloads another library starts again after `capsa init --database`, four more defects are fixed, the database's server preloads two of PostgreSQL's own libraries that show where the time goes, and the documents say what capsa is and how the data is protected.

### Added

- **capsa-db** — the database's server preloads `pg_stat_statements` and `auto_explain` beside `pg_textsearch`, wherever the repository starts the image: `pg_stat_statements` is on and shows where the time goes without a load test, and `auto_explain` is loaded and off (`auto_explain.log_min_duration = -1`); under the shipped settings no parameter of capsa's statements reaches the server's log. A plan that auto_explain logs carries the values of a custom plan, so it is turned on for a time, by an administrator, and off again; its guard (`auto_explain.log_parameter_max_length = 0`) stays beside the preload, because the module's default writes every parameter of a statement into the server's log. The binary reads neither. `pg_stat_statements` tracks no utility statement (`track_utility = off`): its text is kept as it was written, and `capsa init` names a role's password in one.

### Changed

- **docs** — `llms.txt` at the root says what capsa is by the convention of llmstxt.org: one short page of sections of links — what capsa is, and what it is not by choice. The Pages workflow copies it onto the site, and the README names it beside the install page for agents. The eleven link definitions of releases whose tags are gone (`[0.4.0]` … `[0.2.0]`) are dropped; the next release writes its own.
- **docs** — the landing says what capsa is, and its quick start names the password the compose file requires.
- **docs** — The README, the benchmark and the CHANGELOG tell what capsa is: one store, for whom — one person or a small team and their agents — and what capsa leaves to the agent (a PDF, an image or a binary; TLS and the rate limiting of the HTTP routes; the restoring of an old version).
- **docs** — storage is described by its protection: the places of the README, `SECURITY.md`, `docs/hardening.md`, `llms-install.md` and `llms.txt` that described the store as unprotected say how the data is protected instead, and a test pins the rule.

### Fixed

- **config** — `CAPSA_EMBEDDINGS_DIM` over 2000 is refused when the configuration is read: pgvector's index over `vector` takes up to 2,000 dimensions, so a width of 2001 to 4096 passed the old range check and left the store unable to open (the start answered SQLSTATE 54000). The refusal names the reason and asks the model for fewer.
- **store** — a concept that stops being a Task carries no rank: written again as a concept of another type, it kept the rank it had as a task, and `capsa export` wrote it into the file's frontmatter. The update of a concept makes its rank NULL, as the insert always did.
- **store** — the schema's lock is not left to a connection pool: when the release of the ledger's advisory lock failed under a pool of one connection, the connection went back to the pool with the lock, and every later start of the schema waited on it. The connection is discarded first — the end of its session releases the lock — and the holder's process is ended after, from a connection the pool can give.
- **api** — the status names every group that is on for a configuration built by hand.
- **init** — a server that already preloads another library (`pg_stat_statements` is the common one) starts again after `capsa init --database`: its `shared_preload_libraries` line was written as one name, and the server refused it at its next start; the line is written as a list now, each library a name of its own.

## [0.5.1] - 2026-12-11

The search narrows further — by a concept's last change in the store, by its frontmatter and by every tag of a list — and three defects of the store are fixed: a vector stored late by a model that was replaced, and two ways a write could stand in a cycle of locks.

### Added

- **search** — `memory_search` takes `tags_match` (`any`, the default, or `all`): `all` keeps only the concepts that carry every tag of `tags`, `any` one that carries any of them.
- **search** — `memory_search` and the HTTP API's search take `updated_after` and `updated_before` (the two shapes of time `created_after` takes): only the concepts last changed in the store between the two times — a first write is `created_*`, a last change is `updated_*`, and a later write moves it alone.
- **search** — `memory_search` and `memory_list` take `where`, an object of strings: only the concepts whose frontmatter carries every key with the value as its scalar text; a key whose stored value is not a scalar never matches, and an empty object is no filter.

### Changed

- **ci** — the coverage gate of CI and `make coverage-gate` reads 65 % (it was 70 %): the statements of the store's suite (`internal/store/storetest`) run from another package's tests, where the profile does not count them as covered, and the tree read 70.0 % by a hair.

### Fixed

- **store** — a late answer of a model that was just replaced stores nothing: a vector's write (`SetChunkEmbeddings`, and the sidecar's `StoreChunkVectors`) takes the adoption's lock in a transaction of its own and stands only while no adoption names another model; the chunk stays in the page of the adopted model, where before it left the page with a vector no search ranked and no pass made again.
- **store** — a write that was the victim of a cycle of locks takes the round again: the server's 40P01 is what `race` answers for as it does for 23503 and 23505 — in the driver's error and in the store's own — and `writeConcept` sends the write again, `writeRounds` times at most; where before the write answered the deadlock. `adoptModel` and `DeleteBundle` take their round again under the same bound.
- **store** — an adoption no longer holds a concept's chunks while it waits for its row: `adoptModel` takes every concept's row (`queueAllForNear`) and then the chunk rows (`flagStaleVectors`), the order of a write, so the two never stand in that cycle.

## [0.5.0] - 2026-12-11

### Added

- **init** — one command, two ways: with `--docker` the compose file's two services are started and waited for — capsa and its PostgreSQL 17 database, the database the repository's image pinned by its digest, the data on a named volume; with `--database`, the address of an existing PostgreSQL server, `capsa init` prepares it as a superuser's connection can: the `shared_preload_libraries` line for the server's next start, a marked role with a generated password, its database, the two extensions, and the ledger as at every start; what no SQL can do — the extensions' packages and the restart — is named for the administrator, and a second run finishes.
- **adminui** — the Bundles block of System — Tokens shows a bundle's manifest: a read-only bundle says «read-only», a bundle whose fields make edges says «N fields mapped» and opens the pairs with the write policy; nothing of it is changed there, the bundle's `index.md` is the way.
- **bundle** — `x-capsa-write: read_only` in a bundle's manifest makes the bundle read-only for every token: a write through MCP, the console's editor or `capsa lint --fix` is refused with the reason and the way, and only `capsa import` writes it.
- **import** — a file is not stored over a change made in capsa since the last import: the document counts it `kept` when the file did not change and a conflict when it did, and `--yes` takes the files of a conflict. Under `--prune` a concept written in capsa since stays, counted `kept_native`.
- **server** — `capsa serve` says whether a newer release is out: it asks GitHub for the latest release once a day and `GET /api/admin/update` answers the running version, that release and whether it is greater (`POST /api/admin/update/check` asks again, at most once a minute); `CAPSA_UPDATE_CHECK=off` turns it off.
- **adminui** — System — State has a Release figure and the shell's foot names the running version: a newer release is said once, in the accent ink, with a link to its page; «Check now» asks the check again, and a failure is a quiet clause.
- **adminui** — System — State names a configured reranker's two switches and the installation's tool groups as the server has them; `GET /api/admin/status` answers `tools`, the groups that are on.
- **admin** — every call to the embeddings endpoint and to the reranker is counted per day in the database — the calls, the errors, the texts and the tokens the provider's answer reported — and `GET /api/admin/usage?days=N` answers the rows with their sums, in dollars at the operator's price where `CAPSA_EMBEDDINGS_USD_PER_MTOK` or `CAPSA_RERANK_USD_PER_MTOK` names one.
- **search** — `memory_search` and `memory_grep` take `created_after` and `created_before` (a stamp with its offset, or a full date): only the concepts first written between the two times, in the vector and in the word mode.
- **api** — `GET /api/v1/search` takes what `memory_search` takes: `path_prefix`, `stale`, `created_after` and `created_before`.
- **adminui** — System — State has «Use of the models»: what the embeddings endpoint and the reranker were asked, today and over 7, 30 or 90 days — the calls, the texts and the tokens the provider's answer reported, and an estimate in USD at the operator's price; with no price the tokens stand alone, and the console writes no setting.
- **config** — `CAPSA_DATABASES` names the other databases of the installation: `name=address`, apart by commas, each address a PostgreSQL connection string in the URL form that carries the database's own credentials; `capsa config check` asks each of them after the home — reached, the two extensions, the library and the ledger at the binary's head — and `config show` and `config export` carry the table. Nothing is stored in or read from one yet.
- **doctor** — `capsa doctor` and the home of `capsa config check` examine a PostgreSQL database when `CAPSA_DATABASE_URL` names the door: the server's version, the two extensions and the preload library — a missing one is a failed check with what an administrator runs once —, the ledger brought to this binary's head as at every start, the role's right in its schema, the server's `fsync`, the transport and the stored vectors. The flags, the statuses, the exit codes and the shape of the report are as they were; no detail carries the address, and the report's is masked.

### Changed

- **backup** — a copy of the data is `pg_dump`: of the home database and of each `CAPSA_DATABASES` names.
- **tests** — the suite runs against PostgreSQL alone: a container of the repository's database image (`PG_IMAGE`), a server of the host's own (`PG_BIN`) or an adopted one (`DATABASE_URL`); without one of the three the tests say so and skip.
- **adminui** — System — State names the database: the server's version, the two extensions with theirs, and the ledger (applied, pending). Identifiers and versions, never an address.
- **search** — the hybrid of the vector search and the word search is the search's default: both legs are asked at once under one filter and their orders are fused by reciprocal rank at k = 60; a hit's `score` is its rank's share. `memory_search` takes `mode` (`hybrid`, the default; `vector`; `word`), the HTTP API's search the same, and `capsa eval run --mode hybrid` asks it. One leg failing leaves the other to answer, and `fallback_reason` names which.
- **smoke** — `scripts/smoke.sh` walks PostgreSQL: it starts the repository's database image (pinned by its digest, the preload line on the server's command, the two extensions made by the first start's init script), or takes `SMOKE_DATABASE_URL`.
- **build** — the toolchain `go.mod` names is go1.27.5 (released 2026-12-08): `net/http`'s GO-2026-7052, CVE-2026-97047, is fixed there.
- **mcp** — the server's instructions are a working agreement: five rules — search before you decide, a task is a capsa task, store while the context lives, capsa is the store, no secrets — a rule that names a tool sent only to a token that has it (the task's needs `task_create`, the store's `memory_store`), the text of `CAPSA_INSTRUCTIONS_FILE` standing after the agreement instead of replacing it, and every tool's description saying when to reach for it.
- **adminui** — the Board is three columns by what a task needs — Ready, In progress, Needs a look — with a narrow Closed rail and Waiting folded under Ready; `/board` is every bundle's tasks in one Board, a card is read in one second and its menu names the transitions its state allows.
- **search** — a configured reranker has a switch per mode: `CAPSA_RERANK_WORDS` (on) and `CAPSA_RERANK_VECTOR` (off) decide whether it orders the answer of the word search and of the vector search, the admin route's `rerank=on|off` chooses for one search, and `CAPSA_RERANK_TIMEOUT_SECONDS` bounds one call (30 s by default).
- **compose** — the capsa container takes `CAPSA_RERANK_WORDS`, `CAPSA_RERANK_VECTOR` and `CAPSA_RERANK_TIMEOUT_SECONDS`.
- **adminui** — the Search screen's reranker control chooses Default, On or Off for one search, and Default sends no `rerank`, leaving each leg to the server's switch.
- **import** — a run that changed nothing writes no row in the change feed: the row is written when a file was stored, the bundle's own record changed or a link became an edge, so `memory_changes` no longer shows an import of an unchanged directory.
- **docs** — `docs/hardening.md` is the guide to protecting an installation, for an agent that installs: what the compose file protects as it comes, what it does not, three ways to reach `/mcp` from another machine and five lines at the install, which the install page and the setup skill repeat.
- **docs** — the benchmark says what each figure is: a public set anyone can rerun from a clone (NFCorpus, SciFact, RuBQ 2.0), the authors' private corpus or the answer's quality; the README and the landing say the corpus is private beside 80 %, and a section says how to measure on a corpus of your own and to share the result in an issue with the label `benchmark`.

### Fixed

- **import** — a run whose own row the store refuses answers `complete: false`: the row is the one awaited write of the run, and nothing durable says the run is complete while it did not land.
- **adminui** — a search run again from the query log sets the Search screen's reranker control to the reranker it ran with, On or Off, and the next search sends the same.
- **tasks** — a task held by another token is refused by its own words, the task and the holder; a refusal never says that a token may not access the bundle it is reading.
- **eval** — `capsa eval run --rerank MODEL` asks the reranker on every question of its arm, whatever the switch of the mode says; the report names the model only when it ordered an answer, and a run where it ordered none exits 1.
- **adminui** — the console's texts name `memory_store` as the catalog does: the empty states of Browse, Hygiene, Map and Replay, and the help of the `write` scope on Tokens, which names the writers a token gets.
- **lint** — `OKF-I014`'s message names `memory_store`, the tool that refuses a file without frontmatter.
- **bearer** — the console, its files, the root and the routes of the login answer 404 from a name in `Host` that is not loopback, from a loopback peer too: `/api/admin/logout` and `/api/admin/me` as a browser under another name asks them, and the rest of `/api/admin` is not touched; `localhost` or a loopback address is answered, and a proxy on the loopback sends a loopback `Host`.
- **api** — a bundle outside a restricted token's list answers as an unknown one on every write, 404 on every route of `/api/admin` and `/api/v1` and `not found` from every write tool of MCP, as its reads do: a token learns no slug it was not given, and 403 stays for a scope it lacks, a read-only bundle and a task another token's lease holds.
- **search** — a query is at most 8,192 characters on `memory_search`, `GET /api/v1/search` and `GET /api/admin/search`: a longer one is refused with its length and the bound, never its text (400 over HTTP), and nothing reaches the embeddings endpoint.
- **clients** — capsa follows no redirect from the embeddings endpoint, the reranker, the release check or the probe of `capsa ready`. The error of each is a class — a status with its code, a transport error, a timeout — and never the provider's own text or address, which its own log keeps. An endpoint reached through a redirect, http to https or a proxy, now fails with its status: name the address it ends at.

## [0.4.0] - 2026-12-09

The episode log is gone and an agent stores while the session lives — with events over the change feed, a bundle's manifest, a field that makes an edge and a narrower search.

### Added

- **import** — a bundle's manifest, `x-capsa-links` and `x-capsa-write` in the frontmatter of its root `index.md`, is kept in the bundle's settings and written into the `index.md` an export makes: a bundle carries it through export and import.
- **lint** — `CAPSA-W008` names a manifest value of the wrong shape (a warning: that import stores no manifest) and `CAPSA-I018` a key under capsa's prefix that capsa does not know (an info).
- **mcp** — `memory_changes` takes `path` with `bundle`: the changes of one concept alone, after a cursor or from a time, where an agent read the whole feed and kept its rows.
- **mcp** — `memory_get` takes `section` (one section by its heading, as `memory_edit` names it) and `version` (the file as it was written then): a caller reads the part it needs instead of paging a file by bytes.
- **mcp** — the Events extension (`io.modelcontextprotocol/events`) over the change feed: `events/list`, `events/poll` and, on `/mcp`, `events/stream` — each change sent as a frame of identifiers under the token's restriction, with a heartbeat; [docs/mcp.md](docs/mcp.md) §6a is the contract.
- **adminui** — the Map's control «Links · Near»: a bundle's near edges on its canvas — each concept's three nearest by meaning, in the muted ink — read when Near is chosen the first time; a star's reader names its three nearest with their scores, and the graph's route answers them with `near=1`.
- **links** — a frontmatter field that `x-capsa-links` maps is an edge of that kind: made at an import, at a write and by the relink pass, and answered by the map and by `memory_get` with its kind. `CAPSA-W009` (a warning) names a value that is not a concept of the bundle.
- **search** — `memory_search` and `memory_grep` take `path_prefix` (only the concepts under a path) and `stale` (`only` or `exclude`): both hold in the vector and in the word mode, and the answer's `filtered` says how many candidates `stale` took out.

### Changed

- **admin** — a session's token is named by the login of its user: a write made from the console is audited as `admin:user:<login>`, a lease it takes is held by `user:<login>` and its generation stamp is `capsa/user:<login>`; a session that carries no login keeps a name by the user's id.

### Fixed

- **search** — the near pass asks a concept's own chunk count plus 13 rows, so a concept of many chunks gets its three nearest too, and a concept whose target was rewritten while a page was made waits again: one read follows each page's write.
- **mcp** — `memory_get` answers content again once its neighbour and near rows are cut to the byte budget: the window of the content is made again after each cut.

### Removed

- **adminui** — the Queue, with Today's and the Map's notes: the console reads no episode log.
- **mcp** — `memory_remember`, `memory_inbox` and `memory_consolidate` leave the catalog with the `consolidate` group: `CAPSA_TOOLS` naming it is refused as removed. `derived_from` leaves `memory_store`, `memory_edit` and `task_create`, and nothing reads a file's `x-capsa-derived-from`. An agent stores while the session lives — a concept, a draft when its place is unsure, or a task — and `skills/capsa-consolidate` is removed.
- **api** — the routes of a bundle's episodes leave `/api/admin` and `/api/v1`: the log, the inbox, the funnel, one episode, the mark and the append; `episodes_waiting` leaves the status and `derived_from` the edit's body.
- **service** — the episode queue leaves the service: the inbox, the mark, the backlog vectors and the worker's pass of them. `memory_health` answers the hygiene alone — `episodes_waiting` leaves a bundle's line and `backlog` the block.
- **mcp** — `memory_put`, the former name of `memory_store` since 0.2.0, is an unknown tool: a former name stood for one release.
- **cli** — `capsa hook session-start` prints no line of the waiting episodes, and `capsa lint` no «Backlog» line in the text format.

## [0.3.8] - 2026-12-09

Near edges on every concept and `near` on `memory_get`, two hooks for a host's session with a plugin for Claude Code, the `capsa-curate` skill, a card of the open work on Today, and an import that answers one document when its indexing step fails.

### Added

- **cli** — `capsa hook session-start` prints where the work stood for a host's hook — the open and the held tasks, the last changes and the count of the waiting episodes, identifiers alone — and `capsa hook pre-compact` prints the line that names the checkpoint skill; both fail open.
- **cli** — the plugin of Claude Code installs the two hooks: `claude plugin marketplace add svetlovtech/capsa`, then `claude plugin install capsa@capsa`; [docs/hooks.md](docs/hooks.md) says what each host does with what they print.
- **search** — near edges: each concept's three nearest of its bundle, made by the worker and by `capsa index` from the vectors it already has, with no provider and no model asked. `memory_get` answers them with `near: true` (`near_pending: true` until they are made), `capsa index` counts them as `near_edges` and `capsa stats` counts what waits as `near_waiting`.
- **skills** — `capsa-curate`: a maintenance pass over a bundle — the concepts without a link, the pairs on one subject, what is stale and the linter's fixes — as one plan, and a write only after the user's yes.
- **cli** — `capsa hook pre-compact --summary` prints the instruction for a compaction summary: what the summary keeps for the thread to survive, and the resume skill that finds the thread again; the plugin of Claude Code calls it.
- **adminui** — Today names the open work: a card with the tasks in progress of every bundle — who holds each, since when, until when — and the open ones, at most eight rows, each a way to its bundle's board.

### Fixed

- **import** — `capsa import` answers one document when its indexing step fails: the files are stored and the chunks that were embedded are counted in it.

## [0.3.7] - 2026-12-09

The console's palette, its new look and Replay, `capsa init --data-dir`, `memory_health`, the export of a
bundle's vectors and a revoked token's name that is free again.

### Added

- **adminui** — the palette: Ctrl+K (⌘K on a Mac), `/` outside a text control or «Find…» in the rail opens one field over every
  screen, bundle and concept of every bundle — whatever their status and whatever a page's filter hides — found by path, title and
  description, in the query's other writings too (the look-alikes of a path, the other keyboard's layout); a choice opens the
  screen or the reader through the leave guard. Every dialog of the console now returns the focus to its trigger on Escape.
- **mcp** — `memory_health`: the hygiene of a bundle over MCP — a bundle's islands, giants, dangling targets, stale
  and the rows by folder, by type and by writer, or one line of figures a bundle when no bundle is named. A read tool of
  the `lint` group: it shows no finding a line (`okf_lint`'s) and writes nothing.
- **skills** — `capsa-resume` and `capsa-checkpoint`: an agent reads where the work stood at the start of a session, and writes it down before its context is lost.
- **docs** — `llms-install.md`: one short page from which an agent installs capsa, from the install to the first search.
- **docs** — how many bundles to make: one for a person's memory, a split only where an agent must not read the other part, and how two are joined; `capsa init` says it after the import that made a bundle.
- **adminui** — Replay, the third screen of Activity (`/admin/replay`): a bundle's concepts as the Map's stars, played event by event over
  its change feed, its notes and its searches, with Play, a speed, a scrubber and a window of 30 days, 90 days or all; the same frame is a list
  under the canvas.
- **adminui** — a concept opened from the catalogue, the Search's hits or the Map's list has a line on its pane: where it stands in the list, and Previous and Next. `j` and `k` are the two ways; Escape returns to the list, the Search's results as they were.
- **export** — `capsa export --vectors` (`-v`) writes a bundle's vectors beside its files, in `.capsa/vectors.jsonl.gz`. An import of that directory stores the vectors of its own configured identity — model, recipe and width — whose hashes equal the bytes it stored, instead of embedding the bundle again.

### Changed

- **adminui** — the last class name that no rule and no script read is gone from the console's shared view.
- **search** — a logged search keeps the concepts it found: its row of the query log stores the keys (`slug/path`) of the first eight
  hits of its answer, a concept once, in the answer's order, and the admin API's `/queries` and `/queries/{id}` answer them as `hits`
  beside `token_id` and `bundle` (each absent when the row has none). Identifiers only — no text, no score; a row written before
  holds none. The write stays unawaited, without a counter and without an audit row; the fold, the statistics and the retention are
  as they were.
- **docs** — the release notes and `go.mod` say only what a reader does now: where the server listens, where the data
  stands, how it is backed up.
- **adminui** — the console takes a new look: an indigo accent on warm neutrals in both themes, the system sans for
  the headings, cards with a border and one radius, a top bar with the place and the instance's address, and a rail
  in three groups with an icon each. Today is a page of cards: the knowledge index, the totals, the bundles, the
  newest changes and each bundle's newest notes; the other screens, their routes and the login are as they were.
- **adminui** — the State screen's card of the content says how the data is protected ([docs/hardening.md](docs/hardening.md)).
- **cli** — the help of `capsa` and `capsa init` says how a key is kept out of a flag and the output, and nothing of how the content is stored.
- **docs** — the README, the landing page and the setup skill say it in plain words: what capsa is, how to get it
  and connect a client, then the tools, the settings and the commands as tables to look a thing up in.
- **adminui** — the console's code nothing uses is gone: three selectors no element wears, six exports nothing
  imports, two helpers nothing calls and an import never rendered. Nothing changes on a screen.
- **adminui** — nine class names that no stylesheet defines and no script reads are off the console's elements: five on the
  Notes screen (the queue), one in the browser and two in the reader, one on a search's hit, one on the pulse's table.
  Nothing changes on a screen.
- **cli** — `capsa import --prune` deletes more than a tenth of a bundle only with `--yes`: without it the files are stored, nothing is deleted and the command exits 1 naming the paths.

### Fixed

- **tokens** — a name is free again once the token that held it is revoked: the next token may take it, `capsa init`
  run again makes a token of its names again, and `id` tells two tokens of one name apart — on every audit row and as
  `token_id` beside `actor` on a change of the feed. `capsa token list` lists every token under the name it was
  called, the revoked ones included.

## [0.3.6] - 2026-12-08

`capsa init`, the secret gate at the import, the compose files of the published image and a checklist of a setup
skill: what an agent that installed capsa on a fresh host wrote down.

- **cli** — `capsa init`: one command from nothing to a working capsa — the home's env file written first (`0600`;
  every later command on the host is given `ENV_FILE=<home>/.env`), a server started by Compose from the two compose
  files the binary embeds and waited for, the
  console's login (the password read with `--password-stdin`, or generated without a terminal and shown once), two
  tokens shown once (`admin`, `agent`), an import through `capsa import`'s door and a client handed the agent token
  with `--apply`. The compose file runs the published image and builds nothing — one file, fetched into an empty
  directory, is a whole install — and a second file, `docker-compose.host.yml`, puts capsa on the host's network so
  the console answers a browser on the host; the HTTP port of both is `CAPSA_HTTP_PORT`. `token create --apply` runs
  the client's own command for the entry (OpenCode, Claude Code, Codex) with a reference to `CAPSA_TOKEN` — Codex
  over stdio alone takes the token in its arguments — and keeps its token through an interrupt.
- **lint** — The gate at the import: `CAPSA-W007` names a line that looks like a secret — a private key, a JWT, a key
  by its vendor's prefix, a value assigned to a secret's name — and `capsa import` refuses the directory before
  anything is written unless `--allow-secrets` is given (`capsa eval run` takes the flag too). The gate asks of the
  very bytes it stores, reads every match of a line and scans index.md and log.md. `capsa import` and `capsa lint
  --dir` take `--exclude`, and the import's lint names the five rules most of its findings come from. The registry is
  51 rules.
- **server** — A request for the console that is refused is one line in the log — the peer's address and the route's
  name, at most one line a minute — one line at start says when the bind is not loopback's, and `GET /` leads to the
  console from loopback: the 404 behind a container's published port is no longer silent.
- **adminui** — A locked dialog holds its quiet way out while its request is in flight.
- **docs** — The setup skill is a checklist around `capsa init` (149 lines); its Troubleshooting table is
  `docs/troubleshooting.md`; the README, the skill and the landing name no release's number — the current release is
  on `releases/latest`; the counts are held by tests; `install.sh` says what failed.

## [0.3.5] - 2026-12-08

The console's old windows in milliseconds, every dialog that stays until its answer, a catalogue that opens
filtered, and the hygiene of a bundle kept as files.

- **adminui** — Every dialog that runs a request stays until its answer — Escape and the backdrop do nothing while it
  is in flight, and a confirm that closes on its answer holds until it comes. The catalogue's route carries its
  prefix and its type: a folder's row on Hygiene opens the catalogue filtered.
- **lint** — The hygiene of a directory: `capsa lint --dir` ends with the block a stored bundle gets — the counts by
  folder, by type and by writer, the keys most used, the targets most wanted — from one grouping in `okf` the
  service shares.

## [0.3.4] - 2026-12-08

A write that shows what it nearly repeats, a feed that opens at a time, and the findings of a bundle under its
hygiene.

- **mcp** — `memory_store` of a new path answers `near`: up to three concepts nearest to the new one — one search by
  its title and description, no refusal — so a writer updates instead of writing beside. `memory_changes` takes
  `since_time` beside the cursor: the feed opens at the first change at or after a time.
- **adminui** — The findings under the hygiene: a bundle's lint findings fifty a page, by rule, each a way to its
  concept, and the safe fixes in one button behind a dialog that stays while its request is in flight.
- **api** — The episodes' route takes `until`: a window of the log through the admin API.

## [0.3.3] - 2026-12-08

A search that answers files, a linter that sees the mess, the hygiene of a bundle in one answer and on a screen, and a
task that hands itself on.

- **search** — A page of eight hits holds eight distinct files whenever its candidate pool has them: `diversify` keeps
  one chunk of a concept among the first eight hits, where it kept two among the first five and capped nothing after.
  A file's rank among the distinct ones of an answer does not move; an answer may hold a file the old rule cut at fifty.
- **lint** — Five hygiene rules, none an error: a frontmatter key outside the vocabulary and not `x-` (a warning — the
  spec asks `x-<producer>-<name>`), a body over 32 KiB, an island with no link in and no link out, a title of one word,
  a title two concepts share; the registry is 50. The linter ranks the missing link targets by the links that point at
  them. **The hygiene of a stored bundle in one answer** — the counts, then the same counts by folder, by type and by
  writer, the keys most used, the targets most wanted, the backlog: `capsa lint --slug` prints it and
  `GET /bundles/{slug}/hygiene` answers it.
- **adminui** — Hygiene is Memory's third screen (`/admin/hygiene`): a bundle's figures with their reasons, the three
  tables with their shares, the keys and the targets, a way to the findings. A cut table keeps its columns' width on a
  narrow screen: every cell a floor of four characters, a path's twelve.
- **tasks** — A handoff goes with the release: `task_update` with `action: release` takes `handoff`, a note of the
  task's journal written in the release's own guarded request, and the next claim reads it first. The context on a
  claim: `task_claim` with `context: true` answers the concepts nearest to the task's title and its dependencies — one
  search, no model.
- **docs** — The benchmark reads the line-up by the rank of the gold file among distinct files and measures the 9b of
  the default's family; the default stays `pplx-embed-v2-context-0.6b` by the owner's ruling.

## [0.3.2] - 2026-12-07

The console on a narrow screen, and Activity's latency read from the server.

- **api** — `GET /api/admin/pulse?days=` answers the latency's p50 and p95 of the window whole — `p50_ms` and
  `p95_ms` beside the hours': the nearest rank over every search of the window, over the newest alone when the
  window holds more than capsa read, zero when it holds none.
- **adminui** — Under 760px the rail is one control («Menu · <the current section>»), the board a list by a status,
  a table's first column stays while the rest scrolls inside its wrapper, and the timeline's last label is whole at
  every width. Activity's head takes its two figures of the latency from the pulse's count — the server's when it
  counted the window — and no more from the rows of a cut listing.
- **docs** — AGENTS.md's roadmap says what the tree has: the embedding recipe `v2` is the default since 0.2.0, and
  the reranker is not adopted (2026-12-07) — it stays opt-in and off by default.

## [0.3.1] - 2026-12-07

The query log's retention, the console by its seven tasks, a fix at the door, and the repository without its
working paper.

- **server** — The query log has a retention: the worker folds it into the statistics' counters and deletes the
  folded rows older than `CAPSA_QUERYLOG_RETENTION_DAYS` (30 by default; `0` keeps every row) — before, nothing
  folded or pruned it but `Stats`, and a server grew with its searches.
- **adminui** — The console names seven tasks: Today, Search, Memory, Tasks, Notes, Activity, System on the rail,
  the six screens with a switcher of two links under the lede; `/board` is every bundle's board, and a bundle
  without a task is watched; the catalogue is whole by default, «Current only» the filter; the Tokens screen takes
  a token's tool groups. No route moved and no heading changed.
- **api** — The five loopback-only routes answer every method from a peer that is not loopback as an unknown path
  does — the status, the body and the `Content-Type`.
- **docs** — `docs/benchmark.md` is the one document behind the README's figures; `docs/journal/` and `docs/eval/` leave the repository.
- **ci** — The CodeQL analysis is a gate on every pull request and push, and its weekly run cancels no push's.
- **site** — Yandex Metrika on the landing, by the owner's decision: one third-party script, the snippet as a file.
- **fixes** — The listings of every bundle and of every token read under a limit; `capsa doctor` says `queries.unbounded_scans` in capsa's words; a bundle without a task is watched on `/board`.

## [0.3.0] - 2026-12-07

The console rebuilt around the user's tasks, an HTTP API for automations, and Skills gone.

- **adminui** — The console by the user's tasks: **Today** comes first (whether capsa is answering, and how the search
  stands), **Notes** is the episode log's own screen with the mark on the row, **State** names one cause and one remedy —
  an Issue line says why the embeddings provider did not embed, by class and never by a message — **Tokens** has a preset
  above the scopes, `When` tells time one way on every screen, and a dotted route opens the concept: no dead end without a
  way home (`internal/adminui/DESIGN.md`).
- **api** — An HTTP API for automations under `/api/v1`: the admin API's handlers mounted a second time, each behind the
  least scope that fits it, with the token's bundle restriction on every route, an index of the routes the calling token may
  call, and one contract generated from the handlers' own types ([`docs/api.md`](docs/api.md)). `/status` carries the
  provider's failure as a class, and the episode log takes its four filters on both doors.
- **skills** — Skills leave capsa: the tools, the scope, the type, the files, the routes and the flags.
- **fixes** — A token minted under a taken name is a 409 with its reason; `ErrExists` says what is taken; the OpenAPI
  document keeps every method of a path; the README's figures are read from their reports; the registry entry's package
  carries its version where the registry takes it.
- **docs** — One configuration offered — the shipped values — and
  the fusion arms measured on the default model.

## [0.2.0] - 2026-12-06

- **search** — A search by meaning and by words, and no LLM is called in either.
- **embeddings** — The default model is `perplexity/pplx-embed-v2-context-0.6b` — open weights under MIT, about
  0.02 USD a million tokens — at `CAPSA_EMBEDDINGS_RECIPE=v2` (the concept's title before the chunk's text) and
  `CAPSA_EMBEDDINGS_DIM=1024`. A vector's identity is the model, the recipe and the width, recorded per chunk, and
  `capsa index` makes again one of another identity. `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`, a same-model fallback
  endpoint, the cache of the query vectors and `CAPSA_FTS_NORM` (the Russian normalisation of the word search,
  opt-in).
- **mcp** — The MCP server on the official Go SDK, revision 2026-07-28: a stateless core at `/mcp` and the same
  tools over stdio (`capsa mcp`), in five groups on by default (`CAPSA_TOOLS`), an `outputSchema` a tool, a byte
  budget on every answer (`CAPSA_MCP_MAX_RESULT_BYTES`), `expected_version` and `changed` on every write,
  `memory_edit`, `memory_changes` and `memory_grep` (a literal search, the group `literal`, off by default);
  `memory_put` is `memory_store`; a token carries tool groups of its own (`capsa token create --tools`). The
  contract is [`docs/mcp.md`](docs/mcp.md).
- **consolidation** — The queue: `memory_remember` appends a note, `memory_inbox` lists what waits with its
  candidates (suggestions, never decisions), a write with `derived_from` consolidates, `memory_consolidate` marks.
  capsa calls no model: the agent decides and capsa records.
- **tasks** — `type: Task` concepts: the lifecycle in `status`, dependencies, an atomic claim with a lease
  (`CAPSA_TASK_LEASE_SECONDS`) and its janitor, `cancel` and `reopen`, `task_note` and a task's journal of notes.
  The lease invariant holds on every write path.
- **core** — `expected_version` means one thing everywhere; a retried write of unchanged content is a no-op success;
  `capsa import` prints one JSON document and reports what the linter found.
- **linter** — `capsa lint`: 47 rules with stable ids, and an error is non-conformance alone; `--format text|json|sarif`,
  `--rules`, `--strict`, `--fix` (a dry run that writes only with `--yes`); `okf_lint` over MCP.
- **console** — A React application whose bundle is in the binary, behind a login (`capsa user add`): nine screens
  — Search, Browse, Board, Queue, State, Logs, Tokens, Map and Pulse — and the admin API they read.
- **cli** — `capsa config show | export | check`; `capsa token create --client` prints the entry a vendor documents;
  `capsa export --since CURSOR` brings a folder in step with the change feed.
- **eval** — `capsa eval run | score | compare`: the benchmark in one command, with a dev/holdout split of every
  public question set (`--split`) and a gate written before the run (`--gate`). The method is
  [docs/benchmark.md](docs/benchmark.md), and a test holds every figure of the README's «Quality and cost» to it.
- **local model** — The Compose profile `local-embeddings`, opt-in: Text Embeddings Inference serving `BAAI/bge-m3`
  on the CPU.
- **distribution** — Linux packages (`.deb`, `.rpm`, `.apk`), a Scoop manifest and a Homebrew cask with every
  release, `scripts/install.sh`, `server.json` to the MCP Registry; `scripts/thirdparty.sh` and a generated
  `THIRD-PARTY.md`. Tests come in four kinds, and CI runs the live tests in a job of their own and fails on a skip;
  every GitHub Action is pinned to its commit.
- **site** — The landing page redesigned: an interactive search example, a setup request to copy for an assistant,
  and an optional galaxy of up to 72 linked notes.

## [0.1.0] - 2026-12-02

First public preview.

- `capsa serve`: one binary; its schema is embedded and migrated at every start, under an advisory lock so replicas
  can start together.
- MCP server at `/mcp` (Streamable HTTP, stateless) with seven tools: `memory_search`, `memory_get`, `memory_list`,
  `memory_remember`, `memory_put`, `memory_deprecate`, `memory_whoami`. Every answer is JSON text.
- Retrieval benchmark over 75 blind questions on a real OKF bundle.

[Unreleased]: https://github.com/svetlovtech/capsa/compare/v0.6.0...HEAD
[0.6.0]: https://github.com/svetlovtech/capsa/releases/tag/v0.6.0
[0.5.2]: https://github.com/svetlovtech/capsa/releases/tag/v0.5.2
[0.5.1]: https://github.com/svetlovtech/capsa/releases/tag/v0.5.1
[0.5.0]: https://github.com/svetlovtech/capsa/releases/tag/v0.5.0
