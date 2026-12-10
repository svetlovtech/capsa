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

## 4. The tasks and their leases

A task is a concept of `type: Task`. Its lease is seven columns of `concepts`
in `0001_store_tables.sql`: `lease_token`, `lease_holder`, `lease_claimed_at`,
`lease_until`, and the holder's `lease_session`, `lease_harness` and
`lease_machine`. The four are empty while nobody holds the task; the holder's
three are empty when the claim's source named none. A rule about a lease is
judged on the database's clock (`now()`), never on the caller's. No statement
of this family writes a version: a claim is not a transition.

| Statement | Its rule, in the statement | Read by |
| --- | --- | --- |
| The claim by the id (`ClaimTaskRowBy`) | `UPDATE concepts SET lease_token = $2, lease_holder = $3, lease_claimed_at = now(), lease_until = now() + $4 * interval '1 millisecond', … WHERE id = $1 AND type = 'Task' AND status IN ('open', 'stable', 'in_progress') AND (lease_token IS NULL OR lease_until <= now()) RETURNING …` | The primary key: one row. |
| The queue (`ClaimNextReadyTaskIn`) | A CTE takes the bundle's open tasks under the path prefix whose lease is free and whose every `depends_on` target is `done`, in the order of the board (`rank`, then `path`): `LIMIT 1 FOR UPDATE SKIP LOCKED`. The `UPDATE` claims that row under the claim's rule again. | `tasks_in_board_order (bundle_id, rank, path) WHERE type = 'Task'`. |
| The janitor (`ExpireTaskLeases`) | One transaction. Three lists, lowest id first and at most `limit` each: `in_progress` with a lease that ran out, `in_progress` with none, another status with a lease that ran out. One statement clears a row of the first or the third where it still holds the token that was read, the lease has run out and the status is the one read. A task of the second list is returned and not written. | The first and the third: `tasks_by_lease_end (lease_until) WHERE lease_token IS NOT NULL`. The second: `tasks_without_lease (id) INCLUDE (bundle_id, path, lease_holder, lease_token) WHERE type = 'Task' AND status = 'in_progress' AND lease_token IS NULL`. |
| Renew and release | `RenewTaskLease` moves `lease_until` alone, where the token is the holder's and the lease is live. `ReleaseTaskLease` empties the seven columns where the token is the holder's, a lease that ran out included. | The primary key. |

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
note.

The board's order is the task's `rank`. A task written with no rank takes its
creation time in milliseconds; `FillTaskRanks` gives it to the tasks written
before the rank existed and never overwrites one that stands. `SetTaskRank`
is the rank alone under the lease rule of a put, with the audit row
`task.reorder` written last. `RenumberTaskRanks` is one transaction of
guarded statements, one a task, each checked against the rank that was read.

| Error | When |
| --- | --- |
| `ErrBadClaimant` | An identifier of the claim is outside its grammar. Refused before anything is sent. |
| `ErrLeaseHeld` (`*LeaseHeldError`: the holder and the end) | A reorder or a note under a lease of another token, ran out or not. |
| `ErrNotFound` | A reorder or a note where no task of the bundle stands at the path; a handoff on a task that is not there. |
| `ErrInvalidTaskNote` | A note's text is empty after trimming or longer than `MaxTaskNoteText` characters; a handoff on a creation, on a concept of another type, or on a write without its audit row or its token's id. |
