# DESIGN.md: the capsa landing page

The design system of `site/` in one place. `style.css` is its projection; when
they drift, this file wins. The admin console (`internal/adminui/DESIGN.md`)
is the sibling: the same words and ink, drawn for a tool instead of a page.
Journal entry 011 records the decisions of the redesign of 2026-12-03.

## Context (from discovery)

- Artifact type: landing page, the technical / developer-tool variant, with
  the product embedded as running figures (motion as demonstration). Show
  the product, not adjectives; code and real values; honest performance claims.
- Positioning: technical, self-hosted, security-first. Audience: developers who
  give an AI agent a memory, a fleet of agents sharing one knowledge base, and
  self-hosters who care where the text goes. Primary action: get capsa (the
  GitHub repository, the install command).
- Adjectives and their visual moves:
  - sealed: a sealing-wax red that marks sealed things only, and nothing else;
    the sealed form `enc1:<key-id>:<base64>` shown as the database holds it,
    and the `sealed` stamp that lands on a value as it is sealed.
  - precise: hairline rules, tabular monospace figures, a 2px radius, a strict
    two-column register grid.
  - demonstrated (new): every claim runs as a sequence the eye can follow: a
    value seals, a query travels, a copy is refused, a lease drains. Motion
    is a diagram that moves, never decoration.
  - measured: the benchmark as bars and as a table with its caveat, numbers
    from the run where others put adjectives.
  - self-hosted: a three-node boundary drawn with rules, nothing cloud-shaped.
- Aesthetic essence: ledger, ink, seal, drawn.
- Single-minded proposition: the database holds ciphertext; the agent reads
  plaintext; capsa is the seam between them, holding the key.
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
  encryption were mandatory. It is a choice, off by default. Wherever the
  page first shows sealing, it says so in one visible sentence, with the two
  commands and the order that turns it off (decrypt first, remove the key
  second).
- Candidates of this pass: (1) the seam: the first screen split by a wax rule
  between the agent's plaintext and the database's ciphertext, with the
  differentiators as wide figures beside a sticky index; (2) a headline that
  seals itself and opens on hover, the cursor as the key: rejected, touch
  devices have no hover and the first screen must be readable to everyone;
  (3) a terminal ledger in monospace throughout: rejected before (journal
  006), hard on long copy. (1) was built.

## Aesthetic

- Direction: "Ledger, drawn": the register of 2026-12-03 with a motion layer
  that only ever draws a sequence the text also states.
- Defining trait: a register, not cards. Every section is a ledger row: the
  heading in the left column, the content in the right, a hairline between
  rows. Rules group; nothing is boxed except the figures that are literally
  data (the sealed row, the four plates, the terminal).
- Signature move: the seam. The hero is split by a 1px wax rule labelled
  "capsa holds the key": the plaintext world on the left, the row as
  PostgreSQL holds it on the right. The rule draws itself on load and the
  three content values seal in sequence, each with a stamp. The same
  grammar (plaintext on one side, `enc1:` on the other) returns in the first
  plate, where a copied ciphertext is refused.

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
  the h1 is fluid, `clamp(2.125rem, 1.4rem + 3vw, 3.5rem)`, two sentences on
  two lines, the second in weight 400 and the muted ink.
- Weights: 400 and 600. Measure: 66ch for prose, 46ch for the lede. Tracking:
  -0.015em on the h1, -0.01em on h2 and h3. No italics: the faces are
  shipped without one, and nothing on the page needs one.

## Color

- Strategy: paper and ink for 60 percent, one pine ink for 30 (links, rules,
  the primary button, focus), sealing wax for 10 (sealed things only). The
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
| term (the sealed block) | `oklch(0.22 0.02 180)` | `#101e1b` |

- Semantic states: the chip for the default model reuses accent-soft (a label
  carries the meaning); the refused verdict reuses wax with its word; the
  lint markers are a square (error), a circle (warning) and a diamond (info),
  each with the path coloured the same way and the verdict spelling the
  counts out. Nothing is conveyed by colour alone.
- Dark overrides: bg `oklch(0.19 0.014 220)`, surface 0.23, raised 0.27,
  fg `oklch(0.93 0.01 220)`, muted 0.73, border 0.31, border-strong 0.56,
  accent `oklch(0.80 0.085 180)` with a dark accent-fg, wax `oklch(0.72 0.14 27)`,
  warn `oklch(0.80 0.11 80)`, the sealed block at `oklch(0.16 0.018 180)`.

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
- The hero: `7fr / 1px / 5fr`. The h1 spans the top; below it the seam is the
  middle column, the agent's side (lede, install, actions, "for whom") on
  the left, the register on the right. The seam carries a vertical label.
  On wide screens the left side's two groups sit at its top and bottom, so
  the column ends with the register.
- Under the sealed row, the choice: the same value as the database holds it
  without a key (`title: Harbor Lighthouse`, the default) and with one
  (`enc1:38c2a197:…`), then `capsa encrypt --yes` and the order that turns
  sealing off. The first plate opens with the same sentence and the
  questions answer "Is encryption mandatory?" with no.
- Signature layout move: the four plates beside a sticky rail. The rail
  (13rem) lists the four choices and marks the one in view with a wax dot
  (`aria-current`); the plates keep the figure wide. From 70rem the rail
  becomes a row of chips above the plates.
- Density: airy between sections, medium within. Scanning: Z across the hero,
  then the rail as a table of contents the reader follows down.
- Responsive: from 60rem everything is one column and the seam is not drawn;
  the retrieval line keeps its nodes without names, the stations stack; the
  race and the feed stack their workers over the task; from 30rem the
  register stacks its labels over its values. Verified at 1440, 1024, 768,
  390, 360 and 320 without horizontal overflow, in both themes.

## The tools table

- Eighteen rows, in the order of `docs/mcp.md` §6: the memory tools
  (search, get, list, put, edit, changes, remember, deprecate, whoami),
  `okf_lint`, the four task tools and the four skill tools. Parameters are
  the contract's names; `memory_changes` and `memory_edit` are the two that
  register when the service has `Changes` and `EditConcept` (its §9), so the
  page is published after them. The filter counts: read 9, write 7, skills 2.
- A cell's text comes from the contract, not from memory: `task_claim`
  renews a task the token holds; `task_update` takes an `action`;
  `expected_version` is on `skill_put` and `memory_edit`, not yet on
  `memory_put` and `memory_deprecate`.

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
- Scope filter over the tools: four `chip-btn`s with `aria-pressed`; hidden
  in the markup and shown by the script, so without it all 18 rows show.
- Tools table: hovering or focusing a row fills its 2px pine rule
  (`scaleY`) and tints the tool name; the information is the same without
  the hover. Text left, figures right in tabular numerals, light separators.
- Copy buttons: the label changes to "Copied" in place for 1.8s (no toast),
  with a `select`-and-copy fallback where the clipboard is unavailable.
- Badges: shields-shaped links drawn in HTML (key on the surface, value on
  the accent), each to the URL the README's image badge points at. No
  external image.
- Disclosures: native `details` for the six questions, the client entries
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
- The sequences:
  1. The hero (steps 0 to 4): the seam draws top to bottom (`scaleY`), then
     title, description and content seal in turn: a cover holding the
     plaintext slides right (`translateX(101%)`) off the ciphertext beneath,
     its leading edge a 2px wax head, and the stamp fades in.
  2. Bound (0 to 4): a copy of the lighthouse ciphertext travels from its row
     to the deploys row (`translate` to a measured offset), the row's own
     value dims, the verdict stamps in, the copy fades and the row returns.
  3. The path (0 to 6): a dot walks the line (`translateX` of a full-width
     carrier, in sixths), each node fills and each panel wakes as it passes;
     the optional branch and the absent box fade in after the scan; the
     answer last.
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
  7. The bars (0 to 4): each bar grows from the left (`scaleX`).
  8. The terminal: a blank copy of the text is laid over the invisible full
     text (which keeps the height, so nothing shifts); commands type at
     7 ms a character, prompts first, comments and outputs print at once.
     Skip completes it at once and removes the copy.
- Reduced motion: nothing is armed; every `transition` and `animation` is
  none; the figures and the terminal show their markup.
- The hero's sealed row: before, during and after
  (`site-shots/seal-frame-0.png`, `-1`, `-3`).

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
  database row, a search's intermediate scores, a lint report, an event log.
- Rules: show real values (the sealed values, the cosines, the key-term
  boosts and the query log are from the scratch run of 2026-12-03, below),
  label what is open and what is sealed, and let the dark block be the one
  dark surface in light mode.
- The scratch run: a database on the test server (PostgreSQL 16.16, pgvector
  0.8.7), `capsa keygen`, the key in a chmod 600 file, `capsa doctor --fix`,
  `capsa import --dir testdata/smoke --slug smoke` with `bge-m3` on a local
  Ollama, two searches, `capsa export` (the three concepts back byte for
  byte, `index.md` regenerated), then the key file deleted and the database
  dropped. Key id `38c2a197`; the page says the key exists nowhere.
- Avoid: stock people, gradient blobs, isometric servers, hand-drawn mascots,
  decorative grid backgrounds. The page has no texture beyond its rules.

## Dark mode

- Base `oklch(0.19 0.014 220)`, off-white `oklch(0.93 0.01 220)` text,
  elevation by lightness (surface 0.23, raised 0.27), borders lighter than
  the surface, the accent a lighter and less saturated pine with a dark
  foreground, the wax lighter too. The sealed block stays the darkest surface
  in both themes (it is a different surface, not an inversion of the page).
  No transition on the scheme change.

## Accessibility

- Contrast: 39 text/background pairs of both modes computed against WCAG
  AA with `contrast.mjs` over the OKLCH tokens, all passing. The closest
  text pairs are the wax text on its wash (5.1:1 light, 5.7:1 dark), the
  pine on its chip (5.6:1 light) and the muted ink on the surface (6.0:1
  light). The strong border used as a control's edge is 3.7:1 against the
  page and 3.9:1 against the raised surface in light, 4.0:1 and 3.2:1 in
  dark, above the 3:1 non-text minimum. The terminal's muted text on the
  dark block is 8.7:1 (light block) and 9.1:1 (dark block).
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
while the hero seals; every demonstration observed through `data-step` from
0 while playing to its final step at rest, and its final frame by computed
style; Replay from 0 to the end; the scope filter; the truth of every `enc1:`
string against the scratch run's values and the lint verdict and the
benchmark table against the measured ones; one h1, headings in order,
landmarks, names, no duplicate ids, targets; the tabs; Skip on the terminal
and the copy of the whole path; every link (anchors, relative files on disk,
external links answered); the meta tags and `og.png` at 1200×630; no
horizontal overflow at six widths in both themes; the page without JavaScript
(every panel, every figure complete, nothing waiting); reduced motion
(nothing transitions, nothing is armed). A stack-based check of the HTML
nesting (`nest.py`) runs beside it. `contrast.mjs` computes the token pairs.

The run of 2026-12-03 (the last): 26 checks, 25 passed. The one that did not
is the external link check, and only for two files the tree has and GitHub's
`main` does not yet: `docs/releases.md` and `docs/journal/README.md` (both
404 until the orchestrator pushes). Every other external link answered 200
(`links.json`). Lighthouse 13.5.0, desktop preset, against a local server:
performance 100, accessibility 100, best practices 100, SEO 100 (FCP 0.3 s,
LCP 0.6 s, TBT 0 ms, CLS 0). Its mobile emulation: performance 89
(accessibility 100; TBT 300 ms, LCP 2.6 s on a simulated slow phone). The CSS
and the script are not minified on purpose: the brief asked for files one
can read in one sitting. The whole page is 306 KB with both fonts.

The screenshots for the owner are viewport slices stitched afterwards: a
whole-page capture of a page this tall renders circles where the page has
dots, and it trips every observer on the page. In those captures the rail is
made static so it appears once.

Three defects the first renders found, worth knowing: a `::before` on a
`tr` becomes an anonymous cell and shifted every column of the tools table;
a class named `.node` in the boundary diagram padded the retrieval line's
dots to 52px; a typing loop that reset its clock on every tick never passed
its first pause.

## Slop audit (2026-12-03)

- Result: pass after the fixes the first headless run found.
- Color: one ink and one wax, an amber only where the linter says "warning";
  no gradient, no glow, no indigo; the background is the console's cool
  paper, not a cream by reflex.
- Typography: Source Serif 4 over Source Sans 3, a 1.25 ratio, nothing under
  13px; no italic serif hero, no kicker chips above headings,
  no numbered section markers (the rail's list has no numbers).
- Layout: the hero is split by the seam, not centred; the plates sit beside a
  sticky rail; no card grid, no bento, no nested cards; the only bordered
  boxes are the figures, the terminal and the code. Bare-structure check
  (`divergence.md` §6): stripped of its skin the page is "split hero, rail
  plus four wide figures, a terminal, two tables, ten lines, questions",
  which is not "hero, three cards, logos, tabs, CTA".
- Layout defects checked on the render: no horizontal overflow at six widths
  in both themes; no text under a sticky bar (the rail is sticky only on wide
  screens and sits in its own column); headings sit closer to their content
  than to the preceding block; the long commands wrap instead of clipping.
- Visual detail: no side-tab accents, no shadow stacked on a border, radius
  at most 8px, no glass, no stripes, no mascot.
- Motion: eight sequences, each a diagram of something the page also states;
  transform and opacity only, with colour fades on statuses; reduced motion
  and no JavaScript both leave the page complete; nothing loops or blinks;
  no identical fade-in-up on sections (the sections do not animate at all).
- Components: hover, active, focus on the buttons; the tabs have a selected
  state and keyboard support; the filter has a pressed state; labels are
  visible text.
- Dark mode: near-black, off-white, lighter accent, borders lighter than the
  surface; the sealed block the darkest surface; verified by screenshot.
- Accessibility gate: contrast both modes, focus ring present, keyboard path,
  target sizes, names on controls, headings in order, landmarks.
- Signature: the seam, present in the hero and in the OG image.
- Copy: no em-dash rhythm (the page uses none), no buzzwords, no "Not a
  feature. A platform." cadence; every claim carries a number, a value or a
  link.
- Headless run: 26 checks at 1440, 1024, 768, 390, 360 and 320, light and
  dark, with and without JavaScript, under reduced motion: 25 passed, and
  the twenty-sixth waits for two files to reach GitHub.

## Changelog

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
