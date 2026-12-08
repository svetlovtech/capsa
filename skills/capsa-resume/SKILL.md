---
name: capsa-resume
description: Find where the work stood in a capsa bundle and tell the user in a short list — what moved, what is open, what is next. Use at the start of a session in a project that has a bundle, on "continue", "where was I" or "what was there", after a context compaction, or when the user returns to a topic.
---

# Resume: where the work stood

A checklist of reads over the tools as they are. Nothing is written before the
user says which thread to take. The arguments of every tool are in
[docs/mcp.md](../../docs/mcp.md) §6.

Tick a box when the call answered and its answer was read.

- [ ] The bundle: `memory_whoami`, no arguments.
  - `bundles` lists the bundles this token may read; `all_bundles: true` when it is restricted to none.
  - Take the bundle the user names; else the one this project keeps its knowledge in; else ask, naming `bundles`.
- [ ] The work in progress: `task_list` with `bundle` — the open tasks, one page.
  - `task_list` again with `status: "in_progress"` — the claimed ones; `lease` names the `holder` and the `expires_at` of each.
  - `notes` is the count of a task's journal, `blocked_by` what it waits for, `ready` whether it can be claimed.
- [ ] What moved: `memory_changes` with `bundle` and `since` — the cursor the client kept from its last session.
  - With no cursor: `since_time`, the time the last session ended (RFC 3339, with its offset) or a day ago.
  - With neither, `bundle` alone: the answer is a baseline at the head, no changes, and its `next_cursor` is the cursor to keep.
  - A change is a path and a version: a concept the user will need is read with `memory_get`.
- [ ] What waits: `memory_inbox` with `bundle` and `limit: 1` — a poll. `remaining` is the number of the waiting episodes, `oldest_at` the time of the oldest.
- [ ] A topic the user names: `memory_search` with `query`, `bundle` and `fields: ["path", "score"]`.
  - Then `memory_get` with `bundle` and the best hit's `path`: `content`, and `neighbors`, the concepts linked to and from it.
  - Then `memory_get` of the neighbours the question is about.
- [ ] To the user, in a short list: the state of the work, what moved, what is open, what is next — then one question: which thread to take.

## Rules

- One page a call: `has_more` and `next_cursor` are not followed here. A resume is a briefing; the rest is read when a thread is taken.
- `task_claim` is not in this checklist. A thread is claimed when the user takes it; `task_claim` with `context: true` brings what the memory holds on it.
- Keep the `next_cursor` of the last `memory_changes` page: it is the next session's `since`.
- When the answers must be smaller, `memory_changes` takes a smaller `limit` first: its page is the largest answer, and the rest follows with its `next_cursor`.
- A `read` token is enough: nothing is written in a resume.
