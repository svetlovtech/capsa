# 037. A claim is sent again within a budget of time, not a count of sends (2026-12-06)

## Context

Every write that the engine answers with a transaction conflict — which
committed nothing — is sent again whole (`Repo.Send`). The count was the
bound: thirty-two sends, a pause doubling from 1 ms to 25 ms, 0.68 s of
pauses in all. That was measured for what it was made for, the one audit
counter every audit row grows: two writers on it conflict, and thirty-two
sends lost none of 200 (`writeRetry`, `internal/store/repo.go`).

The resource benchmark under 32 clients found another shape (the report of
step P3h, 2026-12-05). `task_claim` failed for 2.6 % of its calls in the
first 22 s of the stage, and for none in the other 155 s: 653 calls, 17
errors. The claim is one request on the task's own node, and nobody else
wrote that node — each task is its client's own, and right after the failure
it was there, open, version 1, no lease: the sends wrote nothing. The engine
answered a conflict to each of the thirty-two sends, one send took about
half a second under that load, and the caller got a `ConflictError` after
15.3–18.4 s. Thirty-two claims sent at one instant, nothing else running,
all succeed (p50 350 ms): the claim conflicts with the OTHER clients' writes
in flight. The engine's answer names no object (`db error: Storage error:
Transaction error: transaction conflict`); its documentation says that a
request runs under serializable snapshot isolation, that a conflicting write
is detected at commit, and that secondary lookups take part in the request's
transaction (docs.helix-db.com, Guarantees; read 2026-12-06). Measured on
one test server (2026-12-06, the report of step H1n): the object is **what
the lane's predicate reads**: a lane on `type` alone or on `status` alone —
two properties on indexes — conflicts with every write that adds an entry to
that index elsewhere, and a lane on the lease rule or on `version`, which are
on no index, conflicts with nothing; the same set without the lane never
conflicts, and the set alone, with no read-back, conflicts the most.

What went wrong was the bound's kind. A count of sends says nothing of how
long the conflicts last: under load a send is slow, so the same thirty-two
sends spanned fifteen seconds — long enough to look like a hang, and still
not long enough for the load to thin.

## Decision

**A claim's retry is a budget of time.** `ClaimTask` (and the queue's claim,
which is the same request) is sent again while the context allows and 30 s
has not run out since its first send (`claimRetry`, `internal/store/tasks.go`;
`RetryWithin`, `repo.go`; `RetryPolicy.Budget`, `internal/helixdb/client.go`).
Thirty seconds is three hundred flushes of the write-ahead log — a claim is
expected to take one, about 100 ms ([journal 028](028-2026-12-04-okf-lies-on-the-graph.md))
— and longer than the 22 s in which every failure of the measured load
began. The pause doubles from 1 ms to 250 ms: at most 128 sends in all when
the engine answers at once, and about forty under the measured load, where
a send took half a second.

**The context ends the sends first** when its deadline is the sooner bound:
a caller that cannot wait is not made to.

**The jitter of a pause is derived, never drawn.** `helixdb.Pause` hashes
the seed and the attempt: the same two give the same wait, so two writers
with two seeds do not meet again at one instant and a test sees the same
waits each time. A claim's seed is its token's id; a generic write's is its
number in the process. `math/rand` leaves the client.

**The error names what happened.** `ConflictError` carries the sends, the
span and what the request was about; a claim that outlived its budget reads
`the engine answered a transaction conflict to each of 37 sends in 20s, the
claim of `tasks/x` — nothing written, it can be sent again; the last
answering …`. An identifier, never content. It is still `ErrConflict`: the
caller retries, as before.

Rejected:

- *A larger count.* The same flaw in another coat: the time is what the
  load decides.
- *A budget for every write.* The audit counter's contention was measured
  and is bounded by the count; a longer wait there holds a lock-free
  serialization point longer for nothing measured. A write that needs the
  budget asks for it (`RetryWithin`).
- *Jitter from the generator.* AGENTS.md rule 8: no randomness — a test
  cannot reproduce a drawn sequence, and a claim's seed is the token's id.
- *Removing the read-back of the claim.* Measured, and it is not the
  object: the set alone, with no read-back, conflicts the most.
- *Taking the lane's predicate off the indexed properties.* That is where
  the conflict is (measured: the index of the property the lane filters
  on), and it is a change to what the store's lane promises (a concept that
  is not a task is never claimed): the next decision, not this entry's.
- *Jitter from the generator.* AGENTS.md rule 8: no randomness — a test
  cannot reproduce a drawn sequence, and a claim's seed is the token's id.
- *Removing the read-back of the claim.* The object is not named; a change
  to what the claim answers is a change to what `task_claim` promises.

## Consequence

A claim under load waits up to 30 s instead of failing at 16 s, and the
caller that cannot wait ends it with its context. The figure of 30 s is a
default taken from one load measured once; the benchmark's stage read again
after the change is what confirms or moves it (the report of step H1n). A
budget is not the cure for every load: with four writers creating about
1,700 nodes a second each, 2 of 16 claims outlived ten seconds — under a
load like that the lane's read is what has to change.

## Evidence

- `internal/store/h1n_claim_test.go`: the retry's shape on a scripted
  server (the sends, the span, the error's text, the context's deadline);
  the error's text by path on a test server; the claim under contention on
  one test server, shapes of the request beside three loads, what the
  engine answered recorded per cell.
- `internal/helixdb/pause_test.go`: a pause is derived — the same seed and
  attempt give the same wait, within a quarter of the pause.
- `TestErrConflictIsTypedAndRetryable`, `TestSendRetriesAConflictAlone` and
  the service's `TestAWriteThatKeepsConflictingIsARetryableAnswer` pin what
  did not change: a generic write is sent thirty-two times, no more.
