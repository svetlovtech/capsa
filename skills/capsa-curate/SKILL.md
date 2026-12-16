---
name: capsa-curate
description: Tidy a capsa bundle with a plan first — concepts without a link, two concepts on one subject, what is stale, the linter's findings — and write only what the user approves. Use when a user asks to curate, tidy or clean up a bundle («наведи порядок»), after a large import or a consolidation, or on a schedule.
---

# Curate a bundle: the plan first

A checklist of reads over the tools as they are, then one list to the user.
Nothing is written before the user answers that list. The arguments of every
tool are in [docs/mcp.md](../../docs/mcp.md) §6. A `read` token makes the
plan; `read,write` does what the user approves. Memory is stored while a
session lives, with capsa's tools ([capsa-checkpoint](../capsa-checkpoint/SKILL.md)),
never a file to import later; a draft it leaves is tidied here. Every `memory_get` of
this pass carries `inspect: true` (§6): the pass reads a bundle to judge it, and its
reads must not count as use.

Tick a box when the call answered and its answer was read.

## 1. What is there

- [ ] The review: `memory_health` with `bundle` and `review: "all"` — the pass starts from this one read, and §2 works through its answer. Take the bundle the user names; with none named, `memory_whoami` lists the ones this token may read (`bundles`), and the user is asked.
  - `hygiene`: the figures of the bundle, kept for the end of the pass (§4). `errors` above zero: `okf_lint` with `bundle` and `fix: "none"`, and its errors fixed first. A bundle that is not conformant is fixed before it is tidied.
  - `review.candidates`: the lifecycle of the bundle — a `path`, a `status`, a `version` and its `reasons`, ranked by the first reason: `stale`, `shared_title`, `superseded_loop`, `links_to_deprecated`, `island`, `dangling_link`. A candidate is identifiers and figures alone: the concept is read before it is proposed.
  - `next_cursor`: the page holds less than `review.total`. Ask again with `cursor` while the agent needs more.
  - `age_days` is the days since the concept's last write: a figure to weigh, never a verdict, and nothing is sorted by it.

## 2. What is proposed

Each candidate of the review — the answer of §1, asked once — is read by the first reason it carries:

- [ ] `stale`: `memory_get` of the concept, with `inspect: true`.
  - A proposed refresh when its subject moved on: the new facts, and the concept stored again whole.
  - A proposed deprecation when its subject is over. In doubt, ask the user.
- [ ] `shared_title`: `memory_get` of both, each with `inspect: true`.
  - The proposed merge names the concept that stays, the sections it gains from the other, and the one that is deprecated, pointing to it with `superseded_by`.
- [ ] `superseded_loop`, `links_to_deprecated`, `dangling_link`: the candidate carries no path but its own. `okf_lint` with `bundle` and that `path` names the chain, the deprecated target or the missing one in its finding's `message`.
  - A loop is broken at the concept whose `superseded_by` is wrong. A link to the deprecated is moved to its replacement, or the deprecated concept is made current again: the agent's call. A missing target is wanted by name: `memory_search` with it, `bundle` and `stale: "exclude"` — a hit takes the link's place, and with none the plan proposes a draft for what nobody has written.
- [ ] `island`: `memory_get` with `near: true` and `inspect: true` — the concept and its three nearest, with their titles. The one it belongs beside is among them, by title and path. `memory_search` with `query` (its own `title`), `bundle` and `fields: ["path", "title", "type", "score"]` only when the three say nothing of it or `near_pending` stands. A concept that stands alone is not a defect.
- [ ] The line edits: `okf_lint` with `bundle` and `fix: "dry_run"` answers in `fixes` what `fix: "apply"` would store.

## 3. The plan

One list to the user, before any write. A line is a concept's path, what
would change in it, and the tool that changes it:

| The line | The write |
| --- | --- |
| A link | `memory_edit`: a `Related` section that is not there, with `append: true`; one that is there, replaced by its text with the link. The link's text carries its verb |
| A merge | `memory_edit` of the concept that stays; then `memory_deprecate` of the other, with `superseded_by` |
| A refresh | `memory_store` of the content whole, its `stale_after` moved |
| A deprecation | `memory_deprecate`, with `superseded_by` when one concept replaces it |
| A line edit | `okf_lint` with `fix: "apply"` |

Then one question: which lines to do. A deprecation, a merge and a line edit
need a yes for the list that names them. An answer that names some lines
approves those alone.

## 4. What is written

- [ ] Each approved line, with `expected_version` from a `memory_get` read just before the write, with `inspect: true`.
  - A version conflict: `memory_get` again, inspected, the change again, at most three times; then the line is left, and the report says so.
- [ ] `okf_lint` with `fix: "apply"` only after a yes to every line edit of the dry run: the call takes the whole bundle. A yes to some alone: no `apply`; each is written to its concept by `memory_store`, whole, with that line edited.
- [ ] `memory_health` with `bundle` again: its figures beside the first ones say what the pass changed.

## 5. The report

To the user, in a short list: proposed (the lines of the plan), done (by
path), left (by path, and why: not approved, a conflict, a lease).

## 6. The reads

`memory_get` answers a concept's `reads`, and a row of `memory_list` carries them on the lists below. They are counts of use: a rare read is a question to the agent, never a deletion, and no line of the plan names a concept for its counts alone. Every `memory_get` of this pass carries `inspect: true`: the concept is answered with its reads as they stand, no opening is counted and the journal keeps no row of the call, so the lists below stay whole while the pass reads them.

| The list | `memory_list` | What it may find |
| --- | --- | --- |
| The most asked for | `"sort": "use"` | shown at the first places and opened again and again: the super-useful, the concepts to link from and to keep fresh |
| Never in an answer | `"unshown": true` | what no search reaches: missing words in the body, or a concept nobody needs |
| Shown, never opened | `"unopened": true` | what an answer offers and the agent passes over: a candidate for the irrelevant, or a title that misleads |
| The least read lately | `"sort": "last_read"` | the stale: ascending is the default, so the least read is first |

`use` weighs a direct read like one first place, and `rank_weight` is the mean place of the shows. Read them together, then read the concept (`memory_get` with `inspect: true`) before a line of the plan names it: a count says what happened, never why.

## Rules

- The plan comes first: no write before the user's answer.
- Never another holder's task: a claimed task's file is its holder's. No link into it, no merge over it, no deprecation of it.
- Never a `human-reviewed` concept: not edited, not merged, not deprecated. What it needs is a task for a person (`task_create`).
- `fix: "apply"` takes the whole bundle. One path of the dry run's `fixes` is `human-reviewed` (`memory_get` says `trust_tier`): the fixes stay unapplied, and the report says so.
- Never what the user did not approve, and nothing written to make the figures look better.
- `memory_edit` leaves the frontmatter as it is: a `stale_after` moves through `memory_store` of the whole content.
- One page a call. `has_more`, `next_cursor` and `truncated` say the pass is not whole: the report says so, and the next pass takes the rest.
- A scheduler the client has can run the pass with this skill: it writes only what the user approved before, by path and by change, and otherwise ends at the plan.
