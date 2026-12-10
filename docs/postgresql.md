# PostgreSQL: what capsa's store stands on

The store moves to PostgreSQL, one family of `internal/store` at a time, and
every family has a section here. Today the page holds what every family
stands on. Nothing a user can install or run asks for a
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
it. No migration is in the binary yet: the first comes with the first family,
embedded, and the root of the `fs.FS` it is read through is their directory.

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

## 4. The searches

The three searches and the grep read one table, `chunks`. This section holds
what stands of them on PostgreSQL.

### The word search's index

| Index | Over | Built |
| --- | --- | --- |
| `chunks_by_words` | `chunks.text`, BM25 under `text_config = 'simple'` | By the migration `0002`, with the schema. |

pg_textsearch is the administrator's or the image's (§1). A database without
it is brought no further than the tables, and the start answers `the
migration 0002_pg_textsearch_words_index failed (SQLSTATE 0A000)`: the ledger
keeps the server's code alone, so the migration's name says which extension
is missing. Nothing of the migration is left, and the same start stands once
`CREATE EXTENSION pg_textsearch` ran.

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
stemmer makes them when `CAPSA_FTS_NORM` is on. `FillTextNorm` makes it for
the chunks that have none: a page of concepts in key order behind a cursor,
200 chunks a statement, no audit row.

### The grep

The grep builds no index, and `EnsureSubstring` answers nil. A trigram index
would be a third extension for an administrator to install.
