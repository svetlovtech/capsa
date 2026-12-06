# capsa admin: design notes

The console's design system in one place. `ui/src/styles.css` is its
projection; when they drift, this file wins. The landing page under `site/`
is a sibling voice (same words, same ink) with its own `site/DESIGN.md`.

## How it is built

The console is a React application. The sources are under `ui/` — `src/` in
the dependency order `api.js` (every request to the admin API), `router.jsx`
(the History API; a route is the path under `/admin`), `icons.jsx`, `ui.jsx`
(the shared pieces below), then a file per screen (`login.jsx`, `shell.jsx`,
`app.jsx`) — and `styles.css` carries the tokens. `npm run build` there
(Vite, Node v22) writes `static/`: `index.html`, `assets/` (one script and
one stylesheet, each named with a hash of its content) and the icon. That
directory is committed and embedded, with the hash of `ui/` beside it;
`ui_test.go` recomputes the hash and reads the built files, so `go build` and
CI need no Node, a forgotten build cannot pass, and the policy is checked on
what the browser is served — never on a development server, which injects
styles. The licences of the packages in the bundle (react, react-dom,
scheduler — MIT) travel at the top of the script: `scripts/finish.mjs` writes
them after the build, the minifier dropping a package's `@license` comment.

**The policy is what it was.** No inline script and no inline style: the
stylesheet is a file the page links, and React's styles go through the
CSSOM. A `<style>` is never written (React can hoist one when a page asks
for `precedence`; the sources never do), API strings are text nodes, nothing
is loaded from another origin, and no source map travels in the binary.

**The gate is the login.** The first screen is the form (`POST
/api/admin/login`); `GET /api/admin/me` says whether a session is open, and a
401 on any route returns to the form, which keeps the route it came from.
No token is pasted or kept: nothing sensitive — a token, a session, a query —
reaches a storage or a URL.

**The old page** — one page without a framework — is under `legacy/`,
served unchanged at `/admin/legacy/` and linked from the shell until each of
its sections has a screen. Its own notes below stay true of it until then.

## What it is

A console for one person: the maintainer of a self-hosted capsa instance, on
a laptop, who already knows the API. It optimizes for finding and reading
knowledge safely, previewing what an agent's search returns, changing a
concept without clobbering a newer version, and managing tokens and bundles
with guarded destructive actions. Density is medium to high, zoned with rules.

**Words:** archival, precise, calm, instrument-like. *capsa* is Latin for a
scroll-case, hence the voice of a reading room.

**Aesthetic:** "ink ledger". Rules instead of cards, a serif voice for
headings, monospace for data, one green ink. No gradients, no shadows except
under the dialog, no card grids.

**Signature move:** the finding-aid viewer. A bundle opens as two panes: the
catalogue list on the left (hanging monospace paths, type and version
beneath), the document on the right (facts, frontmatter, the text set in the
serif, neighbours). The first screen of Browse carries the status strip: the
nine figures that answer "is it healthy and what is in it".

## Navigation, by task

| Section | The task | Data |
|---|---|---|
| Browse | Is it healthy, what is in it; open a bundle, read or edit a concept, create or delete a bundle, clear the episode queue | `/healthz`, `/status`, `/stats`, `/bundles`, `/bundles/{slug}/concepts…`, `/episodes`, `/episodes/consolidate` |
| Search | Run a real search and read the answer an agent gets | `/search`, `/bundles` |
| Tokens | Mint, read once, revoke | `/tokens` |

The gate's help names the long flags (`capsa token create --name admin
--scopes admin`): Cobra reads `-name` as `-n ame`. Without JavaScript the
page is its notice and nothing else — the view is hidden until the script
renders a section, so no spinner outlives the script that would stop it.

| Queries | The per-tool aggregates and the newest searches | `/stats`, `/queries` |
| Audit | Who did what | `/audit` |

The gate validates a token against `/bundles`, which every admin token may
list (a restricted one its own). `/status` then tells a bundle-restricted
token apart (403): it gets Browse and Search only, and the figures of the
whole installation show "needs an unrestricted admin token" instead of a
number. The sections it cannot use are not offered, so nothing in the
console is a dead end behind a 403.

## Tokens

| role | value |
|---|---|
| display | system serif: Charter, Bitstream Charter, Sitka Text, Cambria, Iowan Old Style, Palatino, Georgia |
| body | system sans (legible at 13 to 14px; the reading text uses the serif) |
| data | system mono for slugs, paths, ids, timestamps and figures |
| type scale | ratio 1.2 over a 14px base: 12, 13, 14, 17, 20, 24; the reader sets its body at 16px/1.65 in the serif, a 72ch measure |
| spacing | 4px base: 4, 8, 12, 16, 24, 32, 48 |
| radius | 4px controls, 6px panels, a pill for status chips only |
| edge | defined: 1px borders; a 2px rule under headings and table heads |
| accent | pine ink `oklch(0.46 0.085 180)`, lighter `oklch(0.80 0.085 180)` in dark |
| states | danger `oklch(0.52 0.18 27)`, warning `oklch(0.52 0.12 70)`, always with a text label |
| strong edge | `oklch(0.60 0.012 230)`, `oklch(0.56 0.014 220)` in dark: the one line that may be a control's edge, at 3:1 or better on every surface |
| motion | 150ms ease-out, opacity and transform only; none under `prefers-reduced-motion` |

Dark mode is a designed sibling: a near-black base tinted toward the accent
hue, elevation by lightness, a lighter and less saturated accent, borders
lighter than the surface, off-white text.

## Components beyond the stock set

**Status strip.** A `dl` of nine figures in three rows of three: status,
version, content (plaintext — capsa seals nothing, so the chip is the same
on every installation; unknown, or restricted for a bundle-restricted
token), search
(vector or full-text only), bundles, concepts, pending chunks, episodes
waiting, tokens — the two backlogs side by side in the last row. A state is
a chip plus a line of explanation under it ("stored in the clear: capsa
seals nothing", "3 memory_remember notes no agent consolidated yet"); the
colour never carries the meaning alone. Episodes waiting is
whole-installation data (`/status`), so a bundle-restricted token sees the
same dash as for content and search; its bundle's own count is the Episodes
zone's sub-line.

**Reader.** The concept's body rendered through a reading subset of
CommonMark (headings, fenced code with its language in the corner, lists
nested by indentation, quotes, rules; inline code, links, bold, italic), as
DOM nodes only. Two headings or more earn a table of contents beside the
text, sticky on wide screens, a row of chips under 960px; a contents link
moves focus to its heading. Links to `.md` files and to extension-less paths
open the concept; other schemes open in a new tab; anything else stays text.
"Raw file" shows the verbatim content. Frontmatter is a key/value list with
its nested lines in monospace, not a block of YAML. A concept written from
episodes carries their ids as a `Derived from episodes` fact, read off its
`x-capsa-derived-from` — the provenance of a consolidation, shown where the
other facts of the concept are.

**Editor.** The whole file in a monospace `textarea`; Save and Ctrl+S send
the content with `expected_version`, the version the editor opened. A 409 is
answered in place with the two ways out, each asking once in its own dialog:
load the stored version, or overwrite anyway (the replaced version stays in
the history). Leaving an edited concept (another concept, another section,
the tab) asks through the browser's own confirm; the editor's Cancel and the
conflict actions ask in the console's dialog only.

**Search preview** (the old page). The same query, bundle and limit an agent would send;
the answer head names the mode (vector, fts, vector+rerank, the reranker),
and says when the answer came from a fallback or is flagged low confidence.
A hit is its score in tabular figures in the margin, the chunk text exactly
as the agent reads it (line breaks kept), its heading, type, status, trust
tier and version, and a path that opens the concept in the viewer.

**The search playground** (the React screen at `/admin/search`, 2026-12-05).
For the developer of agents — «why did the search return this». The query box;
under it the legs chosen — vector and word — side by side, with the limit, the
bundle and the reranker on or off (offered only when `/status` names one).
**One table per leg, never merged and never sorted across**: the scores of the
legs are not comparable, and a hit in two legs keeps its place in each. A
table's head names the mode the server answered with, the reranker and the
latency, and says when the answer is a fallback or is flagged low confidence.
**The hit's margin is the signature move**: the place, the score in tabular
figures, the vector's score in small under the reranker's, the source as a
chip with a text label. The body is the heading, the text as the agent reads
it (line breaks kept), the model that made the chunk's vector — «pending»
while the index pass owes it another — and the path, with «more like this
chunk» re-running the search on the hit's text. A hit opens the concept in
the content browser, at its chunk (`#chunk-<ord>`). Under the tables: the
newest rows of the query
log — mode, latency, count — filtered by tool and mode (the log keeps no
bundle), and a row runs its query again from what the page holds. The query is
content: it lives in the page's memory alone, never in a URL or a storage.
**What the agent gets** sits under each table, closed: its line names the count
of bytes, and the open form is the same answer as `memory_search` shapes it —
the tool's keys alone, none of the explanation's — before the tool's byte
budget. Every state has a way forward: a leg before its first search says to
type a query and press Search; an empty answer says to try the other leg or
other words, and the word leg adds that a word is matched whole.

**The queue's groups (the React screen at `/admin/queue`).** A bundle's queue
is the agent's inbox as `memory_inbox` answers it: the waiting episodes in
groups by likeness, a group between rules — never a card. Its title is the
group's number, its count and its suggestion as a chip with the word
«heuristic» beside it (the suggestion is never a decision: the agent
decides); its episodes are buttons (the number, who remembered it, when, how
long) that open the episode whole in a dialog; its candidates follow best
first, each with its score in the margin and a link into the content browser
carrying the best chunk's heading and an excerpt. Without an embeddings
endpoint the page is mode `time` — the episodes in the order they came, one
list, no candidates — and an alert says so. The head of the screen carries
how many wait and since when (the oldest); one line says the console
consolidates nothing. Under the head stands the funnel — the queue counted
by age and by outcome («The views»). The episode log and the mark bar follow
below it, as they are.

**The board (the React screen at `/admin/board`).** Five columns under a rule each — open, in progress, done, failed, cancelled — never a card grid: a card is a row between rules, **its place in the margin** in tabular figures (the ledger's figure, as the playground's score), the title in the serif, the facts in the monospace; the first ready card of Open carries an ink rule at its left edge and the chip «Next for task_claim». **Keyboard first**: the grip at a card's left edge takes the arrows — up and down reorder the card in its column, left and right take it where a transition exists — and a live region names the column and the place; the pointer drags second, and nothing is animated, so nothing moves under `prefers-reduced-motion`. **A refused move is an alert**, not a silent return: the card's title, the column it stayed in, the server's reason and who holds it until when. «Updated 3 s ago» in place of a pulsing dot; a failed poll is a line with its reason and «Try again». One primary button a view («New task»); cancel and fail ask once in the dialog, reopen and a reorder do not.

**Episode log and the mark bar.** The Episodes zone lists the newest notes
with their place — `waiting` in the consolidation queue, or the outcome
that took them out (`applied`, `noop`, `review`) — and `Cited by`, the
concepts whose `x-capsa-derived-from` names the note, each a link into the
reader. The zone's sub-line says how many still wait. Above the table, when
anything waits, the mark bar is how a person clears junk: a checkbox a
waiting note (Select all waiting for the lot), an outcome with one line of
help, the paths or the task the outcome names, and `Mark selected`, quiet
until a note is ticked. One question per decision: the console's dialog asks
before the mark, and the answer is an alert with the counts. The mark is
`memory_consolidate` through the admin route, audited as `admin:<name>`;
it changes no concept, and the notes stay.

**Segmented control.** Reader / Raw file as two buttons with `aria-pressed`;
the pressed one sits on the accent wash.

**Typed concepts in the catalogue and the reader.** A Task's chip is its
lifecycle in words — `in progress`, `done`, `failed`, `open` (a task stored
without a status reads as open) — with the colour as a second signal only
(done is ok, failed is a danger). The catalogue lists current concepts by
default; its switch, "Include not current: deprecated, and tasks that are
not open", lists the rest, as the API's `include_deprecated` does. In the
reader a task in progress carries a `Lease` fact (how it ends: the server
returns the task to open when the lease runs out) and a skill its `Skill
name`, the address `skill_get` and `skill_put` take. Both are read off the
concept view and its frontmatter; the lease is data since the content browser: `GET …/lease/{path...}` answers who
  holds it, since when and until when — never the token's id.

**Tokens form.** The four scopes as checkboxes in the order `read`,
`write`, `skills`, `admin`, with one line of help: none checked means
read; `skills` writes Skill concepts only, `write` and `admin` do not imply
it and it does not imply `write`.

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
right-hand scale of its own (0–100 %), not on the milliseconds'. A pointer over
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
  stroke, round caps; `ui_test.go` checks that every icon the pages name is
  defined, and that the built page and the bundle carry no style tag, no
  style attribute, no event handler and no script URL.
- A change to `ui/` is followed by `npm run build` there and a commit of
  `static/`; the bundle's hash fails the test otherwise.
- The navigation is by task, not by the API: Search, Browse, Board, Queue,
  Map, Pulse, State, Logs, Tokens — nine sections in `ui/src/shell.jsx`, a
  route each.
  A screen is added there (`SCREENS`); until it is, its section says so and
  links the old page.
- API strings reach the DOM through `textContent` (and the node builder,
  which only creates text nodes); `ui_test.go` guards it. Read fields under
  both key shapes with `pick(obj, 'Path', 'path')`: the API mixes `json`
  tags with Go field names.
- Buttons rank by importance: one primary per view, quiet tertiary actions in
  rows, the loud red only on the confirm inside a destructive dialog.
- Numbers right in tabular figures; text left; light separators. Identifiers
  (slugs) never break; paths break only between segments.
- Every view has loading, empty and error states with a way forward; a
  failed request shows the API's `detail` with its status and a retry.
- One question per decision. An action that already confirmed in the
  console's dialog must not hit the leave guard again.
- Focus: one ring treatment (a 2px ink ring with a 2px gap); dialogs move
  focus in and return it to the trigger or the view heading; a render moves
  focus to the view heading; a contents link moves it to its heading.
- Tables scroll inside their wrapper: every grid item of the viewer has
  `min-width: 0`, so a wide table never widens the page (390px held).

## Checking the page

Headless Chrome, driven over the DevTools protocol (`puppeteer-core` with the
system Chrome, no browser download), twice:

1. **Against a live instance.** `go build` the binary, point it at a scratch
   HelixDB server with an Ollama `bge-m3` endpoint, seed two bundles (one
   with a deprecated concept and an episode) and three tokens (admin, a
   bundle-restricted admin, an agent), then drive the page at
   `http://127.0.0.1:<port>/admin/`: the gate, Browse and its strip, create
   and delete a bundle, the catalogue with the deprecated toggle and the
   prefix filter, the reader and its contents, the editor through a save, a
   real 409 (the concept is changed under the editor through the API), the
   overwrite, a new concept, a refused file, the search in vector mode and
   across bundles, tokens (mint once, revoke), the aggregates, the audit rows
   under `admin:<name>`, the restricted token, sign-out, 1440/768/390 without
   horizontal overflow, dark mode, names on icon buttons, heading levels and
   keyboard navigation. Every check is an assertion; a failure saves a
   screenshot. Result on 2026-12-03: 36 checks, 0 failures; the only console
   messages were the HTTP failures the checks provoke (403, 409, 400).
2. **Against a stub API** (a 60-line Node server serving the same static
   files with canned answers): the states a live instance cannot show on
   demand, namely the full-text fallback, a low-confidence answer, an
   empty answer, a reranked mode, a database that capsa 0.1.0 sealed, a route failing
   with 500 and its retry, a refused write (403), a version conflict resolved
   by loading the stored version, every block the reader knows, a path too
   long for any pane at 390px, and the restricted token. Result: 20 checks,
   0 failures.

3. **The consistency pass of 2026-12-03** (the console made to agree with
   `main`: the `skills` scope, a task's lifecycle, a skill's name). A second
   driver, four widths this time — 1440, 1024, 768, 390 — with JavaScript
   and without: every view without the page scrolling sideways (tables may
   scroll inside their wrapper; anything past the viewport must be inside
   one), the four scopes in the form, the lifecycle labels in the catalogue
   before and after the switch, the reader's facts, the gate's help text;
   and, without JavaScript, the notice rendered first with the gate, the
   sections and no spinner in the accessibility tree, the full-page
   screenshot exactly as wide as the viewport. Result: 72 checks, 0
   failures; the 36-check drive above, run again unchanged on the same
   build: 36, 0. It found the perpetual "Loading" of a page without
   JavaScript (the static placeholder was never removed by anything), the
   notice at the foot of an empty page, and a switch labelled "Include
   deprecated" that was the only way to see a task in progress.

4. **The consolidation pass of 2026-12-03** (the queue in the console:
   the ninth figure, a note's state and cited by, the mark bar, the reader's
   derived-from fact). Headless Chrome against a live instance with a content
   key and a local `bge-m3`: twenty episodes remembered over MCP, the strip
   reading "Episodes waiting 20", twenty rows `waiting`, the bar quiet until
   a note was ticked, its outcome naming what it needs, and episode 17
   marked `noop` through the dialog ("Marked 1 episodes as noop.", the zone
   then counting 19). After an agent's pass over the queue (five drafts,
   three edits, a task; thirteen `applied`, five `noop`, two `review`), the
   same drive read the strip at 0, the zone's outcomes with fifteen rows of
   cited-by links, no bar, and the draft's reader fact "Derived from
   episodes 1, 2, 3". Screenshots at 1440, zero console errors. The drive
   found the bar's actions sitting lower than its other two controls (only
   the outcome had a line of help under it): the help moved to a row of its
   own, and the three controls share a top edge (68, 68, 68).

5. **The React shell (2026-12-05).** Headless Chrome over the **built**
   bundle, served as capsa serves it — the same Content-Security-Policy —
   twice. Against a stub of the login's three routes: 42 checks, 0 failures.
   Without JavaScript one notice; the form first; a wrong password (one
   answer, the focus back on the password); the keyboard order; the shell and
   its seven sections; the route is the URL, `aria-current`, the focus on the
   view's heading, one primary button, the link to the old page; a reload
   keeps the route; an unknown route has a way home; 1440 / 1024 / 768 / 390
   without the page scrolling sideways (the shell and the form); no skipped
   heading, one `h1`, every button named; dark mode and reduced motion; the
   sign-out asks once in the dialog; a 401 on a route returns to the form; no
   console errors beyond the provoked 401s. Against a live instance of the
   login's routes — the login, the password's hash, the cookie and the session
   the product's; the bundle of the shell and the routes of the login were two
   branches that day, joined by a loopback proxy until they are merged — the
   same checks and three more: **45 checks, 0 failures**
   (the cookie is HttpOnly with `Path=/`, the only one, and the script cannot
   read it; a session ended from outside the page makes the page's next
   request return to the form). The drive found the heading taking focus from
   the form's first field (a passive effect after `autoFocus`): fixed in
   `View`.
6. **The search playground (2026-12-05).** The same Chrome over the built
   bundle against a stub of the routes the screen reads (`/me`, `/status`,
   `/bundles`, `/search`, `/queries`): **52 checks, 0 failures**. The route;
   the leg before its first search says what to do; one leg — the head with
   the mode, the reranker and the latency, the source chip with a text
   label, both scores, the text's line break, tabular figures, the model
   that made the hit's vector, «what the agent gets» (the bytes on the
   closed form, the tool's shape inside and none of the explanation's keys,
   the form wraps, a keyboard opens it); two legs — one table each, a hit
   keeping its place in both, a pending vector named; «more like this
   chunk»; the empty answer and what to try next, the fallback, low
   confidence; the history's rows, filter and re-run; the four widths
   without a sideways scroll; dark mode; one `h1`, no skipped heading,
   every button named; no storage, no console error; and the AA contrast
   gate — every text of the screen's main area over its effective
   background, the raw form open, 4.5:1 (3:1 for large text), 93 texts in
   each mode. It found a hidden column header escaping
   the history's scroll wrapper (the page 929 px wide at 768): a visible
   header now. Not run yet: the drive against a live instance.

8. **The board (2026-12-05).** The same Chrome over the built bundle against a
   stub of the routes the screen reads (`/me`, `/bundles`, a bundle's board,
   the move, the reorder, the create and the audit — a stub with a state of
   its own, where a refused move answers 403 with the card, and a stub-only
   route lets «an agent» claim a card while the page is open): **47 checks,
   0 failures**. The bundles; five columns in the order with their counts;
   the cards in the board's order, the first ready card of Open marked; what
   a card waits for by the name; the holder with the session, the harness and
   the machine; the notes' count; the age of the last read. The keyboard: a
   named grip, ArrowRight claims the card (the announce names the column and
   the place, the focus follows the card), a claimed card does not move — an
   alert with the reason and the holder —, ArrowUp and ArrowDown reorder
   within the column. The menu: cancel asks once in the dialog, reopen does
   not; a create sends `task_create`'s body and says where it landed. Kept
   current: an agent's claim moves the card by the feed with one read of the
   board, and no page action wrote a move. The four widths without a sideways
   scroll (at 390 the columns scroll inside their wrapper), dark mode, one
   `h1`, no skipped level, every button named, the targets 24px or more, no
   storage, no console error. It found three defects, fixed: the card's menu
   asked a question nothing rendered, the focus did not follow a moved card,
   and a create's announce named no title. **Not run yet:** the drive against
   a live instance (a login, an agent over `/mcp`), and the AA contrast gate
   on this screen.

9. **The map (2026-12-06).** The same Chrome over the built bundle against a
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
10. **The pulse (2026-12-06).** The same Chrome, the same four widths, over the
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

What the first run found and fixed: the slug column wrapped mid-word; the
strip's chips sat lower than the figures beside them; two sentences of an
empty state ran together without a space; the concept zone widened a 390px
page by 29px (grid items without `min-width: 0`); the contents list kept the
browser's `ol` markers and ran its items together on narrow screens; a link
to a non-markdown file opened a concept that could not exist; and "Load the
stored version" confirmed twice, the second time through the leave guard
that a dismissed dialog turned into a silent no-op. The gate used to validate
a token against `/stats`, which answers 403 to a bundle-restricted admin
token, so such a token could not enter the console at all.

11. **The funnel (2026-12-06).** The same Chrome, the same four widths, over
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

7. **The content browser (2026-12-05).** The same Chrome over the built
   bundle against a stub of the routes the screen reads (`/me`, `/bundles`,
   the catalogue, a concept, its chunks, versions and lease; a write with
   `expected_version` answering 409 as the API does): **53 checks, 0
   failures**. The bundles; the catalogue — the current ones with the
   deprecated left out, «Include not current», the prefix filter asking the
   API, an empty filter with its way out, a sort in place; a concept read —
   the facts, the contents, a nested list, a fenced block with its language,
   a quote, a link to a concept opened in the reader, no level skipped, the
   chunks without their text and their next page, Raw file, the frontmatter
   list; a version beside the current one and restored through the editor's
   path; the editor — a save by Ctrl+S, a real 409 (the concept changed under
   the editor through the API) with its two ways out each asking once, a
   refused write keeping its text, the leave guard dismissed and accepted; a
   new concept, the route following it; a task's lease without the token's
   id, a skill's name; a 404 with a way forward; the four widths without a
   sideways scroll; the AA contrast gate on 132 texts in each mode; one
   `h1`, every button named; no storage, no console error. It found three
   defects, fixed: Ctrl+S was not carried (the browser's Save dialog opened),
   the body was mounted without its contents, and the editor followed a route
   change. **Against a live instance** (the binary of the branch, a
   throwaway engine, a login; the content seeded through the admin API before
   the browser opens): **53 checks, 0 failures** — the login form and the
   sign-in, then the same way: the catalogue, the reader (the chunker's own
   count, every chunk pending without an embeddings endpoint), the versions,
   the restore, the editor's save, a real 409 and its two ways out, a file
   the product refuses, the leave guard, a new concept, a lease the claim
   made, a skill, the four widths, the AA gate on 123 texts in each mode. It
   found one defect the stub hid: the screen read `GET /api/admin/bundles` as
   an envelope, where the route answers the list itself — the bundles screen
   said «No bundle yet» on a live instance; fixed, and the stub answers the
   list too. The old viewer's 36 checks (item 1) are mapped in the report of
   the step that built this screen: the viewer's own are here, the rest —
   the gate, the strip, bundles made and deleted, the search, the tokens,
   the aggregates, the audit, the restricted token, sign-out — are each
   screen's own drive.

## Slop audit (2026-12-03)

- Artifact: settings/admin console. Words, type and palette unchanged from
  the system above; the audit covered the new surfaces.
- Colour: one ink, the states always with a label; no gradient, no glow.
- Typography: the display serif for headings and the reading text, the body
  sans for controls, the mono for data; no face below 12px; links and
  buttons at 13 to 14px.
- Layout: rules and zones, no card grids; the viewer's two panes and the
  hit's score-in-the-margin are the two brief-specific moves; headings sit
  closer to what follows than to what precedes.
- Components: every button has hover, active, focus and disabled; the
  segmented control has a pressed state; forms keep their text on error;
  tables left text, right tabular figures.
- Motion: the alert's 150ms fade and the spinner only; nothing else moves.
- Dark mode: the same tokens as before, verified on Browse and the reader.
- Accessibility gate: AA contrast on both modes, computed over every
  text/background pair of the tokens (the closest: the warning chip's text on
  its wash, 5.0:1) and the non-text pairs (a control's edge against its
  surface, 3.2:1 or better). The gate failed twice before the fix: the
  warning text sat at 4.43:1 on its wash, and the strong border, the line
  every input is drawn with, was at 2.5:1 in light mode and 1.8:1 in dark.
  Both tokens moved (warning L 0.55 to 0.52; border-strong L 0.70 to 0.60
  and, in dark, 0.42 to 0.56). One focus ring, every icon-only button named,
  no skipped heading level, every target 24px or more, nothing conveyed by
  colour alone.
