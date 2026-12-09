# capsa admin: the design of the console

The console's design system in one place: the words, the tokens, the rules and
the screens as they are. `ui/src/styles.css` is its projection; when they
drift, this file wins. The landing page under `site/` is a sibling voice (the
same words, the same ink) with its own `site/DESIGN.md`.

The console is a React application with eleven screens, behind a login —
seven sections in the rail, as «By the user's tasks» says, a section of two
screens (Activity, System) or three (Memory) carrying a switcher between
them. The page it
replaces — one page without a framework, behind a token pasted into
the tab, at `/admin/legacy/` — is removed with its mount, its files and its
tests; a bookmark of it opens the application. What it carried is each
screen's now, and "Checking the page" says which drive holds each check.

## By the user's tasks — the design (2026-12-06)

The console was walked as its user on 2026-12-06 — nine screens, seven tasks,
1440 and 390 wide — and reviewed by what each friction costs. **Built from
this section: the first screen, Today, and the rail of seven** (2026-12-07:
nine sections became seven, every route keeping its name, and a section of two
screens carrying its switcher). The rest is the design the
lanes build in the review's order, a screen a lane, each leaving the tree
green. Until a lane lands, «Navigation, by task» and «The screens» below say
what the binary serves; where they differ from this section, this is the
direction and those are the present.

### The look (2026-12-08): #122's, on the console as it is

The owner chose the look of #122 (`feat/admin-workspace`) over the one the
console had. What the console is stays — the seven sections and their eleven
screens, every route, the login by password, the two themes, the narrow
screen — and its appearance is #122's.

| taken from #122 | not taken |
|---|---|
| the palette: an indigo accent with its tint, warm neutrals, a poster and its sheets for the hero card; the system sans for the body and the headings; three radii and one shadow | the gate by a pasted token and its session in the page: the login stays by password, with the cookie alone |
| the shell: the brand mark and the wordmark, a top bar with the breadcrumb and the instance's address, the rail in three groups with an icon each | the «Classic console» link; the navigation by resource — the rail stays by task |
| the card: a raised surface with a border and the one radius, a `<section>` with its heading and a list or a table in it. The two panes, the tables, the alerts and the figures take it | `bundles.jsx` and `management.jsx` as screens: their ideas are on the catalogue and on Tokens |
| Today's cards, modelled on `overview.jsx`: the hero «Knowledge index» with `IndexStack`, the totals, the bundles' table, the newest changes, each bundle's newest notes, the sections | the sign-in's poster; `useRead` — Today reads with `useGet` |

The rail is the window's height and stays in view while the page scrolls, with
a scroll of its own when it is taller; under 760px the bar is one row and the
list opens under it. `Loading` is a line whose fill runs end to end, under
reduced motion too; nothing else moves but the dialog's fade. A screen's own
stylesheet keeps what is the screen's alone: what the shared pieces of
`styles.css` and `ui.jsx` give — the heading, the lede, the figures, the
chips, the buttons, the tables, the alerts, the dialog, the two panes — is
not written again there.

### The direction

**A screen is a user's task, and the first screen answers before a section is
chosen.** The owner's case is a person who works through agents and comes back
weeks later: the console is where they see what the memory holds and what the
agents did with it. So the rail names seven tasks, not nine listings shaped
like the API; a listing two screens showed has one home; a figure that is
wrong is said once, with its remedy; every stamp is an age.

### The seven tasks and where each goes

| the task | today | the design |
|---|---|---|
| (a) what did my agent remember this week | Queue: buttons without text, six dialogs; no window of time | **Notes**: the episode log is the list — the text on the row, a window (a day, a week, a month), an actor; the tick on the same row |
| (b) find the note about X | Search finds concepts; episodes only by eye | Search keeps to concepts (the agent's tool answers those); Notes has a filter over the text of the notes it read, in the page |
| (c) is the search any good for Y | Search | unchanged, but for its reranker control and its history |
| (d) what waits, triage it | Queue | unchanged in shape; the mark on the row of the log; the outcome in words |
| (e) who holds which task | Board → a bundle | **Tasks** (as built): `/board` is every bundle's board — the bundles that hold a task, each a group; a bundle's own board under it |
| (f) a token, the least scope | Tokens | unchanged; a preset a line («reads only», «reads and writes»); the token's tool groups a field after Bundles |
| (g) is it healthy; what did the last query cost | State; Logs | **Today's sentence** (built); one cause and one remedy on System; the last query is the first row of Activity's «What was asked» |

### The information architecture — what merges, what splits

Nine sections become seven. **The rail names the task; the route keeps the
screen's name as it is today** — no redirect, no bookmark broken, and the
router's table is unchanged: a lane changes a label and a grouping in
`shell.jsx`, not a path. Where two screens merged, a switcher of two links
under the heading carries their old names.

| the section | the route | the task it answers | made of |
|---|---|---|---|
| **Today** (built) | `/` | what happened since I was here | the health sentence, the newest eight changes, each bundle's newest three notes, the sections |
| **Search** | `/search` | is the search any good for Y; what does the agent get | the search playground; its «What was asked» moves to Activity |
| **Memory** | `/browse`, `/browse/<slug>/…`; the map at `/map`, `/map/<slug>`; the hygiene at `/hygiene`, `/hygiene/<slug>` | what is in it — find a concept, read it, fix it; a bundle at a glance; where its mess is | the content browser (**Catalogue**), the map, a bundle's second view — no longer a section of its own — and the hygiene (**Hygiene**, Memory's third screen: «Hygiene») |
| **Tasks** | `/board`, `/board/<slug>` | who holds which task, until when; what is blocked by what | the board over every bundle, a bundle's board |
| **Notes** | `/queue`, `/queue/<slug>` | what did my agent remember; what waits, and triage it | the funnel's two figures, **the episode log**, the groups by likeness («Nearby») |
| **Activity** | `/logs`; `/pulse` | who changed what, when; what the agents asked; is the memory alive | Pulse's figures as the head, the change feed (**The feed**), the query log, the audit rows |
| **System** | `/state`; `/tokens` | is it healthy; a token; a bundle | the figures and the indexing (**State**); the tokens and the bundles (**Tokens**) |

What is dropped on the way is a repeat, never a fact: the query log's three
copies (Search, Logs, Pulse) keep Activity's; the bundles' three tables
(Browse, Tokens, State) keep Tokens' and a count on State; Pulse's heat map
and its two latency lines go with its two listings, its timeline stays as
Activity's one picture. Skills left capsa (#163): nothing here is designed
for them.

### The navigation

Wide (960px and more), as built: the rail of 220px — the brand, the sections
with the current one marked (`aria-current`), who is signed in and Sign out
at the foot. Between 760 and 960 the rail stays; **under 760 it is one
control**: «Menu · Tasks», the current section named, opening the seven as a
list under the bar — the bar takes one row, not four (the review: nine links
and the chrome took half of a phone's first screen). **As built:** the row
holds the brand, the control and Sign out; the list opens under the bar with
the current one marked, and the control's `aria-expanded` and
`aria-controls` say the state; Escape closes it and the focus returns to the
control, a choice closes it and the focus goes to the screen's heading, and a
change of route closes it. The route is the URL; a
render moves the focus to the view's heading; an unknown route says that no
screen lives there and offers the way home. In a section of more screens than
one the switcher is its links under the lede — **Catalogue · Map · Hygiene**
(Memory's three), **The feed · Pulse**, **State · Tokens** — the current one
marked, a bookmark of any of them opening its section.

**The palette** (2026-12-08) is the third way to a screen and the shortest
to a concept: Ctrl+K (⌘K on a Mac) anywhere — the same shortcut closes it —
or `/` where no text control has the focus, and without a keyboard «Find…»
in the rail, in the narrow menu's list under 760px. One field over the seven
sections (by label and by the task each answers), the eleven screens and
**every** bundle's concepts, whatever their status — a deprecated concept and
a task are found where the catalogue's chips would hide them. Under two
characters the screens alone; then the screens (five at most), the bundles
(three) and the concepts (eight), twelve rows at most, each group under its
label, the matched part marked with a background. A concept is ordered by its
score — its path equals the query, the file's name begins with it, the path
contains it, the title contains it, the query's words are spread over the
title, the path and the description — and on a tie a current concept first,
then the newest. A query is read as typed and then in its other writings: the
look-alikes of a path typed on the wrong writing (`сасне/снеск-тор` is
`cache/check-top`), and the other keyboard's layout (кгт is `run`, `ljv` is
«дом») — each finding only what the ones before did not, and those rows after
the as-typed ones. The index is read at the first opening and kept in memory
for sixty seconds; nothing is asked while the palette is closed and nothing
is kept in the browser — the recent five (the concepts opened through the
palette) live with the page and stand first on an empty field. The dialog is
the browser's own: the field takes the focus (`role="combobox"` over a
`listbox`), the arrows walk the rows wrapping, Home and End go to the ends,
Enter opens, Escape closes and the focus returns to where it was; a choice
goes through the leave guard, as every link does, and the focus lands on the
view's heading.

### The screens — a wireframe a screen

Each is the wide screen (1440) with its rail; the text in capitals is a
label, `monospace` a datum, `…` a row cut for the page. What a wireframe
does not show is as «The screens» below describe it.

**Today** (`/`, built). A page of cards, two abreast. The first row is the
hero, «Knowledge index», and the totals; under it the bundles' table and the
newest changes, then each bundle's newest notes and the sections. The hero's
lede is the health sentence: capsa answering, then a figure a clause, each a
way into the screen that says more — the one that needs the person in the
warning ink with its word beside it (a waiting note is a queue's normal
state, never a warning). The card's figure is the share of the chunks with a
vector of the configured identity, under «N of M chunks indexed», with the
way to System.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ capsa    │ Today                                           127.0.0.1:8116  │
│ admin    │ Today                                                          │
│          │ ┌─────────────────────────────────────┬──────────────────────┐ │
│ WORKSPACE│ │ KNOWLEDGE INDEX       80%  [stack] │ Totals               │ │
│ Today ◀  │ │ capsa is answering. Search by words │ Bundles           3  │ │
│ Search   │ │ alone — no embeddings provider;     │ Concepts         412  │ │
│ Memory   │ │ 400 of 500 chunks indexed; 6 notes  │ Notes waiting      6  │ │
│          │ │ wait. The index: System            │                      │ │
│ OPERATIONS│ └─────────────────────────────────────┴──────────────────────┘ │
│ Tasks    │ ┌─────────────────────────────────────┬──────────────────────┐ │
│ Notes    │ │ Bundles                    Browse   │ What the agents…     │ │
│ Activity │ │ Name       Concepts  Indexed       │ 2 min  agent  task.claim│
│          │ │ guide      230       1,480 / 1,480  │ 2 min  agent  task.done│
│ ADMIN    │ │ paper      182         980 / 1,020  │ … (eight rows)       │ │
│ System   │ └─────────────────────────────────────┴──────────────────────┘ │
│          │ ┌─────────────────────────────────────┬──────────────────────┐ │
│ owner    │ │ What the agents remembered Notes    │ The sections         │ │
│ Sign out │ │ guide, 3 notes: 2 min agent The m…  │ Search · Memory ·    │ │
│          │ └─────────────────────────────────────┴──────────────────────┘ │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**Search** (`/search`). As built — the query, the legs side by side, one
table a leg, the hit's margin, «What the agent gets» — and a leg without its provider is
named and cannot be chosen, as built, and since
2026-12-07 as designed: the reranker is a control only while `/status` names
one (the review found «Rerank: On» on an installation without one), and the
query log that stood under the tables is Activity's alone, whose «Run again»
opens this screen at `/search#again-<id>`.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ Search   │ Search ──────────────────────────────────────────────────────  │
│          │ Run the query an agent sent and read each hit …                │
│          │ Query  [ when do the proofs have to be checked            ]    │
│          │ Legs   [ ] Vector — no embeddings provider   [x] Word          │
│          │        Limit [5 ▾]   Bundle [Every bundle ▾]        [Search]   │
│          │ ─────────────────────────────────────────────────────────────  │
│          │ Word   fts · 6 ms · 4 hits                                     │
│          │       #1   1.835   Proof deadline                              │
│          │      (word)       Send the proof to the printer by Friday …    │
│          │                   guide/proof-deadline · Decision · v1         │
│          │                   Open in the reader · More like this chunk    │
│          │       #2   0.404   Cover design …                              │
│          │ ▸ What the agent gets · 1,618 bytes                            │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**Memory — the catalogue** (`/browse`). The finding-aid viewer as built: the
bundles, then a bundle as two panes. Three changes, built. **Tasks are in the
catalogue**: a bundle is listed whole by default — the listing is read with
`include_deprecated=true` — concepts and tasks, each with its chip, a
lifecycle in words for a task, and a task opened from the board finds its row
selected. «Current only» is the filter where «Include not current» stood —
the page's own, over the rows it read (`isCurrent`: draft or stable, and not
a Task), off by default, as the feed's filters are — and the Status filter's
options follow the rows read. *As built, a line of difference*: the table's
columns are Path, Status, Type, Version, and a column the pane cannot hold
whole is not shown (Version under 27.1rem of pane, Type under 21.9rem) — with
the tasks among the rows, a chip read «in pro» at 1440 before. Browse's lede
says what a bundle's screen is, not «Is it healthy», which is System's task.
The reader draws the facts once: a body that opens with a heading equal to
the title does not draw it again — nor list it in the contents — and the
headings under it close up a level; a heading of another text, or one further
down, stays, and Raw file is the file as it is.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ Memory ◀ │ Memory ──────────────────────────────────────────────────────  │
│          │ Catalogue · Map · Hygiene                                      │
│          │ ┌ All bundles ────────────┐ ┌ print-run ─────────────────────┐ │
│          │ │ Prefix [howto/        ]│ │ First print run                │  │
│          │ │ Type   [Every type   ▾]│ │ A sample project decision …    │  │
│          │ │ Status [Every status ▾]│ │ Reader · Raw file · Edit       │  │
│          │ │ [ ] Current only       │ │ Path print-run · Type Decision │  │
│          │ │ ────────────────────── │ │ First print run                │  │
│          │ │ Second print run  Dec. │ │ Order 250 copies for the first │  │
│          │ │   decisions/second-run │ │ print run …                    │  │
│          │ │ Check the proofs  Task │ │ Chunks 1, pending · Versions v1│  │
│          │ │   tasks/proofs     open│ │                                │  │
│          │ │ First print run   Dec. │ └────────────────────────────────┘  │
│          │ └────────────────────────┘                                     │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**Memory — the map** (`/map`, `/map/<slug>`). As built — a bundle as a sky,
its question above it, the list under the canvas — reached from the switcher
and from the catalogue's head, never from the rail on its own: with four
unlinked stars it was a section for four nameless dots.

**Memory — Hygiene** (`/hygiene`, `/hygiene/<slug>`), 2026-12-08. Memory's
third screen, and the one change to this design's own rule that a section is
two screens. Memory answers «what is in it — find a concept, read it, fix it;
a bundle at a glance», and where the mess of a bundle is belongs to that task:
nobody looks for it under System, and a section of its own was a screen for a
table. **Hygiene** says where the mess is, and its findings are on the same
screen, under the tables (below); the linter's doors answer the same report.
`/hygiene` is
one row a bundle the token may read: the slug, its concepts, the signals that
say a mess at a glance (islands, unknown keys, giants, missing targets), the
lint's errors and warnings and the episodes waiting; a bundle with nothing to
clean reads clean, and the row opens its screen. `/hygiene/<slug>` opens with
the counts as figures, each with its reason under it, as Activity's head
does; then the same counts by folder, by type and by writer, a row's counts
beside its concepts so the share is read (a folder of 176 concepts with 156
islands); then the unknown keys most used and the five most wanted missing
targets. Every count is a way to where it can be acted on where a route
exists — the rows to the catalogue, the backlog to Notes, an island to the
map; the catalogue's route carries its prefix and its type
(`/admin/browse/<slug>?prefix=<folder>/`, `?type=<type>`; 2026-12-08 — before,
every row opened the catalogue whole), so a folder's row opens the catalogue
filtered to the folder and a type's row to the type; the root's row, which no
prefix names, opens it whole. The tables sit in their wrapper with the cells'
least widths («The narrow screen»), and the figures stack as Activity's do.
**The findings live under the hygiene**, on the same screen (2026-12-08): a
person who reads «471 islands» wants the findings next, not a fourth screen
of Memory. `/hygiene/<slug>` reads the report of
`GET /api/admin/bundles/{slug}/lint` once and cuts it on the page — fifty
rows a page; a select of the report's rules, each «`CAPSA-I015` · info ·
471», the severities grouped, errors first; the lint's own counts at the head
of the table, agreeing with the line above. A row is a severity, a rule, a
path, a line and the linter's own message — it may quote a key, a heading or
a link target, a text node as everywhere; the path opens the concept in the
catalogue. **The safe fixes** — the findings that carry one — are one button
at the head, behind the console's dialog (the one the restore of a version
asks): `POST /api/admin/bundles/{slug}/lint/fix` with `apply`, then the
hygiene and the findings are read again and the concepts changed are named, a
way to each. A finding without a fix is a way to its concept and nothing
more: no other fix is made from the screen, and a rule's description is
`capsa lint --rules`'s to give — the screen counts findings, it describes no
rule. A bundle with no finding says «Nothing to clean.».

**Tasks** (`/board`, `/board/<slug>`). The board as built — five columns, a
card a row, its place in the margin, the holder, the newest note, «Next for
task_claim», the keyboard, the poll with its «Updated N s ago» — with three
changes, built. **`/board` is every bundle's board**: every bundle's board is
read, and the bundles that hold a task stand each a group — the slug, the
summary line (N tasks; done, failed, cancelled) with «all N», and the five
columns, ten cards a column — in the listing's order, so «who holds which
task» is one click and not a bundle first; a bundle without a task is no
group, and is watched: while the page is open its board is read again — one
card a column — each time the poll asks, and the first task made in it mounts
its group without the page's being opened again; when no bundle holds one the
empty state names the way to a bundle's board. The opening reads every board
once, under one loading line until every board has answered — a group whose
board has not answered yet says nothing. `/board/<slug>` is one bundle's,
fifty a column. One component
is a bundle's board on both routes — the same cards, the keyboard, the drag
and the dialogs; the keyboard scope and the live region are a board's own. The
poll is the page's — one timer, and when the log moves every board reads again,
since a row of the audit names no bundle; a failed poll is said once for the
page with its «Try again», and a board's own failed read in the board. No
«Refresh» on either route: a write of a board is followed by its own read.
Every stamp carries its age.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ Tasks ◀  │ Tasks ───────────────────────────────────────────────────────  │
│          │ Every bundle · guide              4 tasks: 2 open, 1 in …      │
│          │ [New task]                                Updated 3 s ago      │
│          │ OPEN 2 ──────────────── IN PROGRESS 1 ─────────── DONE 1 ────  │
│          │ ┃1 Check the proofs     │1 Write a legend          │1 Proof…   │
│          │ ┃  tasks/proofs         │  tasks/legend            │ done 2…   │
│          │ ┃  waits for nothing    │  Held by proof · walk@… │            │
│          │ ┃  [Next for task_claim]│  since 22:06 UTC        │            │
│          │ ┃2 Draft the index      │  until 22:55 UTC        │            │
│          │ ┃  tasks/index          │  1 note, 2 min ago: the…│            │
│          │ ┃  waits for Check the …│                         │            │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**Notes** (`/queue`, `/queue/<slug>`). **The episode log is the screen.**
Under the head — how many wait, the oldest since when — the funnel's two
figures keep their place (what waits by age, what came out a day): they
answer «how bad is it» in one look. Then a bar — **a window** (a day, a
week, a month, all), **an actor**, **a text** filter and «waiting only» — and
the log: a row a note with **its text on the row**, two lines, the whole in
the dialog; the tick on the same row; a marked note with its outcome in
words and the concept it became. The outcome is three radios, each with a
line of help: *written into a concept* (the paths are named), *no change*
(junk, or already said), *review* (a person should read it). The groups by
likeness — what `memory_inbox` answers an agent, suggestions and candidates —
are «Nearby», open under the log when a provider makes them; by time they
are one list and no row is a button without text.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ Notes ◀  │ Notes ───────────────────────────────────────────────────────  │
│          │ Every bundle · guide · 6 notes wait, the oldest 5 minutes ago  │
│          │ By age: 6 under a day · Out in 30 days: nothing                │
│          │ Window [A week ▾]  Actor [Every actor ▾]  Text [         ]     │
│          │ [x] waiting only                                               │
│          │ ─────────────────────────────────────────────────────────────  │
│          │ [ ]  2 min  agent  The guide's map needs a new legend for the  │
│          │                    weekend routes: three symbols, one colour   │
│          │ [ ]  2 min  agent  TODO for next week: ask the print shop …    │
│          │ [ ]  2 min  agent  A reader wrote that the cover washed out …  │
│          │      1 day  agent  ✓ Written into a concept · decisions/secon… │
│          │      1 day  proof  ? Review — a person should read it          │
│          │ ─────────────────────────────────────────────────────────────  │
│          │ Mark selected   ( ) Written into a concept  ( ) No change      │
│          │                 (•) Review — a person should read it  [Mark]   │
│          │ ▸ Nearby — the notes by likeness, with candidates              │
│          │ More (the newest 50 of 212)                                    │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**Built (2026-12-07) — against the wireframe.** The log is the list: a note's text on its
row (two lines, the whole in the dialog, from the row itself), the tick on the row, the bar's
window, actor, text and «waiting only», the three radios with their line of help, «Nearby»
under the log (open when a provider makes the groups; by time it says so, closed), the head's
count and age, and the funnel's two figures **as keys on one line** — the wireframe's «By age …
Out in 30 days …» — with the charts and the tables behind them: above the fold at 1440 the bar
and the first six rows. The differences, a line each:

- **The bar is the server's** (2026-12-07; it filtered the page before). The log's route takes
  `since`, `actor`, `q` and `waiting` over every note, marked or not, and answers `total` — how
  many the same filters match: the page says «the newest 50 of N», «More» goes to two hundred
  and then names where it stops (the route's most). The text is asked after a pause in typing,
  and the page keeps the last answer while the next is read. The one filter left on the page is
  the funnel's outcome — the rows it holds.
- **«The concept it became» is the mark's own.** A marked row carries the mark's `paths` (an
  applied mark) or `task` (a review); `cited_by` stays beside them — the concepts that cite the
  note — and an applied mark that names none says so.
- **The narrow screen's bar is one column**, its four controls stacked — not one control.
- **The rail says Notes**, the route stays `/queue`; Today's and State's ways in say notes.

**Activity** (`/logs`, `/pulse`). As built, 2026-12-07. Under the lede the
switcher **The feed · Pulse** (where NAV1 set it on every screen of two);
under it a **head of figures** over the last 30 days — the writes, the share
of the searches that came back empty, the latency's p50 and p95 of the window
(the pulse's own figures, `p50_ms` and `p95_ms` of its query count: the
server's when it counted, the page's over a whole listing — never the rows
of the listing's page alone), each with the age of its read, and one timeline
(a lane a kind, a column a day; a day opens Pulse on it) — read as Pulse
reads and with no count made twice (**The logs**, below). Under the head, in this order: the feed as built — filtered by kind,
bundle and actor, Live a switch with its «updated N s ago», a row opening what
it changed; **«What was asked»**, the query log's one home — its first row the
last query an agent sent, with its latency and its hits: the second half of
the task (g) — whose «Run again» opens Search at `/search#again-<id>`; and the
audit rows, the installation's own (sessions, tokens, imports), which the
feed does not carry.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ Activity◀│ Activity ────────────────────────────────────────────────────  │
│          │ The feed · Pulse                                               │
│          │ 30 days: 41 writes · 12 % of the searches empty · p50 9 ms     │
│          │ ▁▁▂▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁█  a column a day               │
│          │ ─────────────────────────────────────────────────────────────  │
│          │ CHANGES   Kind [Every change ▾] Bundle [Every ▾] Actor [Every▾]│
│          │ 2 min  agent  task.claim   guide  tasks/legend  v2 · 17        │
│          │ 2 min  proof  task.note    guide  tasks/legend  …              │
│          │ WHAT WAS ASKED   Tool [Every tool ▾]   Mode [Every mode ▾]     │
│          │ 2 min  memory_search  fts  6 ms  4 hits  1.835  …   Run again  │
│          │ AUDIT ROWS   27 · user:owner · session.login · …               │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**System — the state** (`/state`). The nine figures as built, each read
against the route's own answer, the age on every figure, the poll while the
tab is shown — and **one cause, one remedy**: an «Issue» line stands once,
under the figure the cause belongs to. With no embeddings provider the
SEARCH figure says «words only» and carries the line — the setting to give
and the command to run after — while «chunks with a vector» says «0 of 6»
with no line of its own (one fact, said once); and notes waiting are never
an issue — the figure links to Notes and says it is the queue's normal
state. The remedy names a command only where that command can do it.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ System ◀ │ System ──────────────────────────────────────────────────────  │
│          │ State · Tokens                                                 │
│          │ capsa is answering. Version 0.2.1-… · Updated just now  Refresh│
│          │ SEARCH                 CHUNKS WITH A VECTOR   NOTES WAITING    │
│          │ words only             0 of 6                 6                │
│          │ ⚠ No embeddings       the same cause          the queue's      │
│          │   provider is set.                            normal state →   │
│          │   Set CAPSA_EMBEDDINGS_BASE_URL and CAPSA_EMBEDDINGS_MODEL,    │
│          │   then run capsa index.                                        │
│          │ CONCEPTS 7 · CONTENT stored in the clear · BUNDLES 1 · …       │
│          │ INDEXING BY BUNDLE   guide · 7 concepts · 6 chunks · 0 vectors │
│          │ LATENCY BY TOOL     memory_search · 7 calls · 11.6 ms · 3.4    │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**System — the tokens and the bundles** (`/tokens`). As built — the tokens
with their scopes, bundles and «Last used»; the minted-once dialog; the
revoke behind a question — with three changes. A **preset** above the
scopes: «reads only», «reads and writes», «custom» — the least scope is one
choice, the checkboxes follow it and can still be set one by one. A token's
name already taken is **a 409 in the form with its reason**, never a 500
with the engine's message: the store answers `ErrExists`, and the alert is
the Name field's own. A bundle's deletion asks for **its slug to be typed**
— the one destructive mass operation of the console.

```
┌──────────┬────────────────────────────────────────────────────────────────┐
│ System ◀ │ TOKENS                                    BUNDLES              │
│          │ name       scopes      bundles  last used   guide · 7 concep…  │
│          │ reviewer   read write  all      2 min ago    [New bundle]      │
│          │ proof      read        guide     never        slug [         ] │
│          │ agent      read write  all      1 day ago            [Make]    │
│          │ NEW TOKEN                               ┌ Delete guide ─────┐  │
│          │ Name [          ]                      │ Type the slug to  │   │
│          │ (•) reads only  ( ) reads and writes   │ confirm: [      ]  │  │
│          │ ( ) custom                             │ 3 concepts, 6 chu…│   │
│          │ the scopes as checkboxes      [Mint]   │          [Delete]  │  │
│          │                                        └───────────────────┘   │
└──────────┴────────────────────────────────────────────────────────────────┘
```

**The two System pages as built** (2026-12-07), a line a difference from
the wireframes above:

- **State.** The nine figures as they were, each with **its own age** beside
  its label — the time of the route it was read from, in the body's words
  with the stamp in the title (`ago`, the screen's own; `When` is lane (3)'s)
  — and the head keeps its «Updated», which is the poll's. The second figure
  is «Chunks with a vector»; the third «Notes waiting», and its line — «the
  queue's normal state — read them in Notes» — stands whenever notes wait:
  never an Issue. With no embeddings provider the Search figure says «words
  only» and carries the Issue — the two settings, then `capsa index` — and
  «Chunks with a vector» says «0 of N» over «the same cause as Search»: no
  line of its own. With a provider set, a chunk that waits carries its own
  Issue (the worker makes it, and `capsa index` makes it now), and so does a
  vector another model made (`capsa index` makes it again). The Issue keeps
  its word «Issue:» where the wireframe draws a warning sign: the rule beside
  it is the warning ink.
- **State, a provider that does not embed.** A provider can be set and still
  make no vector: the key refused, nothing answering at the address, a
  request out of its time, a request the endpoint will not take. «Search»
  keeps «vector and word» — what is configured — and carries the Issue, a
  class a line: `/status` answers the class of the last indexing pass's first
  failure as `provider_error`, one of five and never a message, for a
  provider's message can echo a key or an address (AGENTS.md §5, rule 1). It
  is the server's own memory of its run — a restart forgets it until a pass
  runs again. The remedy names a setting only where that setting can do it.

  | `provider_error` | The Issue under «Search» |
  |---|---|
  | `unauthorized` | the embeddings endpoint refused the key. Set `CAPSA_EMBEDDINGS_API_KEY` to a key it takes, then run `capsa index`. |
  | `unreachable` | nothing answers at the embeddings address. Check `CAPSA_EMBEDDINGS_BASE_URL` — no server listens there, or its name does not resolve — then run `capsa index`. |
  | `timeout` | a request to the embeddings endpoint ran out of its time. Check that `CAPSA_EMBEDDINGS_BASE_URL` answers, give `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` more time or serve a model this host can answer in time, then run `capsa index`. |
  | `refused` | the embeddings endpoint would not take the request — a model it does not serve, or a text it will not take. Check `CAPSA_EMBEDDINGS_MODEL` and the newest rows in Logs, then run `capsa index`. |
  | `other` | the embeddings provider failed in a way this page does not name. Check `CAPSA_EMBEDDINGS_MODEL` against what the endpoint serves and the newest rows in Logs, then run `capsa index`. |

  While a pass fails, «Chunks with a vector» says «the same cause as Search:
  no vector is made until the provider embeds again» — the worker does not
  make them, and the page no longer says it does — and its own two Issues
  wait until the provider embeds again. A class the page does not know reads
  as `other`.
- **Tokens.** The preset stands above the scopes as three radios; the preset
  is read back from the checkboxes, so a checkbox set by hand makes the choice
  «custom». A name that is taken is the Name field's own alert — described by
  the field (`aria-describedby`), the field invalid (`aria-invalid`) while it
  holds the rejected name, both gone when it is corrected, the typed name
  kept. **The tool groups of a token's own** are a text field after Bundles —
  the field the page before had: comma-separated names of the groups known,
  proposed by a `datalist`, `core` the placeholder, empty the server's own,
  and the POST carries `tools` only when the field names any. A name that is
  no group's is said beside its field the way a taken name is (the 400's name
  and the groups known), the typed text kept; the minted dialog names the
  groups on its last line; and the table carries them as a second line of the
  Scopes cell — «the server's own» when the token has none, never a ninth
  column. The names are the screen's constant, as `SCOPES` is: no route lists
  the installation's groups. The deletion's dialog takes the slug in a field
  of its own: the button
  is closed until the typed text is the slug, and what is typed goes with the
  dialog.

**The palette** (the browser's own dialog, built; opened over any screen by
Ctrl+K, by `/` or by «Find…»). Its wireframe is the dialog alone; behind it
the screen stays as it was. On an empty field the recent concepts opened
through the palette stand under «Recent» above the rail's seven sections; a
query under two characters shows the screens alone.

```
┌────────────────────────────────────────────────────────────────────────┐
│ Find a concept, a bundle or a screen                                   │
│ ┌────────────────────────────────────────────────────────────────────┐ │
│ │ check-top                                                         │ │
│ └────────────────────────────────────────────────────────────────────┘ │
│ SCREENS                                                                │
│ Tasks         Who holds which task, until when; what is blocked by what │
│ CONCEPTS                                                               │
│ press/cache/check-top   Check the top of the cache              ◀      │
│ press/tasks/print-run   Ask the shop for the second run's price  open  │
│         ↑ ↓ choose · Enter open · Esc close                        3     │
└────────────────────────────────────────────────────────────────────────┘
```

The matched part of a name and of the text beside it is marked (a
background, in both themes); a concept that is not current — deprecated, a
task — carries its chip on the row.

### The states

Five states, and every screen has each of them.

- **Loading.** The frame renders at once — the heading, the lede, the
  filters — and each list says «Reading the feed…» in the muted ink where its
  rows will be. No skeleton, no spinner: nothing moves.
- **Empty.** Says what is empty, why it may be, and one way forward. An empty
  caused by a filter names the filter and offers «Clear»; an empty caused by
  a window names the window and offers a wider one.
- **An error.** The API's `detail` with its status, the rows that were read
  staying under it, and «Try again». A 404 says what was not found and
  offers its bundle; a 409 keeps what was typed and names the two ways out;
  a 500 shows a sentence of the console's own, never the engine's message.
- **Long.** A path breaks between segments, a slug never breaks; a title and
  a note stop at two lines with the whole one click away; a list is the
  newest fifty with «More (… of N)» at its foot; a table scrolls inside its
  wrapper, its first column staying.
- **Without a provider.** A screen that needs an embeddings provider says so
  once, where it stops, and links to the one cause on System: Search's vector
  leg is named and cannot be chosen; Notes' groups are «Nearby», by time,
  without candidates.

| the screen | empty | long |
|---|---|---|
| Today | «Nothing has changed since the bundle was made» (an import is a change); a bundle without a note shows no block, never an empty heading | eight changes, three notes a bundle — a summary with no «More»; the link into the whole is the way on |
| Search | before the first search the lede says what to do; no hit: «Nothing in the words' index matches — try the words an agent would use, or another bundle», and the fallback says which leg answered | a hit's text is the chunk as the agent gets it, as the budget cut it |
| Memory | a bundle without a concept: «This bundle has no concept yet. New concept is the way in.»; a filter without a match — «Current only» among them: «Nothing matches these filters. Clear them to see the whole bundle.», and «Clear the filters» clears every filter | a task's chip in words is whole in the pane: a column the pane cannot hold is not shown; the reader's measure is 72ch; the versions newest first, «More» |
| Tasks | a bundle without a task is no group on `/board` but is watched — its first task mounts its group while the page is open —, and when no bundle holds one: «No bundle holds a task yet», naming the way to a bundle's board; the opening of `/board` is one loading line until every board has answered; on `/board/<slug>`: «No task in this bundle yet — New task makes the first»; a bundle whose board cannot be read says so in its group, with the retry | a column scrolls inside itself; a card's note is two lines, the whole in the card's editor |
| Notes | nothing waits: «Nothing waits in guide» with the window named — an old note is found by widening it | the note on the row is two lines, the whole in the dialog; the log the newest fifty, «More» |
| Activity | no change in the window: the window named, «Widen»; «No search in the log yet» under an empty query log | the feed pages by its cursor, «More»; the query log the newest fifty |
| System | «No search in the log yet» where «Latency by tool» has no row | nine figures in rows of three under 1024; the tokens table scrolls in its wrapper, its first column staying |

### Density and type

The tokens are the table under «Tokens»; what each screen spends them on:

| the place | the type |
|---|---|
| a view's heading | the sans, 27 to 36px with the width; the screen's lede under it at 14px in the muted ink, one sentence, saying the task |
| a card's heading | the sans at 15px, semibold — «What the agents changed», «The episode log» |
| a row | the sans at 14px for a name and a note's text; the mono at 12–13px for an age, an actor, a path, a figure; numbers right in tabular figures; a row 32 to 39px |
| a figure | the mono at 24px, its label in the sans at 12px in capitals; its reason and remedy in the sans at 13px |
| a control | the sans at 13px in a 4px radius; one primary a view; the loud red on a destructive confirm alone |
| prose | the sans at 14px/1.65, a 72ch measure — the reader's body and the dialog's question |

**Above the fold** — 900px high at 1440 — a screen answers its task without
a scroll: Today in its hero and its totals; Search's form and its first hits;
Notes' bar and the first rows of the log; System's sentence and its figures;
Tasks' first card of Open. Nothing decorative stands above a first row: a card holds a listing — it is
no decoration of its own. A screen that is one listing
of three (Activity, Notes) puts its filters on one row with the listing's
name.

### The narrow screen

Under 760px: the rail is the one control of «The navigation» — the bar's one
row holds the brand, «Menu · <the current section>» and Sign out; the
switcher wraps under the lede; **the board is a list by a status** — a select
with the columns' names and counts, one column's cards as rows, full width,
the lease never clipped, and a write on a card leaves its column shown and
focused; **a table's first column stays** while the rest scrolls inside the
wrapper (`position: sticky`), the wrapper's cut edge a rule of the strong
border — a table cut with no sign that it scrolls is the review's finding — and
a cell's side padding is the small one, so the hours of the latency are whole
on a 360 phone; a
note's text on a row is the row's full width, never one word a line (Today's
list is the model); a figure and its reason stack. Pulse's timeline names its
last day whole at every width: the label is anchored to the axis's right end,
and a label that would run into it is not drawn. Between 760 and 960 the two
panes stack, as built.

**A cell never narrows below its least width.** A table is laid out at the
width of its wrapper, as before; what was broken on a narrow screen was a
column's *least* width: the automatic layout gives an over-wide table's
columns their least width, and a cell that breaks anywhere
(`overflow-wrap: anywhere`) let its column shrink to a character a line —
Activity's Path was 28px at 390, Tokens' «Tool groups» broke inside its
words. So every cell has a least width now: four of its characters and its
side padding (`styles.css`, `:where(.table th, .table td)` — the floor; a
class's own `min-width` wins over it, as the query log's 16rem does); a
path's is twelve (`logs.css`, `.table td.logs-path`); the line of a token's
tool groups 7rem (`tokens.css`, `.cell-note`). A table whose columns fit in
their least widths is laid out as before; one whose columns do not scrolls
inside its wrapper, every column at its least width or wider, its first
column staying. **The price is named:** a least width is a floor the wrapper
may not hold — Tokens' columns sum to 617px at 820, where the wrapper is
544, and its table is cut there by 73px, as it was not; Activity's change
feed is cut there by one pixel. Measured at 390, 360 and 820 in headless
Chromium, 2026-12-07.

**Measured, not changed** (2026-12-07, at 390): a note's text on Notes is
334px of its row's 341, the age and the actor on a line above it; the figures
of Today, Activity and State already stack — Today's is a sentence that
wraps, State's value is a block over its reason.

```
┌──────────────────────────────────────┐
│ ≡ capsa  Menu · Tasks        Sign out│
│ Tasks · guide                        │
│ [In progress ▾] · updated 3 s ago    │
│ ───────────────────────────────────  │
│ 1  Write a legend                    │
│    tasks/legend · held by proof      │
│    since 22:06 UTC · until 22:55 UTC │
│    1 note, 2 min ago: the cover st…  │
│ ───────────────────────────────────  │
```

### Time

One component, `When`, on every screen where a stamp stands: **the age in
the body** («2 min ago», «3 weeks ago»), **the stamp in the title** in the
browser's zone (`<time datetime=…>`); the words under a minute, an hour, a
day, a week, a month — never a date to subtract. In the body never the
browser's zone and never a bare UTC (the review found three ways on four
screens). Ages are computed as a page renders: a mount reads, a reload reads
again, and no timer redraws.

**As built** (2026-12-07, `When` in `ui.jsx`, on Board, Browse, Today, Notes,
Activity, State, Tokens, Search, Map and Pulse): «just now» under a minute,
then the larger unit rounded — min, hour, day, week, month (thirty days). A
time ahead of the clock is «just now» under a minute (a skew) and «in N min»
beyond it — a lease's end: a card reads «since 2 min ago · free in 5 min». An
absent or an unparsable time is the screen's own word: «never» on Tokens'
Last used, «—» elsewhere. **Not a stamp:** a chart's days — Pulse's timeline,
Notes' funnel — are a scale (`dayKey`, the server's UTC days), and Board's
«Updated N s ago» is the poll's line, in seconds. State's figures lost the
timer that moved them once a second.

### The dead ends

- **A route with the file's extension** — `…/browse/guide/print-run.md`, the
  name an export's directory and an OKF link carry — was the server's bare
  «not found»: no rail, no way back. The design: the server answers a dotted
  path outside `assets/` **with the application** (a name beginning with a dot
  is never served; `assets/` is as it is), and the router strips a trailing
  `.md` from a concept's path and opens it. An unknown dotted route is then
  the application's own «no screen lives here», with the way home. **Built,
  wider by one line than the design**: the server's rule is not «a dot in the
  last segment» but every path outside `assets/` whose last segment is not a
  hidden name — a dot in an earlier segment (a bundle's slug,
  `/board/<slug with a dot>/…`) is a route too, and it was the same dead end.
  `assets/` is as it was — an unknown asset stays 404, never the page; and a
  literal `..` is the mux's redirect to the cleaned path, never the handler's
  (`internal/adminui/ui.go`, `Handler`).
- **A token's name already taken** is a 409 with its reason, in the form (the
  store's answer — `ErrExists`, not the engine's message) — another lane's,
  already on `main` (issue #167).
- **A task opened from the board** finds its row in the catalogue (Memory) —
  another lane's, (5) Tasks and Search below.

### What of #122 is taken, screen by screen

`feat/admin-workspace` (open) is the starting point, not a rival; nothing is
written into its branch — a part is ported.

| the screen here | what #122 has for it | here |
|---|---|---|
| Today | `overview.jsx`: the workspace overview — the index, the bundles, the episodes waiting, the five latest audit rows | **taken, re-made**: the idea — the health, the newest changes, the newest notes — and none of its code; its artwork `IndexStack` is on the hero card, its screenshot of a workspace is not taken |
| Search | a hit opens the matching chunk, after a reload too | already on main (the route follows the concept, `#chunk-<ord>`); nothing to take |
| Memory | a bundle opens directly in the catalogue and the editor; `bundles.jsx` — bundle management, a deletion by typing the slug | the first is on main; **the typed slug is taken** for System |
| Tasks | the board with blockers and lease holders; a task's creation | already on main, with the keyboard and the lease; nothing to take |
| Notes | episode marking | already on main, behind the dialog; nothing to take |
| Activity | the audit and the query logs over `resource.js` (`useRead`, one resource hook) | the listings are on main; **`useRead` is taken in a refactor** — every screen has its own loading and error today |
| System | `management.jsx`: tokens issued and revoked with scopes; `Timestamp`, the locale's format in a `<time>` | the minted-once dialog of main is kept (a plaintext shown once is the prop of its dialog alone); **`Timestamp` is taken further**: the age in the body, the stamp in the title |
| the shell and the login | the sign-in by token — the token kept in the page's memory (`identity.jsx`) | **not taken**: a token in a page's memory is against the console's direction — the login, the cookie alone; a deployment without a user makes one (`capsa user add`) |

### The lanes, in the review's order

A screen a lane, each with its tests green and its build committed: **(1)
Notes** — the text on the row, the window, the actor, the mark on the row;
**(2) System** — one cause, one remedy; **(3) Time** — `When` on every
screen; **(4) the dead ends** — the dotted route (the server's answer and
the router's strip); **(5) Tasks and Search** — every bundle's board, the
catalogue whole by default, the reranker's control; **(6) Activity** — the
figures as the head, the query log's one home; **(7) the narrow screen** —
the one control, the board's list, the first column staying; **(8) System
again** — the typed slug, the preset.

## How it is built

The sources are under `ui/`: `main.jsx` (the entry), then `api.js` (every
request to the admin API), `router.jsx` (the History API; a route is the path
under `/admin`), `icons.jsx`, `ui.jsx` (the shared pieces — the view, the dialog, the
alert, the loading and the failure states, the two panes), `switcher.jsx`
(the screens of a section and the switcher between them), `app.jsx` (the session: who is
signed in, the 401, the shell) and a file a screen — `login.jsx`,
`shell.jsx`, `home.jsx` (Today, the first screen), `search.jsx`, `browse.jsx`
with `reader.jsx` (the reader and the editor), `board.jsx`, `queue.jsx`,
`state.jsx`, `logs.jsx`, `tokens.jsx`. The tokens are the `:root` of
`styles.css`, which carries the shared pieces too; a screen whose own pieces
outgrow it has a stylesheet beside it (`home.css`, `browse.css`, `board.css`,
`queue.css`, `logs.css`, `tokens.css`, `switcher.css`).

`npm run build` there (Vite, Node v22) writes `static/`: `index.html`,
`assets/` (one script and one stylesheet, each named with a hash of its
content) and the icon. That directory is committed and embedded, with the hash
of `ui/` beside it; `ui_test.go` recomputes the hash and reads the built
files, so `go build` and CI need no Node, a forgotten build cannot pass, and
the policy is checked on what the browser is served — never on a development
server, which injects styles. The licences of the packages in the bundle
(react, react-dom, scheduler — MIT) travel at the top of the script:
`scripts/finish.mjs` writes them after the build, the minifier dropping a
package's `@license` comment.

**The policy is what it was.** No inline script and no inline style: the
stylesheet is a file the page links (every style in one file), and React's
styles go through the CSSOM. A `<style>` is never written (React can hoist one
when a page asks for `precedence`; the sources never do), API strings are text
nodes, nothing is loaded from another origin — no font, no script, no source
map in the binary.

**The gate is the login.** The first screen is the form (`POST
/api/admin/login`); `GET /api/admin/me` says whether a session is open, and a
401 on any route returns to the form, which keeps the route it came from. The
session is a cookie the admin API alone reads, HttpOnly; no token is pasted or
kept: nothing sensitive — a token, a session, a query — reaches a storage of
the browser or the page's address. A session carries the `admin` scope and no
bundle restriction, so nothing in the console is a dead end behind a 403. The
console and the login answer a loopback peer alone; from outside is the
operator's tunnel or TLS proxy, never a port of capsa's.
Without JavaScript the page is one notice and nothing else: no view waits for
a script that will not come.

## What it is

A console for one self-hosted instance, reached on loopback through the
owner's tunnel. Three people use it — sometimes one person in three moods:

| the user | comes to answer | the screens |
|---|---|---|
| **the owner** | is it healthy, what is in it, who changed it | State; Browse — find a concept, read it, fix what an agent got wrong, see what a version said and restore it; Logs — the feed by actor; Tokens — mint for a new agent, revoke; Board |
| **the developer of agents** | why the search returned this and not that | Search — the query leg by leg, each hit's score, source and place; Logs — what the agents asked, and a re-run |
| **the operator** | what waits, who holds what | Queue — what waits to be consolidated, clear junk; Board — who holds which task, until when, what is blocked; State — is the indexing done |

Density is medium to high, zoned in cards: a data tool, not a brochure.

**Words:** archival, precise, calm, instrument-like. *capsa* is Latin for a
scroll-case, hence the voice of a reading room.

**Aesthetic:** cards with a border and the one radius on a warm neutral
ground, an indigo accent, the system sans for the body and the headings,
monospace for data. No gradient on a surface, one shadow, under the dialog.

**Signature moves.** The finding-aid viewer: a bundle opens as two panes, the
catalogue on the left and the document on the right. The hit's margin: on the
search playground a hit's place, score and source sit in the margin, in
tabular figures, as the board's card carries its place — a figure in tabular type,
never a coloured bar or a pulsing dot.

## Navigation, by task

The navigation is by the users' tasks, not by the API — built 2026-12-07.
Seven sections in `ui/src/shell.jsx` (`SECTIONS`), each a task in the rail
under the words of what it answers; eleven screens, a route each (`SCREENS`). A
section of two screens (Activity, System) or three (Memory) keeps every
route as it was: the first is the section's own, the others stand beside it
(`screens`, the list in `ui/src/switcher.jsx`) — `/map` and `/hygiene` are
Memory's, `/pulse` Activity's, `/tokens` System's. **The rail marks the
section on any of its screens, the switcher under the screen's lede names
them and marks the route's own, and a screen keeps its heading.** No route
moved and no redirect exists: a bookmark opens what it did. The home page is Today («The first screen is Today», below) and lists the
six sections with the task each answers. A screen's own routes live
under its section (`/browse/<slug>/…`, `/map/<slug>`, `/board/<slug>`,
`/queue/<slug>`), so a link to a concept or a hit survives a reload.

| Section | Routes — the heading a screen keeps | The task | What it reads |
|---|---|---|---|
| Today | `/` — Today | What happened since I was here | `/healthz`, `/status`, `/changes`, `/bundles`, a bundle's episodes |
| Search | `/search` — Search | Is the search any good for Y; what the agent gets | `/search?mode=…`, `/status`, `/bundles`, `/queries` |
| Memory | `/browse`, `/browse/<slug>/…` — Browse, the catalogue; `/map`, `/map/<slug>` — Map; `/hygiene`, `/hygiene/<slug>` — Hygiene: the switcher's **Catalogue · Map · Hygiene** | What is in it — find a concept, read it, fix it; a bundle at a glance; where its mess is | `/bundles`, a bundle's concepts, a concept, its chunks, versions and lease; a bundle's graph; every bundle's hygiene, a bundle's, its lint report and the safe fixes |
| Tasks | `/board` — Board; `/board/<slug>` — `Board · <slug>` | Who holds which task, until when; what is blocked by what | the bundles, every bundle's board (ten cards a column on `/board`, fifty on a bundle's own), the transitions, `/audit` for the poll |
| Notes | `/queue` — Queue; `/queue/<slug>` — `Notes · <slug>` | What did my agent remember; what waits, and triage it | `/status`, `/bundles`, a bundle's inbox and episodes, the mark |
| Activity | `/logs` — Logs, the feed; `/pulse` — Pulse: the switcher's **The feed · Pulse** | Who changed what, when; what the agents asked; is the memory alive | `/changes`, `/audit`, `/queries`; `/pulse` |
| System | `/state` — State; `/tokens` — Tokens: the switcher's **State · Tokens** | Is it healthy; a token; a bundle | `/healthz`, `/status`, `/status?rows=1`, `/stats`; `/tokens`, `/bundles` |

The shell: the brand at the top, the sections under it with the current one
marked (`aria-current`), who is signed in and Sign out at the foot — it asks
once in the dialog. The route is the URL; a render moves the focus to the
view's heading; an unknown route says that no screen lives there and offers
the way home. Under 960px the two panes stack; under 760px the rail is one
control — «Menu · <the current section>» in the bar's one row, opening the
sections as a list under it — and nothing scrolls sideways. The
page is complete without JavaScript only as its notice.

**The first screen is Today** (`/`, `home.jsx`). The owner's case is a person
who works through agents and comes back weeks later, so before a section is
chosen the page answers three things. **One sentence of health**, from
`/healthz` and `/status`: capsa answering, the search's legs, the chunks with a
vector, the notes that wait, the tasks — each figure a way to the screen that
says more, and one that needs the person in the warning ink with its word
beside it (a waiting note is a queue's normal state, never a warning). **The
newest eight changes** of the feed: an age, an actor, the kind and the path
into what it changed. **Each bundle's newest three remembered notes**: the
first line, who remembered it, how long ago, a way into the queue — the first
place in the console where an episode's text can be read without a click.
Then the sections with the task each answers. Every stamp is an age («2 min
ago», «3 weeks ago») with the stamp in its title, in the browser's zone; nothing is polled and nothing
is stored in the browser — a mount reads it, a reload reads it again.

## Tokens

The palette and the type; «Density and type», under «By the user's tasks»,
says what each screen spends them on.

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

The states always carry a text label; the colour is the second signal, never
the only one. Dark mode is a designed sibling: a near-black base tinted toward
the ink's hue, elevation by lightness, a lighter and less saturated accent,
borders lighter than the surface, off-white text.

## The screens

The screens as they are built. Where a paragraph differs from «By the
user's tasks», that section is the direction and this is what the binary
serves today.

**The login.** A form with two fields and one button; the focus lands on the
login, Tab reaches the password, the wrong password is one answer with the
focus back on the password, and four failures of one login or one peer inside
a minute are throttled with `Retry-After`. A session ended from outside the
page makes the page's next request return to the form.

**The search playground** (`/search`). For the developer of agents — «why did
the search return this». The query box; under it the legs — vector and word —
chosen side by side, with the limit, the bundle or every bundle, and — only while
`/status` names one — the reranker on or off: an installation without one
shows no disabled select and no «On» (2026-12-07). A leg without its provider
is named and cannot be chosen. **One table per leg, never merged
and never sorted across**: the scores of the legs are not comparable, and a
hit in two legs keeps its place in each. A table's head names the mode the
server answered with, the reranker and the latency, and says when the answer
is a fallback or is flagged low confidence. **The hit's margin is the
signature move**: the place, the score in tabular figures, the vector's score
in small under the reranker's, the source as a chip with a text label. The
body is the heading, the text as the agent reads it (line breaks kept), the
model that made the chunk's vector — «pending» while the index pass owes it
another — and the path, with «more like this chunk» re-running the search on
the hit's text. A hit opens the concept in the content browser, at its chunk
(`#chunk-<ord>`). Nothing of the query log stands under the tables: it is
Activity's alone (**The logs**, below), and its «Run again» opens this screen
at `/search#again-<id>` — the row read by its number, the text in no address,
and run in the leg and with the reranker it was logged with. **What the agent gets**
sits under each table, closed: its line names the count of bytes, and the open
form is the same answer as `memory_search` shapes it, before the tool's byte
budget. The query is content: it lives in the page's memory alone — never in
the page's address, a link or a history row — and never in a storage of the
browser. The request that runs it is the admin API's own
`GET /api/admin/search?q=`: its query string carries the text. A proxy set
before the console writes the URLs it proxies to its own access log, that one
among them.

**The content browser** (`/browse`). The bundles — each with its counts and
the state of its indexing — then a bundle as the finding-aid viewer: the
catalogue on the left, a concept on the right. The catalogue is read whole —
the concepts and the tasks — and filters in the page by type, status and
prefix, with «Current only» (draft or stable, and not a Task; off by default):
its columns are Path, Status, Type, Version, a column the pane cannot hold
whole is not shown, and it sorts in place. The prefix and the type are the
route's query (`/browse/<slug>?prefix=<folder>/`, `?type=<type>`): the URL is
the filter, as Pulse's `?day=` is — a link that names one opens the catalogue
filtered (Hygiene's rows by folder and by type), typing writes the address in
place, an empty value is the plain route, and Back and forward apply what an
entry names. A Task's chip is its lifecycle in
words — `open`, `in progress`, `done`, `failed` — with the colour as a second
signal only. **The reader** is carried from the old page: the concept's body
through a reading subset of CommonMark (headings, fenced code with its
language in the corner, lists nested by indentation, quotes, rules; inline
code, links, bold, italic), as DOM nodes only. Two headings or more earn a
table of contents beside the text, sticky on wide screens, a row of chips
under 960px; a contents link moves focus to its heading. A body that opens
with a heading equal to the concept's title does not draw it again — the page
names the title above — nor list it in the contents. Links to `.md` files
and to extension-less paths open the concept; other schemes open in a new tab;
anything else stays text. «Raw file» shows the verbatim content; frontmatter
is a key/value list with its nested lines in monospace, not a block of YAML.
Under the facts: the chunks (a number, a heading, a size, the model that made
the vector or «pending» — never the text, never the vector) and **the
versions**, newest first, one readable beside the current one and «Restore
this version» asking once — a restore is a new version through the editor's
path. A task in progress carries a `Lease` fact — who holds it, since when,
until when; never the token's id. A concept
written from episodes carries their ids as a `Derived from episodes` fact. The
route follows the concept (`/browse/<slug>/<path…>`), so a link survives a
reload. **The editor** is the whole file in a monospace `textarea`; Save and
Ctrl+S send the content with `expected_version`, the version the editor
opened. A 409 is answered in place with the two ways out, each asking once in
its own dialog: load the stored version, or overwrite anyway (the replaced
version stays in the history). Leaving an edited concept (another concept,
another section, the tab) asks through the browser's own confirm; the editor's
Cancel and the conflict actions ask in the console's dialog only.

**The board** (`/board/<slug>`; a group on `/board`, ten cards a column). Five
columns under a rule each — open, in
progress, done, failed, cancelled. A card is a row between rules, **its
place in the margin** in tabular figures, the title in the sans,
the facts in the monospace: the path, what it waits for by the tasks' names,
the holder (the session, the harness, the machine, since when, until when),
the notes' count and **the newest note** — where the worker before stopped.
The first ready card of Open carries an ink rule at its left edge and the chip
«Next for task_claim». **Keyboard first**: the grip at a card's left edge
takes the arrows — up and down reorder the card in its column, left and right
take it where a transition exists — and a live region names the column and
the place; the pointer drags second, and nothing is animated, so nothing
moves under `prefers-reduced-motion`. A move is the transition an agent would
make, through the same service methods: **a drag is a wish until the answer
comes** — a refused move is an alert naming the card, the column it stayed
in, the server's reason and who holds it until when. Kept current by a poll
of the audit every 5 s while the tab is shown — the page's, one timer for
every group — one read of the boards when the log moved: «Updated 3 s ago» in
place of a pulsing dot; a failed poll is a line with its reason and «Try
again», once for the page. There is no «Refresh»: the poll keeps the board,
and a write of a board is followed by its own read. One primary button a view
(«New task», in each group too);
cancel and fail ask once in the dialog, reopen and a reorder do not. **The
card's editor** is the menu's first item: a dialog that reads the task when it
opens — the title first in the focus — and saves what it shows under the
version it read; a refusal keeps what was typed in the form and says why, with
the holder's name when the card is another's to write.

**The queue** (`/queue`, `/queue/<slug>`). The head: how many episodes wait
over every bundle, each bundle a way to its queue, and the line that the
console consolidates nothing — a concept written from an episode is the
agent's work (`memory_inbox`, then a write with `derived_from`); here a person
reads and clears junk with the mark. **Under the head of a bundle's queue stands
the funnel** — the queue counted by age and by outcome («The views»). A bundle's queue is the agent's inbox as
`memory_inbox` answers it: the waiting episodes in **groups by likeness, a
group between rules**. Its title is the group's number, its
count and its suggestion as a chip with the word «heuristic» beside it (the
suggestion is never a decision); its episodes are buttons (the number, who
remembered it, when, how long) that open the episode whole in a dialog; its
candidates follow best first, each with its score in the margin and a link
into the content browser carrying the best chunk's heading and an excerpt.
Without an embeddings endpoint the page is mode `time` — the episodes in the
order they came, one list, no candidates — and an alert says so. **The episode
log and the mark bar** follow: the newest notes with their place — `waiting`,
or the outcome that took them out (`applied`, `noop`, `review`) — and `Cited
by`, the concepts whose `x-capsa-derived-from` names the note, each a link
into the reader. Above the log, when anything waits, the mark bar: a checkbox
a waiting note (Select all waiting for the lot), an outcome with one line of
help, the paths or the task the outcome names, and `Mark selected`, quiet
until a note is ticked. One question per decision: the dialog asks before the
mark, a mark naming nothing is refused with 400 and the reason in the dialog
that stays, and the answer is an alert with the counts. The mark changes no
concept, and the notes stay.

**The state** (`/state`). The strip's nine figures, each read against the
route's own answer: search (the vectors on or off, the reranker), **«chunks
indexed of all»** (the chunks with a vector of the configured identity), the
episodes waiting, content («stored in the clear: capsa seals nothing» — the
same on every installation), the bundles, the concepts, the chunks pending,
the tokens and capsa's memory (its own process; the engine's is `docs/helixdb.md`'s).
**A figure that is wrong comes with its reason and its way forward** — an
«Issue:» line naming the setting or the command («3 chunks wait for a vector —
run `capsa index`, or the worker makes them»). The age on every figure and no
pulsing dot. Polled every 5 s while the tab is visible, paused when it is
hidden; the indexing a row a bundle (`/status?rows=1`: the listing walks every
chunk, so it is asked on a mount and on a refresh alone) and `/stats` on a
refresh. «Latency by tool» is `/stats`' aggregates, with its empty state. No
figure is computed in the browser from a sample.

**The logs** (`/logs`) — Activity's The feed. A **head of figures** over the
last 30 days (2026-12-07): the writes, the share of the searches that came
back empty, the latency's p50 and p95 — whole numbers with their units, each
with the age of its read — and the change feed as a timeline, Pulse's own
drawing (a lane a kind, a column a day), a day opening Pulse on it. The head
reads as Pulse reads (`loadPulse` of `pulse.jsx`): the two listings counted on
the page while they are whole, the server's count when one is cut or may not
be read, and no count made twice; the latency's two figures are the pulse's
own — `p50_ms` and `p95_ms` of its query count, the nearest rank over every
search the count holds, the newest alone when the server's walk was cut — the
server's when it counted and the page's over a whole listing, never the rows of the listing's page alone, so they hold where
the listing is cut (2026-12-07; until then they were the listing's, and «—»
whenever the server counted). A window without a search says «—», the reason
under the pointer; a count the server cut names the newest searches. The
screen's Refresh reads them again. Under the head, in this order, three lists
under a rule each, a table apiece, none
with a primary button — nothing here writes. **The change feed**: time, kind,
actor, bundle, path and version, newest first, a row opening what it changed
(a concept in the reader, a task on its board, a bundle in the browser);
filtered by kind (a group or one kind), by bundle — the route's own filter, so
the page stays one bound whatever the size of the log — and by actor. Kind and
actor are the page's own, over the rows it read: under them the page shows
what is among the newest hundred rows of that bundle — of the installation
when none is named — not of its whole log, so a kind whose newest change is
older than that shows an empty page, and Live, which resumes at the head,
does not bring it back. **The first page is one request**: the newest rows of
the page's own filter, read backwards under it, so a bundle shows its newest
changes whatever other bundles wrote after them; its cursor is the head of the
whole log. **Live is a switch**: on, the page is polled from its cursor every 5 s while the tab is
shown and the **live line** says «updated N s ago» — never a pulsing dot; off,
nothing is asked and the line says so. **The audit rows** — every row of the
installation with the detail the store wrote (identifiers in the monospace,
never a body) in an openable `details`, read again when the feed sees the log
move. **The query log** — «What was asked», the query log's one home (Search shows
none of it): the newest searches with mode, latency, hits and the
top score, filtered by tool and mode (the log keeps no bundle), and «Run
again» carrying the row's number into the playground: no link carries a query
text.

**Tokens and bundles** (`/tokens`). Two tables under one heading, and the two
forms on the side. The tokens: a row a token — the name, the prefix, the
scopes as chips in the form's order (each carrying the tools it opens), the
bundles or «all», created, **last used** (the age, «never» when
no request carried it), active or revoked — and the revoke behind the dialog:
one question, the safe answer focused. The minting form: a name (shown in the
audit trail — an agent's name, not a person's), the three scopes as checkboxes
in the order `read`, `write`, `admin`, with one line of help (none checked
means read), and the bundles as comma-separated slugs. **The minted token is one dialog that cannot be opened again**: the
plaintext is a prop of that dialog alone and is dropped when it closes — a
read-only field that takes the focus when the dialog opens, the token selected
whole (a copy is one keystroke, and no button that ends the only showing of it
sits under Enter), a copy, the line that it is shown once. The bundles: the
slug (a link into the content browser), the title, the concepts, chunks
indexed of all, the episodes waiting, created — a bundle is made on the side
(a slug taken is 409, said with its reason) and deleted behind the dialog,
which says how many concepts, chunks and waiting episodes go with it; one
line names the import's way (the files are the portable copy).

## The views

The screens that draw the data as a picture — the map first; the pulse and
the funnel follow it. One grammar for every view of the data, and a mark
whose meaning is not here is not drawn.

- **A star is a concept.** Its size is the square root of its chunks
  (clamped, 3 to 12 px); its hue is its `type` — the name hashed around the
  wheel, the same on every load, so a type keeps its hue wherever it is
  drawn; its lightness is its status: `stable` bright, `draft` dim,
  `deprecated` an outline only. A ring in the accent ink marks
  `human-reviewed` and `verified`. A halo of small dots around a star is the
  episodes waiting for it.
- **A line is a link.** A link with one end outside the view — a concept the
  limit left out, a task — ends in a faint dashed stub leaving the star, away
  from the centre: the map says where the rest of the graph is instead of
  hiding it.
- **Time is brightness.** Nothing moves unless the user asks — the view is an
  instrument, not a screen saver: at most one slow drift, stopped when the
  pointer rests, and none under `prefers-reduced-motion`. No view drifts yet.
- **Every view answers one question and names it** in a line above itself,
  and every mark can be read as text — a table or a list under the canvas,
  reachable by keyboard: what is drawn is never the only way to the data.
- **The data is the admin API's.** An answer is never the whole graph: a view
  takes the top of a ranking and says how many it left out. A node carries
  identifiers and counters — never a text; no model is called.
- The palette, the type and the spacing are the tokens above. No dependency
  without a reason in the step's report, and the app ships as one script
  under a hash.

**The map (`/map`).** A bundle as a sky. The question above it: «what is in
this bundle, how is it connected, and where are the islands — at a glance,
before any search». One read, `GET /api/admin/bundles/{slug}/graph`: in path
order while the bundle fits the view's limit, the most linked first when it
does not, and the line under the search says how many stars were left out. A
task is not drawn (the Board has it) and is counted. The canvas is painted
once, at rest: a force layout by hand — repulsion, the links' springs, a
mild pull to the centre — computed in idle slices, seeded on a spiral so that
no load differs from another; nothing is drawn before it is at rest and
nothing moves after it. The wheel zooms about the pointer, a drag moves the
map, and the arrows, + and − do the same for a keyboard. A star's title and
path follow the pointer from what the page holds: no request. A click opens
the concept beside the canvas, in the reader the content browser uses, with
the star's own facts; a click on empty space closes it; «Open in Browse» is
the whole pane. A search lights the stars whose title or path match and dims
the rest, the legend under it names every mark, and the list under the
canvas — closed until asked for — is the same data. The bundle is chosen in
the switcher above the map. The stars' lightness and chroma are the canvas's
tokens (`.map-canvas`), so the dark mode is drawn, not inverted. The read
behind the map is one scan of a bundle's concepts: about 0.35 s and 362 KB
for the benchmark's 898, and 5.5 s for a synthetic 20,000 before the cut to
its 2,000 most linked (both on a loaded host) — the cut does not make the
scan cheaper. So the map
is not promised at a glance past a few thousand concepts; what a larger
bundle should ask for instead — a degree and a chunk count kept on the
concept in its own write, so that the top of a ranking is one indexed page —
is a decision to take, not a line of this console's yet.
**The hygiene (`/hygiene`).** Where the mess of a bundle is, from
`GET /api/admin/bundles` — the catalogue's list, the bundles the token may
read — and `GET /api/admin/bundles/{slug}/hygiene`, a bundle's: counts and
identifiers only, never a title, a body or a key's value. `/hygiene` reads the
list, then each bundle's summary — one request a bundle; a bundle whose
summary is not found is left out, as the API leaves it out of a read.
`/hygiene/<slug>` reads the two routes: the hygiene, and
`GET /api/admin/bundles/{slug}/lint` — the findings, the linter's own
messages — read once and paged on the page; the one write of the screen is
`POST /api/admin/bundles/{slug}/lint/fix` with `apply`, behind the console's
dialog, and both routes are read again after it. The screen makes no count of
its own: every figure and every cell is the API's, and the share beside a
row's count is that count over the row's concepts, rounded.

**The pulse (`/pulse`).** The change feed and the query log as a picture. The
question above it: «is the memory alive — who writes, when, how much — and what
do the queries fail to find?». The last 7, 30 or 90 days, in UTC. No request of
its own while its two listings hold their rows: the page counts
`/api/admin/audit` and `/api/admin/queries` (a page of 1,000 each) on the client
and asks `GET /api/admin/pulse?days=` only when a listing is cut at its page or
answers 403 to a bundle-restricted admin token — then the server counts, over
the token's bundles alone. **What is drawn is identifiers and counters only:** a
search's row carries its tool, mode, latency and count, never its text. The
timeline is a lane a kind and a column a day, the count as the height on a
square-root scale (one day of an import would flatten every other day on a
linear one), who wrote in the line above. The heat map is weekday × hour: the
count as the fill, the share that came back empty as the danger ink from the top
of the cell — said in numbers too, without a click. Under it two lines, the
latency's p50 and p95 an hour of the day, with the empty share as a mark on a
right-hand scale of its own (0–100 %), not on the milliseconds'. The query
count carries the window's p50 and p95 beside the hours' — the nearest rank
over every search the count holds, the newest alone when the walk was cut —
which Activity's head reads. A pointer over
a cell names its numbers; a click on a day — or the Rows button of its row —
filters the two listings through `?day=`, the page's own parameter, so the URL
is the filter. Three tables carry the same numbers; two of them are closed until
asked, and a keyboard opens them. **What it leaves out:** a write that changed
nothing; a kind the feed does not carry; and an import's concepts — an import is
one `bundle.import` row in the feed, so a day that received 898 concepts shows
one change, not 898 (measured 2026-12-06: the timeline said 3 for a stand
holding 904 new concepts). A lone hour of searches draws no line — two points
make one — only the empty share's mark and the table's numbers.

**The funnel (`/queue/<slug>`, under the head of a bundle's queue).** What waits in
the queue, how old, and what came out of it. The question is the heading
above the figure. One read, `GET /api/admin/bundles/{slug}/episodes/funnel?days=`
(thirty days by default, in UTC): identifiers and counters only — no
episode's text, and no model is called. The line under the question names the
two figures at a glance: how long the oldest of the waiting has waited, and
what share of what came out in the window went to review. **What waits** is
four columns, a class of age each — under a day, a day to a week, a week to a
month, over a month — the count as the height on a **linear** scale, since
the four are shares of one whole; a class is a disjoint count, not a
threshold, so they narrow left to right when the queue is fresh and are not
made to. **What came out, a day** stands beside them: the window's days, a
column a day, its height on a square-root scale (one busy day would flatten
the rest), in three colours from the bottom up — written into concepts,
nothing to add, sent to review. A pointer over a mark names its count. **A
column keeps, in the list under it, the episodes of its age; a segment — or
its key under the row — keeps, in the episode log, the rows of its outcome:**
both filter what the page already holds (the class on the client's clock),
with no request, and a line says what is kept, with a way back. Three tables
under the figure carry the same numbers — the ages, the outcomes, a day of
the window — closed until asked, and a keyboard opens them. **What it leaves
out:** a waiting episode beyond the walk's 100,000 oldest and a mark beyond
its 100,000 newest (`cut`, said in a line); the outcomes count episodes, as
the marks' audit rows do, and the log's filter sees the newest fifty rows
alone. Measured 2026-12-06 on the stand (the benchmark's 898 concepts, 23
synthetic episodes, 16 of them marked): **1,695 B, p50 8 ms, p95 13 ms** (50
runs, a loaded host); the page reads it once a load and again after a mark.
A stand stamps every episode with its own clock, so nothing there is older
than a day: the three older columns were seen as hairlines, never lit.

## Rules for changes

- No inline script or style: the Content-Security-Policy has no
  `unsafe-inline`. Icons are `ui/src/icons.jsx`: one 16px grid, one 1.5px
  stroke, round caps — the console's own set; `ui_test.go` checks that every
  icon the pages name is defined, and that the built page and the bundle carry
  no style tag, no style attribute, no event handler and no script URL.
- A change to `ui/` is followed by `npm run build` there and a commit of
  `static/`; the bundle's hash fails the test otherwise.
- The navigation is by task, not by the API: a screen is added to `SECTIONS`
  and `SCREENS` in `ui/src/shell.jsx`, a route each, with its loading, empty
  and error states. Another screen of a section already there is a view
  beside its first (`ui/src/switcher.jsx` carries the screens and the
  switcher): the rail names the section, the switcher names them, and no
  route moves.
- A component a page uses is imported: `TestEveryJsxComponentIsBound` reads
  every page's sources (a page once used `Link` and never imported it — the
  first render threw).
- API strings reach the DOM through `textContent` (and the node builder, which
  only creates text nodes); `ui_test.go` guards it. Read fields under both
  key shapes with `pick(obj, 'Path', 'path')`: the API mixes `json` tags with
  Go field names.
- Buttons rank by importance: one primary per view, quiet tertiary actions in
  rows, the loud red only on the confirm inside a destructive dialog.
- Numbers right in tabular figures; text left; light separators. Identifiers
  (slugs) never break; paths break only between segments.
- **Every table sits in its wrapper and scrolls inside it** (`table-wrap`):
  every grid item has `min-width: 0`, so a wide table never widens the page
  (390px held); the wrap is the containing block of a hidden header.
- Every view has loading, empty and error states with a way forward; a failed
  request shows the API's `detail` with its status and a retry.
- One question per decision. An action that already confirmed in the console's
  dialog must not hit the leave guard again.
- A dialog stays while its request is in flight. Every dialog that runs a
  request passes `locked` (`ui/src/ui.jsx`, `Dialog`) — the condition its own
  button is disabled by — and Escape and the backdrop do nothing until the
  answer comes; a confirm whose answer starts a request keeps its dialog from
  that answer, and the answer closes it or tells the refusal. The lock holds
  the quiet way out too: each button that would close the dialog without an
  answer — Cancel, Close, Keep it — is disabled by the same condition, where
  it is declared (no state of its own), and the dialog says `aria-busy`; a
  refusal told inside it leaves it open with its buttons back.
- Focus: one ring treatment (a 2px ink ring with a 2px gap); dialogs move
  focus in and return it to the trigger or the view heading; a render moves
  focus to the view heading; a contents link moves it to its heading.
- A poll runs while the tab is shown and stops when it is hidden; a page asks
  for what it shows — one request with one bound — and names its cursor.
- Nothing sensitive in the browser: no token, no session id, no query in a
  storage or a URL; a route's state is the URL, and a history row is named by
  its number.
- No pulsing dot and no animation on a board: «Updated N s ago» says what is
  live; nothing moves under `prefers-reduced-motion`.

## Checking the page

Headless Chrome, driven over the DevTools protocol (`puppeteer-core` with the
system Chrome, no browser download), over the **built** bundle served as capsa
serves it — the same Content-Security-Policy — twice: **against a live
instance** (the binary of the branch, a throwaway engine on loopback, a login;
the content seeded through the admin API or over `/mcp` before the browser
opens, never a person's) and **against a stub API** (a Node server answering
the routes a screen reads, with knobs of its own for what a live instance
cannot show on demand). Every drive checks four widths — 1440, 1024, 768, 390
— without the page scrolling sideways (a table may scroll inside its
wrapper), dark mode, the a11y gate (the AA contrast over every text of the
screen against its effective background in both modes, 4.5:1 and 3:1 for large
text; one `h1`, no skipped heading, every button named, the targets 24px or
more), no storage holding anything sensitive and no console error beyond the
failures a check provokes. Every check is an assertion; a failure saves a
screenshot. What is printed is counts, and a page's sentence when a check
fails — never a cookie, a password or a token; after a drive the markers of a
seeded text are counted in the processes' logs: 0.

**The counts on the bundle of 2026-12-06** — the application alone, the old
page removed: 245 checks against the stubs, 315 against live instances, 0
failures; every check of the old page's drives has its home here.

**The palette** was walked on 2026-12-08 at 1440 × 900, 820 × 1180 and
390 × 844 on a stand of its own (two bundles, 49 concepts, a deprecated one
and a task): opened by Ctrl+K — twice, the second closing it — by `/` and by
«Find…» (in the rail, and under 760px in the narrow menu, the focus back on
the menu's control), from Today, from the catalogue and from inside the
editor, where a typed `/` opens nothing; a path's fragment, a title's word, a
Cyrillic title, a path typed in look-alikes and on the other layout; a
deprecated concept and a task found with their chips; a choice opening the
reader with the focus on the view's heading; Escape with the focus back on
the heading and on the button that opened it; the leave guard asked from a
dirty editor — «cancel» stays, «ok» follows —; the sideways scroll 0 at
every size; no page error and no console error: 36 checks a size, 0
failures.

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

**The login and the shell.** Against a stub of the login's three routes: the
form first, the focus and the keyboard order, a wrong password (one answer,
the focus back on the password), the shell and its sections (nine on the day
of these counts, seven since), the route is the URL, `aria-current`, the focus
on the view's heading, one primary button, a reload keeps the route, an
unknown route has a way home, no link to the old page (every section has its
screen), the sign-out asks once in the
dialog, a 401 on a route returns to the form; without JavaScript the page is
one notice and 390 is not wider than the viewport. The same against a live
instance, the browser sent to the binary itself, and three more: the cookie is
HttpOnly with `Path=/`, the only one, and the script cannot read it; a session
ended from outside the page makes the page's next request return to the form.
The drive found the heading taking focus from the form's first field (a
passive effect after `autoFocus`): fixed in `View`.

**The search playground.** Against a stub of `/me`, `/status`, `/bundles`,
`/search` and `/queries`: the leg before its first search says what to do; one
leg — the head with the mode, the reranker and the latency, the source chip
with a text label, both scores, the text's line break, tabular figures, the
model that made the hit's vector, «what the agent gets» (the bytes on the
closed form, the tool's shape inside and none of the explanation's keys, the
form wraps, a keyboard opens it); two legs — one table each, a hit keeping its
place in both, a pending vector named; «more like this chunk»; the empty
answer and what to try next, the fallback, low confidence; the history's rows,
filter and re-run; the AA gate on 93 texts in each mode. It found a hidden
column header escaping the history's scroll wrapper (the page 929 px wide at
768): a visible header now. **Across bundles** (the old page's live check):
«Every bundle» is the picker's first choice with both bundles listed under it,
and the requests of both legs name none; a bundle chosen is named on every
leg's request, and the choice comes back. **A vector leg through a live
provider** is driven on the queue's stand, the one drive with an embeddings
endpoint (a stub): the Search screen on its second process, the vector leg
alone — answered in `vector`, five hits with their score, no fallback — and the
route itself, whose first hit is the note the words name. **Not run:** a vector
leg through a real model's endpoint.

**The content browser.** Against a stub of the routes the screen reads (a
write with `expected_version` answering 409 as the API does): the bundles; the
catalogue — the current ones with the deprecated left out, «Include not
current», the lifecycle chips before and after the switch, the prefix filter
asking the API, an empty filter with its way out, a sort in place, a path too
long for any pane at 390px; a concept read — the facts, the contents, a nested
list, a fenced block with its language, a quote, a link to a concept opened in
the reader, the chunks without their text and their next page, Raw file, the
frontmatter list; a version beside the current one and restored through the
editor's path; the editor — a save by Ctrl+S, a real 409 with its two ways out
each asking once, a refused write keeping its text, the leave guard dismissed
and accepted; a new concept, the route following it; a task's lease without
the token's id; a 404 with a way forward. Against a live
instance (the content seeded through the admin API): the login, then the same
way — the chunker's own count, every chunk pending without an embeddings
endpoint, a file the product refuses, a lease the claim made; the AA gate on
123 texts in each mode. The drives found and the steps fixed: Ctrl+S was not
carried, the body mounted without its contents, the editor following a route
change, the screen reading `GET /api/admin/bundles` as an envelope (the list
itself on a live instance), and — on the final bundle — the one table of the
console without a `table-wrap`, which widened the page at 390px.

**The board.** Against a stub with a state of its own (a refused move answers
403 with the card; a stub-only route lets «an agent» claim a card while the
page is open): the columns in the order with their counts, the cards in the
board's order, the first ready card of Open marked, what a card waits for, the
holder, the notes' count; the keyboard — the named grip, the arrows to claim
and to reorder, the announce, the focus following a moved card, a claimed card
that does not move and its alert; the menu — cancel asks once, reopen does not,
a create says where it landed; an agent's claim moves the card by the feed
with one read of the board; the targets 24px or more. Against a live instance
(four tasks with a dependency created through the admin API, an agent over
`/mcp`): the first card claimed by the keyboard — the audit row naming the
session as the card does —; an agent claimed the second while the page was
open and the poll moved it with one read; the agent's card moved back answered
403: an alert naming the card and the holder; the first completed and the
blocked card became ready and came to the front; a reorder, a cancel, a
reopen — each audited; **the card's editor** (the form as the task is stored,
the save audited `concept.edit`, the agent's card refused with the holder
named and what was typed kept, an edit through the API seen by the poll);
**the newest note on the card**; the AA gate on 51 texts in each mode. The
gate found the grip's dots at 3.9:1 in light and 3.3:1 in dark (a control's
edge used as a text's ink): they are in the muted ink now.

**The state.** Against a live instance, without an embeddings endpoint: the
nine figures in the order, each read against the route's own answer; the
«Issue:» lines for a missing embeddings endpoint and for a pending backlog;
the age on every figure and no pulsing dot; the indexing a row a bundle. What
is asked: over 6.5 s the poll sent `/status` and `/healthz` and the rows and
`/stats` not once; a refresh asks each once more. The engine stopped under the
page: the next poll is a status with its retry, and the last nine figures
stay. At the routes: a bundle-restricted bearer is refused `/status` whole
(403) and reads its one bundle on `/bundles`. **«Latency by tool» with a row
in it** (the old page's aggregates per tool): two searches of the playground's
route before the page opens — a row a tool of the log, its calls, its vector
calls and its averages as `/stats` has them. The AA gate on 54 texts in each
mode. **Not run:** the «chunks of another model» line after a model switch (it
needs an embeddings endpoint and a graph that outlives a restart), an episodes
backlog, the pause of the poll in a hidden tab, and the page without
JavaScript.

**The queue.** Against a live instance with a **stub of an embeddings endpoint**
— a hashed bag of words, 64 wide, no model and no network: five concepts
seeded through the admin API and five episodes remembered over `/mcp` by an
agent's token; a second process, the stub as its provider, started after the
seed. The head over every bundle; a bundle's queue in vector mode — the groups
by likeness, every waiting episode once with its number, actor, time and size,
the suggestions as chips with «heuristic» beside each, the candidates best
first with a score, a heading, an excerpt and a link into the reader; an
episode opened whole in the dialog and closed; the mark — it asks once, a mark
naming nothing is refused with 400 and the episode kept waiting, one episode
marked `noop` through the dialog with the count one fewer and the log `noop`;
a bundle where nothing waits; the same queue on the process without a provider
— by time, one list, no candidate, no suggestion, the reason. The AA gate on
151 texts in each mode. Never on the page: the agent's token, a vector. **One
thing the page carries, to know:** the API gives a path one score, its best
over the page's groups, so where a concept is near two groups a later group
shows it with the other's number — the order is each group's own, the number
is not. **A cited episode** (the old page's consolidation check), after the
drive's own checks: one note more remembered over `/mcp` and a concept stored
with `derived_from` — its row in the episode log is `waiting` with «Cited by»
naming the concept, whose link opens the reader and its «Derived from
episodes» with the note's number. **A vector search through a live provider**,
on the same stand — the only one of the drives with an embeddings endpoint:
the Search screen on the second process runs the vector leg alone, answered in
`vector`, five hits with their score and no fallback, and the route's own
first hit is the note the words name.

**The logs.** Against a stub with a state of its own (a stub-only write adds a
change; a stub-only switch makes `/changes` answer 500): the first page is one
request — the newest rows, newest first, no cursor; the feed newest first, a
row's link to the reader or to the board; the filters by kind and by actor; an
empty feed; a write seen in the feed within two polls (5 s) and the audit read
again once; Live off asks nothing in 6.5 s and on polls again; a 500 with its
line, its reason and its retry, the rows staying under it; the audit's token
row the feed does not show and a detail opened as text; the query log filtered
by an encoded mode and by a tool; a row re-run by its number in the playground.
Against a live instance: the first page — one read of the feed, one of the
audit, one of the query log; a write over `/mcp` in the feed within two polls
with the audit read again once; the filters on live rows — by kind, by actor,
and by a bundle without a write (the empty state, one read with the bundle in
the request, and every read of the feed since keeping the filter); Live off and
on; the query log filtered by tool; a row re-run by its number, the text on the
page and in no address; a restricted admin token reads the feed (every row of
its bundle) and is refused the audit and the query log; the AA gate on 208
texts in each mode. The drives found and the steps fixed: the query log's
filters vanishing while a page was read, the Live switch a 16px target, a
component a page used and never imported, the first page's two requests where
a bundle with no change among the newest rows of the log answered an empty
page (one read backwards under the filter now), and an audit answer applied
after a later read had begun. Two findings, not defects of the screen: the
store's `token.create` row carries the scopes and the bundles and no name; and
a row's link is text 15–16px high in a row of 32–39px — the spacing is WCAG
2.5.8's exception. The measures are in `docs/design.md`.

**Search and Activity (2026-12-07).** Against a live instance without an
embeddings provider — a bundle of three concepts and five tasks, ten searches
seeded in the query log — and two installations, by the reranker alone. Without
one: `/status` names none, Search shows no control of it and no «Rerank: On»,
and a hit's head reads `fts · 3 ms · 1 hit`, never «reranked». With one named
(an address nothing listens on): `/status` names it, the control is on the
form with its name in the option, and the head says «reranked by» it. Activity
at 1440, 960 and 390: the head «The last 30 days» — the change feed's writes,
the share of the searches empty, the latency's p50 and p95, each with the age
of its read — the timeline (a lane a kind, a column a day), the switcher with
The feed marked, and the heads in the order Changes → What was asked → Audit
rows; no sideways scroll, no page error. «Run again» on a row at each width:
Search opened with the row's query run in the word leg — the text compared on
the page, in no address — and the page was not reloaded (a marker set before
the click outlived it); the fragment left the address. **Not run:** the dark
scheme, the AA gate, and a replay of a row in `vector+rerank` — a scratch
without an embeddings provider logs the word search alone. Two findings that
are not the screens': the timeline's last axis label is clipped under
1000px wide (Pulse's `Timeline`); a row of the admin search carries its mode
alone, so «Run again» replays it with the reranker off.

**Tokens and bundles.** Against a live instance (three bundles, one concept,
two tokens seeded through the admin API, and a search made with one of them
over `/mcp`): the scopes as chips in the form's order and the bundle by its
slug; last used with its age after the search and «never» for the idle token;
the mint with the four scopes and a bundle restriction — the dialog, the copy,
both storages empty, the closed dialog gone from the page and no control to
open it again; the revoke kept, refused once (the drive answers the first
request 403) with its reason and its retry, then done — `/mcp` refuses the
token; a bundle made, a slug taken (409), deleted behind the dialog, and a
delete the page cannot do (the row went behind its back: 404) refused with its
reason; the four scopes as chips and checkboxes in the form's order; the AA
gate on 94 texts in each mode. The drive found and the step fixed three: the
table showed the API's sorted scopes, not the form's order; the dialog of a
minted token left its focus to the browser's first focusable rule; and the
hidden header of the Actions column escaped its table's clipping wrap (the
page scrolled sideways at every width) — the wrap is its containing block now.
**Not run:** a 400 on a delete (no route answers it), and a copy a browser
writes (a headless Chrome refuses the write: the text is checked with the
write replaced).

**The three views — the map, the pulse and the funnel.** Each was driven on
its own lane's build, before that build met the application's shell; their
counts stand apart from the table above, and the three were not driven
again on the merged bundle.

**The map (2026-12-06).** The same Chrome over the built bundle against a
live instance (the pinned image with the benchmark corpus: 898 concepts,
534 links) at the four widths — 1440, 1024, 768 and 390: **68 checks,
0 failures**. The canvas is named and focusable; the question is the
lede; the legend's 16 keys; the list closed until asked and 898 rows when
opened; no sideways scroll, the reader open included; the search dims and
counts what it finds and, cleared, shows every star again; a hover names a
star and asks nothing; a click opens the reader with the star's title, and
a click on empty space closes it; no console or page error. **898 stars
and 534 lines settle in 1.59–1.63 s after the navigation**, the graph's
answer 0.44–0.55 s into it and the layout 0.81–1.00 s after it — on a host at
load 3–6, other steps' suites beside it, so an upper bound and not a
latency. The AA contrast gate — every text over its effective background,
the map at rest, the list open (9,045 texts) and the reader open on a
star, with and without reduced motion: **24 checks, 0 failures**, the
lowest 5.60:1 in the light mode and 7.78:1 in the dark; the canvas read
twice a second apart is the same. The drives found three defects, fixed:
the map crashed on its first render (a top-level `function Map` was its
module's `Map`), a frontmatter line that is one long token widened the
page by 34 px with the reader open, and a hover's box left the canvas on a
long title — the box stays inside and the title is cut with an ellipsis.
**Not run:** the drive against a stub of the routes, the keyboard alone
(the drive checks that the arrows, + and − do not throw), and the same
numbers on a quiet host.

**The pulse (2026-12-06).** The same Chrome, the same four widths, over the
built bundle against the live stand (the pinned image with the benchmark
corpus, the smoke test's bundles and 152 searches through `/mcp`, 61 of them
empty): **122 checks, 0 failures** — 30 at each width and the two of the
path a session cannot show (the listings answered 403, the counts from
`/pulse`, with the requests intercepted; the server's count equal to the
client's). The lede names the question; the timeline is a named image, a
lane a kind and thirty columns; the heat map is 7 × 24 and named; the empty
share is said without a click and inked from the top of a cell; a hover on
each chart names its numbers and asks nothing; a click on a day filters the
rows through `?day=` and the keyboard clears it; `?day=` in the URL opens
the page filtered; the tables carry the same numbers and the keyboard opens
the two closed ones; no query's text is on the page (the benchmark's 75
questions looked for by path); the page asks nothing beyond its two
listings, and the refresh the same two again; no sideways scroll at any
width, the tables open and the rows shown; the dark mode; no console or page
error. **The page is drawn 215–271 ms after the navigation** on a host at
load 3–6 with the suite beside it. The drive found three defects, fixed: the
two lines' path opened with `L` when the first search was not at hour 0 —
the browser refused it and drew nothing, with an error in the console on
every load; thirty days of the table stood between the two charts and kept
the heat map off the first screen — the table is closed until asked; and at
390 the timeline's labels ran into one another — every tenth day is named
there. **Not run:** the AA contrast gate on this screen, a listing cut at
its page against a live server (the 403 path stands for the server's count),
and a month of changes and searches spread over its days — the stand's all
fell on one day, so the timeline shows one column and the heat map one cell.

**The funnel (2026-12-06).** The same Chrome, the same four widths, over
   the built bundle against the live stand (the benchmark bundle, 23
   synthetic episodes remembered over `/mcp`, 16 of them marked through the
   admin route — a no-op, a review, applied — so that 7 wait and 16 came
   out): **73 checks, 0 failures**. The line above names the oldest's wait and
   the share sent to review; four columns, buttons with a pressed state;
   thirty days; three keys; the figure named for a reader; the tables closed
   until a keyboard opens them and carrying the same numbers; a column
   filtering the list under it to its class's count and a class with nothing
   emptying it and saying so; a key keeping the review rows alone in the log;
   both filters cleared; the axis's names inside the figure and none over
   another; one read of the funnel a load and no request from a filter; no
   sideways scroll; no console or page error; the dark mode. It found the
   axis's names wrapping in their narrow columns (fixed: the month on the
   first and on the first named day of a month, the day alone elsewhere —
   driven again on the fix's build: 73 checks, 0 failures). Not run: the
   three older columns lit
   and more than one day of the window holding something — a stand cannot
   show them; a hover (the marks carry a native `title`); the AA gate.

**What the drives found, across the steps.** The perpetual "Loading" of a
page without JavaScript (the old page); the slug column wrapping mid-word; two
sentences of an empty state running together without a space; a concept zone
widening a 390px page by 29px (grid items without `min-width: 0`); "Load the
stored version" confirming twice, the second time through the leave guard that
a dismissed dialog turned into a silent no-op; the warning text at 4.43:1 on
its wash and the strong border at 2.5:1 in light mode and 1.8:1 in dark (both
tokens moved); the strip's chips sitting lower than the figures beside them.
Each is fixed in the tree and pinned by the check that found it.

## Slop audit (2026-12-06, the application)

The skill's checklist, run again on the built page after the old page's
removal: the seven screens at 1440 in light mode, Logs in dark mode too, and
Queue at 390 — the screenshots of the live drives on the final bundle — and
the rest off the sources and the drives' gates. The audit of the old page
(2026-12-03) stands for what it covered; this one is the application's.

- **Artifact:** a settings/admin console, a data tool. Words, type and palette
  as above; the density fits the artifact (cards, the figures in a
  row, nothing centred in a column).
- **Colour:** an indigo accent on warm neutrals; the states always with a
  label; no gradient on a surface, no glow, no radial haze. Dark mode is the
  designed sibling of the tokens table, walked on every screen in both themes.
- **Typography:** the system sans for the body and the headings, the mono for
  data — two faces, each with one job. The ratio 1.2 over 14px is the stated
  choice of a dense tool. One thing the checklist would have otherwise, taken
  on purpose: the sans is the system's (a font file would travel in the binary
  or come from the network, and the policy refuses the second).
- **Layout:** cards with a border and the one radius; the board's cards are
  rows between rules, each with its place in the margin. The moves the brief
  asks for are the viewer's two panes and the hit's margin. On the rendered
  pages: no sideways scroll at four sizes on any screen (the walk), no text under an
  overlapping element, a heading closer to what follows than to what precedes,
  and no content past the viewport outside a table's wrapper.
- **Components:** every button has hover, active, focus and disabled; one
  primary button a view (Mint is disabled until the form is whole); forms
  keep their text on a refusal and show the API's reason with its retry (the
  409 and the refused delete on Tokens); tables text left, figures right in
  tabular numerals, light separators; loading, empty and error each with a way
  forward.
- **Motion:** the alert's 150ms fade and the loading line, nothing else; no
  pulsing dot («Updated N s ago» on Board and Logs), nothing animated on the
  board; under `prefers-reduced-motion` the line alone.
- **Iconography:** one grid, one stroke, one radius — the console's own set;
  every icon-only button named (the drives, and `ui_test.go`).
- **Imagery:** one artwork, `IndexStack` on Today's hero card; a data tool's
  other visuals are its own data: the reader, the hit's margin, the card's note.
- **Accessibility gate:** AA contrast in both themes on every screen and the
  login — the least of the body, the muted and the accent text 5.5:1, walked
  at four sizes on 2026-12-08; one focus ring; the keyboard on the form, the
  board and the dialogs; the controls 24px or more (the logs' text links at
  15–16px in taller rows, WCAG 2.5.8's exception); nothing conveyed by colour
  alone.
- **Build correctness:** no console error on any screen beyond the failures a
  check provokes; the content visible at rest; without JavaScript one notice,
  390 not wider than the viewport.
- **Signature:** the finding-aid viewer and the hit's margin — both present
  and identifiable.

**Two findings, open — each changes the bundle, so each is a change of its
own with the drives run again:**

1. **The episode log at 390px** (Queue): the table sits in its wrapper, but
   its Content column has no least width, so the narrow viewport squeezes it
   to a sliver — one or two characters a line — while the date and the actor
   keep their width; the console's other tables at 390 scroll inside their
   wrapper. The remedy is a least width on that column, so the wrapper
   scrolls instead of squeezing.
2. **The checkboxes are the browser's own, in its blue** — Search's legs, the
   Live switch, the mark bar and the episode log, the minting form's scopes:
   off the palette on four screens. `accent-color` is the one-line remedy.

**Judged, and left as they are:** the 2px rule at the left edge of an «Issue»
line (State), of the board's next card and of the chosen version (Browse) is
a marker with its text label beside it, on a plain block — not a rounded
card's side-tab; and the tokens table at 1440 is wider than its pane and
scrolls inside its wrapper, the Status column's time cut at the edge until
scrolled.

## Replay

Replay is Activity's third screen, beside The feed and Pulse: `/admin/replay`
lists the bundles, and `/admin/replay/<slug>` plays one. It answers «how does
the memory work» by playing a bundle's logs as events over the Map's stars.

| What | Where it comes from | What is drawn |
|---|---|---|
| A star, its lines | the bundle's graph, as the Map draws it | the field at rest before the first event |
| A write | the change feed: `concept.put`, `concept.edit`, `concept.deprecate` | an orb from the actor's mark to the star; the star is born at its first write |
| A delete | the change feed: `concept.delete` | the star fades to a hollow ring that stays |
| A note | the episode log: `happened_at` | a square on the band under the field, filled while it waits |
| A consolidation | the episode log: `consolidated_at`, `cited_by`, or `paths` when nothing cites it | an orb from the square to each concept; the square empties when they land |
| A search | the query log: `created_at`, `hits`, `results` | an orb from the asking token's mark to the centre; there the concepts its row kept light up in their order, the first brightest and the longest |
| A task's row, an import | the change feed | the list alone |

Rules:

- The clock walks the events, not the hours: the frame is «the memory after
  event k», and the date beside the scrubber is that event's.
- No model is called and no embeddings are read. A query's text and a note's
  text are never kept by the screen and never drawn.
- A search is placed by the bundle's id, since that is what a logged search
  names; a row that searched every bundle is every screen's.
- At most twenty pages of the feed and of the query log are read, and the
  episode log's newest 200 notes. A window that holds more is played on its
  newest, and the screen says so.
- A search with no concept of its row in the frame lights the centre alone,
  with its count beside it. An empty answer is a hollow ring at the centre
  that fades.
- Under reduced motion an event lands at once, and the star it reached keeps
  a light until the next event; a search keeps its stars lit, or the centre,
  and nothing fades. A hidden tab pauses the clock.
- The list under the canvas is the same frame as text: the last twenty
  events, oldest first, so the screen reads without a canvas.

States: an empty log says «No event in the window»; a bundle with no current
or deprecated concept says there is nothing to draw and where its tasks are;
a log that is cut, or a graph that is truncated, is said in one line above
the canvas.
