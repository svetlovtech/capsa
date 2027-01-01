# capsa admin: the console's design

The console ships with the binary. Its seven role-aware sections share a
navigation shell, controls and colour tokens. The [landing page](../../site/DESIGN.md)
uses the same mark and typeface.

## The direction

Members should be able to find a note, see who last worked on it and pick up a
task directly from the workspace. Give administrators a quick way to see the state
of the index and reach the details of a problem. Keep the most frequent actions
within reach on a phone.

The open rings of the capsa mark recur in the sign-in illustration and the
overview. Both use a decorative SVG. The rest of the interface gives that space
to paths, titles, changes and controls.

## The tasks

| the task | where it goes |
|---|---|
| (a) is the search any good for Y | Search |
| (b) find what is stored about X | Search: the concepts, which the agent's tool answers |
| (c) what is moving, what is next and what needs a person | Tasks: `/board` is every bundle's tasks in one Board, a bundle's own under it |
| (d) a token, the least scope | System — Tokens: a preset («reads only», «reads and writes»); the tool groups a field after Bundles; a webhook's address a field in the mint form and in the Webhook dialog — an administrator's alone, refused under its field as given when the rule refuses it |
| (e) is it healthy; what did the last query cost | Today's sentence of health; System, one cause and one remedy; the last query is the first row of Activity's «What was asked» |
| (f) who called which tool and route, with which token, and what answered | Journal |
| (g) which feature is on; turning one | System — Plugins: a switch a plugin; one turned off keeps its data |

## The navigation

The rail names the task and a route keeps its screen's name: no route moves, so a
bookmark opens what it did. The sections are `SECTIONS` and the screens `SCREENS`
in `ui/src/shell.jsx`; the switcher is `ui/src/switcher.jsx`.

| section | routes, and the heading a screen keeps | the task | what it reads |
|---|---|---|---|
| Today | `/` — Today | what happened since I was here; which task is open and who holds it | `/healthz`, `/status`, `/changes`, `/bundles`, every bundle's board, `/queries/misses`, `/recent`, every bundle's hygiene |
| Search | `/search` — Search | is the search any good for Y; what the agent gets; what was asked and not found | `/search?mode=…`, `/status`, `/bundles`, `/queries`, `/queries/misses` |
| Memory | `/browse`, `/browse/<slug>/…` — Browse, the catalogue; `/map`, `/map/<slug>` — Map; `/tree`, `/tree/<slug>` — Tree; `/hygiene`, `/hygiene/<slug>`, `/hygiene/<slug>/duplicates` — Hygiene, its page of duplicates; `/base`, `/base/<slug>` — Bases; `/review`, `/review/<slug>` — Review; `/trash`, `/trash/<slug>` — Trash; `/files`, `/files/<slug>` — Files, an administrator's alone; `/reads`, `/reads/<slug>` — Reads, an administrator's alone; `/eval`, `/eval/<slug>` — Eval, an administrator's alone | what is in it: find a concept, read it, fix it; a bundle at a glance; where its weight stands by folder; where its mess is; an owner's hand on a base; what is stale, doubled or broken; what was deleted, and bring it back; a base's files and the connections that bring them; who read what, by token or by document; the quality of the search by a base's regression cases | a bundle's concepts, a concept with its chunks, versions and lease; a bundle's link graph; a bundle's tree — its folders with their documents and bytes; the hygiene and the lint report; a base's members, its record, its tokens and its deletion; a bundle's review, its candidates by reason; a base's trash; a base's assets by the listing, its connections; a base's reads by token or by document; a base's eval — its figures and a page of its cases |
| Tasks | `/board` — Board; `/board/<slug>` — `Board · <slug>` | what is moving, what is next and what needs a person; who holds which task | the bundles, every bundle's board, the transitions, `/audit` for the poll |
| Activity | `/logs` — Logs, the feed; `/pulse` — Pulse; `/replay`, `/replay/<slug>` — Replay; `/journal` — Journal | who changed what, when; what the agents asked; is the memory alive; how does the memory work; who called which tool and route, and what answered | `/changes`, `/audit`, `/queries`; `/pulse`; for Replay a bundle's link graph, its change feed, the query log and the journal; `/journal` |
| System | `/state` — State; `/tokens` — Tokens; `/users` — Users; `/plugins` — Plugins | is it healthy; a token; a bundle; who signs in as what; which plugin is on | `/healthz`, `/status`, `/stats`, `/usage`, `/update`; `/tokens`, `/bundles`; `/users`; `/plugins` |
| API | `/api` — API | what a route of the HTTP API takes and answers; send a call | `/api/openapi.json`, the document as the server answers it; the call goes to `/api/admin` with the session |

**The rail by role.** `/api/admin/me` says who is signed in — the login, the
role and the bases with their levels — and the rail is drawn from that answer
(`ui/src/access.js`, pure functions tried by `npm test`). An administrator's rail
is every section. A user's is the sections in which they work — Today, Search,
Memory, Tasks, Activity — and never the Administration: its group is not drawn,
and a route of it (`/state`, `/tokens`, `/users`, `/plugins`, `/api`) lands them on their
first screen, the address giving way to it. The foot names the role in words.

**The rail by plugin.** A section of a plugin names it in the table of sections
(`plugin`), and `/api/admin/me` names the plugins that are on: the rail drops a
section whose plugin is not among them, for an administrator as for a user, and
a route under it lands on the first screen shown — the rule that stands for a
route a session is not shown. The plugin's data stays; the screen is gone while
the plugin is off ([docs/plugins.md](../../docs/plugins.md)).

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

The rail groups sections by task, marks the current section and keeps the
account, role, sign-out and release information close together. The top bar
offers Find on every screen, and the bell beside it. A switcher below the introduction connects
sibling routes and marks the route's own: **Catalogue · Graph · Tree · Hygiene · Bases · Review · Trash · Files · Reads · Eval**,
**The feed · Pulse · Replay · Journal**, **State · Tokens · Users · Plugins**. A route change moves focus to the view heading. An unknown
route offers a way home.

Under 760px, Menu opens the sections. Escape returns focus to Menu. Choosing a
route closes it. Find stays visible when the menu is closed.

**The palette** opens over any screen: Ctrl+K (⌘K on a Mac), which also closes it,
`/` where no text control has the focus, or Find in the top bar. One field over the seven sections, the screens and every bundle's
concepts, whatever their status; under two characters the screens alone, then at
most five screens, three bundles and eight concepts, the best match of a path, a
name, a title or a description first and on a tie a current concept. A query is
read as typed, then in look-alike writings (`сасне/снеск-тор` is `cache/check-top`)
and on the other keyboard's layout (кгт is `run`). The index is kept in memory for
sixty seconds and nothing in the browser. The arrows walk the rows, Enter opens,
Escape closes and returns the focus; a choice goes through the leave guard, as
every link does.

**The bell** gathers what an administrator should see first, from three routes
that stand and over the last seven days: a task whose lease ran out and the
janitor put back to open (the change feed's newest page), an import that
answered an error (the journal's rows of the import route whose status is an
error — a status, never a claim that something changed) and a question the
agents keep asking that finds little or nothing (the misses' first page). It stands in the top bar for a session whose rail
names the three screens it leads to. The count is of the rows not yet seen —
none, and the bell is quiet; the label names the count either way. The panel is
the browser's own dialog: the focus stays in it, Escape closes it and it
returns to the bell. Each row says what happened and when, with identifiers and
the misses' words alone, and links to its screen — the task on the board, the
journal, the misses page; a page that was cut inside the window says «more».
The journal's cursor runs one way, so its window is read by widening the start
step by step, five pages at most; when the cap stops the read inside the
window the group is cut and keeps its notice — the empty state, which stands
for three whole groups alone, never covers a window the read did not reach. A
link the console takes closes the panel; a click the browser takes elsewhere,
and one the leave guard refuses, leaves it open. A miss's words go to the
Search screen through the page's memory alone: a screen already open takes them
as they arrive and runs the search at once, over a result it restores from the
way back as over none. A cut group that kept no row says what it read — the
part of the window — never that the window is empty.
The routes are read once when the shell mounts and again when the panel opens,
never on a timer. Seen is the browser's memory alone — a key by the login and
the row's key, never a miss's words — and «Mark all seen» empties the count;
nothing is written to the server. The empty state names the window.

## The screens

**Today** (`/`). Workspace overview shows bundle, concept and edge counts,
indexed chunks, server availability and a direct link to Search. An edge is
a link from one concept to another; the figure is the sum over the bases the
session is shown, links to the Galaxy, and a line under the figures says that
the near edges of meaning are not counted. A base's line in the list under it
says its own edges beside its concepts. The status of
the whole installation is available to administrators only. Member totals come
from the bundles that person can access. Each read can fail independently.

Knowledge bundles and Recent changes show five rows each before expansion.
A bundle opens its catalogue. Changes link to their subject when available.
Open work comes from the boards. Refresh requests fresh data. An empty workspace
offers the administrator a way to create a bundle and tells a member who can
grant access.

**What the agents asked and did not find** is the memory's gaps made for a
person — the loop an agent cannot close alone: the searches of the last seven
days whose newest ask found nothing (`results` at zero) or found weakly — the
search's own `low_confidence` on the row, never a threshold of the page's — the
empty first, at most five, from `GET /api/admin/queries/misses`. A row: the
words, the base as a way to its catalogue — «a deleted base» for one that is
gone, which is no way anywhere and is never read as every bundle —, «asked N
times», what was found and how long ago. The line above the rows says the searches of the window and how
many of them are on the list: the counts are of searches, so a wording asked
five times is five of them behind one row, and the sentence reads true beside
the hook's. Over the list stands a line of the counts by attempt — the searches
of the window, how many found nothing and how many weakly with their shares, and
the recoveries, a search with hits after an empty ask of the same words, base,
tool and mode — for the list's counts are of its lines and each ask is a search
of its own; under it, when the counts hold a recovery, that a later result can
reflect changed filters and does not prove relevance. The words are the way to read what the search answered: Search
opens with them in its field and runs them there — the words travel in the
page's memory, never in the address. «Every one» goes to the whole list, whose
one home is Search. On Today the card stands third in the first row, beside
the changes, in sight at 1440×900 without a scroll; a session is answered
the bases it is given, and a failure of the read is the card's own line.

**The cards under the open work** (`ui/src/home-widgets.jsx`; what each keeps
of an answer and the addresses of the reads are in `home-widgets.js`, pure)
are the week in four looks. **The week's misses** is the card above as it
stands — the counts and the newest rows of `GET /api/admin/queries/misses`
over seven days; it is not drawn twice. **New documents** stand first in a
row of three under the open work: the concepts first written in the last
seven days, from `GET /api/admin/recent?days=7` — the count, the count by
bundle and the newest five, a row the title (the path when the file has none),
the bundle, the path and the day, each a way to the concept; «Catalogue» is
the way out. The route is the whole installation's, an administrator's alone:
a session without the admin scope is never asked, and the card says whose
read it is. **Leases that ran out** stand second: every bundle's board is
read, and a card is kept whose lease the board names `ran_out` — a task in
progress that holds no lease is not one —, the count over the cards the
boards answered and the newest three, the latest to run out first: the title,
the bundle, held by whom since when and when the lease ran out, each a way to
its bundle's board. A lane of Needs a look — where such a task stands — that
holds more cards than the card reads is named in a line under the rows, for
the count may be short of the lane's — and the line stands alone when no row
is among the cards answered: a board read in part never says that no lease ran
out. **Stale concepts** stand third: every
bundle's hygiene is read, the bundles with a stale concept are named, the
worst first, with the count over them, each a way to its hygiene, and
«Review» goes to the review. Each card loads on its own; a mount reads and
nothing is polled — the page's Refresh reads again; a failure is the card's
own line with «Try again» and the others stand, and a bundle whose board or
hygiene was not read is named in one line inside its card. **The reads of
Home count nothing:** every request of the page carries `inspect` as the
console's switch stands, and a session's GET with `inspect=true` leaves no
row in the journal.

**The trend's line under a number** (`Trend` of `home-widgets.jsx`; its words
are in `home-trends.js`, pure). Each number of Home that `GET
/api/admin/trends?days=7` answers with a pair stands beside last week's: the
bundles and the concepts of the summary, the count of the new documents and
the card of the misses. One small line under the number: an arrow — up, down
or flat — and the difference, `+12`, `−3`, `±0`, in the muted ink of the
surface it stands on; **the arrow says the direction and nothing more, and no
colour says good or bad** — what a number means is the reader's. The line is
read as «12 this week, 9 last week, up by 3» by a text out of sight
(`.sr-only`), the glyph hidden from a reader, never by the arrow alone; at
390 px it wraps under its number and widens nothing. A number whose last week
the store cannot answer — the edges, the indexed chunks, the tasks in
progress and open, the stale concepts, the leases that ran out — is absent
from the route with a why and shows the number alone, with no line and no
word of why; before the route answers, and for a session without the admin
scope, which is never asked, every number stands as it did. The line of
Concepts compares the figure above it: the pair counts every live concept of
the installation, a Task among them, as the summary's figure does — while the
count of the new documents leaves a Task out, for a Task is not a document.
The card of the misses has its line under the counts of its list: it counts
the searches of the window that answered nothing, not the weak ones the counts
name beside them, and a window with no row on the list — no counts — draws no
line. **A document's path** in the new documents breaks between its segments and never
inside one — a segment a box of its own, as the Journal draws one — and its
day is a stamp through `When`, as on every screen where a stamp does.

**The login.** A labelled login and password form with a password visibility
control and help for the first administrator. The wide layout places the brand
illustration next to the form. Keep the form in view on a phone.

**Search** (`/search`). The legs — vector and word — are chosen side by side,
with the limit and the bundle, and a leg without its provider is named and
cannot be chosen. Each hit stands by its **snippet with the query's terms
marked** — a term is a run of letters and digits, marked where it stands whole,
whatever its case, with no prefix and no stemming (`status` does not mark
`statuses`), the rule the word search's tokeniser is documented by; the marks
are children of the text, never a markup string, and the whole passage stands
under «More». Beside the path the hit shows the document's **counters of use**
in words — opened, shown by both legs, use — «never opened» where the
document was never read and «Counters unavailable» where the read failed:
the console's own read of them after the search, which writes nothing. The reranker is a control only while `/status` names one,
with three choices: Default, which sends no `rerank` and leaves each leg to
the server's switch, and whose words are the switches as `/status` gives them
(«Default — on for the words, off for the vectors»); On; Off. The choice stays
with the screen's last state. A search run again from the log runs with the
reranker it was logged with, and the control follows it — On or Off — so the
next search sends the same. **Inspect** is a switch of this page and of the
reader's, one state for both, kept in the page's memory alone as the Journal's
«Live» keeps its own: on, a search is asked with `inspect=true` — no show is
counted and the query log keeps no row — and a badge says so; off, a search
counts as it always did. One table a leg, never merged or sorted across:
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
every page is read in the window the first page fixed — so the line of the
counts by attempt over the list is the first page's, in the same window. A
failure of the block is its own line and the screen stands.
A line of one standing base offers an administrator — and nobody else —
**«Keep as a regression case»** (`ui/src/eval-cases.jsx`): a dialog finds the
line's newest ask in the query log, chooses the file among the base's concepts
by path or title, a section among the file's headings when it has any, and
shows exactly what will be kept — the question, the base, the tool and the
mode from the log, the file, the section — before «Save» sends the entry's id,
the file and the section alone: a question's text is never sent by the console.
The dialog stays, locked, while the save is in flight. A case is a row of the
database (`eval_cases`), kept by an administrator and never sent as text; its
result — solved, not solved, or the target gone from the base — is written by
`capsa eval run --cases <base>`. Under the list **the regression cases** of
one base — chosen among the session's — say how the last run found each, a
case that regressed first, with the drop asked on its row.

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
12 searches in the last 7 days · 3 found nothing (25.0 %) · 1 answered weakly (8.3 %) · 2 answered again with hits after an empty ask
A later result can reflect changed filters and does not prove relevance.
12 searches · 2 with nothing or a weak answer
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
Catalogue · Map · Hygiene · Bases · Review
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
table of contents. «Raw file» is the verbatim content. Beside the two, **Inspect** — a
look, not a use, for a cleanup of a bundle: on, the concept is asked with
`inspect=true`, its reads stand as they are and no opening is counted, no row
is written in the journal, and a badge says so; the switch is the Search page's
own. The facts under it are asked the same way while the switch is on — the
chunks and a next page of them, the versions and the two of the compare: no row
in the journal — and asked again when the switch moves. Under the facts: the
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
when, until when; never the token's id). Leaving an edited concept asks through the
browser's own confirm.

**The editor** (`browse.jsx`, `markdown-tokens.js`). The whole file is a monospace
`textarea`, and over it the highlight of its Markdown: the text is read by a
tokenizer of the console's own — no dependency, no model, no call — into the
tokens of a reading subset of CommonMark (the frontmatter block, ATX and setext
headings, emphasis and strong, code spans, fenced and indented code, links and
images, list markers, block quotes, a thematic break), a token holding the ones
inside it, and each is drawn as a span of its class in a `pre` over the
`textarea`, in the palette's colours. The `textarea` alone holds the text — its
glyphs transparent, its caret its own — and the overlay never edits, selects or
receives a key: it follows the `textarea`'s scroll and is hidden from a screen
reader. It stands over the `textarea`, not under it, so a selection stays
readable under the coloured text (the console's `::selection` is an opaque
wash). The two share one font, size, line height, padding, border and the
scrollbar's gutter, so a glyph stands over its glyph whether the text scrolls
or not. Save and Ctrl+S send `expected_version`, the version the editor opened;
a 409 is answered in place with two ways out, each asking once: load the stored
version, or overwrite anyway.

**«The original»** (`reader.jsx`, `Source`). Under the body of a `type: Document`
concept: one link to the source by its hash — opened in a new tab where a
browser shows the type, saved where it does not, HTML and SVG always — and
the facts the door of files answers: the name, the bytes, the type, the hash
and the reader. A picture or a scan says that no text was read; a source the
store does not hold says so in one sentence and gives no way to it; a door of
files that failed once the concept was read says so in its own line, with the
status and «Try again», and the body stands. The page read the concept once and
hands the reader the source of its view — the hash and the reader as the
server parsed the frontmatter; the console reads no key of a file — so the
door of files is the reader's one request: «Try again» asks it again, and its
401 ends the session as on every route.

**«Superseded by»** (`browse.jsx`, `Succession`; `succession-data.js`). The
facts of a deprecated concept carry a line of their own: the way into the
successor the walk over `superseded_by` reached — a link, and the chain in one
line when it is longer («via …», the three concepts nearest the one read) — or
the sentence of a walk that stopped, saying which and why: a concept the
session is not given, a replacement no longer in the base, one outside current
knowledge, a cycle — from the concept the chain repeats, the way into it left
out —, two ways — alternatives, naming the concept that named them —, or the
limit of the walk — which says that the walk could not tell a unique
successor, never that the chain is longer than it read.
Every string of the answer is a text node and every concept the line names is a
link; a read that waits or fails is said in the line, at the cell's size, as
the reader says any other. A current concept gains nothing.

**Memory — Graph** (`/map`, `/map/<slug>`): «The views». It is reached from the
switcher and from the catalogue's head, never from the rail on its own.

**Memory — Tree** (`/tree`, `/tree/<slug>`). A bundle by its folders: the path
prefixes under the one asked, each level down to the depth asked, with the
count of the documents under each, their bytes in words and a bar of the row's
share among the rows of its level — where the weight of a base stands, before
any search. It stands beside the Graph in the switcher and is reached from
there alone. The address is the filter, as the catalogue's: `?prefix=` names
the folder and `?depth=` (1 to 8) how deep; a row opens the level under it, a
history row stands behind it, and the way up stands beside the lede. A
document is what the catalogue shows — live, of a current status, never a
Task — and its bytes are its content's as the database holds them; an asset's
are its file's own. The read is the administrator's alone (`GET …/tree`, on
the admin API): a member is told so and nothing is asked; a base the session
is not given says so with the way to the list, and an unknown one the same. A
base with no document says so. The bar's width and the row's indent come
through custom properties the style object sets, never a style attribute.

**Memory — Reads** (`/reads`, `/reads/<slug>`). Who read what in a base, by
token or by document — an administrator's alone: every route the page asks is
the admin API's (`GET …/reads`), and a session that is not one is told so in
one line and the page asks nothing. The views are the address's: `?by=token`
lists the callers that read the base's documents — the name as the journal
spells it and the token's id, never a prefix or a hash —, the documents each
read, the reads and the last read, the most reads first, then the latest, then
the id, and **a token that read nothing of the base last**, at zero;
`?by=document` (absent: this one) is the listing that stands, by the last read
ascending — **a document nobody read is the oldest and stands first** —, each
row with the document's own figures, `opened` and `shown`, and one figure from
the journal: its readers, a count; a document with none says «never read by a
named caller» beside its figures. `?token=<id>` narrows the callers' page to
the documents one caller read — a path, a link to Browse —, and `?path=<path>`
the documents' page to one document's readers; a link stands back to the whole
side. The page says what it counts: **a read is an answered call of the journal
that names the document, within the retention**; a document's shows in answers
to searches name no caller — they are its `shown`. A page is a hundred and
more by the cursor, which stays in the page's memory. A base with no document,
and a journal with no caller that read the base, each say so.

**Memory — Eval** (`/eval`, `/eval/<slug>`). The quality of the search in a
base, as the last run over its reviewed set left it — an administrator's
alone, as the Reads': every route the page asks is the admin API's
(`GET …/eval`), a session that is not one is told so and nothing is asked,
and `/eval` is the list of the bases. **A figure is the mark the last
`capsa eval run --cases <base>` left on each regression case of the base:**
solved when its file is among the first five under its section. The base's
figures stand as five links, a count over the words of its result — a case
that regressed (solved at the run before, not at the last; among the ones not
solved), not solved, a target gone from the base, not run yet (kept since the
last run, or never answered), solved —, **the address is the filter**
(`?result=…`, absent: every case) and a link to a view survives a reload.
Under them the rows, identifiers alone: a case's path — a link to Browse —
over its id, its section, its tool, the mode it was kept in and is asked in,
who kept it and when, and the words of its result over its stamp. **The
order:** a case that regressed first, then the ones not solved, a target gone,
the ones no run answered, the solved; each by its id. A page is a hundred and
more by the cursor, which stays in the page's memory. **No run before the last
is kept** — one line says so where a history would stand and names the command
— and **the page computes nothing and starts no run**: no button, no write, no
model. **A question's text is neither on the page nor in the route's answer:**
the page's one way to a question is the Search page, by the base's slug, whose
Misses block draws it. A base with no case says so with that way; cases and no
run say so under the figures.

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

**Memory — Hygiene, the duplicates** (`/hygiene/<slug>/duplicates`). A
page of Hygiene, not a screen beside it: one way in, the link
«Duplicates» under the lint's line of the base's summary, and no figure
beside it. The pairs of near documents of a base — two documents a near
edge joins, the pass having found each near the other by the vectors of
their chunks — are read by `GET /api/admin/bundles/{slug}/hygiene/duplicates`,
a page of a hundred by the cursor. A row is one pair: the two directions
of the edge folded into one, the two paths in path order, and the weight —
the cosine between one document's mean vector and the other's nearest
chunk, 1 the nearest. The weight is a figure, never a verdict: no
threshold stands behind it and the page rules none; the heaviest pair
stands first. Two actions, and no third: each path opens its document in
Browse, and one document of a pair may be deprecated, superseded by the
other, behind the console's confirm — one request, one document, the
trash never taken: the request names the shown document — its key encoded
segment by segment — with the version the page read, and the other by its
file's address. A page asked for by «More» under a read that a write has
reloaded is shown by nobody: the pairs it would bring back include the
document just deprecated. Not built here, by choice: a merge (the curator's mode
of Browse, or `memory_merge`), an automatic deprecation, a verdict, a
bulk, a snippet or a title, a filter by weight.

**Memory — Review** (`/review`, `/review/<slug>`). What is stale, doubled or
broken. `/review` is one row a bundle the session is answered the review of —
the slug, its candidates and the six counts. `/review/<slug>`: the six reasons
of the review as figures, each a filter (`?reason=<one>`: the URL is the
filter), over the candidates, twenty a page and more by the cursor the route
answers; every path is a way to the concept in the catalogue, and under it a
line a reason — the rule, its name and its figures. `age_days` is «last written
N days ago»: a figure, never a verdict. A seventh reason stands after the six,
the numerous last — `source_changed`: a note whose source of the same base was
written after the note's last write, once a note however many of its sources
changed, with how many and the oldest change in days; its line says whether the
link history is certain or incomplete («link history incomplete»). Nothing is
inferred from a title or a body, and nothing of it is in `memory_health`. An
administrator marks a candidate **Reviewed** — confirmed or dismissed — in a
dialog that stays while its request is in flight; the mark is for the revisions
seen alone — the note's revision and a digest of its sources' (`digest` on the
candidate: the list is shown to be read, the digest alone is sent), compared
again at the write: a revision that moved since is refused (409), the dialog
closes and the candidate is read again — and the marked notes are a list of
their own (`?list=reviewed`), apart from the open candidates, until a source
is written after the note or a changed source is deleted: a source written
stands the candidate again, and a changed source deleted ends the mark — the
note stands a candidate while other changed sources remain and leaves the
review when none remains. The note written leaves the review too — no source
of it is newer than it — until one is written after it. Newer is by the stamp
of a write, the start of its transaction, and not by the order two commits
stand in: a source whose transaction began after the note's and ended before
it is stamped later, and the note stands a candidate until it is written
again. No
note is rewritten or deprecated by the review: it suggests, a person decides.
Nothing is edited here; the line edits
and the safe fixes stay on Hygiene, and the screen says so. The answer of
`GET /api/admin/bundles/{slug}/review` is identifiers and figures alone — no
title, no description and no line of a body. A screen of its own, and not a
block on Hygiene: Hygiene reads the lint once and cuts its pages on the page,
and the review's pages are the server's, by a cursor under a filter of six; on
a phone Hygiene's tables are cards already.

**Memory — Trash** (`/trash`, `/trash/<slug>`). What a base lost, and the way
back. `/trash` is one row a base the session may read; `/trash/<slug>` is the
base's trash as `GET /api/admin/bundles/{slug}/trash` answers it — the deleted
documents, the newest deletion first, a page of a hundred and more by the
cursor. A row is a name over its path, the version it was deleted at, the day
of its deletion with its age, and its days left to the purge; a day left is the
route's figure (`days_left`), never one the page counts. **Restore** is one
click and no confirmation — a restore loses nothing — through the standing
route, `POST …/restore/{path}`: the row leaves the list, a line says what came
back with a way to the document, and the focus, on a button that is gone, goes
to that line. A document the restore would not take shows its reason and no
button: a live concept stands on its path, or a task's live lease sits on it. A
session below `write` reads the list and is told in one line who restores. One
line says what the purge will do, by the days the route answers (`days`, the
setting `CAPSA_TRASH_DAYS` as the server holds it): the pass takes a document
for good — its chunks, its links and its versions — about once an hour. **No
button purges**: the purge is the worker's, behind the setting. The reads carry
`inspect=true` while the switch is on. A list, never a table: a row is a block
on every width, and the button stands beside the facts where the width allows
and under them where it does not.

**Memory — Files** (`/files`, `/files/<slug>`). A base's files and the
connections that bring them — an administrator's alone: every route the page
asks is the admin API's, and a session that is not one is told so in one line
and the page asks nothing. `/files` is one line a base; `/files/<slug>` is two
panels. The files are as `GET /api/admin/bundles/{slug}/assets` answers them —
the newest row first, a page of a hundred and more by the cursor, which stays
in the page's memory; the filter (`?state=`, `?connection=`) is the address's.
A row is the file's path as its source knows it, the state as the store names
it — a chip of no colour of good or bad, and a state the page does not know is
drawn as it came — the size in bytes, tabular, the media type, the connection
it came through, the ref, the day it was first seen and the day it changed,
and the document it made: a link to Browse by the concept's path the listing
carries, and none for a file the source lost. The page reads rows alone: never
a byte of a file, never a host path, never the cursor's value. The connections
are as `GET …/connections` answers them, in one read: the provider, the title,
the root as the provider names it, the mime types and the bound, the state as
the API names it, the backoff and the cursor's place. The actions are the
admin API's and no more — **Sync now** for an active row alone, with its counts
said in a line under it; **Pause** and **Resume**; **Forget** behind a
destructive dialog that says the assets stay and lose their connection; a new
secret for a refused one; and **Add a connection**, its provider chosen from
the list the server names. A secret is typed unseen, sent in a body and dropped
with the answer: no state keeps it, no address carries it, no line says it.
A panel fails alone and the other stands; a refusal is told inside its dialog,
which stays. The reads carry `inspect=true` while the switch is on. A list,
never a table: the actions stand beside the facts where the width allows and
under them where it does not.

**Memory — Browse, the curator's mode** (`/browse/<slug>?curator=1`). A
checklist over a bundle's catalogue, for an administrator alone: the toggle
«Curator» stands at the right of the catalogue's filters, and a reader is shown
no trace of it. In the mode the open document carries a bar — its standing
(stale, deprecated, current) and three verdicts, each one click. **Current**
confirms the document at once: `POST /api/admin/bundles/{slug}/verify/{path}`,
a `verified` event under the console's login, a stale document given a year.
**Stale** opens a dialog with a field over the catalogue's paths —
`DELETE …/concepts/{path}?superseded_by=…`, deprecated and kept readable, never
the trash. **Duplicate** names the kept one (the review's `shared_title`
candidates first) and offers **Merge into it** (`POST …/merge/{path}`) or
**Supersede by it**; the dialog names both paths and says what each does. A
verdict written, the walk goes to the catalogue's next document: the list is the
checklist, and a stale list loses the document a verdict made current. The rows
gain a checkbox (never a Task's) and a bar, «N checked» with **Current** and
**Stale** — never Duplicate, which names its kept one; a mass opens one
confirmation with the count and the first five paths, then writes each document
its own request in the catalogue's order — under that dialog, which stays,
locked, until the run stops or ends: a modal, so no way off the page drops the
run, and its body the live figures. At a stop the dialog names the first
failure's path and reason with **Continue with the rest** and **Close**; Close
is enabled only at a stop or at the end. The bar keeps the summary of the last
run — written / already / failed, the documents gone or changed since, the
first failure — and its **Continue with the rest** opens the dialog on the rest.
The texts and the fold stand in
`curator-data.js`; the style is `curator.css`, the type table's tokens alone.


**Memory — Bases** (`/base`, `/base/<slug>`). An owner's hand on a base, and an
administrator's. `/base` is one row a base the session owns — the slug under a
column that says **Bundle**, the title, the description, the count; the screen's
word is the base's, who may read it. A user who owns none is told who gives
`owner`, and an administrator with no base is led to Tokens. `/base/<slug>` is the
base read whole once: its record (the title and the description; the slug never
changes), the members with their levels and tool groups, the tokens restricted to
it, and its life. The forms do what the bounds do (`ui/src/base-data.js`, pure):
an owner gives `read` and `write` and the line says that `owner` is an
administrator's to give; no grant at `owner` has a Level or a Take off under an
owner, their own included; a token is offered for a member at `read` or at `write`
alone, restricted to the base, and its plaintext is shown once in a dialog; nobody
revokes a token here. The deletion asks for the slug to be typed again — an
owner's hand must, an administrator's may leave it empty. A member below `owner`
on a base is told in a line whose hand it is, a base not given is never asked, and
a 409 of a member who would be left with no base is the server's detail as a
sentence. The switcher's fourth name is in the rail for every member: a member
below `owner` reads the page in the order of every screen — the heading, the
sentence of whose hand it is, the switcher — and under it the way onward, the
base's catalogue; a base not given is the sentence and the way back.

**Tasks** (`/board`, `/board/<slug>`). The Board answers what is moving, what is next
and what needs a person. The server names the lane of every card and the page draws it:
Ready, In progress (the widest) and Needs a look, with a narrow Closed rail, from 1100px.
Waiting is a folded group at the foot of Ready; its cards name what each waits for as a
chip, a way to that task. A card under Needs a look that is blocked says «Blocked by»
beside the same chips, on one row. A card is read in one second: the title on two lines at most, the
path on one line cut in the middle, one line of state and the newest note of the journal on
one muted line, with the count of notes. The line of state is the holder with a roundel and
the session short, the time as a person reads it («held 12 min · 23 min left», «4 min left,
running out», «4 min left, running out — announced», «lease ran out 4 min ago») and the health
of the lease in a word and a colour. «Announced» is the server's word — the janitor told of the
lease, a third of its length or less left (`lease.warned`) — and the page's own clock decides
nothing of it; a card under Needs a look says its reason. The absolute moments of its times stand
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

**The Board's table** (`/board?view=table`, `/board/<slug>?view=table`). A list to scan and to
sort when the lanes are long: the same cards as rows, drawn from the Board's one read and kept
current by its one poll — a second view, never a second read. A segmented control in the head,
«Board · Table», chooses it, and the choice stands in the address as the screen's query with the
sort and its order (`&sort=updated&order=desc`), the lane (`&lane=ready`) and the find. A row is
a card: the title into the reader — by the title, by Enter or by a click on the row —, the lane
with the reason of a card that needs a person, how many dependencies it waits for (their names in
the row's description), the lease in the card's own words and the card's own stamp, the newest
moment the answer carries; on `/board` the bundle as its chip. Its last cell is the card's «⋯»:
the same menu of the same actions and the same dialogs, so a transition is made through the
actions — a drag and a rank are the kanban's. Every head sorts, least first, reversed by a second
click, the board's own order back by a third; the lane chips filter with their counts; the find
matches a title or a path, as the Map's does; a line under the table says how many rows are shown
of how many the lanes count. Waiting is unfolded and Closed is the newest the rail holds, with
the rail's way to the catalogue; where a lane says more, «Show more» reads the boards again with
the page grown — until a read comes back with fewer cards than it asked for while the lane still
says more: that page is the largest the server gives, and a line stands in the button's place,
the first n of m and the catalogue's way. Each answer is compared with the page of its own
read, never with the page as it stands. From 1100px five columns and the actions; under 760px
a stacked list — a row a block, each value under its label, the heads a row of their own — and
nothing scrolls sideways.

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

**Activity — Journal** (`/journal`). The calls of the tools and of the routes as
the journal answers them, newest first, filtered by kind, token and bundle, and
«Live» polling from the head while the tab is shown. A row is identifiers alone:
the time, the kind, the call's name, the token, the base, the status and the
wall time. A row whose call read one concept — `memory_get`, or the GET of one
concept's file — shows the key of the concept its read found under the call's
name, a link to the concept: the path's segments a box each (text nodes, each
segment encoded on its own), breaking between the segments alone and never
inside one — `pathSegments`, the helper the growth rows of Pulse import too. A key ending in `.md` — a concept whose file is `one.md.md` —
opens that concept: the link names its file's address, the route that stays
is the key, and the browser's reads name it the same way (`addressOf`); a row
whose call found none shows nothing there. No row carries a
query, an argument or a request's raw path.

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
and «Latency by tool» (`/stats`); under them «Bytes by tool» (`/status`): the encoded bytes
each tool answered over to-day and over the seven days it ends, a table of counts —
never a text of an answer — and «No tool answered in the last seven days» where
there is no line. Polled every 5 s while the tab is visible. One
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

**System — Plugins** (`/plugins`). An administrator's alone. One list — the
installation's plugins, in the registry's order — and a row a plugin: the
title, the summary, what it gives (its section of the console as a link while
the plugin is on, and its tool group), where its state comes from, and the
switch at the right. The state's line is «On by default» or «Off by default»
where nobody set it, and «Changed <the age> by <the actor>» where the console
did — the actor as the audit log writes it, a door alone for a session. **The
switch** is a button of the browser's own with the `switch` role: its name is
the plugin's title, `aria-checked` is its state, and it reads «On» or «Off»
beside a dot — the word says the state, never the colour alone. Space turns
it and Enter does; no arrow is captured. A turn is one request: while it
travels the switch is disabled and says it is busy, the row then takes the
answer, and the session is read again, so the rail shows or hides the
plugin's section at once. A refusal is said on its row, under the switch —
the API's `detail` with its status and «Try again» — and the list is read
again with it. **The fixed line:** a plugin that `CAPSA_PLUGINS` names has
its switch disabled and one line in the warning ink, «Set by CAPSA_PLUGINS in
the environment». Under the list one paragraph says that turning a plugin off
keeps what it stored. The words are pure functions over the two routes'
answers (`ui/src/plugins-data.js`), tried by `npm test`. The row is the same
at every width — its text wraps and its switch stands — and nothing moves:
the switch has two states and no animation between them.

```
System
PLUGINS
Tasks                                                   ● On
Tasks with a lease, claimed and closed by agents, and the
Board that lists them.
Gives /board and the tools of the tasks group.
On by default

Turning a plugin off keeps what it stored: nothing is deleted, …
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
| Today | «Nothing has changed since the bundle was made»; «No task is open», naming the Board; on the card of what was not found: «No search of the agents in the last 7 days yet», and «Every search of the last 7 days found something — N of them»; under the open work: «Nothing was first written in the last 7 days.», «No lease has run out.», «No concept is stale in the bases you reach.» | five changes before expansion, up to eight tasks; the card of what was not found: five rows and «Every one»; the cards under the open work: five documents, three leases, every bundle with a stale concept |
| Search | before the first search the lede says what to do; no hit: «Nothing in the words' index matches — try the words an agent would use, or another bundle»; the block of what was not found: Today's card's two lines, in the window chosen, and a wider window for a narrow one's | a hit's text is the chunk as the agent gets it; the block: twenty rows and «More» |
| Memory | «This bundle has no concept yet. New concept is the way in.», and the base at a glance says «Nothing to count yet: the base has no concept.»; a filter without a match: «Nothing matches these filters. Clear them to see the whole bundle.»; on `/base`: «No member yet. Add one: a user at read or at write.», and «No token is restricted to this base alone.»; on `/reads`: «No document in this base yet», and «No call has read a document of this base in the journal's retention»; on `/eval`: «No regression case of this base yet», and under the figures «No run over the reviewed set yet»; on the page of duplicates: «No near edge yet — the pass makes them after the vectors», and the same line naming `CAPSA_EMBEDDINGS_BASE_URL` where no provider is configured; a filter without a row: «No case of this base stands so at the last run» | the list scrolls inside its pane; the folder lines of the base at a glance stop at twelve with «More folders (12 of N)»; a read of the glance that fails is one line, the pane standing; the reader's measure is 72ch; the versions newest first; on `/base/<slug>` the record, the members, the tokens and the life of the base stand in that order |
| Tasks | on `/board`: «No bundle holds a task yet», naming the way to a bundle's board; on `/board/<slug>`: «No task in this bundle yet — New task makes the first»; the table, a lane chip or a find without a match: «No row matches», with «Clear» | a lane shows its first fifty cards (ten of a bundle on `/board`) and says «First N of M»; the rail lists the newest six and names the catalogue; a title stops at two lines, a path and a note at one |
| Activity | no change in the window: the window named, «Widen»; «No search in the log yet» | the feed pages by its cursor; the query log the newest fifty |
| System | «No search in the log yet» where «Latency by tool» has no row; «Use of the models» says that no provider is configured and no model was asked; on `/plugins`: «This build has no plugin: one comes with a release» | nine figures in rows of three under 1024; a figure of «Use of the models» never breaks, its name breaks at the dash and its model and its host between them; a plugin's row wraps under its text and its switch stands — no narrow rule of its own |

### Density and type

| the place | the type |
|---|---|
| a view's heading | the sans, 27 to 36px with the width; the lede under it at 14px in the muted ink, one sentence saying the task |
| a card's heading | the sans at 15px, semibold |
| a row | the sans at 14px for a name and a note's text; the mono at 12–13px for an age, an actor, a path, a figure; numbers right in tabular figures; a row 32 to 39px |
| a figure | the mono at 24px, its label in the sans at 12px in capitals; its reason and remedy in the sans at 13px |
| a control | the sans at 13px in a 4px radius; one primary a view; the loud red on a destructive confirm alone |
| prose | the sans at 14px/1.65, a 72ch measure |

Use Source Sans 3 for interface text, with system fallbacks. Keep identifiers
and paths in monospace. In long lists, keep primary text above its metadata.
Reserve larger figures for the totals on Today. The catalogue filter matches a
bundle by title, slug or description and clears without a request.

### The narrow screen

The audit of every screen at 390 px is [NARROW.md](NARROW.md); a fix of a finding
grows this section with its figure and its day.

Under 760px: the rail is the one control of «The navigation»; the Board shows one
lane at a time behind a segmented control that carries the counts, Waiting folded
under Ready; a card is the row's full width and its line of state wraps, never
clipped. The Board's table is a stacked list there: a row a block, each value under
its label, and its heads a row of their own above the list. A table's first column stays while the rest scrolls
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
capsa     ≡ Menu               Sign out
Tasks                             Find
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

## The audit of 2027-01

The walk of 2026-12-31, in two halves, on a server of the walk's own — the
branch's binary, the pinned image in a container, `testdata/smoke` as `smoke`,
one administrator, no embeddings provider; Chrome over Playwright. The first
half: the nine screens of the rail, each at 1440 and at 800 in the light theme,
a shot at once after the route changed and one 1.5 s later. The second: the
twenty-five routes the rail and the pages link to — the views behind the
switchers (Tree, Bases, Trash, Files, Reads, Eval, Pulse, Replay, Journal,
Tokens, Users, Plugins, a base's Catalogue, Graph and Review) — each at 1440
in the light theme and at 800 in the dark; the failure state (the server
stopped behind the page, then the route changed); the keyboard's way (Tab
across Today, the palette by Ctrl K and closed by Escape). **Held in the second
half:** no page error on any route; one `h1` a route; no sideways scroll at 800
in the dark; the dark scheme answers dark on every route; a server that stopped
answers «capsa did not answer. The server may be down, or the tunnel closed.»
with «Try again» — an error with a way on; Tab's ring is drawn on a button and
on a link, and the palette gives the focus back. **Not walked:** the reader of
a concept and the editor, the dialogs' own states (their fifteen are one
component), a base with many concepts and tasks (the walk's base has three), a
screen at 390. A row is closed by the commit that fixes it and by its issue
when it is left for the owner's choice.

**Held, and kept:** one `<dialog>` behind the fifteen named dialogs
(`ui.jsx`); one focus ring (`:focus-visible`); every table in its `table-wrap`
with a `thead`; one `h1` a screen; no button and no link without a name; no
text under 11px; no sideways scroll at 800; the tokens — 309 `var(--)` in
`styles.css`, twelve raw colours, all in the sky of the Replay.

| # | rank | the screen | what was seen | where |
|---|---|---|---|---|
| 1 | slowed — **fixed** | State, the rail | the version three times on one screen: the lede, the first figure at 24px over three lines, the rail's footer — and the footer breaks inside the number (`4b28fd2ff541` on its own line at 1440 and at 800); a pseudo-version says nothing a person reads where «the latest» does. The footer now says a pseudo-version short — `0.13.1-4b28fd2f`, the whole of it in its title — on one line. On State the version is said once: by the figure when the release was read — short, as the foot says it, the whole in its title, on one line — and by the lede alone when no figure stands (the route refused to a session, or nothing answered) | `state.jsx`, `release.jsx`, `release.js` (`shortVersion`), `styles.css` (`.who-version`) |
| 2 | slowed — **fixed** | Activity, the feed | while the feed loads, its filter line said «The newest **0 of 0** changes read» over «Reading the change feed…» — a count that read as empty; the count stands from the read | `logs.jsx` |
| 3 | slowed — **fixed** | Search | the lede promised «Compare word and vector results side by side» while Vector was refused («no embeddings provider»); the choice was a checked box styled as a button beside a disabled one — two controls for one choice. The lede now says what this server does (by words alone when it has no provider) and a server without a provider draws no choice of methods; the primary «Search» stands washed out before a query — as it should, nothing to send | `search.jsx` |
| 4 | slowed — **fixed** | API | 135 routes on one page — 137 KB of text and 139 buttons, sixteen groups down one scroll, no contents and no anchor; a field a line. The groups are a contents now — a group a link with its count, folding under itself — and each title is the anchor | `api.jsx`, `api.css` (`.api-contents`) |
| 5 | slowed — the copy **fixed**; the label is #1558 | Activity, the figures | at 800 the timeline's last label (`12-31`) read as cut by the panel's edge: the same `Timeline` is whole on Pulse, and its markup under both wrappers over the built stylesheet ends the label 9px before the edge at 800 — the live page is measured by the next walk. The copy is fixed: a window without a search says so once, under «Searches empty», and the latencies' «—» point there and to each other | `logs.jsx`, the timeline (`pulse.css`) |
| 6 | polish — **fixed** | every screen | the loading copy was in two voices: «Reading the boards / searches / near edges / hygiene / graph…» and «Loading the figures / change feed / query log / audit rows…» — eighty-six `Loading` against eighteen «Reading»; this page says «Reading …», and every screen says it now | the screens |
| 7 | polish — **fixed** | Today | the dark band is the one dark surface of the light theme, and its «0 of 3» with a bar at 0 % was said again by the card under it («0 / 3 indexed»). The bar keeps the picture and drops its per cent; with one base the card does not say the share again — it is the band's own figure | `home.jsx` |
| 8 | polish — **fixed** | State | the figures are sentences in the mono — «words only», «as written» — beside counts («1», «3»): one row, two kinds of figure. A value that is a sentence is drawn as words (`Figure`'s `words`: the sans at the row's size) | `ui.jsx` (`Figure`), `state.jsx`, `styles.css` (`.figure-words`) |
| 9 | slowed — **fixed** | Bases, the table | at 800 the Title and the Description folded to three lines while Concepts — one digit — held a third of the width | `base.jsx`, `styles.css` (`.count-col`) |
| 10 | polish — **fixed** | Tokens | «Refresh» stands alone on a line between the switcher and the form, far from the list it reads again; the scopes are a row of three radios and a row of three boxes — two controls for one choice, as Search's was. Refresh stands at the list's heading now, and the scopes are the three boxes alone | `tokens.jsx` |
| 11 | polish | the screens behind a switcher | eight of the sixteen (Tree, Trash, Files, Reads, Eval, Replay, a base's Graph and Review, Pulse) open on a base's choice or a still and say little else at 1440 — the page's lower two thirds are empty until a base is chosen; Today's cards fill the same room — #1562 | the screens |

## How it is built

The sources are under `ui/`: `main.jsx` (the entry), `api.js` (every request to the
admin API), `router.jsx` (the History API; a route is the path under `/admin`),
`icons.jsx`, `ui.jsx` (the shared pieces: the view, the dialog, the alert, the
loading and the failure states, the two panes), `switcher.jsx` (a section's screens
and the switcher), `palette.jsx` with `locator.js`, `app.jsx` (the session and the
shell), and a file a screen — `login.jsx`, `shell.jsx`, `home.jsx` (Today) with
`home-widgets.jsx` and `home-widgets.js` (the cards under the open work),
`search.jsx`, `browse.jsx` with `reader.jsx` (the catalogue, the reader and the
editor) and `diff.js` (the line diff of two texts, drawn by the compare of the
versions), `map.jsx`, `hygiene.jsx`, `review.jsx`, `board.jsx`, `logs.jsx`, `misses.jsx` (what the agents
asked and did not find: a card on Today, the whole list on Search) with
`misses-data.js` (its pages joined in one list, a row's ask, and the pure
parts of a keep), `eval-cases.jsx` (the reviewed set: the keep's dialog and a
base's cases under the list),
`pulse.jsx`, `state.jsx`, `tokens.jsx`; the Board's table is `board-table.jsx`, its rules —
the rows, the sorts, the address's query — in `board-table.js`, pure, as `board-data.js` is the
Board's. The tokens are the `:root` of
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

The colour scale, type and spacing live in `ui/src/styles.css`. Shared controls
and responsive navigation live in `ui/src/workspace.css`. The system colour
scheme selects light or dark surfaces. The copper accent deepens for text on
light surfaces and brightens on dark ones. Use text alongside colour for every
status and keep the focus ring separate from selection.

Vite bundles the Source Sans 3 file from `site/fonts/`. No font request leaves
the console origin. The site and console carry copies of the brand mark because
they deploy separately.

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
  No dependency without a reason; the app ships as an entry, a lazy chunk and a
  worker, each under a hash.

**The gallery** (`/map`) is the section's first screen: every base is a galaxy
of its own, and the screen is a gallery of stills — a base a card, in the order
the list of bases answers, with a still of its graph, its title (its slug when
the title is empty), its slug in the mono face, on one line, and a line of
counts: stars, lines and islands, and «the N most linked of M» when the read
was cut. The whole card is the way into the base, named by its title; the list
of the bases stands under the gallery as text, the second way in. The still is
Canvas 2D — no WebGL context a card, printable, both schemes — and it is the
graph as the 3D view frames it at rest: laid out by the house's own layout in
the module worker, one worker for the whole gallery and one graph at a time,
asked for the positions at rest alone; the linked stars' ball in three quarters
of the canvas, seen from a third of the way up; a star sized by the engine's
rule and finer — a still is a miniature: at the engine's own size its stars
touch and its lines are lost — and coloured as the engine colours it, a line in
the poster's ink, each star one soft halo. The camera's matrix is made by the
page's own arithmetic, so `three` stays in the graph's chunk. A card's
graph is read when the card comes into view —
`GET /api/admin/bundles/{slug}/graph?limit=240`, two reads
at a time across the gallery, the cards' order kept, a read once kept while
the page stands and nothing polled. Under the pointer the still turns — the
azimuth either way by its x, the elevation by its y, the centre of the card
the rest view — at most one paint a frame and thirty a second, and it stays
where it was when the pointer leaves; under reduced motion it does not turn.
A read that fails leaves the card its name, says «Not read» and under it what
capsa answered — the API's status and its detail — with a retry, and the card
is not a link until then: no button stands inside one. A layout that fails
says «Not drawn» alone: a worker's message is not shown. A base the session is
not given is not asked for — by a card that comes into view or by a retry —
and its card is never a failed one, whatever its last read did: no retry is
offered for it, it says «Not given to you» alone and is the way into it, as
every card not given; given while its card is in view, it is asked for
at once. A read that waits is taken out of the line when its card's
observation ends — the grant moved, the card made anew, the gallery gone —
as when the card leaves the view; a read that began is kept.

**The graph in 3D** (`/map/<slug>`) is what the route opens. The bundle's
concepts are stars in three dimensions: a force layout of the house's own lays
them out in a module worker, and the scene is drawn on the GPU — the house's on
`three`, and no other package. The view is a lazy chunk, loaded the first time
it mounts; the entry does not grow by it. The layout is the flat Map's rules in
three dimensions — a star pushed from the stars near it through a uniform grid,
at a tenth alone when the two are within two hops of each other, so a cluster
holds together; a line a spring to its length, weak in a hub's many lines; a
mild pull to the centre — stepped by hand, with no random source at all: the
same bundle draws the same graph on every load, to the bit. The graph is seen
assembling itself for about a second and a half: the worker's posts are paced
by the clock — a post is shown when its tick is due, about one a frame at sixty
a second and none before the clock says so, and every one that fell due in a
frame that takes long — so the graph comes to rest in about the same time
whatever draws it and at every frame rate, and a slow renderer names its hubs
too. Under reduced motion the positions stand at rest at once.
**The layout is held to four figures of shape**, pure functions of its
positions and its lines, read at rest on three graphs made under a fixed seed
— communities, hubs and chains — and pinned by a test: the mean length of a
line under 0.35 of the mean distance between two unlinked stars on the
communities; purity — the share of a star's six nearest linked stars that
stand within two hops of it — over a half there and over a third on the hubs;
the islands over 1.2 times as far from the centre as the linked stars; and the
three spreads, along x, y and z, within one to two of one another. A force is
set by these figures and by nothing else, and a threshold is never moved to
meet a layout.
An island, a star with no link, takes a thin shell around the linked graph,
never a clump at its centre. The near edges are lines over the links' graph, as
on the flat Map, and choosing the kind of line lays nothing out again; a bundle
read again is laid out again.
**The sky is the base's own, and the constellations are its links'.** A base
draws its sky from its name alone — a hash, and no random source — so the same
base gives the same sky. The backdrop starts with two
soft hazes in OKLCH over the poster's colour, one at the sky's hue and a second
at another hue, smaller and dimmer, never a sharp shape. In 3D it is the
scene's own background, made once at a graph's load and in no frame; the flat
Map paints it first at every paint, over no ground of its own, so it stays
light or dark with the theme, and a nebula there is at the page's own
lightness — a token of the canvas, read at a paint as the stars' are: on a
light page a faint tint just off the page's colour, on a dark page as the 3D
stage's. The constellations are the communities of the
lines on the canvas, found by modularity — the first phase of Louvain, a star
taking a neighbour's community when the move raises it, a tie staying — from
the lines alone: the layout does not enter, and choosing Near finds them again
over the near edges without a layout. The phase is run over the graph of the
communities it finds, as Louvain runs it: over the stars alone a chain stands
in pairs. A community of three stars and more is a haze — one faint, additive
quad at the centre of its stars, a third beyond the farthest, tinted at the
sky's hue turned by the golden angle a rank — drawn under the lines and the
stars, under the bloom's threshold: whole, under a search at the share of its
stars that match, out under an opened star's hops and, under a constellation
chosen, its own alone. A haze keeps at most the light it has at the rest view,
wherever the camera stands and under every state of the hops: whole where the
rest view's hazes stand and as the square of its depth nearer; flown nearer
than its rest place, its quad covers more of the stage and its light is spread
over it as the square of the depths — a faint nebula of the ground, never the
ground itself. A hover is read again when the engine moves the camera under a
pointer that did not move. At rest, after the hubs, the six biggest are named by their hub —
its title and its count of stars, «Deploy · 12» — beside the outermost of
their stars, the one farthest from the centre of the linked stars, on the side
away from it, as an atlas writes its figures at the rim: the core is the
hubs', and a name at a centre is a name over a hub's label. A constellation is
named only while its radius on the canvas is forty pixels or more, and its
name keeps clear of every label, of the card and of the edge, or is dropped.
The legend carries a haze's swatch; its constellations are a list under the
legend — every constellation of the base, ten at the most, the biggest first —
one row, «Constellations · 10», until its summary opens it into a row of
buttons that wraps, never a scroll of its own on a page that scrolls. Beside
it stand the hubs: the eight most linked stars of the base, a title and its
count of links, «Northern Vessel note 093 · 12», each opening its star and
flying to it, as a match of the finder does; a base with fewer shows what it
has, and one with no linked star shows no list and says nothing. The figures are pinned on the three
graphs: purity over 0.9 on the communities, with twenty to twenty-eight
communities of twenty stars and more, and over 0.95 on the chains, with one
community to a chain.
**A galaxy is explored, not only seen.** A star opened is flown to: the
camera glides from where it stands to the ball of the star and its one-hop
neighbours — their centre, the farthest of them — framed as the rest fit
frames the linked stars, in three quarters of the canvas's smaller dimension;
the direction it looks from is kept, the target and the distance are eased in
and out over 700 ms, the distance on its own scale as a zoom is, and the
written layer is hidden while it moves, as after a drag. A star with no line
is framed alone, as a ball of a tenth of the graph's spread. Under reduced
motion the camera jumps; a drag or a control ends a glide where it stands. The
one way that does not move the camera is a click on a star: the reader opens
where the person stands. Every other way flies — a match of the finder, a row
of the list, the picker in full screen, an end in the reader («Links to»,
«Linked from», «Nearest by meaning»), a place read from the address, Back and
Forward. Nothing is made in a glide's frame.
**An opened star lights its neighbourhood.** At one hop the star and its
neighbours over the lines on the canvas are lit and the rest is dimmed to a
tenth, as a hover dims them, with every line among them in the accent; at two
the neighbours' neighbours are lit too, at a half, with the lines out to them.
Every way a star is opened by hand — a click on the canvas among them — puts
the hops at one; a place read from the address stands as the address says. A
hover keeps its own rule over the hops, and `All` in the bar returns to none
and changes nothing else — the camera moves only when a constellation was
chosen. The query that found a star stands after its pick: the search dims
what the hops leave, never the neighbourhood itself, in the 3D view and on the
flat Map alike. A star's light sets its size in the 3D view — a star outside
the lit set is a point, a third of its radius and no halo, so near the camera
it does not cover the lit neighbourhood; the second ring is two thirds of its
radius with half its halo; the lit keep both; the hover's dim and the search's
take the same rule. A star drawn dim is named by no label — the opened star
alone is named whatever dims it, after Back as after Forward. The flat Map
takes the same masks — the search, the hops, a constellation — and its view
does not move: the flight is the 3D view's.
**Two stars chosen give the shortest path between them.** `Path to` beside
the finder lists the stars drawn as the finder does, and its choice stands in
the address as `to`, beside `star`: the path survives a reload and is shared
as every place is. The path is the shortest along the links the page holds —
breadth-first, each line walked both ways, a tie in the order of the lines —
looked for within eight hops (`PATH_HOPS`). A path found is named «N hops,
within 8»; one not found «No path within 8 hops», never «no path», for the map
may be cut and the bound ends the walk — with the map cut, the caption says
so. Its stars and its lines are lit whole, as a constellation chosen lights
its stars, and the rest is at a tenth: in 3D by the focus a constellation
takes, flying to its stars unless motion is reduced; on the flat Map with its
lines and its second end's ring in the accent, its key in the legend the
accent's dot. A caption under the canvas counts the hops and names each of
its stars as a link that opens it — a long title wraps where it must, and a
star without a title is its path, each segment a box that cannot break
inside — a hyphen in a segment is no break — so the path breaks after its
slashes alone: the caption is never wider than the page. Near edges are not links: under Near no path is
walked, and the control says so.
The bound is eight, and it stands by a measurement (2026-12-17): on a
base of 2 300 concepts whose map draws the 2 000 most linked, joined by
5 114 lines, a thousand pairs taken by a seed have their shortest path at
six hops at the longest — 1, 31, 238, 499, 222 and 9 pairs at one to six
hops — and no two stars drawn stand more than seven apart. On the public
corpus (capsa-eval `v0.1.0`, SciFact: 5 183 documents, no link among
them) no two stars are joined at any bound, and it moves nothing. The
bound moves only by a measurement written here.
**The finder lists, the trail walks, the address remembers.** `Find` keeps
dimming the stars that do not match and lists up to eight under the box, the
title and the path, the most linked first, ties in path order: ↑ and ↓ move
the choice, Enter opens it, Esc closes the list and clears the query; the box
keeps the focus, and a line says «No star matches» when nothing does. Typing
alone moves nothing. `Back` and `Forward` walk the stars opened in turn as a
browser's history does: a cursor, an opening forward of it drops what stood
after it, the same star twice in a row is one entry, and a button is disabled
when there is nowhere to go. The place is in the address —
`/map/<slug>?star=<path>&near=1&hop=1` — written in place as the Board's table
writes its queries, read on load and on popstate: on load the reader opens at
once and the flight waits for the graph's rest, and a star the base no longer
draws is dropped. A constellation of the legend's list is a button: it frames
the constellation and lights its stars, the rest dimmed, until `All` or Esc.
`/` focuses
the finder when no field has the focus; Esc clears a constellation, then the
hops, then the query, then the kinds. No request is made by any of it: the finder, the trail
and the constellations read what the page holds.
**A kind in the legend is a filter.** Each kind's swatch is a button, and a
pressed one — `All kinds` when no kind is — sits on the accent wash in the
accent's colour, as a pressed segment of the controls beside the legend, its
dot keeping its own: pressed,
the stars of the other kinds are dimmed to a tenth, as a search leaves them,
and the lines among the stars kept stay as they were; several kinds stand
pressed at once, and `All kinds`, Esc — when nothing else holds it — or the
last kind pressed again let them go. The search's mask and the kinds' are one
mask by the time the scene and the flat Map take it: a hover, an opened star's
hops and a constellation chosen keep their rule over it as over a search — the
lit set is what all of them keep, and the choice's own is never dimmed. The
set is in the address, `kind=Note,Decision`, read on load and on popstate, a
kind the base lacks dropped; the flat Map takes the same mask and its view
does not move; the list under the canvas follows the filter, its caption says
which kinds stand pressed, and so does the canvas's accessible name. The
finder lists what the query finds whatever the kinds pressed, and a star
opened from it is lit as an opened star is.
**A galaxy arrives.** When the layout stands, the galaxy does not stand whole
at once: its stars start at the centre of the linked stars — each a little off
it, on a spiral of its index over the count, never a random number — and
travel to their places over 1.2 seconds with an ease-out, the nearest arriving
first and the farthest landing last; the lines fade in over the last half, and
the names come after the landing. Any input — a pointer down, a key, a
control — lands the galaxy at once, the stars at their places, and an input
before the layout's rest stands it whole. The turn at rest begins when the
arrival is over. Behind the galaxy a distant field gives it a depth: four
hundred faint points — a fifth of the least star's size at the rest view and a
tenth of its ink — on a sphere three times the sky's radius, their places a
Fibonacci sphere turned by the base's hue, one object made once at a load; on
a stage under 300 pixels wide, or a device pixel ratio under 1.5, a hundred
and fifty. The field turns with the camera at a tenth of the orbit, so a drag
reads as depth; the sky is behind it. While frames are drawn the named stars
breathe — their halos swell by a tenth over four seconds, each in the phase
of its index — and the sky's dome turns by a degree a minute; at perfect rest
no frame is asked for and nothing of this moves. Under reduced motion none of
it happens: the galaxy stands whole at its first frame, nothing breathes and
the dome never turns.
**A galaxy shows itself around.** At rest, with nothing opened — no star, no
constellation, no search — and the pointer off the canvas, the galaxy turns
about the centre of its linked stars, one turn in four minutes, until the
first input: a pointer down, a wheel, a key on the canvas, a control or a
button of the page ends it, and it stays still. `Turn`, among the graph's
controls, starts it again where the page holds nothing — no search, no star
opened, no constellation chosen; there it stands pressed, and pressed again the
galaxy stands still. Under a search or with something opened the button is
disabled, for the galaxy would not turn — and before the galaxy is at rest,
while it assembles; under a tour it stays pressable, for a press ends the tour.
Any input ends the turn with the button unpressed. While it turns at most
thirty frames are rendered a second,
and the written layer is placed at most ten times a second — a placement makes
what it writes, as a hover's does, so the turn's frames make nothing but the
layer's places — and once more where an input stops it, so the names stay
beside their stars. The finder hands every star when no query stands; the
scene is given no search then, or it would read one and never turn. `Show me
around`, in the bar, visits the
constellations of three stars and more — the biggest first, ten at the most; a
galaxy with fewer than three is shown by the neighbourhoods of its six most
linked stars — each as a flight frames it, a glide of 700 ms and 2.6 s at rest
with a caption over the canvas, a line under `role="status"`: «the hub's title
— 12 stars · 40 lines within», «the title — 6 links» for a star. A
constellation is lit as one chosen is and a star as an opened star's
neighbourhood at one hop — the page's own constellation keeps its choice, lit
again when the tour ends; nothing is opened — no reader, no address. At the
end the whole galaxy is shown again as Fit shows it. Any input — a pointer on
the canvas, a wheel, a key, a control, the button pressed anew, a search
begun, reduced motion switched on — ends the tour where the input took it; Esc
ends it as its end does, with the canvas focused as without it. The caption's
title is cut on a row of its own and its counts stand under it. The tour asks
nothing of the API, and under reduced motion neither the turn nor the tour is
there and neither button is shown.
**Three objects, and nothing made in a frame.** The stars are one instanced mesh
of camera-facing quads under a shader of the house: a bright core in the type's
hue and the status's lightness — the canvas's tokens, read once —, a halo by a
falloff in the fragment and never a canvas gradient, a hollow core for a
deprecated concept, the thin ring of a human-reviewed or verified one. The lines
are one `LineSegments`: hairlines in the page's ink at a low alpha, the near
edges in the ice colour, the neighbourhood of the hovered or the selected star
in the accent. A long line is dimmer than a short one — its alpha falls with
its length against the graph's spread: whole up to a tenth of it, a fifth from
the spread on — so a cluster's lines read and the crossings recede, and the
lit neighbourhood is not faded. Bloom is soft — a strength under one, a
threshold above the
lines' — so the cores glow and the lines stay crisp. A star far from the camera
is smaller and dimmer: the graph reads as a volume. The stage is dark in both
themes, with the page's tokens around it.
**The flat Map's rules, in 3D.** A hover lights a star and its neighbours — by
the kind of line shown — and dims the rest to about a tenth; the selected star
keeps its accent ring and a slow pulse only while motion is allowed; a search
dims every non-match, and a dimmed star is not under the pointer. Picking is by
the projected centres: the nearest star within its radius and a floor of twelve
pixels, nine on a touch. A drag orbits, a right-drag or a Shift-drag pans, the
wheel and a pinch zoom about the fitted distance; the arrows orbit, Shift with
an arrow pans, + and − zoom, Home fits. At rest the camera frames the linked
stars — the islands stand on a shell beyond — in three quarters of the canvas's
smaller dimension, from a third of the way up from the plane: a view with
depth, and Fit brings it back. Fit and Full screen stand, with the picker full
screen opens. A star and its label open the same reader. The flat Map paints
on a canvas of its own: the one the 3D view drew on gives it no context.
**What is written over the canvas is text.** The hovered star's card — its
title, its path in the mono face and its facts —, the selected star and its
neighbours by title, and at rest the eight most linked: the most linked star
whatever the crowd around it, each other only while no labelled star stands
within a label's height of it, each only while its star is
larger than six pixels on the canvas, and never one label over another: a
greedy placement, a hub's
label dropped for a lit star's. The layer is `aria-hidden`
and catches no pointer; the line under the canvas, a live region, says the
hovered or the selected star. While the camera moves or the graph assembles the
layer is hidden: nothing is placed until rest, and a drag that begins before
the rest keeps it hidden until it ends.
**Frames on demand.** A frame is rendered when a control changes, on a hover,
on a layout post, for the arrival of a galaxy and for the pulse of a selected
star — and while the galaxy
turns at rest (thirty a second at the most, its written layer placed at ten) or
a tour flies from stop to
stop — and never otherwise at rest, never while the tab is hidden or the
canvas is out of view. Everything is
disposed on unmount: the worker, the geometries, the materials, the composer,
the renderer, the controls and every listener. A browser without WebGL 2, a
lost graphics context, a chunk or a worker that fails all send the page back to
the flat Map, with one line saying why. No figure of speed is written for the
scene that was not measured, and none was measured on a machine with a GPU.
All interactive stars correspond to concepts in the response. No demo records
enter the application.

**The flat Map** (`/map/<slug>`, the second view) is cheap and printable, and
the Replay's still — the field it draws where the engine cannot stand — shares
its code. A bundle as a field of stars: what is in
it, how it is connected, where the islands are. One read,
`GET /api/admin/bundles/{slug}/graph`:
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

**The Replay's stage** (`/replay/<slug>`) is the engine the Graph draws on: the
bloom, the depth and the base's own sky behind the link graph's stars, at the rest
view, with a hollow for a concept the window wrote and has lost since. The route
loads the engine's chunk as the Graph does, and the stage is the engine's from the
moment its layout is at rest; until then — and wherever WebGL 2 is refused, the
context is lost or the chunk fails — the still's field is drawn, the events as on
it, and one line says why, in the Graph's words. The «Scene» select chooses the
stage: 3D, the engine, or 2D — the still's field with the same events over it,
for a machine without WebGL, where the engine's chunk is not loaded and no
context is asked, and Follow, Fit, the hubs' labels and the free camera are
not. An event is the engine's own: a
comet leaves its actor's mark on the ring over the stage, arcs a tenth of the way
toward the camera and lands on its star as a tail of a dozen segments fading in
the actor's colour; the star swells to 1.6 radii, turns white-warm, and a ring
leaves it to five radii over the change's time — a birth grows from nothing, a
delete shrinks to its hollow. A star the frame has written keeps a warm halo,
cooling over the eight events after, by the frame and never by the clock. A search
lands at the linked stars' centre: a pulse crosses the plane to the core's width, a
ray reaches each star its row kept, lighting in their order, and where no star of
the row is in the frame the centre carries the count — a hollow ring for an empty
answer. The camera is the Graph's — a drag orbits, Shift-drag or the right button
pans, the wheel zooms, «Fit» shows the whole galaxy again — and the pointer does
not turn it: a star under it stands still, is named by the engine's picking, and a
click opens the reader beside the stage. The hover is quiet here: no card, nothing
dimmed; the page writes its line under the stage. The hubs' labels are the Graph's:
they stand at rest and hide while the events play — a comet and a star's change are
the picture then. The turn at rest is the engine's
— one turn in four minutes until the first input, «Turn» again — and a comet's end
is its star's place at every frame, so the turn never misses. Under reduced motion
nothing flies or fades: an event lands at once and the star it reached keeps a
light. Nothing is made in a frame's path: the effects' objects — the tails, the
heads, the rings, the rays and the pulse — are made once for a graph and written
into, and a frame makes no request and lays nothing out. The actors' ring is a
canvas of its own over the stage, painted on a change alone — its box, its
actors, the mark under the pointer, the scheme. The figures, the
scrubber and the canvas's name are the frame's, drawn by the step that moves
it: their render is flushed where the step stands, so a busy thread never holds
them a frame behind the stage. That render reaches no list again: a row of the
events is rendered again for another event alone, and the walks and the help
paragraph for another model or setting. A shader of the engine takes every
number as GLSL reads a float — the glow of a star a read asked for, three radii
about it, is written `3.0`. The frame after the first at rest — the layout's
own rest: while the graph still assembles, before the worker's first post and
between two of its batches, no frame asks — is one where no play runs: the
Replay's clock says so in the record it hands the engine; the galaxy turning of
itself is a rest, and a pointer over the canvas holds the turn, not the warm.
It shows the effects once with nothing to draw, and then the frame at rest
again: what stood in the effects — the glow a read asked for, the thread of a
walk — is on the canvas after the warm, under reduced motion too, where no
frame of a turn follows to draw it. A program is linked and read by the driver
at its first use, and that use is the load's, not the first event's of a play.
A frame out of the view draws nothing, and the next at rest asks again: a
canvas back in view under a play is warm at the first frame at rest after it,
back in view in a turn at the next frame.
The export saves the walk as a file: «Save a video» by the browser's own recorder, or «Save a GIF» of the
whole window at the few frames its length allows — at most 120 frames and 120 seconds, a longer window cut
there — the canvas that draws the stage, taken while the clock plays at the window's pace, and nothing else: what stands in no canvas (the ring, the hubs' labels, the
Caption) is in no file, and under the CSP as it stands nothing is previewed.

**The pulse** (`/pulse`). Is the memory alive — who writes, when, how much — and
what do the queries fail to find? The last 7, 30 or 90 days, in UTC. No request
of its own while its two listings hold their rows: the page counts
`/api/admin/audit` and `/api/admin/queries` (a page of 1,000 each) and asks
`GET /api/admin/pulse?days=` only when a listing is cut at its page, opens at
the heads of several logs (a base in a database of its own: no row and a
`next_cursor` — the answer that says a baseline, never an error) or answers 403
to a bundle-restricted admin token — with one exception, below. Identifiers
and counters only, never a query's text. **The timeline's number is the server's
whenever the listing cannot count the window**, and the listing's rows alone when
they are the window's whole: the page never shows no write beside a server that
counted them. The timeline is a lane a kind and a column
a day on a square-root scale; the heat map is weekday × hour, the count as the fill
and the share that came back empty as the danger ink from the top of the cell;
under them two lines, the latency's p50 and p95 an hour, with the empty share on
a scale of its own (0–100 %).
**The queries by day** stand first in the section of the queries: the window's
days across, a cell a day, its shade the searches against the window's busiest
day on a square-root scale; under it a row of cells of its own, the share that
came back empty as the fill's height (0–100 %), so the row reads without colour;
under both the `pulse-lines` SVG, the day's p50 and p95, a tick a day — its date
every day up to two weeks, the day of the month up to a month, every seventh day
on a longer window — and the scale in ms at the left. The page counts none of it:
the block reads the route's three lists under `queries` — `days`, a row a day of
the window with its searches, the empty ones and the two latencies of that day
alone; `bundles`, the busiest ten and one row for the rest; `tokens`, the busiest
eight and one row for the rest. **The block's one exception to the page's
economy:** when the page does not hold the route's answer — both listings held
the window's rows — the block asks `GET /api/admin/pulse?days=` once, when the section
mounts; a cut listing or a user's session already has it. Until the answer comes
the block says it is counting; a refusal is one line — the API's `detail` with its
status — and the rest of the page stands. A day before the answer's `oldest` — the
walk's bound cut it — is hatched and says «uncounted» in the table: it is never
drawn as a day without searches, and a zero is a day the log holds that no search
fell on. The day `oldest` names is the one the walk stopped inside: its shade and
its fill stand under a hatch and it says «counted in part» — its figures are of
the searches from the cut on, never of the day's whole. A click on a day filters the
listings through `?day=`: the URL is the filter, and the changes' timeline does
the same. Six tables carry the same numbers — the days, the bundles searched and
the tokens that asked under the block, «every bundle» the name of a search of them
all — three closed until a keyboard opens them. What it leaves out: a write that
changed nothing, a kind the feed does not carry, an import's concepts (an import
is one `bundle.import` row), and a lone hour of searches, which draws no line.

**Days that stand out** is Pulse's third block, under the two sections that carry
its marks: the last week's days whose writes, or whose empty answers, stand out
against the four weeks before. The rule is arithmetic and nothing else — a day
stands out when its count is at least 5 and more than 3 times the mean of the same
weekday in the four weeks before it (a week against the mean of the four before:
the week is the rhythm of a team's work, and four weeks make a mean one busy week
cannot carry alone); with a mean of 0 the day stands out as «none the four weeks
before». No score, no probability and no rate is computed, named or claimed: a
count, a mean and the ratio, to one decimal. The block asks
`GET /api/admin/pulse?days=35` once more when the page loads and again with
«Refresh» — four whole weeks and the week they judge; the page's own listings and
their window are kept as they are, and no route and no statement changes. Only the
last seven days are judged, the newest first; a window shorter than 35 days judges
nothing, and a listing the walk cut is not judged and says so. The words are a
`role="status"` line a series: «Writes — Thu 17 Dec: 312 against a mean of 41
(7.6×)», «Misses — Fri 18 Dec: 44, none the four weeks before»; with nothing
standing out, «No day stands out against the four weeks before»; with a window too
short, «Four weeks before are needed to judge a week». A day that stands out
carries a ring on its cell in the timeline (`pulse-ring`) and a tick on its point
in the day lines (`pulse-mark`), in a surface's muted ink — no colour of good or
bad, as the trends' lines rule; the marks are `aria-hidden`, and the block's lines
are their text. A refusal is one line in the block, and the rest of the page stands.

**Freshness** is Pulse's fourth block, under the three: what share of the documents
stand past their `stale_after`. It is measured, never counted on the page — the block asks
`GET /api/admin/pulse/freshness` once when the page loads, and again with «Refresh»; the two
listings above stand as they were. The share stands as a percentage beside its words («9% —
37 of 412 documents past their stale_after», and «, 2 unreadable» only when some carry a
`stale_after` that parses as no instant — counted apart, never among the stale). Under the
words a bar of two inks: the stale part is a surface's muted ink over the track, and there is
no colour of good or bad — as the trends' lines rule. Under the bar the bundles, a row a
bundle: its name over its slug, both one link to its Browse, then its share, its documents,
the stale and the unreadable; the greatest share first, twenty named at the most, and a line
says how many more are not listed. With no document the block says «No document to measure»
and draws no bar — a share of nothing is neither 0 nor 100. A refusal is one line — the API's
`detail` with its status — and the block fails alone. A Task is not a document.

**Growing fastest** is Pulse's fifth block, under the freshness: the documents
read more in the last closed week than in the one before. It is measured, never
counted on the page — a record of the weeks, each read writing its own week's row,
stands behind every figure, and the block asks `GET /api/admin/pulse/growth` once when the page loads
and again with «Refresh»; the blocks above stand as they were. A line names the two
weeks — «Reads of the week of Mon 7 Dec against the week before; a document stands
here from five reads» — and under it a row a document, in the route's order, twenty
at the most: its name over its path, both one link to the document in Browse, the
base's slug under them, and at the row's end the reads in words — «31 reads against
12 (×2.6)»; «7 reads, new in the last closed week» where the week before had
none, and no ratio is dressed against nothing; «6 reads; the week before is not
measured» for a week before the record's first. The path — and the name where it
stands for a missing title — is the Journal's: a segment a box, breaking after a
slash alone and never inside one, a segment wider than the row scrolling inside
its box; the slug never breaks. The words name the last closed
week, never «this week»: the week still open is not measured. Where no database's
record covers the two closed weeks — it began in the last closed week or later, or
holds no row — the block says «Two closed weeks are needed»; a record that began
earlier covers a week with no read, and ready with nothing the block says «No
document was read five times in the last closed week».
A refusal is one line — the API's `detail` with its status — and the block fails
alone. The name's column gives way to a long path; the reads stay whole, and the
page widens by nothing at 390.

**The replay** (`/replay`, `/replay/<slug>`). Activity's third screen: `/admin/replay`
is the gallery — every base a card with a still of its own galaxy, the whole card
the way into its replay, the bases as a list under it — and `/admin/replay/<slug>`
plays one. It answers «how does the memory work» by playing a bundle's logs as
events over the base's galaxy.

The field is the still's, as the gallery's card and the 3D view show it: the
link graph's stars — and a ghost for each concept written in the window and gone
since — laid out by the house's own layout in the module worker, projected at the
rest view, the linked stars' ball framed as the 3D view frames it. The stars are
the still's, each with one soft halo; the lines are the poster's ink, a pixel wide,
in two bands by depth. The stage is the poster's in both schemes, and the base's
own sky is on it, its nebulae at their own lightness; the ground is made once for
a size and a scheme, and a frame draws it as it is. Nothing is laid out in the
page's thread and nothing is painted at rest.

Replay uses the same sky as the 3D graph, the base's galaxy: its spiral,
dust and colour come from the base name alone. A card of the catalogue
carries the base's sky under its stars as its cover, drawn as the card
enters the viewport. The engine's stage draws its hazes under the bloom's
threshold, whatever their count: a quieter texture behind the data. Dust
has no hit targets. A smaller stage reduces star radii while the minimum
hit area stays put.

The player keeps the actor, event and event index together. The ruler
advances by event. Green marks edits and deletions, blue marks searches,
orange marks empty searches and short grey marks other rows. A column
shared by several events keeps an empty search visible. Next empty search
visits each such event in order and wraps. The native slider and the
text table still give the exact positions. Full screen keeps the controls
with the sky in browsers that support it.

Pause, scrubbing and reduced motion hold the current result lights. The
caption names the event begun — in words, until its comet is down — and the
counters and the table follow the last event to land. A row that lands
before an earlier flight is down is out of order: the frame is set in order
when the flights are over. Only a query's mode and result count enter the
caption alongside its actor.

| what | where it comes from | what is drawn |
|---|---|---|
| a star, its lines | the bundle's link graph | the field at rest, seen from the rest view; a line from the step that draws both of its ends, never before |
| a write | the change feed: `concept.put`, `concept.edit`, `concept.deprecate` | a comet from the actor's mark to the star: a head in the actor's colour, a tail fading behind it; the star flares as the comet lands — it swells and a ring leaves it — and is born at its first write, growing from nothing |
| a delete | the change feed: `concept.delete` | a comet, then the star shrinks to nothing and leaves its hollow ring |
| a search | the query log: `created_at`, `hits`, `results` | a comet from the asking token's mark to the centre — where the rest view's camera looks; a pulse leaves it, and there the concepts its row kept light up in their order, the first brightest and the longest, each with its ray and its ring |
| a read | the journal: `at`, `token_id`, `target` — the key of the concept its read found | a beam from the asking token's mark straight to the concept's star, and the star glows in the actor's colour; to the centre alone when the star is not drawn |
| a hop, a refined ask | the link graph's links; the earlier search's hits of the same walk | a thread along the link, fading over the four events after; a smaller, brighter pulse, the hits the two searches do not share dimmed |
| a task's row, an import | the change feed | the list alone |

- A search is this base's alone: a row of the query log that names the base,
  or one that names none — a search over every base the token is granted —
  where one of its hits is of the base. A search that found nothing is an event
  of no base; `results` is the row's own figure under each base, and the hits,
  answered and unlinked are the base's.
- An event is drawn to be seen over the galaxy: a comet's head is three and a
  half pixels, a flare's ring travels from the star to five radii and ten pixels
  beyond it, and a star the frame has written keeps its halo at three times its
  alpha, cooling to one over the eight events after — where the memory was written
  lately reads warm. The glow is the frame's, not the clock's: a step back or a
  jump shows what the frame says.
- The screen opens on the frame before the first event: the counters at zero and
  the scrubber at its left end, and the caption says so — «Nothing replayed yet —
  the memory as the window opens. Play, or step to the first event.»; a window
  with no event says «Nothing to replay in this window.». Play plays from the first
  event.
- **A line is on the stage from the step that draws both of its ends, never
  before.** The lines among the stars that stood before the window stand from the
  first frame; a star's lines come with the event that writes it into the frame —
  the frame of its birth — and a line to a star not yet born is nothing until then,
  on the engine and on the still alike. The frame of the data layer says which
  lines are on (`lines`, a line of the graph each: one exactly when both ends are
  drawn), and no stage decides on its own: the engine's wires and the still's
  strokes read the one answer, and a read's glow and a hop's thread follow it — a
  star not drawn glows nothing, a link not on the stage lights nothing. The
  graph's Map, at rest, draws every line: it is a page's frame alone that holds
  one back.
- The current step is marked three ways: the actor of the event the frame stands
  after keeps a ring on its mark above the stage until the next event lands; the
  last row of the frame's list under the stage — that event — is the list's
  current row; and the scrubber's columns ahead of the playhead are dimmed. The
  event the frame stands after is the one that landed last, never a count of
  the landings: while comets fly, a row that lands at once steps the count past
  a write still in flight, and the time beside the scrubber, the canvas's name,
  the list's current row and the ring name the row, not the write. A pointer
  resting on a column reads its steps: which events it stands for and what
  they are — the scrubber's own title, since its input covers the columns.
- A legend under the stage, inside the player, names the marks a person tells
  apart — a link between two documents, a search's hit, a document an agent asked
  for, a read on along a link — each with its swatch, and says of the link that
  it is on the stage from the step that draws both of its ends, and of the hit
  that its ring is in its document's own colour. The swatches are the page's
  inks, the theme's own — the hit's a ring in the foreground, never the
  player's blue, which the comets and the scrubber's searches keep.
- While the page stands and nothing moves, the field turns about the linked
  stars' centre, one turn in four minutes, until the first input — the pointer
  over the canvas, a key of it or a control — and then it stays still; «Turn»
  starts it again. The pointer does not turn the field: a star under it stands
  still to be read and clicked. Under reduced motion it never turns, and the
  button is not there.
- The clock walks the events, not the hours: the frame is «the memory after event
  k», and the date beside the scrubber is that event's.
- The pace is cinematic: the window plays in about a minute. The events a second
  are the greater of one and the count of the events over sixty — fifty events at
  one a second, two thousand at thirty-three — and that is the default speed; the
  control offers its half, it and four times it, each named by its events a second,
  and says the window's length at the speed chosen in words: about a minute, two
  minutes, a quarter of a minute.
- A control «Agent» stands in the row of the Window select: «all agents» — the
  default — or one of the model's actors, the busiest first: a token by its
  name, and two entries of their own — the console's own searches and the
  writes without an actor. With one chosen the stage's timeline is that
  agent's events alone: the clock walks them, the figures count them, the
  caption and the ask card keep their rules among them, and the ring shows that
  agent's mark alone. The filter is the model's, never the scene's: the galaxy,
  its layout and the engine stand as they were — a star another agent wrote in
  the window is drawn from the first frame, as one written before it. No read
  is added and none is asked again: the events are in memory after the load,
  and the choice lives in the page's memory — no storage, no address. A window
  that does not carry the agent chosen shows «all agents». On a narrow page
  the row wraps and each select takes a line of its own.
- Over the stage an event is said in words, one line replaced at each event, in the
  page's display type at an `h2`'s size on a wash of the poster: what happened —
  born, written, deleted, searched, or no answer to a search —, the concept's title
  or its path, the actor and the time. A search says what was asked: the first
  forty characters of its query, an ellipsis where it was cut, before the mode
  and the count. A long title is cut with an ellipsis; the list under the stage
  has it whole.
- The end holds: when the last event lands the frame stays two seconds with its glow
  cooling, and the caption says «The end of the window · N events · M writes · K
  searches». Play at the end starts over. The end waits for the last landing: a Next on
  the last event, or a pause in its flight, says the event in words until its comet is
  down — under reduced motion, where an event lands at once, at once. A Next on the
  last event ends the window as a play does: the hold begins at its landing, and a
  camera that followed goes home. A scrub to the last event holds nothing — its frame
  is the scrubber's, and the camera stays.
- The frame at rest is the in-order one, as the scrubber builds it. At the top speed,
  where the 96 comets are all in flight, an event lands at once; a write or a delete
  whose comet lands after a later event of its star changes no star — the star stays
  hollow, or written — and a landing after any later event, a feed row's too, is out
  of order: the frame is built again in order, in one pass, when the last comet lands
  at rest. The comets and the flares are kept.
- «Follow», beside «Turn», is the engine's alone and off by default: on, the camera
  glides to each event's star with its neighbourhood — as a star opened is framed,
  without the reader — and a search frames the centre; it returns to the rest view
  when the play ends — by a Next on the last event too — or a pause lasts two seconds.
  A clock that is replaced takes its pending return with it: nothing reframes the
  engine that comes next. The glide is the engine's own, 700 ms. Under reduced motion
  the toggle is not there, and nothing follows; on the still's field it is not there
  either. When the preference turns on while it follows, it goes off: the camera is
  back at the rest view and the return of a pause is forgotten.
- A search is said in the console's words — «Searched · word · 8 answered», «vector»,
  and «word and vector» for the hybrid — never in the log's names; a reranker's
  `+rerank` says who ordered the answer and is no leg — the words are the base mode's.
- No model is called and no embeddings are read. A query's text is drawn in the
  ask card and the caption alone — a text node, its whole text in the card's
  `title` — and reaches no log, no error and no other screen of the Replay.
- The ask card stands under the stage while a search is on stage: what capsa
  sent and what the agent asked for, on one card. It is the latest search at or
  before the event that landed, in that event's walk — the event as the frame
  recorded its landing, never the count of the events it has taken, so a
  search whose comet is in flight waits for its landing — and a search's card
  stays while the walk's next events land, until another search of the walk
  or an event of another walk comes on stage; an event of no walk, or one
  before the first search of its walk, has none, and at the end of the window
  the last search's card stays beside the summary. The head is the ask — the whole text,
  cut at two lines with an ellipsis —, and under it a line of its own: the
  mode's word, «N answered», the actor and the time, a time never broken in
  two; under them the documents the search was answered with, in their order: the
  rank, the title from the link graph (the last segment of the path for a
  concept without one) and the path as its id, in segments as the Journal draws
  it; the row is a link to the concept in Browse for a document the link graph
  holds that is not deleted, and a row without a link for any other. «fetched»
  marks a document the same walk read after the search — by its star, or by its
  path when the graph does not hold it — as any of its reads lands: the mark
  is a read's landing and never the frame's count, so a document whose every
  read is still in flight marks nothing, and a later read landing marks it
  while the first is in flight. A concept the link graph
  does not hold — gone, or left out of a truncated graph — is a row of its path
  alone, marked, and links nothing; a ghost is marked deleted. The list is
  bounded to its first twenty hits, «+N more» after them; at 390 the card is the
  stage's width and its list scrolls inside a bounded height. The card is a
  memo component: it renders when the search on stage changes and when a read
  of a listed document lands, never per frame; its one short fade is the page's
  rule's, none under reduced motion.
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
- An agent's walk is drawn over the same events. A read — a call that asked for
  one document, kept by the journal as the key of the concept its read found —
  is an event of the model, counted in REQUESTS beside WRITES and SEARCHES: no
  write and no search, counted as a write is: the frame takes a read when its
  beam lands. It is a beam, a thin bright stroke from the actor's mark
  straight to the star asked for (the arc toward the camera is a comet's, a
  write's), and to the centre when the frame has not drawn the star — born
  later, or gone. The star lights in the actor's colour and keeps a soft glow
  until the walk's next event or five seconds of the clock, whichever comes
  first. A walk is a token's events with gaps under five minutes. When the same
  token reads a concept linked to one it read before in the same walk, the link
  between the two stars lights: a thread brighter than the lines, fading over
  the four events after. A search by the same token after an earlier one in the
  walk is a refined ask — a smaller, brighter pulse — and the hits it shares
  with the earlier search keep their light while the rest dim.
- The journal is read as the feed is: by its cursor, oldest first, twenty pages
  at most, the pages that end at the head when more wait. A session it is not
  answered to plays no read, and one line says so.
- The event is said in words over the stage — asked for a document, read along a
  link, searched again refined —, identifiers alone: a query's text is on no
  event, and a search's mode is said as the Search page names its legs, a
  refined ask's too. Under the events' list a line a walk: the agent, its span, its
  searches, its documents, its hops and its refined asks — the newest twenty.
- Under reduced motion a read lights its star and a hop its link with no flight,
  as the events do: the glow keeps until the walk's next event and does not fade.

- A card of `/replay`'s gallery carries a cover — the Replay's own mark: the base's
  sky under its stars and three comets on their way to three stars, in colours made
  from the sky's hue — drawn by the still's painter through one flag of its state
  (`cover`, the base's name); a card of `/map` is unchanged.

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
- one `h1`, no skipped heading, every button named, the targets 24px or more — a select, a button whatever its class, and the label of a checkbox's or a radio's box stand at it by one base rule of `styles.css` (the token `--target-min`), and a link in a sentence is exempt at its line's height;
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
- The Replay's export: a look on a live instance on 2026-12-23 (the Later drives below);
  the look at 1024 and 768, in the dark scheme and against a stub is not measured.
- The state: the line after a model switch, the poll's pause in a hidden tab, the
  page without JavaScript.
- Tokens and bundles: a 400 on a delete; a copy a browser writes.
- The map: a stub of the routes; the keyboard alone.
- The pulse: the AA gate; a listing cut at its page against a live server.
- Reads: no drive has run.
- Eval: no drive has run.
- Duplicates: no drive has run.
- Plugins: no drive has run; the look at 1440 and 390, in both themes, is not
  measured.
- The sky and the constellations: the look at 1440 and 390, in both schemes,
  and whether the names can be read, is not measured.
- The Replay's 2D scene: no drive has run; the look at 390 and in the dark
  scheme, a frame's time of either scene and a real refusal of WebGL 2 are not
  measured.
- Graph and Replay were checked in headless Chrome on 2026-12-15 with a
  synthetic graph at 1440 in light mode and 390 in dark mode, including
  reduced motion at 390. The fixture used 180 concepts and 96 events.
  These screenshots cover the readability and the layout of the sky on both
  pages. The Replay's player — full screen, the strip by event and the lights
  a frame at rest holds — came later and has had no such look. Physical touch,
  assistive technology and production logs remain untested.

Later drives, each on its own stand and apart from the counts above, all on a
loaded host (upper bounds, not latencies): the palette at 1440, 820 and 390 on
2026-12-08, 36 checks a size; the map on 2026-12-06, 68 checks and 24 of the AA
gate, 898 stars and 534 lines settling in 1.59–1.63 s after the navigation; the
pulse on 2026-12-06, 122 checks, drawn 215–271 ms after the navigation; the
compare of the versions on 2026-12-12, 116 checks at 1440, 390, 360 and in
the dark mode, with the reader's boxes the same to a tenth as `main`'s when the
compare is closed; the Replay's export on 2026-12-23, a look with headless Chromium and
swiftshader over the branch's binary, not a drive's assertions: a GIF of the 3D stage
drawn frame by frame (66 frames, none blank, 54 of them distinct), a GIF of the 2D
stage, a video vp9 written, the status lines, 1440 and 390.

## Visual checks

Review the login, a full and an empty workspace, the catalogue filter, Search,
the task board and the command palette in both colour schemes. Check the
administrator and member views separately. At a narrow width, inspect the
navigation, long paths, wrapping actions and visible keyboard focus. Keep
screenshots for the public page free of real account and bundle data.
