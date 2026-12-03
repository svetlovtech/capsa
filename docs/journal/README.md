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

Every entry is one file, `NNN-slug.md`, with this shape — these headings, in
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

1. Take the next free number — one more than the highest file here. Numbers
   are never reused and never renumbered: entries are cited by number in
   commits, tests and AGENTS.md. When several branches are written in
   parallel, each takes its number when it starts, and a number that was
   taken and never merged stays taken.
2. Name the file `NNN-slug.md`: the number, a hyphen, the date is in the
   title — the date is the day of the decision, not of the merge.
3. Add a row to the index below, in the same commit.
4. Mention the entry where a reader would look for it: a rule in AGENTS.md,
   a comment next to the code, a line in the CHANGELOG.

The entries 003–006 were reserved on 2026-12-02 by the four branches that
were written in parallel with this journal (memory_edit, the MCP revision,
the OKF linter, the tasks). They are not here yet; their numbers are theirs.

## Index

| NNN | Date | Title |
| --- | --- | --- |
| 001 | 2026-12-02 | [From a private experiment to capsa 0.1.0](001-2026-12-02-from-a-private-experiment.md) |
| 002 | 2026-12-02 | [Research digests stay out of the repositories](002-2026-12-02-research-digests-stay-out.md) |
| 007 | 2026-12-02 | [License: why Apache-2.0 stays](007-2026-12-02-license-apache-2.0.md) |
| 008 | 2026-12-02 | [The slop audit of 2026-12-02](008-2026-12-02-slop-audit.md) |
