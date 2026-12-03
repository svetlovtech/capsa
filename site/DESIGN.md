# DESIGN.md: the capsa landing page

The design system of `site/` in one place. `style.css` is its projection; when
they drift, this file wins. The admin console (`internal/adminui/DESIGN.md`)
is the sibling: the same words and ink, drawn for a tool instead of a page.

## Context (from discovery)

- Artifact type: landing page, the technical / developer-tool variant. Show
  the product, not adjectives; code and real values; honest performance claims.
- Positioning: technical, self-hosted, security-first. Audience: developers who
  give an AI agent a memory, and self-hosters who care where the text goes.
  Primary action: get capsa (the GitHub repository, the install command).
- Adjectives and their visual moves:
  - sealed: a sealing-wax red that marks sealed things only, and nothing else;
    the sealed form `enc1:<key-id>:<base64>` shown as the database holds it.
  - precise: hairline rules, tabular monospace figures, a 2px radius, a strict
    two-column register grid.
  - calm: low chroma, no motion, 1.6 line height, generous space between
    sections.
  - measured: the benchmark table with its caveat, numbers where others put
    adjectives.
  - self-hosted: a three-node boundary diagram drawn with rules, nothing
    cloud-shaped.
- Aesthetic essence: ledger, ink, seal.
- Single-minded proposition: the database holds ciphertext; the agent reads
  plaintext.
- Archetype: Sage.
- References: admire the console's own "ink ledger" (same words, same ink),
  an archival register (rules and columns, a wax seal on what is closed);
  Stripe's docs (the product in the hero, as code). Avoid the purple-gradient
  AI landing, monospace-everything (it hurts long copy), and the cream page
  with an italic-serif hero.
- Mode: light and dark, dark designed as a sibling. Density: balanced, airy
  between sections.
- Constraints: static, no build step; GitHub Pages uploads `site/` as it is
  (`.github/workflows/pages.yml`); fonts self-hosted as woff2 under
  `fonts/`; WCAG 2.2 AA; readable to 360px; Open Graph, Twitter card and
  JSON-LD; an OG image rendered from `og.html`.
- Candidates considered: (1) Ledger, the console's sibling; (2) a broadsheet
  spec with Newsreader and two text columns, which read as a magazine about
  capsa rather than the tool; (3) a terminal ledger in monospace throughout,
  developer-native but hard on long copy and no sibling of the serif console.
  The brief chose the sibling voice; (1) was built.

## Aesthetic

- Direction: "Ledger", a bespoke theme on the editorial/Swiss line.
- Defining trait: a register, not cards. Every section is a ledger row: the
  heading and its line in the left column, the content in the right, a
  hairline between rows. Rules group; nothing is boxed except the two figures
  that are literally data (the sealed row, the boundary diagram).
- Signature move: the seal. The hero shows a row of `memory_concepts` as the
  database holds it, the content sealed, and the plaintext the agent reads
  instead. The wax colour appears on sealed things and on nothing else.

## Typography

- Display: Source Serif 4 (variable, opsz 20 to 60, wght 400 to 700), from
  Google Fonts (Adobe), SIL Open Font License 1.1; `fonts/SourceSerif4-latin.woff2`,
  93 KB, Latin subset with the punctuation the page uses. The serif carries the
  headings and the h1 at display sizes; `font-optical-sizing` gives the hero
  the display cut automatically.
- Body: Source Sans 3 (variable, wght 200 to 900; used at 400 and 600), same
  licence; `fonts/SourceSans3-latin-cyrillic.woff2`, 63 KB, Latin and Cyrillic.
- Mono: the system mono stack, as in the console.
- Scale: ratio 1.25 (major third) over a 17px base: 14, 17, 21, 26, 33, 41,
  51; the h1 is fluid, `clamp(2.575rem, 2rem + 3.2vw, 4.25rem)`.
- Weights: 400 and 600. Measure: 66ch for prose, 56ch for the lede. Tracking:
  -0.015em on the h1, -0.01em on h2, +0.04em on the small-caps-like mono
  labels (uppercase only on the seal chip). No italics: the faces are shipped
  without one, and nothing on the page needs it.

## Color

- Strategy: paper and ink for 60 percent, one pine ink for 30 (links, rules,
  the primary button, focus), sealing wax for 10 (sealed things only). The
  hues are the console's: a cool paper tinted toward 220, an ink toward 230,
  pine at 180, wax at 27. Far from the indigo default; the wax is the one warm
  note and it means something.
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
| term (the sealed block) | `oklch(0.22 0.02 180)` | `#101e1b` |

- Semantic states: the chip for the default model reuses accent-soft (a label
  carries the meaning); the "sees plaintext" chip reuses wax-soft with a text
  label. Nothing is conveyed by colour alone.
- Dark overrides: bg `oklch(0.19 0.014 220)`, surface 0.23, raised 0.27,
  fg `oklch(0.93 0.01 220)`, muted 0.73, border 0.31, border-strong 0.56,
  accent `oklch(0.80 0.085 180)` with a dark accent-fg, wax `oklch(0.72 0.14 27)`,
  the sealed block at `oklch(0.16 0.018 180)`.

## Spacing, radius, shadow

- Spacing base 8px: 8, 16, 24, 32, 48, 64, 96. Tight within a group (8 between
  a label and its figure), generous between sections (96 above the hairline).
- Radius: 2px for controls and chips, 8px for the two figures; a pill for chips.
- Shadow approach: the defined edge. No shadows anywhere; a 1px border is the
  enclosure, and the section hairline does the grouping.

## Layout and composition

- Grid: the register. Sections are two columns, 4fr and 8fr with a 48px gutter,
  inside a 72rem wrap; the hero is 7fr and 5fr; the boundary diagram spans
  both columns under the facts because a figure that wide should not be
  squeezed into eight of twelve.
- Signature layout move: heading left, content right, on every section, so a
  reader scans the left edge like a ledger's description column and dips right
  for the amounts. The hero is asymmetric: the argument in words on the left,
  the evidence as data on the right.
- Density: airy between sections, medium within. Scanning: F-pattern on the
  left column, Z across the hero.
- Responsive: from 60rem down everything is one column; the diagram stacks
  with vertical arrows; from 30rem the sealed row stacks its labels over its
  values. Verified at 1440, 1024, 768, 390, 360 and 320 without horizontal
  overflow.

## Components and states

- Buttons ranked by importance: primary filled in pine (GitHub), secondary
  outlined (the five-minute path), quiet small (Copy, 36px). Hover darkens or
  lightens within the same hue, active moves 1px down, focus is the ring,
  disabled is 0.55 opacity with the default cursor. Links are 14px or larger
  and underlined at a 1px thickness.
- Tabs: three install ways as `role="tablist"`; the selected tab sits on a
  2px pine underline; arrow keys cycle, Home and End jump; without JavaScript
  every panel shows, stacked, because the page ships without `hidden` and the
  script adds it.
- Copy buttons: the label changes to "Copied" in place for 1.8s (no toast),
  with a `select`-and-copy fallback where the clipboard is unavailable.
- Tables: text left, figures right in tabular numerals, light separators, a
  2px rule under the head, the caveat as the caption below.
- Disclosures: native `details` for the five questions, 44px summaries, a
  pine plus that becomes a minus.
- Empty / loading / error: not applicable on a static page; the code blocks
  are static.
- Focus ring: a 2px pine ring with a 2px gap, as in the console.

## Motion

- None that moves layout. The buttons transition colour and border over 150ms
  with `cubic-bezier(0.23, 1, 0.32, 1)`; smooth anchor scrolling, which turns
  off under `prefers-reduced-motion` together with every transition. Nothing
  fades in on scroll; the page is complete at rest.

## Iconography

- One mark: the capsa scroll-case (a circle, three vertical lines), 1.5px
  stroke, round caps, in the wordmark, the favicon (`favicon.svg`, the mark
  on a pine ground so it reads in a dark or light tab) and the apple touch
  icon (180px, rendered from it). The plus and minus of the disclosures are
  text, set in the mono. No other icons; no emoji.

## Imagery and illustration

- Mode: product visuals, no photography and no illustration. The two images on
  the page are made of the product's own data: a database row and a flow
  between three processes, both built from rules and monospace text in HTML.
- Rules: show real values (the sealed prefix and the embedding components are
  copied from a scratch database run), label what is open and what is sealed,
  and let the dark block be the one dark surface in light mode.
- Avoid: stock people, gradient blobs, isometric servers, hand-drawn mascots,
  decorative grid backgrounds. The page has no texture beyond its rules.
- Text over images: none; the OG image is text on paper.

## Dark mode

- Base `oklch(0.19 0.014 220)`, off-white `oklch(0.93 0.01 220)` text,
  elevation by lightness (surface 0.23, raised 0.27), borders lighter than
  the surface, the accent a lighter and less saturated pine with a dark
  foreground, the wax lighter too. The sealed block stays the darkest surface.
  No transition on the scheme change.

## Accessibility

- Contrast: every text/background pair of both modes computed against WCAG
  AA; the closest pairs are the wax text on its wash (5.1:1) and the strong
  border used as a control's edge (3.7:1 light, 3.2:1 dark, above the 3:1
  non-text minimum). Focus: visible, one treatment, never removed.
- Keyboard: fully operable; the tabs follow the arrow-key convention; the
  disclosures are native. Targets: 24px minimum, 44px for the buttons, the
  tabs and the summaries; standalone links are 24px tall (inline links in a
  sentence are exempt). Colour never carries a meaning alone.
- Landmarks and names: one h1, no skipped heading level, labelled nav, a skip
  link to `#main`, a name on every control, alt text on the OG image.

## Tokens (source of truth)

Plain CSS custom properties in `style.css`: hex values first, then the same
names in OKLCH inside `@supports (color: oklch(0 0 0))`, and the dark set
under `prefers-color-scheme`. The table above is the light palette.

- Adapter: plain CSS, no framework, no build step.

## Slop audit (2026-12-03)

- Result: pass after three fixes in the first headless run.
- Color: one ink and one wax; no gradient, no glow, no indigo; the background
  is the console's cool paper, not a cream by reflex.
- Typography: Source Serif 4 over Source Sans 3, a 1.25 ratio, nothing under
  14px except the 13px mono labels; no italic serif hero, no kicker chips
  above headings, no numbered section markers (the security lines lost their
  01 to 05 in the first pass: a count is not a sequence).
- Layout: the register replaces the centered column; the hero is asymmetric;
  no card grid, no bento, no nested cards; the only bordered boxes are the
  two data figures and the code.
- Layout defects checked on the render: no horizontal overflow at six widths,
  no text under a sticky bar (there is none), headings sit closer to their
  content than to the preceding block, the install command wraps instead of
  clipping (it clipped at 1440 in the first render).
- Visual detail: no side-tab accents, no shadow stacked on a border, radius at
  most 8px, no glass, no stripes, no mascot.
- Motion: nothing animates except colour on the buttons; reduced motion
  removes it.
- Components: hover, active, focus and disabled on the buttons; the tabs have
  a selected state and keyboard support; labels are visible text.
- Dark mode: near-black, off-white, lighter accent, borders lighter than the
  surface; verified by screenshot at three widths.
- Accessibility gate: contrast both modes, focus ring present, keyboard path,
  target sizes, names on controls, headings in order, landmarks; all checked
  in the headless run.
- Signature: the seal, present in the hero and in the OG image.
- Copy: no em-dash rhythm (the page uses none), no buzzwords, no "Not a
  feature. A platform." cadence; every claim carries a number or a link.
- Headless run (`drive-site.mjs`): 19 checks, 0 failures, at 1440, 1024, 768,
  390, 360 and 320, light and dark, with and without JavaScript.

## Changelog

- 2026-12-03: the page rebuilt on this system from the single-file version;
  self-hosted Source Serif 4 and Source Sans 3, the register layout, the
  sealed-row hero, the boundary diagram, tabs, the OG image rendered from
  `og.html`, and a dark mode designed as a sibling.
