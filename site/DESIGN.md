# The capsa landing page

The opening shows how a new chat can pick up yesterday's project decision. Visitors can see the answer and open the original Markdown, explore search, then choose assisted or manual setup. The optional playground and technical material come later.

## A decision across two chats

The opening follows a sample decision from a save request in yesterday’s chat to an answer in a new chat today. Between the conversations, an ivory slip represents the note capsa keeps. The slip and the answer both open the original Markdown. Native radio buttons switch among the cover, first print run and proof deadline, including without JavaScript. A short animation carries the decision into the note and the note into the reply. The complete example is readable at rest and with reduced motion. Everything follows the normal page flow.

The capsa mark folds two warm planes around a blue bookmark to form a C. Blue marks the chat and apricot leads to the reply. Source Sans carries controls and Source Serif gives the saved decision and recalled words a distinct voice. The share image and repository cover show the same saved guide decision. Fonts, scripts and artwork are self-hosted.

The search illustration starts with a collection of passages. A question brings a matching note into focus. The assistant can follow a link in that note to read a second detail. The hiking guide supplies the examples. The performance figures come from the [benchmark](../docs/benchmark.md), and every link of the page that quotes one goes to that document.

## Why choose capsa

The copy explains what changes for someone doing project work. Two connected assistants can share a decision, word search is available from the first saved note, and the project can be exported as Markdown. The setup section gives coding-assistant users a request to copy and command-line users an example to run.

The design follows the homepage guidance to explain the purpose, reveal content through examples and offer a clear next action. Reviewed on 6 December 2026. [Nielsen Norman Group](https://www.nngroup.com/articles/homepage-design-principles/)

## The optional knowledge galaxy

The landing page shows a static three-note invitation. Only **Launch galaxy** creates the player document and loads its renderer, star map and notes. The game opens with 17 core notes. **Show all 72 notes** adds the rest of the sample guide on request. Each star represents an actual Markdown file, and each connecting line corresponds to a link. **Browse the notes** opens the same material as ordinary documents.

Fine filaments and broken arcs trace the spiral in a compressed WebP. The camera moves the disk and the notes together. Light travels along the selected connection and spreads to neighbouring stars. Expanding the map reveals more notes in a wave. The scene draws on interaction, then settles. Closing the playground removes the iframe and its canvas. A fresh launch starts with the core map.

Desktop and mobile use the same guide and controls. A native note picker and links offer a keyboard route through the graph. The host keeps the close button in reach above the player. Reduced motion jumps directly to the chosen note. The standalone player has its own return link.

## Installation and evidence

The quick start imports the three demonstrated decisions into capsa. The illustrated guide is sample content. Retrieval claims identify their test sets and link to the public reports. GitHub Pages publishes this directory as a static site.

## What stays true of every capsa page

Kept from the design document of the page before this one, which described a page that is gone. These rules hold for the page above and for the one after it.

**The voice.** Show the product, not adjectives: code and real values. Every number is measured, carries its date and stands in `docs/benchmark.md`; a claim capsa cannot stand behind is deleted, not softened. No language is named as the product's scope anywhere. Wherever a page first mentions storage it says, in one visible sentence, how the data is protected — the server on loopback or behind a proxy, a volume that persists, encrypted backups — and links to `docs/hardening.md`; no page claims encryption, and `SECURITY.md` alone says once that capsa does not encrypt what it stores.

**The facts.** A tool's name or count, a model, a version, a date and a price are what the repository's `main` says that day: the README, `docs/mcp.md`, `docs/benchmark.md` and `CHANGELOG.md` are the list of the true statements, and where a page and they disagree the page changes. A measurement names the model it ran with, and no page names a default the README does not.

**The constraints.** Static, with no build step: GitHub Pages uploads this directory as it is (`.github/workflows/pages.yml`). Fonts are self-hosted as woff2 under `fonts/`: Source Serif 4 and Source Sans 3, under the SIL Open Font License 1.1 (`fonts/OFL.txt`). Scripts, styles, fonts and artwork are files in this directory, and one request leaves the page — the owner's decision of 2026-12-07: **Yandex Metrika**, counter 114933441, the page's only third-party script, with WebVisor, the click map and link tracking on; a visitor without JavaScript sends the counter one pixel. **No inline style and no executable inline script**: every script is a file with a `src` — the counter's own snippet among them, as `metrika.js` —, every rule is in a stylesheet, and the JSON-LD block in the head is data. `grep -c -E '<script>|style=' site/*.html` answers 0 for each file.

**The search entries.** One `title` and one `description`; a `canonical` address; the Open Graph tags (`og:type`, `og:site_name`, `og:title`, `og:description`, `og:url`, `og:image` at 1200×630 and its `og:image:alt`); a Twitter card of `summary_large_image` with the same image and its alt; and a JSON-LD `SoftwareApplication`: name, url, codeRepository, description, operatingSystem, applicationCategory, license and the price of 0. The share image is rendered from `og.html` with `og.css` and shows what the opening shows.

**Accessibility.** WCAG 2.2 AA, with the contrast of every text and background pair computed and not judged by eye. Every animated demonstration is also a text; decorative glyphs, runners and lines are `aria-hidden`, and a figure that means something is `role="group"` named by its caption. `prefers-reduced-motion` leaves the page at its markup: nothing blinks and nothing loops. The page is fully operable by keyboard through native controls, with a name on every control and targets of 24 px at least, 44 px for buttons. One h1, no skipped heading level, a skip link to `#main`, no duplicate id. Colour never carries a meaning alone. Readable from 320 px.
