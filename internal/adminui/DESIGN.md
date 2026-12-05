# capsa admin workspace

The maintainer of a self-hosted instance needs to answer three questions quickly. What has been indexed? What is waiting? Which bundle or agent made the change? The overview answers from the installation’s own status and audit endpoints. Opening a document, running a search and granting access each have their own screen.

![The workspace overview showing fixture data](workspace-preview.png)

The screenshot uses two example bundles and three audit events.

## Layout

The navigation groups reading and search under Workspace, tasks and episodes under Operations, and installation-wide controls under Administration. The title bar names the current section and host. A button discloses the same navigation on narrow screens. The account and classic console link stay together.

The index panel pairs the indexed count with its denominator. The four illustrated index sheets are a decorative identity shared with the sign-in screen. The percentage and progress element are the data. An empty index has its own state. An unavailable API response offers a retry. Recent activity and indexing load independently.

## Type and colour

System sans-serif carries screen titles, controls and table labels. Identifiers, paths and tabular measurements use monospace. Long-form concept text uses a serif reading face. Violet identifies actions and the active destination. Dark plum and pale yellow distinguish the index panel. The dark palette follows the operating system. Status, scope and destructive actions have text labels.

The main content has a bounded reading width. Tables scroll inside their own containers. Filters retain labels on narrow screens. Native dialogs keep focus inside the action and return it to the trigger on dismissal. The page honours reduced motion.

## Screens

| Screen | Work |
| --- | --- |
| Overview | Inspect installation-wide indexing, jump into a bundle, open the audit log or the waiting queue. |
| Browse | Find, create and delete bundles. Read, create and edit a concept, inspect chunks, compare versions and resolve a save conflict. Deleting a bundle requires typing its slug. |
| Search | Run word and vector searches, read scores, open a hit at its chunk and rerun a logged query. |
| Task board | Select a bundle, follow blocking dependencies and lease holders, create a task and page through its queue. The columns describe stored task status. |
| Episode queue | Inspect grouped waiting episodes and candidate concepts, read the episode log and mark an outcome. |
| Instance state | Read process health, indexing, memory and query statistics. |
| Logs | Inspect audit details and query history. Filters apply to the selected number of recent rows. |
| Access tokens | Issue a scoped token, optionally select bundles, copy the secret when issued and confirm a revocation. |

## Access and delivery

On the bearer-only server, the sign-in form checks an admin token against the bundle listing. A forbidden status read identifies bundle-restricted access. The credential lives in page memory and is cleared on sign-out, session expiry or reload. Only Browse and Search are shown to a restricted token. On deployments that provide session endpoints, the existing username/password and same-origin cookie flow is used. The classic token console has its own route and session rules.

The UI sources are in `ui/`. The production build in `static/` ships inside the Go binary. Its fingerprint uses LF source bytes on all platforms. JavaScript and CSS are same-origin assets. Data from the API is rendered as text. For the backend and embedding boundary see [ui.go](ui.go) and [the handler tests](ui_test.go).

## Verification

On 2026-12-06 the release bundle was driven in Chromium with isolated HTTP fixtures for the API. Checks covered the two sign-in modes, restricted access, opening and saving a concept, search-to-chunk navigation, task and bundle creation, episode marking, logs, token issuance and revocation, error retry and keyboard focus. Nine screens were checked at 390 and 1440 pixels in both colour schemes.

## Earlier verification

The following runs describe the versions and dates on which they were performed.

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
   change. **Not driven yet: a live instance** (a server, a login), and the
   old viewer's 36 checks are not mapped onto this screen — the next run's.
