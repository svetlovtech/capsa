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

The kinds — unit, with the test server, live, over private material — each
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
   package that reads or writes a concept's content; the service asks it and never
   speaks to the database itself.

## Commit style

[Conventional Commits](https://www.conventionalcommits.org/): `type(scope): summary`.
Types in use: `feat`, `fix`, `docs`, `refactor`, `test`, `build`, `ci`, `chore`.
The scope is the package or the command: `feat(mcp): add a limit to memory_list`.
The subject names one change in a line, imperative, at most 120 characters; the
body says why. Reference an issue with a closing keyword (`closes #12`) so it
closes on merge.

## Pull requests

1. Fork, branch from `main` (`feat/short-name`), commit, push.
2. Open the PR against `svetlovtech/capsa:main`. Describe what changes for the
   user, not what the diff contains.
3. CI (`.github/workflows/ci.yml`) must be green. It runs fifteen jobs; when
   one is red, this is what it ran and what to do:

   - `lint` — `go mod tidy` leaves no diff, `go vet`, `gofmt` and `goimports`
     through `golangci-lint fmt`, then the linter, then a cross-compile
     `GOOS=freebsd go vet ./cmd/capsa/` (the file for other unix systems
     compiled once by CI): run `make lint` and fix what it names.
   - `test` — the whole suite with `-race -shuffle=on -timeout 15m` against
     the database image built from the tree, whose layer cache is read from
     and written to the workflow's own cache (a miss builds as before):
     a package may run fifteen minutes
     before `go test` gives up, prints every goroutine's stack and names the
     test that ran, and the job itself is bounded at thirty minutes
     (`timeout-minutes: 30`); no test of the stores skipped, and the coverage
     gate at 70 %: run the test it names with a server configured, and add a
     test when the total fell.
   - `console` — the console's own tests, `npm ci` and `npm test` in
     `internal/adminui/ui` on Node 22 (nothing of the page is built there):
     run `npm test` there and fix what it names.
   - `thirdparty` — the licence of every bundled module and its NOTICE file: a
     new dependency gets its signature in `scripts/thirdparty.sh` and its NOTICE
     under `docs/licenses/notices/`.
   - `govulncheck` — the vulnerabilities in the code paths the module calls:
     raise the module the finding names.
   - `release-config` — `goreleaser check`: repair `.goreleaser.yml`.
   - `build` — a build of every release target, linux, darwin and windows on
     amd64 and arm64: build again with that `GOOS` and `GOARCH`.
   - `cli-platforms` — the packages that need no server, tested on Windows,
     macOS and Linux as the release builds them, under the same
     `-timeout 15m` and without `-race` (`CGO_ENABLED=0`, and the race
     detector needs cgo; Linux under `-race` is the `test` job — the one
     exception AGENTS.md's rule 8 names; what needs a server, or what cannot
     stand on that system's filesystem, skips there and is counted, never
     passed; Go is set up there without the build cache — a restore hung the
     macOS leg twice in one night of 2026-12-28, so the legs build cold on
     each run): the runner names the test — make it skip by what it calls, or
     move it to a package that needs a server.
   - `smoke` — the binary built and run end to end against a throwaway
     container (`scripts/smoke.sh`): run `make smoke`.
   - `scripts` — shellcheck over `scripts/*.sh` at every severity: fix the
     finding; a suppression names the code and the reason on its line, and
     `scripts/install.sh` takes none.
   - `pr-hygiene` — the title is a Conventional Commit, and a change to a
     `.go` file or `go.mod` changes `CHANGELOG.md` too or carries the label of
     point 5: retitle, or add the line or the label.
   - `links` — every relative link of the documents is a file of the tree
     (`scripts/doc-links.py`; the external links are a report, never a red
     build): point the link at the file.
   - `registry-entry` — `server.json` against the official MCP Registry schema,
     and the unit tests of the scripts the workflows run: repair the entry or
     the script.
   - `fuzz` — twenty seconds a target of `okf/` when the pull request touches
     it: commit the failing input from the job's artifact under
     `okf/testdata/fuzz/` with the fix, and never disable a target.
   - `next-go` — the build and `go vet` on the newest stable Go, whatever
     `go.mod` names: fix what the newer toolchain found; `go.mod` keeps its
     version.

   A change under `.github/` passes actionlint and zizmor too (the `Workflows`
   workflow). A red test step is the failing test itself; read its output.
4. Keep the PR to one change. A refactor and a feature in one PR are two PRs.
5. Update `CHANGELOG.md` under `[Unreleased]` for anything a user would notice,
   or give the pull request the label `no-changelog` when no user would notice
   — given at the creation (`gh pr create … --label no-changelog`): the job
   reads the label from the event that opened the pull request. Update the
   README when a flag, a variable or a tool changes.

## Security reports

Do not open a public issue for a vulnerability. Use GitHub Private Vulnerability
Reporting — [SECURITY.md](SECURITY.md).

## License

By contributing, you agree that your contributions are licensed under the Apache
License 2.0.
