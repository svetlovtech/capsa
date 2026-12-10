# Tasks

A task is a unit of work an agent claims with a lease, does and closes: a
concept of `type: Task`, versioned like every concept, so a bundle that holds
tasks exports as it is. The tools' contract is [mcp.md](mcp.md).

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

| Rule | |
| --- | --- |
| Lifecycle | In the OKF `status` field: `open` → `in_progress` → `done` \| `failed` \| `cancelled`. A task with no `status` is open. |
| Not current knowledge | A task's status is outside `draft \| stable \| deprecated`: `memory_search` and the default `memory_list` never show it; `task_list` does. |
| Dependencies | `x-capsa-depends-on`, a list of bundle-relative concept ids; a leading `/`, a `#fragment` and a `.md` suffix are normalised. A dependency that is not a task of the bundle is refused at creation. |
| Edges | `depends_on` alone is stored; `blocks` is computed from it. `memory_get` shows both. |
| The journal | Its entries are concepts behind the task's `HAS_NOTE` edge ([the journal](#the-journal)). |
| Ready | Status `open`, every dependency `done`, no live lease. Only `done` satisfies a dependency: a `failed` or `cancelled` one blocks its dependents until an agent replans. |
| Cancel | An `open` task, by any token with `write`, no lease involved; a claimed one by its holder alone, the lease released with it. |
| Reopen | `done`, `failed` or `cancelled` back to `open`, by any token with `write`. A reopened task is work again; the reopen touches no lease. |

### The lease

Two agents race for a task; exactly one wins, and a task never stays
`in_progress` because a worker died.

| Rule | |
| --- | --- |
| The properties | Seven, on the task's own node: `lease_token`, `lease_holder`, `lease_claimed_at`, `lease_until`, `lease_session`, `lease_harness`, `lease_machine`. All absent when nobody holds it; none is content. |
| Who is working | `session`, `harness` and `machine` come from the first source that names one: the headers `X-Capsa-Session`, `X-Capsa-Harness`, `X-Capsa-Machine` of a remote client; the environment `CAPSA_SESSION`, `CAPSA_HARNESS`, `CAPSA_MACHINE` of `capsa mcp`; the client's `clientInfo`; `admin-api`; last the parameters of `task_claim`, which fill what the transport left empty. Each is 1 to 100 characters of letters, digits and `. _ @ : -`, or absent; a view says `unknown`. Only a parameter's own value is refused as invalid. |
| The claim | One request. It takes a task that is open and free — no lease, or one whose `lease_until` has run out — sets the seven properties together and reads them back. Exactly one of concurrent callers wins; the others answer `claimed: false` and nothing is written for them. |
| The queue | `ClaimNextTask` reads open tasks in the board's order, judges ready from the `depends_on` edges and claims the candidates in turn. Two workers pulling at once get two different tasks. |
| The order | The lowest `rank` first. A rank is the file's `x-capsa-rank`, else the instant of the task's creation; a tie is in path order. The board sets it through the admin API alone (§5); `capsa export` writes it as `x-capsa-rank` and `capsa import` reads it back. A page holds fifty tasks. |
| The length | `CAPSA_TASK_LEASE_SECONDS`, 900 by default. The server's clock decides when a lease has run out. |
| A version | After the lease is taken, `status: in_progress` is written through the ordinary write path. If that write fails the lease is given back. |
| Renewal | Extends a live lease and writes no version. A lease that ran out is not renewed: its holder claims again like anyone else. |
| Who may | Renew, complete, fail, cancel a claimed task and release are the lease's token's alone; another token gets `ErrForbidden`, in the same bundle too. A lease that ran out still names its holder until another token takes the task or the janitor releases it. |
| The janitor | `ReleaseExpiredTasks` runs at the server's start and at every `CAPSA_INDEX_INTERVAL_SECONDS`. An `in_progress` task with no live lease goes back to `open` as a new version whose actor is `process:lease-janitor`; the lease's properties are gone. Two replicas may run it at once: each clear is its own guarded request. |

### The journal

An entry of the journal is a concept, and a note is a node behind the task.

An entry is a concept of `type: TaskEntry` at a path of its own under the task. Its frontmatter names the task
in `x-capsa-task`, and the edge `HAS_NOTE` goes from the task to the entry.

| Rule | |
| --- | --- |
| The type | `TaskEntry` is a name of capsa's own: `task_create` refuses it as the type of a task and as a dependency. A value of `x-capsa-task` that names no task of the bundle is `CAPSA-W009`; the manifest never maps the key. |
| The path | `<the task's path without .md>/<26 characters>.md`, a ULID of the write: unique under parallel writers, ordered by time. |
| The edge | Made in the write of the entry, by an import and by the relink pass, where `x-capsa-depends-on` makes `depends_on`. It is no `LINKS` edge. |
| The order | The node's own id, newest last. |
| The lease | Every write of the entry hangs under the lease of every task it stands behind and of the task its file names, in one request. The holder writes freely; a lease of another token, live or run out, refuses the write naming the task and the holder; a task with no lease takes any token with `write`; a file of an import holds no token, so a live lease alone refuses it. A later write of the entry's path stands under the same rule: `memory_store`, `memory_edit` and a file of an import. A file that drops `x-capsa-task` or names another task leaves the journal only by its holder's hand: the write asks the lease of the task the entry stands behind and, landed, drops that edge in the same request. A write that changes nothing is never refused by a lease: a no-op with its row, as on a task. |
| A refusal | No version and no row. |
| The delete | While a task stands behind it, nothing deletes an entry but its task's delete and the bundle's delete; behind no task — its task gone, or never stored — the prune takes it as any concept. A task's delete takes each of its entries whole, in the same request: their chunks, their versions and a row of the delete under each one's own path. An entry written after the delete's read goes whole too, and no row names it: the one delete without a row of its own. |

A note is where a worker says where it stopped: a separate node (label
`TaskNote`, the edge `HAS_NOTE` from the task), never a part of the body. An
entry stands behind the same edge: every read of the notes — a claim's head,
a page of the journal, the board's count and its newest note — answers the
notes alone.

| Rule | |
| --- | --- |
| Not OKF content | `capsa export` writes none, `capsa import` prunes nothing for them, and a task's delete drops its notes in the same request. |
| The order | The note's own id, newest last. No counter and no version; the time is the server's. |
| The lease | The holder notes freely; a lease of another token refuses the note; a task with no lease takes a note from any token. A note writes no version. |
| A handoff | A note that a release writes: `handoff` on `task_update` with `action: release`, or on the route `tasks/release`. It is written in the same request as the release's version, so a refused release leaves no version, no note and no row. |

## 2. The scopes rule

A task is written by any token that holds `write`. Who may change a task in
progress is the lease's rule (§3), not a scope's.

## 3. The service API

The methods are one a file under `internal/service/` (`task_*.go`). Each takes
`ctx` and the calling `*store.Token`, and the bundle restriction holds on
each path (a foreign bundle reads as `ErrNoBundle`, a write into one is
`ErrForbidden`).

- `TaskContext` is what the memory holds on a task: one search by the title
  alone (`Limit` 5, `SkipRerank`, the query unlogged), the task itself left
  out, beside `DependsOn` and `BlockedBy`. Without an embeddings provider the
  word search answers.
- A handoff on a release is 1 to 2 000 characters after trimming; a blank or
  a longer one is `ErrInvalidTask`.
- The holder of a lease is the token's name unless the caller passes one (an
  identifier of at most 100 characters).

| Rule | |
| --- | --- |
| The lease invariant | No write path changes a claimed task but its holder's. The guard is the repository's (`leaseGuard`), judged in the request that writes, on the server's clock. |
| A token's write | `WriteOptions.ExceptLeaseOf` counts a lease of another token, ran out or not: the write is refused with `store.ErrLeaseHeld`, naming the holder. The holder's own put lands; a put of the same content changes nothing and is never refused. |
| A write with no token | `WriteOptions.AnyLeaseRefuses` counts live leases alone: the CLI's fixer, `okf_lint` and `capsa import` leave a claimed task alone. The import counts what a lease kept it from writing (`claimed_left`), names the paths on stderr and exits 0. |
| A prune | Takes back only what an import gave: a task claimed or made in capsa stays, counted `kept_native`. An entry behind its task is no candidate on its own, and a task the prune takes goes with the entries of its journal, made in capsa or not; an entry behind no task is a candidate as any concept is. |
| A section edit | Refuses every Task (`ErrTaskBody`): the body is the work and the outcome. |
| The janitor | `ExpireTaskLeases` removes the lease that ran out before the write, which is refused while a live lease sits on the task. |
| A note | Follows the invariant: while a lease of another token sits on the task, ran out or not, the note is refused. Its audit action is `task.note`, with identifiers only. |
| A read-only bundle | `x-capsa-write: read_only` in the bundle's manifest refuses every transition and a note with `ErrReadOnly` before the lease is asked. No row is written and no lease is taken; only `capsa import` writes the bundle. |
| Errors | `ErrNoBundle`, `store.ErrNotFound` → 404; `ErrForbidden` → 403; `ErrInvalidTask`, `ErrNotATask`, `ErrTaskNotReady`, `ErrInvalidPath` → 400; `ErrTaskClaimed`, `ErrTaskNotClaimed`, `ErrLeaseExpired`, `ErrVersionConflict`, `ErrExists` → 409. Over MCP each is `Error: …` text. |
| Views | `TaskView` is `{path, title, status, version, depends_on[], blocked_by[], ready, notes, lease?{holder, expires_at}}`. `ClaimedTask` is the `ConceptView` plus `holder` and `lease_expires_at`. |
| Audit | One row per transition, written in the same request as its last entry: `task.create`, `task.claim`, `task.complete`, `task.fail`, `task.cancel`, `task.release`, `task.reopen` (detail `from`). A renewal and a handoff write no row of their own. The detail holds identifiers and versions. |

## 4. The MCP tools

`task_create`, `task_list`, `task_claim`, `task_update` and `task_note` are
in [mcp.md](mcp.md), the contract that wins if the two differ.

- Renewal is a second `task_claim` with `path` on a task the token already
  holds: `renewed: true`, no version. A task claimed through the admin route
  is renewed through it.
- `task_claim` with `context: true` answers, on a fresh claim, the concepts
  nearest to the task's title and its dependencies: one search by the title
  alone, unlogged, fitted to 2 000 bytes. A renewal answers no context.
