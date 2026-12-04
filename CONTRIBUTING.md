# Contributing to capsa

Thanks for your interest. This guide gets you from a clone to a passing PR in under ten minutes. For how the pieces fit, read [docs/design.md](docs/design.md); for why they are that way, the [journal](docs/journal/); for the agent-facing rules of the repo, [AGENTS.md](AGENTS.md) says the same things for a coding agent.

## Prerequisites

- **Go 1.27** (the module pins `go 1.27.0`, toolchain `go1.27.4`; a newer toolchain downloads itself).
- **PostgreSQL 15 or newer with pgvector 0.7.0 or newer and pg_search 0.27 or newer (ParadeDB).** pgvector stores the `halfvec(1024)` the schema keeps (it arrived in 0.7.0); pg_search is what search by words runs on. The easiest way is Docker — ParadeDB's image carries both and preloads pg_search:

  ```bash
  docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=postgres paradedb/paradedb:0.27.1-pg17
  ```

  On a cluster you already run, ParadeDB's packages for PostgreSQL 15+ are on its GitHub Releases (Debian 12/13, Ubuntu 24.04/26.04, RHEL 9/10, macOS 15/26), and pg_search must be in `shared_preload_libraries` before the server restarts — the same list the README's install rows and the setup skill carry (docs.paradedb.com, read 2026-12-04).

- **golangci-lint v2** — the lint gate. The configuration is `.golangci.yml` at the repo root.

## Setup

```bash
git clone https://github.com/svetlovtech/capsa.git
cd capsa
go build ./...
go vet ./...
```

## Running the tests

The tests that touch the database need the instance above. Without `DB_PORT` they skip; with `DB_PORT` set and PostgreSQL not answering, they fail.

```bash
DB_PORT=5432 DB_USER=postgres DB_PASSWORD=postgres go test -race -shuffle=on -count=1 ./...
make cover DB_PORT=5432 DB_PASSWORD=postgres   # the same, with a profile: the coverage per package and the total
```

CI runs the suite with `-race -shuffle=on`, gates the total coverage at 70 % and uploads the profile to Codecov; `make coverage-gate` is that gate in one command. The tree covers 90.9 % of the statements (measured 2026-12-03); the gate is a floor, not a target.

The word search needs the server to stay on custom plans for its statements; capsa sets that on every connection it opens (`internal/database`, `searchPlanMode`), and the tests' pools come from the same door — a pool made by hand around it may plan generically, and under a generic plan pg_search 0.27.1 fails (`pdb.score` is evaluated by no ParadeDB scan). `DB_HOST` (default `127.0.0.1`), `DB_NAME` (default `postgres`) and `DB_SSLMODE` (default `disable`) can be overridden the same way. Every database test gets a fresh scratch database (`capsa_<timestamp>`), migrates it the way the binary does, and drops it at the end — you need a role that may `CREATE DATABASE` and create both extensions — `CREATE EXTENSION vector` and `CREATE EXTENSION pg_search CASCADE` — which `postgres` is on the ParadeDB image. The scratch databases come from `internal/testdb`: `testdb.New(t)` (migrated, with a pool) or `testdb.Create(t)` (empty, a DSN — for a test that applies the migrations itself).

Lint and format:

```bash
golangci-lint fmt --diff ./...   # gofmt + goimports; exits 1 on a file it would rewrite
golangci-lint run ./...          # the CI gate: 44 linters and 21 revive rules (.golangci.yml)
scripts/thirdparty.sh            # the licences of what the binary bundles; non-zero on a problem
```

`new-from-rev: origin/main` needs a full clone with `origin/main` fetched: a shallow clone reports nothing, which looks like a pass.

### Worktrees: several changes at once

One change, one branch — and when changes are developed in parallel (by people or by coding agents), one **worktree** each, so that nobody's half-finished edit sits in somebody else's working directory:

```bash
git worktree add ../capsa-memory-edit -b feat/memory-edit main
```

The rule that keeps parallel branches mergeable is ownership: the plan (or the brief, for an agent) names, for every branch, the files it owns and the files it must not touch. A file every branch needs — `CHANGELOG.md`, `cmd/capsa/root.go`, `internal/service/service.go`, `config.go` — gets one owner, or edits confined to the lines the others will not touch. Commit in small Conventional Commits: a merge can then drop the one commit that does not belong.

Whoever merges does it with `git merge`, one branch at a time, resolves the conflicts in the shared files (the `[Unreleased]` list of the CHANGELOG first of all), and then — [journal 013](docs/journal/013-2026-12-03-what-five-clean-branches-did-to-each-other.md):

- **Builds and vets before anything else.** Git reports a conflict when two branches change the same lines; it reports nothing when two branches add a function of the same name to two files of one package, and that is a compile error.
- **Runs every gate after each merge** — build, vet, fmt, lint, the suite with the database, smoke — and calls a merge done only when they are green on the merged tree, not when its last conflict is resolved.
- **Removes a worktree only when its agent's run has ended**: its final report is in, or the session list says it is idle. A clean tree proves nothing about a running agent.

## The journal

[docs/journal/](docs/journal/) is the record of the decisions behind capsa and the cases that taught something — what was done, how, and what was the case. Write an entry when a decision is worth re-reading later: a direction taken or rejected, a rule added after an incident, a bug whose root cause the fix does not show. A refactor that changes nothing observable is a commit, not an entry. The format, the numbering (next free number, never renumbered) and the index are in [docs/journal/README.md](docs/journal/README.md).

## Conventions

- **Formatting** is `gofmt` and `goimports`, through `golangci-lint fmt`. Don't hand-format.
- **Lint** is `golangci-lint run ./...` with `.golangci.yml`: 44 linters, among them `errcheck`, `govet`, `staticcheck`, `errorlint`, `wrapcheck`, `gosec`, `gocritic`, `revive` (21 rules) and `modernize`, each clean on the whole tree. A `//nolint` must name the linter and carry a reason (`//nolint:gosec // G304: ...`); `nolintlint` enforces it.
- **Tests** run with `-race`. Use [testify](https://github.com/stretchr/testify) (`require` to set up, `assert` to check) and table-driven tests (`map[string]struct{name, ...}` with `t.Run`). Tests that need the database call `testdb.New(t)`; tests that need an embedding provider use the deterministic fake in `internal/embed/fake.go`, never the network. A test that depends on timing, the network or random data is a bug: rewrite it against an in-memory or deterministic double.
- **Errors** are wrapped at package boundaries (`fmt.Errorf("op: %w", err)`) and sentinel errors stay reachable through `errors.Is`. Prefer `errors.AsType` over `errors.As` where the type is known.
- **Doc comments** start with the name and say why, when and what can go wrong — not what the signature already shows.
- **CLI flags** are Cobra long flags with a one-letter shorthand where one makes sense (`StringVarP`/`BoolVarP`: `--name`/`-n`, `--yes`/`-y`). Commands are thin: parse flags, call `internal/service`, print JSON with `printJSON`; return errors rather than calling `os.Exit`, so exit codes (0 / 1 / 2 for a usage error) come from one place.
- **SQL** is explicit and parameterized; output columns carry the `AS name` alias `pgx.RowToStructByName` needs.

### Rules that are specific to this repo

These are the rules the tests enforce. Breaking one of them is a bug even when the tests pass.

1. **Never log content, query text or secrets.** Log lines carry identifiers (bundle slug, concept path, token name, key id) and counts.
2. **All content reads and writes go through `internal/store`.** It is the only package that reads a content column as text and the only one that opens a value capsa 0.1.0 sealed; the service layer only ever sees plaintext. A query elsewhere that reads a sealed legacy column returns ciphertext and will not fail loudly.
3. **Every search mode applies the token's bundle restriction.** `store.Filter.BundleIDs` is the one filter both the vector and the full-text search share; `TestTokenBundleRestrictionHoldsInEverySearchMode` fails when a mode forgets it.
4. **Destructive mass operations default to `--dry-run` or require `--yes`.** `capsa decrypt` is the model: without `--yes` it only counts and exits non-zero.
5. **A new content column is known to the count and to `capsa decrypt`, and covered by `TestDecryptForgetsNoColumn`.** Add its column to `contentColumns` in `internal/store/crypt_check.go` and its values to the walk of `rewriteContent` (`crypt_rewrite.go`) and to the test's fixture (`sealAs010`); the test reads the columns from the database's catalogue and fails by name on the list that forgot one.
6. **A new dependency passes `scripts/thirdparty.sh`.** The script reads the licence at the module's root and fails on one it does not know or on a `NOTICE` file not carried under `docs/licenses/notices/`; a licence it has never seen gets a signature in the script, and the module's notice travels in the release's `THIRD-PARTY.md`.
7. **Writing a Skill needs the `skills` scope.** `write` does not imply it and neither does `admin`; the rule lives in `service.PutConcept`, so every path that writes a concept goes through it.
8. **The change feed is the audit log.** A write commits with its audit row or not at all: a write whose audit row is dropped is a change no agent can see, since the change feed (`memory_changes`) is built on that log.

## Commit style

[Conventional Commits](https://www.conventionalcommits.org/): `type(scope): summary`. Types in use: `feat`, `fix`, `docs`, `refactor`, `test`, `build`, `ci`, `chore`. The scope is the package or the command: `feat(mcp): add a limit to memory_list`, `fix(store): keep the tsv of unchanged chunks`. The subject is imperative, 50 characters or fewer; the body says why.

Reference an issue with a closing keyword (`closes #12`, `fixes #34`) so the issue closes on merge.

## Pull requests

1. Fork, branch from `main` (`feat/short-name`), commit, push.
2. Open the PR against `svetlovtech/capsa:main`. Describe what changes for the user, not what the diff contains.
3. CI (`.github/workflows/ci.yml`) must be green: fmt, lint, vet, the licences of the bundled modules, `go test -race -shuffle=on` against `paradedb/paradedb:0.27.1-pg17` with the coverage gate, govulncheck, the GoReleaser config, a build of every release target, and the smoke test. A red test step is the failing test itself; read its output.
4. Keep the PR to one change. A refactor and a feature in one PR are two PRs.
5. Update `CHANGELOG.md` under `[Unreleased]` for anything a user would notice, and the README when a flag, a variable or a tool changes.

## Security reports

Do not open a public issue for a vulnerability. Use GitHub Private Vulnerability Reporting — see [SECURITY.md](SECURITY.md).

## License

By contributing, you agree that your contributions are licensed under the Apache License 2.0.
