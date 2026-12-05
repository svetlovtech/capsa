# DESIGN.md: the capsa landing page

The design system of `site/` in one place. `style.css` is its projection; when
they drift, this file wins. The admin console (`internal/adminui/DESIGN.md`)
is the sibling: the same words and ink, drawn for a tool instead of a page.
Journal entry 011 records the decisions of the redesign of 2026-12-03.

## Context (from discovery)

- Artifact type: landing page, the technical / developer-tool variant, with
  the product embedded as running figures (motion as demonstration). Show
  the product, not adjectives; code and real values; honest performance claims.
- Positioning: technical, self-hosted, plain. Audience: developers who give an
  AI agent a memory, a fleet of agents sharing one knowledge base, and
  self-hosters who want one binary and one database. Primary action: get
  capsa (the GitHub repository, the install command).
- Adjectives and their visual moves:
  - plain (new, the direction of 2026-12-03 evening): the plaintext mode is
    the main path, and the page's first screen says what the product does for
    an agent, and capsa stores plaintext (the only path since journal 020);
    the last plate shows a concept as the graph holds it and what protects it.
  - consolidating (new): the queue as a ledger that fills, a station at a
    time; every number a real pass produced.
  - precise: hairline rules, tabular monospace figures, a 2px radius, a strict
    two-column register grid.
  - demonstrated: every claim runs as a sequence the eye can follow: a pass
    walks its stations, a query travels, a lease drains. Motion
    is a diagram that moves, never decoration.
  - measured: the benchmark as bars and as a table with its caveat, the
    fallback priced as it is, numbers from a run where others put adjectives.
  - self-hosted: a three-node boundary drawn with rules, nothing cloud-shaped.
  - unsealed (the last plate): the register with every property open — the
    title, the description, the whole file, the vector — and two notes under
    it: the server's boundary, and the absence of a key.
- Aesthetic essence: ledger, ink, queue.
- Single-minded proposition: the agent remembers, capsa proposes, the agent
  decides, and the knowledge is found again, on your own HelixDB.
- The direction (journal 018 and 019): the owner's words of 2026-12-03,
  "let's maybe not encrypt, then full-text search over the content is
  available too". Until the evening of 2026-12-03 sealing was a secondary
  feature, a choice, off by default, one plate; then the option itself was
  removed (journal 020): no sealing, no choice, no key. His standing rule: no language is named as the product's scope
  anywhere.
- Archetype: Sage.
- References: admire the console's own "ink ledger" (same words, same ink);
  an archival register (rules and columns, a wax seal on what is closed); a
  transit map for the retrieval path (a line, stations, a closed station);
  Stripe's docs (the product in the hero, as code). Avoid the purple-gradient
  AI landing, monospace-everything (it hurts long copy), and the cream page
  with an italic-serif hero.
- Mode: light and dark, dark designed as a sibling. Density: balanced, airy
  between sections.
- Constraints: static, no build step; GitHub Pages uploads `site/` as it is
  (`.github/workflows/pages.yml`); fonts self-hosted as woff2 under `fonts/`;
  no external request of any kind; no inline style and no executable inline
  script (the JSON-LD block is data); WCAG 2.2 AA; readable to 360px (checked
  to 320); Open Graph, Twitter card and JSON-LD; an OG image rendered from
  `og.html` with its `og.css`.
- A correction from the owner on 2026-12-03: he read the product as if
  encryption were mandatory; that evening he removed the option (journal
  020). Wherever the page first mentions storage it says, in one visible
  sentence, that capsa stores plaintext and that there is no key and no
  setting for one.
- Candidates of the first pass (2026-12-03 morning): (1) the seam: the first
  screen split by a wax rule between the agent's plaintext and the database's
  ciphertext; (2) a headline that seals itself and opens on hover: rejected,
  touch devices have no hover; (3) a terminal ledger in monospace throughout:
  rejected (journal 006). (1) was built, and the evening's direction moved it
  to the last plate.
- Candidates of the second pass (0.2.0): (1) the loop: the hero runs one
  consolidation pass as a ledger beside the pitch, and the queue plate shows
  the pass in its detail; (2) a search in the hero, the query travelling both
  lanes: rejected, the retrieval plate already shows it and the pass is what
  is new; (3) the queue plate as the first screen: rejected, twenty episodes
  are too much to read before the pitch. (1) was built.

## Aesthetic

- Direction: "Ledger, drawn": the register with a motion layer that only ever
  draws a sequence the text also states.
- Defining trait: a register, not cards. Every section is a ledger row: the
  heading in the left column, the content in the right, a hairline between
  rows. Rules group; nothing is boxed except the figures that are literally
  data (the pass, the plates, the terminal).
- Signature move: the pass as a ledger. The hero's right column is the
  consolidation pass of 2026-12-03 as five stations on a line, each with the
  number the run produced, and it plays once on load: remember, inbox, the
  agent decides, consolidate, search; the last number is zero model calls by
  capsa. The queue plate is the same pass in detail. The last plate holds
  the register of the first pass again, every property open.

## Typography

- Display: Source Serif 4 (variable, opsz 20 to 60, wght 400 to 700), from
  Google Fonts (Adobe), SIL Open Font License 1.1;
  `fonts/SourceSerif4-latin.woff2`, 93 KB. The serif carries the headings and
  the h1 at display sizes; `font-optical-sizing` gives the hero the display
  cut automatically.
- Body: Source Sans 3 (variable, wght 200 to 900; used at 400 and 600), same
  licence; `fonts/SourceSans3-latin-cyrillic.woff2`, 63 KB.
- Mono: the system mono stack, as in the console.
- The licence of both families in one file: `fonts/OFL.txt`, linked from the
  footer and credited in the head of `style.css`.
- Scale: ratio 1.25 (major third) over a 17px base: 14, 17, 21, 26, 33, 41;
  the h1 is fluid, `clamp(2rem, 1.3rem + 2.6vw, 3rem)`, two sentences, the
  second in weight 400 and the muted ink.
- Weights: 400 and 600. Measure: 66ch for prose, 46ch for the lede. Tracking:
  -0.015em on the h1, -0.01em on h2 and h3. No italics: the faces are
  shipped without one, and nothing on the page needs one.

## Color

- Strategy: paper and ink for 60 percent, one pine ink for 30 (links, rules,
  the primary button, focus), sealing wax for 10 (the caution marks: the rail's dot, a chip on what sees plaintext, an error's verdict — never a seal). The
  hues are the console's: a cool paper tinted toward 220, an ink toward 230,
  pine at 180, wax at 27. Far from the indigo default; the wax is the one warm
  note and it means something. New in this pass: an amber for the linter's
  warnings, always beside the word "warning" and a round marker.
- Palette (light, OKLCH with the hex fallback that ships first in the CSS):

| role | OKLCH | hex |
|---|---|---|
| bg | `oklch(0.98 0.004 220)` | `#f6f9fa` |
| surface | `oklch(0.955 0.005 220)` | `#edf1f2` |
| raised | `oklch(1 0 0)` | `#ffffff` |
| fg | `oklch(0.22 0.015 230)` | `#131c20` |
| muted | `oklch(0.47 0.015 230)` | `#535d62` |
| border | `oklch(0.86 0.01 230)` | `#cbd2d6` |
| border-strong | `oklch(0.60 0.012 230)` | `#798286` |
| accent (pine) | `oklch(0.46 0.085 180)` | `#00675a` |
| accent-fg | `oklch(0.99 0.003 180)` | `#fafcfc` |
| accent-soft | `oklch(0.93 0.03 180)` | `#d3efe8` |
| wax (seal) | `oklch(0.52 0.19 27)` | `#be2323` |
| wax-soft | `oklch(0.95 0.035 27)` | `#ffe6e2` |
| warn | `oklch(0.50 0.11 75)` | `#8a5a00` |
| term (the dark register) | `oklch(0.22 0.02 180)` | `#101e1b` |

- Semantic states: the chip for the default model reuses accent-soft (a label
  carries the meaning); the refused verdict reuses wax with its word; the
  lint markers are a square (error), a circle (warning) and a diamond (info),
  each with the path coloured the same way and the verdict spelling the
  counts out. Nothing is conveyed by colour alone.
- Dark overrides: bg `oklch(0.19 0.014 220)`, surface 0.23, raised 0.27,
  fg `oklch(0.93 0.01 220)`, muted 0.73, border 0.31, border-strong 0.56,
  accent `oklch(0.80 0.085 180)` with a dark accent-fg, wax `oklch(0.72 0.14 27)`,
  warn `oklch(0.80 0.11 80)`, the dark register at `oklch(0.16 0.018 180)`.

## Spacing, radius, shadow

- Spacing base 8px: 8, 16, 24, 32, 48, 64, 96. Tight within a group (8 between
  a label and its figure), generous between sections (96 above the hairline,
  96 between plates).
- Radius: 2px for controls and chips, 8px for the figures, a pill for chips.
- Shadow approach: the defined edge. No shadows anywhere; a 1px border is the
  enclosure, and the section hairline does the grouping.

## Layout and composition

- Grid: the register. Sections are two columns, 4fr and 8fr with a 48px
  gutter, inside a 76rem wrap; the two sections that hold a wide table
  (tools, proof) take the whole wrap with the heading above. The wrap went
  from 72rem to 76rem for the plates.
- The hero: `7fr / 5fr`, a 48px gutter, no seam. The h1 spans the top in two
  voices (the claim in 600, the second sentence in 400 and the muted ink);
  the left side is the lede, the install line, the actions and "for whom",
  its two groups at the top and bottom on wide screens; the right side is
  the pass. Since 2026-12-05 the h1 and the lede are the README's words, the
  install line is `go install …@main`, and the note under it says the status
  of the latest release; the pass is the service agent's of 2026-12-03, on the
  store before HelixDB, and its foot says so.
- The plates, beside the sticky rail, in this order: search by meaning and
  by words; the queue; work an agent can run (the race, the feed); plain
  markdown; plaintext, and what protects it. The last plate holds the register of
  the first pass as the graph holds it — every property open, the vector with
  the model that made it — and under it two notes: what stands between it and
  the world (the server's boundary) and what there is none of (no key, no
  setting). No demonstration plays in it: there is nothing to seal, so there is
  nothing to replay.
- Signature layout move: the five plates beside a sticky rail. The rail
  (13rem) lists them and marks the one in view with a wax dot
  (`aria-current`); the plates keep the figure wide. From 70rem the rail
  becomes a row of chips above the plates.
- The queue plate: a list of seven rows (episodes 4–20; the run's first
  cluster is not quoted), each a group of episodes (their ids,
  their text as the service agent's run wrote them, trimmed with "…" — a note
  written in another language is left out of the quote, never translated), the
  agent's call under it, the write's path, status and version, and the
  outcome chip at the right. A cluster example from `docs/mcp.md` §6b sits
  above, the mark and the feed under; two columns of prose close it. On a
  phone each row stacks.
- Density: airy between sections, medium within. Scanning: Z across the hero,
  then the rail as a table of contents the reader follows down.
- Responsive: from 60rem everything is one column and the seam is not drawn;
  the retrieval line keeps its nodes without names, the stations stack; the
  race and the feed stack their workers over the task; from 30rem the
  register stacks its labels over its values. Verified at 1440, 1024, 768,
  390, 360 and 320 without horizontal overflow, in both themes.

## The tools table

- Twenty rows in the house order of `internal/mcp/server.go` (which is the
  order of `docs/mcp.md` §6): memory_search, get, list, changes, edit, put,
  deprecate, remember; memory_inbox and memory_consolidate (the
  `consolidate` group); `okf_lint`; task_list, claim, create, update;
  skill_list, get, put, deprecate; `memory_whoami` last. Every parameter is
  the contract's: `expected_version` with its three states on `memory_put`,
  `fields[]` on search and list, `derived_from[]`, `files[]` and `file` with
  `sha256`, `memory_changes` with its baseline at the head, the inbox's two
  forms. The filter is by group: memory 9, consolidate 2, lint 1, tasks 4,
  skills 4.
- A cell's text comes from the contract, not from memory: `task_claim`
  renews a task the token holds; `task_update` takes an `action`;
  `expected_version` is on `skill_put`, `memory_edit`, `memory_put` and
  `memory_deprecate`; a word is matched whole, with no prefix.

## Components and states

- Buttons ranked by importance: primary filled in pine (GitHub), secondary
  outlined (the five-minute path), quiet small (Copy, Replay, Skip typing,
  36px). Hover darkens or lightens within the same hue, active moves 1px
  down, focus is the ring, disabled is 0.55 opacity. Links are 14px or
  larger and underlined at a 1px thickness.
- Tabs: three install ways as `role="tablist"`; the selected tab sits on a
  2px pine underline; arrow keys cycle, Home and End jump; without JavaScript
  every panel shows, stacked, because the page ships without `hidden` and the
  script adds it.
- Group filter over the tools: six `chip-btn`s with `aria-pressed` (all,
  memory, consolidate, lint, tasks, skills); hidden in the markup and shown by
  the script, so without it all 20 rows show.
- Tools table: hovering or focusing a row fills its 2px pine rule
  (`scaleY`) and tints the tool name; the information is the same without
  the hover. Text left, figures right in tabular numerals, light separators.
- Copy buttons: the label changes to "Copied" in place for 1.8s (no toast),
  with a `select`-and-copy fallback where the clipboard is unavailable.
- Badges: shields-shaped links drawn in HTML (key on the surface, value on
  the accent), each to the URL the README's image badge points at. No
  external image.
- Disclosures: native `details` for the seven questions, the client entries
  and every figure's "in words"; 44px summaries, a pine plus that becomes a
  minus.
- Focus ring: a 2px pine ring with a 2px gap, as in the console.

## Motion

- Contract: the final state is the markup. `app.js` adds `html.motion` only
  when `prefers-reduced-motion` is not set, arms a figure only while it is
  still below the viewport, and moves one attribute, `data-step`. CSS does
  the rest, with transform and opacity (background and border colours fade
  on the statuses and the buttons; nothing animates a layout property).
  Every sequence ends within seven seconds, has a Replay button, and is
  also stated in words in a `<details>`. Nothing loops, nothing blinks.
- Durations: 150ms for controls, 400ms for a fade, 600 to 700ms for a
  travel, 900ms for a bar; `--ease-out: cubic-bezier(0.23, 1, 0.32, 1)`,
  `--ease-in-out: cubic-bezier(0.77, 0, 0.175, 1)`; linear for the lease
  draining and the crossfades.
- The sequences (all opacity unless said):
  1. The loop (0 to 5), on load: the five stations of the pass light one
     after another, their dots filling; the line with the run's totals fades
     in last.
  2. The path (0 to 6): a dot walks the line (`translateX` of a full-width
     carrier, in sixths), each node fills and each panel wakes as it passes;
     the lane (the fallback on words, the optional branch, the absent LLM)
     fades in after the scan; the answer last.
  3. The queue (0 to 7): the cluster example, then the drafts' calls and
     writes, the edits', the review row (the refusal in wax), the noop row,
     the outcome chips and the mark, the feed.
  4. Round trip (0 to 4): the import arrow, the export arrow, then the
     linter prints its lines four at a time and the verdict.
  5. The race (0 to 6): two runners leave the workers and meet at the task
     (measured offsets); one lands, the lease bar fills; it drains over
     1.6 s (`scaleX`, linear); the janitor's line appears, the task returns
     to open; the second worker claims and completes it.
  6. The feed (0 to 6): a write crosses to the memory, the version turns to
     2, the feed's line prints, the second agent's read crosses back, the
     third agent's stale edit crosses, is struck through and refused, then
     it reads the feed and catches up.
  7. The bars (0 to 3): each of the three arms grows from the left
     (`scaleX`).
  8. The terminal: a blank copy of the text is laid over the invisible full
     text (which keeps the height, so nothing shifts); commands type at
     7 ms a character, prompts first, comments and outputs print at once.
     Skip completes it at once and removes the copy.
- Reduced motion: nothing is armed; every `transition` and `animation` is
  none; the figures and the terminal show their markup.

## Iconography

- One mark: the capsa scroll-case (a circle, three vertical lines), 1.5px
  stroke, round caps, in the wordmark, the favicon (`favicon.svg`, the mark
  on a pine ground so it reads in a dark or light tab) and the apple touch
  icon (180px, rendered from it). The plus and minus of the disclosures are
  text, set in the mono. The lint markers are three plain shapes. No other
  icons; no emoji.

## Imagery and illustration

- Mode: product visuals, no photography and no illustration. Everything that
  looks like a picture on the page is made of the product's own data: a
  consolidation pass, a search's intermediate scores, a lint report, an
  event log, a node of the graph.
- Three runs on the store before HelixDB, named where their values appear
  (the page writes the date and the store beside each):
  1. The service agent's consolidation pass by hand (2026-12-03; bge-m3 on a
     local Ollama; a sealed scratch database; the smoke bundle as `harbor`;
     `a scratch directory`, its `tally.tsv`, `episodes.txt`,
     `writes/` and the console's screenshots): twenty episodes, twenty-four
     calls, 22,829 bytes read and 4,555 written, five drafts, three section
     edits (`concepts/deploys` v1 to v2, `concepts/telemetry-pipeline` v1 to
     v3), one task, thirteen applied, two review, five noop, no model call by
     capsa. The page quotes these and re-ran nothing.
  2. The scratch run of the morning (2026-12-03; a throwaway key, discarded;
     bge-m3; `testdata/smoke`): the cosines and key-term boosts of the search
     plate, whose caption says when and on what store. The last plate shows
     a node in the clear today; nothing sealed is quoted.
  3. The scratch run of the evening (2026-12-03; main@9faf096; no key; bge-m3;
     `testdata/smoke`; database dropped, token deleted): the search answer
     with its titles (2,351 bytes; 288 with `fields`). The terminal's outputs
     are of 2026-12-05: every command ran against a scratch server of
     HelixDB v0.0.21, built from `main`, on a host with no embeddings
     endpoint; the keys and their order are the tool's, and the import's
     `pending_chunks` and `embedded` are what an endpoint gives (the run
     printed 3 and 0).
- The benchmark: the product's three arms on the graph, from
  `docs/eval/helixdb.md` (2026-12-05), as three bars and a table with R@1,
  R@3, R@5, R@10, MRR@10 and the p50 through the product: the word search
  59 %, the vectors 80 %, with `rerank-3-lite` 90 % at R@5. The bars and the
  rows of the store before HelixDB (`models_strict.md`, `fts_neutral.md`,
  2026-12-03) left the page; one sentence keeps their R@5, dated. Under the
  table, what a search costs, in three lines from the README.
- Avoid: stock people, gradient blobs, isometric servers, hand-drawn mascots,
  decorative grid backgrounds. The page has no texture beyond its rules.

## Dark mode

- Base `oklch(0.19 0.014 220)`, off-white `oklch(0.93 0.01 220)` text,
  elevation by lightness (surface 0.23, raised 0.27), borders lighter than
  the surface, the accent a lighter and less saturated pine with a dark
  foreground, the wax lighter too. The dark register stays the darkest surface
  in both themes (it is a different surface, not an inversion of the page).
  No transition on the scheme change.

## Accessibility

- Contrast: 45 text/background pairs of both modes computed against WCAG
  AA with `contrast.mjs` over the OKLCH tokens, all passing. The closest
  text pairs are the wax text on its wash (5.1:1 light, 5.7:1 dark), the
  pine on its chip (5.6:1 light; the queue's `applied`), the amber on its
  wash (5.4:1 light, 7.5:1 dark; `review`) and the muted ink on the surface
  (6.0:1 light). The strong border used as a control's edge is 3.7:1 against
  the page and 3.9:1 against the raised surface in light, 4.0:1 and 3.2:1 in
  dark, above the 3:1 non-text minimum. The dark block's muted text is 8.7:1
  (light mode) and 9.1:1 (dark); its green numbers 12.5:1.
- Every animated demonstration is also a text: the ordered list in its
  `<details>`, and the event log of the race and the feed is always visible.
  Decorative runners, nodes and the line are `aria-hidden`; the figures are
  `role="group"` with their caption as the name.
- Motion: `prefers-reduced-motion` leaves the page at its markup; nothing
  blinks or loops; the terminal's cursor is a steady block, and it is
  removed when the typing ends.
- Keyboard: fully operable; the tabs follow the arrow-key convention; the
  disclosures are native. Targets: 24px minimum, 44px for the buttons, the
  tabs and the summaries; standalone links are 24px tall (inline links in a
  sentence are exempt). Colour never carries a meaning alone.
- Landmarks and names: one h1, no skipped heading level, two labelled navs,
  a skip link to `#main`, a name on every control, no duplicate ids.

## Tokens (source of truth)

Plain CSS custom properties in `style.css`: hex values first, then the same
names in OKLCH inside `@supports (color: oklch(0 0 0))`, and the dark set
under `prefers-color-scheme`. The table above is the light palette.

- Adapter: plain CSS, no framework, no build step.

## The method (headless)

`drive-site.mjs` (puppeteer-core over Chrome, served under a sub-path,
`/capsa/`, the way Pages serves it) checks: build (no script errors, every
request same-origin, the committed woff2 files); layout shift under 0.005
while the hero plays; every demonstration observed through `data-step` from
0 while playing to its final step at rest, and its final frame by computed
style; Replay from 0 to the end; the group filter and the house order of the
twenty tools; the truth of every `enc1:` string against the morning run's
values, of the lint verdict, of the benchmark table (its three rows from
  `helixdb.md`), of the rule
that no two languages are named, and of four sentences the page must carry
(capsa calls no model; human-reviewed; encrypted backups; whole words);
one h1, headings in order, landmarks, names, no duplicate ids,
targets; the tabs; Skip on the terminal and the copy of the whole path;
every link (anchors, relative files on disk, external links answered); the
meta tags and `og.png` at 1200×630; no horizontal overflow at six widths in
both themes; the page without JavaScript; reduced motion. A stack-based
check of the HTML nesting (`nest.py`) runs beside it. `contrast.mjs`
computes the token pairs.

The run of 2026-12-03 for 0.2.0: 26 checks, 25 passed. The one that did not
is the external link check, and only for files the tree has and GitHub's
`main` does not yet (`docs/releases.md`,
`skills/capsa-consolidate/SKILL.md`, `docs/eval/fts_neutral.md`,
`docs/journal/README.md`): they resolve with the push. Every other external
link answered 200. Lighthouse 13.5.0, desktop preset, against a local server:
performance 100, accessibility 100, best practices 100, SEO 100 (FCP 0.3 s,
LCP 0.6 s, TBT 0 ms, CLS 0). Its mobile emulation: performance 95,
accessibility 100, best practices 100, SEO 100 (FCP 1.8 s, LCP 2.7 s,
TBT 100 ms, CLS 0). The CSS and the script are not minified on purpose: the
brief asked for files one can read in one sitting. The page as loaded is
about 330 KB with both fonts.

One finding of that run: a station dimmed to 35 % while the pass plays fails
contrast (3.0:1 and 2.2:1), and Lighthouse audits the first screen while the
sequence runs. The pass now moves between two states that each pass (the
muted ink with a hollow dot, the light ink with a filled dot and a green
number); nothing on the page is dimmed below 4.5:1 at any step.

**The pass of 2026-12-05, the page on HelixDB.** `drive-site.mjs`,
`contrast.mjs` and `nest.py` are not in the tree, so this pass was checked
otherwise, in the light scheme: a stack check of the nesting with Python's
parser (no open element, no misplaced end tag, no duplicate id, one h1, no
skipped level); no inline script and no inline style (`grep -c -E
'<script>|style=' site/index.html` is 0); `scripts/doc-links.py` green; and
in headless Chrome, the page in an iframe of each width, the document's
`scrollWidth` equal to it at 320, 360, 390, 768, 1024 and 1440 px, nothing
unclipped past the edge. One render was read by eye, the hero at 1440. No
colour and no type changed, so the contrast figures above stand; the new
text reuses the ink of the notes.

The screenshots for the owner are viewport slices stitched afterwards: a
whole-page capture of a page this tall renders circles where the page has
dots, and an element capture resizes the viewport and re-evaluates every
media query. In those captures the rail is made static so it appears once.

Defects the first renders of this pass found: an assembler that dropped the
Twitter tags and put the boundary diagram above its heading (a skipped level);
a lane class that did not land, so the fallback box sat under two columns;
an outcome chip stretched to its row's height.

## Slop audit (2026-12-03, the 0.2.0 pass)

- Result: pass after the fixes the first headless run found (a skipped
  heading level, dropped meta tags, a lane class that did not land).
- Color: one ink and one wax, an amber where the queue says "review" or the
  linter "warning"; no gradient, no glow, no indigo; the cool paper, not a
  cream by reflex.
- Typography: Source Serif 4 over Source Sans 3, a 1.25 ratio, nothing under
  13px; the h1 at 3rem in two voices; no kicker chips above headings; no
  numbered section markers (the rail's list has no numbers; the ten lines are
  a list the README numbers too).
- Layout: the hero is two columns, the pitch and the pass; the plates sit
  beside a sticky rail; no card grid, no bento, no nested cards; the only
  bordered boxes are the figures, the terminal and the code. Bare-structure
  check (`divergence.md` §6): stripped of its skin the page is "split hero,
  rail plus five wide figures, a terminal, a tools table, a benchmark, ten
  lines, questions", which is not "hero, three cards, logos, tabs, CTA".
- Layout defects checked on the render: no horizontal overflow at six widths
  in both themes; no text under a sticky bar (the rail is sticky only on wide
  screens, in its own column); headings sit closer to their content than to
  the preceding block; long commands wrap instead of clipping.
- Visual detail: no side-tab accents, no shadow stacked on a border, radius
  at most 8px, no glass, no stripes, no mascot.
- Motion: nine sequences, each a diagram of something the page also states;
  transform and opacity only, with colour fades on statuses; reduced motion
  and no JavaScript both leave the page complete; nothing loops or blinks;
  the sections do not animate.
- Components: hover, active, focus on the buttons; the tabs have a selected
  state and keyboard support; the filter has a pressed state; labels are
  visible text.
- Dark mode: near-black, off-white, lighter accent, borders lighter than the
  surface; the dark block is the same in both themes; verified by screenshot.
- Accessibility gate: contrast both modes, focus ring present, keyboard path,
  target sizes, names on controls, headings in order, landmarks.
- Signature: the pass as a ledger, in the hero, the queue plate and the OG
  image.
- Copy: no em-dash rhythm (the page uses none), no buzzwords, no "Not a
  feature. A platform." cadence; every claim carries a number, a value or a
  link; no language named as the scope; the fallback called a floor.
- Headless run: 26 checks, 25 passed; the twenty-sixth waits for four files
  to reach GitHub.

## Changelog

- 2026-12-05 (the product on HelixDB): the hero in the README's words, with
  `go install …@main` and the status of the latest release; the proof rebuilt
  on the graph's three arms (`docs/eval/helixdb.md`): three bars, a table
  with R@1 to R@10 and MRR@10, and what a search costs in three lines; the
  quick start's three ways give the build today (Docker Compose, the `edge`
  image, `go install`), and the terminal's outputs were captured on HelixDB
  v0.0.21; every plate says when and on what store; the security model has
  its ten lines; the sealing-era rules of `style.css` and their colour are
  gone; a second doctype and the half of a tag before the terminal, both
  on the page since the port, are removed. The card (`og.html`, `og.png`)
  was rendered again: its h1 is the page's, and its pass names the store.

- 2026-12-03 (0.2.0): the plaintext mode is the main path. The hero is the
  pitch and one consolidation pass as a ledger; the queue plate shows the
  pass (episodes, clusters as suggestions, the agent's writes, a draft and a
  task for a verified concept, the marks, the feed); the sealed row moved to
  the last plate; the search plate gained the fallback lane, and the bars and
  the table price it at 24 % against 91 and 93; twenty tools in five groups
  with a group filter; the terminal in the plaintext mode with
  `token create --client` and `config export`; the security model states the
  two positions; the OG image re-rendered for the pitch.

- 2026-12-03 (second pass): the redesign. The seam hero that seals its row on
  load; four plates beside a sticky rail and a fifth figure under the tasks
  (the feed and the version check); the typed terminal; the bars; the scope
  filter; the badges as text; the motion contract (final state in the
  markup, one step attribute); the wrap at 76rem; the warnings' amber; the
  licence in one file. The quick start's thirteen unclosed `pre` fixed.
  Sealing said to be a choice in the hero, the first plate and the questions
  (the owner's reading of 2026-12-03). The boundary diagram kept, under the
  security model. The tools table at eighteen rows per `docs/mcp.md`, the
  scope filter, the badges as text, no inline style (`og.css`).
- 2026-12-03: the page rebuilt on this system from the single-file version;
  self-hosted Source Serif 4 and Source Sans 3, the register layout, the
  sealed-row hero, the boundary diagram, tabs, the OG image rendered from
  `og.html`, and a dark mode designed as a sibling.
