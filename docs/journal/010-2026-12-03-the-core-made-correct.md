# 010. The core made correct: the write's row, the lease at write time, one section (2026-12-03)

## Context

Five feature branches were merged on 2026-12-02 and the owner asked for a
review of the core "as a reviewer who does not trust it": the known bugs
(listed in journal 008 and a follow-up audit) fixed with regression tests,
more found, and the service pieces the MCP layer needs — an optimistic
write, section edits, pagination, and then, mid-pass, a change feed ("MCP
must learn about updates"). The constraints: the file is the truth, content
is opened and written only in `internal/store`, every write is one path
(`UpsertConcept`), and four other agents were changing sibling worktrees.

## Decision

**A write commits with its audit row or not at all.** The first decision of
the pass was the other one — a write that happened is reported as done, a
failed row is logged — because half the writes answered with an error after
landing (a deleted bundle reported as failed) and half dropped the failure.
Then the feed arrived, and the audit log became its source: a missing row is
a change no connected agent hears about. The policy was reversed before it
was merged. `store.AuditRow` is the row every write records in its own
transaction: a concept write (with the bundle a first put creates, the
chunks and the edges — one transaction, `Repo.InTx`), an episode, a token
(a token that cannot be recorded is not minted), a bundle's creation and
deletion, an import (whole or not at all), a task transition (its status
write's row *is* the transition's row, one where there were two), and the
prune's `concept.delete` rows, in the delete's own statement. The one row
left best-effort is a lint run's summary — a note about a run whose every
change already has its row. Rejected: failing every request whose row fails
without a transaction (the write has landed; the error lies), and logging
the database's message (it quotes the row it refused).

**The expected version is checked in the write's transaction, under the row
lock, before the content hash** (`UpsertConceptIf`, `WriteOptions`):
unchanged content with a stale version is a conflict too, and a concept
that does not exist yet is a conflict that is also `ErrNotFound`. A
read-modify-write (a deprecation, an edit) is conditional on the version it
read itself when the caller names none.

**A task transition is conditional on the lease at the moment it lands**
(`ExceptLeaseOf` in the write's `WHERE`), not on a check made before it: a
holder whose lease ran out and was taken over cannot write its result over
the new claim. A claim's status write is conditional on the version the
claim read, and a claim whose write finds the task closed or changed undoes
itself. Rejected: bumping the version on every claim so the check alone
would catch it (a claim that changes no content must not invent a version).

**An edit's replace changes a section's own text; a delete takes the
subtree.** A recovered draft replaced the whole subtree on a replace: an
agent addressing `## Steps` would have lost `### Step 1` without naming it.
Sections are what the chunker says they are (`okf.SplitSections`, one
definition of a heading boundary), addressed by heading text, or by a
breadcrumb when the same text appears twice.

**`generated.at` is stamped only where capsa authors a body change** — an
edit, a task's outcome — never on a whole-file put: a put is the producer's
file, stored as written, and the draft's stamp on every put made each
identical re-put a new version (the stored file carried the stamp; the
agent's copy did not).

**The frontmatter boundary is one function** (`okf.SplitFrontmatter`):
three copies inside `okf` and two in the service read only `---\n`, so a
CRLF file parsed but could not be deprecated, claimed or completed.

**Smaller:** the query instruction follows the model (a Qwen3 embedding
model by name gets Qwen's; anything else gets none — unset gave Qwen's to
every model); the reranker's host matches on a domain boundary; final
answers from the embeddings endpoint are not retried; every result type and
input type has a snake_case JSON shape, walked by a test over the sources;
a heading keeps a trailing hash no space precedes (`## C#`); an image is no
link; `capsa lint --slug --fix` writes nothing until every fix applies and
rebuilds the edges once.

## Consequence

- A transport can no longer bypass a scope: the service checks `write` (or
  `admin`) on every mutating method, and `skills` for a Skill as before.
- Every new write path must record its row in its own transaction; the
  reflection test (`TestJSONTypesHaveASnakeCaseShape`) and the audit tests
  say when one does not.
- `PutConcept` still rebuilds the whole bundle's edges on every write (about
  95 ms per put on a thousand concepts, measured by `BenchmarkFixBundle1000`
  before the lint fix stopped doing the same per concept). Fixing it needs
  unresolved link targets stored per source — a design change, not made.

## Case

**A lint fix refused every Skill, after writing the concepts before it.**
Symptoms: `capsa lint --slug S --fix --yes` exited 1 on "writing a Skill
needs the skills scope" with the Note before the Skill at version 2, and no
`bundle.lint_fix` row (the docs agent's run). Root causes: `FixBundleAs`
stood in with a token of no scope, so the type rule refused the first Skill;
and the run wrote concept by concept before it knew they all applied. Fix:
the CLI writes as the operator (`systemToken`); the run plans every fix,
checks each concept's type against the token, and writes nothing until all
apply. Evidence: `TestFixBundleAsFixesASkill` fails with the old stand-in;
`TestFixBundleMixedBundle` (the CLI fixes both; an agent without `skills`
writes nothing); `TestFixBundleStopsWhereAWriteFails`.

**The feed's full page skipped the changes after it.** The first
`Changes` set `next` to the head of the log on every page, so page two
started past everything between. `TestChangesShowsWhatChanged` pages in
twos and found two cursors where ten were.

## Evidence

- The gate on the branch: `golangci-lint run ./...` 0 issues; `go vet` and
  `go build` clean; `go test -race -shuffle=on -count=1 -p 2 ./...` with
  `DB_PORT` set, every owned package `ok`.
- Each fix names the test that fails on the old code in its commit message.
- `BenchmarkFixBundle1000`: 95.49 s/op before the lint fix rebuilt the
  edges once (`-benchtime=2x`), 4.15 s/op after (`-benchtime=3x`).
- The lease races: `TestLeaseRace*` interleave the steps of a transition
  deterministically; with the lease guard removed from the holder's write,
  its result lands over the rival's claim and the test fails.
- The audit policy: `TestAuditFailureTakesTheWriteBack` refuses fifteen
  actions through a constraint and finds nothing stored, minted, deleted or
  imported; `TestAuditFailureOfALintRunSummaryIsLogged` is the one row that
  stands.
