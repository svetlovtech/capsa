# 019. The landing page for 0.2.0: the product first, sealing last (2026-12-03)

## Context

In the morning the landing page led with the seal: "A database that cannot
read it", a row sealing itself on the first screen. The owner read the
product as if encryption were mandatory, then changed the direction in the
evening (journal 018): "let's maybe not encrypt, then full-text search over
the content is available too." The plaintext mode is the main path; search
by meaning and by words over the agent's own PostgreSQL; a memory that
consolidates what the agent remembers; served over MCP. His standing rule
binds every text: no language is named as the product's scope. This entry
records what the page for 0.2.0 does with that, and what it quotes.

## Decision

**The first screen is the product, and the product runs.** The hero is the
pitch in two voices and, beside it, one consolidation pass as a ledger: five
stations on a line, `memory_remember`, `memory_inbox`, the agent's
decisions, `memory_consolidate`, `memory_search`, each with the number the
run produced; it plays once on load and the last number is zero model calls
by capsa. The seal moved to the last plate, "Encryption is a choice", with
the plaintext row beside the sealed one and the two commands. Rejected: a
search in the hero (the retrieval plate already shows it; the pass is what
is new) and the queue in the first screen (twenty episodes are too much to
read before the pitch).

**One run, named; nothing re-run.** The queue plate quotes the service
agent's pass by hand (`/tmp/opencode/consolidation/`: `tally.tsv`,
`episodes.txt`, `writes/`, the console's screenshots): twenty episodes,
twenty-four calls, 22,829 bytes read and 4,555 written (about 285 tokens
read and 57 written an episode at four bytes a token), five drafts, three
section edits (`concepts/deploys` v1 to v2, `concepts/telemetry-pipeline`
v1 to v3), one task for a contradiction with the human-reviewed
`concepts/harbor-lighthouse`, thirteen applied, two review, five noop. What
the run did not record is not on the page: the names of the sections the
edits changed, the task's path, and which clusters the inbox formed for that
run. The plate shows a cluster from the end-to-end check recorded in
`docs/mcp.md` §6b instead, and says so.

**The tools, parameter by parameter.** Twenty rows in the house order of
`internal/mcp/server.go`, every parameter the contract's (`docs/mcp.md` §6):
`expected_version` in its three states on `memory_put`, `fields[]`,
`derived_from[]`, `files[]` and `file` with `sha256`, the feed's baseline at
the head, the inbox's two forms. A filter by group, never by memory of what
a tool does.

**The fallback priced as it is.** Round 3b measured the full-text fallback
through the product (`docs/eval/fts_neutral.md`): 24 % R@5 on the benchmark,
under grep's 37 %, where the vectors find 91 % and 93 %. The bars and the
table show that, and call the mode a floor, not a method to choose. The 69 %
of the earlier reports was a spike with its own loader and a stop list for
two languages; it appears once, in a footnote that says so. The h1 keeps
"by words" because the owner's pitch does; nowhere is the fallback sold as
more than the last resort.

**The page's own runs.** The terminal types the five-minute path in the
plaintext mode with outputs a scratch database produced on `main@1335b73`
(`doctor --fix`, `token create --client opencode`, `import`, `config export
--out`, `ENV_FILE=… config check`); the search plate's answer carries the
titles a plaintext run returns, and the sizes with and without `fields`. The
sealed values of the last plate are the morning's, from a key that was
discarded. The scratch databases were dropped and the token deleted.

## Consequence

The page that a self-hoster reads first says what the product does for an
agent, and the one that a careful reader reads last says what sealing buys
and costs. Every number is from a named run or report. The queue plate can
only be as detailed as the run recorded: a future run that logs its calls
verbatim would let the plate show the sections and the clusters.

Two rules of the owner, the same evening, after the first review of the page:
**a quote is in one language** — three of the run's notes carried a sentence in
another, and they are left out of the quotes now (the ellipsis stands for
them), never translated, since a translated note would be the page's text
dressed as a run's; and **the first cluster is not listed** — every note in it
names a service by a name the owner does not want on the page, so the plate
shows episodes 4–20 and says so. The run's figures did not move: they are the
run's, not the list's.

## Case

**Element screenshots lie about a responsive page.** An element capture
resizes the viewport to the element's box and re-evaluates every media
query: the plates stacked, a figure rendered at the full wrap width and was
then cropped to its column, and the page looked broken where it was not. A
whole-page capture of a page this tall draws circles where the page has
dots. The owner's screenshots are viewport slices, stitched, with the sticky
rail made static so it appears once.

## Evidence

- `/tmp/opencode/consolidation/tally.tsv`: 24 lines, 22,829 answer bytes,
  4,555 request bytes; `writes/`: five drafts; the console's
  `A-after-mark.png` and `B-reader.png`: every episode's outcome and cited
  concept.
- `docs/eval/fts_neutral.md`: `fts-simple-cut5` R@5 24 %, `before` 31 %;
  `models_strict.md`: bge-m3 91 %, the default 93 %, grep 37 %.
- `drive-site.mjs` on the page: 26 checks, 25 passed; the one open is four
  links to files not yet on GitHub. `site/DESIGN.md`: the system, the
  method, the audit.
