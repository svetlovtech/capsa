# 030. The store on the graph as built: one request a write, no transaction across them (2026-12-05)

## Context

Journal 026 chose HelixDB and journal 028 the graph's shape; the port had to
say what a *sequence* of requests is once `InTx`, `LockBundle` and
`ConceptForUpdate` are gone. The engine commits one request whole and has no
transaction across requests. Five situations needed an answer: a write that
checks a version it has read; an import of many files; a search that logs a
row and touches the token; a path created while the server was down, whose
incoming links have no edges; and a run that fails after it changed something.
The owner's defaults stood: an import is not atomic — what is written stays.

## Decision

- **An unchecked write is optimistic.** `writeConcept` reads the concept once
  (`GetConcept`, no lock), decides on what it read, and sends one request that
  carries the version the pre-read saw. The request is guarded: a write that
  saw nothing is create-only, one that saw version *n* lands only on *n*. A
  refused request is answered by a new pre-read and a new decision, at most
  `writeAttempts` (4) times; a write that carries an `expected_version` is
  answered at once, with the conflict. *Rejected:* a lock (there is none); a
  blind last-writer-wins (two agents editing one concept would lose a change
  silently).
- **An import is a sequence.** A concept or a skill is one request, written
  unawaited except the last; the prune runs only after every write succeeded;
  then the whole-bundle relink, then one awaited audit row. A run that failed
  after it changed anything writes its row with `complete: false`, and the
  stats come back with the error. *Rejected:* unwinding what was written —
  there is no rollback, and the next run finishes the job.
- **A search writes twice, once awaited.** The query log's row goes
  unawaited and the token's touch awaited after it: an awaited write costs the
  engine's flush interval (about 100 ms at the default, `BenchmarkX1CallCost`)
  and one interval a call is the budget.
- **The relink pass at start** (`relinkOnce`, once, after the janitor's first
  pass) makes every bundle's links again, so a path created while the server
  was down gets its edges. A write whose answer says `Created` relinks the
  concepts that linked to the created path; a failure there is a warning.

## Consequence

A write holds only when it carries the version it read — so every caller that
decides on a read must pass that version into the request, and a caller that
does not gets last-writer-wins. The audit row is the only record of a run
that stopped; a client reads `complete` before it trusts the rest. Four
attempts bound the retry, not guarantee it: under a steady editor an unchecked
write can be refused four times. Measured through the product on 2026-12-05
([eval/helixdb.md](../eval/helixdb.md)): no arm finds less than PostgreSQL did.

## Evidence

`internal/service/service.go` — `writeConcept` (`decideConcept`,
`writeAttempts`), `runImport`, `importFailed`, `relinkBundle`;
`server.go` — `relinkOnce`; `internal/store/wiring_additions.go` —
`UpsertConceptInSeq` (the unawaited write, `TestUpsertConceptInSeqUnawaitedIsReadByTheNextRequest`).
Commits on `feat/helix-wiring`, merged at `a559318`: `3fe8aff`, `348c7e9`,
`fc36a4a`, `03260e6`. The import's row is pinned by `TestImportExportRoundTrip`
(`Complete: true` on every stored run).
