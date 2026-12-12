# capsa admin: the console's design

A reference for a change to the console. `ui/src/styles.css` is this file's
projection; where they differ, this file wins. The landing page has its own
[site/DESIGN.md](../../site/DESIGN.md).

The console is a React application with fifteen screens behind a login: seven
sections in the rail, a section of three screens (System and Memory) or four
(Activity) carrying a switcher between them.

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

## The tasks

| the task | where it goes |
|---|---|
| (a) is the search any good for Y | Search |
| (b) find what is stored about X | Search: the concepts, which the agent's tool answers |
| (c) what is moving, what is next and what needs a person | Tasks: `/board` is every bundle's tasks in one Board, a bundle's own under it |
| (d) a token, the least scope | System — Tokens: a preset («reads only», «reads and writes»); the tool groups a field after Bundles |
| (e) is it healthy; what did the last query cost | Today's sentence of health; System, one cause and one remedy; the last query is the first row of Activity's «What was asked» |
| (f) who called which tool and route, with which token, and what answered | Journal |

## The navigation

The rail names the task and a route keeps its screen's name: no route moves, so a
bookmark opens what it did. The sections are `SECTIONS` and the screens `SCREENS`
in `ui/src/shell.jsx`; the switcher is `ui/src/switcher.jsx`.

| section | routes, and the heading a screen keeps | the task | what it reads |
|---|---|---|---|
| Today | `/` — Today | what happened since I was here; which task is open and who holds it | `/healthz`, `/status`, `/changes`, `/bundles`, every bundle's board, `/queries/misses` |
| Search | `/search` — Search | is the search any good for Y; what the agent gets; what was asked and not found | `/search?mode=…`, `/status`, `/bundles`, `/queries/misses` |
| Memory | `/browse`, `/browse/<slug>/…` — Browse, the catalogue; `/map`, `/map/<slug>` — Map; `/hygiene`, `/hygiene/<slug>` — Hygiene; `/base`, `/base/<slug>` — Bases | what is in it: find a concept, read it, fix it; a bundle at a glance; where its mess is; an owner's hand on a base | a bundle's concepts, a concept with its chunks, versions and lease; a bundle's link graph; the hygiene and the lint report; a base's members, its record, its tokens and its deletion |
| Tasks | `/board` — Board; `/board/<slug>` — `Board · <slug>` | what is moving, what is next and what needs a person; who holds which task | the bundles, every bundle's board, the transitions, `/audit` for the poll |
| Activity | `/logs` — Logs, the feed; `/pulse` — Pulse; `/replay`, `/replay/<slug>` — Replay; `/journal` — Journal | who changed what, when; what the agents asked; is the memory alive; how does the memory work; who called which tool and route, and what answered | `/changes`, `/audit`, `/queries`; `/pulse`; for Replay a bundle's link graph, its change feed and the query log; `/journal` |
| System | `/state` — State; `/tokens` — Tokens; `/users` — Users | is it healthy; a token; a bundle; who signs in as what | `/healthz`, `/status`, `/stats`, `/usage`, `/update`; `/tokens`, `/bundles`; `/users` |
| API | `/api` — API | what a route of the HTTP API takes and answers; send a call | `/api/openapi.json`, the document as the server answers it; the call goes to `/api/admin` with the session |

**The rail by role.** `/api/admin/me` says who is signed in — the login, the
role and the bases with their levels — and the rail is drawn from that answer
(`ui/src/access.js`, pure functions tried by `npm test`). An administrator's rail
is every section. A user's is the sections in which they work — Today, Search,
Memory, Tasks, Activity — and never the Administration: its group is not drawn,
and a route of it (`/state`, `/tokens`, `/users`, `/api`) lands them on their
first screen, the address giving way to it. The foot names the role in words.

**The lines of a user.** A screen asks only what the session is answered, and
where it leaves something out it says so in one line of the muted ink, never as
a failure: the installation's routes (`/status`, the audit log, the query log,
the update check) are an administrator's. A write is offered where the grant is
at `write` or at `owner` and gives the screen's tool group; a reader's card on
the Board is read alone — no menu, no drag, no arrow — and the board says in a
line who does the write. The forms refuse what the matrix refuses before they
ask the server ([docs/roles.md](../docs/roles.md)). A base the session is not
given is never asked: its page is the line with the way back, and a 403 or a 404
reads the session again, so the rail follows a grant that moved. The empty
states lead an administrator to «New bundle» and tell a user who gives a base.

The rail, 220px wide at 960px and more: the brand, the sections with the current
one marked (`aria-current`), who is signed in and Sign out at the foot, which asks
once in the dialog. The foot's line names the running version beside the login;
when a newer release is out, that line says so and is the way to State, and
nothing else of the release is on every page. Under 760px the foot draws no
line: the news stands in the top bar's row, and the rail stays one row. The
switcher stands under a screen's lede and marks the route's
own: **Catalogue · Map · Hygiene · Bases**, **The feed · Pulse · Replay · Journal**, **State · Tokens · Users**. The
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
OPERATIONS   Tasks · Activity
ADMIN        System
owner · Sign out
```

**Today** (`/`). One sentence of health from `/healthz` and `/status` — each figure
a way to the screen that says more, the one that needs the person in the warning
ink. The hero's figure is the share of the chunks with a vector of the configured
identity. Then the newest eight changes, beside what the agents asked and did
not find; **the open work**, the whole width of its row; the bundles and the
sections. A mount reads, a reload reads again; nothing is polled.


The open work is the agent's brief made for a person: the tasks in progress of
every bundle first, the oldest claim first — who holds each, since when, until
when — then the open ones in the board's order, «ready» or «blocked by N». At
most eight rows, each a link to its bundle's board; a bundle with more than the
card shows says «and K more», the way there too. The heading line is «N in
progress · M open» over the bundles that answered; with no task anywhere the
card says «No task is open» and names the Board — no dead end. Nothing is
claimed here: a claim is the Board's. The card reads `/bundles`, then each
bundle's board once, as `/board` does; a bundle whose read failed is
named in one line and the others stand.

**What the agents asked and did not find** is the memory's gaps made for a
person — the loop an agent cannot close alone: the searches of the last seven
days whose newest ask found nothing (`results` at zero) or found weakly — the
search's own `low_confidence` on the row, never a threshold of the page's — the
empty first, at most five, from `GET /api/admin/queries/misses`. A row: the
words, the base as a way to its catalogue — «a deleted base» for one that is
gone, which is no way anywhere and is never read as every base —, «asked N
times», what was found and how long ago. The line above the rows says the searches of the window and how
many of them are on the list: the counts are of searches, so a wording asked
five times is five of them behind one row, and the sentence reads true beside
the hook's. The words are the way to read what the search answered: Search
opens with them in its field and runs them there — the words travel in the
page's memory, never in the address. «Every one» goes to the whole list, whose
one home is Search. The card stands beside the changes, in sight at 1440×900
without a scroll; a session is answered the bases it is given, and a failure
of the read is the card's own line.

```
Today
KNOWLEDGE INDEX   80%  [stack]   │ Totals: Bundles 3 · Concepts 412
capsa is answering. Search by words alone — no embeddings provider; 400 of 500 chunks
indexed. The index: System            (400 of 500 chunks indexed)
What the agents changed              │ What the agents asked and did not find   Every one
2 min  agent  task.claim  guide      │ 12 searches · 2 found nothing · 1 weakly
2 min  agent  task.done   guide      │ when do the proofs have to be checked
… (eight rows)                      │ guide · asked 4 times · found nothing · 3 min ago
                                    │ roll back a release
                                    │ every base · asked 2 times · found weakly · 3 hits
The open work                                              Every board
2 in progress · 5 open
Write a legend         held by p…          tasks/legend · guide since 22 min
Check the proofs             ready        tasks/proofs · guide
Draft the index       blocked by 2        tasks/index · paper
guide · and 4 more
Bundles                             │ The sections: Search · Memory · Tasks · Activity · System
Name · Concepts · Indexed
guide  230  1,480 / 1,480
paper  182    980 / 1,020
```

**The login.** A form with two fields and one button; the focus lands on the
login. The wrong password is one answer, the focus back on the password; four
failures of one login or one peer inside a minute are throttled with
`Retry-After`. A session ended from outside the page makes the next request return
to the form, which keeps the route it came from.

**Search** (`/search`). The legs — vector and word — are chosen side by side,
with the limit and the bundle, and a leg without its provider is named and
cannot be chosen. The reranker is a control only while `/status` names one,
with three choices: Default, which sends no `rerank` and leaves each leg to
the server's switch, and whose words are the switches as `/status` gives them
(«Default — on for the words, off for the vectors»); On; Off. The choice stays
with the screen's last state. A search run again from the log runs with the
reranker it was logged with, and the control follows it — On or Off — so the
next search sends the same. One table a leg, never merged or sorted across:
the legs' scores are not comparable.
A table's head names the mode, the reranker and the latency, and says when the
answer is a fallback or is flagged low confidence. A hit: its place, its score
(the vector's in small under the reranker's), the source as a chip with a text
label, the text as the agent reads it, the model that made the chunk's vector or
«pending», the path, and «more like this chunk»; a hit opens the concept at its
chunk (`#chunk-<ord>`). «What the agent gets», closed under a table, is the answer
as `memory_search` shapes it. The query is content: it lives in the page's memory
alone, never in the address, a link or a history row; the request is
`GET /api/admin/search?q=`, whose query string carries the text.
Under the hits stands the one home of **what they asked and did not find**
(`ui/src/misses.jsx`): the list of Today's card whole, twenty rows and more by
the cursor, in a window of seven days or thirty — two quiet choices. A row's
words run on the screen at once, in the leg the search was logged with and in
its own base — the picker shows the row's —; its base is a way to the catalogue.
The block is asked when the screen opens, beside the screen's own reads; «More»
carries the continuation of the page the list ends with, so no page is read
twice and the last one ends the control; the counts stay the first page's, and
every page is read in the window the first page fixed. A failure of the block is
its own line and the screen stands.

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
WHAT THEY ASKED AND DID NOT FIND       [7 days] 30 days
12 searches · 2 found nothing · 1 weakly
when do the proofs have to be checked
guide · asked 4 times · found nothing · 3 min ago    More
```

**Memory — the catalogue** (`/browse`). The bundles with their counts, then a
bundle as two panes under one bar: the base's name with the way back, and the
filters in one row — a field is its name beside its control, «Current only»
its box beside its label; where the width is short the row wraps. The
catalogue is read whole — the concepts and the tasks — and filters in the
page by type, status and prefix, with «Current only» (draft or stable, and
not a Task; off by default). Columns: Path, Status, Type, Version; a column
the pane cannot hold whole is not shown. The prefix and the type are the
route's query (`?prefix=<folder>/`, `?type=<type>`): the URL is the filter.
A task's chip is its lifecycle in words — `open`, `in progress`, `done`,
`failed` — and a task opened from the board finds its row selected.

A row is a title in the sans at 14px with its chip at the right and its path
under both, in the mono on one line: 41px. Path and Status share the first
cell, so the chip is never the column a narrow pane hides; the pane gives its
padding to the table and holds thirty-six characters of the mono — 306px at
1440, where the list begins at 278px (235px and 506px before). A longer path
is cut with an ellipsis, the whole of it in its title. A base of many rows
scrolls inside its pane — the viewport below what stands over the list — and
the filters stand where they are; while a document is read and the page
scrolls, the pane stays in view.

**The base at a glance** is the right pane on arrival, where no concept is
open — a way in, never a dead end. The base's title and description (its
record); the counts by type and by status and the folders under the prefix
asked, over the rows the catalogue read — a folder's line sets the prefix, a
level at a time, and under a prefix a line says so and is the way to the
whole base — beside the base's five last changes, each a way to what it
changed; and «New concept» for a writer. The whole pane stands inside the
first screen at 1440. A read that fails is one line of its own with the way
to read it again; the pane stands. Nothing is asked of a base the session is
not given.

```
Memory
Catalogue · Map · Hygiene · Bases
All bundles   smoke   Prefix [        ]  Type [Every type ▾]  Status [Every status ▾]  [ ] Current only
Second print run       Dec.     │ Harbor operations
  decisions/second-run           │ A sample project decision …                         [New concept]
Check the proofs        Task    │ BY TYPE                          BY STATUS
  tasks/proofs          open    │ How-to           2               stable          2
First print run         Dec.    │ Decision          1               draft           1
  decisions/first-run           │ FOLDERS                          LAST CHANGES             Every change
                                │ decisions/      1                decisions/first-run
                                │ howto/          2                1 min · concept.put · agent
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
never the vector) and the versions, newest first. The compare of the versions
answers what moved between two of them: a version chosen in the list is «from»
and the current is «to», and two picks — From, To — choose both again. It has
two ways. **Side by side** is two whole texts, each under its version, who
wrote it, when and how large. **Changes** is a line diff of the two: the
frontmatter and the body apart, the frontmatter's first; a line added and a
line removed each carry a sign in the margin — `+`, `−` — over a wash of the
palette's (the accent's tint, the danger's), and are named to a screen reader
by the word, «Added» or «Removed», never by the colour; a line that stands in
both is the muted ink, and a long run of such lines is folded behind «… N lines
the same …», which opens and closes it, three kept at each end. Above the diff
stand the facts — «v2 → v3 · +4 −1» — and which is the newer version. The diff
is computed in the page by `diff.js`, a pure function of two texts, with no
model and no dependency. The states: a concept of one version says «v1 is the
only version: nothing to compare» and asks nothing; a read of one version that
fails is said in its column and the other column stands; two versions with no
line between them say «No line changed between v2 and v3»; a version picked
twice asks for another. «Restore this version» asks once and writes «from» as
a new version through the editor's path. A task in progress carries a `Lease` fact (who holds it, since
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
lint's errors and warnings. `/hygiene/<slug>`: the counts
as figures, then by folder, by type and by writer, the unknown keys most used
and the five most wanted missing targets — every count a way to where it can be
acted on. The findings are on the same screen: `GET /api/admin/bundles/{slug}/lint`,
read once and paged on the page, fifty rows a page, errors first. The safe fixes
are one button behind the dialog, `POST /api/admin/bundles/{slug}/lint/fix` with
`apply`; no other fix is made here, and the screen describes no rule (`capsa
lint --rules` does).

**Memory — Bases** (`/base`, `/base/<slug>`). An owner's hand on a base, and an
administrator's. `/base` is one row a base the session owns — the slug, the title,
the description, the count; a user who owns none is told who gives `owner`, and an
administrator with no base is led to Tokens. `/base/<slug>` is the base read whole
once: its record (the title and the description; the slug never changes), the
members with their levels and tool groups, the tokens restricted to it, and its
life. The forms do what the bounds do (`ui/src/base-data.js`, pure): an owner
gives `read` and `write` and the line says that `owner` is an administrator's to
give; no grant at `owner` has a Level or a Take off under an owner, their own
included; a token is offered for a member at `read` or at `write` alone, restricted
to the base, and its plaintext is shown once in a dialog; nobody revokes a token
here. The deletion asks for the slug to be typed again — an owner's hand must, an
administrator's may leave it empty. A member below `owner` on a base is told in a
line whose hand it is, a base not given is never asked, and a 409 of a member who
would be left with no base is the server's detail as a sentence. The switcher's
fourth name is in the rail for every member: a member below `owner` reads the page
in the order of every screen — the heading, the sentence of whose hand it is, the
switcher — and under it the way onward, the base's catalogue; a base not given is
the sentence and the way back.

**Tasks** (`/board`, `/board/<slug>`). The Board answers what is moving, what is next
and what needs a person. The server names the lane of every card and the page draws it:
Ready, In progress (the widest) and Needs a look, with a narrow Closed rail, from 1100px.
Waiting is a folded group at the foot of Ready; its cards name what each waits for as a
chip, a way to that task. A card under Needs a look that is blocked says «Blocked by»
beside the same chips, on one row. A card is read in one second: the title on two lines at most, the
path on one line cut in the middle, one line of state and the newest note of the journal on
one muted line, with the count of notes. The line of state is the holder with a roundel and
the session short, the time as a person reads it («held 12 min · 23 min left», «4 min left,
running out», «lease ran out 4 min ago») and the health of the lease in a word and a
colour; a card under Needs a look says its reason. The absolute moments of its times stand
in a drawer under the card while it is hovered or holds the focus. The drawer is an overlay
of the card's width: the card keeps its height and nothing under it moves. The first card of
Ready carries «Next»: what
`task_claim next` takes. A card's menu — the «⋯», Enter or the menu key — opens on the
first action and names the transitions its state allows: claim, complete, fail, release, a release with a handoff,
cancel, reopen and the editor; fail, cancel and the handoff ask once in the dialog. On the
same button the arrows reorder a card in its lane — among the cards of its own bundle — and
make the transition that goes that way; the pointer drags second, to the lane where the move
is real. A drag is a wish until
the answer comes: a refused move is said on its card, with the reason and the holder.
`/board` is every bundle's tasks in one Board — a card carries its bundle as a chip, and
the head filters by bundle — and `/board/<slug>` is one bundle's. The head is one line of
figures, each a way to its lane. One timer polls `/audit` every 5 s while the tab is shown:
«Updated N s ago», never a pulsing dot; there is no «Refresh», a write is followed by its
own read of the bundle written. On the Board of every bundle each bundle's answer is drawn
as it comes — a bundle still being read is named in one line above the lanes — and only a
bundle's newest read is drawn: one that ends after a write's reread puts nothing back.

```
Tasks
3 in progress · 5 ready · 2 need a look · 12 closed today          Updated 3 s ago [New task]
READY 5 ──────────────────── IN PROGRESS 3 ─────────────────────── NEEDS A LOOK 2 ──────────── CLOSED 7
Write the legend            Print the posters                    Sew the bindings             DONE 5 · CANCELLED 2
  tasks/write-the-legend      tasks/print-the-posters             tasks/sew-the-bindings     [Today · 7 days · All]
  (P) pressman a1b2c3d4     (P) pressman a1b2c3d4                (S) sewer a1b2c3d4          Number the pages
  Next                      held 12 min · 23 min left            held 3 h · lease ran out    done 20 min ago
                            2 notes · “Twenty of the fifty…      1 note · “Two signatures…  Gild the edges
Check the proofs            Ink the rollers                      Order the paper               cancelled 1 h ago
  tasks/check-the-proofs      tasks/ink-the-rollers               tasks/order-the-paper     Print the covers
  1 note · “The cover is…   (I) inker a1b2c3d4                  Failed                      cancelled 2 d ago
                            2 min left, running out             2 notes · “The mill is…
Draft the index             Fold the wrappers                   Set the type
  tasks/draft-the-index       tasks/fold-the-wrappers             tasks/set-the-type
  Waits for [Write the legend]                                  Blocked by [Order the paper]
▸ Waiting · 2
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
The feed · Pulse · Replay · Journal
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
answer, the age on every figure: the release, search, chunks with a vector, the
concepts, the bundles, the chunks pending, the tokens, capsa's memory, and the
content's figure, which says how the data is protected — the host's way
([docs/hardening.md](../../docs/hardening.md)). Then the indexing a row a bundle
and «Latency by tool» (`/stats`). Polled every 5 s while the tab is visible. One
cause, one remedy: an «Issue:» line stands once, under the figure the cause
belongs to, and names a setting or a command only where it can do it. With no embeddings provider the Search figure says
«words only» and carries the Issue — the two settings, then `capsa index` — and
«Chunks with a vector» says «the same cause as Search». A provider that is set and
fails carries a class, never a message (a provider's message can echo a key); the
class is the server's memory of its last indexing pass, and one the page does not
know reads as `other`.

The Release figure says the running version and, under it, what the last check
read (`/api/admin/update`, read once a mount and on a refresh; the shell's foot
reads it too, and «Check now» moves both). No banner and nothing pulses.

| `state` | the line under the version |
|---|---|
| `ok`, `newer` | «0.4.1 is out» in the accent ink, «the release» as a link, «checked 3 hours ago», «Check now» |
| `ok` | «the latest · checked 3 hours ago», muted, and «Check now» |
| `failed` | «GitHub was not reached at the last check · 3 hours ago», muted, and «Check now» |
| `unchecked` | «Check now» alone |
| `off` | nothing |

«Check now» asks `POST /api/admin/update/check` and reads its answer back. A 429
turns the button to «asked a minute ago» until `Retry-After` has passed. After
the ask the line is a `status`, read as one sentence. The link is made only of an
`https:` address under `github.com/svetlovtech/capsa/releases/`, with
`rel="noopener noreferrer"`; anything else is said and never linked. The page
calls GitHub nowhere.

Under «Search» a configured reranker is named with its two switches as the
server has them — «Reranker: bge-reranker-v2-m3 · the words: on · the vectors:
off» — in the ink, with no badge; the line's title names `CAPSA_RERANK_WORDS`
and `CAPSA_RERANK_VECTOR`, for the console changes neither. Beside it a line
names the installation's tool groups as `/status` gives them — «Tool groups:
memory · tasks · lint», and with `core` alone «Tool groups: core — the five
tools every agent needs»; its title names `CAPSA_TOOLS` and `capsa token
create --tools`, for the console turns no group on or off. Both lines are the
functions of `ui/src/status-lines.js` over `/status`.

| `provider_error` | the Issue under «Search» |
|---|---|
| `unauthorized` | the embeddings endpoint refused the key. Set `CAPSA_EMBEDDINGS_API_KEY` to a key it takes, then run `capsa index`. |
| `unreachable` | nothing answers at the embeddings address. Check `CAPSA_EMBEDDINGS_BASE_URL` — no server listens there, or its name does not resolve — then run `capsa index`. |
| `timeout` | a request to the embeddings endpoint ran out of its time. Check that `CAPSA_EMBEDDINGS_BASE_URL` answers, give `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` more time or serve a model this host can answer in time, then run `capsa index`. |
| `refused` | the embeddings endpoint would not take the request — a model it does not serve, or a text it will not take. Check `CAPSA_EMBEDDINGS_MODEL` and the newest rows in Logs, then run `capsa index`. |
| `other` | the embeddings provider failed in a way this page does not name. Check `CAPSA_EMBEDDINGS_MODEL` against what the endpoint serves and the newest rows in Logs, then run `capsa index`. |

«Use of the models» stands under «Latency by tool»: what the embeddings endpoint and the reranker were asked
(`GET /api/admin/usage?days=N`), a row a role and a kind — the embeddings of the stored chunks, the
embeddings of the queries, the reranker — with the model and the host under the name, a line for each pair
the days asked hold. The calls (the errors beside them, when they are not zero), the texts and the tokens
stand twice: for today and for the days asked. The days are 7, 30 or 90, chosen in the block's head; 30 is
asked first. The last figure of each is an estimate in USD, on a row whose price the operator named; a note
names that price, or says that none is set and names the setting — the configuration is the way, and the
console writes no setting. A provider that is configured and was not asked is a row at zero; with no provider
configured and no call in the days asked the block says so in one sentence. The calls and the tokens are what
each provider's own answer reports: a call that reported none is counted in the note and adds no token, no
number is guessed, and the days are UTC. The block is read once a mount, on a refresh and when its window
changes; to a token restricted to its bundles the route is refused and the block says so.

```
System
State · Tokens
capsa is answering. Version 0.2.1-… · Updated just now   Refresh
RELEASE                SEARCH                 CHUNKS WITH A VECTOR
capsa 0.4.0            words only             0 of 6
0.4.1 is out — the release · checked 3 hours ago   Check now
⚠ No embeddings        the same cause
  provider is set.
  Set CAPSA_EMBEDDINGS_BASE_URL and CAPSA_EMBEDDINGS_MODEL, then run capsa index.
CONCEPTS 7 · CONTENT: how the data is protected · BUNDLES 1 · …
INDEXING BY BUNDLE   guide · 7 concepts · 6 chunks · 0 vectors
LATENCY BY TOOL      memory_search · 7 calls · 11.6 ms · 3.4
USE OF THE MODELS                                   Last [30 days ▾]
Use                 TODAY: calls · texts · tokens · estimate   LAST 30 DAYS: the same four
Embeddings — stored chunks
bge-m3 · 127.0.0.1:11434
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
console. A bundle's row says what its manifest says: «read-only» in the warning
ink, and «N fields mapped». The second is a button that opens the pairs, a
field and the kind of its edge on a line, beside the write policy. A bundle
whose last import said nothing says nothing. Nothing of a manifest is changed
here: the bundle's `index.md` is the way, and one muted sentence under the
table says so when a row gives it a reason.

```
System
TOKENS                                        BUNDLES
name       scopes      bundles  last used     guide · 7 concep…
                                            read-only · 3 fields mapped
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

**System — Users** (`/users`). An administrator's alone. One table — the
installation's users — and, for each row, the changes: the login, the role, the
bases as chips in the command line's writing (`slug:level`, or
`slug:level:groups` where the grant names some; «every base» for an
administrator), when the account was made, the door open or closed. The changes
are quiet buttons in the row: Password, Role, Bases, Disable or Enable. **New
user** stands under the table: the login, the password twice, the role, and the
bases — a row a base of the installation, a checkbox, the level and the tool
groups («every group», or some of the five untied; `memory` is never untied: it
is never refused to a grant that holds the base). A base ticked is given at
`write`, as the command line reads a bare slug. The forms say the server's
bounds before they ask (`ui/src/users-data.js`): a user is given at least one
base, the last administrator is never made a user, a login's and a password's
grammar; a refusal the server answers is its detail as a sentence. The password
is typed unseen, is sent once in the body and is kept in the state of one
dialog: the dialog is mounted while it is open, so its fields are emptied when
it closes. Closing the door asks once and says how many sessions ended.

```
System
USERS
login   role           bases                made    door    changes
avery   administrator  every base           12 Dec  open    Password Role Bases Disable
blake   user           atlas:owner          12 Dec  open    Password Role Bases Disable
                       boreas:read
casey   user           ops:write:memory,lint 11 Dec  closed Password Role Bases Enable
[New user]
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
| Today | «Nothing has changed since the bundle was made»; «No task is open», naming the Board; on the card of what was not found: «No search of the agents in the last 7 days yet», and «Every search of the last 7 days found something — N of them» | eight changes, eight tasks; the card of what was not found: five rows and «Every one» |
| Search | before the first search the lede says what to do; no hit: «Nothing in the words' index matches — try the words an agent would use, or another bundle»; the block of what was not found: Today's card's two lines, in the window chosen, and a wider window for a narrow one's | a hit's text is the chunk as the agent gets it; the block: twenty rows and «More» |
| Memory | «This bundle has no concept yet. New concept is the way in.», and the base at a glance says «Nothing to count yet: the base has no concept.»; a filter without a match: «Nothing matches these filters. Clear them to see the whole bundle.»; on `/base`: «No member yet. Add one: a user at read or at write.», and «No token is restricted to this base alone.» | the list scrolls inside its pane; the folder lines of the base at a glance stop at twelve with «More folders (12 of N)»; a read of the glance that fails is one line, the pane standing; the reader's measure is 72ch; the versions newest first; on `/base/<slug>` the record, the members, the tokens and the life of the base stand in that order |
| Tasks | on `/board`: «No bundle holds a task yet», naming the way to a bundle's board; on `/board/<slug>`: «No task in this bundle yet — New task makes the first» | a lane shows its first fifty cards (ten of a bundle on `/board`) and says «First N of M»; the rail lists the newest six and names the catalogue; a title stops at two lines, a path and a note at one |
| Activity | no change in the window: the window named, «Widen»; «No search in the log yet» | the feed pages by its cursor; the query log the newest fifty |
| System | «No search in the log yet» where «Latency by tool» has no row; «Use of the models» says that no provider is configured and no model was asked | nine figures in rows of three under 1024; a figure of «Use of the models» never breaks, its name breaks at the dash and its model and its host between them |

### Density and type

| the place | the type |
|---|---|
| a view's heading | the sans, 27 to 36px with the width; the lede under it at 14px in the muted ink, one sentence saying the task |
| a card's heading | the sans at 15px, semibold |
| a row | the sans at 14px for a name and a note's text; the mono at 12–13px for an age, an actor, a path, a figure; numbers right in tabular figures; a row 32 to 39px |
| a figure | the mono at 24px, its label in the sans at 12px in capitals; its reason and remedy in the sans at 13px |
| a control | the sans at 13px in a 4px radius; one primary a view; the loud red on a destructive confirm alone |
| prose | the sans at 14px/1.65, a 72ch measure |

A section of a screen stands `--space-6` — 28px at the console's 14px root, the
same width on Hygiene, Journal and Logs — from the one before it, whatever ends
that one. A line of help or an action row that ends a section keeps that space
under it (`styles.css`, `.view > section > .help:last-child`): a heading never
stands against a button.

Above the fold — 900px high at 1440 — a screen answers its task without a scroll:
Today in its hero and its totals, Search in its form and first hits, System in its
sentence and figures, Tasks in the first card of
each column. Nothing decorative stands above a first row.

### The narrow screen

Under 760px: the rail is the one control of «The navigation»; the Board shows one
lane at a time behind a segmented control that carries the counts, Waiting folded
under Ready; a card is the row's full width and its line of state wraps, never
clipped. A table's first column stays while the rest scrolls
inside the wrapper (`position: sticky`); the wrapper's cut edge is a rule of the
strong border; a cell's side padding is the small one, so the hours of the latency
are whole on a 360 phone. The catalogue's list comes first and the document
under it: the list is bounded by the screen (its first row at 395px at 390 and
at 360), and the filters wrap in their row above. A note's text is the row's full width; a figure and its
reason stack; Pulse's timeline names its last day whole at every width. The
Search screen's reranker control stands on a row of its own, its name above
the select, which takes the row's width: a native select cannot wrap, and the
first choice is a sentence. «Changes» is one column — a line removed, then the
line added under it — and from 40rem in its pane a line changed is the two on
one row; «Side by side» stacks under 52rem, as it did.

```
≡ capsa   Menu · Tasks         Sign out
Board · guide
[ 5  Ready ][ 3  In progress ][ 2  Needs a look ][ 7  Closed ]
3 in progress · 5 ready · 2 need a look · 12 closed today
[New task]                                     Updated 3 s ago
READY 5
Write a legend
  tasks/legend · (p) proof a1b2c3d4
  held 12 min · 23 min left
  3 notes · “the cover st…
A cell never narrows below its least width: four of its characters and its side
padding (`styles.css`, `:where(.table th, .table td)`; a class's own `min-width`
wins over it); a path's is twelve (`logs.css`, `.table td.logs-path`); the line of
a token's tool groups is 7rem (`tokens.css`, `.cell-note`). A table whose columns
do not fit scrolls inside its wrapper. The price is named: Tokens' columns sum to
617px at 820, where the wrapper is 544, so its table is cut there by 73px
(measured in headless Chromium at 390, 360 and 820, 2026-12-07). The table of
Users is not cut: under 760px a user is a card (`users.css`) — the login and the
role with the door, the bases as chips, when the account was made, and the actions
as a row — for its last column is every action, and a cut put them out of reach
(measured in headless Chromium at 390, 2026-12-12). The five wide tables of
Hygiene are cards too (`hygiene.css`): the list was cut by 223px at 390, the
tables by folder, by type and by writer by 277px each and the
findings by 193px, where the wrapper is 356 (measured the same day). A bundle, a
folder, a type or a writer is the title of its card and every count under it is
named by its column; a finding is its severity, its rule and its line on one
row, then its path, its message and its fix. Its two-column tables — a key and
how many — stay tables.

### Time

`When` (`ui.jsx`) stands on every screen where a stamp does: the age in the body,
the stamp in the title, in the browser's zone (`<time datetime=…>`). «just now»
under a minute, then the larger unit rounded — min, hour, day, week, month (thirty
days). A time ahead of the clock is «in N min» (a lease's end: «since 2 min ago ·
free in 5 min»); on the Board a lease is «held 12 min · 23 min left», its absolute
moments in UTC in a drawer under the card while it is hovered or holds the focus; an absent or an
unparsable time is «never» on Tokens' Last used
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
editor) and `diff.js` (the line diff of two texts, drawn by the compare of the
versions), `map.jsx`, `hygiene.jsx`, `board.jsx`, `logs.jsx`, `misses.jsx` (what the agents
asked and did not find: a card on Today, the whole list on Search) with
`misses-data.js` (its pages joined in one list, and a row's ask),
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
| type scale | over a 14px root, the tokens of a place in `styles.css` — `--type-view` `clamp(27px, 3vw, 36px)`, `--type-figure` 24px, `--type-card` 15px, `--type-body` 14px, `--type-control` and `--type-note` 13px, `--type-data` and `--type-label` 12px — each the number «Density and type» names; the reader sets its body at 14px/1.65, a 72ch measure | — |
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

The screens that draw the data as a picture: the map, the pulse, the replay. A
mark whose meaning is not written here is not drawn.

- A star is a concept: its size the square root of its chunks (3 to 12px), its hue
  its `type` (the name hashed, the same on every load), its lightness its status —
  `stable` bright, `draft` dim, `deprecated` an outline only. A ring marks
  `human-reviewed` and `verified`. A line is a link, and one with an end outside the view a faint dashed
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

**The replay** (`/replay`, `/replay/<slug>`). Activity's third screen: `/admin/replay`
lists the bundles, and `/admin/replay/<slug>` plays one. It answers «how does the
memory work» by playing a bundle's logs as events over the map's stars.

| what | where it comes from | what is drawn |
|---|---|---|
| a star, its lines | the bundle's link graph, as the map draws it | the field at rest before the first event |
| a write | the change feed: `concept.put`, `concept.edit`, `concept.deprecate` | an orb from the actor's mark to the star; the star is born at its first write |
| a delete | the change feed: `concept.delete` | the star fades to a hollow ring that stays |
| a search | the query log: `created_at`, `hits`, `results` | an orb from the asking token's mark to the centre; there the concepts its row kept light up in their order, the first brightest and the longest |
| a task's row, an import | the change feed | the list alone |

- The clock walks the events, not the hours: the frame is «the memory after event
  k», and the date beside the scrubber is that event's.
- No model is called and no embeddings are read. A query's text is never kept by
  the screen and never drawn.
- A search is placed by the bundle's id, since that is what a logged search names;
  a row that searched every bundle is every screen's.
- A search with no concept of its row in the frame lights the centre alone, with
  its count beside it. An empty answer is a hollow ring at the centre that fades.
- At most twenty pages of the feed and of the query log are read. A window that
  holds more is played on its newest, and the screen says so.
- Under reduced motion an event lands at once, and the star it reached keeps a
  light until the next event; a search keeps its stars lit, or the centre, and
  nothing fades. A hidden tab pauses the clock.
- The list under the canvas is the same frame as text: the last twenty events,
  oldest first, so the screen reads without a canvas.

Its empty states: a log with no event says «No event in the window»; a bundle with
no current or deprecated concept says there is nothing to draw and where its tasks
are; a log that is cut, or a link graph that is truncated, is said in one line above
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
  request shows the API's `detail` with its status and a retry. A card that is
  one of several on a screen fails alone: its own line, and the others stand.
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
checks against the stubs and 272 against live instances, 0 failures.

| the screen | against a stub | against a live instance |
|---|---|---|
| the login and the shell | 42 | 45 |
| the search playground | 56 | — |
| the content browser | 57 | 53 |
| the board | 47 | 67 |
| the state | — | 30 |
| the logs | 43 | 36 |
| tokens and bundles | — | 41 |

What each drive covers, and what no drive has run:

What no drive has run:

- Search: a vector leg through a real model's endpoint.
- The state: the line after a model switch, the poll's pause in a hidden tab, the
  page without JavaScript.
- Tokens and bundles: a 400 on a delete; a copy a browser writes.
- The map: a stub of the routes; the keyboard alone.
- The pulse: the AA gate; a listing cut at its page against a live server.

Later drives, each on its own stand and apart from the counts above, all on a
loaded host (upper bounds, not latencies): the palette at 1440, 820 and 390 on
2026-12-08, 36 checks a size; the map on 2026-12-06, 68 checks and 24 of the AA
gate, 898 stars and 534 lines settling in 1.59–1.63 s after the navigation; the
pulse on 2026-12-06, 122 checks, drawn 215–271 ms after the navigation; the
compare of the versions on 2026-12-12, 116 checks at 1440, 390, 360 and in
the dark mode, with the reader's boxes the same to a tenth as `main`'s when the
compare is closed.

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
| Today's cards, modelled on `overview.jsx`: the hero «Knowledge index» with `IndexStack`, the totals, the bundles' table, the newest changes | the sign-in's poster; `useRead` — Today reads with `useGet` |

The rail is the window's height and stays in view while the page scrolls. `Loading`
is a line whose fill runs end to end, under reduced motion too; nothing else moves
but the dialog's fade. A screen's own stylesheet keeps what is the screen's alone:
what the shared pieces of `styles.css` and `ui.jsx` give is not written again there.
