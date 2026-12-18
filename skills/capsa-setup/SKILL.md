---
name: capsa-setup
description: Install and configure capsa — a memory and knowledge base for AI agents — as an MCP server for this user, around capsa init. Use when the user asks to set up capsa, install capsa, add persistent memory to an agent (Claude Code, Cursor, Cline, OpenCode, Claude Desktop), connect capsa MCP, import an OKF knowledge bundle into capsa, use one capsa database from another machine, or troubleshoot a capsa server.
---

# capsa setup

A checklist around `capsa init`, the one command from nothing to a working capsa: the env file,
a database, the console's login, two tokens, an import and a client's entry. capsa keeps OKF markdown
bundles in one PostgreSQL 17 database with pgvector and pg_textsearch — the concepts, the vectors and
the words in it — and serves them over MCP. At the end the user has capsa and its database on loopback,
a token in their MCP client and their knowledge searchable.

Tick a box when its command ran and its output was read. Ask the user only where a box says so.

## 1. Preflight

- [ ] `uname -s -m` — Linux or macOS, amd64 or arm64 (Windows: Scoop, or the `.zip`; the database there needs Docker Desktop or WSL2 — neither pgvector nor pg_textsearch publishes a Windows build).
- [ ] `docker info >/dev/null 2>&1 && echo docker:yes || echo docker:no` — `yes`: `capsa init --docker` starts capsa and its database too; `no`: an existing PostgreSQL instance takes `capsa init --database` (step 2), or the compose way runs where Docker is.
- [ ] `capsa version` — the binary is on `PATH`. Without it,
  `curl -fsSL https://raw.githubusercontent.com/svetlovtech/capsa/main/scripts/install.sh | sh`
  (it reads the current release from `releases/latest` itself; `--prefix DIR`, `--version vX.Y.Z`),
  or `go install github.com/svetlovtech/capsa/cmd/capsa@latest` (Go 1.27). The current release is
  [the latest one](https://github.com/svetlovtech/capsa/releases/latest) — no document of capsa names its number; to pin one, `@v<the release you read this at>`.
- [ ] The port, 8116: Linux `ss -ltn | grep -E ':8116 '`, macOS `lsof -nP -iTCP:8116 -sTCP:LISTEN` —
  a line: taken (`--http-port` in step 2); none: free; the command for your OS missing: not checked — say so.
  The compose file's database answers on 5432, published on loopback alone.
- [ ] An embeddings endpoint — optional; without it a search answers by words alone.
  Ask which: hosted (the provider sees every text of a bundle) or local. `CAPSA_EMBEDDINGS_BASE_URL`,
  `CAPSA_EMBEDDINGS_API_KEY` and `CAPSA_EMBEDDINGS_MODEL` in the environment when `capsa init` runs are
  written into its env file; with Docker, `--local-embeddings` keeps the text on the machine. The memory of the vector index's build — optional, before a big first import: `CAPSA_INDEX_BUILD_MEM` in the env file, a size with its unit (`512MB`, `1GB`), is the build's alone, in its transaction; unset, the server's own value stands (64MB on a default server). [docs/postgresql.md](../../docs/postgresql.md) holds what was measured; with Docker the container's shared memory must be at least that size (`--shm-size`), or a parallel build may fail.
- [ ] Say that `capsa serve` asks GitHub once a day whether a newer release is out — the running version in its `User-Agent`, nothing else; `CAPSA_UPDATE_CHECK=off` in the env file turns it off.
- [ ] A price for the providers' tokens — optional: `CAPSA_EMBEDDINGS_USD_PER_MTOK` and `CAPSA_RERANK_USD_PER_MTOK`, the operator's figures in USD per million tokens — capsa knows no provider's price; with one set, `/api/admin/usage` estimates the dollars beside the tokens it counted; unset, the tokens stand alone.
A base in a database of its own — on by default: every base made from now on lives in a database of its own in the same PostgreSQL instance, from the template `capsa_template`, which a start and the making of a base stand when the role may; the role `capsa init` makes may create a database. Say it in one sentence; a person who wants every base in the home database takes `CAPSA_DATABASE_PER_BASE=off` in the env file, and nothing on any path changes. An installation that turns it on again restarts `capsa serve` with the setting first — a server running with it off reads the home, where a moved base's rows no longer stand —, then moves the bases it already has once: `capsa migrate-bases`, a dry run without `--yes`, then `--yes`; both print one line that says the order.
- [ ] The first administrator — optional: `CAPSA_ADMIN_LOGIN` (default `admin`) with `CAPSA_ADMIN_PASSWORD` in the env file. With the password set, every start asserts the account — it exists, is an enabled admin and holds that password — and no hand changes it: `capsa user add`, `user passwd`, `user role` and `user disable` refuse on that login, naming the setting; `user enable` succeeds as a no-op. An unset password asserts nothing: `capsa user add` makes the first account.
- [ ] Say that a journal of use is kept: a call of a tool and of a route of the API is one row of identifiers alone — the token, the tool's name or the route's pattern, the slug, the outcome and the wall time. The slug is what the call sent as `bundle` — an argument or a `{slug}` of the path: the one argument a row keeps, on a refused call too, and only when it is spelled as a slug. Never a query, a body or another argument, and no credential: the journal takes none from a call — a row reads a token's id and name alone — so a key can hold a token's value only as the name of a concept the store already holds under it. An administrator reads it at `GET /api/admin/journal` — its own call is no row; a row is written after the call, and one the store could not take is lost: the journal is no audit log. `CAPSA_JOURNAL_RETENTION_DAYS` (90) in the env file says how long a row is kept, `0` keeps every row. Versions are kept whole until `CAPSA_VERSIONS_KEEP` in the env file names how many of a concept stay — say so: a smaller number is a history given up.

## 2. Install — `capsa init`

A person at a terminal: `capsa init` alone asks the way (the database, the port, a home that holds an env file), then — over a `CAPSA_EMBEDDINGS_INPUT_TYPE` in the home's env file that is not `true` or `false`, as written — on or off, and writes the answer in its place; one exported in the shell, or any when no terminal asks, stops the run (exit 2) with nothing written, naming the variable, its value and where it stands; then the embeddings — a hosted provider, the local model through Docker, an OpenAI-compatible server that already runs on this machine, or none for now (the words alone, a lesser search) — and a reranker, off unless chosen. A hosted provider and an OpenAI-compatible server are tried once before they are kept; the local model is not (it starts with Compose); a key typed goes to the env file alone, never to an output. Last, the clients found on this machine (`claude`, `opencode`, `codex`) are offered by name: on a yes the entry of each chosen one is written by the client's own command (the bridge's: OpenCode's `CAPSA_TOKEN` is left to set, step 5; Claude Code's is put into the `env` of its settings, a file mode 0600) and Claude Code's plugin is asked after. An agent passes the flags:

- `--docker` — Compose starts capsa and its PostgreSQL database from the compose files the binary carries (the default when `docker` is on the PATH and its daemon answers): the database is the repository's image pinned by its digest, the data on a named volume. Or no `capsa init` and no binary — the all-in-one image, for a laptop, a demonstration and a branch's tests: `docker run -d --name capsa -p 127.0.0.1:8116:8116 -e POSTGRES_PASSWORD=<a password> -e CAPSA_ADMIN_PASSWORD=<a password> -v capsa-data:/var/lib/postgresql/data --stop-timeout 60 ghcr.io/svetlovtech/capsa-standalone:latest` — `--stop-timeout 60` is the time a stop gives the server and the database — and its CLI is the entrypoint's (`docker exec capsa /usr/local/bin/standalone-entrypoint.sh …`): the commands of steps 3 to 5 run in it that way — `capsa doctor`, `capsa token create`, `capsa import` from a directory mounted into the container — and `token create` goes without `--apply`, for no client is in the container: the answer's `client_config` goes in by hand (step 5). The host binary of step 1 and its port check are not needed. The console answers `--network host` with `-e CAPSA_HTTP_ADDR=127.0.0.1:8116` alone — `PGPORT` when the host has a PostgreSQL on `5432` ([docs/postgresql.md](../../docs/postgresql.md) §1).
- `--database URL` — an existing PostgreSQL instance, as the superuser's connection string, given once: nothing is started where systemd answers — a user unit is written, not enabled; elsewhere the server is started in a session of its own.
- `--home DIR`, `--http-port N` — the home (default `~/.config/capsa`), and capsa's port, 8116 on `127.0.0.1`. With the default home, the end names a `.env` of the working directory when one stands and no `ENV_FILE` names a file: every command run from there reads it first, not the home's env file — move that file, or name `ENV_FILE`.
- `--local-embeddings` — also start the local embeddings model (a 5 GB image is pulled).
- `--login NAME` — the console's login, the OS user's name by default; `--password-stdin` reads the password from the first line of the input, without it a terminal asks twice.
- `--bundle DIR --slug SLUG` — import this OKF bundle too (`--exclude` and the gate: step 4); with no directory to bring, `capsa example --dir ~/kb` writes three fictional concepts to try capsa with.
- `--client NAME [--transport stdio] --apply` — the agent token's entry for a client, added by the
  client's own command (step 5).
- `--yes` — a rerun over a home that holds an env file: the old one is a backup, and the login and
  the tokens that exist are kept.

- [ ] With Docker: `capsa init --docker` — then say, in one sentence, that the database's server preloads `pg_stat_statements` and `auto_explain` beside `pg_textsearch`: they show where the time goes — `pg_stat_statements` is on, and `auto_explain` is loaded and off — and no parameter of a statement reaches the server's log.
- [ ] An existing instance: `capsa init --database <the superuser's address, given once>` — capsa writes the
  `shared_preload_libraries` line for the server's next start, makes the role `capsa` — it may create a database, which a base of its own needs — with a generated password
  and its database, creates vector and pg_textsearch in it, brings the schema and stands the template `capsa_template` a base's own is made from. The superuser's address is
  kept nowhere; the env file takes the role's connection string. An UPGRADE to this version: the migration `0017` creates `pg_trgm` itself where the role `capsa` owns its database — every one `capsa init` made; where it does not, an administrator runs `CREATE EXTENSION pg_trgm;` in it BEFORE the upgrade ([docs/postgresql.md](../../docs/postgresql.md) §1). A base in a database of its own is on by default from this version: the role an earlier `capsa init` made has no `CREATEDB`, and capsa never alters a role that stands — an administrator runs `ALTER ROLE capsa CREATEDB;` once and `capsa init` again with the same address — it stands the template `capsa_template`; the bases the installation has stay in the home until, every `capsa serve` restarted, `capsa migrate-bases --yes` moves them (a dry run without `--yes`); `CAPSA_DATABASE_PER_BASE=off` in the env file keeps every base in the home as before.
- [ ] On that instance PROPOSE `pg_stat_statements` and `auto_explain` — where the time goes, as the image's server has them: the first on, the second loaded and off;
  `capsa init` installs neither. On a yes, three settings by `ALTER SYSTEM SET` — the way `capsa init` wrote the line, and a value it wrote stands over `postgresql.conf` (a managed platform: the provider's console):
  `shared_preload_libraries = pg_textsearch, pg_stat_statements, auto_explain` (and any library the line already names) — the names unquoted: `ALTER SYSTEM` keeps a quoted list as one name, and the server then refuses to start —
  with `pg_stat_statements.track_utility = off`, `auto_explain.log_parameter_max_length = 0` and `auto_explain.log_min_duration = -1` beside it — never the library without the guard: the default writes a statement's parameters into the server's log, and they are content; then the server's restart;
  then `CREATE EXTENSION pg_stat_statements;` in capsa's database, as a superuser. Never turn `auto_explain` on yourself: a plan it logs carries the values of a custom plan, so an administrator turns it on for a time and off again. A `no` is an answer: nothing waits for it ([docs/postgresql.md](../../docs/postgresql.md) §1).
- [ ] If the run names packages: install `postgresql-17-pgvector` and `postgresql-17-pg-textsearch` —
  PostgreSQL's own repository, or a build; a managed instance: the provider's way. If it names a restart:
  restart PostgreSQL and run the same command again — it finishes. When it answers ready, `capsa doctor`
  checks the installation.

- [ ] The document on stdout names the home, `env_file`, `server.url`, `server.console_url` and
  `tokens` — `admin` and `agent`, shown once: to the user's password manager now, never to a file
  others read. `stopped: <step>` names where a run that exited 1 stopped: the same command with `--yes` takes it
  on — every option repeated (`--docker` or `--database`, `--bundle`, the rest); an entry made and lost is made again in step 5.

## 3. Verify

- [ ] The default home (`~/.config/capsa`) needs no `ENV_FILE`: a `CAPSA_` setting exported for one command wins
  over its env file. With `--home` elsewhere: `export ENV_FILE=<env_file of the document>`; the steps below leave it out.
- [ ] With `--database`: Linux with systemd, `systemctl --user link <server.unit> && systemctl --user enable --now capsa`;
  elsewhere `capsa init` started the server in a session of its own — `capsa serve stop` ends it, `capsa serve start` starts it again after a reboot, its log is `serve.log` in the home.
- [ ] `capsa doctor` — `"ready": true` (a `"status": "warn"` row leaves it true: read its `fix`); `capsa ready` — `ok`.
- [ ] The console: `server.console_url` of the document (`/admin/`) opens the login in a browser on the host
  alone — it answers a loopback peer under a loopback name in `Host` (`localhost`, `127.0.0.1`, `::1`) and no other.
- [ ] The agent's first call, with the `agent` token in `CAPSA_TOKEN`, at that address's host and port (8116 unless `--http-port` named another):

  ```bash
  curl -s http://127.0.0.1:8116/mcp -H "Authorization: Bearer $CAPSA_TOKEN" \
    -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
  ```

  A `read,write` token sees seventeen tools on by default — `CAPSA_TOOLS` narrows the installation's
  groups, `token create --tools` a token's own.

## 4. Bring the knowledge in

A bundle is a directory of markdown: each concept carries YAML frontmatter with a `type:`, and links to other concepts by path; plain markdown becomes concepts with `--wrap`. An Obsidian vault comes in with `--from obsidian`, converted once: a wikilink becomes a link and a tag of the body goes into the frontmatter. Ask the user first: one bundle for all their memory, or work apart from personal? [How many bundles](../../README.md#how-many-bundles) says what each costs.

- [ ] `capsa lint --dir ~/notes/kb` — 62 rules against OKF v0.3; an error means not conformant, a warning does not block the import.
- [ ] `capsa import --dir ~/notes/kb --slug kb` — with `--dry-run` first, before the import: what it would change — its counts, the paths under `paths` — and nothing written (exit 1 when something would change, 0 when nothing would; the same flags ride it, and `--prune` lists what would go). Without it, the import refuses the directory while a line looks like a secret (exit 1, `path:line (the kind)`, never the value): the line goes out of the bundle, or the file stays out — `capsa import --dir ~/notes/kb --slug kb -e secrets.md` (`--exclude`, repeatable: a name at any depth, a folder with its tree); `--allow-secrets` stores it as written — only when the bundle's owner says so.
- [ ] `capsa stats` — `pending_chunks` and `near_waiting` reach 0 once an endpoint embeds the chunks; `capsa index` does
  both now (exit 1 while no endpoint is set). Once indexed, a bundle with a question set can be [evaluated by chunk and by file](../../docs/benchmark.md) with `capsa eval run --no-import --slug kb --restrict --questions SET.json --mode vector --arm rrf-60,rrf-doc --rerank none -o out/compare`. A base with a reviewed set — the search misses an editor kept as its regression cases, from the console or `POST /api/admin/eval/cases` — is checked for regressions by `capsa eval run --cases kb`: it asks each case in the mode it was kept in, judged by its file and section, writes every result back and lists the cases that regressed since the run before; it takes no `--questions`, `--mode`, `--slug`, `--arm`, `--prior` or `--baseline`. `export -v` moves a bundle with its vectors when both ends rank the same identity. A bundle's manifest (`x-capsa-links`, `x-capsa-write`, `x-capsa-required` in the frontmatter of its root `index.md`) travels with the files: an import keeps it, an export writes it back. `x-capsa-required` maps a type's name to the fields its concepts carry: `CAPSA-W012` warns of a concept that lacks one, a warning never an error, and `memory_store` does not check it. A field `x-capsa-links` maps is an edge of that kind: `about: ./x.md` under `about: about` is an `about` edge to `x`, made at the import. `CAPSA-W009` names a value that is no concept of the bundle. `x-capsa-write: read_only` in that manifest makes the bundle read-only for every token: only `capsa import` writes it.
- [ ] The import's document says `lint: {errors, warnings, top_rules}` — the five rules most of its
  findings come from; `capsa lint --dir` prints them all, `capsa lint --rules` their meaning.

## 5. Connect a client

- [ ] `capsa token create --name <client>-<user> --scopes read,write --client opencode --apply` — also `claude-code` and `codex`; these are the HTTP entries, at the server's `/mcp` (`claude-desktop` runs a process: its entry is on the next line, by hand).
  The entry names `CAPSA_TOKEN` where the token goes: set it in the client's environment, as the answer's `applied.env` says — the setup's Claude Code entry needs nothing: its token is in the `env` of the client's settings. A client that runs a process takes the bridge: `capsa mcp` with `CAPSA_SERVER_URL=<the address of this machine's server — an https address, or the loopback address of a tunnel>` and `CAPSA_TOKEN` in its environment carries stdio to the server's `/mcp`, after one `ping`, and sends `CAPSA_SESSION`, `CAPSA_HARNESS` and `CAPSA_MACHINE` of its environment as the headers of who is working — `capsa init` writes that entry for a client it finds, and so does `capsa token create --name claude-desktop-<user> --scopes read,write --client claude-desktop`: its `client_config.entry` goes under `mcpServers.capsa` in `claude_desktop_config.json` by hand (`--transport stdio` gives any other client the same entry). On the same machine an env file names the database, and one command walks one door: the entry carries `CAPSA_DATABASE_URL=` empty beside the two settings, and `capsa import` and `capsa export` walk through that server's `/api/v1` with the same three — `CAPSA_DATABASE_URL= CAPSA_SERVER_URL=<the address> CAPSA_TOKEN=<a token of read,write> capsa import --dir <a bundle> --slug <slug>`, and again for `capsa export --slug <slug> --dir <an empty directory>`. The client may run anywhere, and so may the two: they read the door as the bridge does — the first source that names a server decides, the process's environment before any file, else an env file; the token is read from where the server is, and a database that an env file names beside the environment's server is no second door. With the server in a file alone, a database beside it — in that file or in the environment — is one door too many. The two commands take the same flags and the same document as where the database is. `--vectors` and `--from obsidian` need the database, a symbolic link in the directory refuses the import, and the chunks left pending are the server's worker's.
  `applied: null` — the client is not on `PATH` or could not start: add the answer's `client_config` by hand.
- [ ] Give the agent three skills with this one: [capsa-resume](../capsa-resume/SKILL.md) at the start of a session, [capsa-checkpoint](../capsa-checkpoint/SKILL.md) before its context ends, [capsa-curate](../capsa-curate/SKILL.md) when a bundle needs tidying; a host's hook runs `capsa hook session-start` by itself ([docs/hooks.md](../../docs/hooks.md)).
- [ ] The client lists the tools and a search answers. `--bundles kb` limits a token to those bundles (import them first, step 4); under a restriction the vector scan's bound stands: the tuples nearest the query may belong to other bundles, so a token restricted to a small bundle answers short, or none ([docs/postgresql.md](../../docs/postgresql.md)); a `read,write` token writes concepts and tasks, `read` alone does not; `memory_links` shows what is linked to a concept — titles and ids, both ways. capsa is the store: a concept, a task and a task's note go into it with its tools — `memory_store` takes up to 16 concepts in one call, all or nothing — never a file to import later — `capsa import` is a way in once and `capsa export` a way out. The answer of step 4 sets the tokens: one bundle, and no token names `--bundles`; work apart from personal, and each agent's token names its own bundle with `--bundles`.

## 6. Keep it safe

| Run | Right when | When it is not |
|---|---|---|
| `docker compose ps`, then `ss -ltn \| grep -E ':(8116\|5432) '` | `127.0.0.1:8116->8116/tcp` and `127.0.0.1:5432->5432/tcp`; on `ss`, `127.0.0.1` as the local address of each | A local address of `[::]`, a star, or any but `127.0.0.1` is a port other machines reach: capsa binds loopback (`CAPSA_HTTP_ADDR=127.0.0.1:8116`) and the compose file publishes the database's port on loopback alone; capsa goes behind TLS — [docs/hardening.md](../../docs/hardening.md). |
| `capsa token create --name <client>-<user> --scopes read,write --client <client> --apply` | A `read,write` token for the client, `--bundles <slug>` for one knowledge base, `--for <login>` for a member's account (never above what it holds), the `admin` token for administration alone | A token with more than it needs: `capsa token revoke --name <name>`, then create it again with the least scopes. |
| `capsa user list` | The console's login is there, with its role | The first user by the command line — `capsa user add --login NAME`; the others in the console's Users screen, or by it: `capsa user add --login NAME --role user --bundles <slug>` (`capsa user role`, `capsa user bundles` change it later). A grant carries a level — read, write or owner: write `slug:read` instead of a bare slug, which is at write — and may name the tool groups the member may use there: `slug:write:tasks,lint`. Or name the first administrator in the env file — `CAPSA_ADMIN_LOGIN` with `CAPSA_ADMIN_PASSWORD`: every start asserts the account, and no hand changes it while the settings name it. |
| `capsa doctor`: its `storage` row | No `warn`: the database's storage has fsync on | Acknowledged writes may be lost at a crash or a power cut: move the database's storage to durable storage, and back it up: `capsa backup` writes one file with the whole store, mode `0600` — keep it as the database's own disk is kept; `capsa restore FILE` loads it into empty databases ([the guide](../../docs/hardening.md)). |
| `capsa plugin list` | Every plugin is listed with its state: `tasks` is `enabled: true` unless a hand turned it | A plugin off where it should be on, or on where it should not: turn it where the database is — `capsa plugin on tasks`, `capsa plugin off tasks` — or in the console; a running server sees it at its next tick. With `CAPSA_PLUGINS` set the command refuses (exit 1): the setting alone says what is on. |

## 7. Hand over

- [ ] A short report: what was installed and where; the server's and the console's address; where the tokens are stored (not their values); what protects the content — loopback, the server's data directory, encrypted backups; which embeddings option is active and who sees the text; what was imported; and the one command to check it is alive: `capsa ready`.
- [ ] A second machine on the same server: `capsa config export --out FILE` here (the server's address and the keys: mode `0600`, never into a repository). There the file's `CAPSA_DATABASE_URL` names the database: make it reachable — a tunnel (`ssh -L 5432:127.0.0.1:5432`) or TLS (`sslmode=verify-full`), never a published port — and edit it; then `ENV_FILE=FILE capsa config check`, and `ENV_FILE=FILE capsa token create --client <name>` with `--url` of a reachable address, or `--transport stdio` (the `capsa mcp` bridge there, to the server at the address the file names — a tunnel's loopback address). A folder of Markdown on that machine goes to the server as it changes: `capsa watch --dir DIR --slug SLUG` there, a client over `CAPSA_SERVER_URL` with a token of `write` — `--once` is one pass, `--from obsidian` for a vault — both ways: what the store changes is written into the folder, a conflict in `name.conflict.md` beside, and a note that stands is never written over; the bundle stands already, the door makes none.

## 8. When something fails

Each in one line; the cause and the rest of the fix are in [docs/troubleshooting.md](../../docs/troubleshooting.md).

| What you see | What to do |
|---|---|
| `404` from `/admin/`, or `429` from the login for everybody behind a proxy | The console answers a loopback peer under a loopback name in `Host` alone: open `server.console_url` on the host itself, through a tunnel to it, or a proxy on the same host that sends a loopback `Host` — one that passes the browser's name on gets 404. Behind that proxy every browser is one caller to the login's throttle: name the proxy's address alone in `CAPSA_TRUSTED_PROXIES` (never a network a browser reaches capsa from), and the proxy must append the address it saw ([docs/hardening.md](../../docs/hardening.md)). |
| `401` from `/mcp` | `Authorization: Bearer <token>` exactly; a revoked or unknown token: `capsa token create` again. |
| Search finds nothing, `"mode": "fts"` | No embeddings endpoint, or chunks still pending: `capsa stats` shows `pending`; set the endpoint in the env file, restart, `capsa index`. After a change of the model or of `CAPSA_EMBEDDINGS_DIM` every chunk is pending again: restart every running server at the new setting first — a server keeps the one it started with, and its worker makes the vectors again at the old one — then `capsa index` makes every vector again. |
| The import's gate: `the directory holds what looks like a secret` | Move the line out of the bundle or `-e FILE`; `--allow-secrets` only when the owner says so. |
| `"claimed_left": N`, `"conflicts": N` or `"kept_native": N` in the import's document | A claimed task is its holder's to write, and an import stores nothing over what capsa changed since its last import; `--prune` takes back only what an import gave. Bring a file to what capsa holds, or import with `--yes`. |
| `address already in use`, or `port 5432 is taken on 127.0.0.1` (exit 2, nothing written) | A port is taken by another server: run `capsa init` again with `--http-port <port>` or `--database-port <port>` — at a terminal the database's port is asked, a free one proposed; for a server that runs, `CAPSA_HTTP_PORT` in the env file. |
| `capsa ready` is not `ok`, doctor's database check says `failed` | The database is down, still starting, or the address is wrong: read the reason after the colon, then `capsa doctor` again. |
| A stdio client ends at once with `CAPSA_DATABASE_URL and CAPSA_SERVER_URL are both set` | The bridge walks one door, and the client's environment names a database as well as the server — a shell's export the client inherited; an env file's database is no second door. Take the database out of the client's environment: the entry `capsa init` and `capsa token create` write carries it empty. |
| `429` from the login | Four failures inside a minute: wait a minute (`Retry-After: 60`) and sign in again. |
| `unknown tool` from a client, or `404 … the tasks plugin is off` from the API | The client's list is out of date — the server was upgraded, `CAPSA_TOOLS` or `CAPSA_PLUGINS` edited in the env file, or a plugin turned off at `PUT /api/admin/plugins/{id}`: `tools/list` again. `CAPSA_PLUGINS` names the plugins on (`tasks` today; `none`: none; empty: the console decides, and a plugin never set is on; a list is the whole truth); what turns off and what stays is in [docs/plugins.md](../../docs/plugins.md). |

## Rules for the agent

- Never write a token, a provider's key, a proxy's key or a server address that carries a password into a repository, a commit message or a log you share — or into any file others can read.
- Never set or ask for a content key: capsa has none.
- Never publish the database's port: whoever holds the role's connection string reads the store — loopback or a private network, `sslmode=verify-full` where it must leave the host ([docs/hardening.md](../../docs/hardening.md)).
- Default to loopback and to least privilege: a `read,write` token for the client, the `admin` token for administration alone, `--bundles` when the user names one knowledge base.
- Verify each box's output before the next; when a command fails, show the user its exact message and the row that holds it, not a guess.
