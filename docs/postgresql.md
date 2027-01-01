# PostgreSQL: what capsa's store stands on

The store is PostgreSQL: one database named by `CAPSA_DATABASE_URL`, opened by
every process through `Config.NewStore`, which applies the schema's ledger at
every start. Every family of `internal/store` has a section here.

Every version and digest on this page was looked up on its day (AGENTS.md §0)
and is looked up again before it moves.

## 1. The image

`Dockerfile.db` builds `ghcr.io/svetlovtech/capsa-pg` — `ghcr.io/svetlovtech/capsa-db`
is its alias: the official image of PostgreSQL 17 with pgvector and
pg_textsearch, both packages of PostgreSQL's own repository (PGDG), which the
base already carries. Nothing of capsa is in it and it holds no key. PostgreSQL,
pgvector and pg_textsearch are all three under the PostgreSQL Licence, which asks
that the notice travel with a copy ([licenses/README.md](licenses/README.md)); why
the word search is this BM25 and not ParadeDB's `pg_search` is in
[design.md](design.md), §7.

| What | Version | Package, looked up on 2026-12-10 |
| --- | --- | --- |
| Base | `postgres:17`, pinned by its digest in `Dockerfile.db` | PostgreSQL 17.12, `PG_VERSION` of the image |
| pgvector | 0.8.7 | `postgresql-17-pgvector` `0.8.7-2.pgdg13+1` |
| pg_textsearch | 1.6.1 | `postgresql-17-pg-textsearch` `1.6.1+dfsg-1.pgdg13+1` |

- The base is pinned by its digest and the two packages to the exact versions
  the repository carries for the base's minor. A new digest is looked up the
  same day as its two packages: a version the repository no longer carries
  fails the build.
- The OCI labels name the base's digest and the two versions:
  `org.opencontainers.image.base.digest`, `io.github.svetlovtech.capsa-db.postgresql`,
  `.pgvector` and `.pg-textsearch`.
- pg_textsearch must be preloaded before a server can create it, and the line
  is not in the image. It goes on the server's command line — with two more
  of PostgreSQL's own in the image's package, and two settings beside them:
  `postgres -c shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain
  -c pg_stat_statements.track_utility=off -c auto_explain.log_parameter_max_length=0
  -c auto_explain.log_min_duration=-1`;
  an administrator of an existing instance sets the same where the server
  reads it — on a self-managed one `ALTER SYSTEM SET`, the way `capsa init`
  wrote `pg_textsearch`'s line, and a value it wrote stands over
  `postgresql.conf` — and restarts the server: the list is read at a start
  alone. The list goes to `ALTER SYSTEM SET` unquoted:
  `shared_preload_libraries = pg_textsearch, pg_stat_statements, auto_explain`
  — a quoted list is kept as one name, and the server then refuses to start
  (measured on the image on 2026-12-11: `FATAL: could not access file
  "pg_textsearch,pg_stat_statements,auto_explain"`). `pg_stat_statements` is on. `auto_explain` is loaded and off:
  `auto_explain.log_min_duration = -1` is PostgreSQL's own default, written
  out so a reader sees it is a choice. Its guard
  (`auto_explain.log_parameter_max_length = 0`) stays beside the preload, for
  the day the module is turned on: by default (`-1`) auto_explain writes
  every parameter of a statement into the server's log — PostgreSQL 17's
  documentation, read on 2026-12-11: «A value of -1 (the default) logs the
  parameter values in full. 0 disables logging of parameter values» — and a
  parameter of capsa's statements is content: a concept's body, a search's
  text. Under the shipped settings no parameter of capsa's statements reaches
  the server's log; a plan that auto_explain logs is another matter
  ([Where the time goes](#where-the-time-goes)).
- Neither extension is a trusted one: `CREATE EXTENSION` is a superuser's.
  `pg_stat_statements` is not either: `CREATE EXTENSION pg_stat_statements;`
  is a superuser's, once in capsa's database. The compose file's first start
  runs it; on a data directory made before the line, an administrator runs it
  by hand. The binary reads neither of the two and needs neither: `capsa
  doctor` does not ask for them.
- `pg_trgm` 1.6 is PostgreSQL's own, in the base's package, and is a **trusted**
  extension: its control file in the image says `trusted = true`, and it was
  measured there on 2026-12-12 — a role with no superuser's right and no
  `CREATEDB` created it in a database it owns. The migration `0017` runs
  `CREATE EXTENSION IF NOT EXISTS pg_trgm` in capsa's database at the upgrade. A
  role that may not create in that database — not its owner, on an instance an
  administrator keeps — gets it from the administrator before the upgrade:
  `CREATE EXTENSION pg_trgm;` in capsa's database, once. Without it the server
  refuses the migration — `permission denied to create extension "pg_trgm"`,
  measured the same day — and nothing after it is applied
  ([troubleshooting.md](troubleshooting.md)).
- The NOTICE of the three (their copyright lines and the PostgreSQL Licence)
  is copied into the image at `/usr/share/doc/capsa-db/NOTICE` from
  [licenses/CAPSA-DB-NOTICE.txt](licenses/CAPSA-DB-NOTICE.txt).

To build it from the tree and run it:

```bash
docker build -f Dockerfile.db -t capsa-pg:local .
docker run --rm -e POSTGRES_HOST_AUTH_METHOD=trust capsa-pg:local \
  postgres -c shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain \
  -c pg_stat_statements.track_utility=off -c auto_explain.log_parameter_max_length=0 \
  -c auto_explain.log_min_duration=-1
```

The image is for linux/amd64 and linux/arm64: each is built on the processor
it runs on, with no emulation, and the two stand under the same two tags.

`.github/workflows/db-image.yml` builds the image and pushes it to GHCR with
two tags, `sha-<commit>` and `17`, when `Dockerfile.db`, its ignore file, the
NOTICE or the workflow itself changes on `main`, and by hand. A leg — one
processor, on GitHub's own runner for it — pushes its image by digest, and
the job that needs both puts the two tags on the list of the two in one
command: a tag moves only when both stand, never from one leg alone. On a
pull request, and by hand on a branch, each leg builds its image, loads it and
pushes nothing. The proof runs on every leg, on its own runner: the server
starts with `pg_textsearch` preloaded, both extensions stand in it, and
`SELECT version()` names the leg's processor. Nothing else is proved there —
the suite with a server stays on Linux amd64 (`ci.yml`).

### The all-in-one image

`docker/standalone/Dockerfile` builds `ghcr.io/svetlovtech/capsa-standalone`:
the database's image — by the digest the compose file and the smoke script
pin — with the server's binary at `/capsa`, built as `Dockerfile` builds it.
Nothing else is in it. It is the shortest road to a running capsa, for a
laptop, a demonstration and a branch's tests; a server that matters stays on
the two-container way, the compose file.

```bash
docker run -d --name capsa -p 127.0.0.1:8116:8116 \
  -e POSTGRES_PASSWORD=<a password> -e CAPSA_ADMIN_PASSWORD=<a password> \
  -v capsa-data:/var/lib/postgresql/data --stop-timeout 60 ghcr.io/svetlovtech/capsa-standalone:latest
```

| Variable | Default | What it is |
| --- | --- | --- |
| `POSTGRES_PASSWORD` | — | Required: without it the container prints one line and exits 1. The database's superuser. |
| `POSTGRES_USER` | `postgres` | The superuser's name. |
| `POSTGRES_DB` | `capsa` | The database the store is in. |
| `CAPSA_DATABASE_URL` | built from the three | The server's address: `postgres://…@127.0.0.1:5432/…` in the container. Named, it is taken as given. |
| `CAPSA_HTTP_ADDR` | `0.0.0.0:8116` | The server's address in the container. The port is the operator's to publish. |
| `PGPORT` | `5432` | PostgreSQL's port in the container. |
| every other `CAPSA_*` | as given | An embeddings endpoint, `CAPSA_ADMIN_PASSWORD` and the rest go in as `-e`. |

- The entrypoint (`docker/standalone-entrypoint.sh`, the image's `ENTRYPOINT`)
  starts PostgreSQL through the image's own, with `pg_textsearch` preloaded
  and listening on the loopback of the container and on its unix socket; waits
  until it answers (thirty seconds); creates `vector` and `pg_textsearch`
  once a start; makes what is root's under the capsa user's home the user's
  where it runs as root — a link of root's as a link, never its target, and
  the walk stays on the home's filesystem; and runs `capsa serve` beside it,
  staying PID 1. PostgreSQL's
  port is never published.
- The cluster is in `/var/lib/postgresql/data`: the first start makes it, the
  next finds it, and a volume goes there.
- `docker stop` ends the server first and then PostgreSQL — a fast shutdown,
  bounded at thirty seconds — and the container exits with the server's code,
  0 for a stop. A stop that comes before the server is launched ends with 0
  and no server; one that comes in the instant of the launch asks the server
  again while the entrypoint waits, so a TERM lost there is followed by
  another. While the two live, the entrypoint asks at least once a second
  whether a stop stands, so one recorded just before it began to wait is
  answered within a second. When either of the two dies, the container ends
  with 1. The
  server is bounded at fifteen seconds and killed after them, so a stop window
  of at least forty-five seconds lets the two end: the command above gives
  sixty.
- The CLI is the entrypoint's, under the server's defaults:
  `docker exec capsa /usr/local/bin/standalone-entrypoint.sh token create …`.
  `docker exec … /capsa` alone has no database address — the entrypoint builds
  it, and the password is on no command line. Where the container's entrypoint
  runs as root, the CLI — and the healthcheck with it — runs as the capsa user
  through gosu, as the server does, so its home and files are the server's;
  where the entrypoint does not run as root, the CLI runs as the container's
  user. The healthcheck is the same entrypoint's `ready`.
- The console answers a loopback peer alone, and this image changes nothing of
  that: through a published port the peer is the container network's gateway,
  and `/admin/` is 404. `--network host` with `-e CAPSA_HTTP_ADDR=127.0.0.1:8116`
  puts the server on the host's loopback — and PostgreSQL on the host's
  `127.0.0.1:5432`, where a PostgreSQL already standing is a collision:
  `PGPORT` names another. A reverse proxy on the container's network is the
  other way ([hardening.md](hardening.md)).
- `.github/workflows/standalone-image.yml` builds the image for linux/amd64 and
  linux/arm64, each on its own runner, when the image's own files change and
  when the server does, and by hand. On `main` a leg pushes by digest and the
  tags job joins the two under `sha-<commit>` and `17`; a pull request loads
  the image and pushes nothing. The proof runs on every leg: the image starts,
  `/readyz` answers, both extensions stand, `/mcp` answers `tools/list`, and
  `docker stop` ends with PostgreSQL's clean shutdown. A `vX.Y.Z` tag runs the
  workflow too: its tags job puts the server's image's tags under this name,
  `X.Y.Z` to `latest` ([releases.md](releases.md), "The all-in-one image").

### Where the time goes

Two of PostgreSQL's own, in the image's package and on the command line
show where the time goes without a load test: `pg_stat_statements`, which is on,
and `auto_explain`, which is loaded and off. Nothing here is measured, and no figure of an
installation is claimed.

`pg_stat_statements` counts the store's statements the server ran — `SELECT`,
`INSERT`, `UPDATE`, `DELETE` — with their text: a constant is a parameter
symbol there (`$1`), never a value. A utility statement is not tracked
(`pg_stat_statements.track_utility = off` on every command line above): its
text is kept as it was written, and `capsa init` names a role's password in
one. In capsa's database, as a superuser, the statements the time went to:

```sql
SELECT query, calls, round(mean_exec_time::numeric, 2) AS mean_ms, rows
  FROM pg_stat_statements
  WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
  ORDER BY total_exec_time DESC LIMIT 20;
```

A row high on the list is where the time went. The view holds every
database's statements, so the filter keeps another database's out; the
counts run since the extension's creation or the last reset, of capsa's
database alone:

```sql
SELECT pg_stat_statements_reset(0, (SELECT oid FROM pg_database WHERE datname = current_database()), 0);
```

`auto_explain` is loaded and off: under the shipped settings
(`auto_explain.log_min_duration = -1`) it writes no plan, and no parameter of
capsa's statements reaches the server's log — a test reads the log and the
view for a value on the server of the image. An administrator turns the module
on for a time and off again ([troubleshooting.md](troubleshooting.md)); with
it on, the line to look for is `LOG:  duration: … ms  plan:`: under it come
the query's text and its estimated plan. The text carries no value — a
parameter shows as `$1` — and `Query Parameters` prints nothing while
`auto_explain.log_parameter_max_length` is `0`, which is why the guard stays
beside the preload. A plan is not that line: a custom plan — a statement's
first runs on a connection — holds a parameter's value as a constant, and
`to_bm25query($1, $2)` folds into one, so the word search's text is in its
plan (measured on the image on 2026-12-11, PostgreSQL 17.12; on another
statement, `Filter: (txt >= '…'::text)`).

To read a plan without its values, two settings stand before the module is
turned on, in capsa's database: `auto_explain.log_parameter_max_length = 0`
and `plan_cache_mode = force_generic_plan`. A generic plan prints a parameter
as written — the word search's, `to_bm25query($1, $2)` — and no value is
under it: measured on 2026-12-11 on the image's PostgreSQL 17.12, through the
store's write and its search, with every statement's plan asked for. Any
other statement and any other server are not measured. `force_generic_plan`
takes the planner's choice from every statement of the database, so it stands
for the time of the reading; a session reads the settings when it starts:

```sql
ALTER DATABASE capsa SET plan_cache_mode = force_generic_plan;
ALTER DATABASE capsa SET auto_explain.log_min_duration = '1s';
-- and back, with the reading done:
ALTER DATABASE capsa SET plan_cache_mode = auto;
ALTER DATABASE capsa SET auto_explain.log_min_duration = -1;
```

What is checked: a test reads the command line wherever the repository starts
the server, and `internal/service` reads the log and the view for a value —
under the shipped settings, and with the module on under either plan.

## 2. The tests' server

`internal/testdb` starts a PostgreSQL server from `DATABASE_URL` (one adopted),
`PG_BIN` (a child process) or `PG_IMAGE` (a container), and
`testdb.NewPG(tb)` gives a test an empty database of its own, dropped when the
test ends. One server serves a whole test binary: started at the first `NewPG`
and stopped by `testdb.Main`, so a package keeps one `TestMain`. Never
`t.Parallel()` with it.

| Variable | The server it gives | What it needs |
| --- | --- | --- |
| `DATABASE_URL` | One adopted, in the URL form `postgres://host:port/database`. Every test makes a database on it and drops it, under `internal/testlock`. | A superuser's role; pgvector and pg_textsearch installed; pg_textsearch in `shared_preload_libraries`. |
| `PG_BIN` | A server of one's own as a child process: `initdb`, then `postgres`. | `initdb` beside the binary, and the two extensions and the modules `pg_stat_statements` and `auto_explain` installed where the server finds them. |
| `PG_IMAGE` | One container per test binary, of the image it names; unset, `ghcr.io/svetlovtech/capsa-pg:17`. | Docker. |

The variables are read in that order: the first that is set decides. A server
the package starts asks no password, listens on loopback and carries the three libraries and the guard on its
command line, as the compose file does, so a test creates both extensions in its
database. It is started with `fsync=off` and `max_wal_size=32MB`: nothing of it has to outlive the test binary, and
its log is bounded: 32 MB of it stand after a suite where the server's default leaves 80 MB in the cluster of the
root package's tests, which stood at 103 MB and stands at 55 MB (2026-12-13).
A server adopted by `DATABASE_URL` is asked for none of it and keeps its own settings.
`PG.ServerLog` gives a test the server's log — a container's through `docker logs`, a child's from a file
beside its cluster; an adopted server's is not read. Without one of the three the test is skipped, and a skip is not
a pass: the `test` job of CI builds the image from the tree and names it in
`PG_IMAGE`.

## 3. The ledger

`internal/store/postgres` holds the schema's ledger, with no dependency for
it. The migrations are in the binary: `schema()` gives the `fs.FS` the ledger
reads them through, and `New` applies it before it answers a store.

| Call | Input | Output |
| --- | --- | --- |
| `Load(fsys fs.FS) ([]migration, error)` | Files named `NNNN_name.sql`, numbered from `0001`: four digits, then small letters and digits joined by single underscores. | The migrations in the order of their numbers, each with the SHA-256 of its bytes. |
| `Apply(ctx, db *sql.DB, fsys fs.FS) error` | A database and the migrations. | The table `schema_migrations` (`version`, `name`, `checksum`, `applied_at`) holding a row for each. |

`Load` refuses a file of another shape, two files of one number and an empty
directory, naming the file and never its text.

`Apply` takes one advisory lock, so the processes that apply a schema wait for
one another. Every migration not applied yet runs in a transaction of its own
and writes its row in the same transaction: a migration that fails leaves
neither its table nor its row, and nothing after it is applied. Applying again
changes nothing. The table of the ledger is made when it stands not, and then
alone: a role that may not create in its schema, an administrator having made the
schema once, opens a schema that stands.

| Error | When | What to do |
| --- | --- | --- |
| `*LedgerAheadError` (`Applied`, `Known`) | The ledger holds a version past the one this binary carries at that place: a newer capsa made the database. | Upgrade capsa. |
| `*MigrationChangedError` (`Version`, `Name`, `Detail`) | A migration is applied, and the file this binary carries is not the one that was applied. | Never edit an applied migration; write a new one. |
| `*MigrationFailedError` (`Version`, `Name`, `SQLState`) | The server refused a migration. | The error carries the SQLSTATE alone, since the server's message may quote a file's text. |

## 4. The core

`0001_store_tables.sql` holds every table of the store, so that the families add
to them in migrations of their own and none makes a table twice. One schema
serves every database of an installation: which rows a database holds is the
service's decision.

- Every text column a statement compares, pages or walks by a prefix is in byte
  order (`COLLATE "C"`): a page orders as Go's strings do, whatever the
  database's collation says.
- A column is what a statement filters, orders or guards by, and every instant.
  What is only carried is the row's `data`, one `jsonb`.
- A child stands under a foreign key to its parent and goes when the parent
  goes.
- The lease of a task is seven columns of `concepts`: four of the lease and
  three of its identity. They are empty while nobody holds the task.
- A concept's tags are in its `data` as its file names them, a name twice kept
  twice. `concept_tags` holds each name once: a filter by a tag reads it.
- **The trash (`0025_trash.sql`).** `concepts.deleted_at` is the instant a
  delete put a concept in the trash, NULL for a live one. A delete takes
  nothing: the row, the versions, the chunks and the links stay, and a restore
  clears the column alone. Every read of the store stands under one predicate,
  `deleted_at IS NULL`, and a concept in the trash answers `ErrNotFound`, as an
  unknown one; only a write reads the stored row in the trash or live. No index
  was added: no read of the step needed one by its measure. Two doors trash a
  concept, each in one transaction with its audit row `concept.delete` last —
  a refused row takes the delete back with it: the import's prune
  (`DeleteConceptsNotIn`: one transaction a concept, under the version its read
  saw) and a door's delete (`TrashConcept`: `UPDATE concepts SET deleted_at =
  now()` under the version the read saw, the expected version when the caller
  sent one, and a live lease that refuses whoever holds it). The concept's
  review marks go with it, in the same transaction. In the statements an index
  orders — the vector search, the word search and the similar words — the
  chunk leads and its concept is read by its key behind it, through a
  subquery the planner keeps as one (`rankedFrom`): `deleted_at` is a column
  the statistics do not know until the table is analysed again, a live
  concept is estimated as one row, and the planner would begin from the
  concepts, read the chunks through their key and sort them — the index
  serving nothing of the order.
- **The restore's request.** `RestoreConcept` brings a concept back in one
  transaction: `UPDATE concepts SET deleted_at = NULL, version = version + 1`
  under the version the read saw, with the audit row `concept.restore` last.
  The concept's chunks take the store's normalised words in the same
  transaction: a chunk that waits — another rule's words, or none — is made
  by the store's rule before the commit, and waits for no pass; the pass
  never reads a concept in the trash, and brought back as it was written the
  chunk would turn the word search of the database to the text until the pass
  reached the concept
  ([The normalised words](#the-normalised-words)). With the normalisation off
  nothing is written to `text_norm`, as by no write. A
  path that is not in the trash — an unknown one, or one in the trash no
  longer — is `ErrNotFound`; a path that is live again is the write's
  `VersionConflictError`; a live lease on it, `ErrLeaseHeld`. A write of a path
  in the trash makes it live as it writes — not a write under `RefusesTrashed`
  that names the row's version: the concept answers as one that is not there,
  and the write is refused. Nothing purges the trash: the purge
  by days is not built.

| Table | What a statement filters, orders or guards by | Indexes |
| --- | --- | --- |
| `bundles` | `id`, `slug` | `bundles_by_slug` (unique) |
| `concepts` | `id`, `bundle_id`, `key`, `type`, `status`, `version`, `rank`, `near_queued`, `deleted_at`, the lease columns | `concepts_by_key` (unique), `concepts_of_bundle`, `concepts_of_type`, `concepts_in_status`, `tasks_in_board_order`, `tasks_by_lease_end`, `tasks_without_lease` (the three of `0005`, §9), `concepts_waiting_for_near` |
| `chunks` | `concept_id` with `ord`, `embedding`, `embedding_model`, `pending`, `queued` | the primary key, `chunks_waiting_for_vectors`, `chunks_pending`, `chunks_by_vector_model`, `chunks_pictures` |
| `versions` | `concept_id` with `version`, `imported` | the primary key, `versions_imported` |
| `tags`, `concept_tags` | `name`; `tag_id`, `concept_id`, `position` | `tags_by_name` (unique), `concept_tags_of_tag` |
| `links` | `src_id`, `kind`, `dst_id` | the primary key, `links_to_concept` |
| `audit_log` | `seq`, `at`, `action`, `bundle_id`, `path`, `changed` | the primary key, `audit_of_bundle`, `audit_of_bundle_by_seq`, `audit_by_action`, `audit_that_changed`, `audit_of_path` |
| `near_edges` | `src_id` with `dst_id`, `embedding_model` | the primary key, `near_edges_to_concept` |
| `task_notes` | `concept_id` with `id` | the primary key, `task_notes_of_task` |
| `query_log` | `id`, `at`, `tool`, `mode` | the primary key, `query_log_by_tool`, `query_log_by_mode` |
| `usage` | `day` with `role`, `kind`, `model`, `host` | the primary key |
| `counters` | `name` | the primary key |
| `meta` | `name` | the primary key |
| `tokens` | `id`, `name`, `hash` | the primary key, `tokens_by_hash`, `tokens_by_name` (unique) |
| `users` | `id`, `login` | the primary key, `users_by_login` (unique) |
| `sessions` | `id`, `user_id`, `hash`, `expires_at` | the primary key, `sessions_by_hash`, `sessions_of_user`, `sessions_that_ran_out` |

A column's comment in the migration names the query its index serves.

### The versions' retention

`PruneVersions` is one statement, and the only one that deletes a row of
`versions` while its concept stands — a concept's or a bundle's own going takes
them by the foreign key, and a base's move into a database of its own carries
them over. Of every concept the versions under `version − N + 1` go, the oldest
first by concept, cut at a page of a thousand: `CAPSA_VERSIONS_KEEP` names N,
and unset or 0 deletes nothing. Three stay wherever they stand under that
line — the newest version an import wrote of its concept, which the next import
decides by; the version a review mark was left on; a version a mark's sources
name. No audit row and no counter is written: a deleted version was not a
change. The worker runs the statement in every database, the home's first and
then every base's own.

### A base in a database of its own

`CAPSA_DATABASE_PER_BASE` is `on` by default: a base made from now on lives
in a database of its own in the same instance. The home keeps the installation
— the accounts, the tokens, the registry of bases — and a base's row in the
registry names its database. The role capsa serves as needs `CREATEDB`, which
`capsa init` gives the role it makes. `off`: nothing changes on any path —
every base lives in the home database, the one `CAPSA_DATABASE_URL` names, and
its row names no database. What protects the rows is what protects the
home's: the host's ([hardening.md](hardening.md)). A database of its own adds
none.

**An older installation** — one whose bases were made in the home, by a role
`capsa init` made without `CREATEDB`. capsa never alters a role that stands:
at the first start with the setting on the template is not made, one line with
no address says so, and the making of a base is refused, naming the grant. An
administrator runs two steps, in this order:

1. `ALTER ROLE <the role> CREATEDB;` — by a superuser. `capsa init`, run again
   with the same address, names the grant in its summary until it stands.
2. `capsa migrate-bases --yes` — after every `capsa serve` was restarted on
   this version; without the grant the move is refused the same way, and
   nothing is written.

Until the move every base the installation has stays in the home, where it is
read as before.

- **The column.** `0015_base_database.sql` adds `database text COLLATE "C"` to
  `bundles`. It is absent on every row that stood before the migration and on
  every base of the home: absent means the base lives in the home. A name is
  the database of the base's own. Nothing was backfilled, and no statement
  filters by the column: the service reads it with the row.
- **The name.** `b_`, the slug's first 21 runes with every `-` a `_`, `_`, and
  seven hex characters of the SHA-256 of the base's id: 31 runes of `a-z`,
  `0-9` and `_`, unique by the id. It is written once, at the making of the
  base, and read from the registry after — nothing is derived from a slug at a
  request.
- **The template.** A base's database is a copy of `capsa_template`, which
  stands at the head of the migrations with both extensions: nothing is applied
  in a base at its making. `capsa serve` stands the template at its start when
  it is missing, and so does whatever makes a base — a server's request, a
  command of the CLI such as `capsa import` under a new slug — before the
  registry's row is written: no server has to have started on the home first.
  `capsa init --database` stands it too, at the end of a run with the setting
  on: the database as the role the init made, which owns it and copies it when
  a base is made, and the two extensions as the superuser whose address the
  init was given — so a first deployment's import does not stop at the
  template. A template that already stands is left alone, never re-owned and
  never altered: the init's document says `template: made`, or `stood`.
  Each opens it only for as long as the ledger and the index take — the server
  refuses a copy from a template another session holds. A role without
  `CREATEDB` is refused at the making of a base before anything is written,
  the grant named, and the template is not asked for; a role that has it and a
  template that cannot be stood read the statements an administrator runs. A
  role with `CREATEDB` and no superuser's right is such a role on the image
  capsa pins: it makes the template's database and not its extensions, which
  are not trusted there, and the server answers `42501` (2026-12-13). Its
  making of a base is refused with the statements and the code, and nothing
  half-made stands. Two makings at once on an installation without the
  template both go on: the second finds it made and reads the name again.
  Nothing fails at the start. A template that stands behind the head of the
  migrations is left to a start: a base's database is brought to the head at
  its first open. An administrator runs:

  ```
  ALTER ROLE <the role> CREATEDB;
  CREATE DATABASE capsa_template TEMPLATE template0;
  CREATE EXTENSION vector;
  CREATE EXTENSION pg_textsearch;
  ```

  **Who runs which.** The grant, by a superuser. The first statement as the
  role capsa serves as: the server lets a role that is not a superuser copy a
  template it owns, and the base's database is copied by that role. The other
  two by a superuser, in the database the first made. A template a superuser
  made instead is handed over first: `ALTER DATABASE capsa_template OWNER TO
  <the role>;`.
- **The stores.** A `store.Store` is one database's. The service holds the
  home's and opens the database of a base as a second store at the base's first
  request — the home's connection string with the database's name in the path —
  where it runs what a start runs: reach, the ledger, the vector index. At most
  16 are open: the least recently used that no request holds is closed before a
  seventeenth is opened — the open takes the connections the closing freed —,
  and the worker's pass closes one no request asked for in ten minutes. A store
  a long request holds — an import, an export that streams, the sidecar — is
  left alone. A search or a pulse that names no base holds at most eight
  stores at once: the databases are asked in batches of eight, a batch's holds
  let go before the next is taken.
- **The connections.** A store's pool opens at most four connections at once,
  the home's as a base's, the bound set where the pool is opened: a statement
  beyond it waits for one to end. The ceiling is the server's
  `max_connections` — 100 in the image — and the pools of one process are the
  home's and at most sixteen stores of bases: seventeen times four is 68, and
  the rest is a person's `psql` and another process's. Under the suite's
  heaviest tests a search and a pass opened three at most in a store of a
  base; the home's pool opened more than four at once under the tests that
  race leases, and there the bound queues them.
- **The routing.** Every method of the service that names a base runs on its
  store: a read, a write, a search of the base, its tasks, its lint, its graph,
  its import and its export. The home's row is the record of a base: an import
  that refreshes it tells the base's own row in its database, so the two never
  disagree. A plan of its import (`capsa import --dry-run`) reads the same
  store, writes nothing and makes no base.
- **The audit.** The making's row, `bundle.create`, stands in both
  logs under one number — the home's next at the making —, its detail
  naming the database. It is a move's way (below): so the base's log
  starts above the home's head, and the base's next number is one past
  that row. `bundle.delete` stands in the home alone, its detail naming
  the database. The other rows of a base — its concepts', its import's,
  its lint's — stand in its own database.
- **Deleting.** The base's store is closed, the home's row and the grants go,
  then `DROP DATABASE … WITH (FORCE)`. The row goes first, so a row never names
  a database that is gone. A database the server refused to drop stands without
  its row, and the error says so.
- **The backup and the restore.** `capsa backup` holds the home, every database
  the configuration names and every base's database the registry names: the
  registry is read in the home's own snapshot, so the archive holds the bases
  that snapshot names and no second reading, whatever `CAPSA_DATABASE_PER_BASE`
  says at the backup. A restore brings each back where the archive had it — on
  the home's server, under its name, the home loaded first. One the server
  lacks is made before anything is loaded, from the template, by a role with
  `CREATEDB`; a template that is missing is stood first as a start stands it.
  Each database is loaded in one transaction of its own, and a failure at a
  later one leaves the ones before it restored — one the run made as one that
  stood before it: the error names every database by its state, and what the
  run made and did not restore is taken back.
  An archive that holds a base's database is refused where the setting is `off`
  ([hardening.md](hardening.md)).
- **The archive's format.** The manifest's `format` is 2: every table's bytes
  stand in the file in gzip, of the standard library, and the table's entry
  names it (`compression: "gzip"`) with the bytes' length as they stand there.
  The manifest is written after the data, in a head's region as wide as it can
  be — the copy alone knows a length —, and the digest of the archive is over
  the manifest and the bytes as the copy wrote them, a restore decompressing
  before it verifies: a byte changed or a stream cut short is refused. The
  backup takes the digest from the file it wrote, as a restore reads it. An
  archive of the format before (1) carries no compression and is restored as
  it always was; a capsa made before this one refuses the format 2 as newer.
- **The move of a base out of the home.** `capsa migrate-bases` moves the
  bases an older installation keeps in the home into a database each — once:
  the setting is on by default, and a base made before it stood on for an
  installation waits in the home until it is moved. With it off the command
  refuses:
  no base has a database, and a registry row naming one would make a base
  invisible. Without `--yes` it is a dry run: the plan — a base, its rows by
  table, the database it would take — and nothing written. The setting is on
  for every `capsa serve` first, each restarted with it, and only then `--yes`
  runs: a server still running with the setting off reads the home, where a
  moved base's rows no longer stand. A dry run and an applied run print one
  line that says so. One run of the command stands in an installation at a
  time, a dry run's alike: it holds the
  home's advisory lock from before it reads the registry to its end, so a
  second run waits and then reads the registry as the first left it — a base
  the first moved it names as one that has a database, and it drops no
  database under another run's hands. A base's move is one
  request. In the home's transaction the base's row in the registry is taken
  `FOR UPDATE` first and every table that holds the base's rows but the audit
  log in `SHARE` mode after it, so every write in flight has ended before a row
  is read and none begins: the rows are one snapshot. Every row of the base
  moves — its own row, the concepts with their chunks, vectors and words, the
  versions, the tags, the links, the near edges, the notes, the leases and the
  ranks, the reads, the blobs, the review's marks, the connections with their
  secrets, the assets and the audit rows — under the ids they had, written into
  the new database in one transaction of its own. There the sequences of the
  numbered tables start one past the greatest id moved: the identity ones
  (`concepts`, `tags`, `task_notes`) and the serial ones, of the assets and the
  connections. The
  audit log has no sequence: its next number is read under a lock, so the
  move's row, `bundle.migrate`, stands in both logs under one number — the
  home's next. The base's counter starts above the home's head at the move, no
  number is used twice in either log, and a cursor held before the move resumes
  right after it. Verified there — the counts by table equal, one concept read
  — the home forgets the rows, the registry names the database and the audit
  row is written, in one commit. The home keeps its own rows and every other
  base's; the base's own row stays in it as the registry's. A failure before
  that commit leaves the home as it was and drops the database that was made.
  A move writes its mark as the comment of the database it makes —
  `capsa-migrate:<bundle id>:<attempt>` — and drops a database of the planned
  name only on that mark naming the same base: a stray, the database of an
  earlier run that did not end, is dropped before the move; one that no move
  of this base made is refused, `ErrDatabaseTaken`, and never dropped. A write of the base that waited for a move — a concept's
  write, a list, a task's note, its claim, the renewal or the release of its
  lease, its rank, a count of a concept's reads, a relink — answers
  `ErrMoved`, and nothing lands in the home: the write is made again in the
  database the registry names, and a count or a relink is skipped — by its id,
  the base the write was allowed to and no other one under the same slug. A
  lease's renewal answers it too when the move committed after the caller
  read the task: its guard asks the registry by the base's id, never through
  the concept, of which the home keeps nothing then. The lease's release
  answers it by the same guard — after a release, a completion or a failure,
  and after a claim that is undone —, and the lease is released in the
  database the registry names: none stays live there until it runs out. An
  export with `--since` from a cursor below the move's number goes on: the
  base's own log holds what changed before the move under the number it
  had, and the archive the HTTP API streams walks the same log.
- **The guard of a write.** In the home every write of a base's rows holds the
  base's row in the registry in share mode for its transaction, so a move waits
  for every write in flight — its rows are in the copy — and a write that
  waits for a move reads the row as the move left it. In a base's own database
  the same statement finds the base's own row and holds that: no connection of
  the home's pool is taken, for a base that names a database is never moved
  again.
- **The window of a move.** A pass of the worker over every base at once — a
  chunk's vector, the near edges, the normalised words, the ranks, the leases
  that ran out — that is in flight while a base moves loses what it wrote
  into the home for that base, and its next pass closes the loss in the base's
  database: a chunk left pending is embedded there and a lease that ran out is
  released there. A count of a concept's reads in the window is lost, as a
  failed flush of the counts is. `capsa migrate-bases` is run while no import
  is in flight; the import is guarded concept by concept, so nothing is lost
  either way.
- **A database dropped by hand.** Every path of the base answers 503 naming the
  base, and its row stands in the registry. Each request of a base in its own
  database asks the home whether its database still stands.

**A read that names no base.** With the setting on, the service reads the
registry by its databases — in the home, a page at a time behind a cursor
(`BundleDatabases`): a row a database, with the first of the caller's bases in
it, and no count of any base computed. The listing (`ListBundles`) is not the
discovery's: it counts every base and refuses past ten thousand, and a registry
of any size is read by its databases. The service asks the store of every
database a base the caller may read lives in — the home's for a base of the
home's —, one database after another: never together, since each is a load on
one server. The token's restriction is the filter's in every database asked: a
base outside it is in no answer, wherever it lives. A search asks each database for the candidate width,
never the limit, with the one filter; the lists merge by the score of the mode
that answered — in `hybrid` each database answers its fused list — and the
union is cut once into one page. The vectors compare, since one model, one
recipe and one width are the installation's. **BM25's figure is each database's
own**: its statistics are its index's, so the words' scores are honest only
where two databases are alike. The nearest words (`SearchSimilar`) answer
in a database whose legs found no row and merge by their similarity, and the
words as written (`SearchFTSAsWritten`) so, before them; the union keeps
their mark while no database found a row, and a row found anywhere sends
them back to nothing. Neither sets its database's mode: the mode names the
legs that answered there, and by it the databases are one union — another
database's vectors stand, and the answer's mode is the word search's alone
where the words as written are what answered. The figures of a base — its concepts, its
chunks, what a row carries — are read in its own database, and the pulse sums
the ticks of one day over them and over the home's, whose feed holds what the
home wrote of a base. The merge is the service's, in the process: a
`store.Store` stays one database's and every query is the store's. Each
database counts its ids from its own sequence, so nothing resolves a concept by
its id alone: a key of a search is its base's and its concept's. The query log
is the home's: a search is one row there, whatever databases it asked.

A database that still cannot be opened is left out of such a read — the search,
the figures, the pulse — and the server's log names the base. No answer says so.

**The change feed that names a base reads that base's log wherever it lives.**
The page, the baseline, the seek by a time and the newest rows are asked of
the store that serves the base, and so is the export by `--since`: the cursor
is that log's own number, exact. A base whose database cannot be opened
answers `ErrBaseDatabase`, never a page without the base's rows. **The feed
that names no base spans every log the token may read:** the home's and every
database with a base of the token's. Its cursor is a position, one number a
log — a log named by its database, `""` the home —, the number after the last
row of that log the page showed. A page is one read a log, `limit+1` rows after
the log's number; the lists are merged by their stamps, ties by the log's name
and the row's number, and cut once to `limit`; `has_more` is true when the
union stands over `limit`. A log's entry moves to its last row shown and a log
whose rows were all cut keeps its entry, so no row is missed between two pages
and none is repeated. A log the position does not know — a base made, moved or
granted after the page — is read from its beginning. The baseline is a position
a log at its head: the stores of a batch are opened before its heads are read.
A token whose every base lives in the home is over one log, the home's, and is
answered as it always was: integers, exact. A database that cannot be opened is
left out of a page over several logs and named in the server's log, and it
keeps its entry in the position and makes `has_more` true: a client that pages
to the end meets the log again when it opens, and never pages past its rows.
The home's audit log holds what the home wrote of a base in a database of its
own: its
`bundle.create`, which the feed never shows — the feed's kinds do not move —
and its `bundle.delete`, a row of the home's feed, answered to a call that
names no base, for one naming the deleted base finds none. No store of a base is
given the feed's wake, so a write in a base's own database wakes no event
stream; no store of a base is bound to the meter, so `/metrics` counts the
home's calls alone. `capsa doctor` and `capsa ready` ask the home alone.

**The worker's passes go through every database.** A pass reads the registry
once, in the home, and runs on the home's store, then on the store of every
base that has a database — one after another, never together, each held while
the pass runs on it and let go after. The pending chunks are embedded in the
database they wait in; the near edges, the normalised words, the links at a
start, the ranks at a start and the leases that ran out are made or released
in each; a task whose lease ran out is read and written through the store of
its base, never the home's. A cursor of the near pass is one database's: a
page of one moves no other's. The counts of what waits — `PendingChunks`,
`StaleEmbeddings`, `IndexingTotals`, `WordsWaiting`, `NearWaiting` — are one
read a database and the sum, and a bundle's row carries its own numbers.
The search statistics are made fresh in each at the end of a command that
changed content. `capsa index` runs the same methods, so it spans with them
and its figures are the sums. A database that cannot be opened is named in the
log — its base's slug, never more — and the pass goes on; an error of a pass
on a database ends it with what the databases before it did. With the setting
off a pass asks the home's store alone, and the registry is not read.

**The start goes through every database.** After the template stands and the
service is wired, every base's database of the registry is brought to the head
as the home was before it — the ledger applied, the index of the vector search
ensured —, one after another, never together, each opened and closed at once,
awaited before the server is ready. A database that is not on the server —
dropped by hand — or does not answer is named in the log and the start goes
on: a request for its base answers 503, as for any database that cannot be
opened. Any other refusal — an extension missing, a ledger this binary
refuses, an index that could not be built — ends the start, naming the
database, as the home's does. With the setting off nothing is asked.

### The one write

`UpsertConceptIn` is one transaction. It reads the stored concept by its key and
judges the guards: the expected version, `MustNotExist`, the lease rule, and —
for a write that names the version it read (`WriteOptions.RefusesTrashed`) — the
trash, which the statement asks again (`deleted_at IS NULL`). Then:

1. The concept's row, by one statement that carries the guards: an `INSERT`
   under the unique key, or an `UPDATE` that names the version the write read
   and the lease rule.
2. What hangs under it: the chunks (a chunk whose text did not change keeps its
   vector), the links, the tags, the version.
3. The audit row, last.

A refused write writes no row, and a row that cannot be written takes the write
back with it. A write of unchanged content writes no version and changes no row of
the concept; its audit row alone is written, when there is one — with two
exceptions. A task's addressee: where the row's column differs from its file's
key, the write sets the column, under the version it read and the lease rule — a
lease of another token refuses it as it refuses a changed write. A file of a
connection: where the write carries one, the file's row is
set anew where its facts ask for it (the source hash alone moved, or the row was
gone and the file is back), and the audit row is written only where that row moved
or its mark did. A write whose statement found
the concept moved on since its read is read again and sent again, four times at
most, and answers the conflict then. A write that was the victim of a cycle of
locks — with an adoption, with a bundle's deletion — is sent again the same way:
the server answers 40P01 and nothing of the write stands; after the fourth round
the write answers the deadlock. An adoption and a bundle's deletion, the other
side of either cycle, take their round again under the same bound.
`WriteOptions.Handoff` is the note the write carries (§9): inserted in the write's
transaction, before the audit row.

A created concept waits for the near pass. A changed write drops the near edges
of both ends and makes both wait again, each under its own key. The lease rules
hold for a writer with no token of its own (`AnyLeaseRefuses`) and for one that
names the lease it holds (`ExceptLeaseOf`), on the server's clock.

### The audit number

`auditRow` is the one function that writes a row of `audit_log`, and every
write that records itself calls it last, in its own transaction. It takes an
advisory lock of the transaction, then `max(seq) + 1`. The lock lives to the
commit, so two writers take their numbers in the order they commit: no number is
passed before its row is visible, and a reader at the head has seen every row
below it. A sequence alone would not give that.

### Errors

Every error the store answers is the package's own. A statement the server
refused is a `*postgres.Error` by its SQLSTATE, or a `store.UniqueViolationError`
naming the index: the server's message is dropped at the store, since it can
quote a literal of the statement. The driver's error is not kept either: nothing
unwraps to it, so neither the message nor the detail of a unique violation is
reachable through a chain. A call that was cut off answers the context's error
itself.

### Vectors

`chunks.embedding` is a `vector` with no width: the column takes any, and a
vector of another width than the store's is refused before anything is sent. A
chunk records the model that made its vector. `SetChunkEmbeddings` is the
indexer's write: it stores a vector on a chunk pending for the model alone, under
the concept's version, and writes no audit row. The write is one transaction
under the adoption's lock, and it stores nothing under a model an adoption
replaced: a late answer of that model leaves the chunk in the page of the
adopted one. A chunk with no vector, or one
another or no recorded model made, is pending. A vector's recorded identity
carries its width at every width but the first, so a change of the width under
one model leaves every chunk pending: the next `capsa index` makes every vector
again at the new width, and until then the search's predicate
(`vector_dims(embedding) = n`) keeps the old ones out of the ranking.

The page of the pending chunks adopts the model before it is read. An adoption
is one transaction: every chunk whose vector another model made, or that stands
at another width than the store's whatever model made it, is flagged pending
with its place in the page, the vector kept; every concept waits for the near
pass again — the ones that carry a vector of another width alone when the model
stands and only the width changed; the row `embedding-model` of `meta` names the
model, `embedding-model-replaced` the one it replaced, and `embedding-width` the
width the adoption judged the vectors at. Two adoptions at once read the markers
in order, under a lock of the transaction: of another model, the second names
the one the first adopted as the model it replaced; of the same model at the
same width, the second writes nothing. The place is the concept's key and the
ordinal in six digits, more when the ordinal has more: past six digits the page
is not in the ordinal's order, but each chunk keeps a place of its own.

A vector made before the width was a setting carries the bare name of its
model, which the store's own identity takes at the first width: the rule by
identity leaves it out, so the adoption's flag is what makes it pending. The
counts of the pending and of the stale read that flag beside the rule, for the
adopted model alone, from the first page on — before it they read the rule
alone. The page says of each of its rows whether its vector stands at another
width, and a pass counts the ones it makes again: `capsa index` prints the count
as `at_another_width`.

### Pages

A page is one indexed query with a keyset cursor: a path, a version's number, or
a concept's id and an ordinal. No page of the core hands out an opaque cursor.
A listing under a path prefix reads a range that ends where the prefix does: the
first text above every key of the prefix.

## 5. The searches

The two searches and the grep read the chunks of the concepts a filter keeps.
Each is one statement, and no model is in the path of either search.

### The indexes

| Index | Over | Built |
| --- | --- | --- |
| `chunks_by_words` | `chunks.text`, BM25 under `text_config = 'simple'` | By the migration `0002`, with the schema; built again where it stands at another pair of BM25's parameters than `CAPSA_FTS_K1` and `CAPSA_FTS_B` name — the pair is the index's own, and at the engine's own it is left unspoken. |
| `chunks_by_vector` | `embedding::vector(n)` by cosine distance (HNSW) to 2,000 dimensions, `l2_normalize(embedding)::halfvec(n)` above, where a vector stands and is `n` wide | When a store opens, at the width of the model in use. A second start changes nothing; a start at another width replaces it; a store with no width builds none. |
| `chunks_by_norm_words` | `chunks.text_norm`, BM25 under `simple` | When the word search's normalisation is turned on for a store, and by nothing else. |
| `chunks_by_trgm` | `chunks.text_norm`, trigrams under `gin_trgm_ops` (pg_trgm) | By the migration `0017`, at the upgrade; read by the nearest words' answer alone. |

The builds run under one advisory lock, the transaction's: two processes
that open one database at once build an index once — the vector index's at
an open, a word index's at an open that names a pair and the normalised
words' at the turn of the setting — and the one beside a build waits for it
and reads it built; an open cut off, waiting or building, leaves no lock
behind.

The vector column has no width, so its index is over the expression that casts
to the provider's width, under a predicate that keeps out every vector of
another width. The search names the same expression and the same predicate, as
pgvector's README asks. A vector of another width is never ranked: it stays
pending until it is made again. To 2,000 dimensions the expression casts to
`vector(n)`; above, to `halfvec(n)`, a unit vector first — half precision
takes no component above 65,504, and the cast of a vector as it stands refuses
the write of such a vector and the build over it, where the cosine distance is
the same for a vector and its unit vector (pgvector 0.8.7, 2026-12-31) — and
pgvector's index takes up to 2,000 over `vector` and up to 4,000 over `halfvec`
(its README at v0.8.7, read 2026-12-30), the query is cast the same way in the
order, and the configuration refuses a wider width. The catalogue prints the
cast with the expression in brackets — `((l2_normalize(embedding))::halfvec(2048))
halfvec_cosine_ops` — and a store opening reads the definition for the cast's
type and width, the operator class and the unit vector above 2,000: an index of
another form is built again, as one of another width is. Above 2,000 the candidates come in half precision's order; what that
costs is measured on random vectors alone, and the figure is
[the benchmark](benchmark.md#the-vector-index-over-halfvec-at-2048-dimensions-2026-12-30)'s.

pg_textsearch is the administrator's or the image's (§1). A database without
it is brought no further than the tables, and the start answers `the
migration 0002_pg_textsearch_words_index failed (SQLSTATE 0A000)`: the ledger
keeps the server's code alone, so the migration's name says which extension
is missing. Nothing of the migration is left, and the same start stands once
`CREATE EXTENSION pg_textsearch` ran.

### The filter

`store.Filter` is written once (`filter.go`), and the two searches and the
grep read a chunk through it. It stands on the concept's row before the
ranking or the order, so the limit is never spent on a concept the filter
excludes: the token's restriction by base, the type, the statuses (draft and
stable unless the rest is asked for), the path prefix, the created range, the
updated range and the tags. Both bounds of either range are inclusive; a lower
bound with a fraction of a millisecond goes up to the next one. A filter that
names a bundle outside the token's restriction answers no hits and sends no
statement.

The time filters, the frontmatter's conditions and the tags carry no index
of their own: they are conditions of the one prefilter, compared on the
candidates the searches' indexes reach. That cost is bounded by the
candidates visited, not by the table — and in the vector search the scan
ends at its bound of 20,000 tuples, so a filter that keeps a sliver of a
corpus larger than that bound can leave the leg short. An index for one of
these conditions is not built until a bundle's real size asks for it. The
frontmatter's condition parses one small JSON a row — the frontmatter, kept
as one text — before it compares.

### What travels with a match

A chunk's text and heading are returned once per hit. The query projects the
concept's JSONB down to the title, description, trust tier and staleness fields.
The body's head — its first 1 024 characters — is read beside the header, from
the column itself. This avoids repeating the entire file for each matching chunk
of a long note.
Conditions on frontmatter and tags still read the original data.

### The vector search

A chunk is ranked only when the configured model made its vector. At the
first width (1024) a vector of no recorded model is ranked too: it was made
before the model was kept. The statement joins the chunk to its concept and
its bundle, keeps the concepts the filter keeps, and orders by the distance of
the same expression the index is over. The join's order is the statement's:
the chunk leads and its concept is read by its key behind it (§4, the trash),
so the index serves the order whatever the statistics say of a concept:

```sql
ORDER BY k.embedding::vector(n) <=> $1::vector LIMIT $2
```

Its transaction sets three settings, for its statements alone:
`hnsw.ef_search = 100` (how wide the index's list of candidates is),
`hnsw.iterative_scan = strict_order` (the scan goes on past the first
candidates until the filter is satisfied, in the exact order of the distance)
and `hnsw.max_scan_tuples = 20000` (where that scan ends, so a filter that
keeps nothing does not walk the whole index). The score is `1 −` the cosine
distance. The order among equal scores is the row's key — the bundle's slug,
the concept's path, the chunk's place: the statement's second key, sorted in
step with the index's scan (an incremental sort above it, the distance its
presorted key, so no row beyond a tie at the page's edge is read for it), and
the last comparator of every ranking made in Go. When the index answers fewer
rows than the limit asks, a count decides what the short answer is: one
statement asks how many chunks the filter keeps — the search's own `WHERE`,
the distance and the order left out. The count keeps no more than were
answered: the answer is complete and nothing more runs, as it always is under a
type, a tag or a `where` that keeps few. It keeps more: the store asks the same
question once more as an exact scan — the distance of the column as it
stands, an expression the index does not hold, so the chunks the filter keeps
are read and sorted — and answers that. A full answer is one statement, a
short answer by the filter is two, and a completion is three. The index can be
short with nothing to filter out: its graph over near-identical vectors is not
always whole from its entry point, and over sixty such chunks its scan answered
33 to 36 where two hundred were asked, whatever the width of its candidates
(2026-12-17).

The count reads plain columns alone — that a vector stands, the model, the
filter — and asks the width of no vector: a vector stands outside its row and
is read whole for its width, and a count that asked it of every chunk walked
the base. It may count one chunk more than a search ranks — a vector of
another width, which the search's predicate keeps out — never one less: the
exact statement, which keeps its whole predicate, answers without that chunk.
Measured by the store's benchmarks — `go test ./internal/store/postgres/
-run '^$' -bench 'BenchmarkAShortAnswerByTheFilter2000$' -benchtime 100x`, and
the same with `50000` at `-benchtime 30x`, without `-race` and by no suite —
with a fake's vectors (2026-12-17), p50: over two thousand chunks the count
took 1 to 5 ms, by the filter — 9 to 17 ms while it read the width — and over
fifty thousand, 11 ms under a type and 29 ms under a `where` that keep a
thousand each, 45 ms under no filter — 364 to 474 ms before. A search the
filter keeps short is the index scan and that. The exact statement begins from
the chunks: it reads every vector of the bundles allowed whole, for its width,
then for its distance — 0.95 s over fifty thousand chunks under no filter,
0.49 to 0.50 s under a filter that keeps a thousand. Read from the concepts
instead — the concepts the filter keeps, as a materialized CTE, then their
chunks — it took 0.39 to 0.42 s under a filter that keeps a thousand, better
by a sixth to a fifth, and 1.15 s under no filter: worse by a fifth where the
filter keeps everything, since every concept is looked up by its key where one
sequential scan reads the same rows in passing. The store keeps the statement
from the chunks. A full answer pays none of this.

The bound is of the tuples the scan visits, and the filter stands behind the
index in the plan: when the tuples nearest the query belong to other bundles —
a token restricted to a small bundle — the statement answers fewer rows than
the limit asks, or none. How a restriction and this bound behave together is
measured at one scale, 5,758 chunks; nothing is claimed at a greater one.

The scan of the chunks is the planner's. On a small installation it may
choose an exact scan with a sort over the index; forced is the join's order
alone, never the scan.

### The index of the vector search: its build's memory

The index is built when a store opens and the database has none at the width
of the model in use and in the configured form. The form is `vector(width)`
until `CAPSA_VECTOR_HALF` is on, then halfvec: the expression
`(l2_normalize(embedding)::halfvec(width))`, a unit vector first — half
precision takes no component above 65,504 — and the same form above 2,000
dimensions whatever the setting says, pgvector's index over `vector` ending
there. The column stays `vector`: the full precision is kept, the option is
the index's alone, and over halfvec the search's statement reads the index's
order into a window of candidates and orders the page again by the full
vectors, so a score is the full vectors' cosine. The setting is read at every
open, and the index is one under one name: when the setting turns, the index
of the other form is built again at the next open, as one of another width is,
and no vector is made again; nothing is dropped by hand, and `capsa doctor`'s
`index` check names the width and the form that stand.

Over a table that already holds many vectors the build's
time follows one setting of the server, `maintenance_work_mem`: pgvector
builds the graph inside that memory while it fits, and more slowly once it
does not. A notice then says after how many tuples the graph outgrew it, with
the hint to raise the setting (pgvector's README at v0.8.7, «Index Build
Time», read 2026-12-11:
<https://github.com/pgvector/pgvector/blob/v0.8.7/README.md#index-build-time>).

`CAPSA_INDEX_BUILD_MEM` gives the build that memory for itself alone: a size
with its unit (`64MB`, `512mb`, `1GB`); a unit is read in any case and sent
as the server spells it, and the server refuses any other shape. The build
runs in a transaction of its own, and the value is set there as `SET LOCAL`
sets one — `set_config(…, true)`, the value a parameter — so it ends with
the transaction and no other statement of the server is given it. Unset, the
server's own value stands (64MB on a default server). The number of parallel
workers stays the server's too (`max_parallel_maintenance_workers`, 2 by
default): the README names more workers as a second way to a faster build,
and how many a server can spare is its operator's, as with the memory.

The lock over the writes is the one `CREATE INDEX` holds, from the statement
to the commit, which follows at once; a start stands in it for the build's
whole time, which is the table's time. The index that stood goes first, in a
statement of its own, because a lock taken inside a transaction is held to
its end — over the reads too. The notice of the build is one `warn` line of
the start, as the server says it, with the count of the tuples and the name of
the setting to raise.

Measured on the image of §1 (PostgreSQL 17, pgvector 0.8.7, 4 CPUs,
2026-12-11) with synthetic vectors, unit-normalised by a fixed seed. Each
build is the store's sequence of statements — the old index in a statement of
its own, then a transaction with `SET LOCAL` and `CREATE INDEX` — on a table
of one column of that width. The time is that of `CREATE INDEX` alone.

| Width | Rows | Memory | Docker's default shared memory | `--shm-size=2g` | The index |
| --- | --- | --- | --- | --- | --- |
| 1024 | 5,758 | 64MB | 9.0 s | — | 45 MB |
| 1024 | 5,758 | 512MB | 8.8 s | 8.0 s | 45 MB |
| 1024 | 5,758 | 1GB | 8.3 s | — | 45 MB |
| 1024 | 50,000 | 64MB | 560.4 s, the notice after 13,933 tuples | — | 391 MB |
| 1024 | 50,000 | 512MB | 130.3 s | — | 391 MB |
| 1024 | 50,000 | 1GB | 138.3 s | — | 391 MB |
| 384 | 5,758 | 64MB | 2.9 s | 3.1 s | 11 MB |
| 384 | 5,758 | 512MB | a failure | 2.5 s | 11 MB |
| 384 | 5,758 | 1GB | a failure | 5.8 s | 11 MB |
| 384 | 50,000 | 64MB | 102.1 s, the notice after 28,363 tuples | 93.0 s, the notice after 28,360 tuples | 98 MB |
| 384 | 50,000 | 512MB | a failure | 36.3 s | 98 MB |
| 384 | 50,000 | 1GB | a failure | 45.7 s | 98 MB |

What the table says. Until the graph outgrows it, the memory moves the build
by a second. Once it does, the build is several times shorter with more
memory: at 1024 wide and 50,000 rows 4.3 times from 64MB to 512MB, at 384
wide 2.6 times. From 512MB to 1GB nothing was gained. A value is worth giving
before a base grows past what 64MB holds, and the engine's notice names the
moment. Nothing is given by default: the README asks not to set the memory so
high that the server runs out of it, and capsa cannot see how much a server
has.

On the last stand a vector 1024 wide was built by one process and a vector
384 wide by three, a leader and two workers. While those builds ran, another
connection read the table 88 times and never waited; of its 88 writes 87
waited for the build (SQLSTATE 55P03 under a lock timeout of half a second),
and the one that went through was probed as a build began.

In a container the shared memory matters as much. The README says, under
Docker: «If you increase `maintenance_work_mem`, make sure `--shm-size` is at
least that size to avoid an error with parallel HNSW index builds». Measured
on the image with Docker's default, 64MB of shared memory: the builds at 384
wide ended at once at 512MB and at 1GB, at both counts, in `could not resize
shared memory segment "/PostgreSQL.…" to 533761504 bytes: No space left on
device` — 1GB asked for 1070632416 bytes, the same error — while every build
at 1024 wide stood at the same two memories. Under `--shm-size=2g` every
build stood. A start that meets it answers the server's code alone, as every
error of the store: on the stand SQLSTATE 53100.

### The word search

The statement is the one the move was measured with. The query's text is a
parameter, and the index's name is bound beside it: a statement with a
parameter is a prepared one, and pg_textsearch asks for the index's name
there.

```sql
ORDER BY k.text <@> to_bm25query($1, $2) LIMIT $3
```

`<@>` answers the negative BM25 score, so the best rows come first. The
operator is a score and not a condition: the ordered scan of the index answers
the matches alone. A plan that scores every row — the planner may prefer it on
a small table — answers the rest at a score of zero, and the store drops them.
The statistics are the whole index's: a bundle's hits are
ranked beside the chunks of every bundle stored with it. Measured on
2026-12-11, no bundle lost by it — beside a second copy of the corpus the
restricted search moved by one question at most, and beside a corpus of
another text its figures rose; the same words in another distribution were
not measured ([the benchmark](benchmark.md), "The words beside another
bundle"). The order among
equal scores is the row's key — the bundle's slug, the concept's path, the
chunk's place: the statement's second key, sorted in step with the index's
ordered scan (a tie at the top of the ranking is read whole before its first
row), and the last comparator of every ranking made in Go.

The column is `text` under `CAPSA_FTS_NORM=0`, and under the default while a
chunk of the database waits for its normalised words. Once none does, the
statement is the same over `k.text_norm` and the index
`chunks_by_norm_words`, and the query is the normaliser's
([The normalised words](#the-normalised-words)).

### The tokeniser

`simple` is PostgreSQL's own parser under the dictionary that lower-cases
alone: no stem, no prefix. It cuts both columns: under the default it reads
words the product's own stemmer has already made, so a Russian word's forms
are one by then. The terms of a query are ORed. The heading is not in the
index over the text; the normalised words hold it. The table comes from a
probe of 2026-12-10 on pg_textsearch 1.6.1 and PostgreSQL 17.12, on invented
words.

| Text | Under `simple` |
| --- | --- |
| `backend_runet_ip` | `backend`, `runet`, `ip` |
| `camelCase` | `camelcase` |
| `кое-как` | `кое-как`, `кое`, `как` |
| `foo/bar` | `foo/bar` |
| `user@example.com` | `user@example.com` |
| `db.local:5432` | `db.local:5432` |
| `v1.2.3`, `10.0.0.1` | the whole |
| `https://example.com/page` | `example.com`, `/page` |

A query is cut the same way as a chunk: `foo/bar` asked of the word search is
one term. It finds a chunk with `foo/bar`, and neither a chunk with `foo bar`
nor one with `foo` alone.

A run of Han characters — Chinese — is one term to `simple` too (probed on
2026-12-25: `to_bm25query('公共图书馆')` is that one term), and a word inside it
is no term of the engine's. The index over the text as written keeps it so.
Under the normalisation the run is cut into its overlapping pairs before the
index ([below](#the-normalised-words)), so that a word of two characters or more
inside a run is found by a term, and one of one character only where it stands as
a run of its own.

### The normalised words

`chunks.text_norm` holds a chunk's heading and text, word by word, as the Go
stemmers make them — an English word by one, a Russian one by another, a
French one, a Spanish one and an Arabic one by their own (`fts_norm_fr.go`, `fts_norm_es.go`,
`fts_norm_ar.go`):
the word is sent to a stemmer by the letters it is written with and its
accents are folded first (`fts_norm_lang.go`: `langOf`, `foldAccent`); a word
of another language is left as it is, lower-cased — under
`CAPSA_FTS_NORM`, on by default; the setting is the database's, alike on every
process that writes into it. A concept's title is among the words of its first
chunk alone — the chunk of the least ordinal — before its heading and its text,
so a title that stands in the frontmatter alone is found by the word search;
the write and the pass make a chunk's words by one function, and the two give
one `text_norm`. With the setting on, a write carries the column
and the word search reads it, the query made by the same stemmer, once no
chunk of the database
waits for it: while one does, written with the setting off, the search reads a
chunk's text as written and finds it as it did before. Every chunk carries the
rule its words were made by (`norm_rule`); the store's rule is the ninth, the
eighth with a concept's title among the words of its first chunk, and a base
made under the one before is made again by the pass; a chunk made by a newer
rule is left as it is — an older binary does not undo what a newer one wrote —
and while one stands the search reads a chunk's text. An Arabic word is
stemmed by `stemAR`, ported by hand from the Snowball definition (read on
2026-12-25): the letters normalised, the suffixes in backward mode, then the
prefixes, the definite article among them. Two rules stand beside the
definition. The first: the final ت does not go where an alif stands before it
and the word is five letters or more, so the ات of a sound plural without the
article is the noun's and is cut whole — by the definition alone قرارات gave
قرارا and never met قرار. The second: where ال stands at the word's start and
the definition's prefixes' step would take it, the article goes before the
definition runs and the remainder is stemmed as the bare word — a word with its
article is stemmed as the same word without it (الحيوان is حيوان, as حيوانات is;
by the definition alone it was حيو). Where the definition refuses the article
the stem is its (الذي is الذ). A broken plural is not joined to its singular
(الخيول is not حصان), and بلد does not find البلدان: the bare word loses its ب
to the verb's path (لدان), and the word with its article is stemmed as that bare
word — by the definition alone the two met, the article's letters counted in the
noun's Step 1b. Measured on 2026-12-25 through the product in the word mode, on
ten documents and thirty questions: R@5 66.7, R@10 66.7 and MRR@10 0.667 with
the port as published and with the first rule; 60.0, 60.0 and 0.600 with both —
الحيوانات asked by الحيوان is a term's now and was the nearest words', and
البلدان asked by بلد is no term's now. SciFact's 300 do not move by the word
leg: R@5 86.3, R@10 90, MRR@10 0.783 before and after. A run of Han
characters is cut into its overlapping pairs (`fts_norm.go`: `isHan`,
`termStep`), on both sides of a search alike — `公共图书馆` is
`公共 共图 图书 书馆`, and a query's `图书馆` is asked as `图书 书馆`, which
the document's run holds — with no dictionary and no dependency: a word of
three characters is found by its two pairs. A run of one character stands as
itself, and a run beside another script's letter or a digit is cut from it,
the Latin rules changing nowhere. Until the pass has reached a chunk of such a
base the search reads its text as written, and in that window — after an
upgrade that changes the rule, until the worker of `capsa serve` has given the
base its words page by page — the forms a stemmer joins are not found: `run`
does not find `running`. `capsa index` makes them now — in the database: a server already
running keeps its answer that a chunk waits until the worker's next tick, when
its pass asks again, and reads the words from then; no restart is needed — for a
server on the new binary; a server still on the one before leaves the new words
as they are — its pass makes again an older rule's chunks alone — and reads a
chunk's text while a newer rule's stands. The
store asks whether a
chunk waits with one statement when the setting is turned on, at the end of a
pass, and at a search only while its last answer is that no chunk waits and
thirty seconds have passed since it was given; a stale answer costs the
improvement, never a hit. So while that answer stands a chunk written with the
setting off is not found by the word search of a process with it on — up to
thirty seconds, until its next search — and then through its text until a pass
has made its words; every process finds what it writes itself from the write.
An answer that a chunk waits stands until this process asks again: a pass does,
first and last, and so does the count. A process that runs no pass and serves
no statistics (`capsa mcp`) reads the text until it restarts, and loses no hit.
`FillTextNorm` makes the column for the chunks that have none and for those an
older rule made — the worker of `capsa serve` and `capsa index` run it: a page of concepts in key order behind a
cursor, 200 chunks a statement, no audit row. The pass writes a chunk's words
only on the heading and the text it read, so a chunk rewritten meanwhile waits
for the next pass. `CountChunksWithoutNorm` is how
many wait for the search — a pass begins with it — and `capsa stats` answers it
as `words_waiting`; a chunk of a newer rule is counted there, and read through
its text, and is never made again. With the setting off, a write leaves the column empty and
the search reads a chunk's text. A chunk a later write takes over keeps the
column as it had it, empty or not.

### The nearest words

When the word search answers no row — in the hybrid, when neither leg does —
the plain index is asked first, and the nearest words after it.
`SearchFTSAsWritten` is the word search's standby: the statement of the word
search under the setting off — `-COALESCE(k.text <@> to_bm25query($1,
'chunks_by_words'), 0)` through `chunks_by_words` — with the text as written,
on the same filter and the candidate width. It sends no statement when its
answer would be the one the word search gave: the normalisation off, or a
chunk waiting for its normalised words, the text being read then. A word the
normaliser cannot cut is found here alone: `memoryList` is `memory list` in the
normalised words and one term, `memorylist`, in the plain index. Its score is
the plain index's own and is merged with no normalised one: the two BM25
indexes are not one measure, each counted over the statistics of its own
terms; the service judges it by no line of a base and keeps it in no history.
Where it answers no row too, `SearchSimilar` answers the chunks nearest to the
query:
`word_similarity($1, k.text_norm)` above 0.6 through `<%`, the twenty most
similar first, on the filter the two searches share, and of the chunks of the
store's rule alone: `k.norm_rule = $2`, the rule a bound parameter. A chunk
whose words another rule made waits for the pass as a chunk without words does,
and is not a candidate while its words stand populated. The threshold holds for its
statement alone: a read-only transaction, `SET LOCAL`. `<%` is a bitmap index
scan on `chunks_by_trgm`, and the similarity is computed on the candidates alone;
an order by a `similarity()` computed on every row is a sequential scan, and is
asked nowhere. The normalisation off, the column stands empty and nothing is
answered. The figures and their day are in [the benchmark](benchmark.md).

### The grep

The grep builds no index of its own, and `EnsureSubstring` answers nil. The
trigram index is the nearest words' (above), over the normalised words alone;
the grep reads a chunk's text as written. The grep is one statement,
`strpos(lower(k.text), lower($1)) > 0`, on the same filter as the
two searches, in the order of the concepts' keys and the chunks' places. It
ranks nothing and every hit's score is zero. Its cost is a scan of the chunks
of the concepts the filter keeps, and no search of the product calls it:
`capsa eval` does.

### The plans

The plan is the planner's on every statement, and one thing is forced: the
join's order of the searches an index orders, where the chunk leads (The
vector search). On the
suite's data — a few dozen chunks of 1024 dimensions, read with
`EXPLAIN (ANALYZE, BUFFERS)` on 2026-12-10 — each statement takes this shape:

- **The vector search** reads every chunk with a vector of the model's, joins
  it to its concept and its bundle, sorts by the distance and cuts to the
  limit. With so few candidates the exact scan costs less than a walk of
  the index; where the planner finds the walk cheaper, it goes through
  `chunks_by_vector` under the three settings above.
- **The word search** scans `chunks_by_words` in the order of the score once
  the table has its statistics, and the filter is applied to each match as it
  comes: the scan goes on until the limit is filled or the matches end. A
  table without statistics is scored whole and sorted, and that plan answers
  the chunks that do not match at zero: the store drops them. The answer is
  the same under both.
- **The grep** reads every chunk's text, joins those carrying the needle to
  their concepts and sorts by the concept's key and the chunk's place. That
  scan is its cost, and nothing narrows it before.

**By size.** Measured on 2026-12-25 on a server of the pinned image — one
concept a chunk, a vector of 1024 of `random()` for each, the index built as
the store builds it, the table analysed after every size, and the statement of
the vector search read with `EXPLAIN` alone under the three settings above, at
the width of a search of the default limit (32) and at the reranker's (100). At
100 chunks the planner serves the search by the exact scan: every chunk read,
sorted and cut to the limit. From 200 chunks on it goes through
`chunks_by_vector`, at every size read — 200, 300, 600, 1,000, 3,000, 6,000,
10,000, 30,000 and 50,000 — and the cost it gives the search grows slowly with
the size: 21.52, 38.00, 54.45, 87.38, 251.99, 498.94, 541.41, 557.70 and 561.33
at the width of 32, where the exact scan costs 21.21 at 100 chunks (at 50,000
chunks the reranker's hundred is costed at 1,664.57). The bundle named moves
nothing: behind one that keeps a tenth of the concepts, one that keeps nine
tenths, and with none named, the plan and its cost are the same. What turns the
planner is its estimate, not the count: `vector_dims(k.embedding) = 1024` is a
comparison the statistics do not know, estimated at half a percent of the table
— 50 candidates at 10,000 chunks — and against so few the walk of the index
costs less than a scan from two hundred chunks on.

**When the statistics are made fresh.** A big import or an indexing pass
leaves the planner on the statistics of before, where the word search is
scored whole and sorted instead of walking its index. So `capsa import` that
created or updated a concept, and `capsa index` that embedded or normalised
a chunk, end with `ANALYZE` of the tables the plans read — `chunks`,
`concepts`, `bundles`, `tags` and `concept_tags` — one statement a table,
awaited, through the store. The refresh runs on what the command committed,
whatever a later step of it does; a run that changed nothing calls none, and
the server's worker runs none: autovacuum does the rest there. A role that
owns no table and is no member of `pg_maintain` is not refused its statement:
the server skips it with a warning. Whether the role may take each table is
read from the catalog before the statement — PostgreSQL 17's `MAINTAIN`
privilege — never from the statistics' stamps, which a server with
`track_counts` off keeps unmoved by a successful `ANALYZE`; the five
statements run whatever the statistics say, and the store answers
`ErrAnalyzeDenied` when the role may not. The command says once on stderr what
to run as the owner — the document says `analyzed: false`, and the command's
exit status is its own: a refused refresh changes nothing in it, so an import
whose prune is refused above the line exits 1 with `analyzed: false` in its
document, for what it wrote stands.

## 6. The links

A link is one row of `links`. The primary key on `src_id`, `kind` and `dst_id`
holds one edge for a source, a target and a kind: a link made twice is one edge,
and a concept's neighbours are each answered once, with no duplicate to take away.

- `ListNeighbors` is one statement over the two directions: the edges that leave
  the concept, on the primary key, and those that reach it, on
  `links_to_concept`, united and ordered by path, kind and direction. A link to
  itself is both ways.
- `ListDependsOn` reads the `depends_on` edges of the concepts given, with the
  path and the status of each target. The target is joined with no condition on
  its bundle: a dependency may point out of the bundle. No id is no statement.
- `CountLinks` counts the edges that leave the concepts of one bundle.

### The relink pass

`RelinkSources` names the concepts to link again, in the order of their
keys: the whole bundle, in pages of 500 behind the key, or those whose
`link_paths` name a path. `link_paths` is an array in the concept's `data`.
`0007_concepts_naming_a_link.sql` makes a GIN index on `data->'link_paths'`
under the default operator class, the one that answers `?` — a member of
the array — by its key (`jsonb_path_ops` does not: the statement is read by
a scan of the table then). The statement asks the expression as the index
is written, under no `COALESCE`, and has no page: it answers the rows that
name the path from the index, and no file of the bundle's other concepts
is detoasted. This read follows every stored concept, in the path of a
write. On 3,000 concepts, each naming one path (PostgreSQL 17.12,
2026-12-10): 4 buffers, 0.05 ms by the index; the statement under
`COALESCE`, a scan of the table — 55 buffers, 2.1 ms.

`RelinkTo` is one transaction, and writes no audit row: a link is made from what
the file already says. Its first statement judges the version the file was read
at and locks the row until the commit (`WHERE key = $1 AND version = $2`). No
row means the source was rewritten since its file was read: nothing is written
and `(0, false, nil)` is the answer. Then the source's edges go, an edge is made
per link whose target is stored, and `link_paths` becomes what the links name,
in order.

### The literal page

`SearchLiteral` reads the stored file, never the chunks. A round is one
statement: the next 128 concepts of the bundle behind the cursor, in the order
of the keys, inside the token's restriction (`allowedBundles`, the rule of
every search) and the filter's created range, its bounds placed as the filter
places them. The needle is looked for in Go, line by line. The cursor is a key
and a count of lines: not signed and not opaque.

## 7. The audit
The audit log and the change feed over it, the query log, the usage and the
tokens: each is a table `0001_store_tables.sql` made, and none holds OKF
content. `0003_records.sql` changes three of them as the statements here need
them:

| Table | What `0003_records.sql` adds | What a query filters or orders by |
| --- | --- | --- |
| `audit_log` | `audit_log_by_at (at, seq)` | the pulse's walk of the feed over a window of time |
| `query_log` | `query_log_by_at (at, id)` | the prune, the oldest rows first; the pulse's walk, the newest |
| `tokens` | `tokens_newest_first (created_at DESC, id DESC)`; the two unique indexes renamed `token.name` and `token.hash` | the listing, newest first; a create's refused name and hash |
| `tokens` | `created_at` to the microsecond | two tokens made one after the other, listed in that order |


#### The query log

A logged search is one row of `query_log`: no counter, no audit row, a
transaction of its own, so a search never waits for the change feed's number.
`id` is the row's own number: unique where the time ties at a millisecond,
and the key of every listing. `tool`, `mode` and `at` are columns; the rest is
`data`, one jsonb. The query is content: it is stored as written, and no
statement reads it but one that answers the row. One text is not stored: a
query with a NUL character in it is refused by jsonb, and the row is not
written. The sender drops the error, as it drops every error of a logged
search: the search is answered, and its row of the log is missing.

| Method | The statement | The index it reads |
| --- | --- | --- |
| `QueryLog` | `INSERT INTO query_log …` | none |
| `RecentQueries` | `ORDER BY id DESC LIMIT $1` | `query_log_pkey`, backwards |
| `QueriesBefore` | `WHERE id < $1`, the tool and the mode when named, `ORDER BY id DESC` | `query_log_pkey`, backwards |
| `QueryByID` | `WHERE id = $1` | `query_log_pkey` |
| `QueryStats` | the fold's counters and the rows after the watermark, one statement | `counters_pkey`, `query_log_pkey` |
| `FoldQueryLog` | one transaction: the page, the watermark, the counters | `query_log_pkey` |
| `PruneQueryLog` | `DELETE … WHERE id IN (SELECT id … ORDER BY at, id LIMIT $3)` | `query_log_by_at` |
| `QueryMisses` | `WHERE at >= $1 AND at < $2`, the bundle filter in the statement: the window's rows grouped by the query, the tool, the mode and the base — the lines whose newest ask found nothing or weakly — the searches behind them, their count and one page, in one statement | `query_log_by_at`, a bitmap |
| `BestScores` | `WHERE at >= $1 AND mode = $2`, the rows that answered a row and not by the nearest words: their best scores by base, in one statement — read from the rows, never from the fold's counters, which keep sums and no score | `query_log_by_at`, a bitmap |

A limit of zero or less answers no rows on every read.

`QueryMisses` reads the window alone, never the log whole. With 200,000 rows
over thirty days — 46,531 of them in the seven days asked — it reads the
window's rows by `query_log_by_at`, a bitmap over 950 heap blocks, sorts them
on disk (7.4 MB) and groups them into 7,000 lines: a page of 21 and the counts
in 262 ms, in one statement (2026-12-12, a stand of the image's). The counts
are of searches: `empty` and `weak` sum how often each line of the list was
asked, `words` is the lines themselves, and the three are the same from page to
page: the window is `[from, until)`, the first page's read fixes `until`, and
every page after is read over the same two bounds — a search logged between two
pages is on neither page nor in their counts. A fold
changes no answer — a row folded is still a row — and a prune that took the
window's oldest rows moves `since`, the oldest row the window holds; two tests
of the suite pin both. A row keeps the search's own signal, `low_confidence`
in its `data`: a line is weak by that key alone and by no threshold of the read,
and a row logged before the key was kept is on the list by an empty ask alone.
A row keeps a second mark, `similar`: the nearest words alone answered, so
nothing was found — such a row is weak to the list, and no base's history.
`BestScores` reads the rows of one mode over a window that answered a row and
carry no such mark, by base — the history of what a base's words find. It is
read from the rows and never from the fold's counters, which keep sums and no
score: a fold changes no answer, and a prune that took the rows took their
scores with them.

`QueryStats` adds up two parts in one statement, so they are one snapshot:
the counters the fold keeps — rows of `counters`, named `query_log:` and the
tool — and the unfolded tail, the rows after the watermark. No answer walks
the folded log, and a fold changes no count.

The fold is one transaction:

1. The page: at most `limit` rows after the watermark by `id`, keeping the
   rows up to the first younger than a minute. A row can commit after a row
   stamped later than it; a fold that stopped at the head would pass it by
   for good.
2. The watermark moves by a compare-and-set: `INSERT INTO counters … ON
   CONFLICT (name) DO UPDATE SET value = EXCLUDED.value … WHERE
   counters.value = $expected`. The value is the `id` of the last row the
   page took.
3. Each tool's counter grows by its rows' sums, in one statement.

A second caller of the same page fails the compare: it answers 0 rows and
no error, and nothing of it is written. The watermark is an `id`, which does
not tie as a time does, so a page that the limit ends inside a millisecond
loses no row: the rows after it stand after the watermark.

The prune deletes folded rows alone: `id` up to the watermark and `at`
before the time given, the oldest first, at most `limit`, in one statement.
Its page is read from `query_log_by_at` in the index's own order. The delete
then finds those rows in the table, and at 2,000 rows reads it whole, by a
hash join with the page (2026-12-10): the planner's choice at that size. A
log never folded keeps every row, and the statistics lose nothing of what is
deleted.

#### The tokens

A bearer token is one row of `tokens`. `name` and `hash` are columns under
their own unique indexes; `created_at`, `last_used_at` and `revoked_at` are
its instants. The rest is `data`, one jsonb: the prefix, the scopes, the
restriction by base, the tool groups, the life (`expires_at`, RFC 3339 in UTC,
when the token has one) and `called`. No `bundle_ids` is every
bundle and no `tool_groups` the installation's groups. `created_at` is kept
to the microsecond, so two tokens made one after the other are listed in
that order; every other instant of the schema is kept to the millisecond.

The two unique indexes are named `token.name` and `token.hash`: a refused
create answers the index by its name.

`user_id` (`0014_token_account.sql`) is the account a token is made for. It
is nullable: absent is the installation's token, as every token is before
that migration, and no row is written for one. Its reference to `users`
takes a deleted account's tokens with it. The row keeps what a token was
made with: a right is not cut here, but by the service at each request, from
the account the read below brings with the token.

| Method | The statement | The index it reads |
| --- | --- | --- |
| `CreateTokenWithGroups`, `CreateTokenWithExpiry`, `CreateTokenFor` | one transaction: `INSERT … RETURNING`, then the audit row; the last writes `user_id`, NULL for the other two | `token.name`, `token.hash`, `users_pkey` (the reference) |
| `GetTokenByHash` | one statement: `FROM tokens t LEFT JOIN users u ON u.id = t.user_id WHERE t.hash = $1`, and a subselect over `user_bundles` for the account's grants as they stand | `token.hash`, `users_pkey`, `user_bundles_pkey` |
| `GetToken`, `GetTokenByName` | `WHERE id = $1`, `WHERE name = $1`; then `ChangesPending` once, on a token that names a webhook with a cursor, and its cursors' rows once (`token_webhook_cursors`, the primary key) | `tokens_pkey`, `token.name` |
| `ListTokens` | `LEFT JOIN users` for the login of each token's account, `ORDER BY created_at DESC, id DESC LIMIT $1`; the rows are closed before `ChangesPending` and the cursors' rows are asked, once a token that names a webhook | `tokens_newest_first`, `users_pkey` |
| `RevokeToken` | one transaction: `SELECT … FOR UPDATE`, one guarded `UPDATE`, then the audit row | `tokens_pkey` |
| `SetTokenWebhook` | one transaction: `UPDATE … WHERE id = $1 AND revoked_at IS NULL RETURNING`, then the audit row (`token.webhook`) | `tokens_pkey` |
| `ClearTokenWebhook` | one transaction: `SELECT webhook_url IS NOT NULL … FOR UPDATE`, the `UPDATE` alone where a webhook stands, then the audit row (`token.webhook`) | `tokens_pkey` |
| `ReleaseTokenName` | one guarded `UPDATE` | `tokens_pkey` |
| `TouchToken` | `UPDATE … WHERE id = $1` | `tokens_pkey` |

A create whose name is taken answers `ErrTokenNameTaken`, naming the name. A
create whose hash is taken answers the violation that names `token.hash`.
Neither leaves a token or a row behind: the audit row is written in the
create's own transaction, after the token's.

A revoke renames the row: `name` becomes `<called>#revoked-<8 of id>` and
`called` keeps what it was named, so no create can meet the old name on the
index. The statement stands on the row the transaction read under a lock —
live, and still under that name. Revoked twice, it writes no second row.

`ReleaseTokenName` is for a token of an old installation, revoked while its
row still held its name. The same guarded write frees the name, and no audit
row is written: the revoke's row named the token. A live token, a renamed
one and an unknown id answer false.

#### The audit log and the change feed

An audit row is one row of `audit_log`, written by the write it records or by
`Audit` and `WriteAudit` in a transaction of its own. `seq`, `at`, `action`,
`bundle_id`, `path` and `changed` are columns; `data` is one jsonb holding the
token, the actor, the bundle's slug and the detail. A bundle that is gone
keeps its id on the row and names itself in the detail.

The head of the log is its newest `seq`. A row takes its number under a lock
held to its commit, so no number is still in flight below the head.

A bundle's head is the newest `seq` of its own rows: every write of a bundle
carries its row, so it moves with a write of that bundle and with nothing
else. It is the key a bundle's lint is answered under (docs/design.md §7).

| Method | The statement | The index it reads |
| --- | --- | --- |
| `Audit`, `WriteAudit` | one transaction: the audit row | `audit_log_pkey` |
| `AuditAfter` | `WHERE seq > $1 ORDER BY seq LIMIT $2` | `audit_log_pkey` |
| `BundleAuditHead` | `SELECT COALESCE(max(seq), 0) FROM audit_log WHERE bundle_id = $1` | `audit_of_bundle_by_seq`, one entry backwards |
| `Changes`, `ChangesOf` | one statement: the page `WHERE seq > $1 … ORDER BY seq LIMIT $n`, and the head beside it | the page `audit_that_changed`, a concept's rows `audit_of_path`; the head `audit_log_pkey`, backwards |
| `RecentChanges` | the same page, `ORDER BY seq DESC` | `audit_that_changed`, backwards; `audit_of_bundle` under a restriction, then a sort |

A page of the feed and the head are one statement, so they are one snapshot:
a row that commits under a reader is in the page or under the head it is
answered, never between the two. The statement answers one row even when the
page is empty: the head alone. A limit of zero or less is no rows, and the
head still.

The page's filters are the statement's own: the feed's kinds, `changed`, the
token's bases and — `ChangesOf` alone — the path. A row of another bundle,
or of none, is never read for a restricted token. A row answers identifiers
and a version alone: of the detail, two keys are read where the row stands,
the slug of a bundle that is gone and the version, and the rest never leaves
the database.

`ChangesOf` with no path answers an empty page and the head: no row of a
concept stands without a path, and a row of a bundle as a whole is not one
of them.

The administrator's log (`GET /api/admin/audit`) is one more reader of that
machinery: it spans the logs the same way — the home's and every database of
the registry, whatever a token may read — with `AuditAfter` a log, the
statement of one log and no other, and the pages merged by the stamp and cut
once as the feed's are: every row once, with its detail whole. Over one log —
every base in the home — the route answers as it always did and `since` is an
integer. Over several logs `since` is `0` or absent alone, the page answers
its position in `next_cursor`, and a database that cannot be opened is named
in the log and left out: it keeps its entry and `has_more` stands until it
opens.

#### The seek by a time

`FirstChangeSince` is one statement: `SELECT min(seq) FROM audit_log WHERE
at >= $1`. Every audit row is searched, the hidden ones among them. No row
at or after the time answers false; a time before the first row answers the
first row. The answer is exact after a step of the clock: it is the smallest
number among the rows at or after the time, whatever order their times came
in.

Each index of the feed, the seek, the query log's page, the pulse and the
prune is the one the planner chose for its statement, read from `EXPLAIN` on
6,000 audit rows and 2,000 logged searches (2026-12-10). The seek alone is
never answered from `audit_log_by_at`: the planner walks the primary key from
the lowest number with the time as a filter, and stops at the first row at or
after the time. That costs the rows before the time, so a recent time on a
long log is the dear one.

#### The pulse

The pulse is two walks over a window, each one statement, newest first, cut
to a number of rows.

| Method | The statement | The index it reads |
| --- | --- | --- |
| `ChangeTicks` | `WHERE changed AND action = ANY($1) AND at >= $2 … ORDER BY seq DESC LIMIT $n` | `audit_log_by_at (at, seq)`, then a sort |
| `QueryTicks` | `WHERE at >= $1 … ORDER BY id DESC LIMIT $n` | `query_log_by_at (at, id)` by a bitmap, then a sort |

The restriction by base is a filter of each statement. On the query log the
bound is met by the rows answered: a row of another bundle is not read, and
`cut` is true only when the rows kept reached the number asked for.
`QueryTicks` never names the query's text: of a row's `data` it reads the
latency, the count of the results, the bundle and the token.

#### The usage

A usage row is one day's use of one provider: one row of `usage` by a day, a
role, a kind, a model and a host. It records use, not knowledge: it is grown,
never audited and in no feed.

`GrowUsage` is one statement for every delta:
`INSERT … SELECT * FROM unnest(…) ON CONFLICT (day, role, kind, model, host)
DO UPDATE SET calls = usage.calls + EXCLUDED.calls …`. Two writers of one
row leave the sum of their deltas. A statement may not touch one row twice,
so the deltas of one key are summed before it is sent.

`UsageRows` reads `WHERE day > $1 ORDER BY day DESC, role, kind, model, host
LIMIT $2`. `$1` is the day before `since`, and a day is UTC's. The primary key
`(day, role, kind, model, host)` serves it: the newest day first, and inside a
day by role, kind, model and host.

#### The journal

A call of an MCP tool and a call of a route of `/api/v1` or `/api/admin` is
one row of `journal` (`0013_journal.sql`): `seq` an identity — the page's
cursor; `at`; `token_id`, the row's id and never a value; `actor`, the token's
name as the audit log carries it; `kind`, `tool` or `api` under a check; `name`,
a tool's name, or the method and the route's pattern with a space between;
`bundle`, the slug the call names, NULL when it names none; `target`
(`0024_journal_target.sql`), the key of a concept a call reads, NULL when it
reads none; `targets` (`0031_journal_targets.sql`), the keys of the documents a
read of several answers, in their order, `{}` when there are none; `status` —
a tool's `answered`, `is_error` or `refused`, a route's three digits; `ms`; and `bytes`
(`0039_answer_ledger.sql`), the encoded size of the answer the call read — the JSON of
a tool's result as it went out, a refusal's text for a refused call — 0 for a row of a
route and for a row written before the column: a count, never a text. It records use, not knowledge: no counter
grows, no audit row is written and no feed carries it. No column can hold what
a call carried — a query, a body or an argument's free text — and no
credential: the journal takes none from a call, not the bearer, not an
argument's text, not a request's raw path. The recorder of each door makes a
row of identifiers it names itself, and keeps what a call gave only when it
is one. The `bundle` is read from one argument — of a tool whose schema
defines it, of a route that reads it from its query — and kept only when it
is a slug by the one grammar; a value that is not one is a client's text, and
the path's `{slug}` is read the same way.
The `target` is kept by the two calls that read one concept alone —
`memory_get`, and the GET of one concept's file on either door of the API —
and is an identifier, as the query log's hit keys are: `slug/path`, the
bundle's slug and the concept's path as they are stored. It is written for a
concept the read found alone: a concept that is not stored, a path that is
refused and a bundle the token may not read leave the column empty, whatever
the client sent — never an argument's text is read for it, and never a
request's raw path. The key is the concept's name as the store holds it, and
no rule of a key judges a name by what it spells: a concept stored under a
name that spells a token is found under it, and the column keeps that key as
any other — the one way a key can hold a token's value: as the name of a
concept the store already holds under it, the store's own name and not the
journal's doing. Every other call keeps none — a search is the query log's, a
write the change feed's. No index is the column's: no read filters or orders
by it.

The `targets` are kept by a read of several documents — `memory_get` with
`paths` or `sections` — in the order the documents were answered, and `target`
is then the first of them, so that a reader of `target` alone finds the first
document and what it found before the column stood. Only the documents the
answer holds are kept: an entry that stands with an error and one the byte
budget dropped write none, and a read of one document by `memory_get` keeps
one key in both. The column is never NULL and has no index of its own. A row
with a `target` and an empty `targets` — one written before the column, or by
a route of the API, which reads one concept per route — answers one `targets`
of a page: the page makes the list of the one key, and writes nothing.

| Method | The statement | The index it reads |
| --- | --- | --- |
| `Journal` | `INSERT INTO journal …` | none |
| `JournalPage` | `WHERE seq > $1`, the kind, the token and the bundle when named, `ORDER BY seq LIMIT $n`, and the head's `seq`, in one statement | `journal_pkey`; `journal_of_token`, `journal_of_bundle` under a filter |
| `JournalPageIn` | `JournalPage`'s statement under a `JournalFilter`: the three filters, and a session's — a row is kept by the account's own calls (`token_id` in its sessions and in its tokens) or by the base it names among the bases it owns | the same indexes |
| `FoldJournal` | one transaction: the page — the rows a tool wrote after the watermark, the oldest first, at most `$1`, none written less than the grace of a minute ago; the counter `journal:` moved by a compare-and-set; the ledger grown | `journal_pkey`; `counters_pkey` |
| `AnswerLedger` | the ledger's rows of the days from `$2` — the day is `since`'s in UTC, whatever the session's zone — and the journal's rows a tool wrote after the watermark, summed as a fold sums a page, in one statement, and the two summed again by the key: a key answers one row; a token and a bundle narrow both | `answer_ledger_pkey`; `journal_pkey` |
| `PruneJournal` | `DELETE … WHERE seq IN (SELECT seq … WHERE at < $1 AND (kind <> 'tool' OR seq <= $2) ORDER BY at LIMIT $3)` — `$2` the fold's watermark: a tool's folded rows and every route's row by its age; a journal never folded deletes the route's rows alone (`kind <> 'tool'`) | `journal_by_at` |

The row is written after the call's work is done, outside the call's own
transaction, on a wait of two seconds: a store that is slow or refuses takes
nothing from the answer, and the row is lost — the gap a lost row leaves in
`seq` is read by nothing. A page is read from the newest number backwards only
by its cursor: `since` absent is a baseline at the head, and the rows come
oldest first. The worker deletes the rows older than
`CAPSA_JOURNAL_RETENTION_DAYS`, pages of a thousand, as it prunes the query
log — ten pages a pass, and a pass that stops at that cap with a page still
full runs again on the worker's next pass; the hour between two passes begins
once no expired row stands.

#### The ledger of the answers' bytes

The journal's `bytes` are summed into `answer_ledger`
(`0039_answer_ledger.sql`): one row a day in UTC, a tool, a token's id and the
slug the call named — empty when it named none — with the calls and the bytes
of their answers. Counts alone: no text is kept, the table is in no feed and
grows no counter. The worker's `fold-journal` pass folds the journal as it
folds the query log: `FoldJournal` takes a page — at most a thousand rows a
tool wrote after the watermark, the oldest first, none written less than
the grace of a minute ago — written is the call's end, its `at` and `ms`,
never its start, so a call longer than the grace is not foldable before its
row commits — grows the ledger and moves the watermark, the counter
`journal:`, by a compare-and-set, in one transaction; a page sent again lands
once. A route's row carries no bytes and is never a fold's. The pass runs
before `prune-journal`, and the retention deletes a tool's folded rows — a
row at or under the watermark — so none is deleted before a fold has counted
it; a route's row is no fold's and goes by its age, a journal never folded as
one folded. `AnswerLedger` reads the ledger's rows of the days asked and the
journal's unfolded rows in one statement, so the two are one snapshot, and
answers a key in one row — the day, the tool, the token and the bundle summed
once. It answers `memory_health` with no bundle (`bytes`, `more_tools` — at
most eight lines, the greatest week first, fitted to the byte budget) and the
`answer_bytes` of `GET /api/admin/status` (every tool): the calls and the bytes
by tool over to-day and over the seven days it ends — what the agents are answered, counted while no
row of the journal stands to be counted.

## 8. The users

The console's login: fourteen methods on `users`, `sessions` and
`user_bundles`. The first two are of the first migration; `0009_user_roles.sql`
adds a user's role and the table of the bases a user is given, and
`0010_member_levels.sql` the level of a grant. A session's
foreign key to its user and the indexes below serve every statement.

| Index | What it serves |
| --- | --- |
| `users_by_login` (unique, `login`) | The read by a login, and the decision between creators of one login. |
| `sessions_by_hash` (unique, `hash`) | The read of a session: one statement. |
| `sessions_of_user` (`user_id`) | `DeleteUserSessions` and `SetUserPassword`: every session of a user goes together. |
| `sessions_that_ran_out` (`expires_at`) | The janitor's page: `expires_at <= now()`, the earliest first, stopped by the limit. |
| `user_bundles_pkey` (`user_id`, `bundle_id`) | The grants of one user: a session's read and a user's read take them by the user's id. |

The store hashes nothing and compares nothing: PBKDF2 and the comparison are
the service's. `User.PasswordHash` and `Session.Hash` are never JSON, and no
error and no audit row carries either. An audit row names the user by its id.

| Statement | Clock | Answer |
| --- | --- | --- |
| `CreateSession`: one `INSERT`, `created_at` and `expires_at` from one reading of `now()` | The database's | `ExpiresAt - CreatedAt` is the ttl; an unknown user is `ErrNotFound`. |
| `GetSession`: one `SELECT`, `expires_at > now()`, beside its user's `disabled_at`, role and grants, each with its slug and level | The database's | Ran out or unknown: `ErrNotFound`; the user disabled, or a user with no base: `ErrUserDisabled`. |
| `ExpireSessions`: one `DELETE` of the page, each row found by its address | The database's | How many went; a live session is never taken; no audit row. |

- `CreateUser` reads the login first. A creator that raced another is refused
  by `users_by_login`, with the same `ErrLoginTaken`.
- `SetUserDisabled` writes nothing for the state the user is in already: no
  row, and `disabled_at` keeps its first time. A door is closed behind the
  same count as a demotion (`ErrLastAdmin`): the last admin who can sign in is
  never disabled.
- `DeleteSession` judges nothing. `DeleteUserSessions` writes one row, when
  something went.
- `SetUserPassword` writes the hash and, unless it is told to keep them, deletes
  the user's sessions in the same transaction, under one row whose detail
  carries how many ended and `keep_sessions`: a row that cannot be written
  takes the hash and the sessions back. An unknown user is `ErrNotFound` and
  gets no row.
- `ListUsers` has no bound: every user, in login order.
- `users.role` is `admin` or `user` under a check, and its default is `admin`:
  a user made before the column stood is an admin. `user_bundles` stands under
  two foreign keys, `ON DELETE CASCADE` — a bundle deleted takes its grants, a
  user deleted takes theirs — with the pair as its primary key. It holds ids
  alone. `user_bundles.level` is `read`, `write` or `owner` under a check, and
  its default is `write`: a grant made before the column stood gives what it
  gave.
- `CreateUserAs` makes the user and its grants under one audit row. A role is
  never written outside the two: the check refuses it.
- `SetUserRole` and `SetUserDisabled` are one statement each, behind the same
  `admins` CTE: it locks every admin who can sign in — of the role `admin` and
  not disabled — in id order and counts them where they stand, on the row as
  the request that held it left it and never on the snapshot the statement
  began with. A demotion and a disabling move only where another such admin
  stands, or where the user is not one: two admins demoting themselves at once
  leave one (`ErrLastAdmin`), a demotion and a disabling at once leave one, a
  disabled admin is demoted and a user of role `user` is disabled whatever
  admins stand. A user is made only where a base is given (`ErrUserNoBundle`).
  A role already the user's moves nothing and writes no row.
- `SetUserBundles` is one statement in three parts: a grant outside the list
  goes, one of the list that stands not comes in, and a grant whose level moved
  is a move — the count of what moved decides the audit row, so the same bases
  at the same levels again write none and a level moved writes one. A user of
  role `user` keeps at least one: an empty list is `ErrUserNoBundle`; an
  admin's may be emptied.
- `SetUserBundleGrant` and `RemoveUserBundle` write ONE grant of one user — by
  an owner's hand or by an administrator's (`Hand`): the first gives a level or
  moves one, the second takes the base off the user. A grant at `owner` is
  moved or taken by an administrator's hand alone (`ErrOwnerGrant`); the last
  base of a user of role `user` stays (`ErrUserNoBundle`); the same grant again
  writes no row. `BundleGrants` reads the grants of one base in login order.

## 9. The tasks and their leases

A task is a concept of `type: Task`. Its lease is seven columns of `concepts`
in `0001_store_tables.sql`: `lease_token`, `lease_holder`, `lease_claimed_at`,
`lease_until`, and the holder's `lease_session`, `lease_harness` and
`lease_machine`. The four are empty while nobody holds the task; the holder's
three are empty when the claim's source named none. A rule about a lease is
judged on the database's clock (`now()`), never on the caller's. No statement
of this family writes a version: a claim is not a transition.
`0005_task_leases.sql` drops `tasks_in_rank_order` of `0001` — the rank alone,
over every bundle at once — and makes the three indexes the last column names.

| Statement | Its rule, in the statement | Read by |
| --- | --- | --- |
| The claim by the id (`ClaimTaskRowBy`) | `UPDATE concepts SET lease_token = $2, lease_holder = $3, lease_claimed_at = now(), lease_until = now() + $4 * interval '1 millisecond', … WHERE id = $1 AND type = 'Task' AND status IN ('open', 'stable', 'in_progress') AND (lease_token IS NULL OR lease_until <= now()) RETURNING …` | The primary key: one row. |
| The queue (`ClaimNextReadyTaskIn`) | A CTE takes the bundle's open tasks under the path prefix whose lease is free and whose every `depends_on` target is `done`, in the order of the board (`rank`, then `path`): `LIMIT 1 FOR UPDATE SKIP LOCKED`. The `UPDATE` claims that row under the claim's rule again. | `tasks_in_board_order (bundle_id, rank, path) WHERE type = 'Task'`. |
| The janitor (`ExpireTaskLeases`) | One transaction. Three lists, lowest id first and at most `limit` each: `in_progress` with a lease that ran out, `in_progress` with none, another status with a lease that ran out. One statement clears a row of the first or the third where it still holds the token that was read, the lease has run out and the status is the one read. A task of the second list is returned and not written. | The first and the third: `tasks_by_lease_end (lease_until) WHERE lease_token IS NOT NULL`. The second: `tasks_without_lease (id) INCLUDE (bundle_id, path, lease_holder, lease_token) WHERE type = 'Task' AND status = 'in_progress' AND lease_token IS NULL`. |
| The announcement (`AnnounceTaskLeases`) | One transaction. One page of `limit` live leases of `in_progress` tasks inside their last third and with no stamp, lowest end first — the third is the one the service passes, a third of `CAPSA_TASK_LEASE_SECONDS` (the length a claim and a renewal are made under), capped by `(lease_until - lease_claimed_at) / 3`, what a never-renewed row shows of its own length: a renewal moves the lease's end and keeps its start, so the third is never computed of the row alone; the page's clock is the server's, read once in the transaction before the page and bound beside the third, so the index serves its range — a process clock ahead of the server's excludes nothing. Before the page the base of every candidate is held `FOR SHARE` (`holdBase`), a base moved since the read or gone is left out of the pass, and the table's own lock is taken (`ROW EXCLUSIVE`): a base's row, then the table, then a row — the order of a move, which holds the base's row `FOR UPDATE` and the tables under `SHARE` before it deletes the base's rows, and never waits for a row the page holds. Then the page locks the rows it answers (`FOR UPDATE OF c SKIP LOCKED`): a lease another transaction holds is skipped this pass and taken the next; then one guarded statement a lease, on a row the page holds — the task still `in_progress`, holding the lease the page read: the token, and the end and the start as the page read them, so a lease released and taken again by the same token is another lease — not announced, inside its last third — sets `lease_announced_at` and answers the seconds left and the third crossed, all on `clock_timestamp()`, the moment of the write, and the audit row `task.lease_soon` is the request's last entry under the task's bundle. The stamp and the rows stand in one transaction: a row that cannot be written leaves every stamp of the call unset, and the next pass announces again. No version is written and no lease is taken. | `tasks_by_lease_end (lease_until) WHERE lease_token IS NOT NULL`: the page is the range above the clock to the third's bound, both parameters, in the index's own order. |
| Renew and release | `RenewTaskLease` moves `lease_until` alone, where the token is the holder's and the lease is live, and clears `lease_announced_at`. `ReleaseTaskLease` empties the seven columns where the token is the holder's, a lease that ran out included. | The primary key. |
| The leases' reads (`GetTaskLease`, `ListTaskLeases`) | One statement each, with `Live` on the database's clock: the lease of one task, live or ran out; every lease of a bundle's tasks, in the order of their ids. The second has no bound: the board and the task list read a bundle's leases whole. | The primary key for the one. |

Under `READ COMMITTED` a second caller's claim waits on the row, then judges
the rule again on the row as the first caller left it: it finds the lease
taken and answers `false`. Two workers of the queue never take one task, and
a task behind a page of one rank is reached: there are no pages.

The journal is the table `task_notes` (`0001_store_tables.sql`): `id`, an
identity column and the journal's order; `concept_id`; `at`; and `data` with
the token that noted (`actor`) and the `text`. A note goes behind the task
it names under the lease rule of a put, with the audit row `task.note` last,
and its detail carries the task's id, never the text. The text reaches the
journal's reads and nothing else.

The handoff is a note a concept write carries (`WriteOptions.Handoff`). The
write inserts it in its own transaction, after the version and before the
audit row, so the write's guards are the note's: a refused write leaves no
note, by the version or by a lease. A write that changes nothing takes no
lane: it leaves no note, and no lease judges it.

The board's order is the task's `rank`. A task written with no rank takes its
creation time in milliseconds; `FillTaskRanks` gives it to the tasks written
before the rank existed and never overwrites one that stands. `SetTaskRank`
is the rank alone under the lease rule of a put, with the audit row
`task.reorder` written last. `RenumberTaskRanks` is one transaction.
Its first statement takes the rows it would write `FOR UPDATE`, each
once and in id order, and the lease rule of a put is judged on them: a
task another token's lease holds, ran out or not, refuses the renumber
whole — nothing of it stands — with `ErrLeaseHeld` naming the holder, the
end and the task. A claim or a release that lands meanwhile waits for the
renumber, so the lease the ranks are written under is the one that was
judged. Each guarded statement is then checked against the rank that was
read.

| Error | When |
| --- | --- |
| `ErrBadClaimant` | An identifier of the claim is outside its grammar. Refused before anything is sent. |
| `ErrLeaseHeld` (`*LeaseHeldError`: the holder and the end; the task too, of a renumber) | A reorder, a renumber or a note under a lease of another token, ran out or not. |
| `ErrNotFound` | A reorder or a note where no task of the bundle stands at the path; a handoff on a task that is not there. |
| `ErrInvalidTaskNote` | A note's text is empty after trimming or longer than `MaxTaskNoteText` characters; a handoff on a creation, on a concept of another type, or on a write without its audit row or its token's id. |

## 10. The rest

### The assets (`0028_assets.sql`)

Three tables carry a bundle's files beyond a Document's source
([docs/files.md](files.md)): `assets`, `connections` and
`connection_secrets`. The last two are made with their family and written by
no code — a connection is built by its own step over the provider's own page;
their columns are the design's, and the secret stands in the database whose
protection is the host's ([hardening.md](hardening.md)), read by the one
method that calls the provider and in no answer.

- **`assets` hangs facts under a concept of the type Asset.** `concept_id`
  references `concepts` with `ON DELETE CASCADE`: the concept goes, and its
  row with it — the trash takes nothing of it, a purge takes both.
  `assets_concept` is UNIQUE on `concept_id`: one row for one concept.
  `connection_id` references `connections` with `ON DELETE SET NULL`, and
  `(connection_id, external_id)` is UNIQUE — the key a source knows a file by.
  The bytes are never in the table: `sha256` names them in the file store
  (`internal/filestore`). The stamps are `timestamptz(3)`, as the tree's are.
- **The row rides the concept's own write.** `store.WriteOptions.Asset` carries
  an `AssetInput`; `assetOf` refuses, before anything is sent, one on a concept
  of another type and one ill-formed (`store.ErrInvalidAsset`). In
  `concepts_write.go`'s `writeIn` the create lane runs `insertAsset` — one
  `INSERT … RETURNING id`; a row that stands for the concept is a unique
  violation, the store's error by its SQLSTATE — and the changed lane runs
  `upsertAsset`, the same statement with `ON CONFLICT (concept_id) DO UPDATE`:
  the facts set anew, `fetched_at` moved where the hash changed, the attempts
  and the read's stamps cleared. Both stand last of the lanes and before
  `auditRow`, under the concept's guards: **a refused write leaves no half an
  asset**, and a write that changes nothing writes no row — the row stands as
  it was. In a list (`UpsertConceptsIn`) one refused item stores none.
- **The waiting page.** `assets_waiting` is a partial index on
  `(state, next_attempt_at) WHERE state IN ('pending', 'failed')` — the two
  states an attempt waits in. `AssetsWaiting` asks of it with one statement, a
  keyset page after a cursor `(next_attempt_at, id)` in that order; the write
  sets `next_attempt_at` with a waiting state, so a waiting row always has it.
  An `EXPLAIN` test pins that the index serves the page.
- **A picture without a vector.** `0033` adds `assets.unembedded`: why a picture's asset stands at `embedded` with no
  vector, as the indexing pass judged it (`store.AssetUnembeddedReasons`: `no_capability`, `type`, `large`,
  `no_bytes`, `refused`); NULL for every other asset. `ListPendingImagesAfter` is the pictures' page: it asks
  `adoptModel` first, as the texts' page does, and lists a picture by the chunks' rule or the adoption's flag.
  The page reads the chunks of an empty text in `(concept_id, ord)` order, and `chunks_pictures` is a
  partial index on `(concept_id, ord) WHERE text = ''` — the pictures' chunks alone, not the texts'; an
  `EXPLAIN` test pins that it serves the page.
  `SetImageVector` is the pass's one write: the chunk takes its vector under the concept's version, as
  `SetChunkEmbeddings` stores a text's, and in the same transaction the asset is stamped embedded — only
  where the chunk took it, so a page's count is never under what was committed and a stamp never names a
  replacement. `MarkImagesUnembedded` and `SetAssetUnembedded` write the reason with no audit row (the
  pass's fact, not a person's write), the latter under the version the pass read and only while the picture is
  still pending for the model — a judgement that comes after the model's own vector writes nothing —, and beside it
  `assets.unembedded_model` — the identity of the model whose pass judged it. A picture the model asked
  of judged by itself `refused`, `type` or `no_bytes` is in no page, no statement and no count of that
  model: its bytes go to the provider once, not every tick. One judged `no_capability`, or by another
  model, is listed again. A vector another model
  made stays — never ranked, pending until it is made again. A changed write of the concept clears the
  reason and its model. The stamp and the judgement take the concept's row `FOR SHARE` before they read its version and
  hold it to the commit: a write of the concept takes the row first and the asset's row last, so under the
  hold the pass's statement finds the row as the version's. A guard by a subquery on the version alone
  does not — under read committed an `UPDATE` that waits for a write holding the asset's row re-checks the
  version from the snapshot of its start, the one the write replaced, and stamps the replacement.
  `CountImagesUnembeddedBy` is the count `capsa stats` names: the pictures pending for the
  configured model, by the rule of the chunks beside the adoption's flag, as their page lists them — a
  status read that writes nothing.
- **The read.** `GetAsset` is one statement — the row joined to its concept
  under `deleted_at IS NULL`, by the bundle and the path — and a concept in the
  trash, an unknown path and a concept with no row answer `ErrNotFound` alike.
  `scanAsset` reads the nullable columns into the row's pointers and nothing
  of a file: the row is names, a hash and stamps — never a text.

### The connections (`0028_assets.sql`, `0030_connections.sql`, `0034_connections_listing.sql`, `0035_connections_reconcile_after.sql`, `0036_connections_listing_max.sql`)

The tables are `0028`'s: `connections` — a bundle's row, `UNIQUE (bundle_id, title)`, its settings as the
design's columns and the pass's `cursor`, `next_pass_at`, `backoff` and `state` — and `connection_secrets`, one
JSON a connection under `ON DELETE CASCADE`. `0030` adds `cursor_at` — when the cursor last moved, NULL until a
pass kept one; the age alone is in a view, never the value — and the partial index `connections_due` on
`(next_pass_at, id) WHERE state = 'active'`, the page of the due.

- **The doors' writes.** `CreateConnection`, `UpdateConnection` and `DeleteConnection` take their audit row
  (`connection.create`, `connection.update`, `connection.delete` — the identifier alone) and write it last, in
  the write's own transaction: the secret is written with the row — the make's, and a change's where one is
  given — and a refusal writes nothing. A title the bundle's another connection's is `store.ErrExists`, as
  `TakenTitleError`. A drop leaves the assets: `connection_id` becomes NULL by `ON DELETE SET NULL`.
- **The one read of the secret.** `ConnectionSecret` answers the JSON to the service's `sourceOf` alone;
  `ListConnections`, `GetConnection` and `ConnectionsDue` never touch `connection_secrets`.
- **The pass.** `ConnectionsDue` is one statement over `connections_due`, at most `ConnectionPageLimit` rows by
  `next_pass_at` and `id`. `ConnectionSynced` moves the cursor under the cursor the pass read — `WHERE id = $1
  AND cursor = $4`, one statement, as a claim is: a second replica's write of the same page changes nothing and
  answers false — and a listing's page lands only where the connection stands at the root the pass read
  (`ListingPage.Root`): a root changed between the listing and the landing keeps the page not — and the audit row of a pass that changed something (`connection.sync`, the id and its counts)
  is written only where it landed. `ConnectionFailed` grows `backoff` and moves `next_pass_at` by the service's
  doubled delay; `ConnectionRefused` sets the state; `ConnectionDue` is «sync now»; `WakeConnections` is a
  provider's notification — `UPDATE … SET next_pass_at = now() WHERE id = ANY($1::bigint[]) AND state =
  'active'`, the active ones among the ids named due at once, no cursor, no `updated_at` and no audit row: a
  wake says that something changed and is no change of its own; `ConnectionsOfProvider` answers the active
  connections of one provider by id — the candidates a notification verifies before it names any.
  `AssetByExternal` finds the
  asset a change names by `(connection_id, external_id)`, with its concept's path and version.
- **A listing's stamp** (`0034`). `connections.listing` is the number of the listing a pass reads — 0 where
  none is — and `assets.listed` the mark of the listing that named the file: bookkeeping columns, in no view.
  `ConnectionSynced` takes a page of a listing: where the page is the listing's first the number is one above
  the greatest mark on the connection's assets and above `connections.listing_max` (`0036`), the greatest number
  a listing of the connection ever took — the first page stands it at the number too — never a number an old mark
  holds nor one a listing took, so no mark is cleared; a listing that named no file leaves no mark, and the
  replacement listing another root begins under a pass of it takes another number — and
  the files the page names are marked with the number — in
  the cursor's transaction, only where it landed. `ConnectionAbsent` is one bounded statement — the
  connection's assets, taken by a pass, not gone and their mark not the number's, or gone with their concept
  still live whatever their mark (the write that set the row gone landed and the trash after it did not, or the
  write-back that follows did not land: the deletion is asked again until it is whole), where the number is
  not 0 — at most `ConnectionPageLimit` rows by `id`; `ConnectionReconciled`
  asks the same predicate, the concept joined. `ConnectionReconciled` ends the turn: where an asset is absent
  still the number stands and `next_pass_at` is now, where none is the number is 0; the pass's
  `connection.sync` row is written there, last. `connections.reconcile_after` (`0035`) is where the next pass
  asks the absent from: the id of the last asset a turn looked at, kept by `ConnectionReconciled` where one is
  absent still, 0 where the number is cleared — the next round asks from the head. A listing's first page
  stands it at 0 beside its number, and `UpdateConnection` with another root stands the cursor empty, the
  number and `reconcile_after` at 0, and the next pass now.
- **A gone-write under the number.** `AssetInput.UnderListing`, when positive, is the number of the connection's
  listing the write was decided under: before the write's lane is chosen the request holds the connection's row to
  it (`FOR SHARE`, so a page that would move the number waits for the write), another number answers
  `ErrListingMoved` and nothing of the write lands — the concept with it; a write that would send no row — the
  content the concept's already — answers the guard alike. Then the asset's own row, in the same transaction:
  one marked with the number was named by a live change under the listing since the selection, and the write
  answers `ErrAssetNamed` and lands nothing either — the listing stands where it did. The reconciliation's
  gone-writes carry the number; a page's own deletions carry none.
- **The write-back's guard.** `AssetInput.BringBack` is set by the reconciliation's write-back alone: the change
  was built from a row read gone with the write's source hash, and in every lane — under the concept's row,
  before the asset's is read: in the changed lane after the mark is read again, before the upsert; in the
  unchanged lane and the revival, before the renewal — the asset's row is read for share and the write lands
  only where it is still `gone` with that hash; another state, another hash or no row of the connection under
  the concept answers `ErrAssetMoved` and nothing lands, so the hash read before another write is never written
  over it, and a concept in the trash is not revived over such a row.
- **The mark in the write.** `AssetInput.Listed`, when positive, is the number of the connection's listing the
  change that wrote the row was read under: the row is marked with it in the write itself — with the row in the
  create and the changed lane; in the unchanged one the mark alone, or the row too where its facts ask for it
  (the source hash alone moved, or the row was gone and the file is back) — so a file a live
  change names under a listing is never absent from it, from the write on and not from the page's landing. A
  write that carries none leaves the mark as it stands.
- **A fetch on demand.** `AssetFetched` writes `sha256`, the state `read` and `fetched_at` under the source
  hash the asker read, the hash the asker read, the size and the modified time the asker read and the state
  `pending` — `sha256 IS NOT DISTINCT FROM NULLIF($5, '') AND state = $6 AND source_hash IS NOT DISTINCT FROM
  NULLIF($7, '') AND size = $8 AND modified_at IS NOT DISTINCT FROM $9` — and answers false where the row is
  no longer as it was read: another ask stored the bytes first, or a write set the row anew under the ask with
  another source hash — still with no hash and pending —, or, where the source gives none, with another size or
  modified time, whose bytes the ask's are not. The
  audit row `file.fetch` (the asset's id and the hash) is written only where it landed; an unknown path is
  `ErrNotFound`.

### The announcement of a lease (`0029_lease_announced.sql`)

`lease_announced_at` is one column of `concepts`: when the janitor announced
that the lease is about to run out, once a lease. NULL is a lease not announced
— a claim makes one so, a renewal clears it, and a release, a completion, a
failure and the janitor's write-back clear it with the lease's other columns. The
stamp and the feed's row `task.lease_soon` are one request in the store (§9, the
announcement). A task written before this file has none.

### The token's webhook (`0027_token_webhook.sql`)

A token's webhook is eight columns of its row: the address (`webhook_url`), the
secret (`webhook_secret`), the cursor (`webhook_cursor`) and the delivery's
state — `webhook_attempts`, `webhook_next_attempt_at`, `webhook_last_status`,
`webhook_failing_since` and `webhook_given_up`. Nothing is backfilled: a token
made before the migration has them NULL or at their default, and names no
webhook. The address and the secret are read and written here alone; every
answer carries the host of the address and whether a secret stands, never the
secret itself.

- **The set and the clear.** `SetTokenWebhook` writes the address and a new
  secret on a live token, in one transaction with its audit row (`token.webhook`);
  the delivery starts over. `ClearTokenWebhook` reads the row under `FOR
  UPDATE`, as the revoke does: of two clears at once the second reads what the
  first left and writes no row, and a token with no webhook is left as it is.
  Neither is a change of the feed.
- **The cursor** is the number of the last change posted or given up. NULL is a
  webhook not placed: the worker's pass puts it at the head of the feed before
  the first post (`WebhookPlaced`), and nothing is pending it until then.
- **The delivery's state** is the worker's pass's alone to write. `WebhookDue`
  lists the live tokens whose webhook is due, the oldest first. `WebhookDelivered`
  moves the cursor and clears the failure. `WebhookFailed` keeps the cursor,
  counts the attempt and sets the next; a next attempt NULL gives the change up
  — the cursor moves to it, and the count of the given up grows once: a
  repeated call for the same change finds the cursor there and counts it no
  more. Each stands on a token that still names a webhook; one cleared or gone
  under the post answers `ErrNotFound`.
- **The changes pending.** `ChangesPending` counts the feed's rows after a
  cursor, in the token's bases — a count, never a page. The reads that answer
  a listing and one token make it, one statement a token that names a webhook
  with a cursor, and never the gate's read of a request. `ListTokens` closes its
  rows before it asks: a count asked while the rows were open held one
  connection of the pool waiting for another, and as many listings at once as
  the pool holds connections waited for each other.

### The webhook's cursors (`0032_token_webhook_cursors.sql`)

`token_webhook_cursors` is the delivery's state of a token's webhook on a log
beside the home's: with `CAPSA_DATABASE_PER_BASE=on` the audit log of a base
lives in the database of its own (§4), and the worker's pass reads every base
the token may read — the home's log first, as it always did, then each base's
through the store of its database. The columns of `tokens` (the section above)
stay the home's feed's alone; a base's log keeps its cursor and its per-change
state in a row of its own, in the home, where the tokens stand: `(token_id,
database)` is the key, and `cursor`, `attempts`, `next_attempt_at`,
`last_status`, `failing_since` and `given_up` mean what the token's columns do,
for that log alone. No row is a cursor not yet placed: the pass makes the row at
a base's first turn and puts the cursor at the head of that base's feed, and
nothing is posted from that log before. A placed cursor is not placed again:
two servers' passes that saw one log unplaced each read a head, and the second
moves the first's cursor nowhere — the changes between the two heads are
neither skipped nor posted twice. A set stands the cursors unplaced — the row
stays, its cursor NULL — and an unplaced one is placed.

- **The walk and the bounds.** The order is each feed's own: the delivery is
  at least once and ordered within a base, never across — across bases it is
  the registry's. A repeat is told by the bundle and the cursor together, as
  the event carries both: a base's log is numbered on its own, and the same
  number stands on another change of another log. The bounds are the pass's in
  all — 50 changes over the home's log and every base's, 10 seconds a post,
  five attempts and the backoff of 1, 5, 15 and 60 minutes. A backoff on one
  log holds no other: a token is due when any of its logs is, and a log whose
  next attempt stands is not asked. A database that cannot be opened is skipped
  with a line at debug, its cursor left where it is. With the setting off no
  row is made and the home's log alone is read, as before.
- **The writes.** `WebhookCursorPlaced` makes the row where none stands and puts
  the cursor there where none is placed — on a token that names a webhook
  alone, else nothing is written and it is no error; where a cursor is placed
  already, nothing is written either. `WebhookCursorDelivered` moves the cursor and
  clears the failure; `WebhookCursorFailed` keeps the cursor, counts the attempt
  and sets the next, and a next attempt NULL gives the change up — the cursor
  moves to it and the count of the given up grows once, as on the home's. Each
  stands on a token that still names a webhook and a cursor placed on that log;
  else `ErrNotFound`.
- **The set and the clear.** `SetTokenWebhook` starts the delivery over on every
  log in the same transaction — the cursors stand unplaced, and the count of the
  given up stays, as the token's column does. `ClearTokenWebhook` takes the rows
  away with the address.
- **The view** answers what it always did from the token's columns, and over
  every log what is counted: `given_up` is summed and `failing_since` is the
  earliest moment any log began to fail — the reads that answer a listing and
  one token ask the cursors' rows once more. `pending` and `last_status` name the
  home's log alone.
- **`WebhookDue`** lists a token when the home's next attempt is due or any
  cursor's is, and answers each token with its cursors (`Token.WebhookCursors`),
  read in one statement for the tokens listed.

### The record of the weeks (`0026_reads_weekly.sql`)

`concept_reads_weekly` is a record of a week: a concept's reads in that week —
the four counters of `concept_reads`: `shown_vector`, `shown_word`, `shown_w`,
`opened` —, the week named by its Monday at midnight UTC (`week`). The key is
`(concept_id, week)`; a concept's delete takes its rows with it, as the
counters' own; an index on the week alone serves every statement that names
one. The table is a base's: a move copies its rows with the base's.

- **The write.** Each read writes its own week's row. `GrowReads`, in the same
  transaction and under the same guard as the counters — the guard of a write
  of a base's rows —, adds the same deltas to the row of the concept and of
  the week the caller names, `store.WeekStart` of the service's clock: grown
  where it stands, made where it does not. A delta of nothing makes no row, and
  a move in flight grows neither statement's row; two writers of one row leave
  the sum of their deltas. No snapshot is taken and no week is half written.
- **The pass.** The worker prunes the record at the start and not more often
  than once an hour: in every database the rows of a week older than eight,
  the last closed week among them. It writes no row. The prune is idempotent,
  and one that failed is the next pass's.
- **The growth.** `ReadsGrowth` reads two weeks: the last closed and the one
  before it. A document's reads in the last closed week are its own row of
  that week, as the service's `use` weighs them — `opened * 1000 + shown_w`, in
  thousandths —; the week before's reads are its own row of that week where one
  stands, and none where it does not or it stands at nothing: the document is
   new, and no ratio is taken against nothing. A document whose reads in the
   last closed week stand at or under the week before's is in no row — the
   list is of documents read more; the statement filters so before it is cut.
   The record's first
  week in a database — `min(week)`, with whether a row stands — is answered
  beside the rows, and a week before it is not measured. The readiness is the
  coverage of the record, never a row in each of the two weeks: a week with no
  read leaves no row, so a database is ready whose record began at or before
  the week before the last closed one, and its last closed week with no read
  answers ready and no row; one whose record began in the last closed week or
  later is left out of the list. The order — the new by their reads, then the
  ratios, the greatest first, then the not measured by their reads, by the
  bundle's slug and the path among equals, in bytes — never by the id — is
  taken by the statement before it is cut to five
  hundred rows, so a document the order puts first is never removed by the
  bound; the service writes the same rule again over the pages of several
  databases, so a page cut there is cut in the same place. A Task and a concept in the trash are in no row, and the token's
  restriction is the statement's filter.
- **No audit row.** The record is use, not knowledge: a read writes no row of
  the feed and grows no counter, as the counters do not.

### The near edges

A concept's near edges are the three concepts of its bundle nearest to it by the
meaning of its chunks ([design.md](design.md) §3). No model makes them: the
stored vectors do. The one write keeps a created concept waiting for the pass,
and makes both ends of an edge wait again on a changed write (§4).

`NearPass` reads a page of the concepts that wait, by their keys after a cursor,
and runs **two statements per concept**: the first reads the key, the second
searches by it and writes. `0006_near_model.sql` gives `concepts` its
`near_model`: the identity that made its edges, empty until the pass ran for
it. The second statement, in the order of its parts:

1. **The guard.** The concept is found by its id, at the version the page read,
   and still waiting. Each of the two statements stands on it, so a key read
   before a rewrite writes nothing.
2. **Ready.** Every chunk carries a vector of the identity asked for. A concept
   with no chunk is ready; one with a chunk that is not the identity's stays
   waiting for a later pass.
3. **The key.** The mean of the vectors, by the database's own `avg`, read by
   the first statement and given to the second as its parameter, cast as the
   vector search casts its query. An index is ordered by a constant alone: a
   key joined into the statement sorts the bundle's chunks whole, whatever the
   size of the bundle. A mean that is nothing, or of vectors that cancel, is no
   key: the concept is made with no edge.
4. **The search.** The chunks of the bundle's concepts that are current and not
   Tasks, nearest to the key by the cosine distance: at most the concept's own
   chunk count plus 13, a constant, since its own chunks come first. The
   statement runs in a transaction with the three settings of the vector
   search's (§5), so the index goes on past its first candidates until the
   limit is answered, in the exact order of the distance.
5. **The three.** Each concept once, by its nearest chunk; itself left out; the
   higher cosine first and among equals the lower id. A target that is not
   current, or is a Task, is not in the search, so it gets no edge.
6. **The write**, under the guard judged a second time: the identity is set and
   the waiting ends; the edges the three do not keep go, and the three stand
   with their scores. A concept the guard refuses answers no row, and nothing of
   it is written.

The second statement answers each edge made with the version its target had in
the search. After each sixteen made concepts, and at the end of a page, their
targets are read once: a source whose target has moved, or is gone, waits again,
and the next pass makes its edges from what stands. Nothing here writes an
audit row: an edge is not knowledge.

| Statement | What it filters, orders or guards by | Index |
| --- | --- | --- |
| The page of the waiting | `near_queued` is set, `key` after a cursor | `concepts_waiting_for_near` |
| One concept's key | `id` with `version` and `near_queued`; the concept's chunks | the primary keys |
| One concept's statement | `id` with `version` and `near_queued`; the chunks of the identity in a bundle, nearest to the key | `chunks_by_vector` in the order of the distance; beside it the primary keys, `chunks_by_vector_model`, `concepts_of_bundle` |
| The read after a page | `id` | the primary key |
| `NearOf` | the concept by `id`; its edges by `src_id` and `embedding_model` | the primary key of `near_edges` |
| `CountNearWaiting` | `near_queued` is set | `concepts_waiting_for_near` |

A mean is a vector like any other and `pgvector` compares it: the second
statement is the search, the ranking and the write.

- `NearOf` is one statement: the concept, the edges the identity made and their
  targets that are still current, the nearest first and at most the limit.
  `pending` is true while the concept waits or its edges stand from another
  identity. A concept that is not there answers `store.ErrNotFound`.
- `CountNearWaiting` is a count of the waiting: a status read, and nothing is
  written.

### A bundle's concepts and links in one read

`BundleGraph` reads a whole bundle in one read-only transaction, so its answers
stand in one snapshot: every concept in path order with the count of its chunks,
the links that leave its concepts — the table's key makes each of them unique —
and how many of those links leave and reach each concept. No task is left out:
the service decides what a view draws. Asked for the near edges, the same
transaction answers those the identity made and whether each concept waits for
the pass. It is the store's one read that is not a page, on purpose: a degree is
known only once every link is.

### The blobs

A blob is a file of a bundle as it was written, found by its content. The table
`blobs` (`0019_blobs.sql`) holds a base's rows by `bundle_id`, and the primary
key is the base and the SHA-256 of the bytes; a row says its size, the media
type the client gave it with and the time it was made, and either carries the
bytes — a `bytea` stored `EXTERNAL`, out of line — or holds NULL in `content`
and names them by its `sha256`: they stand in the file store
(`0037_blobs_file_store.sql`). The store compresses nothing and changes
nothing of them: a blob is stored as written, and the column's comment says
so. A row goes when its base goes.

| Call (`internal/store/blobs.go`) | Input | Output |
| --- | --- | --- |
| `PutBlob(ctx, bundle, sha256, size, mediaType, r, audit)` | A stream and the size it will have, or a reader of a known length. | The row's `BlobMeta`. |
| `BlobMeta(ctx, bundle, sha256)` | A base and a hash. | The size, the type and the time — no byte is read. |
| `GetBlob(ctx, bundle, sha256)` | A base and a hash. | The row and the bytes as a stream. |
| `CountBlobs(ctx)` | — | How many blobs the database holds, and their bytes: `capsa stats` answers them as `blobs`. |
| `MoveBlobs(ctx, after, limit, audit)` | A cursor and a page's size. | One page of the pass: the rows moved, the rows that wait, the rows that failed. |
| `CountBlobsWaiting(ctx)` | — | How many blobs still carry their bytes in the column: `capsa stats` answers `blobs_waiting`. |

- **One write, one transaction.** The bound is asked of the size before a byte
  is read. The bytes are hashed on their way in and copied into the table
  through the driver's binary `COPY`; the audit row `blob.put` is the
  transaction's last entry, and names the hash, the size and the type — never
  a byte. The same bytes again answer the row that stands, and read nothing of
  the stream: content-addressing is the write's idempotence.
- **The place of the bytes.** The file store is the assets' own
  (`CAPSA_FILES_DIR` or `CAPSA_S3_BUCKET`, `wiring.go`): set, the bytes go
  there first — by their hash, the size and the hash checked as the file store
  checks them — and the row is written with `content` NULL; with no store set
  they go into the column, as every row's did before. A transaction that fails
  after the file was written leaves an orphan file, as a refused write can
  leave an orphan blob: nothing prunes either. The pass moves a row that still
  carries its bytes — the worker's, beside the normalised words, and
  `capsa index` (`blobs_moved`, `blobs_waiting`): a page behind a cursor, the
  bytes read, `Put` to the file store by the hash, then one statement a row. A
  row the store refuses stands as it was. Each database's pass writes one
  audit row, `blob.move` — the count moved, the count left, `complete` false
  where a row failed — when it moved a row.
- **The bound** is `CAPSA_FILE_MAX_MB` (50 by default, 1 to 1024), handed to
  every store the configuration opens — the home, the template, a base's own
  (`openDatabase`, `wiring.go`). A blob over it is refused whole, by its count:
  `store.ErrBlobTooLarge` says the size and the bound. Nothing is cut. Bytes
  that are not the ones their hash names are refused whole too
  (`store.ErrBlobHash`).
- **Never held whole.** A write streams, and `GetBlob` reads the row a piece
  at a time — 256 KB a tuple, through `COPY … TO STDOUT` — so a 50 MB blob
  takes the server's memory by a piece, never by the blob. The snapshot, a
  restore and a base's copy stream their rows as `COPY` does, and hold one row
- **The WAL.** A base of blobs in the column takes about as much again in
  the WAL while it is written: 50 MB of WAL for a file of 50 MB. Leave the
  volume room for them twice. A blob whose bytes stand in the file store
  writes no WAL but its row's.
  whole: a blob is held whole there, once.
- **Carried.** The snapshot and the restore carry the table as the others:
  the tables come from the catalog, and a restore loads what the manifest
  names. The bytes of the blobs the file store holds stand in a part after
  the tables, which the manifest names — one file by its hash, read from the
  file store at the snapshot; a file the store lacks stops the backup before
  a byte is written. A restore writes the part into the file store before
  any row is loaded, each file checked against its hash, and refuses an
  archive with a part where no store is set; an archive without a part loads
  as it always did. A base's copy carries the table by `bundle_id`, and when
  a base moves into a database of its own the home forgets its blobs with its
  concepts.
- **Apart from the search.** No statement of a search names the table: it
  stands beside the chunks. A blob no concept cites stays — there is no prune
  of blobs.

### The plugins

A plugin is a feature the process can run without, named by the id of its
entry in the registry ([docs/plugins.md](plugins.md)). The table `plugins`
(`0020_plugins.sql`) holds one row for each plugin the console has set, by its
id; a plugin never set stands in no row and is in its default, and where
`CAPSA_PLUGINS` is set the configuration is the whole truth and the table
counts for nothing. A row is the id, whether the plugin is on, when the row
was written and the audit actor of the hand that wrote it — identifiers, a
boolean and a time. `capsa backup` carries the table as it carries every
table of the public schema.

| Call (`internal/store/plugins.go`) | Input | Output |
| --- | --- | --- |
| `PluginStates(ctx)` | — | Every row, by id; an empty list when no plugin is set. |
| `SetPluginState(ctx, state, audit)` | The row and the audit row of its write. | — |

- **One write, one transaction.** The row goes first and its audit row last,
  by `auditRow`: the row's path is the plugin's id, its action is
  `plugin.enable` or `plugin.disable`, and its detail is `{"plugin": "<id>",
  "enabled": <bool>}` — never a text. A row that cannot be written takes the
  state back with it. A write that changes nothing is the service's to
  refuse: the store writes what it is given.
- **The store knows no registry.** An id no plugin has is the service's to
  refuse before the store is asked.

### The reviewed set

A case of the reviewed set is a search miss an editor kept as a regression
case of its base, asked again by `capsa eval run --cases <base>` before an
index or a ranking change. The table `eval_cases` (`0021_eval_cases.sql`)
holds one row for each: the base, the question as the logged search asked
it, the tool and the mode, the intended file and its section (empty when
the whole file is the answer), the id of the logged search the case was
kept from, who kept it and when, and the last run's result with its time
and whether the case regressed there. The question is the log's: a keep
sends the entry's id, the file and the section alone, and the service
reads the rest off that row. `from_entry` is a reference by number alone —
the log prunes its rows and the case stands. The database keeps a case as it
keeps every table, and a dump of the database carries the cases with their
questions: the dump is its owner's to keep ([hardening.md](hardening.md)).

One row is one case. The unique index `eval_cases_one` is the base, the
tool, the mode, the file, `md5(section)` and `md5(query)`
(`0022_eval_cases_keys.sql`): the question's and the section's digests are
the index's key, so a question and a heading of any length are within the
index's bound on a row — the row keeps the section as the file writes it.
A second save of the same case answers the row that stands and writes
nothing — no audit row either. A case stands under a foreign key to its
base, `ON DELETE CASCADE`: a base deleted takes its cases with it.

| Call (`internal/store/eval_cases.go`) | Input | Output |
| --- | --- | --- |
| `EvalCases(ctx, bundleIDs)` | The bases; none given, every base's. | The cases, oldest first; never a nil list. |
| `EvalCase(ctx, bundleIDs, id)` | The bases and the id. | The case; `ErrNotFound` outside them, as for an id no case has. |
| `KeepEvalCase(ctx, c, audit)` | The case and its audit row. | The case standing, and whether it was created. |
| `DropEvalCase(ctx, c, audit)` | The case as it was read, and its audit row. | — |
| `SetEvalCaseResults(ctx, bundleID, results, at)` | One run's result on each case of the base. | The ids of the cases that regressed at that run. |

- **One write, one transaction.** A keep writes the row first and its audit
  row last, by `auditRow`: its path is the case's file, its action is
  `eval.case.keep`, and its detail is the case's id, the entry's id and the
  section — `{"case": <id>, "entry": <id>, "section": "<heading or empty>"}`
  — never a question. A drop deletes the case as it was read and writes
  `eval.case.drop` the same way; a case gone meanwhile is `ErrNotFound` and
  writes no row. A row that cannot be written takes the case back with it.
- **A result is a count of use.** A run over the reviewed set writes each
  case's result on its row in one transaction — `solved`, `not_solved` or
  `target_missing` — without an audit row and in no change feed: it says
  how the last run found the base, not what a hand changed. A case of
  another base, or one standing in no row, is left out.

### The doctor

`capsa doctor` and `capsa config check` examine a PostgreSQL database through
`DoctorDatabase` (`doctor_database.go`) when `CAPSA_DATABASE_URL` names the
door: the extensions and the preload line, the ledger, the role's rights in its
schema, the storage's fsync, and the way the door is reached.
