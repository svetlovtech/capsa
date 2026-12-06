# Tasks and skills

Two concept types the domain layer gives a meaning to: a **task** is a unit of
work an agent claims with a lease, does and closes; a **skill** is the
instruction text an agent follows, written only by a token that holds a
separate scope. Both are ordinary OKF v0.3 concepts — stored verbatim,
versioned, in plaintext like everything else — so a bundle that holds them still
exports 1:1 and reads the same in any other OKF consumer.

This document is the model, the scopes rule, the service API on `main`
(`internal/service/tasks.go`, `skills.go`), the MCP tools and the admin
routes as they are registered and wired (2026-12-03). The README's "MCP
tools" table is the user-facing version of §4, one tool per line;
[mcp.md](mcp.md) is the contract.

A skill is a folder: `<name>/SKILL.md` and the files it needs (UTF-8 text,
at most 64 KiB a file and 64 files a skill; binary assets in a later release),
stored as skill files of the Skill concept — a content property like every
other, in plaintext — and written in the concept's own request with it. `capsa import --dir
<skills-root> --slug SLUG --skills` and `capsa export --slug SLUG --dir DIR
--skills` are its CLI; [skills.md](skills.md) is its reference page.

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
- **Cancel and reopen** ([journal 027](journal/027-2026-12-04-the-admin-console-is-react-behind-a-login-with-a-kanban.md),
  2026-12-05): `cancel` takes an `open` task to `cancelled` by any token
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
- **The board's order is the queue** ([journal 027](journal/027-2026-12-04-the-admin-console-is-react-behind-a-login-with-a-kanban.md),
  2026-12-05): `task_claim next` hands out the **lowest `rank` first** —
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

### A skill is a concept with `type: Skill`

```markdown
---
type: Skill
name: deploy
title: deploy
description: How to deploy — when a release has to go out.
---

The body is the instruction text an agent follows.
```

- `name` is 1..64 characters of `[a-z0-9-]` — the Agent Skills grammar, and
  one that is safe as a path segment — and unique inside the bundle.
  `description` is one sentence: when to use it. `title` is the name.
- **A skill's name is its address**: `skill_put` stores it under
  `skills/<name>`. A skill imported under another path (a directory of Agent
  Skills, `<name>/SKILL.md`) is found by its frontmatter `name`, and its name
  is taken. This is what makes "compatible in spirit with `SKILL.md`" true:
  the two frontmatter keys are the same, so a skills directory can be wrapped
  in later.
- A skill is current knowledge (`status` is absent, so `stable`): agents find
  it through `memory_search`, and `memory_list` shows it. A deprecated skill
  leaves `skill_list` and stays readable.
- **A skill is a folder.** `<name>/SKILL.md` and the files it needs travel
  together: the files are stored with the skill concept like every
  content property, so a directory of Agent Skills comes in whole —
  `capsa import --skills` — and goes back out as the same folders
  (`capsa export --skills`). `skill_put` takes `files`, `skill_get` takes
  `file` (the limits and the flag names are [skills.md](skills.md)'s). The
  concept and its files are one request: a refused file changes nothing.
- An update keeps the keys `skill_put` does not know (§4.1: a producer keeps
  what it did not change) and rewrites the description and the body.

## 2. The scopes rule

| scope | reads | writes |
|---|---|---|
| `read` | everything, skills and tasks included | — |
| `write` | everything | every concept **but** a Skill; task transitions |
| `skills` | everything | Skill concepts only |
| `admin` | everything | the admin API; **does not imply `skills`** |

An agent must not be able to rewrite the skills it runs under. So writing a
`type: Skill` concept — `skill_put`, `memory_put` of a Skill, deprecating one
— needs the `skills` scope, which `write` does not imply and `admin` does not
either. And `skills` alone grants nothing else: a token that carries it
without `write` cannot put a Playbook or create a task. The rule is enforced
in `service.PutConcept`, so every path that writes a concept goes through it.

The transports keep checking `write` as they do today; the service checks the
type rule. The `read` scope is checked at the transports only (unchanged).

## 3. The service API

Every method takes `ctx` and the calling `*store.Token`; the bundle
restriction holds on each path (a foreign bundle reads as `ErrNoBundle`, a
write into one is `ErrForbidden`).

| Method | What |
|---|---|
| `TaskCreate(ctx, tok, slug, in TaskInput, opts ...WriteOption) (*ConceptView, error)` | A new task: `type Task`, `status open`, dependencies in `x-capsa-depends-on`. `in.Path` empty → `tasks/<slug of the title>`. `ErrExists` when the path is taken; `store.ErrNotFound` when a dependency is not a task of the bundle, or when a cited episode is not an episode of the bundle. `opts` are the write's: `DerivedFrom` cites the episodes the task came from, as on any write (2026-12-04). |
| `ClaimTask(ctx, tok, slug, path, holder string) (*ClaimedTask, error)` | Takes the lease of an open (or lease-less `in_progress`) ready task and writes `in_progress` as a new version. The lease names who is calling from the context: `WithCaller(ctx, Caller{Session, Harness, Machine})` — the transport's, the entry's — and `ClaimedTask` and `LeaseView` (`task_list`'s `lease`) answer `{holder, session, harness, machine, claimed_at, expires_at}`, `unknown` where no source named one. |
| `ClaimNextTask(ctx, tok, slug, prefix, holder string) (*ClaimedTask, error)` | The queue: one ready task in the board's order — the lowest `rank` first (§1) — under the prefix; `nil, nil` when nothing is ready. |
| `FillTaskRanks(ctx) (int, error)` | The pass at the server's start: every task without a `rank` gets its creation time; idempotent, no row. Returns how many were written. |
| `RenewTask(ctx, tok, slug, path, _ string) (*ClaimedTask, error)` | Extends a live lease; no version. |
| `CompleteTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | `status done`, a new version, the lease released. |
| `FailTask(ctx, tok, slug, path, _, reason string) (*ConceptView, error)` | `status failed` with the reason under `## Outcome` in the body. |
| `ReleaseTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | An `in_progress` task goes back to `open`; the lease is released. |
| `CancelTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | `status cancelled`, a new version. An `open` task, by any token with `write`; an `in_progress` one by the token that holds its lease — the lease is released after the write — and by nobody while another token holds it. Any other status: `ErrInvalidTask`. |
| `ReopenTask(ctx, tok, slug, path, _ string) (*ConceptView, error)` | From `done`, `failed` or `cancelled` to `open`, a new version, by any token with `write`. From `open` or `in_progress`: `ErrInvalidTask`. |
| `ReorderTask(ctx, tok, slug, path string, in ReorderInput) (*ReorderResult, error)` | The board's order: `in.Rank` moves the task to that rank, `in.Before` puts it before another task of the same status in that bundle — exactly one of them, else `ErrInvalidTask`. One guarded set of the property: no version, no content, an audit row `task.reorder` with identifiers and the rank. When the two neighbours leave no integer between them (or a task of the column has no rank), the column is renumbered by 10 000 in its order first — bookkeeping, no row of the feed for a renumbered task — and the row carries `renumbered: N`. A lease of another token on the task: `ErrLeaseHeld`. |
| `ListTasks(ctx, tok, slug, in TaskFilter) ([]TaskView, string, error)` | A page of tasks with `rank`, `depends_on`, `blocked_by`, `ready`, `notes` (the count of the journal) and the live lease; the cursor for the next page. `in.Status` empty is the open work (2026-12-04), a status is that one, `all` is every one. |
| `ReleaseExpiredTasks(ctx) (int, error)` | The janitor; no token — it is the process's. |
| `ListSkills(ctx, tok, slug) ([]SkillSummary, error)` | The current skills, by name. |
| `GetSkill(ctx, tok, slug, name string) (*ConceptView, error)` | By name, or by path. |
| `PutSkill(ctx, tok, slug, name, description, body string, expectedVersion int, opts ...WriteOption) (*ConceptView, bool, error)` | Creates or updates under `skills/<name>`. `expectedVersion` means what it means everywhere: absent (0) is no check, `MustNotExist()` is create-only — refused when the skill is already there — and another value must match (`ErrVersionConflict`). An update keeps the keys `PutSkill` does not know. The bool is `created`. |
| `PutSkillWithFiles(ctx, tok, slug, name, description, body string, files []SkillFileInput, expectedVersion int, opts ...WriteOption) (*ConceptView, bool, error)` | `PutSkill` with the skill's files as the whole set (`skill_files.go`): every file checked before anything is written, and the concept, its chunks, the edges, the files and their audit rows in **one request**, committed whole. A bad file refuses the whole write and the concept does not change. |
| `DeprecateSkill(ctx, tok, slug, name, supersededBy string) (*ConceptView, error)` | `DeprecateConcept` on the skill; needs `skills`. |

The holder of a lease is the token's name unless the caller passes one (at
most 100 characters: it is an identifier, stored like every structural property and shown in
listings). `RenewTask`, `CompleteTask`, `FailTask`, `CancelTask`, `ReleaseTask` and
`ReopenTask` accept a holder argument for symmetry with the claim and
ignore it — the token is the authority.

**The lease invariant.** *No write path changes a claimed task but its
holder's* ([journal 021](journal/021-2026-12-04-the-lease-invariants-doors.md)).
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

**A note follows the same invariant**
([journal 021](journal/021-2026-12-04-the-lease-invariants-doors.md)): the
holder of the task's lease notes freely; while a lease of another token
sits on the task — ran out or not — the note is refused naming the holder
and the end of the lease; a token that holds no lease notes an open task.
A note writes no version. The audit action is `task.note` with identifiers
only — the bundle, the path, the task's id, never the text — so the board
learns of a note from the change feed (`memory_changes`).

**Errors and their status.** `ErrNoBundle`, `store.ErrNotFound` → 404;
`ErrForbidden` → 403; `ErrInvalidTask`, `ErrNotATask`, `ErrTaskNotReady`,
`ErrInvalidSkill`, `ErrNotASkill`, `ErrInvalidPath` → 400;
`ErrTaskClaimed`, `ErrTaskNotClaimed`, `ErrLeaseExpired`,
`ErrVersionConflict`, `ErrExists` → 409. Over MCP they are `Error: …` text, as
every service error is.

**Views.** `TaskView` is `{path, title, status, version, depends_on[],
blocked_by[], ready, notes, lease?{holder, expires_at}}` — the two lists are always
arrays, `notes` the count of the task's journal, `lease` only when one is live. `ClaimedTask` is the `ConceptView`
(content included: that is the work) plus `holder` and `lease_expires_at`.
`SkillSummary` is `{path, name, description, version, updated_at}`.

**Audit.** `task.create`, `task.claim`, `task.complete`, `task.fail`,
`task.cancel`, `task.release` (the janitor's too, actor
`process:lease-janitor`, detail `reason: lease_expired`), `task.reopen`
(detail `from`: the status the task comes back from) and `skill.put`. **One row per transition**: the status
write's row *is* the transition's, written in the same request as its last
entry, so the feed never shows a transition without its version. A renewal
is not a transition and writes none. The detail holds identifiers and versions, never a title, a
reason or a body.

## 4. The MCP tools

Registered on `main` since 2026-12-03 (`internal/mcp/tasks.go`, `skills.go`), over the server described in [mcp.md](mcp.md) — the contract, and the table that wins if the two ever differ. Every answer is one JSON object in `structuredContent` and as the text; a page or a view that outgrows the byte budget is cut and says so.

| tool | scope | parameters | output |
|---|---|---|---|
| `task_create` | `write` | `bundle`, `title` (required), `description?`, `path?` (default `tasks/<slug of the title>`), `depends_on?[]`, `body?`, `derived_from?[]` (1–200 episode ids the task comes from) | `{bundle, path, title, status, version}` |
| `task_list` | `read` | `bundle` (required), `status?` (default `open`: the work that waits; `in_progress`, `done`, `failed`, `cancelled` or `all`), `prefix?`, `limit?` (1–200, default 50), `cursor?` | `{tasks: TaskView[], next_cursor?}` — each task carries its `rank` (an integer: the board's order, the lowest first — the queue's order), `notes` is the count of its journal (§1), one read for the page's tasks |
| `task_claim` | `write` | `bundle` (required), and `path` (that task) or `next: true` with `prefix?` (the next ready task under it, in the board's order: the lowest `rank` first — §1); `holder?` (at most 100 characters), `session?`, `harness?`, `machine?` (identifiers of at most 100 characters: they fill what the transport left empty — §1) | `{task: {bundle, path, title, status, version, content, truncated, next_offset?, content_bytes?, holder, lease_expires_at, notes?[]} \| null, renewed?}` — what a worker needs, the work in a window of the byte budget; `task: null` when nothing is ready, which is not an error. `notes` is the newest notes of the journal, newest first, that fit in 1 500 bytes of the byte budget — the last one that does not fit is cut and carries `truncated: true`; absent when the task has none and on a renewal. A claim sends no request more for it: the head of the journal is read back inside the claim's own request. |
| `task_update` | `write` | `bundle`, `path`, `action`: `complete` \| `fail` \| `cancel` \| `release` \| `reopen`, `reason?` (with `fail`: stored under `## Outcome`) | `{bundle, path, status, version}`. A claimed task is closed, cancelled or released by its holder alone; `cancel` of an open task and `reopen` of a closed one (`done`, `failed`, `cancelled`) are any writer's with `write` — each a new version. |
| `task_note` | `write` | `bundle`, `path`, `text` (required; 1–2 000 characters after trimming; longer is refused) | `{bundle, path, note: {id, at}}` — a note in the task's journal (§1); the lease rule of §3 applies; the audit row is `task.note`, identifiers only |
| `skill_list` | `read` | `bundle` (required) | `{skills: SkillSummary[], truncated?, skills_total?}`, in name order; a deprecated skill is left out |
| `skill_get` | `read` | `bundle`, `name` (required; a concept id works for a skill stored under another path), `file`, `offset`, `limit` | the skill as a concept (the shape of `memory_get`): `content` is its file, and `files: [{path, media_type, size, sha256}]` its other files; with `file`, `content` is that file's text, windowed, and `file: {path, media_type, size, sha256}` names it |
| `skill_put` | `skills` | `bundle`, `name` (`^[a-z0-9-]{1,64}$`), `description`, `body` (required), `files?[]: {path, content}` (the whole set of the skill's files: omitted leaves them, `[]` removes them), `expected_version?` (absent: no check; `0`: the skill must not exist; `n`: must match) | `{bundle, path, name, version, created, files}` — the concept and its files in one request |
| `skill_deprecate` | `skills` | `bundle`, `name` (required), `superseded_by?` | `{bundle, path, status, superseded_by, version}` |

**Renewal is a second `task_claim`.** `task_claim` with `path` on a task the token already holds calls `RenewTask`: the lease is extended, `renewed: true` is answered and no version is written — which is what keeps a renewal from racing a fresh claim (§1). So a task that outlives `CAPSA_TASK_LEASE_SECONDS` is kept by calling `task_claim` again before `lease_expires_at`; the tool's description tells the model so. One limit stays: a task that is claimed through the admin route (`POST …/tasks/claim`) is renewed through the admin route too, since the lease names the token that took it.

A description says what a tool does *not* do (AGENTS.md §4). For these:
`task_create` does not claim the task; `task_claim` with `next` returns no
error when nothing is ready; `memory_put` of a Skill needs the `skills` scope
and is refused with `write` alone; `skill_put` is refused when
`expected_version` is not the stored version, and `0` means the skill must not
exist yet; `task_update` closes, cancels or releases a claimed task for its
holder alone, and cancels an open one or reopens a closed one for any writer. `task_claim` tells the agent
the lease length and that it must renew or finish before `lease_expires_at`.

`memory_put` stays behind `write`; the service refuses a Skill from a token
without `skills`. The error text is the whole of that wiring.

## 5. The admin routes

Wired on `main` (`internal/api/admin.go`), behind the admin scope, with the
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
POST /api/admin/bundles/{slug}/tasks/release        {"path"}                  → the task
POST /api/admin/bundles/{slug}/tasks/cancel          {"path"}                  → the task
POST /api/admin/bundles/{slug}/tasks/reopen          {"path"}                  → the task
POST /api/admin/bundles/{slug}/tasks/reorder  {"path", "rank"} | {"path", "before": path} → {rank, renumbered}; another token's lease is 409
GET  /api/admin/bundles/{slug}/tasks/notes   ?path&limit&before         → {notes[{id, at, actor, text}], next_before?}: newest first, a keyset page on id, 50 a page
POST /api/admin/bundles/{slug}/tasks/notes   {"path", "text"}           → 201 {bundle, path, note{id, at}}; another token's lease is 409
GET  /api/admin/bundles/{slug}/skills                          → {skills}
GET  /api/admin/bundles/{slug}/skills/{name...}                → the skill
PUT  /api/admin/bundles/{slug}/skills/{name...}     {"description", "body", "expected_version?"} → the skill
POST /api/admin/bundles/{slug}/skills/deprecate     {"name", "superseded_by?"} → the skill
```

A transition names its action in the path and the task in the body: Go's
`ServeMux` cannot follow a `{...}` wildcard with a literal, so a task's path
cannot be followed by `/claim`. `cancel` and `reopen` are the board's two
transitions ([journal 027](journal/027-2026-12-04-the-admin-console-is-react-behind-a-login-with-a-kanban.md)):
an open task is cancelled and a closed one reopened by any admin token, a
claimed one by the token that holds it (another's: 403, the holder named).
`respond` maps the service's errors: the
invalid ones and `ErrNotATask`, `ErrNotASkill`, `ErrTaskNotReady` to 400;
`ErrExists`, `ErrTaskClaimed`, `ErrTaskNotClaimed`, `ErrLeaseExpired` and
`ErrVersionConflict` to 409. `skill_put` through the admin API needs an
admin token that also carries `skills`: `admin` does not imply it.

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

- On `main`: `capsa token create --scopes read,write,skills` — the `skills` scope is accepted and named in the help; `CAPSA_TASK_LEASE_SECONDS` in `.env.example`, the README and the setup skill; `capsa lint` checks a Task's status and dependencies and a Skill's name and description (`CAPSA-E001`, `CAPSA-W001`…`CAPSA-W004` of [lint.md](lint.md); `CAPSA-W004` warns on an `x-capsa-rank` that is not an integer). `capsa export` writes a Task's rank as `x-capsa-rank` — on every task, also one whose rank is the default — and `capsa import` reads it back, so the board's order survives a round trip through files. A file written without the key gains the line the first time it is exported — an import of that export writes the task once more, its version moving and its rank kept; from then on the round trip changes nothing.
- `capsa import --dir <skills-root> --slug SLUG --skills` (`-k`) wraps a directory of Agent Skills (`<name>/SKILL.md` and its files) into Skill concepts under `skills/<name>`, the files with them, one request a skill — the import is not atomic: a run that fails leaves what it wrote, its row says `complete: false`, and the same command finishes the work; `capsa export --slug SLUG --dir DIR --skills` writes the folders back, byte for byte, into an empty directory — a non-empty one is refused without `--yes` ([skills.md](skills.md)). Such a directory imported as a plain bundle also lists and reads correctly (`skill_list` shows `legacy/SKILL` as the name `legacy`); the files come only with `--skills`.
- The CLI's fixer writes as the process (`systemToken`: every scope, and a Skill is fixed again), and nothing is written until every fix is known to apply. For a claimed task it is under the same rule as `okf_lint` with `fix: apply` and the admin lint route: a fix that would change it is refused with the holder named, the fixes before it stand, and the run stops there (exit 1), until the task is free. Until 2026-12-03 the CLI was a hole in the invariant — its token has no id, and the guard was skipped for it — closed in `writeConcept`: a writer with no token holds no lease, so a live lease refuses its write.
- `capsa import` is under the same rule. It used to write through `UpsertConcept` with no guard, so a changed task file overwrote a claimed task and `--prune` deleted one. Now a file that differs from a task a live lease sits on is not written (the guard is the write's own, `AnyLeaseRefuses`, on every file), `--prune` keeps the task (`DeleteConceptsNotIn` looks at the lease in its own request and says how many it kept), and the graph takes the stored file for it (`ListHeldTasks`, the relink that follows the stored file). The stats carry `claimed_left`, stderr names the paths, and the import exits 0. An expired lease is written; an unchanged file is the no-op it always was (2026-12-04).
