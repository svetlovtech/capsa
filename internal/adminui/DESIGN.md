# capsa admin: the console's design

A reference for a change to the console. `ui/src/styles.css` is this file's
projection; where they differ, this file wins. The landing page has its own
[site/DESIGN.md](../../site/DESIGN.md).

The console is a React application with twelve screens behind a login: seven
sections in the rail, a section of two screens (System) or three (Memory, Activity)
carrying a switcher between them.

## The direction

- A screen is a user's task. The rail names seven tasks, not the API's listings.
- The first screen, Today, answers before a section is chosen.
- A listing two screens showed has one home.
- A figure that is wrong is said once, with its remedy.
- Every stamp is an age; the stamp itself is in its title.
- The owner's case is a person who works through agents and comes back weeks later.
- Three users: the owner (is it healthy, what is in it, who changed it), the
  developer of agents (why the search returned this), the operator (what waits,
  who holds what).
- Words: archival, precise, calm. *capsa* is Latin for a scroll-case.
- A data tool, not a brochure: cards with a border and one radius on a warm neutral
  ground, an indigo accent, the system sans for text and monospace for data. No
  gradient on a surface; one shadow, under the dialog.
- Two signature moves: the finding-aid viewer (a bundle as two panes, the catalogue
  and the document) and the hit's margin on Search — a figure in tabular type,
  never a coloured bar or a pulsing dot.

## The seven tasks

| the task | where it goes |
|---|---|
| (a) what did my agent remember this week | Notes: the episode log is the list, with a window, an actor and a text filter; the tick on the same row |
| (b) find the note about X | Notes' text filter; Search keeps to concepts, which the agent's tool answers |
| (c) is the search any good for Y | Search |
| (d) what waits, triage it | Notes: the mark on the row, the outcome in words |
| (e) who holds which task | Tasks: `/board` is every bundle's board, a bundle's own under it |
| (f) a token, the least scope | System — Tokens: a preset («reads only», «reads and writes»); the tool groups a field after Bundles |
| (g) is it healthy; what did the last query cost | Today's sentence of health; System, one cause and one remedy; the last query is the first row of Activity's «What was asked» |

## The navigation

The rail names the task and a route keeps its screen's name: no route moves, so a
bookmark opens what it did. The sections are `SECTIONS` and the screens `SCREENS`
in `ui/src/shell.jsx`; the switcher is `ui/src/switcher.jsx`.

| section | routes, and the heading a screen keeps | the task | what it reads |
|---|---|---|---|
| Today | `/` — Today | what happened since I was here; which task is open and who holds it | `/healthz`, `/status`, `/changes`, `/bundles`, every bundle's board, a bundle's episodes |
| Search | `/search` — Search | is the search any good for Y; what the agent gets | `/search?mode=…`, `/status`, `/bundles`, `/queries` |
| Memory | `/browse`, `/browse/<slug>/…` — Browse, the catalogue; `/map`, `/map/<slug>` — Map; `/hygiene`, `/hygiene/<slug>` — Hygiene | what is in it: find a concept, read it, fix it; a bundle at a glance; where its mess is | a bundle's concepts, a concept with its chunks, versions and lease; a bundle's graph; the hygiene and the lint report |
| Tasks | `/board` — Board; `/board/<slug>` — `Board · <slug>` | who holds which task, until when; what is blocked by what | the bundles, every bundle's board, the transitions, `/audit` for the poll |
| Notes | `/queue` — Queue; `/queue/<slug>` — `Notes · <slug>` | what did my agent remember; what waits, and triage it | `/status`, `/bundles`, a bundle's inbox and episodes, the mark |
| Activity | `/logs` — Logs, the feed; `/pulse` — Pulse; `/replay`, `/replay/<slug>` — Replay | who changed what, when; what the agents asked; is the memory alive; how does the memory work | `/changes`, `/audit`, `/queries`; `/pulse`; for Replay a bundle's graph, its change feed, its episode log and the query log |
| System | `/state` — State; `/tokens` — Tokens | is it healthy; a token; a bundle | `/healthz`, `/status`, `/stats`; `/tokens`, `/bundles` |

The rail, 220px wide at 960px and more:

The rail, 220px wide at 960px and more: the brand, the sections with the current
one marked (`aria-current`), who is signed in and Sign out at the foot, which asks
once in the dialog. The switcher stands under a screen's lede and marks the route's
own: **Catalogue · Map · Hygiene**, **The feed · Pulse · Replay**, **State · Tokens**. The
route is the URL; a render moves the focus to the view's heading; an unknown route
offers the way home. Under 960px the two panes stack. Under 760px the rail is one
control in the bar's one row, «Menu · <the current section>», opening the sections
as a list under it: Escape closes it and returns the focus to the control, and a
change of route closes it.

**The palette** opens over any screen: Ctrl+K (⌘K on a Mac), which also closes it,
`/` where no text control has the focus, or «Find…» in the rail and in the narrow
menu. One field over the seven sections, the screens and every bundle's
concepts, whatever their status; under two characters the screens alone, then at
most five screens, three bundles and eight concepts, the best match of a path, a
name, a title or a description first and on a tie a current concept. A query is
read as typed, then in look-alike writings (`сасне/снеск-тор` is `cache/check-top`)
and on the other keyboard's layout (кгт is `run`). The index is kept in memory for
sixty seconds and nothing in the browser. The arrows walk the rows, Enter opens,
Escape closes and returns the focus; a choice goes through the leave guard, as
every link does.

## The screens

A wireframe shows a screen's own content at 1440px; the rail is on every one.
Capitals are a label, `monospace` a datum, `…` a row cut for the page.

```
capsa admin                    <the screen>          127.0.0.1:8116
WORKSPACE    Today ◀ · Search · Memory
OPERATIONS   Tasks · Notes · Activity
ADMIN        System
owner · Sign out
```

**Today** (`/`). One sentence of health from `/healthz` and `/status` — each figure
a way to the screen that says more, the one that needs the person in the warning
ink; a waiting note is the queue's normal state, never a warning. The hero's
figure is the share of the chunks with a vector of the configured identity. Then
the newest eight changes; **the open work**; each bundle's newest three notes and
the sections. A mount reads, a reload reads again; nothing is polled.

The open work is the agent's brief made for a person: the tasks in progress of
every bundle first, the oldest claim first — who holds each, since when, until
when — then the open ones in the board's order, «ready» or «blocked by N». At
most eight rows, each a link to its bundle's board; a bundle with more than the
card shows says «and K more», the way there too. The heading line is «N in
progress · M open» over the bundles that answered; with no task anywhere the
card says «No task is open» and names the Board — no dead end. Nothing is
claimed here: a claim is the Board's. The card reads `/bundles`, then each
bundle's board once, as a group of `/board` does; a bundle whose read failed is
named in one line and the others stand.

```
Today
KNOWLEDGE INDEX   80%  [stack]   │ Totals: Bundles 3 · Concepts 412 · Notes waiting 6
capsa is answering. Search by words alone — no embeddings provider; 400 of 500 chunks
indexed; 6 notes wait. The index: System            (400 of 500 chunks indexed)
Bundles   Browse                  │ What the agents changed
Name · Concepts · Indexed         │ 2 min  agent  task.claim
guide  230  1,480 / 1,480         │ 2 min  agent  task.done
paper  182    980 / 1,020         │ … (eight rows)
The open work          Every board│ What the agents remembered  Notes
2 in progress · 5 open            │ guide, 3 notes: 2 min agent The m…
Write a legend         held by p… │ paper, 3 notes: 1 day agent A re…
tasks/legend · guide since 22 min │
Check the proofs             ready│ The sections: Search · Memory · Tasks ·
tasks/proofs · guide              │ Activity · System
Draft the index       blocked by 2
tasks/index · paper
guide · and 4 more
```

**The login.** A form with two fields and one button; the focus lands on the
login. The wrong password is one answer, the focus back on the password; four
failures of one login or one peer inside a minute are throttled with
`Retry-After`. A session ended from outside the page makes the next request return
to the form, which keeps the route it came from.

**Search** (`/search`). The legs — vector and word — are chosen side by side,
with the limit and the bundle; the reranker is a control only while `/status`
names one, and a leg without its provider is named and cannot be chosen. One
table a leg, never merged or sorted across: the legs' scores are not comparable.
A table's head names the mode, the reranker and the latency, and says when the
answer is a fallback or is flagged low confidence. A hit: its place, its score
(the vector's in small under the reranker's), the source as a chip with a text
label, the text as the agent reads it, the model that made the chunk's vector or
«pending», the path, and «more like this chunk»; a hit opens the concept at its
chunk (`#chunk-<ord>`). «What the agent gets», closed under a table, is the answer
as `memory_search` shapes it. The query is content: it lives in the page's memory
alone, never in the address, a link or a history row; the request is
`GET /api/admin/search?q=`, whose query string carries the text.

```
Search
Run the query an agent sent and read each hit …
Query  [ when do the proofs have to be checked          ]
Legs   [ ] Vector — no embeddings provider    [x] Word
       Limit [5 ▾]   Bundle [Every bundle ▾]        [Search]
Word   fts · 6 ms · 4 hits
     #1   1.835   Proof deadline
    (word)       Send the proof to the printer by Friday …
                  guide/proof-deadline · Decision · v1
                  Open in the reader · More like this chunk
     #2   0.404   Cover design …
▸ What the agent gets · 1,618 bytes
```

**Memory — the catalogue** (`/browse`). The bundles with their counts, then a
bundle as two panes. The catalogue is read whole — the concepts and the tasks —
and filters in the page by type, status and prefix, with «Current only» (draft or
stable, and not a Task; off by default). Columns: Path, Status, Type, Version; a
column the pane cannot hold whole is not shown. The prefix and the type are the
route's query (`?prefix=<folder>/`, `?type=<type>`): the URL is the filter. A
task's chip is its lifecycle in words — `open`, `in progress`, `done`, `failed` —
and a task opened from the board finds its row selected.
```
Memory
Catalogue · Map · Hygiene
All bundles                         │ print-run
Prefix [howto/        ]             │ First print run
Type   [Every type   ▾]             │ A sample project decision …
Status [Every status ▾]             │ Reader · Raw file · Edit
                                    │ 3 of 3 · Previous · Next
[ ] Current only                    │ Path print-run · Type Decision
Second print run  Dec.              │ First print run
  decisions/second-run              │ Order 250 copies for the first print run …
Check the proofs  Task              │ Chunks 1, pending · Versions v1
  tasks/proofs     open
First print run   Dec.
```

**The line through the list** (`walker.js`). A concept opened from a list has a line above its facts: where it
stands in the list, and Previous and Next. The lists are the catalogue's rows, the Search's hits and the Map's
list. `j` and `k` are the two ways. Escape returns to the list: to the catalogue's row, or to the Search with its
results as they were, with nothing asked again. The order lives in the page's memory alone; a concept opened
another way has no line.

**The reader and the editor** (`reader.jsx`). The body is drawn through a
reading subset of CommonMark, as DOM nodes only; two headings or more earn a
table of contents. «Raw file» is the verbatim content. Under the facts: the
chunks (a number, a heading, a size, the model or «pending» — never the text,
never the vector) and the versions, newest first, one readable beside the current
one; «Restore this version» asks once and writes a new version through the
editor's path. A task in progress carries a `Lease` fact (who holds it, since
when, until when; never the token's id). The editor is the whole file in a
`textarea`; Save and Ctrl+S send `expected_version`, the version the editor
opened. A 409 is answered in place with two ways out, each asking once: load the
stored version, or overwrite anyway. Leaving an edited concept asks through the
browser's own confirm.

**Memory — the map** (`/map`, `/map/<slug>`): «The views». It is reached from the
switcher and from the catalogue's head, never from the rail on its own.

**Memory — Hygiene** (`/hygiene`, `/hygiene/<slug>`). Where the mess of a bundle
is. `/hygiene` is one row a bundle the token may read — the slug, its concepts,
the signals of a mess (islands, unknown keys, giants, missing targets), the
lint's errors and warnings, the episodes waiting. `/hygiene/<slug>`: the counts
as figures, then by folder, by type and by writer, the unknown keys most used
and the five most wanted missing targets — every count a way to where it can be
acted on. The findings are on the same screen: `GET /api/admin/bundles/{slug}/lint`,
read once and paged on the page, fifty rows a page, errors first. The safe fixes
are one button behind the dialog, `POST /api/admin/bundles/{slug}/lint/fix` with
`apply`; no other fix is made here, and the screen describes no rule (`capsa
lint --rules` does).

**Tasks** (`/board`, `/board/<slug>`). Five columns: open, in progress, done,
failed, cancelled. A card: its place in the margin in tabular figures, the title,
the path, what it waits for, the holder (since when, until when), the notes'
count and the newest note; the first ready card of Open carries «Next for
task_claim». The grip at a card's left edge takes the arrows; the pointer drags
second; nothing is animated. A drag is a wish until the answer comes: a refused
move is an alert naming the card, the column it stayed in, the reason and the
holder. Cancel and fail ask once in the dialog; reopen and a reorder do not.
`/board` is every bundle's board — a group for each bundle that holds a task, ten
cards a column — and `/board/<slug>` is one bundle's, fifty a column. One timer
polls `/audit` every 5 s while the tab is shown: «Updated N s ago», never a
pulsing dot; there is no «Refresh», a write of a board is followed by its own
read.

```
Tasks
Every bundle · guide               4 tasks: 2 open, 1 in …
[New task]                                  Updated 3 s ago
OPEN 2 ────────────── IN PROGRESS 1 ────────── DONE 1 ────
┃1 Check the proofs      │1 Write a legend          │1 Proof…
┃  tasks/proofs          │  tasks/legend            │  done 2…
┃  waits for nothing     │  Held by proof · walk@…  │
┃  [Next for task_claim] │  since 22:06 UTC         │
┃2 Draft the index       │  until 22:55 UTC         │
┃  tasks/index           │  1 note, 2 min ago: the… │
┃  waits for Check the … │                          │
```

**Notes** (`/queue`, `/queue/<slug>`). The head: how many wait and the oldest
since when; the funnel's two figures as keys on one line. The bar — a window (a
day, a week, a month, all), an actor, a text and «waiting only» — is the
server's: the log's route takes `since`, `actor`, `q` and `waiting` and answers
`total`, so the page says «the newest 50 of N». A row is a note with its text on
it and the tick on the row; a marked note carries its outcome in words and the
concept it became. The outcome is three radios: written into a concept, no
change, review. «Nearby» — the groups by likeness that `memory_inbox` answers an
agent — is open under the log when a provider makes them. The mark changes no
concept, and the notes stay.

```
Notes
Every bundle · guide · 6 notes wait, the oldest 5 minutes ago
By age: 6 under a day · Out in 30 days: nothing
Window [A week ▾]  Actor [Every actor ▾]  Text [         ]
[x] waiting only
[ ]  2 min  agent  The guide's map needs a new legend for the weekend routes: three
                    symbols, one colour
[ ]  2 min  agent  TODO for next week: ask the print shop …
[ ]  2 min  agent  A reader wrote that the cover washed out …
    1 day  agent  ✓ Written into a concept · decisions/secon…
    1 day  proof  ? Review — a person should read it
Mark selected   ( ) Written into a concept   ( ) No change
                (•) Review — a person should read it   [Mark]
▸ Nearby — the notes by likeness, with candidates
More (the newest 50 of 212)
```

**Activity — the feed** (`/logs`). A head of figures over the last 30 days — the
writes, the share of the searches that came back empty, the latency's p50 and
p95 — and one timeline (a lane a kind, a column a day; a day opens Pulse on it).
Under it three lists, none with a primary button: the change feed (time, kind,
actor, bundle, path and version, newest first; a row opens what it changed; the
first page is one request; Live is a switch polling from its cursor every 5 s
while the tab is shown, with «updated N s ago»); «What was asked», the query
log's one home («Run again» opens Search at `/search#again-<id>`, the row read by
its number; no link carries a query text); and the audit rows, the
installation's own (sessions, tokens, imports), which the feed does not carry.

**Activity — Pulse** (`/pulse`) and **Activity — Replay** (`/replay`, `/replay/<slug>`):
«The views».

```
Activity ◀
The feed · Pulse · Replay
30 days: 41 writes · 12 % of the searches empty · p50 9 ms
▁▁▂▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁█   a column a day
CHANGES   Kind [Every change ▾]  Bundle [Every ▾]  Actor [Every▾]
2 min  agent  task.claim   guide  tasks/legend  v2 · 17
2 min  proof  task.note    guide  tasks/legend  …
WHAT WAS ASKED   Tool [Every tool ▾]   Mode [Every mode ▾]
2 min  memory_search  fts  6 ms  4 hits  1.835  …   Run again
AUDIT ROWS   27 · user:owner · session.login · …
```

**System — State** (`/state`). Nine figures, each read against the route's own
answer, the age on every figure: search, chunks with a vector, notes waiting, the
concepts, the bundles, the chunks pending, the tokens, capsa's memory, and the
content's figure, which says how the data is protected — the host's way
([docs/hardening.md](../../docs/hardening.md)). Then the indexing a row a bundle
and «Latency by tool» (`/stats`). Polled every 5 s while the tab is visible. One
cause, one remedy: an «Issue:» line stands once, under the figure the cause
belongs to, and names a setting or a command only where it can do it; notes
waiting are never an issue. With no embeddings provider the Search figure says
«words only» and carries the Issue — the two settings, then `capsa index` — and
«Chunks with a vector» says «the same cause as Search». A provider that is set and
fails carries a class, never a message (a provider's message can echo a key); the
class is the server's memory of its last indexing pass, and one the page does not
know reads as `other`.

| `provider_error` | the Issue under «Search» |
|---|---|
| `unauthorized` | the embeddings endpoint refused the key. Set `CAPSA_EMBEDDINGS_API_KEY` to a key it takes, then run `capsa index`. |
| `unreachable` | nothing answers at the embeddings address. Check `CAPSA_EMBEDDINGS_BASE_URL` — no server listens there, or its name does not resolve — then run `capsa index`. |
| `timeout` | a request to the embeddings endpoint ran out of its time. Check that `CAPSA_EMBEDDINGS_BASE_URL` answers, give `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` more time or serve a model this host can answer in time, then run `capsa index`. |
| `refused` | the embeddings endpoint would not take the request — a model it does not serve, or a text it will not take. Check `CAPSA_EMBEDDINGS_MODEL` and the newest rows in Logs, then run `capsa index`. |
| `other` | the embeddings provider failed in a way this page does not name. Check `CAPSA_EMBEDDINGS_MODEL` against what the endpoint serves and the newest rows in Logs, then run `capsa index`. |

```
System
State · Tokens
capsa is answering. Version 0.2.1-… · Updated just now   Refresh
SEARCH                 CHUNKS WITH A VECTOR   NOTES WAITING
words only             0 of 6                 6
⚠ No embeddings        the same cause         the queue's normal state →
  provider is set.
  Set CAPSA_EMBEDDINGS_BASE_URL and CAPSA_EMBEDDINGS_MODEL, then run capsa index.
CONCEPTS 7 · CONTENT: how the data is protected · BUNDLES 1 · …
INDEXING BY BUNDLE   guide · 7 concepts · 6 chunks · 0 vectors
LATENCY BY TOOL      memory_search · 7 calls · 11.6 ms · 3.4
```

**System — Tokens** (`/tokens`). Two tables and two forms. A token's row: the
name, the prefix, the scopes as chips in the form's order, the tool groups as a
second line of the Scopes cell, the bundles or «all», created, last used, active
or revoked; the revoke is behind the dialog. The minting form: a name; the
preset above the scopes as three radios («reads only», «reads and writes»,
«custom»), read back from the checkboxes; the bundles; the tool groups as a text
field. A name already taken is said beside its field with the reason, the typed
text kept. The minted token is one dialog that cannot be opened again, the token
selected whole, with a copy. A bundle is deleted behind a dialog that takes the
slug typed in a field of its own — the one destructive mass operation of the
console.

```
System
TOKENS                                        BUNDLES
name       scopes      bundles  last used     guide · 7 concep…
reviewer   read write  all      2 min ago     [New bundle]
proof      read        guide     never        slug [         ]
agent      read write  all      1 day ago           [Make]
NEW TOKEN                               ┌ Delete guide ─────┐
Name [          ]                        │ Type the slug to  │
(•) reads only  ( ) reads and writes     │ confirm: [      ]  │
( ) custom                               │ 3 concepts, 6 chu… │
the scopes as checkboxes     [Mint]      │          [Delete]  │
                                         └───────────────────┘
```

**The palette**, the browser's own dialog; behind it the screen stays as it was.

```
Find a concept, a bundle or a screen
[ check-top                                                          ]
SCREENS
Tasks         Who holds which task, until when; what is blocked by what
CONCEPTS
press/cache/check-top   Check the top of the cache               ◀
press/tasks/print-run   Ask the shop for the second run's price   open
        ↑ ↓ choose · Enter open · Esc close                   3
```

### The states

Every screen has each of the five.

- Loading: the frame at once and each list saying «Reading the feed…» in the
  muted ink. No skeleton, no spinner.
- Empty: what is empty, why it may be, and one way forward — «Clear» for a
  filter's, a wider window for a window's.
- An error: the API's `detail` with its status, the rows that were read staying
  under it, and «Try again». A 409 keeps what was typed and names the two ways
  out; a 500 shows a sentence of the console's own, never the engine's message.
- Long: a path breaks between segments and a slug never breaks; a title and a note
  stop at two lines with the whole one click away; a list is the newest fifty with
  «More (… of N)»; a table scrolls inside its wrapper, its first column staying.
- Without a provider: said once, where the screen stops, with a link to the one
  cause on System.

| the screen | empty | long |
|---|---|---|
| Today | «Nothing has changed since the bundle was made»; «No task is open», naming the Board; a bundle without a note shows no block | eight changes, eight tasks, three notes a bundle |
| Search | before the first search the lede says what to do; no hit: «Nothing in the words' index matches — try the words an agent would use, or another bundle» | a hit's text is the chunk as the agent gets it |
| Memory | «This bundle has no concept yet. New concept is the way in.»; a filter without a match: «Nothing matches these filters. Clear them to see the whole bundle.» | the reader's measure is 72ch; the versions newest first |
| Tasks | on `/board`: «No bundle holds a task yet», naming the way to a bundle's board; on `/board/<slug>`: «No task in this bundle yet — New task makes the first» | a column scrolls inside itself; a card's note is two lines |
| Notes | «Nothing waits in guide», the window named — an old note is found by widening it | the log the newest fifty |
| Activity | no change in the window: the window named, «Widen»; «No search in the log yet» | the feed pages by its cursor; the query log the newest fifty |
| System | «No search in the log yet» where «Latency by tool» has no row | nine figures in rows of three under 1024 |

### Density and type

| the place | the type |
|---|---|
| a view's heading | the sans, 27 to 36px with the width; the lede under it at 14px in the muted ink, one sentence saying the task |
| a card's heading | the sans at 15px, semibold |
| a row | the sans at 14px for a name and a note's text; the mono at 12–13px for an age, an actor, a path, a figure; numbers right in tabular figures; a row 32 to 39px |
| a figure | the mono at 24px, its label in the sans at 12px in capitals; its reason and remedy in the sans at 13px |
| a control | the sans at 13px in a 4px radius; one primary a view; the loud red on a destructive confirm alone |
| prose | the sans at 14px/1.65, a 72ch measure |

Above the fold — 900px high at 1440 — a screen answers its task without a scroll:
Today in its hero and its totals, Search in its form and first hits, Notes in its
bar and first rows, System in its sentence and figures, Tasks in its first card of
Open. Nothing decorative stands above a first row.

### The narrow screen

Under 760px: the rail is the one control of «The navigation»; the board is a list
by a status — a select with the columns' names and counts, one column's cards as
rows, the lease never clipped. A table's first column stays while the rest scrolls
inside the wrapper (`position: sticky`); the wrapper's cut edge is a rule of the
strong border; a cell's side padding is the small one, so the hours of the latency
are whole on a 360 phone. A note's text is the row's full width; a figure and its
reason stack; Pulse's timeline names its last day whole at every width.

```
≡ capsa   Menu · Tasks         Sign out
Tasks · guide
[In progress ▾] · updated 3 s ago
1  Write a legend
   tasks/legend · held by proof
   since 22:06 UTC · until 22:55 UTC
   1 note, 2 min ago: the cover st…
```

A cell never narrows below its least width: four of its characters and its side
padding (`styles.css`, `:where(.table th, .table td)`; a class's own `min-width`
wins over it); a path's is twelve (`logs.css`, `.table td.logs-path`); the line of
a token's tool groups is 7rem (`tokens.css`, `.cell-note`). A table whose columns
do not fit scrolls inside its wrapper. The price is named: Tokens' columns sum to
617px at 820, where the wrapper is 544, so its table is cut there by 73px
(measured in headless Chromium at 390, 360 and 820, 2026-12-07).

### Time

`When` (`ui.jsx`) stands on every screen where a stamp does: the age in the body,
the stamp in the title, in the browser's zone (`<time datetime=…>`). «just now»
under a minute, then the larger unit rounded — min, hour, day, week, month (thirty
days). A time ahead of the clock is «in N min» (a lease's end: «since 2 min ago ·
free in 5 min»); an absent or an unparsable time is «never» on Tokens' Last used
and «—» elsewhere. Ages are computed as a page renders; no timer redraws. Not a
stamp: a chart's days are a scale (`dayKey`, the server's UTC days), and Board's
«Updated N s ago» is the poll's line, in seconds.

### The dead ends

- A route with the file's extension (`…/browse/guide/print-run.md`) is answered
  with the application, never a bare «not found»: the server answers every path
  outside `assets/` whose last segment is not a hidden name, and the router strips a
  trailing `.md` from a concept's path (`internal/adminui/ui.go`, `Handler`). An
  unknown asset stays 404; a literal `..` is the mux's redirect.
- A token's name already taken is a 409 in the form with its reason.
- A task opened from the board finds its row in the catalogue.

## How it is built

The sources are under `ui/`: `main.jsx` (the entry), `api.js` (every request to the
admin API), `router.jsx` (the History API; a route is the path under `/admin`),
`icons.jsx`, `ui.jsx` (the shared pieces: the view, the dialog, the alert, the
loading and the failure states, the two panes), `switcher.jsx` (a section's screens
and the switcher), `palette.jsx` with `locator.js`, `app.jsx` (the session and the
shell), and a file a screen — `login.jsx`, `shell.jsx`, `home.jsx` (Today),
`search.jsx`, `browse.jsx` with `reader.jsx` (the catalogue, the reader and the
editor), `map.jsx`, `hygiene.jsx`, `board.jsx`, `queue.jsx`, `logs.jsx`,
`pulse.jsx`, `state.jsx`, `tokens.jsx`. The tokens are the `:root` of
`styles.css`, which carries the shared pieces; a screen whose own pieces outgrow
it has a stylesheet beside it.

The build: `npm run build` in `ui/` (Vite, Node v22) writes `static/` —
`index.html`, `assets/` (one script and one stylesheet, each named with a hash of
its content) and the icon. That directory is committed and embedded, with the hash
of `ui/` beside it; `ui_test.go` recomputes the hash, so `go build` and CI need no
Node and a forgotten build cannot pass. `scripts/finish.mjs` writes the licences
of the packages in the bundle (react, react-dom, scheduler — MIT) at the top of
the script.

The policy: no inline script and no inline style. The stylesheet is a file the page
links, React's styles go through the CSSOM, and a `<style>` is never written. API
strings are text nodes. Nothing is loaded from another origin: no font, no script,
no source map in the binary.

The gate is the login. The first screen is the form (`POST /api/admin/login`);
`GET /api/admin/me` says whether a session is open, and a 401 on any route returns
to the form. The session is a cookie, HttpOnly, that the admin API alone reads;
nothing sensitive reaches a storage of the browser or the page's address. A
session carries the `admin` scope and no bundle restriction. The console and the
login answer a loopback peer alone; from outside is the operator's tunnel or TLS
proxy. Without JavaScript the page is one notice and nothing else.

## Tokens

The palette and the type; «Density and type» says what each screen spends them on.

| role | light | dark |
|---|---|---|
| headings and body | the system sans, legible at 13 to 14px: Segoe UI, the system's own on a Mac, Roboto, Arial | the same |
| data | system mono for slugs, paths, ids, timestamps and figures | the same |
| type scale | ratio 1.2 over a 14px base: 10.5, 11.4, 12.3, 14.9, 17.5, 21, 28; the reader sets its body at 14px/1.65, a 72ch measure | — |
| spacing | 4px base: 4, 8, 12, 16, 24, 32, 48 | — |
| radius | 6px for a control, 12px for a card, a pill for chips only | — |
| shadow | one, under the dialog: `0 15px 50px` at 15 % dark | `0 15px 50px` at 40 % black |
| background, surface, raised | `oklch(0.974 0.004 286)`, `oklch(0.96 0.007 286)`, white | `oklch(0.209 0.014 292)`, `oklch(0.276 0.02 293)`, `oklch(0.246 0.019 294)` |
| text, muted | `oklch(0.27 0.039 290)`, `oklch(0.495 0.029 293)` | `oklch(0.954 0.011 308)`, `oklch(0.766 0.028 302)` |
| border, strong border | `oklch(0.901 0.014 291)`; `oklch(0.633 0.027 296)` — the one line that may be a control's edge, 3:1 or better on every light surface | `oklch(0.351 0.028 296)`; `oklch(0.565 0.025 297)` |
| accent (indigo) | `oklch(0.448 0.143 288)`, its tint `oklch(0.937 0.028 295)`, on it `oklch(1 0 0)` | `oklch(0.814 0.102 293)`, its tint `oklch(0.333 0.055 297)`, on it `oklch(0.253 0.076 292)` |
| focus ring | `oklch(0.518 0.161 289)` | `oklch(0.814 0.102 293)` |
| the poster (the hero card's ground) | `oklch(0.307 0.072 290)`; its inks and its sheets are tokens of their own, the same in both themes | `oklch(0.336 0.068 291)` |
| danger | `oklch(0.493 0.156 15)`, its tint `oklch(0.949 0.024 1)` | `oklch(0.799 0.12 8)`, its tint `oklch(0.312 0.049 360)` |
| warning | `oklch(0.491 0.1 67)`, its tint `oklch(0.956 0.029 81)` | `oklch(0.837 0.102 79)`, its tint `oklch(0.332 0.026 74)` |
| motion | 150ms ease-out (`cubic-bezier(0.23, 1, 0.32, 1)`), opacity and transform only; under `prefers-reduced-motion` the loading line alone | — |

The states always carry a text label; the colour is the second signal, never the
only one. Dark mode is a designed sibling: elevation by lightness, a lighter and
less saturated accent, borders lighter than the surface, off-white text.

## The views

The screens that draw the data as a picture: the map, the pulse, the funnel. A
mark whose meaning is not written here is not drawn.

- A star is a concept: its size the square root of its chunks (3 to 12px), its hue
  its `type` (the name hashed, the same on every load), its lightness its status —
  `stable` bright, `draft` dim, `deprecated` an outline only. A ring marks
  `human-reviewed` and `verified`; a halo of small dots is the episodes waiting
  for it. A line is a link, and one with an end outside the view a faint dashed
  stub leaving the star. Under Near a line is a near edge — a concept's three
  nearest by meaning — in the muted ink, thinner than a link, and no stub.
- Nothing moves unless the user asks, and nothing under `prefers-reduced-motion`.
- Every view answers one question, named in a line above itself, and every mark is
  readable as text: a table or a list under the canvas, reachable by keyboard.
- The data is the admin API's — the top of a ranking, with how many it left out —
  and a node carries identifiers and counters, never a text; no model is called.
  No dependency without a reason; the app ships as one script under a hash.

**The map** (`/map`, `/map/<slug>`). A bundle as a sky: what is in it, how it is
connected, where the islands are. One read, `GET /api/admin/bundles/{slug}/graph`:
in path order while the bundle fits the view's limit, the most linked first when it
does not; a task is not drawn and is counted. The layout is computed once, at
rest, seeded on a spiral; nothing moves after it. The wheel zooms about the
pointer, a drag moves the map, and the arrows, + and − do the same for a keyboard.
A control in the bar, «Links · Near», chooses what joins the stars: the links
until a choice, then the near edges — each concept's three nearest by the vectors
of its chunks — and never both at once. They are read when Near is chosen the first
time (the same route with `?near=1`), kept while the page stands, never polled;
the stars stay where the links' layout put them. A star's reader names its three
nearest with their scores — the cosine, two decimals in tabular figures, never a
bar — each a way to that star. The counts above the canvas say that the near
edges are not made yet, or how many stars wait for the pass — a clause after the
figures, in the body's ink, where it is seen at the first fold; until the answer
is in the links stay, and a read that failed shows its detail with a retry.
A click opens the concept in the reader beside the canvas; a search lights the
stars whose title or path match and dims the rest; the list under the canvas is
the same data. The stars' colours are the canvas's tokens (`.map-canvas`), so the
dark mode is drawn, not inverted. The read is one scan of a bundle's concepts: the
map is not promised at a glance past a few thousand concepts.

**The pulse** (`/pulse`). Is the memory alive — who writes, when, how much — and
what do the queries fail to find? The last 7, 30 or 90 days, in UTC. No request
of its own while its two listings hold their rows: the page counts
`/api/admin/audit` and `/api/admin/queries` (a page of 1,000 each) and asks
`GET /api/admin/pulse?days=` only when a listing is cut at its page or answers
403 to a bundle-restricted admin token. Identifiers and counters only, never a
query's text. The timeline is a lane a kind and a column a day on a square-root
scale; the heat map is weekday × hour, the count as the fill and the share that
came back empty as the danger ink from the top of the cell; under them two lines,
the latency's p50 and p95 an hour, with the empty share on a scale of its own
(0–100 %). A click on a day filters the listings through `?day=`: the URL is the
filter. Three tables carry the same numbers, two closed until a keyboard opens
them. What it leaves out: a write that changed nothing, a kind the feed does not
carry, an import's concepts (an import is one `bundle.import` row), and a lone
hour of searches, which draws no line.

**The funnel** (`/queue/<slug>`). What waits in the queue, how old, and what came
out. One read, `GET /api/admin/bundles/{slug}/episodes/funnel?days=` (thirty days
by default, in UTC): identifiers and counters only. What waits is four columns, a
class of age each — under a day, a day to a week, a week to a month, over a month
— on a linear scale; a class is a disjoint count, not a threshold. What came out,
a day, is the window's days on a square-root scale, in three colours from the
bottom up — written into concepts, nothing to add, sent to review. A column keeps
the episodes of its age in the list under it; a segment keeps the rows of its
outcome in the episode log — both filter what the page holds, with no request.
Three tables carry the same numbers, closed until a keyboard opens them. What it
leaves out: a waiting episode beyond the walk's 100,000 oldest and a mark beyond
its 100,000 newest (`cut`, said in a line). Measured on 2026-12-06 on the stand,
a loaded host, 50 runs: 1,695 B, p50 8 ms, p95 13 ms.

**The replay** (`/replay`, `/replay/<slug>`). Activity's third screen: `/admin/replay`
lists the bundles, and `/admin/replay/<slug>` plays one. It answers «how does the
memory work» by playing a bundle's logs as events over the map's stars.

| what | where it comes from | what is drawn |
|---|---|---|
| a star, its lines | the bundle's graph, as the map draws it | the field at rest before the first event |
| a write | the change feed: `concept.put`, `concept.edit`, `concept.deprecate` | an orb from the actor's mark to the star; the star is born at its first write |
| a delete | the change feed: `concept.delete` | the star fades to a hollow ring that stays |
| a note | the episode log: `happened_at` | a square on the band under the field, filled while it waits |
| a consolidation | the episode log: `consolidated_at`, `cited_by`, or `paths` when nothing cites it | an orb from the square to each concept; the square empties when they land |
| a search | the query log: `created_at`, `hits`, `results` | an orb from the asking token's mark to the centre; there the concepts its row kept light up in their order, the first brightest and the longest |
| a task's row, an import | the change feed | the list alone |

- The clock walks the events, not the hours: the frame is «the memory after event
  k», and the date beside the scrubber is that event's.
- No model is called and no embeddings are read. A query's text and a note's text
  are never kept by the screen and never drawn.
- A search is placed by the bundle's id, since that is what a logged search names;
  a row that searched every bundle is every screen's.
- A search with no concept of its row in the frame lights the centre alone, with
  its count beside it. An empty answer is a hollow ring at the centre that fades.
- At most twenty pages of the feed and of the query log are read, and the episode
  log's newest 200 notes. A window that holds more is played on its newest, and the
  screen says so.
- Under reduced motion an event lands at once, and the star it reached keeps a
  light until the next event; a search keeps its stars lit, or the centre, and
  nothing fades. A hidden tab pauses the clock.
- The list under the canvas is the same frame as text: the last twenty events,
  oldest first, so the screen reads without a canvas.

Its empty states: a log with no event says «No event in the window»; a bundle with
no current or deprecated concept says there is nothing to draw and where its tasks
are; a log that is cut, or a graph that is truncated, is said in one line above
the canvas.

## Rules for changes

- No inline script or style: the Content-Security-Policy has no `unsafe-inline`.
  Icons are `ui/src/icons.jsx`: one 16px grid, one 1.5px stroke, round caps — the
  console's own set. `ui_test.go` checks that every icon the pages name is defined,
  and that the built page and the bundle carry no style tag, no style attribute, no
  event handler and no script URL.
- A change to `ui/` is followed by `npm run build` there and a commit of `static/`;
  the bundle's hash fails the test otherwise.
- The navigation is by task, not by the API: a screen is added to `SECTIONS` and
  `SCREENS` in `ui/src/shell.jsx`, a route each, with its loading, empty and error
  states. Another screen of a section already there is a view beside its first
  (`ui/src/switcher.jsx`): the rail names the section, the switcher names them, and
  no route moves.
- A component a page uses is imported: `TestEveryJsxComponentIsBound` reads every
  page's sources.
- API strings reach the DOM through `textContent` (and the node builder, which only
  creates text nodes); `ui_test.go` guards it. Read fields under both key shapes
  with `pick(obj, 'Path', 'path')`: the API mixes `json` tags with Go field names.
- Buttons rank by importance: one primary per view, quiet tertiary actions in rows,
  the loud red only on the confirm inside a destructive dialog.
- Numbers right in tabular figures; text left; light separators. Identifiers
  (slugs) never break; paths break only between segments.
- Every table sits in its wrapper and scrolls inside it (`table-wrap`): every grid
  item has `min-width: 0`, so a wide table never widens the page; the wrap is the
  containing block of a hidden header.
- Every view has loading, empty and error states with a way forward; a failed
  request shows the API's `detail` with its status and a retry.
- One question per decision. An action that already confirmed in the console's
  dialog must not hit the leave guard again.
- A dialog stays while its request is in flight. Every dialog that runs a request
  passes `locked` (`ui/src/ui.jsx`, `Dialog`) — the condition its own button is
  disabled by — and Escape and the backdrop do nothing until the answer comes; a
  confirm whose answer starts a request keeps its dialog from that answer, and the
  answer closes it or tells the refusal. Each button that would close the dialog
  without an answer (Cancel, Close, Keep it) is disabled by the same condition,
  where it is declared, and the dialog says `aria-busy`; a refusal told inside it
  leaves it open with its buttons back.
- Focus: one ring treatment (a 2px ink ring with a 2px gap); dialogs move focus in
  and return it to the trigger or the view heading; a render moves focus to the view
  heading; a contents link moves it to its heading.
- A poll runs while the tab is shown and stops when it is hidden; a page asks for
  what it shows — one request with one bound — and names its cursor.
- Nothing sensitive in the browser: no token, no session id, no query in a storage
  or a URL; a route's state is the URL, and a history row is named by its number.
- No pulsing dot and no animation on a board: «Updated N s ago» says what is live;
  nothing moves under `prefers-reduced-motion`.

## Checking the page

A change to a page is checked in headless Chrome over the DevTools protocol
(`puppeteer-core` with the system Chrome), over the built bundle served as capsa
serves it — the same Content-Security-Policy — on two stands: a live instance (the
binary of the branch, a throwaway engine on loopback, a login; the content seeded
through the admin API or over `/mcp` before the browser opens) and a stub API (a
Node server answering the routes a screen reads, with knobs for what a live
instance cannot show on demand).

Every drive checks:

- four widths — 1440, 1024, 768, 390 — without the page scrolling sideways (a table
  may scroll inside its wrapper);
- dark mode;
- the AA contrast over every text against its effective background in both modes,
  4.5:1 and 3:1 for large text;
- one `h1`, no skipped heading, every button named, the targets 24px or more;
- no storage holding anything sensitive;
- no console error beyond the failures a check provokes;
- that every check is an assertion, a failure saving a screenshot;
- that what is printed is counts, and a page's sentence when a check fails — never
  a cookie, a password or a token;
- that the markers of a seeded text are counted in the processes' logs after a
  drive: 0.

The counts of the drives on the bundle of 2026-12-06, the application alone: 245
checks against the stubs and 315 against live instances, 0 failures.

| the screen | against a stub | against a live instance |
|---|---|---|
| the login and the shell | 42 | 45 |
| the search playground | 56 | the vector leg — 5, in the queue's drive |
| the content browser | 57 | 53 |
| the board | 47 | 67 |
| the state | — | 30 |
| the queue | — | 43 |
| the logs | 43 | 36 |
| tokens and bundles | — | 41 |

What each drive covers, and what no drive has run:

What no drive has run:

- Search: a vector leg through a real model's endpoint.
- The state: the line after a model switch, an episodes backlog, the poll's pause in
  a hidden tab, the page without JavaScript.
- Tokens and bundles: a 400 on a delete; a copy a browser writes.
- The map: a stub of the routes; the keyboard alone.
- The pulse: the AA gate; a listing cut at its page against a live server.
- The funnel: the three older columns lit; a hover; the AA gate.

Later drives, each on its own stand and apart from the counts above, all on a
loaded host (upper bounds, not latencies): the palette at 1440, 820 and 390 on
2026-12-08, 36 checks a size; the map on 2026-12-06, 68 checks and 24 of the AA
gate, 898 stars and 534 lines settling in 1.59–1.63 s after the navigation; the
pulse on 2026-12-06, 122 checks, drawn 215–271 ms after the navigation; the
funnel on 2026-12-06, 73 checks.

## The look

The look is #122's — the owner chose it over the one the console had
([its pull request](https://github.com/svetlovtech/capsa/pull/122)); what was taken
is the table below. What the console is stays: the seven sections and their twelve
screens, every route, the login by password, the two themes, the narrow screen.

| taken from #122 | not taken |
|---|---|
| the palette: an indigo accent with its tint, warm neutrals, a poster and its sheets for the hero card; the system sans for the body and the headings; three radii and one shadow | the gate by a pasted token and its session in the page: the login stays by password, with the cookie alone |
| the shell: the brand mark and the wordmark, a top bar with the breadcrumb and the instance's address, the rail in three groups with an icon each | the «Classic console» link; the navigation by resource — the rail stays by task |
| the card: a raised surface with a border and the one radius, a `<section>` with its heading and a list or a table in it | `bundles.jsx` and `management.jsx` as screens: their ideas are on the catalogue and on Tokens |
| Today's cards, modelled on `overview.jsx`: the hero «Knowledge index» with `IndexStack`, the totals, the bundles' table, the newest changes, each bundle's newest notes | the sign-in's poster; `useRead` — Today reads with `useGet` |

The rail is the window's height and stays in view while the page scrolls. `Loading`
is a line whose fill runs end to end, under reduced motion too; nothing else moves
but the dialog's fade. A screen's own stylesheet keeps what is the screen's alone:
what the shared pieces of `styles.css` and `ui.jsx` give is not written again there.
