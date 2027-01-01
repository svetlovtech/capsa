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
| Addressee | `x-capsa-assign`, one line: the login of an account of the installation, as its accounts are named (`user_login` of `memory_whoami`) — lower-case letters, digits, `.`, `_`, `@` and `-`, at most 64 bytes. Absent, empty or blank: whoever asks. The task tools fold what a caller sends to that form and refuse a login the installation has not before anything is written, and — once the bundle is in hand — an account that holds no grant on it; an administrator has every base; a file is judged as written, and any other form — a list, a second line, an upper-case letter, a space — is refused by every write of a Task and warned by the linter (`CAPSA-W013`): the two read one grammar, `okf.ValidLogin`. A claim by path of a task addressed to another account is refused, the addressee named, and `task_claim next` passes over it. |
| Receipt | `x-capsa-receipt`: the addressee's answer to an assign — `seen`, or `declined` with `x-capsa-receipt-reason` beside it (one line, the reason as written). Not a status: a task with a receipt stays what its status says — a declined task is open until its assigner reassigns or cancels it. The addressee alone writes it — through `task_update` (`seen`, `declined`), the receipt route, or a write of the whole file that changes it, which another account's token is refused while a write that leaves it as it stands lands; a reassign clears it with the addressee it answered; a later receipt is a new version, the last in the file. |
| Edges | `depends_on` alone is stored; `blocks` is computed from it. `memory_get` shows both. |
| Ready | Status `open`, every dependency `done`, no live lease. Only `done` satisfies a dependency: a `failed` or `cancelled` one blocks its dependents until an agent replans. |
| Cancel | An `open` task, by any token with `write`, no lease involved; a claimed one by its holder alone, the lease released with it. |
| Reopen | `done`, `failed` or `cancelled` back to `open`, by any token with `write`. A reopened task is work again; the reopen touches no lease. |

### The lease

Two agents race for a task; exactly one wins, and a task never stays
`in_progress` because a worker died.

| Rule | |
| --- | --- |
| The properties | Seven, columns of the task's row: `lease_token`, `lease_holder`, `lease_claimed_at`, `lease_until`, `lease_session`, `lease_harness`, `lease_machine`. All absent when nobody holds it; none is content. |
| Who is working | `session`, `harness` and `machine` come from the first source that names one: the headers `X-Capsa-Session`, `X-Capsa-Harness`, `X-Capsa-Machine` of a remote client — the bridge's among them, set from the environment `CAPSA_SESSION`, `CAPSA_HARNESS`, `CAPSA_MACHINE` of the machine `capsa mcp` runs on —; the client's `clientInfo`; `admin-api`; last the parameters of `task_claim`, which fill what the transport left empty. Each is 1 to 100 characters of letters, digits and `. _ @ : -`, or absent; a view says `unknown`. Only a parameter's own value is refused as invalid. |
| The claim | One request. It takes a task that is open and free — no lease, or one whose `lease_until` has run out — sets the seven properties together and reads them back. Exactly one of concurrent callers wins. A caller the pre-check refuses — the task in progress under a live lease — gets `ErrTaskClaimed` naming the holder and the lease's end; a caller that loses the race after the pre-check gets it naming the path alone. Nothing is written for either. |
| The queue | `ClaimNextTask` reads open tasks in the board's order, judges ready from the `depends_on` edges and claims the candidates in turn. Two workers pulling at once get two different tasks. A task addressed to another account is passed over: an addressed task is its addressee's, and to a token of the installation — made for no account — every addressed task is another's. `task_claim` with `next: true` answers `queue_left` beside the task: how many were ready under the prefix after it, by the same rule — `0` when it was the last, absent when no task is taken — so an agent skips `task_list` before the next claim. |
| The order | The lowest `rank` first. A rank is the file's `x-capsa-rank`, else the instant of the task's creation; a tie is in path order. The board sets it through the admin API alone (§5); `capsa export` writes it as `x-capsa-rank` and `capsa import` reads it back. A write that carries the stored rank along — a transition's file, an edited body — leaves the rank where the board put it; a file that names another rank sets it. A page holds fifty tasks. |
| The length | `CAPSA_TASK_LEASE_SECONDS`, 900 by default. The server's clock decides when a lease has run out. A live lease with a third of its length or less left is announced once — a third of the setting in force, `CAPSA_TASK_LEASE_SECONDS` as the process reads it, the length a claim and a renewal are made under, never of the time since the claim. A lease that outlived a change of the setting and was not renewed since is judged by the setting now read — and, made under a shorter one, not before its own last third. The janitor's pass writes the feed's row `task.lease_soon` and sets the lease's stamp; a renewal clears the stamp, and the announcement writes no Task, takes no lease and refuses no write. Nothing is pushed to an MCP client — the row stands in the feed, as any change — and a webhook is posted the row as any change — from the base's own feed under `CAPSA_DATABASE_PER_BASE=on`, as from the home's. An announcement depends on a pass inside the warning window: a lease shorter than the interval between two passes can run out between them and go back to `open` with no `task.lease_soon` — the row is written for a lease a pass sees inside its last third, not for every lease. |
| A version | After the lease is taken, `status: in_progress` is written through the ordinary write path. If that write fails the lease is given back. |
| Renewal | Extends a live lease and writes no version, and clears the announcement's stamp: a renewed lease earns its own third. A lease that ran out is not renewed: its holder claims again like anyone else. The holder's note renews too, in the note's own request (§The journal). |
| Who may | Renew, complete, fail, cancel a claimed task and release are the lease's token's alone; another token gets `ErrForbidden`, in the same bundle too. To assign a task (`task_update` with `action: assign`) is as any write of a Task: an open task by any token with `write`, a claimed one by its holder alone. The addressee is an account that holds a grant on the bundle, at any level, or an administrator; another is `ErrInvalidTask` naming the login and the bundle. A lease that ran out still names its holder until another token takes the task or the janitor releases it. |
| The status | Renew, complete, fail and release start from `in_progress` alone. On a task in another status — a closed one whose lease stayed after its write — each is refused with `ErrInvalidTask`, naming the status and the transition, and nothing is written: no version, no note, no row; the lease is neither released nor extended. The lease is asked first: a task nobody holds answers `ErrTaskNotClaimed`, whatever its status. |
| The janitor | `ReleaseExpiredTasks` runs at the server's start and at every `CAPSA_INDEX_INTERVAL_SECONDS`. An `in_progress` task with no live lease goes back to `open` as a new version whose actor is `process:lease-janitor`; the lease's properties are gone. Two replicas may run it at once: each clear is its own guarded request. |
| The purge | The trash's pass respects the lease as every write path does: a Task in the trash older than `CAPSA_TRASH_DAYS` is purged with everything of it unless a live lease sits on it — then it waits for the pass after the lease runs out. |

### The journal

A note is where a worker says where it stopped: a row of the table `task_notes`
beside the task's row, never a part of the body.

| Rule | |
| --- | --- |
| Not OKF content | `capsa export` writes none, `capsa import` prunes nothing for them, and a task's delete drops its notes in the same request. |
| The order | The note's own id, newest last. No counter and no version; the time is the server's. |
| The lease | The holder notes freely; a lease of another token refuses the note; a task with no lease takes a note from any token. A note writes no version. The holder's note renews a live lease, to the setting's length from the server's clock, as a renewal does — a worker that notes is alive; a lease that ran out is not renewed, and the note lands still. |
| A handoff | A note that a release writes: `handoff` on `task_update` with `action: release`, or on the route `tasks/release`. It is written in the same request as the release's version, so a refused release leaves no version, no note and no row. |
| A closing note | The last note of a complete or a fail: `note` on `task_update` with `action: complete` or `fail`. The lease's rule is asked first, then the note is written as `task_note` writes it — the journal, a row of its own — and then the transition: two rows, the note's before the transition's. One call where `task_note` and `task_update` were two; with another action the note is invalid. |

## 2. The scopes rule

A task is written by any token that holds `write`. Who may change a task in
progress is the lease's rule (§3), not a scope's.

## 3. The service API

The methods are one a file under `internal/service/` (`task_*.go`). Each takes
`ctx` and the calling `*store.Token`, and the restriction by base holds on
each path: a foreign bundle answers `ErrNoBundle`, a read and a write alike.

- `TaskContext` is what the memory holds on a task: one search by the title
  alone (`Limit` 5, `SkipRerank`, the query unlogged), the task itself left
  out, beside `DependsOn` and `BlockedBy`. Without an embeddings provider the
  word search answers.
- A handoff on a release is 1 to 2 000 characters after trimming; a blank or
  a longer one is `ErrInvalidTask`.
- A closing note on a complete or a fail is 1 to 2 000 characters after
  trimming; a blank or a longer one is `ErrInvalidTask`, before anything is
  read.
- The holder of a lease is the token's name unless the caller passes one (an
  identifier of at most 100 characters).

| Rule | |
| --- | --- |
| The lease invariant | No write path changes a claimed task but its holder's. The guard is the store's (`leaseRule`, `concepts_write.go`), judged in the request that writes, on the server's clock. |
| A token's write | `WriteOptions.ExceptLeaseOf` counts a lease of another token, ran out or not: the write is refused with `store.ErrLeaseHeld`, naming the holder. The holder's own put lands; a put of the same content changes nothing and is never refused. |
| A write with no token | `WriteOptions.AnyLeaseRefuses` counts live leases alone: the CLI's fixer, `okf_lint` and `capsa import` leave a claimed task alone. The import counts what a lease kept it from writing (`claimed_left`), names the paths on stderr and exits 0. |
| A prune | Takes back only what an import gave: a task claimed or made in capsa stays, counted `kept_native`. |
| A section edit | Refuses every Task (`ErrTaskBody`): the body is the work and the outcome. |
| An addressee | `TaskCreate` takes the addressee with the task; `AssignTask` sets or clears `x-capsa-assign` as a new version of the task, under the lease's rule as every write of a Task is. The login is normalised as the accounts are named and judged before anything is written: a form that is not a login, or an account the installation has not, is `ErrInvalidTask` naming it. With the bundle in hand, and after the caller's right on it is judged, the account must hold a grant on the bundle — at any level — or be an administrator: else `ErrInvalidTask` names the login and the bundle, and nothing is written. A bundle the write would create has given nobody a grant: an administrator alone is named there — give the grant first and assign after. `ClaimTask` by path of a task addressed to another account is `ErrForbidden`, the addressee named; the queue passes over such a task. |
| A receipt | `ReceiptTask` writes `x-capsa-receipt` — and the reason with a decline, one to 2000 characters after trimming and one line: a line break is `ErrInvalidTask` — as a new version of the task through `PutConcept`, under the lease's rule as every write of a Task is. The addressee alone: the account of the token equals `x-capsa-assign`; another account's token and a token of the installation are refused with `ErrForbidden`, a task addressed to nobody with `ErrInvalidTask`, nothing written. The reason is the file's: it reaches no audit row, no log line and no error. The same rule stands on the whole-document write (`mayWriteReceipt`, beside the lease's in the one write): the receipt is compared with the stored task's — both keys as the two files carry them, so a reason beside a seen receipt, or beside none, is a value the guard sees — and a write that changes the kind or the reason is refused as `ReceiptTask` refuses; a task tool that owns the fields — the assign — is not asked. |
| The janitor | `ExpireTaskLeases` removes the lease that ran out before the write, which is refused while a live lease sits on the task. |
| A note | Follows the invariant: while a lease of another token sits on the task, ran out or not, the note is refused. Its audit action is `task.note`, with identifiers only. Written by the holder of a live lease, it renews the lease in the note's own transaction, under a renewal's rule, with the end read from the server's clock as the statement runs — a renewal that committed while the note's transaction was open is never moved backwards —, and the row's detail says `renewed` and `lease_until`; `Noted` answers `renewed` and `lease_expires_at`. |
| A read-only bundle | `x-capsa-write: read_only` in the bundle's manifest refuses every transition and a note with `ErrReadOnly` before the lease is asked. No row is written and no lease is taken; only `capsa import` writes the bundle. |
| Errors | `ErrNoBundle`, `ErrNotFound` → 404; `ErrForbidden` → 403; `ErrInvalidTask`, `ErrNotATask`, `ErrTaskNotReady`, `ErrInvalidPath` → 400; `ErrTaskClaimed`, `ErrTaskNotClaimed`, `ErrLeaseExpired`, `ErrVersionConflict`, `ErrExists` → 409. Over MCP each is `Error: …` text. |
| Views | `TaskView` is `{path, title, status, version, depends_on[], blocked_by[], ready, notes, lease?{holder, expires_at, warned}, assign?, bundle?}` — `assign`: the addressee's login, absent when the task is addressed to nobody; `receipt`: the addressee's answer — `seen` or `declined` — and `receipt_reason` with a decline alone, both absent without a receipt; `bundle`: named by a listing over every bundle alone. `warned`: the janitor announced the lease as about to run out; the board words it («running out — announced») from the server's word, never its own clock. `ClaimedTask`, the service's view, is the `ConceptView` plus `holder`, `session`, `harness`, `machine`, `claimed_at`, `lease_expires_at`, and the head of the journal — a renewal's view carries none, and an empty journal gives none. Over MCP `task_claim` answers its own shape: the work (content, in a window of the byte budget), where it is, its status and version, and the lease ([mcp.md](mcp.md)). |
| Audit | One row per transition, written in the same request as its last entry: `task.create`, `task.claim`, `task.complete`, `task.fail`, `task.cancel`, `task.release`, `task.reopen` (detail `from`), `task.assign` (detail `assign`: the login alone — the same row clears it), `task.receipt` (detail `receipt`: the kind alone — the reason is never a row's), and the janitor's `task.lease_soon` — a lease inside its last third, once a lease (detail: the holder, `lease_until`, `seconds_left`, `third`); it is an announcement and no transition. A renewal and a handoff write no row of their own. The detail holds identifiers and versions. A plugin turned by a hand writes `plugin.enable` or `plugin.disable` in its own right ([plugins](plugins.md)): the path is the plugin's id. |

## 4. The MCP tools

`task_create`, `task_list`, `task_claim`, `task_update` and `task_note` are
in [mcp.md](mcp.md), the contract that wins if the two differ.

- Renewal is a second `task_claim` with `path` on a task the token already
  holds: `renewed: true`, no version. A task claimed through the admin route
  is renewed through it.
- `task_note` by the holder of a live lease renews it too, in the note's own
  request, and answers `lease_expires_at`; the note's row says `renewed`. A
  note by any other token, and under a lease that ran out, renews nothing.
- `task_list` answers the board's counts in every page — `counts`: by status, by the
  first folder of the path, and the ready ones — over the listing's scope (its
  prefix and addressee) and every status, whatever the page's filter says;
  `by_folder` carries at most 64 folders, the highest counts first and ties by
  name, `by_folder_omitted` naming how many stood outside the cap or the byte
  budget; `fields` picks the keys a row answers, and `view: "board"` answers the
  board's ready tasks alone, the first of them in path order — the scope's
  readiness: a ready task addressed to another account stands there, and
  `task_claim next` passes it. The page's cursor is bound to the listing's
  addressee, status, prefix, view and scope: one sent with another of them is
  refused, never continued.
- `task_claim` with `context: true` answers, on a fresh claim, the concepts
  nearest to the task's title — each with the passage the search matched, the
  chunk's text as `memory_search` answers it — and its dependencies: one
  search by the title alone, unlogged. The other keys are fitted to 2 000
  bytes and the passages to 4 000 beside them; when the passages do not fit,
  every one is cut to a single cap — the longest that fits — with the marker
  of what was left out, `truncated` saying so — and where the room holds not
  even the key's bytes, the key goes with the passages. A
  renewal answers no context.
- A task may carry an addressee: `task_create` takes `assign`, the login of
  an account of the installation that holds a grant on the bundle; `task_update` with `action: assign` sets it,
  and an empty `assign` clears it. The answers of `task_create` and of every action of `task_update` carry
  `assign` too — the addressee the task stands with after the write, the value a row of `task_list` answers;
  absent when the task is addressed to nobody. An open task is assigned by any token with
  `write`, a claimed one by its holder alone; a login the installation has
  not, or an account without a grant on the bundle, is refused, naming it, and
  nothing is written. A login is given as the
  accounts are named, but for its case (`BOB` is `bob`): at the tools' door
  the schema's pattern refuses a space beside a login, before the handler, on
  `assign` and on `assignee` alike.
- `task_list` takes `assignee`: a login, or `mine` for the account the token
  was made for (`user_login` of `memory_whoami`); from a token of the
  installation, made for no account, `mine` answers an empty page — nothing
  is addressed to an account the caller has none of. `unassigned` lists the
  tasks addressed to nobody — whoever asks may claim them: in one bundle with
  `bundle`, or over every bundle the token reads without it, as `mine` does;
  no account is consulted, so a token of the installation asks by it too, and
  its page's cursor is bound to the word as to an addressee's — continued by
  that listing alone, refused by any other. `mine` is reserved: `capsa user add` makes no account under it, nor
  does the start's assertion of `CAPSA_ADMIN_LOGIN` — refused with the reason — for the
  alias could not be told from such an account. With `assignee` and no
  `bundle` the listing runs over every bundle the
  token reads: the bundles in the order of their slugs, each in path order,
  one page under the byte budget. A row names its `bundle`; the cursor —
  bound to the addressee, the status, the prefix and the listing's scope, one
  bundle or every bundle — carries the bundle the page stopped in. The
  token's restriction by base holds as on every read.
- `task_claim` with `path` of a task addressed to another account is refused
  with the addressee named; `next` passes over such a task and hands out the
  tasks addressed to nobody and to the caller.
