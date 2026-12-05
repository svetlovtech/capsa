# 033. One server, one test at a time: the harness's lock and its `TestMain` (2026-12-04)

## Context

Every test of the store needs a HelixDB server, and a graph is emptied
before every test. Two ways were possible: a server per test binary (slow to
start, one process each) or one server shared through `HELIX_URL` (fast, and
the only way where Docker is absent). The foundation built both, and with
`HELIX_URL` set `go test ./...` failed **7 of 74** tests: four binaries ran
at once on one server, and one binary's cleanup emptied the graph under
another's test. The suite was green binary by binary and red as a whole — the
same shape as the failures of journal 013.

## Decision

- **Only an adopted server takes a lock** (`internal/testlock`,
  `testlock.Hold`): the binaries interleave *test by test* — a test holds the
  lock from its setup to its cleanup, and the next binary's test waits. A
  binary's own server (the default, from `HELIX_BIN` or Docker) is shared by
  nobody and takes nothing. *Rejected:* a lock per request (the graph is
  emptied between tests, so a test must own the server whole); one server per
  package (the cost the shared server exists to avoid).
- **Every package that uses the harness carries `TestMain` over
  `testdb.Main`** — `func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }`.
  Without it the server's working directory leaks once per run, and vet
  refuses one that returns.
- **`HELIX_URL` on a volume is refused, fatal**, never emptied: a cleanup
  that wipes a graph must not meet a disk. An adopted server that holds
  1024-wide vectors is switched by `NewDim`.
- **A second server for one test** is `testdb.Another(t, …)` — a client of
  a server that test starts and stops, with its own flush interval when the
  test is about one.

## Consequence

A test is never `t.Parallel()` with the harness, and a skip is named, not
passed: without `HELIX_URL`, `HELIX_BIN` or Docker the tests skip and say so,
and CI's guard step fails the job when none of the three is set. The live
tests of `internal/helixdb` empty a label and drop indexes, so `HELIX_URL`
must name a throwaway server — never a person's. One rule for a cleanup: its
context is its own, since `t.Context()` is canceled before cleanups run, and a
canceled `Drop` fails without reaching the server.

## Evidence

`internal/testlock/lock.go`, `lock_unix.go`, `lock_other.go`;
`internal/testdb/testdb.go` — `New`, `NewDim`, `Another`, `FlushEvery`, `Main`;
the `TestMain` of every package that uses them (`internal/store`,
`internal/service`, `internal/api`, `internal/bearer`, `internal/mcp`,
`cmd/capsa`, the root). `.github/workflows/ci.yml` copies the server out of
the pinned image into `HELIX_BIN` and guards on its presence. Commits
`5379c01` and `36b0b18` (the lock), `e3ef22c` (the harness) on
`feat/helix-store`; the suites after them: 1 238 ran, 0 skipped with a server
(the gates of 2026-12-05).
