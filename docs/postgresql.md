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

## 4. The installation's own records

The audit log and the change feed over it, the query log, the usage and the
tokens: each is a table of its own, and none holds OKF content. A family
adds its part here as it moves.

### The query log

A logged search is one row of `query_log`: no counter, no audit row, a
transaction of its own, so a search never waits for the change feed's number.
`id` is the row's own number: unique where the time ties at a millisecond,
and the key of every listing. `tool`, `mode` and `at` are columns; the rest is
`data`, one jsonb. The query is content: it is stored as written, and no
statement reads it but one that answers the row.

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
A log never folded keeps every row, and the statistics lose nothing of what
is deleted.

### The tokens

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

## The users and the sessions

The console's login: twelve methods on `users` and `sessions`, two tables of
the first migration. The family needed no migration of its own: the tables, a
session's foreign key to its user and the three indexes serve every statement.

| Index | What it serves |
| --- | --- |
| `users_by_login` (unique, `login`) | The read by a login, and the decision between creators of one login. |
| `sessions_by_hash` (unique, `hash`) | The read of a session: one statement. |
| `sessions_that_ran_out` (`expires_at`) | The janitor's page: `expires_at <= now()`, the earliest first, stopped by the limit. |

The store hashes nothing and compares nothing: PBKDF2 and the comparison are
the service's. `User.PasswordHash` and `Session.Hash` are never JSON, and no
error and no audit row carries either. An audit row names the user by its id.

| Statement | Clock | Answer |
| --- | --- | --- |
| `CreateSession`: one `INSERT`, `created_at` and `expires_at` from one reading of `now()` | The database's | `ExpiresAt - CreatedAt` is the ttl; an unknown user is `ErrNotFound`. |
| `GetSession`: one `SELECT`, `expires_at > now()`, beside its user's `disabled_at` | The database's | Ran out or unknown: `ErrNotFound`; the user disabled: `ErrUserDisabled`. |
| `ExpireSessions`: one `DELETE` of the page, each row found by its address | The database's | How many went; a live session is never taken; no audit row. |

- `CreateUser` reads the login first. A creator that raced another is refused
  by `users_by_login`, with the same `ErrLoginTaken`.
- `SetUserDisabled` writes nothing for the state the user is in already: no
  row, and `disabled_at` keeps its first time.
- `DeleteSession` judges nothing. `DeleteUserSessions` writes one row, when
  something went.
- `ListUsers` has no bound: every user, in login order.
