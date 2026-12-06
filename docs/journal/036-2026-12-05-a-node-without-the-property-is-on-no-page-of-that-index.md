# 036. A node without the indexed property is on no page of that index (2026-12-05)

## Context

P3g gave every Task a `rank` — an `i64` under the range index `concept.rank` —
and made it the queue's sort key: `ClaimNextReadyTaskBy` pages the bundle's
open tasks `ORDER BY rank LIMIT 50` and resumes at `rank >= ` its last row's.
The planner's note said "a missing property is not in a range index, so a
task without a rank is invisible to a page that starts at zero", and the
step's first run trusted it with one door: the fill at the server's start
gives every task written before the rank existed its `created_at`, and the
create lane of a concept write gives a new task the same instant. Two
findings of that run moved the fact from the design note to the engine's
page.

## Case

- **Symptoms.** A page ordered by `rank` with no bound — the fixture of
  `TestFillTaskRanks`, tasks without the property beside ranked ones —
  handed the nodes **without** the property back first in one run, ahead of
  every ranked task, and left them out in another run of the same setup; the
  two runs differed only by one read before the first call. And a concept
  rewritten **into** a Task by an update got no rank at all: the changed lane
  of the concept write sets only a rank the file names, so until the next
  start the task stood on no page of the queue — the claim's page starts at
  zero.
- **Root cause.** A range index holds the nodes that carry the property. A
  node without it is in no entry: a page on that index never returns it,
  bound or unbound. The unbound page was not "every task" — what it answered
  for the rank-less nodes is not defined, and was not the same twice. A rule
  that leans on an unbound page to find what is missing from an index leans
  on nothing.
- **Fix.** The default is given where a Task is made, not by the fill alone
  (the orchestrator's ruling of 2026-12-05): the changed lane gives a concept
  rewritten into a Task the creation's instant in the same write, guarded by
  "no rank yet". The fill stays for what was written before the rank existed,
  and it never pages on `rank`: it reads by `key` — a property every concept
  has — and filters with `not has`. A test pins the default on every path:
  `task_create`, `memory_put`, an import, and the rewrite into a Task.
- **Evidence.** `TestUpdateIntoTaskGetsTheDefaultRank`
  (`internal/store/rank_test.go`);
  `TestTaskRankGivenOnEveryPath` (`internal/service/reorder_test.go`).
  `TestFillTaskRanks` asserts only what is deterministic and says so.

## Decision

The fact is written where the engine's facts live, `docs/helixdb.md` §3: a
node without the indexed property is not in a range index — a page on that
index never returns it, bound or unbound, so an unbound page is never read as
"all". Two rules follow for the store. A sort property is never left to be
absent: the write that can make a node gives the default in the same request,
on every lane that can make it. And what must find the nodes that lack a
property pages on one every node has (`key`, `$id`) and filters with
`has` / `not has`.

Rejected: taking the unbound page as the complete set and cutting the bound
pages against it — the two runs showed that page is not defined for those
nodes. Rejected: the fill as the only door — a Task made between two starts
stood nowhere until the next one.

## Consequence

Easier: the queue's page starts at zero and pages by `rank` with no special
case, because every Task has one from its own write. Harder: every lane that
can make a Task — today the create lane and the changed lane of the concept
write — carries the default, and a new one (a restore route, a loader)
inherits the rule with a test that pins it. The number 034 was taken by two
other lanes written in parallel on the same day; this entry took 036.

## Evidence

`internal/store/tasks.go` (`taskRankProps`, the changed lane's default in
`conceptWrite` of `internal/store/concepts.go`); `internal/store/rank_test.go`,
`internal/service/reorder_test.go`; `docs/helixdb.md` §3; `tasks/P3g.md` of
the run that found it (2026-12-05, HelixDB v0.0.21).
