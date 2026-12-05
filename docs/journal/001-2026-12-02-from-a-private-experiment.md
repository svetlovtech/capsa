# 001. From a private experiment to capsa 0.1.0 (2026-12-02)

## Context

capsa began as the memory service of a private monorepo. The issue that
opened it asked for three things in one: OKF bundles in PostgreSQL with
pgvector, semantic search over MCP, and encryption at rest. The service
worked, and it turned out to be a product of its own — a memory an agent can
search by meaning, whose database dump is not a knowledge leak — so it moved
into a repository of its own and was published as 0.1.0. The move was the
moment to decide what a public project of this kind should look like.

## Decision

**A standalone repository.** capsa depends on nothing from the monorepo: the
schema is embedded, the migrations run at start, the only thing it talks to
is a PostgreSQL with pgvector. Rejected: a service inside the monorepo with
an exported module — a module that imports the monorepo cannot be installed
by anyone else, and "nothing is hosted but the database" is the first promise.

**Private packages, and one public.** Everything lives under `internal/`,
free to change because nobody outside can import it. The exception is `okf/`,
the OKF v0.3 consumer, a normal importable package that may import nothing
from `internal/`. Rejected: making everything public — an exported name is a
commitment, and a two-week-old API does not know what it commits to; and
making everything internal — the consumer is useful to any project that
reads the format.

**The `CAPSA_` prefix on every setting**, in the environment or in a `.env`
that wins over it, listed once in `.env.example` and guarded by a test that
fails when a key is listed but not read, or read but not listed. Rejected:
a configuration file of our own — for a dozen settings an environment
variable is what every container, unit and agent harness already sets.

**A Cobra CLI with three exit codes**: `0` success, `1` failure, `2` usage
error. Commands return errors and `main` maps them to codes, so a deferred
cleanup runs and a script can tell a wrong flag from a database that is
down. Output is indented JSON on stdout, diagnostics on stderr. Rejected:
prose output — agents and scripts read it, and `jq` is cheaper than a parser
for sentences.

**One bearer gate for both transports.** `internal/bearer.Wrap(svc, scope,
next)` authenticates every request to `/mcp` and `/api/admin`; the handlers
behind it check nothing. Rejected: authenticating in each handler chain —
two gates is one gate forgotten.

**Apache-2.0** — the reasoning is its own entry: [007](007-2026-12-02-license-apache-2.0.md).

## Consequence

What these commit us to: the `okf/` API changes only with a version bump; a
setting arrives with its line in `.env.example` or the test fails; an MCP
tool or an admin route goes through the bearer gate or it is not merged; a
command keeps the exit codes or `main` is the only place to look. The
dependency direction — `cmd/capsa` → `internal/{api,mcp,adminui}` →
`internal/service` → `internal/store`, with `okf/` beside — is in AGENTS.md.

The first day in the public produced five cases worth keeping. Each was
caught by a test or a review before a user met it; each is pinned by a test.

## Case

**A bundle-restricted token searched every bundle.** A token allowed one
bundle searched without naming one, and the vector search returned chunks of
the other bundles: the restriction was applied only in the branch that
resolved a bundle *name*. Fix: one filter, `store.Filter`, whose `BundleIDs`
carries the token's restriction and whose `filterSQL` is the WHERE clause of
both searches; the service always sets it, named bundle or not. Evidence:
`TestTokenBundleRestrictionHoldsInEverySearchMode` runs both modes three ways.

**A foreign bundle answered differently from an unknown one** — 403 against
404, which told an agent that the bundle exists. Fix: `visible` answers a
foreign bundle with `ErrNoBundle`, as an unknown one; writes keep
`ErrForbidden` (`allowed`). Evidence: the same test; `TestAdminTokenBundleRestriction`.

**A path out of the bundle, through a link**: an import followed a symlink
under the root, an export wrote through one left in the destination. Fix:
every read and write goes through an `os.Root` on the directory, which
refuses what leaves it; the scan skips symlinks and lists them in
`Bundle.Skipped`. Evidence: `TestScanBundleSkipsSymlinks`,
`TestExportRefusesASymlinkOutOfTheDirectory` ("path escapes", nothing written).

**A NaN vector failed a whole batch.** One unusable vector made pgvector
refuse the `UPDATE` of the batch: every chunk of it stayed without an
embedding, and every later search looked empty, with no clear cause. Fix:
`validVector` — stored width, finite components, not all zero — over the
batch before anything is written, and over the query before the scan.
Evidence: `TestSetChunkEmbeddingsRefusesUnusableVectors`,
`TestSearchVectorRefusesUnusableQueries`.

**`capsa encrypt` without `--yes` exited 0.** The documentation said the
command counts and exits non-zero; the code printed the count and returned
success, so a script that forgot the flag believed the rows sealed. Fix:
without `--yes` the command returns an error after the count — exit 1, for
`encrypt` and `decrypt` alike; `--dry-run` stays 0. Evidence: the smoke test
(`scripts/smoke.sh`, step 8) caught it and pins it; `TestEncryptDecryptCommands`
pins every exit; commits `f456439`, `a3cfb18`.

## Evidence

- Commits `a550521` (the public import), `f456439` and `a3cfb18` (the `--yes`
  exit), `d846ad7` (AGENTS.md as the working manual).
- The filter: `internal/store/search.go`; `visible` and `allowed`:
  `internal/service/service.go`; `os.Root`: `okf/bundle.go`,
  `internal/service/service.go`, `internal/service/export.go`; the vector
  gate: `internal/store/store.go`; the exit codes: `cmd/capsa/main.go`.
- Tests: `internal/service/service_test.go`, `okf/bundle_test.go`,
  `internal/store/store_test.go`, `cmd/capsa/*_test.go`, `scripts/smoke.sh`.
