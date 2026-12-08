# Tasks

A **task** is a unit of work an agent claims with a lease, does and closes: a
concept of `type: Task`, an ordinary OKF v0.3 concept — stored verbatim,
versioned, in plaintext like everything else — so a bundle that holds tasks
still exports 1:1 and reads the same in any other OKF consumer.

This document is the model, the service API on `main`
(`internal/service/task_*.go`), the MCP tools and the admin routes as they are
registered and wired (2026-12-03). The README's "MCP tools" table is the
user-facing version of §4, one tool per line; [mcp.md](mcp.md) is the
contract.

## 1. The model

### A task is a concept with `type: Task`

```markdown
---
type: Task
title: Deploy the release
description: One sentence on what has to happen.
status: open
x-capsa-depends-on:
- tasks/write-the-changelog
---

The body is the work: what to do, in which order, what "done" means.
```

- **The lifecycle lives in the OKF `status` field**: `open` → `in_progress`
  → `done` | `failed` | `cancelled`. §5.4 of the spec keeps the vocabulary
  open — a value outside `draft | stable | deprecated` is kept raw and is
  *not current knowledge*. That is deliberate and has a consequence agents must
  know: **tasks drop out of `memory_search` and the default `memory_list`**;
  they have a listing of their own (`task_list`). A task with no `status` is
  open (the parser reads an absent status as `stable`; for a task that is
  `open`).
- **Dependencies are an extension key**: `x-capsa-depends-on`, a list of
  concept ids, bundle-relative (§4.1: producers name their own keys
  `x-<producer>-<name>`; §12.2 defers typed relationships until the community
  agrees on one form). A leading `/`, a `#fragment` and a `.md` suffix are
  accepted and normalized. A dependency that is not an existing task of the
  bundle is refused at creation — it could never be satisfied.
- **Edges**: `okf.Bundle.Edges()` emits `depends_on` (task → the task it waits
  for) and derives `blocks` from it. Only `depends_on` is stored: a
  relationship is kept once, and the reverse is computed. `memory_get` shows
  a task's neighbours as `depends_on` edges in and out.
- **Ready** means: status `open`, every dependency `done`, and no live lease.
  Only `done` satisfies a dependency; a `failed` or `cancelled` one blocks
  its dependents until an agent replans (cancels them, or re-creates the work).
- **Cancel and reopen** (2026-12-05): `cancel` takes an `open` task to `cancelled` by any token
  with `write` — no lease is involved — and a claimed one by its holder
  alone, as a close without an outcome, the lease released with it;
  `reopen` takes `done`, `failed` or `cancelled` back to `open`, by any
  token with `write`. Each is one version with its own audit row
  (`task.cancel`, `task.reopen`), as every transition is. A reopened task
  is work again: the queue hands it out once it is ready. A reopen touches
  no lease: one left on a closed task is the janitor's hygiene (§1, "The
  janitor"), and until it is cleared another token's write is refused as
  every put's is (§3).

### The lease

Two agents race for a task; exactly one wins. A task never stays
`in_progress` because a worker died.

- The lease is seven properties of the task's own node: the claiming token's
  id (`lease_token`), a holder name (`lease_holder`), when it was claimed
  (`lease_claimed_at`), `lease_until`, and — who holds it (2026-12-05) —
  `lease_session`, `lease_harness` and `lease_machine`. All of them are
  absent when nobody holds it. None of them is content.
- **The three name who is working**, and each comes from the first source
  that names it: a remote client's headers `X-Capsa-Session`,
  `X-Capsa-Harness`, `X-Capsa-Machine` ([docs/mcp.md](mcp.md) §6); the
  environment `CAPSA_SESSION`, `CAPSA_HARNESS`, `CAPSA_MACHINE` of a stdio
  server (`capsa mcp`); the client's own name for the harness —
  `clientInfo`, as `name@version`; the entry — the admin API names
  `admin-api` (the CLI claims no task); and last the parameters `session`,
  `harness`, `machine` of `task_claim`, which fill what the transport left
  empty and never what it named. Each is an identifier — 1 to 100 characters
  of letters, digits and `. _ @ : -` — or absent on the node; a view says
  `unknown` where no source named it, and nothing is guessed. Only a
  parameter's own value is refused as invalid: a value another source gave
  outside the grammar is dropped, for the caller did not choose it. They are
  set in the claim's own request (no request more), kept by a renewal,
  removed by a takeover, and cleared with the lease by the release and the
  janitor. Measured on this host (2026-12-05): OpenCode 2.4.1 and Claude
  Code 2.0.76 send `clientInfo` and nothing of a machine. OpenCode 2.4.1
  sends its `clientInfo` in the handshake and in the `_meta` of
  `server/discover` alone, never on a `tools/call`: over HTTP its harness is
  `unknown` unless a header names it, over stdio it is the handshake's. It
  sends its session id in the `_meta` of every `tools/call`
  (`ai.opencode/sessionID`) — capsa does not read it: a harness's own key,
  not a source named here, and the owner's call.
  OpenCode's model stated its session id in 6 of 6 runs, Claude Code's in
  0 of 3 — the parameter is there for the first, and its description asks
  for a value the shell showed and nothing else.
- **The claim is one request**: its lane takes the task only if it is a Task
  in an open status and free — no lease, or one whose `lease_until` has run
  out — sets the seven properties together, and reads them back. Concurrent
  callers have exactly one winner; the others answer claimed=false and
  nothing was written for them. A lease that ran out is free.
- **The queue** (`ClaimNextTask`) reads a page of open tasks in **the
  board's order**, judges "ready" from the `depends_on` edges, and takes the
  candidates in order, one claim request each — a claim that lost a race
  moves to the next candidate. Two workers pulling at once get two different
  tasks, never the same one.
- **The board's order is the queue** (2026-12-05): `task_claim next` hands out the **lowest `rank` first** —
  what a person sees first on the board is what an agent is given first.
  A rank is an integer on the task (`rank`, under a range index): the
  file's `x-capsa-rank` when it carries one, and otherwise the instant of
  its creation — so a board nobody arranged is in creation order, the
  oldest ready first. A task written before the rank existed gets its
  creation time from a pass at the server's start (idempotent, by pages,
  no audit row: it changes no content and no transition). A tie inside a
  page is in path order; a tie on a page's boundary is not skipped (the
  next page reads from the last rank, inclusive, and drops what it showed).
  One limit: a page holds fifty, and cannot tell apart more tasks than
  that at one rank — a whole page of one rank that it showed is stepped
  past, and the tasks behind it wait for the claim's `in_progress` to take
  the first ones off the page, or for ranks of their own. `task_list` and
  the admin listing carry each task's `rank` (the listing is still in path
  order). The board sets the order through the admin API alone (§5,
  `POST …/tasks/reorder`): agents only honour it. `capsa export` writes
  every task's rank as `x-capsa-rank` — the default too — and `capsa import`
  reads it back, so the order survives a round trip through files (§6); the
  linter's `CAPSA-W004` warns on a rank that is not an integer (a write
  leaves the stored rank alone and gives its default).
- **Length**: `CAPSA_TASK_LEASE_SECONDS` (default 900). The server's clock
  decides when a lease has run out and when a new one does.
- **The claim is a version.** After the lease is taken, `status: in_progress`
  is written through the ordinary write path: one version per transition is
  the history (`create → in_progress → done`). If that write fails the lease
  is given back, so a claim leaves nothing behind.
- **Renewal** extends a *live* lease and writes no version. A lease that ran
  out is not renewed — the holder claims again like anyone else — which is
  what keeps a renewal from racing a fresh claim.
- **Who may**: renew, complete, fail, the cancel of a claimed task and
  release are the lease's token's alone. Another token gets `ErrForbidden`
  even in the same bundle. A lease
  that ran out still names its holder until someone else takes the task or
  the janitor releases it: work that is done can still be recorded.
- **The janitor** (`ReleaseExpiredTasks`) runs in the server's worker at start
  and at every `CAPSA_INDEX_INTERVAL_SECONDS`, whether or not an embeddings
  provider is configured. An `in_progress` task with no live lease — its
  worker died, or its lease ran out — goes back to `open` as a new version
  whose actor is `process:lease-janitor`, and the lease's four properties
  are gone. Two replicas may run it at once: each clear is its own guarded
  request, so a lease that became live again between the read and the clear
  is neither cleared nor returned, and a task without a lease is returned
  by every replica — the expected-version write lets one of them land.

### The journal

A note is where a worker says where it stopped. A note is a separate node
behind the task's node — label `TaskNote`, the edge `HAS_NOTE` from the
task's `Concept` — not a property of the task and not a part of its body.
**The owner's choice was open**: PLAN §3 recommended «a node behind the
task», nobody chose, so this is the default taken (2026-12-05) and the
owner may overturn it with one word.

- **A note is never OKF content**: `capsa export` writes none, `capsa
  import` prunes nothing for them, and a task's delete drops its notes in
  the same request.
- **The order of the journal is the note's own id** — monotonic, newest
  last. There is no counter and no version; time is the server's (`at`,
  epoch ms).
- **A note follows the lease** (§3): the holder of the task's lease notes
  freely; a lease of another token refuses the note; a task with no lease
  takes a note from any token.
- **A handoff is a note the release writes** (2026-12-07): a worker that
  gives a task back may say where it stopped and what is next — `handoff`
  on `task_update` with `action: release`, or on the route `tasks/release`
  — and the next holder reads it when it claims the task, first among the
  notes. The note is written in the **same request** as the release's
  version, so the release's guards are its own: a refused release — not the
  holder, a lease another token took over — leaves no version, no note and
  no row, and a retry after another token claimed the task writes over
  nothing. The audit row is the release's own (`task.release`), identifiers
  only — never the text.

## 2. The scopes rule

A task is written by any token that holds `write`; who may change a task in
progress is the lease's rule, not a scope's (§3). The rule this section held
was the Skill feature's, which left capsa on 2026-12-06; the section
number stays, since §3 is cited for the lease.

## 3. The service API

Every method takes `ctx` and the calling `*store.Token`; the bundle
restriction holds on each path (a foreign bundle reads as `ErrNoBundle`, a
write into one is `ErrForbidden`).

| Method | What |
|---|---|
| `TaskCreate(ctx, tok, slug, in TaskInput, opts ...WriteOption) (*ConceptView, error)` | A new task: `type Task`, `status open`, dependencies in `x-capsa-depends-on`. `in.Path` empty → `tasks/<slug of the title>`. `ErrExists` when the path is taken; `store.ErrNotFound` when a dependency is not a task of the bundle, or when a cited episode is not an episode of the bundle. `opts` are the write's: `DerivedFrom` cites the episodes the task came from, as on any write (2026-12-04). |
| `ClaimTask(ctx, tok, slug, path, holder string) (*ClaimedTask, error)` | Takes the lease of an open (or lease-less `in_progress`) ready task and writes `in_progress` as a new version. The lease names who is calling from the context: `WithCaller(ctx, Caller{Session, Harness, Machine})` — the transport's, the entry's — and `ClaimedTask` and `LeaseView` (`task_list`'s `lease`) answer `{holder, session, harness, machine, claimed_at, expires_at}`, `unknown` where no source named one. |
| `ClaimNextTask(ctx, tok, slug, prefix, holder string) (*ClaimedTask, error)` | The queue: one ready task in the board's order — the lowest `rank` first (§1) — under the prefix; `nil, nil` when nothing is ready. |
| `TaskContext(ctx, tok, slug, path string) (*TaskContext, error)` | What the memory holds on a task — `task_claim` with `context: true` answers it on a fresh claim, in a read of its own after the claim and never inside the claim's request (§4). `Related` is one search by the task's **title** alone — the call `memory_search` makes, `Limit` 5, `SkipRerank`, and `Query.Unlogged`: the query log holds no row of it, the claim being audited as `task.claim` — with the task itself left out; the search never answers a Task, a Task not being current knowledge, and the token's bundle restriction holds as on every read (a foreign bundle is `ErrNoBundle`, as an unknown one). `DependsOn` and `BlockedBy` are the task's dependencies as `TaskView`s. Without an embeddings provider the word search answers (`mode: fts` and the reason); a task without a title answers no concept, with the reason. It writes nothing, calls no model but the search's own embedding, and no log line and no error carries the title. |
| `FillTaskRanks(ctx) (int, error)` | The pass at the server's start: every task without a `rank` gets its creation time; idempotent, no row. Returns how many were written. |
| `RenewTask(ctx, tok, slug, path, _ string) (*ClaimedTask, error)` | Extends a live lease; no version. |
| `CompleteTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | `status done`, a new version, the lease released. |
| `FailTask(ctx, tok, slug, path, _, reason string) (*ConceptView, error)` | `status failed` with the reason under `## Outcome` in the body. |
| `ReleaseTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | An `in_progress` task goes back to `open`; the lease is released. |
| `ReleaseTaskWithHandoff(ctx, tok, slug, path, handoff string) (*ReleasedTask, error)` | The same release carrying a handoff — 1 to 2 000 characters after trimming, the bound of `task_note`; a blank one or a longer one is `ErrInvalidTask`, before anything is read or written. The status as a new version and the handoff as a note of the journal (§1) are ONE request: the lease's guard first, the version, the note's node and its edge, the audit row last. `ReleasedTask` is the `ConceptView` plus `note` (`{id, at, actor, text}`), absent without a handoff. A refused release writes no version, no note and no row. The lease is released after, as on every release. |
| `CancelTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | `status cancelled`, a new version. An `open` task, by any token with `write`; an `in_progress` one by the token that holds its lease — the lease is released after the write — and by nobody while another token holds it. Any other status: `ErrInvalidTask`. |
| `ReopenTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | From `done`, `failed` or `cancelled` to `open`, a new version, by any token with `write`. From `open` or `in_progress`: `ErrInvalidTask`. |
| `ReorderTask(ctx, tok, slug, path string, in ReorderInput) (*ReorderResult, error)` | The board's order: `in.Rank` moves the task to that rank, `in.Before` puts it before another task of the same status in that bundle — exactly one of them, else `ErrInvalidTask`. One guarded set of the property: no version, no content, an audit row `task.reorder` with identifiers and the rank. When the two neighbours leave no integer between them (or a task of the column has no rank), the column is renumbered by 10 000 in its order first — bookkeeping, no row of the feed for a renumbered task — and the row carries `renumbered: N`. A lease of another token on the task: `ErrLeaseHeld`. |
| `ListTasks(ctx, tok, slug, in TaskFilter) ([]TaskView, string, error)` | A page of tasks with `rank`, `depends_on`, `blocked_by`, `ready`, `notes` (the count of the journal) and the live lease; the cursor for the next page. `in.Status` empty is the open work (2026-12-04), a status is that one, `all` is every one. |
| `ReleaseExpiredTasks(ctx) (int, error)` | The janitor; no token — it is the process's. |

The holder of a lease is the token's name unless the caller passes one (at
most 100 characters: it is an identifier, stored like every structural property and shown in
listings). `RenewTask`, `CompleteTask`, `FailTask`, `CancelTask`, `ReleaseTask` and
`ReopenTask` accept a holder argument for symmetry with the claim and
ignore it — the token is the authority.

**The lease invariant.** *No write path changes a claimed task but its
holder's*.
The guard is the repository's (`leaseGuard`, a predicate of the write's own
lane, judged in the request that writes, on the server's clock), and every
writer passes one of two rules —
which count different things once a lease runs out:

- **A token's rule** (`WriteOptions.ExceptLeaseOf`) counts a lease of
  another token, ran out or not.
  A transition passes its token, and `PutConcept` — `memory_put`,
  `memory_deprecate`, the admin editor — passes the calling token whenever
  the file is a Task or overwrites one. While a lease of another token
  sits on the task, the write is refused with `store.ErrLeaseHeld`, naming
  the holder and until when; the holder's own put lands; a put of the same
  content changes nothing and is never refused. A lease that ran out still
  refuses another token's put until the janitor releases the task: a token
  that wants the task claims it, and a late holder never finds its work
  written over by an unclaimed put.
- **The rule without a token** (`WriteOptions.AnyLeaseRefuses`) counts
  *live* leases. A writer that carries no token of its own holds no lease,
  and cannot claim: the CLI's `capsa lint --slug --fix` leaves a claimed
  task alone, as `okf_lint` and the admin route do (2026-12-03 — it used
  to land, the guard being skipped for a token of no id), and so does
  `capsa import`: a file that differs from a task a live lease sits on is
  not written, `--prune` does not delete such a task, and the bundle's
  graph takes the stored file for it. The import counts what it left
  (`claimed_left`), names the paths on stderr, and exits 0. A lease that
  ran out does not refuse these writers: the task is free, as it is to a
  claim. (2026-12-04 — the import used to overwrite a claimed task with
  the directory's file and to prune it.)

A section edit refuses every Task (`ErrTaskBody`): the body is the work and
the outcome, not shared knowledge. An open task has no lease, so
`memory_put` with another status still works on it. The janitor is the one
writer without a token that changes a task somebody held, and it is no
door: `ExpireTaskLeases` deletes the lease that ran out — on the server's
clock — before the write, which is refused while a live lease sits on the
task.

**A note follows the same invariant**: the
holder of the task's lease notes freely; while a lease of another token
sits on the task — ran out or not — the note is refused naming the holder
and the end of the lease; a token that holds no lease notes an open task.
A note writes no version. The audit action is `task.note` with identifiers
only — the bundle, the path, the task's id, never the text — so the board
learns of a note from the change feed (`memory_changes`).

**Errors and their status.** `ErrNoBundle`, `store.ErrNotFound` → 404;
`ErrForbidden` → 403; `ErrInvalidTask`, `ErrNotATask`, `ErrTaskNotReady`,
`ErrInvalidPath` → 400;
`ErrTaskClaimed`, `ErrTaskNotClaimed`, `ErrLeaseExpired`,
`ErrVersionConflict`, `ErrExists` → 409. Over MCP they are `Error: …` text, as
every service error is.

**Views.** `TaskView` is `{path, title, status, version, depends_on[],
blocked_by[], ready, notes, lease?{holder, expires_at}}` — the two lists are always
arrays, `notes` the count of the task's journal, `lease` only when one is live. `ClaimedTask` is the `ConceptView`
(content included: that is the work) plus `holder` and `lease_expires_at`.

**Audit.** `task.create`, `task.claim`, `task.complete`, `task.fail`,
`task.cancel`, `task.release` (the janitor's too, actor
`process:lease-janitor`, detail `reason: lease_expired`), `task.reopen`
(detail `from`: the status the task comes back from). **One row per transition**: the status
write's row *is* the transition's, written in the same request as its last
entry, so the feed never shows a transition without its version. A handoff
left on a release is a note of the journal and writes no row of its own: it
rides the release's one request, under its row. A renewal
is not a transition and writes none. The detail holds identifiers and versions, never a title, a
reason or a body.

## 4. The MCP tools

Registered on `main` since 2026-12-03 (`internal/mcp/tasks.go`), over the server described in [mcp.md](mcp.md) — the contract, and the table that wins if the two ever differ. Every answer is one JSON object in `structuredContent` and as the text; a page or a view that outgrows the byte budget is cut and says so.

| tool | scope | parameters | output |
|---|---|---|---|
| `task_create` | `write` | `bundle`, `title` (required), `description?`, `path?` (default `tasks/<slug of the title>`), `depends_on?[]`, `body?`, `derived_from?[]` (1–200 episode ids the task comes from) | `{bundle, path, title, status, version}` |
| `task_list` | `read` | `bundle` (required), `status?` (default `open`: the work that waits; `in_progress`, `done`, `failed`, `cancelled` or `all`), `prefix?`, `limit?` (1–200, default 50), `cursor?` | `{tasks: TaskView[], next_cursor?}` — each task carries its `rank` (an integer: the board's order, the lowest first — the queue's order), `notes` is the count of its journal (§1), one read for the page's tasks |
| `task_claim` | `write` | `bundle` (required), and `path` (that task) or `next: true` with `prefix?` (the next ready task under it, in the board's order: the lowest `rank` first — §1); `holder?` (at most 100 characters), `session?`, `harness?`, `machine?` (identifiers of at most 100 characters: they fill what the transport left empty — §1), `context?` (default `false`: on a fresh claim, `context` beside `task` — what the memory holds on the task, below) | `{task: {bundle, path, title, status, version, content, truncated, next_offset?, content_bytes?, holder, lease_expires_at, notes?[]} \| null, renewed?, context?}` — what a worker needs, the work in a window of the byte budget; `task: null` when nothing is ready, which is not an error. `notes` is the newest notes of the journal, newest first, that fit in 1 500 bytes of the byte budget — the last one that does not fit is cut and carries `truncated: true`; absent when the task has none and on a renewal. A claim sends no request more for it: the head of the journal is read back inside the claim's own request. |
| `task_update` | `write` | `bundle`, `path`, `action`: `complete` \| `fail` \| `cancel` \| `release` \| `reopen`, `reason?` (with `fail`: stored under `## Outcome`), `handoff?` (with `release` alone: a note of the journal, 1–2 000 characters after trimming — the bound of `task_note`; with another action it is invalid and nothing is written) | `{bundle, path, status, version, note?{id, at}}`. A claimed task is closed, cancelled or released by its holder alone; `cancel` of an open task and `reopen` of a closed one (`done`, `failed`, `cancelled`) are any writer's with `write` — each a new version. |
| `task_note` | `write` | `bundle`, `path`, `text` (required; 1–2 000 characters after trimming; longer is refused) | `{bundle, path, note: {id, at}}` — a note in the task's journal (§1); the lease rule of §3 applies; the audit row is `task.note`, identifiers only |

**Renewal is a second `task_claim`.** `task_claim` with `path` on a task the token already holds calls `RenewTask`: the lease is extended, `renewed: true` is answered and no version is written — which is what keeps a renewal from racing a fresh claim (§1). So a task that outlives `CAPSA_TASK_LEASE_SECONDS` is kept by calling `task_claim` again before `lease_expires_at`; the tool's description tells the model so. One limit stays: a task that is claimed through the admin route (`POST …/tasks/claim`) is renewed through the admin route too, since the lease names the token that took it.

**The context on a claim** (2026-12-08). What a claim answers is the task's body and the newest notes of its journal — where the holders before stopped; not what the memory holds on the matter. So `task_claim` takes `context` (default `false`), and on a fresh claim that asked for it the answer carries `context` beside `task`: `related`, the concepts nearest to the task's title, and `depends_on` / `blocked_by`, its dependencies with their status and `ready`. It costs **one search of the title** — the call `memory_search` makes, by the title alone and never by the body, with no reranker; no model is called but the search's own embedding, and the query log holds no row of it. `related` is a way in, not the answer: no `text`, no `heading` — `memory_get` brings those. The block is fitted to 2 000 bytes of the byte budget (`related` whole first, then the lists cut from their end) and says `truncated: true` when it cut. A renewal answers no context, as it answers no notes; `next: true` answers the claimed task's; a context that could not be read is answered as one that says so (`fallback_reason`), the claim standing. The read is `TaskContext` (§3); the other tasks near the matter are not in it.

A description says what a tool does *not* do (AGENTS.md §4). For these:
`task_create` does not claim the task; `task_claim` with `next` returns no
error when nothing is ready; `task_update` closes, cancels or releases a claimed task for its
holder alone, and cancels an open one or reopens a closed one for any writer. `task_claim` tells the agent
the lease length and that it must renew or finish before `lease_expires_at`.

`memory_put` stays behind `write`. The error text is the whole of that wiring.

## 5. The admin routes

Wired on `main` (`internal/api/tasks.go`), behind the admin scope, with the
admin token's bundle restriction as for concepts: a read goes through the
service (a foreign bundle answers 404 like an unknown one), a write starts
with `existingBundle` (404 for an unknown bundle — the admin API never
creates one — 403 for one outside a restricted token's list) and is audited
as `admin:<token name>`. The routes answer the shapes the tools answer.

```
GET  /api/admin/bundles/{slug}/lint                          → LintReport
POST /api/admin/bundles/{slug}/lint/fix    {"apply": false} → {LintReport, fixes[]}; apply stores the fixes
GET  /api/admin/bundles/{slug}/tasks?status=&prefix=&limit=&cursor= → {tasks, next_cursor}
POST /api/admin/bundles/{slug}/tasks       {title, description?, path?, depends_on?[], body?} → the task
POST /api/admin/bundles/{slug}/tasks/claim         {"path"}                  → the claimed task, with its lease
POST /api/admin/bundles/{slug}/tasks/claim-next     {"prefix?", "holder?"}   → {task: … | null}
POST /api/admin/bundles/{slug}/tasks/renew          {"path"}                  → the task with the extended lease
POST /api/admin/bundles/{slug}/tasks/complete       {"path"}                  → the task
POST /api/admin/bundles/{slug}/tasks/fail           {"path", "reason?"}      → the task
POST /api/admin/bundles/{slug}/tasks/release        {"path", "handoff?"}      → the task, with note{id, at} when a handoff was left (the same on /api/v1)
POST /api/admin/bundles/{slug}/tasks/cancel          {"path"}                  → the task
POST /api/admin/bundles/{slug}/tasks/reopen          {"path"}                  → the task
POST /api/admin/bundles/{slug}/tasks/reorder  {"path", "rank"} | {"path", "before": path} → {rank, renumbered}; another token's lease is 409
GET  /api/admin/bundles/{slug}/tasks/notes   ?path&limit&before         → {notes[{id, at, actor, text}], next_before?}: newest first, a keyset page on id, 50 a page
POST /api/admin/bundles/{slug}/tasks/notes   {"path", "text"}           → 201 {bundle, path, note{id, at}}; another token's lease is 409
```

A transition names its action in the path and the task in the body: Go's
`ServeMux` cannot follow a `{...}` wildcard with a literal, so a task's path
cannot be followed by `/claim`. `cancel` and `reopen` are the board's two
transitions:
an open task is cancelled and a closed one reopened by any admin token, a
claimed one by the token that holds it (another's: 403, the holder named).
`respond` maps the service's errors: the
invalid ones and `ErrNotATask`, `ErrTaskNotReady` to 400;
`ErrExists`, `ErrTaskClaimed`, `ErrTaskNotClaimed`, `ErrLeaseExpired` and
`ErrVersionConflict` to 409.

The reorder route is how the board sets the order the agents' queue
follows — and the only door: no tool of an agent moves a task. `rank` is an
absolute place, `before` names a task of the same status in that bundle
(exactly one of them: 400 otherwise; a task outside the column: 400). The
reorder is one guarded set of the property: **no version is written and no
content is read**, so it is never a conflict for a writer holding an older
`version`. When the neighbours leave no integer between them, or a task of
the column has no rank, the column is renumbered by 10 000 in its current
order in the same call — bookkeeping, as the fill at the start: no row for a
renumbered task, and `renumbered` in the answer is their count. The row
`task.reorder` carries the task's id, the path and the rank. While a lease of
another token sits on the task the reorder is refused with 409, the holder
named; the holder's own passes.

The notes routes are the task's journal (§1) as the admin sees it: `path`
is required (400), an unknown bundle or task answers 404, and the GET page
runs newest first on the note's `id` with `next_before` absent on the last
page. A note refused by another token's lease answers 409. Notes are never
OKF content: `capsa export` writes none and `capsa import` prunes nothing
for them; a task's delete drops its notes in the same request.

## 6. The CLI

- On `main`: `capsa token create --scopes read,write,admin`; `CAPSA_TASK_LEASE_SECONDS` in `.env.example`, the README and the setup skill; `capsa lint` checks a Task's status, dependencies and rank (`CAPSA-W002`…`CAPSA-W004` of [lint.md](lint.md); `CAPSA-W004` warns on an `x-capsa-rank` that is not an integer). `capsa export` writes a Task's rank as `x-capsa-rank` — on every task, also one whose rank is the default — and `capsa import` reads it back, so the board's order survives a round trip through files. A file written without the key gains the line the first time it is exported — an import of that export writes the task once more, its version moving and its rank kept; from then on the round trip changes nothing.
- The CLI's fixer writes as the process (`systemToken`: every scope), and nothing is written until every fix is known to apply. For a claimed task it is under the same rule as `okf_lint` with `fix: apply` and the admin lint route: a fix that would change it is refused with the holder named, the fixes before it stand, and the run stops there (exit 1), until the task is free. Until 2026-12-03 the CLI was a hole in the invariant — its token has no id, and the guard was skipped for it — closed in `writeConcept`: a writer with no token holds no lease, so a live lease refuses its write.
- `capsa import` is under the same rule. It used to write through `UpsertConcept` with no guard, so a changed task file overwrote a claimed task and `--prune` deleted one. Now a file that differs from a task a live lease sits on is not written (the guard is the write's own, `AnyLeaseRefuses`, on every file), `--prune` keeps the task (`DeleteConceptsNotIn` looks at the lease in its own request and says how many it kept), and the graph takes the stored file for it (`ListHeldTasks`, the relink that follows the stored file). The stats carry `claimed_left`, stderr names the paths, and the import exits 0. An expired lease is written; an unchanged file is the no-op it always was (2026-12-04).
