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

**The page as it was before** — one page without a framework, behind a token
pasted into the browser tab — is removed with its mount, `/admin/legacy/`:
every section of it has a screen above. A bookmark of it opens the application.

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
zone's sub-line. On `/state` the nine are search, chunks indexed of all,
episodes waiting, content, bundles, concepts, chunks pending, tokens and
capsa's memory, each with its age; the indexing a row a bundle is asked on a
mount and on a refresh alone, never on the poll.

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
consolidates nothing. The episode log and the mark bar follow below it, as
they are.

**The board (the React screen at `/admin/board`).** Five columns under a rule each — open, in progress, done, failed, cancelled — never a card grid: a card is a row between rules, **its place in the margin** in tabular figures (the ledger's figure, as the playground's score), the title in the serif, the facts in the monospace; the first ready card of Open carries an ink rule at its left edge and the chip «Next for task_claim». **Keyboard first**: the grip at a card's left edge takes the arrows — up and down reorder the card in its column, left and right take it where a transition exists — and a live region names the column and the place; the pointer drags second, and nothing is animated, so nothing moves under `prefers-reduced-motion`. **A refused move is an alert**, not a silent return: the card's title, the column it stayed in, the server's reason and who holds it until when. «Updated 3 s ago» in place of a pulsing dot; a failed poll is a line with its reason and «Try again». One primary button a view («New task»); cancel and fail ask once in the dialog, reopen and a reorder do not. **The card's editor** is the menu's first item: a dialog that reads the task when it opens — the title first in the focus — and saves what it shows; a refusal keeps what was typed in the form and says why, with the holder's name when the card is another's to write.

**Tokens and bundles (the React screen at `/admin/tokens`, 2026-12-06).** Two tables under one
heading, and the two forms on the side. The tokens: a row a token — the name, the prefix, the
scopes as chips in the form's order (each carrying the tools it opens; the API keeps them
sorted by name), the bundles or «all», created, **last used**
(the time and its age, «never» when no request carried it), active or revoked — and the revoke
behind the dialog: one question, the safe answer focused. The minting form is the old page's,
carried as it was (DESIGN.md, "Tokens form"). **The minted token is one dialog that cannot be
opened again**: the plaintext is a prop of that dialog alone and is dropped when it closes — a
read-only field that takes the focus when the dialog opens, the token selected whole (a copy
is one keystroke, and no button that ends the only showing of it sits under Enter), a copy,
the line that it is shown once; no storage
of the browser sees a token or a session id. The bundles: the slug (a link into the content
browser), the title, the concepts, chunks indexed of all, the episodes waiting, created — a
bundle is made on the side and deleted behind the dialog, which says how many concepts, chunks
and waiting episodes go with it; one line names the import's way (the files are the portable
copy). The bundles' slugs are what the minting form offers, and the tokens' bundles are shown
by slug: the API names a bundle by its id, and the screen reads the slug off `/bundles`.

**The logs (the React screen at `/admin/logs`).** Three lists under a rule each, a table apiece — never a card grid: the change feed, the audit rows, the query log. The feed's line is the **live line** («updated N s ago» — never a pulsing dot) beside the **Live switch**; off, nothing is asked and the line says so. The filters are selects above a list (kind, bundle, actor; tool, mode) and a line of help that names what is shown and what the log keeps no filter for. The audit's `detail` is an openable `details` under the row — identifiers in the monospace, never a body. A row's way forward is a link in its own cell: the path in the feed, «Run again» in the query log (the playground, by the row's number). Refresh and «Older searches» are quiet buttons; a list has no primary button — nothing here writes.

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

## Rules for changes

- No inline script or style: the Content-Security-Policy has no
  `unsafe-inline`. Icons are `ui/src/icons.jsx`: one 16px grid, one 1.5px
  stroke, round caps; `ui_test.go` checks that every icon the pages name is
  defined, and that the built page and the bundle carry no style tag, no
  style attribute, no event handler and no script URL.
- A change to `ui/` is followed by `npm run build` there and a commit of
  `static/`; the bundle's hash fails the test otherwise.
- The navigation is by task, not by the API: Search, Browse, Board, Queue,
  State, Logs, Tokens — seven sections in `ui/src/shell.jsx`, a route each.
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
   and a create's announce named no title. **Against a live instance
   (2026-12-06: a login, four tasks with a dependency created through the
   admin API, an agent over `/mcp`): 52 checks, 0 failures.** The first card
   moved to In progress by the keyboard — a claim by the session, the audit
   row naming the session as the card does —; an agent claimed the second
   while the page was open and the poll moved it with one read of the board;
   the agent's card moved back answered 403: an alert naming the card and the
   holder, the card where it was; the first completed and the blocked card
   became ready and came to the front; a reorder, a cancel that asked once, a
   reopen that did not — each audited; the four widths, dark mode, and **the
   AA contrast gate on 45 texts in each mode**. The gate found one defect,
   fixed: the grip's dots were 3.9:1 in light and 3.3:1 in dark
   (`--color-border-strong` — a control's edge, not a text's ink); they are
   in the muted ink now. **The card's editor (2026-12-06), in the live
   drive: 64 checks, 0 failures** — «Edit» is the menu's first item; the
   form opens with the task as it is stored and the title in the focus; the
   save is audited `concept.edit` and the form reads back what was saved,
   the status and the dependencies untouched; the agent's card answered 403
   with the holder named, what was typed kept in the form, nothing written;
   an edit made through the API while the page was open moved the card by
   the poll with one read of the board. **The newest note on the card
   (2026-12-06), in the live drive: 67 checks, 0 failures** — the count line
   names when the newest was left; the note's text is on the card as it is
   stored, and a card without a note carries none; a second note left through
   the API while the page was open showed by the poll with one read of the
   board — the count and the newest, not the older. The AA gate: 51 texts in
   each mode. Not built yet: the poll's move to the change feed's own route.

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

9. **The consolidation queue (2026-12-06).** The same Chrome over the built
   bundle against a **live instance** (the binary of the branch, a throwaway
   engine, a login, and a stub of an embeddings endpoint — a hashed bag of
   words, 64 wide, no model and no network; five concepts seeded through the
   admin API and five episodes remembered over `/mcp` by an agent's token
   before the browser opens; a second process, the stub as its provider,
   started after the seed, the page read once two reads answer the same):
   **36 checks, 0 failures**. The head — the installation's count over every
   bundle, each bundle a way to its queue, the line that the console
   consolidates nothing. A bundle's queue in vector mode: four groups (two
   episodes in one), every waiting episode once with its number, actor, time
   and size, four suggestions as a chip with «heuristic» beside each, three
   candidates a group — in the first of them the first marked «best», each
   with its score, a heading, an excerpt and a link into the reader. An episode opened whole in
   the dialog (its number, who remembered it, its text; one dialog, named by
   its title) and closed; a candidate opening the reader. The mark: it asks
   once; a mark naming nothing is refused with 400, said in the dialog that
   stays, and the episode is kept waiting; one episode marked `noop` through
   the dialog («Marked 1 episode as noop.», the count one fewer, the log
   `noop`, the groups without it). A bundle where nothing waits; the same
   queue on the process without a provider — by time, one list, no
   candidate, no suggestion, the reason. 1440 / 1024 / 768 / 390 without a
   sideways scroll; the AA contrast gate on 151 texts in each mode; one
   `h1`, no skipped level, every button named; no storage, no console error
   beyond the provoked 400. Never on the page: the agent's token, a vector;
   and after the drive the marker of the seeded texts — an episode's, a
   concept's — was counted in the two processes' logs: 0. It found no defect
   of the screen. **One thing the page carries, to know:** the API gives a
   path one score, its best over the page's groups, so where a concept is
   near two groups a later group shows it with the other's number — the
   scores rose in 2 of the 4 groups; the order is each group's own, the
   number is not.


10. **The state (2026-12-06).** The same Chrome over the built bundle against a
   live instance — a throwaway in-memory engine, capsa on loopback, no
   embeddings endpoint, a user for the login; two bundles and three concepts
   seeded through the admin API, two tokens: **29 checks, 0 failures**. The
   strip's nine figures in the order (search, chunks indexed of all, episodes
   waiting, content, bundles, concepts, chunks pending, tokens, memory), each
   read against the route's own answer; the «Issue:» lines for a missing
   embeddings endpoint and for a pending backlog; the age on every figure and
   no pulsing dot; the indexing a row a bundle. What is asked: over 6.5 s the
   poll sent `/status` bare and `/healthz` twice and the rows and `/stats` not
   once; a refresh asks each once more. The four widths without a sideways
   scroll, dark mode, one `h1`, no skipped level, every button named, the
   targets 24px or more, the AA contrast gate (54 texts in each mode). The
   engine stopped under the page: the next poll is a status with its retry,
   and the last nine figures stay. At the routes: a bundle-restricted bearer is
   refused `/status` whole (403) and reads its one bundle on `/bundles`.
   **Not run:** the «chunks of another model» line after a model switch (it
   needs an embeddings endpoint and a graph that outlives a restart), an
   episodes backlog, the pause of the poll in a hidden tab, the page without
   JavaScript.

11. **Tokens and bundles (2026-12-06).** The same Chrome over the built bundle against a
    live instance — a throwaway in-memory engine, capsa on loopback, no
    embeddings endpoint, a user for the login; three bundles, one concept and
    two tokens seeded through the admin API, and a search made with one of them
    over `/mcp`: **41 checks, 0 failures**. The scopes as chips in the form's order and
    the bundle by its slug; last used with its age after the search and «never»
    for the idle token; the counts against the route's own answer. The mint
    with the four scopes and a bundle restriction: the dialog, the copy, both
    storages of the browser empty, the closed dialog gone from the page and no
    control to open it again; a refresh after the mint asks each route once
    more. The revoke kept, refused once (the drive answers the first request
    403) with its reason and its retry, then done — `/mcp` refuses the token. A
    bundle made, a slug taken (409), deleted behind the dialog, and a delete
    the page cannot do (the row went behind its back: 404) refused with its
    reason. One `h1`, no skipped level, every button named, the targets 24px
    or more, the four widths without a sideways scroll, the AA contrast gate
    (94 texts in each mode), no console error. The copy: this Chrome refuses
    its clipboard to the page, the page says so and the token stays selected
    whole; with the write replaced, the copy hands the clipboard the token
    and the page says «Copied.»
    **The drive found three defects**, all fixed. The API keeps a token's
    scopes sorted by name and the table showed them so, not in the form's
    order. The dialog of a minted token left its focus to the browser's first
    focusable rule, a dead `autoFocus` on its close button — the field takes
    the focus now, the token selected whole. And the hidden header of the
    Actions column, positioned absolutely, escaped its table's clipping
    wrap: the page scrolled sideways at every width (1447 px at 1440, 907 at
    390) — the wrap is its containing block now.
    **Not run:** a 400 on a delete (no route answers it — the refused delete is
    a real 404), and a copy a browser writes (a headless Chrome refuses the
    write: the text is checked with the write replaced, and the refusal's
    sentence with the real one).

12. **The logs (2026-12-06).** The same Chrome over the built bundle against a
   stub of the routes the screen reads (`/me`, `/bundles`, `/changes`,
   `/audit`, `/queries`, `/queries/{id}`, `/status` and the search the
   playground asks — a stub with a state of its own, where a stub-only write
   adds a change and a stub-only switch makes `/changes` answer 500): **43
   checks, 0 failures**. The first page is two requests (the baseline, then
   the rows before the head); the feed newest first, a row's link to the
   reader or to the board; the filters by kind and by actor; an empty feed;
   a write seen in the feed within two polls (5 s) and the audit read again
   once; Live off asks nothing in 6.5 s and on polls again; a 500 with its
   line, its reason and its retry, the rows staying under it; the audit's
   token row the feed does not show and a detail opened as text; the query
   log filtered by an encoded mode and by a tool; a row re-run by its number
   in the playground — the hit rendered, which is how a missing import
   showed; the four widths without a sideways scroll, dark mode, one `h1`,
   no skipped level, every button named, the targets 24px or more, no
   storage, no console error. It found two defects, fixed: the query log's
   filters vanished while a page was read, and the Live switch was a 16px
   target. The bundle's own guards found a third: a component a page used
   and never imported (`Link` in the playground — the first hit's render
   threw), pinned by `TestEveryJsxComponentIsBound` over every page's
   sources. The drive against a **live instance** (the same stand as the
   queue's: a throwaway engine, the binary without a provider, a login): **36
   checks, 0 failures**. The first page is two reads of the feed, one of the
   audit, one of the query log; a write over `/mcp` is in the feed within two
   polls (4.5 s) with the audit read again once; the filters by kind, by
   actor and by bundle on live rows (a bundle without a write: the empty
   state, the baseline and one bound); a row opens the reader; Live off asks
   nothing in 6.5 s and on polls again; the query log filtered by tool on the
   route; a row re-run by its number, the text on the page and in no address;
   a restricted admin token reads the feed (every row of its bundle) and is
   refused the audit and the query log (403); the four widths, dark mode, the
   AA gate on 208 texts in each mode, one `h1`, no skipped level, every
   button named, the controls 24px or more, no storage, no console error; the
   markers of a body and of a query counted in capsa's log after it: 0 and 0.
   Two findings, not defects of the screen: the store's `token.create` row
   carries the scopes and the bundles and **no name** — a person cannot tell
   which token a row is about; and the row's link and the detail's summary
   are text 15–16px high in a row of 32–39px — the gate counts the controls,
   and the spacing is WCAG 2.5.8's exception. The measures are in
   `docs/design.md` (the logs' paragraph).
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
