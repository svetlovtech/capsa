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

## 5. The searches

The two searches and the grep read the chunks of the concepts a filter keeps.
Each is one statement, and no model is in the path of either search.

### The indexes

| Index | Over | Built |
| --- | --- | --- |
| `chunks_by_words` | `chunks.text`, BM25 under `text_config = 'simple'` | By the migration `0002`, with the schema. |
| `chunks_by_vector` | `embedding::vector(n)` by cosine distance (HNSW), where a vector stands and is `n` wide | When a store opens, at the width of the model in use. A second start changes nothing; a start at another width replaces it; a store with no width builds none. |
| `chunks_by_norm_words` | `chunks.text_norm`, BM25 under `simple` | When the word search's normalisation is turned on for a store, and by nothing else. |

The vector column has no width, so its index is over the expression that casts
to the provider's width, under a predicate that keeps out every vector of
another width. The search names the same expression and the same predicate, as
pgvector's README asks. A vector of another width is never ranked: it stays
pending until it is made again.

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
excludes: the token's bundle restriction, the type, the statuses (draft and
stable unless the rest is asked for), the path prefix, the created range and
the tags. Both bounds of a created range are inclusive; a lower bound with a
fraction of a millisecond goes up to the next one. A filter that names a
bundle outside the token's restriction answers no hits and sends no statement.

### The vector search

A chunk is ranked only when the configured model made its vector. At the
first width (1024) a vector of no recorded model is ranked too: it was made
before the model was kept. The statement joins the chunk to its concept and
its bundle, keeps the concepts the filter keeps, and orders by the distance of
the same expression the index is over:

```sql
ORDER BY k.embedding::vector(n) <=> $1::vector LIMIT $2
```

Its transaction sets three settings, for its statements alone:
`hnsw.ef_search = 100` (how wide the index's list of candidates is),
`hnsw.iterative_scan = strict_order` (the scan goes on past the first
candidates until the filter is satisfied, in the exact order of the distance)
and `hnsw.max_scan_tuples = 20000` (where that scan ends, so a filter that
keeps nothing does not walk the whole index). The score is `1 −` the cosine
distance. The order among equal scores is set in Go: the nearest first, among
equals the older concept, then the chunk's place.

The plan is the planner's. On a small installation it may choose an exact scan
with a sort over the index; nothing is forced either way.

### The word search

The statement is the one the move was measured with. The query's text is a
parameter, and the index is named: a statement with a parameter is a prepared
one, and pg_textsearch asks for the name there.

```sql
ORDER BY k.text <@> to_bm25query($1, 'chunks_by_words') LIMIT $2
```

`<@>` answers the negative BM25 score, so the best rows come first. The
operator is a score and not a condition: the ordered scan of the index answers
the matches alone. A plan that scores every row — the planner may prefer it on
a small table — answers the rest at a score of zero, and the store drops them.
The statistics are the whole index's: another bundle carrying the same words
weighs a bundle's hits down, as on the graph. The order among equal scores is
set in Go: the path, the concept, the chunk's place.

### The tokeniser

`simple` is PostgreSQL's own parser under the dictionary that lower-cases
alone: no stem, no prefix. The terms of a query are ORed, and the heading is
not indexed. The table comes from a probe of 2026-12-10 on pg_textsearch 1.6.1
and PostgreSQL 17.12, on invented words. On the graph a term is a run of
letters or digits and everything else separates terms; that column follows
the rule.

| Text | On the graph | Under `simple` |
| --- | --- | --- |
| `backend_runet_ip` | `backend`, `runet`, `ip` | the same |
| `camelCase` | `camelcase` | `camelcase` |
| `кое-как` | `кое`, `как` | `кое-как`, `кое`, `как` |
| `foo/bar` | `foo`, `bar` | `foo/bar` |
| `user@example.com` | `user`, `example`, `com` | `user@example.com` |
| `db.local:5432` | `db`, `local`, `5432` | `db.local:5432` |
| `v1.2.3`, `10.0.0.1` | the numbers | the whole |
| `https://example.com/page` | `https`, `example`, `com`, `page` | `example.com`, `/page` |

A query is cut the same way as a chunk: `foo/bar` asked of the word search is
one term. It finds a chunk with `foo/bar`, and neither a chunk with `foo bar`
nor one with `foo` alone.

### The normalised words

`chunks.text_norm` holds a chunk's heading and text, word by word, as the Go
stemmer makes them when `CAPSA_FTS_NORM` is on. With the setting on, a write
carries the column and the word search reads it, the query made by the same
stemmer; with it off, a write leaves the column empty and the search reads a
chunk's text. `FillTextNorm` makes the column for the chunks that have none,
written before the setting was turned on: a page of concepts in key order
behind a cursor, 200 chunks a statement, no audit row. A chunk a later write
takes over keeps the column as it had it, empty or not.

### The grep

The grep builds no index, and `EnsureSubstring` answers nil. A trigram index
would be a third extension for an administrator to install. The grep is one
statement, `strpos(lower(k.text), lower($1)) > 0`, on the same filter as the
two searches, in the order of the concepts' keys and the chunks' places. It
ranks nothing and every hit's score is zero. Its cost is a scan of the chunks
of the concepts the filter keeps, and no search of the product calls it:
`capsa eval` does.

### The plans

The plan is the planner's on every statement, and nothing is forced. On the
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

## 8. The users

## 9. The tasks

## 10. The rest