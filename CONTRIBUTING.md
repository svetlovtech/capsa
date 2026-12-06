# Contributing to capsa

Thanks for your interest. This guide gets you from a clone to a passing PR in under ten minutes. For how the pieces fit, read [docs/design.md](docs/design.md); for why they are that way, the [journal](docs/journal/); for the agent-facing rules of the repo, [AGENTS.md](AGENTS.md) says the same things for a coding agent.

## Prerequisites

- **Go 1.27** (the module pins `go 1.27.0`, toolchain `go1.27.4`; a newer toolchain downloads itself).
- **A HelixDB server** — HelixDB 3.9.0 (the image `ghcr.io/helixdb/helixdb:v0.0.21`) is what capsa is tested on. capsa stores plaintext: the graph holds the knowledge in the clear, so run one on loopback and give it no data you would not show. Usually there is nothing to install: the test harness (`internal/testdb`) copies the server binary out of the image once, into `os.UserCacheDir()/capsa/`, and starts one server per test binary. `HELIX_BIN` names a binary you already have and `HELIX_URL` a server that already runs; on a system where that Linux binary cannot run, the harness starts one container per test binary instead. To start one by hand:

  ```bash
  docker run -d --rm -p 127.0.0.1:6969:8080 -e HELIX_TELEMETRY_LEVEL=off ghcr.io/helixdb/helixdb:v0.0.21
  ```

  The image's telemetry is on by default: the line above turns it off. A server named by `HELIX_URL` must keep its graph in memory — no `HELIX_DATA_DIR` on a volume — because the harness empties it before every test, and it refuses one on a volume.

- **golangci-lint v2** — the lint gate. The configuration is `.golangci.yml` at the repo root.

## Setup

```bash
git clone https://github.com/svetlovtech/capsa.git
cd capsa
go build ./...
go vet ./...
```

## Running the tests

Tests come in four kinds (AGENTS.md §5, rule 8):

| Kind | What it needs | How a test says so |
|---|---|---|
| Unit | nothing | no `internal/testdb` import; `embed.NewFake`, `httptest` |
| With the test server | a HelixDB the test binary owns | `testdb.New(t)`, `testdb.Another(t, …)` |
| Live | a server that is already running — a throwaway | `TestLive*` in `internal/helixdb`; `HELIX_URL` |
| Over private material | the private benchmark — never on a runner | skips without `X1_KEPT_DIR` |

The first two are the suite. The tests that touch the store need a HelixDB: the harness takes one from the pinned image through Docker, or from `HELIX_BIN` or `HELIX_URL`. Without any of the three they skip, and the message names the ways — a skip is not a pass. With one, every test gets an empty graph with every index of the schema built.

```bash
go test -race -shuffle=on -count=1 ./...
go test -race ./okf/ ./internal/embed/ ./internal/rerank/ ./internal/httpx/ ./internal/adminui/   # the unit packages alone
HELIX_URL=http://127.0.0.1:6969 go test -race -count=1 ./internal/helixdb/ -run '^TestLive'      # the live tests, against a throwaway server
make cover   # the same, with a profile: the coverage per package and the total
```

The live tests check what the engine itself does with a request, and one of them empties the whole graph: never point `HELIX_URL` at a server that holds anything. Where `HELIX_URL` is unset they skip.

CI copies the server out of the pinned image into `HELIX_BIN`, fails the job when neither `HELIX_BIN` nor `HELIX_URL` is set, and runs the suite with `-race -shuffle=on`; a second job, `Live tests`, starts that server and runs the thirteen `TestLive*` against it, failing on a skip. CI gates the total coverage at 70 % and uploads the profile to Codecov — `make coverage-gate` is that gate in one command. The gate is a floor, not a target.

The scratch graphs come from `internal/testdb`: `store.New(testdb.New(t))`. One server serves a whole test binary and its graph is emptied before every test, so the tests of a package that use it never call `t.Parallel()`, and every such package carries `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`, which stops the server at the end; without it the server's working directory stays behind. `testdb.Another(t, …)` gives a test a second server.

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
- **Runs every gate after each merge** — build, vet, fmt, lint, the suite with a server, smoke — and calls a merge done only when they are green on the merged tree, not when its last conflict is resolved.
- **Removes a worktree only when its agent's run has ended**: its final report is in, or the session list says it is idle. A clean tree proves nothing about a running agent.

## The journal

[docs/journal/](docs/journal/) is the record of the decisions behind capsa and the cases that taught something — what was done, how, and what was the case. Write an entry when a decision is worth re-reading later: a direction taken or rejected, a rule added after an incident, a bug whose root cause the fix does not show. A refactor that changes nothing observable is a commit, not an entry. The format, the numbering (next free number, never renumbered) and the index are in [docs/journal/README.md](docs/journal/README.md).

## Conventions

- **Formatting** is `gofmt` and `goimports`, through `golangci-lint fmt`. Don't hand-format.
- **Lint** is `golangci-lint run ./...` with `.golangci.yml`: 44 linters, among them `errcheck`, `govet`, `staticcheck`, `errorlint`, `wrapcheck`, `gosec`, `gocritic`, `revive` (21 rules) and `modernize`, each clean on the whole tree. A `//nolint` must name the linter and carry a reason (`//nolint:gosec // G304: ...`); `nolintlint` enforces it.
- **Tests** run with `-race`. Use [testify](https://github.com/stretchr/testify) (`require` to set up, `assert` to check) and table-driven tests (`map[string]struct{name, ...}` with `t.Run`). Tests that need the store call `testdb.New(t)` — an empty graph on a HelixDB; tests that need an embedding provider use the deterministic fake in `internal/embed/fake.go`, never the network. A test that depends on timing, the network or random data is a bug: rewrite it against an in-memory or deterministic double.
- **Errors** are wrapped at package boundaries (`fmt.Errorf("op: %w", err)`) and sentinel errors stay reachable through `errors.Is`. Prefer `errors.AsType` over `errors.As` where the type is known.
- **Doc comments** start with the name and say why, when and what can go wrong — not what the signature already shows.
- **CLI flags** are Cobra long flags with a one-letter shorthand where one makes sense (`StringVarP`/`BoolVarP`: `--name`/`-n`, `--yes`/`-y`). Commands are thin: parse flags, call `internal/service`, print JSON with `printJSON`; return errors rather than calling `os.Exit`, so exit codes (0 / 1 / 2 for a usage error) come from one place.
- **The store's requests** are built with the official HelixDB SDK and never written as wire forms by hand: `internal/helixdb` is the door to the server, and every request's shape lives in `internal/store` ([docs/helixdb.md](docs/helixdb.md), AGENTS.md "Change search" and "Add a write path").

### Rules that are specific to this repo

These are the rules the tests enforce. Breaking one of them is a bug even when the tests pass.

1. **Never log content, query text or secrets.** Log lines carry identifiers (bundle slug, concept path, token name) and counts.
2. **All content reads and writes go through `internal/store`.** It is the only package that reads or writes a node's content — a concept's body, a chunk's text, a skill's files, an episode; the service asks it and never speaks to the graph itself.
3. **Every search mode applies the token's bundle restriction.** `store.Filter.BundleIDs` is the one filter both the vector and the full-text search share; `TestTokenBundleRestrictionHoldsInEverySearchMode` fails when a mode forgets it.
4. **Destructive mass operations default to a dry run or require `--yes`.** `capsa lint --fix` is the model: without `--yes` nothing is written and a file that would change makes it exit 1; `capsa export` refuses a non-empty directory without `--yes`.
5. **capsa stores plaintext, and no write seals anything.** A property that holds content is stored as it came; there is no key and no setting that takes one ([journal 020](docs/journal/020-2026-12-03-encryption-is-removed.md)). Say so wherever a text first mentions storage, and never log a body, a chunk text or a query.
6. **A new dependency passes `scripts/thirdparty.sh`.** The script reads the licence at the module's root and fails on one it does not know or on a `NOTICE` file not carried under `docs/licenses/notices/`; a licence it has never seen gets a signature in the script, and the module's notice travels in the release's `THIRD-PARTY.md`.
7. **Writing a Skill needs the `skills` scope.** `write` does not imply it and neither does `admin`; the rule lives in `service.PutConcept`, so every path that writes a concept goes through it.
8. **The change feed is the audit log.** A write commits with its audit row or not at all: a write whose audit row is dropped is a change no agent can see, since the change feed (`memory_changes`) is built on that log.

## Commit style

[Conventional Commits](https://www.conventionalcommits.org/): `type(scope): summary`. Types in use: `feat`, `fix`, `docs`, `refactor`, `test`, `build`, `ci`, `chore`. The scope is the package or the command: `feat(mcp): add a limit to memory_list`, `fix(store): keep the tsv of unchanged chunks`. The subject is imperative, 50 characters or fewer; the body says why.

Reference an issue with a closing keyword (`closes #12`, `fixes #34`) so the issue closes on merge.

## Pull requests

1. Fork, branch from `main` (`feat/short-name`), commit, push.
2. Open the PR against `svetlovtech/capsa:main`. Describe what changes for the user, not what the diff contains.
3. CI (`.github/workflows/ci.yml`) must be green: fmt, lint, vet, the licences of the bundled modules, `go test -race -shuffle=on` with a HelixDB server copied out of the pinned image, the coverage gate, govulncheck, the GoReleaser config, a build of every release target, and the smoke test; a change under `.github/` passes actionlint and zizmor (the `Workflows` workflow): an action is pinned to its commit, as every `uses:` of an action here is (the one image is by its version tag). A red test step is the failing test itself; read its output.
4. Keep the PR to one change. A refactor and a feature in one PR are two PRs.
5. Update `CHANGELOG.md` under `[Unreleased]` for anything a user would notice, and the README when a flag, a variable or a tool changes.

## HelixDB image updates

The [HelixDB image watch](.github/workflows/helix-watch.yml) runs every Monday at 08:17 UTC. It reads the stable tags of the server image on GHCR and opens an upgrade checklist when a tag is newer than the Compose pin. Later checks update the same open issue. To test either comparison, use **Run workflow** and set `expect` to a tag such as `v0.0.99`, or leave it empty to check the registry.

## Security reports

Do not open a public issue for a vulnerability. Use GitHub Private Vulnerability Reporting — see [SECURITY.md](SECURITY.md).

## License

By contributing, you agree that your contributions are licensed under the Apache License 2.0.
