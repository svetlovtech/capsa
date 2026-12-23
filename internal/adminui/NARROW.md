# The narrow screen — the audit of every screen at 390 px

Read on `main` `e1e1d34c` on 2026-12-22, by reading alone: the JSX of each screen, its
stylesheet and the shared pieces. No browser, no drive, no measurement ran; a figure
stands here only where DESIGN.md names it, with its day. A finding says what a rule does
at 390 CSS px — the fourth width of DESIGN.md's drives — never a width estimated.

The counts, by `git grep -o` over `internal/adminui/ui/src`: 45 `.jsx`, 30 `.css`;
36 `<table` in 18 files, 37 `table-wrap`, 40 `<Dialog` in 14 files; 50 `@media`, 33 of
them by `max-width`; **10 stylesheets carry no `@media` at all** — `api.css`,
`eval.css`, `inspect.css`, `journal.css`, `logs.css`, `notifications.css`,
`plugins.css`, `review.css`, `tokens.css`, `trash.css`.

## 1. The checklist

Ten checks, every one asked of every screen at a viewport 390 CSS px wide, in an
administrator's view and in a user's (the rail by the role, `access.js`):
Files, Reads and Eval are an administrator's alone (`DESIGN.md`, «The navigation»).

1. **The page does not scroll sideways.** A wide thing sits in a wrapper
   (`overflow-x: auto`), a grid's wide track is `minmax(0, 1fr)`, an input has
   `min-width: 0`.
2. **A table** sits in a wrapper, its first column sticky, a cell at its least
   width — or it is cards under 760 (Users, Hygiene, the Board's table, Duplicates).
3. **A long identifier, a path, a stamp, a token's prefix:** `overflow-wrap:
   anywhere`, or an ellipsis with the whole in `title`; never `nowrap` on a cell
   that can grow.
4. **A target:** `--target-min` at least (24px, `styles.css:58`), and 44px where
   `workspace.css:97-105` gives it — the rail's links, a dialog's buttons, the
   primary of a form.
5. **The top bar under 760** (`workspace.css:88-91`, `styles.css:955-962`): the
   location, the Bell, Find and the release's news on one row.
6. **The switcher's links wrap** (`switcher.css:2-4`; its type shrinks at 420,
   `:28-30`) — Memory's ten.
7. **A grid of figures and cards:** the reason wraps under its number
   (`DESIGN.md`, the figure's rule).
8. **A dialog:** its width bounded by the viewport, its actions wrap, the safe
   button whole.
9. **A stage and a canvas** (Map, Replay, the sky): the stage's height, its legend
   and its card at 390 (`map.css:594-598`, the gallery `:826-836`).
10. **A form:** a native select cannot wrap — a row of its own (`DESIGN.md`,
    «The narrow screen»).

What the shared pieces give every screen: the wrapper scrolls and the first
column is sticky (`styles.css:1267-1292`); a cell's least width is four characters
and its padding (`:1357-1360`), small under 760 (`:1371-1379`); a head never wraps
(`:1322-1326`); the dialog is `min(440px, calc(100% - 32px))` with its actions in a
wrapping flex row (`:819-826`, `:844-850`) and its buttons 44px under 760
(`workspace.css:105`); `.panes` is one column under 960 (`styles.css:874-878`);
`.filters` and `.fields-row` wrap (`styles.css:1239-1243`, `:1035-1038`); the
reranker's select stands on a row of its own under 760 (`:1065-1069`); the rail is
one control under 760 and its links 44px (`styles.css:881-937`, `workspace.css:97`).

## 2. The table of the screens

Twenty-seven rows: the 22 screens, the shell, the login, the palette, the Bell and
the 404. «Narrow rule» is the screen's own rule in force at 390, or «none» where its
stylesheet has none. Primitives: T a table (in a wrapper unless said), D a dialog,
S a select, G a grid of figures or cards, † a stage.

| # | Screen | Route | Component | Primitives | Narrow rule | Who sees it |
|---|---|---|---|---|---|---|
| 1 | Today | `/` | `home.jsx`, `home-widgets.jsx` | G; no T, D, S | `home.css:99`, `:103`, `:107`, `:119` | everyone |
| 2 | Search | `/search` | `search.jsx`, `misses.jsx`, `inspect.jsx` | S ×3 (`search.jsx:386`, `:395`, `:442`); G | `styles.css:1065`, `:1383`; `misses.css:284` | everyone |
| 3 | Catalogue | `/browse`, `/browse/<slug>/…` | `browse.jsx`, `reader.jsx`, `gallery.jsx` | T ×2 (`:378-379`, `:1226-1227`), D ×6, S ×3, G | `browse.css:880`, `:887`, `:891`; `styles.css:874` | everyone |
| 4 | Graph | `/map`, `/map/<slug>` | `map.jsx`, `gallery.jsx` | T ×1 in `.map-list-wrap` (`map.jsx:1634-1635`), S ×2 (`:260`, `:1561`), G, † (`:439`) | `map.css:594`, `:644`, `:826`, `:832` | everyone |
| 5 | Tree | `/tree`, `/tree/<slug>` | `tree.jsx` | T ×1 (`:200-201`) | `tree.css:162`, `:165`, `:169` | everyone |
| 6 | Hygiene | `/hygiene`, `/hygiene/<slug>`, `…/duplicates` | `hygiene.jsx`, `hygiene-duplicates.jsx` | T ×4 in `hyg-cards` (`:203-204`, `:283-284`, `:328-329`, `:501-502`), T ×1 (`hygiene-duplicates.jsx:231-232`), D ×2, S ×1, G | `hygiene.css:172-250`; `duplicates.css:47-90` | everyone |
| 7 | Bases | `/base`, `/base/<slug>` | `base.jsx` | T ×3 (`:504-505`, `:567-568`, `:646-647`), D ×7, S ×3, G | **none** of its own | everyone |
| 8 | Review | `/review`, `/review/<slug>` | `review.jsx` | T ×1 in `hyg-cards` (`:210-211`), D ×1, S ×1, G | `hygiene.css:172`; `curator.css:110` | everyone |
| 9 | Trash | `/trash`, `/trash/<slug>` | `trash.jsx` | lists; no T, D, S | **none** | everyone |
| 10 | Files | `/files`, `/files/<slug>` | `files.jsx` | D ×3, S ×3, G; no T | `files.css:156`, `:161` | an administrator's alone |
| 11 | Reads | `/reads` | `reads.jsx` | T ×1 (`:150-151`), G | **none** (`reads.css:135` is print) | an administrator's alone |
| 12 | Eval | `/eval` | `eval.jsx`, `eval-cases.jsx` | T ×1 (`eval.jsx:129-130`), D ×1, S ×3 (`eval-cases.jsx:126`, `:146`, `:236`), G | **none** | an administrator's alone |
| 13 | Tasks | `/board` | `board.jsx`, `board-table.jsx` | T ×1 (`board-table.jsx:168-169`), D ×5, S ×2, G | `board.css:613`, `:620`; `board-table.css:282-383` | everyone, while the tasks plugin is on |
| 14 | The feed | `/logs` | `logs.jsx` | T ×3 (`:310-311`, `:641-642`, `:684-685`), S ×5, G | **none** | everyone |
| 15 | Pulse | `/pulse` | `pulse.jsx` | T ×8 (`:458-459`, `:639-640`, `:797-798`, `:1077-1078`, `:1149-1150`, `:1186-1187`, `:1254-1255`, `:1297-1298`), S ×1, G | `pulse.css:301`, `:466` | everyone |
| 16 | Replay | `/replay` | `replay.jsx`, `replay-ask.jsx`, `replay-export.jsx` | T ×2 (`replay.jsx:541-542`, `:1824-1825`), S ×2, G, † (`:647`, `:1766-1797`) | `replay.css:394` | everyone |
| 17 | Journal | `/journal` | `journal.jsx` | T ×1 (`:307-308`), S ×3 (`:270`, `:278`, `:289`), G | **none** | everyone |
| 18 | State | `/state` | `state.jsx`, `usage.jsx` | T ×2 (`state.jsx:331-332`, `:368-369`), T ×1 (`usage.jsx:55-56`), S ×1, G | **none** of its own | an administrator's alone |
| 19 | Tokens | `/tokens` | `tokens.jsx` | T ×2 (`:503-504`, `:748-749`), D ×6, G | **none** | an administrator's alone |
| 20 | Users | `/users` | `users.jsx` | T ×1 in `table-users` (`:461-462`), D ×5, S ×1 | `users.css:12-93` | an administrator's alone |
| 21 | Plugins | `/plugins` | `plugins.jsx` | G; no T, D, S | **none** | an administrator's alone |
| 22 | API | `/api` | `api.jsx` | D ×1 (`:175`); the playground; no T, S | **none** of its own | an administrator's alone |
| 23 | the shell | every route | `shell.jsx` | the rail, the top bar (`:284-303`), D ×1 (`:312`) | `styles.css:881-971`; `workspace.css:88-105`, `:107-113` | everyone |
| 24 | the login | the `Gate` of `app.jsx` | `login.jsx` | a form; no T, D, S | `styles.css:740-743` | a session without one |
| 25 | the palette | every route | `palette.jsx` | D ×1 (`:264`) | `palette.css:138-150` | everyone |
| 26 | the Bell | every route of its sessions | `notifications.jsx` | D ×1 (`:142`) | **none** of its own; the dialog's `styles.css:819-850` | a session whose rail names its three screens (`shell.jsx:294`) |
| 27 | the 404 | an unknown route | `shell.jsx:106-115` | a `View`, a link; no T, D, S | **none** | everyone |

## 3. The findings

`MOB1-n | screen | route | file:line | check | what is wrong at 390 | severity | the fix, not made`.
Four severities: **cut** — a thing out of reach; **wide** — the page or a pane
scrolls sideways; **small** — a target under the floor, a text clipped; **rough** —
it works and reads badly. The price DESIGN.md names is quoted with its day.

| ID | Screen | Route | Where | Check | What is wrong at 390 | Severity | The fix, not made |
|---|---|---|---|---|---|---|---|
| MOB1-1 | Tokens | `/tokens` | `tokens.jsx:504-517` | 2 | Nine columns; the ninth is Actions (a hidden name, `:515-517`), the last of a table that scrolls inside its wrapper past the sticky Name. DESIGN.md names the price: 617px of columns against a wrapper of 544 at 820, cut by 73px (measured 2026-12-07); at 390 the actions are reached by the wrapper's scroll alone. | cut | The actions before the columns, sticky at the right; or cards under 760 as `users.css`. |
| MOB1-2 | Tokens | `/tokens` | `tokens.jsx:749-764` | 2 | The bundles table: seven columns, the seventh Actions (`:762-764`) — the same shape. | cut | The same. |
| MOB1-3 | Tokens | `/tokens` | `tokens.jsx:526`, `:569`, `:575`, `:584`, `:772`, `:782`, `:790`, `:793`; `styles.css:219-222` | 3 | `.nowrap` on cells that can grow: a token's name is the sticky first column and never breaks, so a long one widens the cover over the wrapper. | rough | An ellipsis with the whole in `title`, or `overflow-wrap: anywhere` on the name alone. |
| MOB1-4 | Tokens | `/tokens` | `tokens.css:43-46` | 3 | `.manifest-pairs-button` never wraps: a long label widens its column. | rough | Let the label wrap under 760. |
| MOB1-5 | Tokens | `/tokens` | `tokens.jsx:590`, `:594`; `styles.css:1233-1236` | 4 | The row's actions are `.btn-sm`, 24px: at the floor, under the 44px the phone's other actions take (`workspace.css:97-105`). | rough | `min-height: 44px` on a table's `.btn-sm` under 760. |
| MOB1-6 | The feed | `/logs` | `logs.jsx:311-321` | 2 | The searches table has eight columns and its last, Again (`:321`), is the action: at 390 it stands past the sticky When, reached by the wrapper's scroll alone. | cut | The action among the first columns; or cards under 760. |
| MOB1-7 | The feed | `/logs` | `logs.jsx:123`, `:178`, `:327`; `styles.css:219-222` | 3 | `.nowrap` on the When cells: a stamp that never breaks widens the sticky first column. | rough | The stamp on two lines — the day, then the time — under 760. |
| MOB1-8 | The feed | `/logs` | `logs.jsx:685-693`; `styles.css:1322-1326` | 2 | The changes table: six columns whose heads never wrap, the Path at its twelve characters (`logs.css:61-64`) behind the sticky `#`. | rough | The path first and sticky; `#` in the path's line. |
| MOB1-9 | Bases | `/base/<slug>` | `base.jsx:504-540` | 2 | The members table is a plain `.table`: five columns, the fifth Changes — every action (`:534`, `:539`). Users left this shape for cards because a cut put its actions out of reach (`DESIGN.md`, 2026-12-12); this table was not. | cut | Cards under 760 as `users.css`; or the actions first. |
| MOB1-10 | Bases | `/base/<slug>` | `base.jsx:534`, `:539`; `styles.css:1233-1236` | 4 | The actions are `.btn-sm`, 24px, beside the 44px of the phone's other actions. | rough | As MOB1-5. |
| MOB1-11 | Bases | `/base/<slug>` | `base.jsx:567-575`; `styles.css:1322-1326` | 2 | The tokens table: five columns of names and stamps whose heads never wrap, Last used the last; no rule of the screen's own under 760. | rough | The stamps on two lines under 760; For under the name. |
| MOB1-12 | Journal | `/journal` | `journal.jsx:308-317`; `styles.css:1322-1326` | 2 | Seven columns whose heads never wrap; `journal.css` carries no `@media`, so the table scrolls inside its wrapper with nothing stacked. | rough | The base under the kind and ms in the outcome's line, under 760. |
| MOB1-13 | Journal | `/journal` | `journal.css:96-103` | 3 | `.journal-seg` never wraps and scrolls inside its own box: a segment wider than its cell puts a scrollbar inside the table's scroll. | rough | Let a long segment break anywhere, the whole in `title`. |
| MOB1-14 | Journal | `/journal` | `journal.jsx:89`; `styles.css:219-222` | 3 | `.nowrap` on the When cell of the sticky first column. | rough | As MOB1-7. |
| MOB1-15 | Graph | `/map/<slug>` | `map.jsx:1634-1635`; `map.css:522-524` | 2 | The list under «Read it as a list» is a table with no `table` class in a wrapper of its own: the sticky rule and the cell's floor name `.table` alone (`styles.css:1287-1299`, `:1357-1360`), so the Path scrolls away with its title and no edge says more is to the right. | rough | The `table` class and the `table-wrap` wrapper. |
| MOB1-16 | Reads | `/reads` | `reads.jsx:150-151` | 2 | `.reads-table` in a wrapper, with no `table` class: no sticky first column, no cell's floor; `reads.css` carries print alone. | rough | The `table` class. |
| MOB1-17 | Eval | `/eval` | `eval.jsx:129-130` | 2 | `.eval-table` with no `table` class: not sticky, no floor; `eval.css` carries no `@media`. | rough | The `table` class. |
| MOB1-18 | Eval | `/eval` | `eval.css:141-147` | 3 | `.eval-seg` never wraps and scrolls inside its own box, as MOB1-13. | rough | As MOB1-13. |
| MOB1-19 | Trash | `/trash/<slug>` | `trash.css:92-97` | 3 | `.trash-seg` never wraps and scrolls inside its own box: a scroll inside the row. | rough | As MOB1-13. |
| MOB1-20 | Plugins | `/plugins` | `plugins.css:17`, `:58-71` | 1 | The row is `minmax(0, 1fr) auto` and the switch a pill that never wraps (`:71`): a long word widens the `auto` track and the summary's track narrows to nothing; no `@media` in the file. | rough | The switch on a row of its own under 760. |
| MOB1-21 | Replay | `/replay` | `replay.jsx:526`, `:570`, `:573`; `styles.css:219-222` | 3 | `.nowrap` cells in the walks table, the first column sticky. | rough | As MOB1-3. |
| MOB1-22 | the shell | every route | `styles.css:409-413`, `:925`; `workspace.css:90` | 5 | The top bar is a flex row with no `flex-wrap`; under 760 the release's news is shown in it (`.bar-news`, `display: block`) beside the location, the Bell and Find. `.bar-news` has neither `min-width: 0` nor `overflow-wrap`, so its longest word cannot shrink and a long item stands the row past the viewport. | wide | `flex-wrap: wrap` on `.topbar` under 760, or `min-width: 0` and an ellipsis on `.bar-news`. |
| MOB1-23 | the 404 | an unknown route | `shell.jsx:109-111`; `styles.css:219-222`, `:456-462` | 1 | The route stands in `<code>`, which never breaks (`.nowrap, code`), inside a `.lede` with no `overflow-wrap`: a long unknown route stands past the main and the page scrolls sideways. | wide | `overflow-wrap: anywhere` on the 404's `code`, or the route in `.mono` alone. |
| MOB1-24 | State | `/state` | `state.jsx:369-376`; `styles.css:1322-1326` | 2 | The tools table: five columns whose heads never wrap — «Avg latency, ms», «Avg results» set their columns' width; no rule of the screen's own under 760. | rough | Let a head wrap under 760, or cards as Hygiene's. |

Twenty-four findings: 4 `cut`, 2 `wide`, 0 `small`, 18 `rough`. Thirteen rows carry
them; fourteen have none — Today, Search, Catalogue, Tree, Hygiene, Review, Files,
Tasks, Pulse, Users, API, the login, the palette, the Bell — held by the rules §2 names.

## 4. The five by the audit's weight

A screen's weight is the sum of its findings' — `cut` 4, `wide` 3, `small` 2,
`rough` 1 — and a tie goes to the screen with more primitives under «none».

| Rank | Screen | Weight | Findings |
|---|---|---|---|
| 1 | Tokens (`/tokens`) | 11 | MOB1-1, -2 (`cut`), -3, -4, -5 |
| 2 | The feed (`/logs`) | 6 | MOB1-6 (`cut`), -7, -8 |
| 3 | Bases (`/base/<slug>`) | 5 | MOB1-9 (`cut`), -10, -11 |
| 4 | Journal (`/journal`) | 3 | MOB1-12, -13, -14 — four primitives under «none» |
| 5 | the shell (every route) | 3 | MOB1-22 (`wide`) |

The tie at 3 among Journal, the shell and the 404 (MOB1-23, `wide`) is broken by
Journal's primitives under «none»; the shell and the 404 have none each, and the
shell is named for standing on every route. The sixth is Eval (`/eval`, 2).

They are the order of the fix steps: one pull request a finding or a screen,
written from the finding's last column, 100–500 lines, with a CHANGELOG line and
`look.test.mjs` pinned when a file of `ui/` changes. A fix moves its line out of
§3 and grows «The narrow screen» of DESIGN.md with its figure and its day.
