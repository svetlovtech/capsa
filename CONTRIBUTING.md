# Contributing to capsa

From a clone to a passing pull request. How the pieces fit and why:
[docs/design.md](docs/design.md). The same rules for a coding agent: [AGENTS.md](AGENTS.md).

## Prerequisites

- **Go 1.27** — the module pins `go 1.27.0`, toolchain `go1.27.5`; a newer
  toolchain downloads itself.
- **golangci-lint v2** — the lint gate; the configuration is `.golangci.yml` at
  the repo root.
- **A PostgreSQL server**, for the tests that touch the store. The harness
  (`internal/testdb`) starts one server per test binary and gives each test an
  empty database of its own. Three ways to name the server:
  `DATABASE_URL` adopts one that already runs (a superuser's role, with pgvector
  and pg_textsearch installed and pg_textsearch in `shared_preload_libraries`),
  `PG_BIN` starts one as a child process from a binary of your own (the two
  extensions and the modules `pg_stat_statements` and `auto_explain` installed
  where the server finds them), and `PG_IMAGE` runs a container —
  `ghcr.io/svetlovtech/capsa-pg:17`, the repository's database image, when none
  is named. A server the harness starts carries the three libraries, auto_explain
  loaded and off, and its guard, as the compose file does. It is the tests' own
  throwaway: nothing it writes is synced to disk and its log is bounded, so a
  suite's cluster takes little of the host's disk; a server named by
  `DATABASE_URL` keeps its administrator's settings. The ways and what each
  needs: [docs/postgresql.md](docs/postgresql.md) §2. How the
  data is protected: [docs/hardening.md](docs/hardening.md).

## Setup

```bash
git clone https://github.com/svetlovtech/capsa.git
cd capsa
make setup    # the modules, the database image the compose file pins, bin/capsa
make test     # the suite (the server tests need DATABASE_URL, PG_BIN or PG_IMAGE)
make lint     # the CI gate
```

The long commands, for a machine without make:

```bash
go build ./...
go vet ./...
```

## Tests

Four kinds — unit, with the test server, live, over private material — each
said by what it calls: [AGENTS.md](AGENTS.md) §5, rule 8.

```bash
go test -race -shuffle=on -count=1 ./...
golangci-lint fmt --diff ./...   # gofmt + goimports; exits 1 on a file it would rewrite
golangci-lint run ./...          # the CI gate
```

Without `DATABASE_URL`, `PG_BIN` or `PG_IMAGE` the server tests skip, and a skip is
not a pass.

### Worktrees: several changes at once

One change, one branch — and for changes developed in parallel, one **worktree**
each:

```bash
git worktree add ../capsa-memory-edit -b feat/memory-edit main
```

Who owns which file, how the merges are done and when a worktree is removed:
[AGENTS.md](AGENTS.md) §4, "Run parallel agents".

## Conventions

- **Formatting** is `gofmt` and `goimports`, through `golangci-lint fmt`. Don't
  hand-format.
- **Lint**: a `//nolint` must name the linter and carry a reason
  (`//nolint:gosec // G304: ...`); `nolintlint` enforces it.
- **Tests** run with `-race`. Use [testify](https://github.com/stretchr/testify)
  (`require` to set up, `assert` to check) and table-driven tests
  (`map[string]struct{name, ...}` with `t.Run`). An embedding provider in a test
  is the deterministic fake in `internal/embed/embedtest/fake.go`, never the network. A
  test that depends on timing, the network or random data is a bug: rewrite it
  against an in-memory or deterministic double.
- **Errors** are wrapped at package boundaries (`fmt.Errorf("op: %w", err)`) and
  sentinel errors stay reachable through `errors.Is`. Prefer `errors.AsType`
  over `errors.As` where the type is known.
- **Doc comments** start with the name and say why, when and what can go wrong —
  not what the signature already shows.
- **CLI flags** are Cobra long flags with a one-letter shorthand where one makes
  sense (`StringVarP`/`BoolVarP`: `--name`/`-n`, `--yes`/`-y`). Commands are
  thin: parse flags, call `internal/service`, print JSON with `printJSON`;
  return errors rather than calling `os.Exit`, so exit codes (0 / 1 / 2 for a
  usage error) come from one place.
- **The store's requests** are SQL sent with their parameters bound through
  `database/sql` over pgx: `internal/store/postgres` is the one package that
  speaks to the database, and its contract is
  [docs/postgresql.md](docs/postgresql.md).

### Rules that are specific to this repo

The rules the tests enforce are [AGENTS.md](AGENTS.md) §5; breaking one is a
bug even when the tests pass. The two a contributor meets first:

1. **Never log content, query text or secrets.** Log lines carry identifiers
   (bundle slug, concept path, token name) and counts.
2. **All content reads and writes go through `internal/store`.** It is the only
   package that reads or writes a node's content; the service asks it and never
   speaks to the database itself.

## Commit style

[Conventional Commits](https://www.conventionalcommits.org/): `type(scope): summary`.
Types in use: `feat`, `fix`, `docs`, `refactor`, `test`, `build`, `ci`, `chore`.
The scope is the package or the command: `feat(mcp): add a limit to memory_list`.
The subject is imperative, 50 characters or fewer; the body says why. Reference
an issue with a closing keyword (`closes #12`) so it closes on merge.

## Pull requests

1. Fork, branch from `main` (`feat/short-name`), commit, push.
2. Open the PR against `svetlovtech/capsa:main`. Describe what changes for the
   user, not what the diff contains.
3. CI (`.github/workflows/ci.yml`) must be green: fmt, lint, vet, the licences
   of the bundled modules, `go test -race -shuffle=on` with a test database,
   the coverage gate, govulncheck, the GoReleaser config, a build of every
   release target, the packages that need no server on Windows, macOS and
   Linux (`cli-platforms`, built as the release builds them; what needs a
   server, or what cannot stand on that system's filesystem, skips there and
   is counted, never passed), the smoke test. The title
   is a Conventional Commit, and a
   change under `.github/` passes actionlint and zizmor too (the `Workflows`
   workflow). A red test step is the failing test itself; read its output.
4. Keep the PR to one change. A refactor and a feature in one PR are two PRs.
5. Update `CHANGELOG.md` under `[Unreleased]` for anything a user would notice,
   and the README when a flag, a variable or a tool changes.

## Security reports

Do not open a public issue for a vulnerability. Use GitHub Private Vulnerability
Reporting — [SECURITY.md](SECURITY.md).

## License

By contributing, you agree that your contributions are licensed under the Apache
License 2.0.
