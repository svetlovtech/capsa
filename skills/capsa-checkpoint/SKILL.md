---
name: capsa-checkpoint
description: Write where the work stands into a capsa bundle while the session lives — the concept that holds the topic first, then a task's note, and a draft for what has no place yet. Use when the user asks to checkpoint, to wrap up or to hand off, before a context compaction, or at the end of a session.
---

# Checkpoint: where the work stands, written now

A checklist of writes, in this order, each one made while the session lives:
what has a place goes there now. capsa is the store: a concept, a task and a
task's note go into it with its tools, never a file to import later. The
arguments of every tool are in [docs/mcp.md](../../docs/mcp.md) §6. A `read,write`
token is needed.

Tick a box when the write answered and its `version` or `changed` was read.

- [ ] What has a place — a concept the topic belongs to.
  - Find it: `memory_search` with `query`, `bundle` and `fields: ["path"]`; then `memory_get` with `bundle` and `path` — its `version`.
  - A section that exists: `memory_edit` with `bundle`, `path`, `section`, `content` (the section's new text) and `expected_version` (the version just read).
  - A section that is new: `memory_edit` with `bundle`, `path`, `append: true`, `section` (a heading the concept does not have) and `content`.
  - A concept that is new: `memory_store` with `bundle`, `path`, `content` (frontmatter with a `type:`) and `expected_version: 0`.
    Several that are new go in one call: the same with `items` (at most 16 of `path`, `content`, `expected_version`) — one refused item stores none.
- [ ] What has no place yet: `memory_store` with `bundle`, a `path` of its own (the day and the subject), `content` whose frontmatter carries a `type:` the bundle already uses (`Note` when it has none) and `status: draft`, and `expected_version: 0`.
  - A draft is found from its write — by its words at once, by its vector after the worker's pass — and [capsa-curate](../capsa-curate/SKILL.md) tidies it later. Nothing is left for another pass; tell the user the path.
- [ ] A task this session worked on: `task_note` with `bundle`, `path` and `text` (at most 2 000 characters) — what is done, what is next, what blocks.
  - Allowed under this token's claim, and on a task that is open. A claim another token holds refuses the note, and names the holder.
  - A task this session will not continue: `task_update` with `bundle`, `path`, `action: "release"` and `handoff` — the task is open again, and the next holder reads the handoff on its claim.
- [ ] To the user: what was written, by path; the drafts; the task whose journal has the note.

## Rules

- Never a `human-reviewed` concept: not edited, not rewritten. A change to one is a draft with the new claim and a task (`task_create`).
- Never another holder's task: no note under a claim this token does not hold, and no write over a claimed task's file.
- Never a task's body through `memory_edit` — it is refused. A task's state is its note.
- Write what a reader of the concept will need without this conversation: full sentences, a date as the day of this session, a name and not "it".
- A secret stays out of a checkpoint: every write is stored as written.
