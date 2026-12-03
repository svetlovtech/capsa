# 017. What the merged rounds decided: the no-op retry, the locks, the index past 100,000 (2026-12-03)

## Context

Five branches were merged into `main` on 2026-12-03 — the core's three rounds,
the consolidation queue, the configuration export, the language-neutral
fallback — each carrying decisions [journal 010](010-2026-12-03-the-core-made-correct.md)
took the other way or had not met. Two of 010's were reversed before the merge;
the rest were found by tests that failed or by measurements taken before a
claim. Every number is from the run named beside it, all on 2026-12-03.

## Decision

**A retried write is a no-op success, not a conflict** (010 chose a conflict).
The protocol makes a client re-issue a request whose answer was lost. The
version used to be compared before the content hash, so the re-issued write —
whose content was exactly what was stored — was refused as a version conflict,
and the agent had to re-read the concept to learn that its own text was the
head. Now unchanged content at or past the expected version is a no-op
(`changed: false`, the stored version); changed content at another version,
and unchanged content below the expected one, stay conflicts.

**A whole-file put stamps the generation when its text changes** (010 kept the
file as written). A put whose text differs from the stored file while
`generated.at` did not move is a generation capsa stamps, so a `verified`
badge does not survive a changed text: the concept reads as unverified until a
person confirms it again (OKF §5.3). An identical re-put is still a no-op. With
it, a `verified` event that is added or changed takes `admin`, whatever path
the write takes — such an event on a token's own text was the cheapest
poisoning path there is.

**The audit lock, and the row last.** `memory_audit_log.id` is a sequence:
two transactions that took ids 10 and 11 could commit 11 first, a reader stored
`next = 11`, and 10 was never returned — the one thing the change feed exists
to prevent. Every audit insert takes `pg_advisory_xact_lock(hashtext('capsa:audit'))`
in its transaction, right before the insert, and a write records its row as its
last statement, after the chunks and the edges. Ids follow commits.

**The lease invariant.** *No write path changes a claimed task but its
holder's.* The guard existed on the task transitions only, so a token that did
not hold the lease could put `status: done` over a task its holder was still
working on. Now every write passes the calling token whenever the file is a
Task or overwrites one, and another token's write is refused with
`store.ErrLeaseHeld`; a section edit refuses every Task (`ErrTaskBody`). One
door stays open, to be known: the CLI's `capsa lint --slug --fix` runs as the
process (`systemToken`, no id), so the guard does not apply to it — verified
on 2026-12-03, the fix landing on a task held by another token.

**Every writer to a bundle takes its row lock.** The edge rebuild is
whole-bundle — read every concept, delete every edge, insert what the files
say — and two puts that ran under each other could put back a link a later
write had removed; `memory_get` then showed a neighbour the text no longer
linked. A pin test written to hold the old behaviour failed instead
(`TestEdgesRebuildUnderTheBundleLock`). The lock is taken before a concept is
locked and held to the commit, the order a bundle's deletion takes its locks
in, so the two wait instead of deadlocking.

**The index appears past 100,000 chunks.** Below `VectorIndexMinRows` every
search is an exact scan: 6.2 ms over 4,096 vectors and 23.5 ms over 16,384 on
the core's box (bge-m3 vectors, scratch pgvector 0.8.7), 100 % exact. The index
is not built sooner on purpose: the planner takes it as soon as it exists (it
did at 4,096 rows in that run), and it answers with a recall below exact where
exact is still fast — 97 % at ef 100 on 4,096, 80 % on 16,384. Past the
threshold `ensureVectorIndex` builds it `CONCURRENTLY` (0.54 ms a vector), and
`hnsw.ef_search` is `CAPSA_VECTOR_EF_SEARCH`: 100 gives 93.1 % of the exact
top-10 in the researcher's run (16,384 perturbed copies of real vectors, 760
title queries) against 83.5 % at pgvector's default of 40, 99.1 % at 400; on a
harder corpus of near-copies (64 copies of each of 256 real chunk vectors, 40
real queries, the core's box) 55.7 % / 80.2 % / 98.0 % at 40 / 100 / 400. With
the index the vector search orders by the distance alone — the one form the
index can answer; the tie-breakers in `ORDER BY` kept the planner off it — and
`hnsw.iterative_scan = strict_order` keeps a filtered search filling its page
(a bundle of 5 % got 1.9 rows of 10 at ef 40 before it; 10 every time with it).

**A legacy vector keeps being ranked.** A vector made before the model was
recorded per chunk (migration `000005`) has no recorded model. Refusing it
would turn search by meaning off for the whole corpus until it was made again,
and in the common case it is the configured model's. So it is ranked, and
pending: `capsa index` or the worker makes it again with the model recorded;
a vector of another *known* model is never ranked.

**The fallback's row is the product's.** The reports under `docs/eval/` carry
`fts-chunk` at 69 % R@5: the spike's own loader and a query builder with a
hand-written stop list and the five-character cut. Measured through
`memory_search` with no provider on the benchmark's 5,758 chunks
([`eval/fts_neutral.md`](../eval/fts_neutral.md)): the configuration `main`
used until that day 31 % R@5, `simple` without the cut 20 %, the default 24 %,
the override set to a stemming configuration 30 %. The documents quote the
product's numbers from now on, and say that the fallback is under grep's 37 %
on this corpus.

**One deliberate exception to the no-language rule.** The fallback names no
language in the code (`internal/store/fts.go`): a script is decided by Unicode
ranges, a word by one text-search configuration. The down migration of `000006`
rebuilds the rows with the configuration the previous binary used, named as
that binary's first migration named it — because a rollback must hand the old
binary rows built as it builds them.

## Consequence

What 010 still holds: a write commits with its audit row or not at all; one
section per edit; the feed over the audit log. What changed: a retry is answered
as the success it is, a badge does not survive a changed text, and the lease and
the bundle lock make the write paths safe under each other. The invariant's one
open door — the CLI's fixer on a claimed task — is written down, not closed:
closing it is a decision for its own entry.

## Evidence

`internal/store/store.go` (`UpsertConceptIf`: the hash before the version,
`ExceptLeaseOf`, `LockBundle`), `internal/store/log.go` (the audit lock),
`internal/service/service.go` (`writeConcept`: the locks' order, `newGeneration`,
`mayVerify`), `internal/database/database.go` (`VectorIndexMinRows`,
`DefaultVectorEFSearch`, `ensureVectorIndex`; its comments name both runs),
`migrations/000005`, `000006` and its down file. Tests:
`TestEdgesRebuildUnderTheBundleLock`, `TestAPutHoldsTheBundleLockBeforeItsConcept`,
`TestLeaseRace*`, `TestLeaseInvariantAHeldTaskIsWrittenByItsHolderOnly`,
`TestAuditIdsFollowCommits`, `TestTheAuditLockIsHeldByTheRowAlone`,
`TestRetriedWriteIsANoOp`, `TestMigrationsRoundTrip`. Measurements:
[`eval/fts_neutral.md`](../eval/fts_neutral.md); the retrieval research's §3.B.5.
