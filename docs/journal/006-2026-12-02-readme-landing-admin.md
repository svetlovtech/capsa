# 006. The README, the landing page and the admin console, checked against a running server (2026-12-02)

## Context

The README was accurate in substance but written as prose a reader had to dig
through; the landing page was one file on a serif system stack; the admin
console listed bundles and tokens but could not answer "is it healthy", could
not search, and showed a concept as a scroll box. Four other agents were
changing the Go packages in parallel, so this pass owned the documents,
`site/`, `internal/adminui/` and three admin routes. Its rule: nothing gets
documented from memory. A scratch pgvector database, the real binary, the
Ollama `bge-m3` endpoint on the machine and headless Chrome over the DevTools
protocol were the instruments; every command, JSON answer and pixel came
from a run.

## Decision

**Words first, and the same words for both surfaces.** The console's notes
already committed to "archival, precise, calm, instrument-like" and the "ink
ledger". The landing page took them as its own: sealed, precise, calm,
measured, self-hosted; essence "ledger, ink, seal"; the one impression "the
database holds ciphertext, the agent reads plaintext". Three directions were
written down before building: the console's sibling, a broadsheet spec in
Newsreader, and a terminal ledger in monospace throughout. The brief chose
the sibling, so the choice was made outside the model's own taste.

**Type and palette.** Source Serif 4 and Source Sans 3 (Adobe, SIL Open Font
License), self-hosted as woff2 (93 KB and 63 KB; the serif narrowed to
optical sizes 20 to 60): a Charter-like serif and its sans cousin, the
console's voice with a face of its own. Rejected: the serif system stack,
Fraunces and the italic-serif hero (the 2026 tell), Inter, monospace body
text. The console's tokens in OKLCH with hex fallbacks: a cool paper toward
hue 220, one pine accent, and a sealing-wax red that marks sealed things and
nothing else. The landing page's hero is a row of `memory_concepts` as a
sealed database holds it (key id and ciphertext copied from a run) beside the
plaintext the agent reads.

**Layout.** A register, not cards: every section a ledger row, heading and
lede left, content right, a hairline between. The only boxes are the two data
figures and code. Dark mode is a designed sibling. The console kept its mount
contract and gained a status strip, a search preview, a reader that renders
markdown with a table of contents, and an editor whose save carries
`expected_version`.

**Three routes, not two.** The first screen could not say whether content
was sealed without `GET /api/admin/status`, so it was added and flagged. The
write route answers 404 for an unknown bundle instead of creating it as
`memory_put` would; its `expected_version` is a read before the write, not an
atomic compare-and-set, and the roadmap's `expected_version` on the service
makes it so.

**Badges.** Two lines. Go Report Card was left out: the service is sunset and
its badge renders "retired". The GHCR badge is static because shields' `ghcr`
endpoint answers "404 badge not found" for every package. The MCP badge reads
"target 2026-07-28" until the server moves to that revision.

## Consequence

The README is scannable: tables where the content is tabular, a mermaid
diagram of a search, a real trimmed tool answer, an OKF file in fifteen lines
that imports, the OpenCode V2 shape, a security model in ten lines. Every
link resolves. The console passes 36 checks against a live instance and 20
against a stub API; the landing page 19 at six widths, light and dark, with
and without JavaScript. The first runs found: slugs that broke mid-word, a
29-pixel overflow at 390px, a gate that validated tokens against `/stats` and
so locked every bundle-restricted admin token out, an action that asked twice
and then did nothing, and two tokens under the accessibility gate (warning
text at 4.43:1, the border every input is drawn with at 2.5:1 and 1.8:1).

## Case

Running the real server with a content key, to capture "what the agent sees",
returned hits whose `title` and `description` were `enc1:ed446f4c:q3+SE7…`.
`memory_get` on the same concept answered "Harbor Lighthouse", and so did the
admin API's concept list. Only the search was wrong, and only with content
sealed.

The root cause is in `internal/store/search.go`: `SearchVector` and
`SearchFTS` select `c.title` and `c.description` from the concept row, and
`openHits` opens the chunk's `heading` and `text`, nothing else. Title and
description are sealed columns, so the service receives them as stored: the
failure the repository rules warn about, a content column read outside the
paths that open it, with no error. No test caught it because the smoke test
runs full-text search without a key and decrypts before it searches again.

The fix belongs to the store: `openHits` opens `Title` and `Description`
with `conceptAAD(bundleID, path)` and the column name, and a test searches
with a box set. Until it lands, the README's example comes from a plaintext
run (what `docker compose` stores by default), and the console's preview
shows the same ciphertext on a sealed instance. Two smaller mismatches are
reported rather than fixed, since the files belong to other agents:
`service.Search` raises a `limit` below 8 to the default where the schema
promises 1 to 50, and `ConceptSummary` and `Neighbor` serialize under their Go
field names while the rest of the API is snake_case.

## Evidence

- `memory_search` on the sealed database: three hits, every `title` starting
  `enc1:ed446f4c:`; `memory_get` on the same path: `"title":"Harbor Lighthouse"`.
- Contrast over the tokens: warning on its wash 4.43:1 before, 5.03:1 after;
  border-strong 2.52:1 and 1.78:1 before, 3.93:1 and 3.24:1 after.
- `goreportcard.com/report/…`: "Go Report Card has been sunset";
  `img.shields.io/ghcr/v/` for `svetlovtech/capsa` and for a control
  package: "404: badge not found"; `ghcr.io/v2/svetlovtech/capsa/tags/list`:
  `latest`, `0.1.0`, `0.1`, `0`, `edge`.
- The drives and their methods: `internal/adminui/DESIGN.md`, `site/DESIGN.md`.
