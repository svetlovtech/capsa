# 021. The lease invariant's doors: one home for the guard, and the writers that carry no token (2026-12-04)

## Context

Journal 004 gave a task its lease and the janitor its order; journal 010 put
the guard in the write itself, for a transition (`ExceptLeaseOf` in the
`UPDATE`); `afc8fdc` extended it to `PutConcept`, after a token put
`status: done` over a task its holder was still working on. The rule read *no
write path changes a claimed task but its holder's*, and the documentation
pass of 2026-12-03 checked it door by door: `okf_lint` with `fix: apply` and
the admin route were refused, the holder named — and the CLI's `capsa lint
--slug --fix` landed on a claimed task. The pass wrote it down as "a hole in
the invariant worth knowing about rather than a feature". The round that
closed the CLI's door found another, `capsa import` writing through the
unguarded `repo.UpsertConcept`; on 2026-12-04 the owner restated the rule — an
operator's bundle sync is a write path — and it was closed.

## Decision

**The guard has one home: the statement that writes.** `writeConcept` reads
the writer to choose its rule. A transition names its own token; `PutConcept`
— `memory_put`, `memory_deprecate`, the admin editor, the linter's fix — passes
the calling token whenever the file is a Task or overwrites one; and a writer
that carries no token of its own holds no lease, so *any live lease* refuses
its write (`WriteOptions.AnyLeaseRefuses`). The janitor keeps the rule it
names. Rejected: a check before the write in each service method (journal
010's reason: a claim that lands in between is not seen), and an id for the
CLI's stand-in token (a fabricated id rides into every audit row, and leaves
the rule it implies implicit).

**Two rules, two notions of time.** The guard used to count lease *rows* for
everybody. A token's rule still does: a row that ran out refuses another
token's put until the janitor releases the task, so a token that wants the
task claims it, and a late holder never finds its work written over by an
unclaimed put. The rule without a token counts *live* leases: such a writer
cannot claim, and a lease that ran out is free, as it is to a claim
(`ClaimTask`'s `WHERE lease_until <= now()`).

**An import leaves a claimed task alone.** Every file is written under the
token-less rule, so the decision is the write's own, on its snapshot. A file
that differs from a task a live lease sits on is not written; `--prune` does
not delete such a task (`DeleteConceptsNotIn` looks at the lease in its own
statement and says how many it kept); the bundle's graph takes the *stored*
file for it. The import counts what it left (`claimed_left`), names the paths
on stderr — identifiers only — and exits 0. An unchanged file is the no-op it
always was, and a lease that ran out is written. Rejected: failing the import
while a claimed task's file differs (an operator cannot free the task, and a
sync would fail on every agent's work in flight — the import did what it
could); a list of leases read before the loop (a claim landing after the read
would be overwritten — journal 010's reason again); writing the file and only
sparing the prune (the second case below: the directory alone undoes a claim).

**Why the janitor is no door.** It is the one writer without a token that
changes a task somebody held — and it removes the lease that ran out before it
writes (journal 004: the delete first, the status after, on the database's
clock), then writes under the strict rule. A live lease, or a claim that lands
after the expiry, refuses it.

**The rule, for the next write path:** *decide in the statement that writes,
on its own snapshot, from what the writer is — its token, or, with none, any
live lease.*

## Case

**The CLI's fix landed on a claimed task.** Symptoms: `capsa lint --slug kb
--fix --yes` on a bundle whose task was claimed stored the fix over the
holder's `in_progress`, where `okf_lint` answered "the task is held by another
token". Root cause: the CLI writes as `systemToken`, which has no id;
`ExceptLeaseOf` was empty, and the repository adds the guard clause only for
a rule that is set — the guard was not weakened, it was absent. Fix
(`a60982a`): `writeConcept` gives a writer with no token the token-less rule.
Evidence: `TestLintFixLeavesAClaimedTaskAlone` and
`TestFixBundleAsLeavesAClaimedTaskAlone`; with the old guard both store the fix.

**The import overwrote a claimed task, and pruned it.** Symptoms, each
reproduced on 2026-12-04 by restoring the old write in a test: a changed file
over a live lease became a new version over the holder's; a task imported
`open` and then claimed — the claim rewrites the status — came back as
version 3, `open`, when the *unchanged* directory was imported again; with
`--prune` a claimed task the directory lost was deleted. Root cause:
`importInTx` wrote through `UpsertConcept` (`WriteOptions{}` — the unguarded
form), and the prune had no notion of a lease. Found while fixing: the edge
rebuild took the directory's parsed concepts, so a left-alone task's links
would come from the file just refused, and a task kept by `--prune` would
leave the graph, incoming edges too (`okf.Bundle.Edges` links only its list).
Fix (`e8e8ee6`): the guard on every file; the delete that keeps and
counts; `ListHeldTasks` and `storedGraph`, which put the stored file in the
graph. Evidence: `TestImportLeavesAClaimedTaskAlone` (a changed file, a lease
that ran out, `--prune`, the graph, the rows),
`TestImportLeavesATaskTheDirectoryStillCallsOpen` (the unchanged directory),
`TestImportCountsAClaimedTaskItLeavesAlone` (the CLI: exit 0, the count in
the document, the path on stderr), `TestDeleteConceptsNotInKeepsAHeldTask`,
`TestListHeldTasks`, `TestLeaseGuardCountsRowsForATokenAndLiveLeasesWithoutOne`.
Four mutations, each failing a test for its own reason, prove the pieces: no
guard on the write, and the task is written; the graph from the directory, and
the refused dependency is in it while a kept task's edges fall from 2 to 0; an
unguarded delete, and the task goes; a token-less rule counting rows, and the
lease that ran out is not written.

## Consequence

- An operator can re-import a bundle while agents work on its tasks; the
  import says what it did not do, and the next one lands it.
- An import is no longer "the directory is the truth" for a claimed task:
  `claimed_left` must be read, and the refused changes wait in the directory.
- A claim that commits *during* a guarded statement is not seen by it; the
  claim loses, not the write — its status write finds no row, or a moved
  version, and it is undone (journal 004).
- `docs/tasks-skills.md` §3 said "while a lease is live" of another token's
  put; the guard counts rows, and it says so now.
- `capsa import --skills` still writes through `UpsertConcept`: a Skill is
  never a Task, and no lease sits on one.

## Evidence

- Commits: `a60982a` (the CLI; merged in `e3ec695`), `e8e8ee6` (the import)
  and `7f3a102` (the unchanged directory) on `fix/write-doors` from `0774394`.
- `store.go` (`leaseGuard`, `DeleteConceptsNotIn`), `tasks.go`
  (`ListHeldTasks`), `service.go` (`writeConcept`, `importInTx`, `storedGraph`).
