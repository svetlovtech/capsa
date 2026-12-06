# capsa admin: the design of the console

The console's design system in one place: the words, the tokens, the rules and
the screens as they are. `ui/src/styles.css` is its projection; when they
drift, this file wins. The landing page under `site/` is a sibling voice (the
same words, the same ink) with its own `site/DESIGN.md`.

The console is a React application with seven screens, behind a login. The
page it replaces — one page without a framework, behind a token pasted into
the tab, at `/admin/legacy/` — is removed with its mount, its files and its
tests; a bookmark of it opens the application. What it carried is each
screen's now, and "Checking the page" says which drive holds each check.

## How it is built

The sources are under `ui/`: `main.jsx` (the entry), then `api.js` (every
request to the admin API), `router.jsx` (the History API; a route is the path
under `/admin`), `icons.jsx`, `ui.jsx` (the shared pieces — the view, the dialog, the
alert, the loading and the failure states, the two panes), `app.jsx` (the session: who is
signed in, the 401, the shell) and a file a screen — `login.jsx`,
`shell.jsx`, `search.jsx`, `browse.jsx` with `reader.jsx` (the reader and the
editor), `board.jsx`, `queue.jsx`, `state.jsx`, `logs.jsx`, `tokens.jsx`. The
tokens are the `:root` of `styles.css`, which carries the shared pieces too; a
screen whose own pieces outgrow it has a stylesheet beside it (`browse.css`,
`board.css`, `queue.css`, `logs.css`, `tokens.css`).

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
operator's tunnel or TLS proxy, never a port of capsa's ([journal 027](../../docs/journal/027-2026-12-04-the-admin-console-is-react-behind-a-login-with-a-kanban.md), 3).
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

Density is medium to high, zoned with rules: a data tool, not a brochure.

**Words:** archival, precise, calm, instrument-like. *capsa* is Latin for a
scroll-case, hence the voice of a reading room.

**Aesthetic:** "ink ledger". Rules instead of cards, a serif voice for
headings, monospace for data, one green ink. No gradients, no shadows except
under the dialog, no card grids.

**Signature moves.** The finding-aid viewer: a bundle opens as two panes, the
catalogue on the left and the document on the right. The hit's margin: on the
search playground a hit's place, score and source sit in the margin, in
tabular figures, as the board's card carries its place — the ledger's figure,
never a coloured bar or a pulsing dot.

## Navigation, by task

The navigation is by the three users' tasks, not by the API. Seven sections in
`ui/src/shell.jsx` (`SECTIONS`), a route and a screen each (`SCREENS`); the
home page lists them with the task each answers. A screen's own routes live
under its section (`/browse/<slug>/…`, `/board/<slug>`, `/queue/<slug>`), so a
link to a concept or a hit survives a reload.

| Section | Route | The task | What it reads |
|---|---|---|---|
| Search | `/search` | Run the query an agent sent and read each hit: its score, its source, its latency | `/search?mode=…`, `/status`, `/bundles`, `/queries` |
| Browse | `/browse`, `/browse/<slug>/…` | Is it healthy, what is in it: the bundles, a concept, its chunks and versions, the editor | `/bundles`, a bundle's concepts, a concept, its chunks, versions and lease |
| Board | `/board`, `/board/<slug>` | Who holds which task, until when, and what is blocked by what | a bundle's board, the transitions, `/audit` for the poll |
| Queue | `/queue`, `/queue/<slug>` | What waits to be consolidated, and with which candidates | `/status`, `/bundles`, a bundle's inbox and episodes, the mark |
| State | `/state` | The figures of the instance and the state of its indexing | `/healthz`, `/status`, `/status?rows=1`, `/stats` |
| Logs | `/logs` | The change feed, the audit rows and what the agents asked | `/changes`, `/audit`, `/queries` |
| Tokens | `/tokens` | Mint a token for an agent, revoke one; make or delete a bundle | `/tokens`, `/bundles` |

The shell: the brand at the top, the sections under it with the current one
marked (`aria-current`), who is signed in and Sign out at the foot — it asks
once in the dialog. The route is the URL; a render moves the focus to the
view's heading; an unknown route says that no screen lives there and offers
the way home. Under 960px the two panes stack; under 760px the rail becomes
a bar — the sections wrap above the view, and nothing scrolls sideways. The
page is complete without JavaScript only as its notice.

## Tokens

| role | light | dark |
|---|---|---|
| display | system serif: Charter, Bitstream Charter, Sitka Text, Cambria, Iowan Old Style, Palatino, Georgia | the same |
| body | system sans, legible at 13 to 14px; the reading text uses the serif | the same |
| data | system mono for slugs, paths, ids, timestamps and figures | the same |
| type scale | ratio 1.2 over a 14px base: 12, 13, 14, 17, 20, 24, 32; the reader sets its body at 16px/1.65 in the serif, a 72ch measure | — |
| spacing | 4px base: 4, 8, 12, 16, 24, 32, 48 | — |
| radius | 4px controls, 6px panels, a pill for chips only | — |
| edge | defined: 1px borders; a 2px rule under the page's heading and the table heads; one shadow, under the dialog (a transparent dark) | the same |
| background, surface, raised | `oklch(0.98 0.004 220)`, `oklch(0.955 0.005 220)`, white | `oklch(0.19 0.014 220)`, `oklch(0.23 0.016 220)`, `oklch(0.27 0.016 220)` |
| text, muted | `oklch(0.22 0.015 230)`, `oklch(0.47 0.015 230)` | `oklch(0.93 0.01 220)`, `oklch(0.73 0.012 220)` |
| border, strong border | `oklch(0.86 0.01 230)`; `oklch(0.60 0.012 230)` — the one line that may be a control's edge, 3:1 or better on every surface | `oklch(0.31 0.014 220)`; `oklch(0.56 0.014 220)` |
| accent (pine ink) | `oklch(0.46 0.085 180)`, its wash `oklch(0.93 0.03 180)`, on it `oklch(0.99 0.003 180)` | `oklch(0.80 0.085 180)`, its wash `oklch(0.27 0.03 180)`, on it `oklch(0.17 0.02 180)` |
| danger | `oklch(0.52 0.18 27)`, its wash `oklch(0.95 0.03 27)` | `oklch(0.72 0.14 27)`, its wash `oklch(0.27 0.06 27)` |
| warning | `oklch(0.52 0.12 70)` — 4.5:1 on its wash `oklch(0.96 0.04 85)` | `oklch(0.80 0.11 80)`, its wash `oklch(0.27 0.04 80)` |
| motion | 150ms ease-out (`cubic-bezier(0.23, 1, 0.32, 1)`), opacity and transform only; none under `prefers-reduced-motion` | — |

The states always carry a text label; the colour is the second signal, never
the only one. Dark mode is a designed sibling: a near-black base tinted toward
the ink's hue, elevation by lightness, a lighter and less saturated accent,
borders lighter than the surface, off-white text.

## The screens

**The login.** A form with two fields and one button; the focus lands on the
login, Tab reaches the password, the wrong password is one answer with the
focus back on the password, and four failures of one login or one peer inside
a minute are throttled with `Retry-After`. A session ended from outside the
page makes the page's next request return to the form.

**The search playground** (`/search`). For the developer of agents — «why did
the search return this». The query box; under it the legs — vector and word —
chosen side by side, with the limit, the bundle or every bundle, and the
reranker on or off (offered only when `/status` names one; a leg without its
provider is named and cannot be chosen). **One table per leg, never merged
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
(`#chunk-<ord>`). Under the tables the newest rows of the query log — mode,
latency, count — filtered by tool and mode (the log keeps no bundle), and a
row runs its query again from what the page holds. **What the agent gets**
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
catalogue on the left, a concept on the right. The catalogue filters by type,
status and prefix, «Include not current» lists the deprecated and the tasks
that are not open, and it sorts in place. A Task's chip is its lifecycle in
words — `open`, `in progress`, `done`, `failed` — with the colour as a second
signal only. **The reader** is carried from the old page: the concept's body
through a reading subset of CommonMark (headings, fenced code with its
language in the corner, lists nested by indentation, quotes, rules; inline
code, links, bold, italic), as DOM nodes only. Two headings or more earn a
table of contents beside the text, sticky on wide screens, a row of chips
under 960px; a contents link moves focus to its heading. Links to `.md` files
and to extension-less paths open the concept; other schemes open in a new tab;
anything else stays text. «Raw file» shows the verbatim content; frontmatter
is a key/value list with its nested lines in monospace, not a block of YAML.
Under the facts: the chunks (a number, a heading, a size, the model that made
the vector or «pending» — never the text, never the vector) and **the
versions**, newest first, one readable beside the current one and «Restore
this version» asking once — a restore is a new version through the editor's
path. A task in progress carries a `Lease` fact — who holds it, since when,
until when; never the token's id — and a skill its `Skill` name. A concept
written from episodes carries their ids as a `Derived from episodes` fact. The
route follows the concept (`/browse/<slug>/<path…>`), so a link survives a
reload. **The editor** is the whole file in a monospace `textarea`; Save and
Ctrl+S send the content with `expected_version`, the version the editor
opened. A 409 is answered in place with the two ways out, each asking once in
its own dialog: load the stored version, or overwrite anyway (the replaced
version stays in the history). Leaving an edited concept (another concept,
another section, the tab) asks through the browser's own confirm; the editor's
Cancel and the conflict actions ask in the console's dialog only.

**The board** (`/board/<slug>`). Five columns under a rule each — open, in
progress, done, failed, cancelled — never a card grid: a card is a row between
rules, **its place in the margin** in tabular figures, the title in the serif,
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
of the audit every 5 s while the tab is shown, one read of the board when the
log moved: «Updated 3 s ago» in place of a pulsing dot; a failed poll is a
line with its reason and «Try again». One primary button a view («New task»);
cancel and fail ask once in the dialog, reopen and a reorder do not. **The
card's editor** is the menu's first item: a dialog that reads the task when it
opens — the title first in the focus — and saves what it shows under the
version it read; a refusal keeps what was typed in the form and says why, with
the holder's name when the card is another's to write.

**The queue** (`/queue`, `/queue/<slug>`). The head: how many episodes wait
over every bundle, each bundle a way to its queue, and the line that the
console consolidates nothing — a concept written from an episode is the
agent's work (`memory_inbox`, then a write with `derived_from`); here a person
reads and clears junk with the mark. A bundle's queue is the agent's inbox as
`memory_inbox` answers it: the waiting episodes in **groups by likeness, a
group between rules — never a card**. Its title is the group's number, its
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

**The logs** (`/logs`). Three lists under a rule each, a table apiece, none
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
move. **The query log** — the newest searches with mode, latency, hits and the
top score, filtered by tool and mode (the log keeps no bundle), and «Run
again» carrying the row's number into the playground: no link carries a query
text.

**Tokens and bundles** (`/tokens`). Two tables under one heading, and the two
forms on the side. The tokens: a row a token — the name, the prefix, the
scopes as chips in the form's order (each carrying the tools it opens), the
bundles or «all», created, **last used** (the time and its age, «never» when
no request carried it), active or revoked — and the revoke behind the dialog:
one question, the safe answer focused. The minting form: a name (shown in the
audit trail — an agent's name, not a person's), the four scopes as checkboxes
in the order `read`, `write`, `skills`, `admin`, with one line of help (none
checked means read; `skills` writes Skill concepts only, and neither `write`
nor `admin` implies it nor it `write`), and the bundles as comma-separated
slugs. **The minted token is one dialog that cannot be opened again**: the
plaintext is a prop of that dialog alone and is dropped when it closes — a
read-only field that takes the focus when the dialog opens, the token selected
whole (a copy is one keystroke, and no button that ends the only showing of it
sits under Enter), a copy, the line that it is shown once. The bundles: the
slug (a link into the content browser), the title, the concepts, chunks
indexed of all, the episodes waiting, created — a bundle is made on the side
(a slug taken is 409, said with its reason) and deleted behind the dialog,
which says how many concepts, chunks and waiting episodes go with it; one
line names the import's way (the files are the portable copy).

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
  and error states.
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
the focus back on the password), the shell and its seven sections, the route
is the URL, `aria-current`, the focus on the view's heading, one primary
button, a reload keeps the route, an unknown route has a way home, no link to
the old page (every section has its screen), the sign-out asks once in the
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
the token's id, a skill's name; a 404 with a way forward. Against a live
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
  as above; the density fits the artifact (rules and zones, the figures in a
  row, nothing centred in a column).
- **Colour:** one ink, hue 180 — far from the indigo band; the states always
  with a label; no gradient, no glow, no radial haze; the background a cool
  near-white, not cream. Dark mode is the designed sibling above, verified on
  every screen by the drives' gate and on Logs by eye.
- **Typography:** the display serif for headings and the reading text, the
  body sans for controls, the mono for data — three faces, each with one job.
  The ratio 1.2 over 14px is the stated choice of a dense tool. No face below
  12px. Two things the checklist would have otherwise, taken on purpose: the
  body sans is the system's (a font file would travel in the binary or come
  from the network, and the policy refuses the second — the serif and the mono
  carry the identity), and the controls are 13 to 14px.
- **Layout:** rules and zones, no card grid — the board's cards are rows
  between rules, each with its place in the margin. The brief-specific moves
  are the viewer's two panes and the hit's margin. On the rendered pages: no
  sideways scroll at four widths on any screen (the drives), no text under an
  overlapping element, a heading closer to what follows than to what precedes,
  and no content past the viewport outside a table's wrapper.
- **Components:** every button has hover, active, focus and disabled; one
  primary button a view (Mint is disabled until the form is whole); forms
  keep their text on a refusal and show the API's reason with its retry (the
  409 and the refused delete on Tokens); tables text left, figures right in
  tabular numerals, light separators; loading, empty and error each with a way
  forward.
- **Motion:** the alert's 150ms fade and nothing else; no pulsing dot («Updated
  N s ago» on Board and Logs), nothing animated on the board; none under
  `prefers-reduced-motion`.
- **Iconography:** one grid, one stroke, one radius — the console's own set;
  every icon-only button named (the drives, and `ui_test.go`).
- **Imagery:** none — a data tool's visuals are its own data: the reader, the
  hit's margin, the card's note.
- **Accessibility gate:** AA contrast in both modes on every screen — 93
  texts on Search, 123 on Browse, 51 on Board, 151 on Queue, 54 on State, 94
  on Tokens, 208 on Logs; one focus ring; the keyboard on the form, the board
  and the dialogs; the controls 24px or more (the logs' text links at 15–16px
  in taller rows, WCAG 2.5.8's exception); nothing conveyed by colour alone.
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
