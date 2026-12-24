# The plugin contract

This is the builder's page: how a plugin is written against the core, and
what the core promises not to change. The reader who turns a plugin on or off
has [plugins.md](plugins.md); this page adds to it and rewords none of it. The
step that builds the contract reads this page first; the figures below were
read on `main` at `2d73bca8` (2026-12-20) by the command beside each. It is a
page of its own because it has another reader: the first page is a person's,
who turns a plugin on; this one carries Go types and the tree's lines, which
move with every refactor. The labels of the backlog's rows — PGN2, ARC5 and
the rest — are those of 2026-12-20; the content beside each is what stays.

## 0. The requirement, once

The owner's word (2026-12-20): «надо убедиться, что есть отдельный слой для
создания плагинов. Прямо сейчас у нас уже есть по факту один плагин — это
tasks. Его надо бы сделать возможным к отключению, но по умолчанию — пусть
будет включен. Как понимаю SDK своеобразный, чтобы можно было легко писать
свои плагины. Прикол в том, что нужно как-то стабилизировать контракты, чтобы
обновления capsa не ломали вообще все». Off by a word and on by default stand
to-day ([plugins.md](plugins.md) §3). What does not stand is the contract for
code: a plugin's code has no home and no promise.

**Where the tasks' code is to-day** (`ls <dir>/*.go | grep -i task | grep -v
_test | wc -l`; the other two columns count the `.go` files without `_test`
and those of them `grep -l -i task` names — the console's row, every file
under its directory). The table was read on `main` at `2d73bca8` (2026-12-20),
its two rows `internal/mcp` and `internal/ext/tasks` at `47c48d79`
(2026-12-22)):

| Package | Files named `*task*` | Files naming it | Of |
| --- | --- | --- | --- |
| `internal/service` | 10 (`task_*.go`, `tasks.go`) | 41 | 95 |
| `internal/store` | 3 | 9 | 39 |
| `internal/store/postgres` | 6, and `0005_task_leases.sql` | 19 | 71 |
| `internal/store/storetest` | 8 | 26 | 75 |
| `internal/mcp` | 0 | 7 | 28 |
| `internal/ext/tasks` | 4 (`tasks.go`, `tools.go`, `context.go`, `schemas.go`) | 4 | 4 |
| `internal/api` | 1 (`tasks.go`) | 9 | 37 |
| `okf` | 1 (`tasks.go`), and 31 lines of the linter | 5 | 15 |
| `cmd/capsa` | 0 | 9 | 40 |
| the console (`internal/adminui/ui/src`) | — | 41 | 112 |

**What stands as a seam already:** the registry (`internal/plugin`, a leaf:
`Tasks` at `plugin.go:24`, `All` at `:34`, `Info` at `:37`, `Resolve` at
`:122`); the setting (`config.go:299`, `:524`, `:1180`); the two routes
(`internal/api/plugins.go:57` `pluginOff`, `:62`); a tool group on every `add`
of `registerTools` (`internal/mcp/server.go:423`; the tasks' five at
`:454`–`:458`); 17 routes under `.of(mcp.GroupTasks)` (`internal/api/v1.go:301`–`:324`);
the tasks' two passes as rows of the worker's list
(`internal/ext/tasks/passes.go:17` `release-expired-tasks`, `:18`
`fill-task-ranks`); the hook's brief (`cmd/capsa/hook.go:154`).

**What does not:** the worker's loop names every pass (`server.go:467`
`RunWorker`; the tasks' first, at `:477`); the type's currency rule is two
literals of the store's SQL — `currentStatuses`
(`internal/store/postgres/listings.go:20`) and `c.type <> 'Task'` (`:185`) —
and a bound parameter (`okf.TaskType` at `near.go:212`, `review.go:116`); the
tasks' files import the whole of `*service.Service` and `store.Store`; the
console's four places are four literals.

## 1. What a plugin is in code

### 1.1 One required method, and optional interfaces beside it

A plugin is a Go package that implements **one** interface, compiled in and
registered in the registry beside its `Info`. The registry stays a leaf: it
imports the contract's package and nothing else of capsa's.

```go
// Package sdk is the contract between capsa's core and its plugins: the types
// that cross the boundary, and nothing of the implementation.
package sdk

// Extension is what a plugin implements: one method, and it stays one. Every
// other contribution is an optional interface, declared by the door that
// mounts it and asserted by type (§1.3).
type Extension interface {
	// Rules are the types the plugin brings, as data. The registry holds them
	// from the start; the search, the listings and the write read them
	// whichever way the plugin is set (§1.4). Nil from a plugin with no type.
	Rules() []TypeRule
}
```

**Why not ARC1's six-method `Extension`** (ARC1, 2026-12-20, §4b, on
`9b2252c3`): a required method is a promise to every plugin at once — the
next contribution kind would break them all — and a plugin with no routes
implements `Routes` to answer nil. A plugin that brings no type answers nil
once; everything else is a door's own interface, added without a change of
`Extension`.

### 1.2 The core's offers: `Host`

`Host` is implemented by the service alone (`internal/service`) and given to a
plugin at its construction, by the composition root. Each method names the
invariant that stays the core's.

```go
// Host is what the core offers a plugin. The service implements it; a plugin
// consumes it and never the store.
type Host interface {
	// Put is the one write: one transaction, the lease rule by the type's
	// Leased, the expected version, the audit row as the request's last entry.
	// A refused write writes no row.
	Put(ctx context.Context, c Caller, b Bundle, concept okf.Concept, o WriteOptions) (WriteResult, error)
	// BundleFor answers the bundle a slug names under the caller's restriction:
	// an unknown bundle and a foreign one answer alike.
	BundleFor(ctx context.Context, c Caller, slug string) (Bundle, error)
	// FilterFor is the search's filter under the caller's restriction. A plugin
	// narrows it and never widens it: BundleIDs are the token's alone.
	FilterFor(c Caller) Filter
	// Audit writes the one best-effort row: identifiers only, never a text.
	Audit(ctx context.Context, c Caller, action, bundleID, path string, detail Detail)
	// Embed is the configured provider; nil when none is.
	Embed() Embedder
	// Wake tells the change feed's reader that something changed, never what.
	Wake()
	// Fit says whether an answer stands under the byte budget.
	Fit(v any) bool
}
```

| The invariant | The method | Where it stands to-day |
| --- | --- | --- |
| The lease on a write and the audit row | `Put` | `WriteOptions.ExceptLeaseOf` / `AnyLeaseRefuses` (`internal/store/types.go:169`, `:176`); the rule set by the type at `internal/service/write.go:278`–`:280`; the store's condition `leaseRule` (`internal/store/postgres/concepts_write.go:542`); the row `auditRow` (`audit_write.go:32`) |
| A bundle the token may name | `BundleFor` | `visible` (`internal/service/scopes.go:14`), asked to-day by branches of the doors |
| The search's filter | `FilterFor` | `filterOf` (`internal/service/search_every.go`), `BundleIDs` from the token |
| The byte budget | `Fit` | `fits` / `fitInto` (`internal/mcp/budget.go:27`, `:77`) |
| The wake | `Wake` | `SetWake` (`internal/store/postgres/store.go:90`) |
| The ledger | none — a plugin has no method to it | §4, the ledger |

**The types that cross are the sdk's.** `Caller`, `Bundle`, `Filter`,
`WriteOptions`, `WriteResult`, `Detail` and `AuditRow` are defined in `sdk`
and re-exported by `internal/store` through type aliases, so no caller is
edited; `okf.Concept` is imported from the public `okf` package. A `Caller`
carries what a plugin may read — the id, the scopes and the restriction
by base — and never a token's secret. The sdk imports `okf` and the
standard library alone; the day the sdk becomes a module of its own (§2.2) no
type moves.

### 1.3 The optional contributions, and what «off» means for each

A door that mounts a contribution declares the interface it asserts:

```go
// internal/mcp — the rows of the tools' table (the first seam of §4). The
// rows are built for the door that mounts them: a handler takes the door's
// needs — the token, the refusals, the byte budget, the service — through
// `Door`, the one implementation of which is the server, and captures the
// `door` the call gave at the mount. The needs are the door's state, per
// server: a plugin cannot take them at its construction, before any server
// exists.
type ToolGroup interface{ Tools(door Door) []ToolLine }
// internal/api — lines of the routes' table, at the plugin's place in it and
// under the plugin's group: `Route`, `OnBoth`, `OnConsole`, `Doc` and `Query`
// are the door's exported (a plugin builds its rows with them).
type Routes interface{ Routes(door *Handler) []Route }
// internal/worker — the worker's list (the second seam of §4): the row, its place and the door
// a plugin's row runs with (`Pass`, `Place` and `Door` are the door's exported, as `Route` and
// `OnBoth` are).
type Passes interface{ Passes(door Door) []Pass }
// the registry — a plugin's CAPSA_* settings (§4).
type Settings interface{ Settings() []Setting }
```

| The contribution | Off | Where it is decided |
| --- | --- | --- |
| Its tools | unknown, `-32602`, as a disabled group's | the door's gate on the group (`eff.has(group)`, `internal/mcp/server.go:423`); the agreement's rule names none of them (`:151`) |
| Its routes | `404` naming the plugin, as to-day | `.of(group)` (`internal/api/v1.go:194`) through `pluginOff` (`internal/api/plugins.go:57`) |
| Its pass | not started — the list asks `PluginOn` before each run | the second seam of §4 |
| Its settings | read and validated at load whatever the state; used only while on | §4, a plugin's setting. The reason: the console turns a plugin on within a tick of another process's word, and a process must not start with a value it would refuse then |
| Its stored concepts, versions and audit rows | untouched | the registry's data is the rule, not a delete |
| Its console section | out of the rail | `access.js:50`–`:54` |

### 1.4 The type's rule is the registry's data

A Task stored at `status: stable` must not surface by `memory_search` or by
the default `memory_list`, whichever way the plugin is set. The rule is a
value the registry holds from the start — `store.TypeRules()`
(`internal/store/type_rules.go`): the core's rule for the Task, then every
registered plugin's, a type named twice keeping its first. The store reads it
once at its open (`NewDimWith`, through `listsOf`) and never on a request's
path: two lists — the statuses that are current knowledge and the types whose
concepts never are — built once, held as two fields, and answered by a store
built by hand as the table's own. Every read that must ask them takes the two
lists as parameters of its statement, `status = ANY($n::text[])` and
`type <> ALL($n::text[])`, never a literal of a type or of a status: the two
searches and the grep (`filter.go`), the listings (`listings.go`), the listing
by reads (`reads.go`), the weekly reads (`reads_weekly.go`), the freshness
(`freshness.go`), the recent audit (`recent.go`), the trends (`trends.go`),
the tree (`tree.go`), the review's sources (`review.go`) and the near edges
(`near.go`). A test of the tree holds the ten files to it
(`type_rules_sql_unit_test.go`). Not yet the table's: the write's flag
(`concepts_write.go`, `isTask` — the table has no column for it), the tasks'
own SQL (they ask for their type positively), the service's refusals of a
leased type and the linter's lines — PGN3's and a second step's.

```go
// TypeRule is a type's rule in the domain, as data.
type TypeRule struct {
	Type     string   // "Task"
	Statuses []string // the statuses a concept of the type stands at
	Current  bool     // are its concepts current knowledge? false: no search, no default listing
	Leased   bool     // a concept of the type carries the lease: its write takes the lease rule
}
```

The store asks `Statuses` and `Current` alone; `Leased` is the second step's
(the service's refusals read it in place of the type's name).

## 2. The SDK and its versions

### 2.1 Who the SDK is for

1. **A built-in plugin of this repository.** It is compiled with the core on
   every commit: the compiler and the conformance suite (§3) are its guarantee,
   and the binary it ships in is its version.
2. **A fork's plugin.** `cmd/capsa` is a `main` package and cannot be imported,
   so no outside package enters an in-process build to-day: a fork builds from
   its own tree, and its plugin is compiled against the one tree it is in — as
   (1).
3. **Nobody outside** builds a plugin at a different time from the binary, and
   none can: the `plugin` package's own documentation says the application and
   its plugins «must all be built together» (pkg.go.dev/plugin, go1.27.5, read
   2026-12-20).

### 2.2 The ruling: the contract in the main module, under `sdk/`

`sdk/` is a package of the main module (`github.com/svetlovtech/capsa/sdk`),
with no `go.mod` of its own, versioned with the binary. **What a nested module
would give and cost** (the Go Modules Reference, go.dev/ref/mod, read
2026-12-20):

- A module in a subdirectory is versioned by tags prefixed with that
  subdirectory — `sdk/vX.Y.Z` — and the main module would `require` it at a
  version. A `require` names a version and the go command loads that one, so
  the tree's own `sdk/` is built only through a `replace` line (the reference:
  «replace directives only apply in the main module's go.mod file») or a
  workspace's `go.work` — and a release is honest only when the tag is made
  first.
- «Module zip files do not include … nested modules», and an embed pattern
  «must not match files in nested modules»: a second module root in the
  repository, with its own build and test pass.
- A major suffix is allowed from v2 alone, and «a version is considered
  unstable if its major version is 0 … Unstable versions are not subject to
  compatibility requirements»: capsa's latest release is `v0.7.1` (`git tag
  --sort=-v:refname | head -1`), so a tag under it would promise nothing by
  the reference that a reader could hold it to.

**So the number is not what stabilises; three things a test can hold are:**
the one required method (§1.1), the conformance suite (§3) run by CI on every
pull request, and the compatibility file (§2.4). The stability the owner asked
for is made by the rule below and proven by a red build before it ships, not
by a version. **The day a plugin is built outside the tree**, the cut is one
file: `sdk/go.mod` with the path above, the tags `sdk/vX.Y.Z` by the
reference, and the main module's `require` — no type moves, for the sdk
imports `okf` and the standard library alone (§1.2).

### 2.3 The compatibility rule

- **`Host` is what the core implements and a plugin consumes.** A method
  added to it breaks only the core, which ships with the plugin; a plugin
  written against an older contract compiles against a newer core, for the
  newer `Host` still satisfies the interface it names.
- **`Extension` is what a plugin implements.** A new required method would
  break every plugin, so the contract grows through optional interfaces
  asserted by type (§1.3), never by a method of `Extension`. An optional
  interface is never changed incompatibly either: a second one is added and
  the first is deprecated.
- **A type that crosses is grown, never reshaped:** a field is added and
  never removed or retyped; a field's meaning is never changed under its name.
- **A breaking change is a new major of the contract, and the old is kept for
  one release of capsa.** Until capsa tags `v1`, «major» is the word of this
  page for a change that turns the compatibility file red; the release's
  notes name it.
- **A deprecation is named with its release:** a `// Deprecated:` comment
  carries the version that deprecated the name, and the name is removed no
  earlier than the release after the one that kept it.

### 2.4 The compatibility file

`sdk/compat_test.go` holds the previous release's use of the contract — a
plugin written as that release asked — and must compile unchanged. A change
that turns it red is a breaking change by §2.3 and is either undone or given
its major.

## 3. The conformance suite

`sdk/sdctest` holds a fake `Host` and a fake `Extension`. The core's test runs
every built-in extension through it; a plugin's own test runs against the fake
`Host`. Both sides are pinned to one contract, and an incompatible change is
red before it ships. **What the suite checks, as a list:**

1. **The identity.** `Info.ID` is stable and lower case, unique in `All`;
   `Group` is unique and `Section` begins with `/`.
2. **The rules.** Every `TypeRule` names one type and its statuses; no two
   plugins bring one type; a rule whose `Leased` is set names the statuses the
   lease stands over.
3. **A write through `Put`.** One audit row as the request's last entry; a
   refused write (a foreign bundle, a wrong expected version, a live lease of
   another caller) writes none; a retried write of unchanged content is a
   no-op; a leased type's write takes the lease rule from `Leased`.
4. **The restriction.** `BundleFor` answers a foreign bundle as an unknown
   one; `FilterFor` never widens the caller's `BundleIDs`, whatever a plugin
   asks.
5. **The budget.** An answer over the byte budget is fitted by `Fit`, never
   returned whole.
6. **The audit.** `Audit` writes identifiers only: no text of a concept, a
   query or a token reaches the row.
7. **Off.** With the plugin off: its tools are unknown (`-32602`), its routes
   `404` naming the plugin, its pass is not started — and its rules are still
   read by the search and the listings (§1.4).
8. **On again in the same process.** Every contribution returns over what
   stood.
9. **The log.** No log line of the suite's run carries a text (rule 1).

**The suite stands.** A plugin's own test runs `sdctest.Conform(t, ext)`:
checks 2–6 and 9 against the fake `Host`. The checks 3–6 are functions over
any `Host` — `sdctest.Run(t, sdctest.Checks{Host, Log, Bundle, Leased, Budget, SeatLease})`
— so the core runs them over its own service in the service's test, with the
rows read from its store; `sdctest.NoTextInLog` is check 9 over its log. The
core's `TestBuiltInsConform` reads 1 and 2 over `plugin.All` and runs every
registered extension through `Conform`; 7 and 8 are the doors' own tests. The
fake is a model of the contract, not of the service: a `Host` that writes a row
on a refused write is red.

## 4. The seams, in the order they are cut

The order below confirms the backlog's and names what PGN2 needs before it
starts: nothing but the first line of ARC5 — the tool groups' names move from
`internal/mcp` (`server.go:286`) to the sdk, so the registry's `Group` and the
door's constant are one value; PGN2 may make that move itself, it is one
commit. **PGN2 builds `sdk/`, the registry's registration, `Host` over
to-day's service and the suite — none of the four rows below needs to stand
first.** The rows are cut before PGN3, in this order:

1. **ARC5 — the tools' table.** `registerTools` (`internal/mcp/server.go:423`)
   is 21 `add` calls (`:427`, seven parameters) whose scope is said twice — a
   bit and a string — and whose closure is one shape by generics (`:467`). One
   row of a table is one type; a plugin's group appends its rows. First, for
   it is the smallest and proves the method. Pinned by `TestCatalogRatchet`.
   **The seam stands:** the table is `toolLines` in `internal/mcp/tools_table.go`
   — one row a tool, its scope's bit alone — and `registerTools` walks it, the
   extensions' rows after the built-ins' through its last argument — `ToolLine` is the row by its
    exported name (`toolLine` an alias), a plugin builds its rows with `Gated` for the door's
    `Door` at the mount (`Tools(door)`, `internal/mcp/door.go`), and the door asserts `ToolGroup`; a fake
    of the tests goes through it, listed where the catalog holds its group and
    not registered where it does not.
2. **ARC6 — the worker's list.** `RunWorker` (`server.go:467`) names fifteen
   calls in one loop, the tasks' janitor first (`:477`), and two passes are
   gated by hand (`:687`, `:704`). A `Pass` is a value — its cadence, its own
   stamp, its bound, the plugin it belongs to — and the loop skips the ones
   whose plugin is off. Pinned by `server_worker_test.go`.
   **The seam stands:** the list is `allPasses` in `worker.go` — one row a
   pass: its name, its plugin, its stamp, its bound and its run — and
   `workerPasses` leaves out, once a tick where the list is built, the rows
   whose plugin is off; an extension's rows join the same list at the place their
   constructor said — the janitors' block before every core row, the start's
   block between the relink and the notice, or after the core's rows:
   `Pass`, `Place` and `Door` are the leaf's (`internal/worker`; the root's
   `workerPass` and `Pass` are its aliases), a plugin builds its rows for the
   door given with `NewJanitor`, `NewStartPass` or `NewPass`, the root sets
   each row's plugin from the registry's entry and asserts `Passes`, and a
   fake of the tests runs on and not off. The tasks' janitor and its ranks'
   fill are the plugin's (`internal/ext/tasks/passes.go`). `Settings` (the registry) stands declared alone: nothing
   reads it yet. `Routes` (`internal/api`) stands cut — row 5 below.
3. **ARC10 — the type's rule as one table.** §1.4's reads, on ARC2's test of
   the search; the two literals and the bound parameter become the table's
   lists, built once at `Open`. **The seam stands:** the table is
   `store.TypeRules` in `internal/store/type_rules.go`, read at the store's
   open into two lists; the store's searches, listings and counts take them as
   parameters. The default listings — by path and by reads — leave a Task out
   at every status with them; asked for the not-current, a listing names every type.
4. **ARC9 — the composed store.** `store.Store` is one interface of 175
   methods (ARC1 B 1, on `9b2252c3`); the service's and the store's tests
   stand on PostgreSQL alone (`internal/teststore`). The families become
   interfaces a consumer asks for by the few it uses, so a plugin's package
   takes the task family's and never the whole.
5. **The routes as data.** `route` (`internal/api/v1.go:71`) is already a
   value of the table's literal; `adminOnly` (`:134`), `both` (`:182`),
   `consoleOnly` (`:142`), `.of(group)` (`:194`) and `.byOwner()` (`:149`)
   build it. What is missing is the source of the rows: the tasks' 17 lines
   (`:301`–`:324`) and their handlers (`internal/api/tasks.go`) move behind
   `Routes`, appended by `Register` under the plugin's state. Cut with PGN3's
   door step, not before: nothing else needs it.
   **The seam stands:** `Routes(door *Handler) []Route` is cut in
   `internal/api` (`routes_seam.go`). The tasks' seventeen rows are the
   plugin's (`internal/ext/tasks/routes.go`), built for the door by one
   spread at their place in the table (`extensionRoutes`) — the table's
   order, the index's and the document's do not move — and mounted by
   `Register` under the plugin's state, as `gates` mounts every line of a
   plugin's group. The handlers stay the door's methods (`internal/api`),
   exported by name, until the handlers' move.
6. **The console's four places as one module.** A page registers in four
   literals of `internal/adminui/ui/src`: the rail's `SECTIONS`
   (`shell.jsx:52`; the tasks' row at `:63` names its plugin), the palette's
   groups (`:79`), the route's map `SCREENS` (`:100`) and a `*-data.js`
   module (15 to-day). One module a plugin owns —
   `ui/src/plugins/<id>/index.jsx`, exporting its section, its screen and its
   data — and `shell.jsx` imports a list of them: the front-end's `All`. The
   build stays one bundle (`static/`, bound to `ui/` by its hash), so a plugin
   off is hidden at run time by `/me`, as to-day. Cut with PGN3's console step.


**The ledger.** A plugin's migration is inside the binary's list or
nowhere: `//go:embed migrations/*.sql` (`internal/store/postgres/migrations.go:11`)
is the one way a table is made, and a table made at a start by `IF NOT
EXISTS` is refused by `capsa doctor` and by a backup's replay. The tasks' file
is `0005_task_leases.sql` and **stays where it is under its name**: the ledger
judges a row by the file of its own number, its name and its checksum, so a
move is a changed file. The sequence is the binary's (24 files, `0001`–`0026`,
two numbers unused, `0020_plugins.sql` the registry's own), and a second
plugin's file takes the next number in it.

**A plugin's setting.** To-day a `CAPSA_*` is three edits in the root: a
field and a validator, a row of `configSettings` (`cmd/capsa/config.go`), a
line of `.env.example` — bound by `TestEnvExampleListsOnlyWhatTheServerReads`.
In the contract `Info` carries the plugin's settings — a name, its default and
its parser — and the root's reader, `Validate` and the config command's table
walk `plugin.All`. The `.env.example` line stays a line of the file: the
template is a person's read.

## 5. The migration of tasks — the order as it landed

Structure never behaviour; a type alias for every moved name; the tests of
the blast radius green before the first edit; one pull request of 100–500
lines a step. The package is `internal/ext/tasks`: a plugin's package lives
under `internal/ext/<id>`, importing the sdk, `okf`, the doors that mount
it and the store's types — and, while the domain stands in the service, the
service — and never a sibling plugin
(`internal/ext/tasks/tasks.go:3-8`). The order below is the tree's log, not
the plan's: every file and line was read on `main` at `6646483a`
(2026-12-22), and the command beside a figure is the one that read it.

| # | The step as it landed | Where it stands | What it needed |
| --- | --- | --- | --- |
| 1 | **The registration** — `a97b8bff` (2026-12-22). The registry's entry carries the tasks' extension: its `Rules()` spells the core's rule again, and the table keeps the core's. | `internal/ext/tasks/tasks.go:19-36` — `Plugin`, `New`, `Rules()` answering one rule (`okf.TaskType`, okf's five statuses, `Current` false, `Leased` true), `var _ sdk.Extension`; `internal/plugin/plugin.go:116-128` (`Attach` — a second call for an id replaces, never appends) and `:130-140` (`Rules` walks `All`); `wiring.go:368-372` — the composition root's `plugin.Attach(plugin.Tasks.ID, tasks.New())` in `NewService`. | `Entry.Ext` (`plugin.go:43-46`) and the table of the types' rules (`internal/store/type_rules.go:19`, §4's third row). |
| 2 | **The MCP door** — `40a8d54b`, `d4e12a7a` (2026-12-22). The needs of a handler at the door are one interface a plugin's rows are built with. | `internal/mcp/door.go:13-46` — `Door`: `RequireScope`, `Fail`, `Invalid`, `NotFoundResult`, `NotFoundAnswer`, `CallerOf`, `CutText`, `MaxResultBytes`, `Log`, `PageCursor`, `TaskPage`, `Service`; `:49` — `*Server` is its one implementation. | §4's first row, the tools' table. |
| 3 | **The tools' rows** — `47c48d79`, `d706787f` (2026-12-22). Five rows built with `Gated` for the door's `Door` at the mount; the handlers in the plugin's package, over the service. | `internal/ext/tasks/tasks.go:38-53` — `Tools(door mcp.Door)`: `task_list`, `task_claim`, `task_create`, `task_update`, `task_note`, and `var _ mcp.ToolGroup`; `internal/ext/tasks/tools.go:19-23` — the handlers are methods of one `tools` a mount; `internal/mcp/server.go:431-441` — `extensionLines` asks every entry's `ToolGroup`. | The registration, the door. |
| 4 | **The routes' rows** — `d2851761`, `fc9b340f`, `88f490fd`, `6eb397c5` (2026-12-22). Seventeen rows are the plugin's; the handlers stay the door's until the handlers' move. | `internal/api/routes_seam.go:12` (`Route`), `:20` (`Routes`), `:27-35` (`OnBoth`, `OnConsole`), `:43-51` (`Doc`); `internal/api/v1.go:212-228` (`extensionRoutes`) and `:349` — one spread at the rows' place; `internal/ext/tasks/routes.go:22-50` — twelve `OnBoth` and five `OnConsole`, the handlers the door's methods (`:19-21`); `tasks.go:55` (`var _ api.Routes`). | The registration, the seam `Routes`. |
| 5 | **The passes' rows** — `db98aa0b`, `b49afb5c` (2026-12-22). Two rows are the plugin's, built for the door that owns the worker's list; the domain the service's. | `internal/worker/passes.go:22-41` (`Pass`), `:45-54` (`Place`), `:69-77` (`NewJanitor`, `NewStartPass`), `:85-99` (`Door`), `:105-107` (`Passes`); `worker.go:57-59` (`withoutOff`), `:62-64` (`workerPasses`), `:71-92` (`allPasses` asks `plugin.All` once and sets each row's `Plugin` from the entry); `internal/ext/tasks/passes.go:15-20` — `release-expired-tasks` in the janitors' block, `fill-task-ranks` at the start; `tasks.go:57` (`var _ worker.Passes`). | The registration, §4's second row. |
| 6 | **The documents** (2026-12-22) — this section, [plugins.md](plugins.md) §1's first sentence, and the rows of the tree's map (AGENTS.md). | Here. | 1–5. |

**Three rows of the plan are no step, and each stands where it stood**
(read 2026-12-22):

| Not a step | Where it stands | What it would take |
| --- | --- | --- |
| **The domain** — a candidate for the owner's plan, not a step taken | `internal/service`: nine `task_*.go` (`task_caller`, `task_claim`, `task_close`, `task_context`, `task_create`, `task_edit`, `task_janitor`, `task_list`, `task_notes`) beside `tasks.go` — ten files (`git ls-tree`). The plugin's rows reach it through the door alone (`internal/ext/tasks/passes.go:27`, `:44`; `tools.go:22-23`). | `sdk.Host` (`sdk/host.go:12`) and the store's task family, with the doors edited none: `service.TaskCreate` and its siblings become aliases that call the plugin's. |
| **The storage** | Nothing moved: `internal/store/tasks.go`, `task_notes.go`, `task_rank.go` (3); `internal/store/postgres/tasks.go`, `task_announce.go`, `task_janitor.go`, `task_leases.go`, `task_notes.go`, `task_queue.go`, `task_rank.go` (7); the suite's eight under `internal/store/storetest/` — `seed_tasks.go`, `tasks.go`, `tasks_claim.go`, `tasks_identity.go`, `tasks_lease.go`, `tasks_notes.go`, `tasks_queue.go`, `tasks_rank.go` (`git ls-tree`). `0005_task_leases.sql` stays (§4, the ledger). The family's interface stands composed in `Store` as `store.Tasks` (`internal/store/store.go:344`, embedded at `:32`); no `TaskFamily`, `TaskStore` or «task family» is named in `internal/store/`, `sdk/` or `internal/ext/` (`git grep`, no match). The plugin imports the store for its types, its sentinel error and its scope constants (`internal/ext/tasks/tools.go:15`, `:484`; `context.go:10`; `routes.go:24-30`). | The files behind the family's interface: the suite's files move as they are and call their function beside the store. |
| **The page** | `internal/adminui/ui/src/plugins/` exists not (`git ls-tree`). The Board is `board.jsx`, `board-data.js`, `board-table.jsx`, `board-table.js`, `board-table.css` and `board.css` under `internal/adminui/ui/src/`; `plugins.jsx`, `plugins-data.js` and `plugins.css` there are the console's Plugins screen. | §4's sixth seam, not cut: one module a plugin owns, `ui/src/plugins/<id>/index.jsx`. |

Two other rows of the plan are not steps either. The vocabulary is a fact:
`okf/tasks.go` stands and nothing moved. **The linter's lines were no step:**
no line of `okf/lint.go`, `okf/lint_file.go` or `okf/tasks.go` names `sdk.`
(`git grep -c`, no match) — the literal stands, though the table it was to
read does (§4's third row).

The registration is the first cut: the entry carries the extension, its
`Rules()` spells the core's rule again and the table keeps the core's — a
type named twice keeping its first rule — and the domain stands in the
service. The tools are the second cut: five rows built with `Gated` for
the door's `Door` at the mount, the handlers in the plugin's package over
the service; the tests of the door stay in its package and read the tools
through the registry. The routes are the third: the rows the plugin's, the
handlers the door's until the handlers' move. The passes are the fourth:
the rows the plugin's, the domain the service's.

**The setting's effect is built at its three doors and named by the doctor;
three places ask by hand.** By hand, to-day: the hook's
brief asks `svc.PluginOn(plugin.Tasks.ID)` by name
(`cmd/capsa/hook.go:154`); the agreement's rule names the group
(`internal/mcp/server.go:152`, `:289`); the table's spread names the group
at its place (`internal/api/v1.go:349`). The registry's, to-day: the tools
(`internal/mcp/server.go:431-441`), the passes (`worker.go:57-64`) and the
routes (`internal/api/v1.go:212-228`), which `gates` mounts under the
plugin's state (`internal/api/admin.go:166`). The setting itself is read in
the root (`config.go:546`), parsed by the registry
(`internal/plugin/plugin.go:300`), validated again (`config.go:1269`) and
shown and exported by the config command (`cmd/capsa/config.go:152`,
`:157`), and the doctor names the ones on (`doctor_database.go`).

## 6. What is not in v1

| Not in v1 | Why |
| --- | --- |
| **An out-of-process plugin** — Go's `-buildmode=plugin` | The package's documentation (pkg.go.dev/plugin, go1.27.5, read 2026-12-20): supported on Linux, FreeBSD and macOS alone; «poorly supported by the Go race detector», and the tree's every test kind runs `-race` (AGENTS.md §5.8); a crash is likely unless the application and every plugin share the toolchain version, the build tags, the flags and the source of every common dependency — «in practice … must all be built together». The recommendation there is a blank import and a static executable: what a compiled-in plugin is. |
| **A gRPC or an MCP server as a plugin** | An external tool reaches capsa as a client of `/mcp` or `/api/v1`, with a token and its scopes — that is the contract for what runs in another process, and it is versioned as [mcp.md](mcp.md) and [api.md](api.md) say. Nothing of it needs the plugin's contract. |
| **A plugin's migration outside the binary's ledger** | §4, the ledger. |
| **A console built from more than one bundle** | The page is one Vite build whose hash is bound to `ui/` by a test; a second bundle has no registry at build time (`/me` is read at run time). |
| **A plugin's CLI command** | The root's tree is one list (`cmd/capsa/root.go`); a plugin's command would be a `newXCmd` under its state, and the tasks need none: little is to be gained (ARC1 §4b (e)). |
| **A hot-loaded plugin** | A plugin is compiled in ([plugins.md](plugins.md) §1); nothing is loaded at run time, and §6's first row is the reason. |

## 7. Looked up, never recalled

| The claim | The page | The day |
| --- | --- | --- |
| A nested module's tags are prefixed by its subdirectory; a module zip excludes nested modules; a replace applies in the main module alone; a major suffix from v2; v0 is unstable | https://go.dev/ref/mod — «Module paths», «Module directories within a repository», «Versions», «replace directive» | 2026-12-20 |
| The `plugin` package's warnings: the platforms, the race detector, the same toolchain and sources, the blank-import recommendation | https://pkg.go.dev/plugin (go1.27.5) | 2026-12-20 |
| MAJOR on an incompatible change, MINOR on a compatible addition and on a deprecation, «at least one minor release that contains the deprecation» before a removal | https://semver.org/spec/v2.0.0.html | 2026-12-20 |

Not looked up, so not said: the workspace mode's text of the reference beyond
its `go.work` mentions; whether a fork's module path may keep importing
`internal/` — the ruling of §2.2 does not stand on either.
