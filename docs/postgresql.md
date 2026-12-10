# PostgreSQL: what capsa's store stands on

The store moves to PostgreSQL, one family of `internal/store` at a time, and
every family has a section here. Nothing a user can install or run asks for a
PostgreSQL server yet: no setting, no command and no route reaches it.
[helixdb.md](helixdb.md) is the contract of the store on the graph, the one in
place until the move ends.

Every version and digest on this page was looked up on its day (AGENTS.md §0)
and is looked up again before it moves.

## 1. The image

`Dockerfile.db` builds `ghcr.io/svetlovtech/capsa-db`: the official image of
PostgreSQL 17 with pgvector and pg_textsearch, both packages of PostgreSQL's
own repository (PGDG), which the base already carries. Nothing of capsa is in
it and it holds no key.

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
  is not in the image. It goes on the server's command line,
  `postgres -c shared_preload_libraries=pg_textsearch`; an administrator of an
  existing instance writes it once in `postgresql.conf`.
- Neither extension is a trusted one: `CREATE EXTENSION` is a superuser's.
- The NOTICE of the three (their copyright lines and the PostgreSQL Licence)
  is copied into the image at `/usr/share/doc/capsa-db/NOTICE` from
  [licenses/CAPSA-DB-NOTICE.txt](licenses/CAPSA-DB-NOTICE.txt).

To build it from the tree and run it:

```bash
docker build -f Dockerfile.db -t capsa-db:local .
docker run --rm -e POSTGRES_HOST_AUTH_METHOD=trust capsa-db:local postgres -c shared_preload_libraries=pg_textsearch
```

`.github/workflows/db-image.yml` builds the image and pushes it to GHCR with
two tags, `sha-<commit>` and `17`, when `Dockerfile.db`, its ignore file or
the NOTICE changes on `main`, and by hand. On a pull request it builds and
pushes nothing. The image is for linux/amd64 and runs on another processor
architecture through emulation.

## 2. The tests' server

`internal/testdb` starts a PostgreSQL beside the HelixDB it starts, and
`testdb.NewPG(tb)` gives a test an empty database of its own, dropped when the
test ends. One server serves a whole test binary: started at the first `NewPG`
and stopped by `testdb.Main`, so a package keeps one `TestMain`. Never
`t.Parallel()` with it.

| Variable | The server it gives | What it needs |
| --- | --- | --- |
| `DATABASE_URL` | One adopted, in the URL form `postgres://host:port/database`. Every test makes a database on it and drops it, under `internal/testlock`. | A superuser's role; pgvector and pg_textsearch installed; pg_textsearch in `shared_preload_libraries`. |
| `PG_BIN` | A server of one's own as a child process: `initdb`, then `postgres`. | `initdb` beside the binary, and the two extensions installed where the server finds them. |
| `PG_IMAGE` | One container per test binary, of the image it names; unset, `ghcr.io/svetlovtech/capsa-db:17`. | Docker. |

The variables are read in that order: the first that is set decides. A server
the package starts asks no password, listens on loopback and carries the
preload line on its command line, so a test creates both extensions in its
database. Without one of the three the test is skipped, and a skip is not a
pass: the `test` job of CI builds the image from the tree and names it in
`PG_IMAGE`.

## 3. The ledger

`internal/store/postgres` holds the schema's ledger, with no dependency for
it. The migrations are in the binary: `Schema()` gives the `fs.FS` the ledger
reads them through, and `New` applies it before it answers a store.

| Call | Input | Output |
| --- | --- | --- |
| `Load(fsys fs.FS) ([]Migration, error)` | Files named `NNNN_name.sql`, numbered from `0001`: four digits, then small letters and digits joined by single underscores. | The migrations in the order of their numbers, each with the SHA-256 of its bytes. |
| `Apply(ctx, db *sql.DB, fsys fs.FS) error` | A database and the migrations. | The table `schema_migrations` (`version`, `name`, `checksum`, `applied_at`) holding a row for each. |

`Load` refuses a file of another shape, two files of one number and an empty
directory, naming the file and never its text.

`Apply` takes one advisory lock, so the processes that apply a schema wait for
one another. Every migration not applied yet runs in a transaction of its own
and writes its row in the same transaction: a migration that fails leaves
neither its table nor its row, and nothing after it is applied. Applying again
changes nothing.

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

| Table | What a statement filters, orders or guards by | Indexes |
| --- | --- | --- |
| `bundles` | `id`, `slug` | `bundles_by_slug` (unique) |
| `concepts` | `id`, `bundle_id`, `key`, `type`, `status`, `version`, `rank`, `near_queued`, the lease columns | `concepts_by_key` (unique), `concepts_of_bundle`, `concepts_of_type`, `concepts_in_status`, `tasks_in_rank_order`, `concepts_waiting_for_near` |
| `chunks` | `concept_id` with `ord`, `embedding`, `embedding_model`, `pending`, `queued` | the primary key, `chunks_waiting_for_vectors`, `chunks_pending`, `chunks_by_vector_model` |
| `versions` | `concept_id` with `version`, `imported` | the primary key, `versions_imported` |
| `tags`, `concept_tags` | `name`; `tag_id`, `concept_id`, `position` | `tags_by_name` (unique), `concept_tags_of_tag` |
| `links` | `src_id`, `kind`, `dst_id` | the primary key, `links_to_concept` |
| `audit_log` | `seq`, `at`, `action`, `bundle_id`, `path`, `changed` | the primary key, `audit_of_bundle`, `audit_by_action`, `audit_that_changed`, `audit_of_path` |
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

### The one write

`UpsertConceptIn` is one transaction. It reads the stored concept by its key and
judges the guards: the expected version, `MustNotExist`, the lease rule. Then:

1. The concept's row, by one statement that carries the guards: an `INSERT`
   under the unique key, or an `UPDATE` that names the version the write read
   and the lease rule.
2. What hangs under it: the chunks (a chunk whose text did not change keeps its
   vector), the links, the tags, the version.
3. The audit row, last.

A refused write writes no row, and a row that cannot be written takes the write
back with it. A write of unchanged content writes no version and changes no row;
its audit row alone is written, when there is one. A write whose statement found
the concept moved on since its read is read again and sent again, four times at
most, and answers the conflict then. `WriteOptions.Handoff` is refused before
anything is written until the tasks' family is built.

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

### Errors and stubs

Every error the store answers is the package's own. A statement the server
refused is a `*postgres.Error` by its SQLSTATE, or a `store.UniqueViolationError`
naming the index: the server's message is dropped at the store, since it can
quote a literal of the statement. The driver's error is not kept either: nothing
unwraps to it, so neither the message nor the detail of a unique violation is
reachable through a chain. A call that was cut off answers the context's error
itself.

A method of `store.Store` that its family has not ported yet is a stub in
`stub_<family>.go` and answers `ErrNotBuilt`. The core has none left. A pull
request that adds a method to `store.Store` adds its port or its stub with it.

### Vectors

`chunks.embedding` is a `vector` with no width: the column takes any, and a
vector of another width than the store's is refused before anything is sent. A
chunk records the model that made its vector. `SetChunkEmbeddings` is the
indexer's write: it stores a vector on a chunk pending for the model alone, under
the concept's version, and writes no audit row. A chunk with no vector, or one
another or no recorded model made, is pending.

The page of the pending chunks adopts the model before it is read. An adoption
is one transaction: every chunk whose vector another model made is flagged
pending with its place in the page, the vector kept; every concept waits for the
near pass again; the row `embedding-model` of `meta` names the model, and
`embedding-model-replaced` the one it replaced. Two adoptions at once read the
marker in order, under a lock of the transaction: of another model, the second
names the one the first adopted as the model it replaced; of the same model, the
second writes nothing. The place is the concept's key and the ordinal in six
digits, more when the ordinal has more: past six digits the page is not in the
ordinal's order, but each chunk keeps a place of its own.

### Pages

A page is one indexed query with a keyset cursor: a path, a version's number, or
a concept's id and an ordinal. No page of the core hands out an opaque cursor.
A listing under a path prefix reads a range that ends where the prefix does: the
first text above every key of the prefix.

## 5. The search

## 6. The links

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

A limit of zero or less answers no rows on every read.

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
bundle restriction, the tool groups and `called`. No `bundle_ids` is every
bundle and no `tool_groups` the installation's groups. `created_at` is kept
to the microsecond, so two tokens made one after the other are listed in
that order; every other instant of the schema is kept to the millisecond.

The two unique indexes are named `token.name` and `token.hash`, as the
graph named them: a refused create answers the index by its name.

| Method | The statement | The index it reads |
| --- | --- | --- |
| `CreateTokenWithGroups` | one transaction: `INSERT … RETURNING`, then the audit row | `token.name`, `token.hash` |
| `GetTokenByHash`, `GetToken`, `GetTokenByName` | `WHERE hash = $1`, `WHERE id = $1`, `WHERE name = $1` | `token.hash`, `tokens_pkey`, `token.name` |
| `ListTokens` | `ORDER BY created_at DESC, id DESC LIMIT $1` | `tokens_newest_first` |
| `RevokeToken` | one transaction: `SELECT … FOR UPDATE`, one guarded `UPDATE`, then the audit row | `tokens_pkey` |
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

| Method | The statement | The index it reads |
| --- | --- | --- |
| `Audit`, `WriteAudit` | one transaction: the audit row | `audit_log_pkey` |
| `AuditAfter` | `WHERE seq > $1 ORDER BY seq LIMIT $2` | `audit_log_pkey` |
| `Changes`, `ChangesOf` | one statement: the page `WHERE seq > $1 … ORDER BY seq LIMIT $n`, and the head beside it | the page `audit_that_changed`, a concept's rows `audit_of_path`; the head `audit_log_pkey`, backwards |
| `RecentChanges` | the same page, `ORDER BY seq DESC` | `audit_that_changed`, backwards; `audit_of_bundle` under a restriction, then a sort |

A page of the feed and the head are one statement, so they are one snapshot:
a row that commits under a reader is in the page or under the head it is
answered, never between the two. The statement answers one row even when the
page is empty: the head alone. A limit of zero or less is no rows, and the
head still.

The page's filters are the statement's own: the feed's kinds, `changed`, the
token's bundles and — `ChangesOf` alone — the path. A row of another bundle,
or of none, is never read for a restricted token. A row answers identifiers
and a version alone: of the detail, two keys are read where the row stands,
the slug of a bundle that is gone and the version, and the rest never leaves
the database.

`ChangesOf` with no path answers an empty page and the head: no row of a
concept stands without a path, and a row of a bundle as a whole is not one
of them.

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

The bundle restriction is a filter of each statement. On the query log the
bound is met by the rows answered: a row of another bundle is not read, and
`cut` is true only when the rows kept reached the number asked for.
`QueryTicks` never names the query's text: of a row's `data` it reads the
latency, the count of the results and the bundle.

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

## 8. The users

## 9. The tasks

## 10. The rest
