# 031. What the suite found when the families met: a fixture that repeated the bug (2026-12-05)

## Context

Six families built `internal/store` each on its own branch, against the
foundation's server and its own fixtures; each family's tests were green on
its branch. The wiring step put the service — and its 119 tests, written
against the PostgreSQL store — on the merged store. The first whole run failed
34 of them. Three of the failures were the store's, one line each; none was
visible to the family that wrote the line, and each has a lesson a type
checker does not give.

## Case

- **A `path` nobody asked for.** Every task transition wrote by an empty path
  ("invalid concept path: empty"). `conceptProps` never projected `path`, so
  every `GetConcept` answered `Path ""`. The store's own tests read a concept
  back by what they had written for the fields they asked for — never the
  path. Fix: one word in the projection; a pin in `concepts_test.go`.
- **The seq that was an id.** The cites lane bound episodes by the engine's
  node id, and `DerivedFrom` carries **seqs**. The fixture made the two equal
  (the first episode of a fresh graph has seq 1 and id 1), so the test passed
  while every real episode missed: a fixture that mirrors the bug proves
  nothing. Fix: the lane binds by bundle and seq; `seedEpisode` plants
  bundle and seq, and `TestTheFilesLaneAndTheCitations` pins seq ≠ id, nil
  leaves the edges and an empty set empties them.
- **The bound that excluded its boundary.** A queue prefix naming one task
  whole never claimed it: the first keyset bound was exclusive where the old
  `LIKE 'prefix%'` was not. Fix: `Page.From`, the inclusive twin of `After`,
  for the first page; resumed pages keep `After`.
- **In the service, of the same family:** the fixture wrote a lease's end as
  a `datetime` where a claim stores epoch millis. The engine accepted the
  `SET`, and the predicate silently never matched — no error, a janitor that
  never fired. A test that moves a lease must write it the way the store does.

## Consequence

A green suite on a family's branch says its methods agree with its own
fixture. What a merged store needs is the *service's* suite — the callers'
— and a fixture that differs from the bug: ids and seqs unequal on purpose,
a concept read back through every field a caller reads. The root causes are
not in the fixes (one word; a parameter renamed; an inclusive bound); this
entry is where a reader of `git blame` is sent.

## Evidence

`internal/store/concepts_test.go` — `seedEpisode`,
`TestTheFilesLaneAndTheCitations`; `internal/store/wiring_additions.go` —
`Page.From`; `internal/service/derived_test.go` — `TestDerivedFromWrite`;
`TestTaskLifecycle`, `TestClaimNextReadyTask` (the whole-key prefix). Commits
on `feat/helix-wiring`: `4a68ae7` (the suite green on the graph), `0f09d59`;
merged at `0074edf`. The whole suite after them: 1 238 ran, 0 skipped, 0
failed (the gates of 2026-12-05, `1b00bea`).
