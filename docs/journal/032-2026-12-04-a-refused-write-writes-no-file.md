# 032. A refused write writes no file: the files lane takes the write's version (2026-12-04)

## Context

A skill is a folder: its concept and its files travel in one request
(journal 014). In the port the files lane was built beside the concept's
update lane, and it took the version **the read saw** — no expected version,
no lease rule. The skills family found it while pinning a refused write: on
HelixDB v0.0.21 a write refused for a stale `expected_version` had already
replaced the files. The service's acceptance suite pinned the opposite. The
step was blocked on it at 23:30 UTC; the ruling: the family that owns the
file fixes it, and a step may fix a small defect outside its files when the
fix is the precondition of its own «Done means».

## Decision

- The files lane is guarded like the concept's update lane: `version =
  $expected_version` when the write carries one, and the lease rule of
  journal 021 (`leaseGuard`) when it carries one; neither, and the lane is as
  it was. The guard is `V AND (H OR R)`: the expected version, and then
  either the content hash is unchanged or the lease allows a changed write.
- **An unchanged skill is never refused by a lease** (the `content_hash` arm):
  nothing moves, so no holder is disturbed. A **changed** skill's files go by
  the holder's rule — refused with `ErrLeaseHeld`, the files untouched.
- An emptied set's audit row carries `[]`, as the old store wrote it — the
  engine answered `null` where a row of no files was meant.

*Rejected:* `V OR R` (the hash arm dropped) — it lets a stale write through
on an unchanged hash; `(V AND H) OR R` — it lets a stale write through on the
lease arm. Both were run against the pins and failed.

## Consequence

A write is one request whose parts stand or fall together — the promise of
journal 010 now holds for files too. One consequence to know: a retry whose
answer was lost (`upast`, unchanged, past the expected version) writes no
files, since the lane is under the expected version; it answers the stored
version as before. The rule for the queue stands as well: a step that finds
a hole outside its files closes it only when its own gate cannot pass
otherwise, with the test that pins it and a line in its report.

## Evidence

`internal/store/concepts.go` — the files lane (`filesGuard`) and its comment;
`internal/store/skill_files_test.go` —
`TestARefusedWriteLeavesAnExistingSkillsFiles` (the stale expected version),
`TestALeaseGuardsAChangedSkillsFilesNeverAnUnchangedOnes` (a lease of another
token: the same files written, a changed SKILL.md refused, the holder's own
write taken), `TestSkillFileReplaced` (the `[]` row). Commits on
`feat/helix-skills`: `4664761`, `b7fefbc`, `19840bf` (the guard); merged at
`87c5f67`. Measured: with the lane unguarded both pins fail.
