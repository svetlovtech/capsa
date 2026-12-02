# 002. Research digests stay out of the repositories (2026-12-02)

## Context

Before a line of capsa was written, the issue trackers, security advisories
and design documents of a dozen earlier memory projects were read end to
end, together with the encryption designs of four of them, read from their
sources. Four research reports came out of it. A digest of the lessons,
`docs/lessons.md`, travelled with the service into the public repository on
its first commit.

It was 233 lines that named those projects next to their star counts, their
open issues and their advisories, and said what capsa does differently. The
question on the table when the repository went public: where does such a
digest belong?

## Decision

Distilled lessons from other projects' incidents are kept outside both the
public repository and the private monorepo. What a lesson taught is written
where it is used — a rule in AGENTS.md, a comment next to the code, a line
in the threat model, a journal entry when the case is ours — as what capsa
does and why, without the clipping it came from. The digest itself is not a
document of either repository.

Rejected alternatives:

- **Keep `docs/lessons.md` in the public repository.** It is a comparison of
  named competitors at a moment in time: the star counts and the issue
  numbers are stale within weeks, a security advisory quoted in a third
  project's voice is a claim capsa cannot defend, and a reader of capsa
  learns more about twelve other projects than about this one.
- **Move it into the private monorepo.** A clipping that shaped a public
  design and that the public cannot read is the worst of both: it is cited
  nowhere, it drifts from the code it explains, and it makes the public
  reasoning incomplete by construction.
- **Publish the research as a separate document.** A fair comparison of
  other projects' designs would be worth reading; it is also a piece of
  writing that has to be maintained and defended on its own, and it is not
  what the repository is for. It can be written one day, as its own work,
  with the numbers re-measured — not carried along as a by-product.

## Consequence

The journal records capsa's own decisions and cases, not research clippings:
an entry names a lesson ("a bundle restriction applied in one branch is a
restriction a branch forgets") and the test that holds it here, and does not
quote the incident it was learned from. When a decision rests on another
project's experience, the entry says so in a sentence.

What this makes harder: a newcomer cannot retrace the research from the
repository. The trade is accepted on purpose — the cost of maintaining a
digest of other projects' state is paid forever, by everyone who reads it,
while the lesson, once distilled into a rule with a test, costs nothing.

The digest was removed from the public repository before the first release
was announced (commit `d846ad7`, "drop docs/lessons.md (internal research)").

## Evidence

- Commit `d846ad7`: the removal, in the same commit that made AGENTS.md the
  working manual.
- `SECURITY.md` and `docs/design.md` ("Decisions"): where the lessons that
  became design choices are written, as capsa's own reasoning.
- This journal: where the cases that became rules are written.
