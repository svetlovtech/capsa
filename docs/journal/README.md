# capsa journal

A chronological record of the decisions behind capsa and of the cases that
taught something: what was done, how, and what was the case. It is for the
people and the agents who come later and ask "why is it built this way" —
the design (docs/design.md) says what the system is; the journal says how it
got there, and what went wrong on the way.

An entry is written when a decision is worth re-reading: a direction taken
or rejected, a rule added after an incident, a bug whose root cause is not
obvious from the fix. A refactor that changes nothing observable, a feature
that works as designed, a dependency bump: these are commits, not entries
(rule 11 of AGENTS.md is the gate).

## Format

Every entry is one file, `NNN-YYYY-MM-DD-slug.md`, with this shape — these headings, in
this order, and plain prose in them:

```markdown
# NNN. <Title> (YYYY-MM-DD)

## Context
What the situation was, what was at stake, who asked.

## Decision
What was chosen, and the alternatives that were rejected, each with the
reason it lost.

## Consequence
What the decision makes easier, what it makes harder, what it commits us to.

## Case
For an incident: symptoms → root cause → fix → evidence. Omit the section
for a decision with no incident behind it.

## Evidence
The tests, files and commits that carry the decision or prove the fix.
```

Plain prose, no filler: a reader who was not there should be able to re-take
the decision with the same information. Each entry is at most 120 lines; a
longer one is two entries, or a page in docs/design.md that the entry points
at. Numbers are quoted exactly; a measurement that was not made is not
claimed.

## Adding an entry

1. Take the next free number — one more than the highest number in the
   index, whether its file is here yet or not. Numbers are never reused and
   never renumbered: entries are cited by number in commits, tests and
   AGENTS.md. When several branches are written in parallel, each takes its
   number when it starts and adds a placeholder row; a number that was taken
   and never merged stays taken.
2. Name the file `NNN-YYYY-MM-DD-slug.md`: the number, the date of the
   decision, a slug — the same date as in the title.
3. Add a row to the index below, in the same commit.
4. Mention the entry where a reader would look for it: a rule in AGENTS.md,
   a comment next to the code, a line in the CHANGELOG.

## Index

| NNN | Date | Title |
| --- | --- | --- |
| 001 | 2026-12-02 | [From a private experiment to capsa 0.1.0](001-2026-12-02-from-a-private-experiment.md) |
| 002 | 2026-12-02 | [Research digests stay out of the repositories](002-2026-12-02-research-digests-stay-out.md) |
| 003 | 2026-12-03 | [The MCP server on the official SDK, revision 2026-07-28](003-2026-12-03-mcp-on-the-official-sdk.md) |
| 004 | 2026-12-02 | [Tasks and skills as concepts, with a lease](004-2026-12-02-tasks-and-skills.md) |
| 005 | 2026-12-02 | [A permissive OKF linter](005-2026-12-02-okf-linter.md) |
| 006 | 2026-12-02 | [The README, the landing page and the admin console, checked against a running server](006-2026-12-02-readme-landing-admin.md) |
| 007 | 2026-12-02 | [License: why Apache-2.0 stays](007-2026-12-02-license-apache-2.0.md) |
| 008 | 2026-12-02 | [The slop audit of 2026-12-02](008-2026-12-02-slop-audit.md) |
| 009 | 2026-12-02 | [Every system gets a package](009-2026-12-02-distribution.md) |
| 010 | 2026-12-03 | [The core made correct: the write's row, the lease at write time, one section](010-2026-12-03-the-core-made-correct.md) |
| 011 | 2026-12-03 | [A landing page that demonstrates, with values from a discarded key](011-2026-12-03-a-landing-page-that-demonstrates.md) |
| 012 | 2026-12-03 | [A contract written before its code](012-2026-12-03-a-contract-before-its-code.md) |
| 013 | 2026-12-03 | [What five clean branches did to each other](013-2026-12-03-what-five-clean-branches-did-to-each-other.md) |
| 014 | 2026-12-03 | [A skill is a folder, and its files are sealed content](014-2026-12-03-a-skill-is-a-folder.md) |
| 015 | 2026-12-03 | [The configuration travels as one file](015-2026-12-03-the-configuration-travels-as-one-file.md) |
| 016 | 2026-12-03 | [The agent decides, capsa proposes; a consolidation never deprecates](016-2026-12-03-the-agent-decides-capsa-proposes.md) |
| 017 | 2026-12-03 | [What the merged rounds decided: the no-op retry, the locks, the index past 100,000](017-2026-12-03-what-the-merged-rounds-decided.md) |
| 018 | 2026-12-03 | [The plaintext mode is the main path; sealed search is not built](018-2026-12-03-the-plaintext-mode-is-the-main-path.md) |
| 019 | 2026-12-03 | [The landing page for 0.2.0: the product first, sealing last](019-2026-12-03-the-landing-page-for-0.2.0.md) |
| 020 | 2026-12-03 | [Encryption is removed: capsa stores plaintext, and `capsa decrypt` is the way out of 0.1.0](020-2026-12-03-encryption-is-removed.md) |
| 021 | 2026-12-04 | [The lease invariant's doors: one home for the guard, and the writers that carry no token](021-2026-12-04-the-lease-invariants-doors.md) |
| 022 | 2026-12-03 | [A batch splits on a timeout, down to one text; the request's time is a setting](022-2026-12-03-a-batch-splits-on-a-timeout.md) |
| 023 | 2026-12-04 | [The word search is BM25 through pg_search, an extension beside pgvector](023-2026-12-04-word-search-is-bm25-through-pg-search.md) |
| 024 | 2026-12-04 | [The reranker judges documents, not chunks](024-2026-12-04-the-reranker-judges-documents.md) |
| 025 | 2026-12-04 | [The pillars are quality, minimum effort and minimum cost](025-2026-12-04-the-pillars-are-quality-effort-and-cost.md) |
| 026 | 2026-12-04 | [The storage is HelixDB, and capsa stays in Go](026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md) |
| 027 | 2026-12-04 | [The admin console is a React application behind a login, with a Kanban board](027-2026-12-04-the-admin-console-is-react-behind-a-login-with-a-kanban.md) |
| 028 | 2026-12-04 | [OKF lies on the graph: the file is the record](028-2026-12-04-okf-lies-on-the-graph.md) |
| 029 | 2026-12-04 | [A page is a native read: what Cypher's LIMIT does not do](029-2026-12-04-a-page-is-a-native-read.md) |
| 030 | 2026-12-05 | [The store on the graph as built: one request a write, no transaction across them](030-2026-12-05-one-request-a-write-and-no-transaction-across-them.md) |
| 031 | 2026-12-05 | [What the suite found when the families met: a fixture that repeated the bug](031-2026-12-05-a-fixture-that-repeated-the-bug.md) |
| 032 | 2026-12-04 | [A refused write writes no file: the files lane takes the write's version](032-2026-12-04-a-refused-write-writes-no-file.md) |
| 033 | 2026-12-04 | [One server, one test at a time: the harness's lock and its `TestMain`](033-2026-12-04-one-server-one-test-at-a-time.md) |
| 034 | 2026-12-05 | [A long default page is slim](034-2026-12-05-a-long-default-page-is-slim.md) |
| 035 | 2026-12-05 | [A search waits for no flush: a write that records use is never awaited](035-2026-12-05-a-write-that-records-use-is-never-awaited.md) |
| 036 | 2026-12-05 | [A node without the indexed property is on no page of that index](036-2026-12-05-a-node-without-the-property-is-on-no-page-of-that-index.md) |
| 037 | 2026-12-06 | [A claim is sent again within a budget of time, not a count of sends](037-2026-12-06-a-claim-is-sent-again-within-a-budget-of-time.md) |
| 038 | 2026-12-06 | [A token carries its own tool groups, and `core` is no default](038-2026-12-06-a-token-carries-its-own-tool-groups-and-core-is-no-default.md) |
| 039 | 2026-12-06 | [The export follows the change feed: a cursor read before the files, and a delete takes a file away](039-2026-12-06-the-export-follows-the-change-feed.md) |
| 040 | 2026-12-06 | [The default model is `pplx-embed-v2`: the owner's decision, taken against the rule of a default](040-2026-12-06-the-default-model-is-pplx-embed-v2.md) |
| 041 | 2026-12-06 | [The front door tells the present: the history of 0.1.0 leaves it, and 1024 is the recommended width of the default model](041-2026-12-06-the-front-door-tells-the-present.md) |
| 042 | 2026-12-07 | [Skills leave capsa: built before anyone asked, removed whole](042-2026-12-07-skills-leave-capsa.md) |
| 043 | 2026-12-07 | [The automation's door is a versioned contract, generated from the code and held by a test](043-2026-12-07-the-automations-door-is-a-contract-generated-from-the-code.md) |
