# 004. Tasks and skills as concepts, with a lease (2026-12-02)

## Context

Roadmap §8.5 and §8.6: tasks with `depends_on` / `blocks` edges and an atomic claim with a lease —
"a task must never stay `processing` because a worker died" — and skills with revisions and a
separate write scope. The work was the domain layer only: `okf/`, `internal/store`,
`internal/service`, one setting, one worker pass. The MCP tools and the admin routes are wired by
another agent from `docs/tasks-skills.md`.

The constraints that shaped it: capsa is OKF v0.3 and the file is the truth (a bundle exports 1:1);
content is sealed and only `internal/store` opens it; every write is one path (`UpsertConcept`) and
one version per change; the default listing and the search exclude what is not current knowledge,
and that rule is not negotiable; four other agents were changing sibling worktrees, so the blast
radius had to stay inside the owned files.

## Decision

**The lifecycle lives in the OKF `status` field** (`open`, `in_progress`, `done`, `failed`,
`cancelled`), not in a key of our own. §5.4 keeps the vocabulary open and says a value outside
`draft | stable | deprecated` is not current knowledge — exactly the property we want: tasks leave
`memory_search` and the default `memory_list` with no special case, and get a listing of their own.
A dedicated `x-capsa-status` would have left every task `stable`, answering searches. Rejected.

**Dependencies are an extension key of concept ids.** `x-capsa-depends-on` holds bundle-relative
ids, normalized (a leading `/` and `.md` accepted), not links resolved per §6: a link resolves from
the file's directory, so `tasks/b` written in a task at `tasks/a` would mean `tasks/tasks/b`. §12.2
defers typed relationships and names extension keys as the stopgap. `Edges()` emits `depends_on` and
derives `blocks`; only `depends_on` is stored, once — the first draft stored both, and every
dependency showed twice in a task's neighbours.

**The lease is a table, not frontmatter.** The claim has to be one statement the database
arbitrates: `INSERT … ON CONFLICT (concept_id) DO UPDATE SET … WHERE lease_until <= now()`. Racing
callers serialize on the conflict; the first inserts, the rest re-evaluate the `WHERE` against the
committed row and write nothing. A frontmatter lease would be a read-modify-write of a sealed row,
and every renewal a version. The row holds a token id, a holder name and timestamps — no content,
nothing to seal. Rejected with it: a lease column on `memory_concepts` (it couples every concept to
a task-only concern and rewrites `UpsertConcept`) and a separate edges table (the file must stay the
truth for the export).

**The claim is two steps, with compensation.** The lease statement decides the race; `in_progress`
is then written through `PutConcept`, because every write takes that path and its sealing and
versioning must not be duplicated. If the write fails, the lease is released without the caller's
cancellation. The window between the two is closed by the claim's own `WHERE` (an `open` task with a
live lease is not claimable) and by the janitor (see Case).

**Renewal extends a live lease only.** A lease that ran out is not renewed; its holder claims again
like anyone else — which keeps a renewal from racing a fresh claim, both being the same conditional
statement.

**The janitor deletes the lease first; the status follows.** One statement selects the stale tasks
under `SKIP LOCKED` and deletes the rows still expired: a lease that became live again between the
two halves is left alone and its task is not returned. Two replicas may run it. It runs at start and
at every interval, also without an embeddings provider — the worker used to return early there,
which would have piled up dead leases until a provider appeared.

**A skill's name is its address.** `name` sits at the top level of the frontmatter, as in an Agent
Skills `SKILL.md`, and `skill_put` stores under `skills/<name>`: uniqueness becomes a path check,
and a skill imported under another path is still found by its frontmatter name. The scope rule lives
in `PutConcept`, where every write passes: a Skill needs `skills`, which `write` does not imply and
`admin` does not either, and `skills` alone writes nothing else.

## Consequence

- Tasks are invisible to search and `memory_list` by design; an agent that needs them uses `task_list`,
  and the tool descriptions have to say so.
- Only `done` satisfies a dependency: a `failed` one blocks its dependents until an agent replans.
- Two audit rows per transition: the `task.*` one and the `concept.put` of the write it is made of.
  A reason or a title never reaches the detail.
- `PutConcept` parses before it resolves the bundle, so a refused file leaves no empty bundle. A
  `read` token is still not refused a put by the service — a gap that predates this work, belongs to
  the transports, and would change what other agents' tests assume if closed here.
- A CRLF concept file can be claimed but not rewritten (`setFrontmatterKeys` reads `---\n`): the claim
  undoes itself and names the path. `DeprecateConcept` has the same limit. Not fixed here.
- The service API is one step ahead of the transports: nothing calls it until the tools are wired.

## Case

**The zombie no janitor would see.** The janitor's rule as first stated was "in_progress tasks whose
lease expired go back to open". Walking the claim step by step showed a task that rule never
touches. The claim is two steps: the lease statement commits, then the status is written. A worker
that dies between them leaves an `open` task with a live lease — harmless, it frees itself at
expiry. But a worker that dies the other way round, or an agent that writes `status: in_progress`
through a plain `memory_put`, leaves a task that is `in_progress` with **no lease row**. Nothing
expires, so the janitor never selects it; the queue only hands out `open` tasks, so it never comes
back; the listing shows `in_progress` with no lease and no holder. It is the roadmap's own sentence
— a task that stays `processing` because a worker died — reached through a door the rule did not
cover.

Root cause: the lease row was treated as the only record of a claim, but the status can say
`in_progress` without one.

Fix: the janitor selects `in_progress` tasks with no *live* lease — expired **or absent** — and the
claim takes an `in_progress` task that has no row. `TestTaskJanitor` writes such a task with a plain
put and expects the janitor to release two: the one whose lease ran out, and the one that never
existed.

Evidence: with the condition narrowed back to `lease_until <= now()` (the brief's wording),
`TestTaskJanitor` fails at "the expired lease and the one that never existed" — expected 2, actual 1
— and the zombie reads back `in_progress`; the store's `TestExpireTaskLeases` fails with it.
Restored, both pass. The experiment was run on the committed code and undone; the diff after it is
empty.

## Evidence

- `TestClaimTaskRace`: eight goroutines through a barrier claim one task; exactly one wins, `-race` on.
  `TestClaimNextReadyTaskConcurrently`: three workers pull at once, three different tasks.
  `TestTaskClaimIsUndoneWhenTheWriteFails`: a claim whose status write fails gives its lease back.
- `TestTaskLifecycle`, `TestSkillScopeMatrix`, `TestTaskBundleRestriction`, `TestSkillBundleRestriction`:
  every transition with every refusal; a `write` token cannot put a Skill, a `skills` token can and
  cannot put a Playbook, a `read` token reads both; the bundle rule on every path.
- `TestTaskContentSealed`, `TestSkillContentSealed`: a marker written as a title, a body and a failure
  reason is in no text or jsonb column afterwards — the lease table and the audit log included.
- `TestMigrationsRoundTrip`: down in the migrator's order, up again. `TestWorkerRunsTheJanitorWithoutAProvider`:
  the janitor with no provider, at start and at the next tick.
- The gate on the final tree: `golangci-lint run ./...` 0 issues; `go vet ./...` and `go build ./...`
  clean; `go test -race -shuffle=on -count=1 -p 2 ./...` with `DB_PORT` set, every package `ok`:
  root 85.3%, adminui 93.8, api 90.2, bearer 100, database 87.0, embed 93.2, httpx 95.5, mcp 82.8,
  rerank 89.7, service 87.3, store 78.3, okf 95.3 — total 77.9%.
