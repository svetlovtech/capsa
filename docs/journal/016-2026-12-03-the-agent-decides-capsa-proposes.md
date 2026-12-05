# 016. The agent decides, capsa proposes; a consolidation never deprecates (2026-12-03)

## Context

Two outside reviews of capsa said the same thing, and the owner called the
point "directly important": `memory_remember` only appends to a log that
nothing searches and nothing consolidates. The sketch on record (design.md
§8, phase 10) had an LLM extract facts and decide ADD, UPDATE or DELETE per
episode. The research (`the research notes of the consolidation study`, every
source read on 2026-12-03) found the field retreating from exactly that:
Mem0's product became "ADD-only … nothing is overwritten" after its paper's
UPDATE/DELETE; Memory-R1 had to train the decider because a vanilla model
turned "another dog" into DELETE+ADD "overwriting the original memory";
Cursor removed its background memories. The systems that kept a raw layer
and a reviewer's eye (Zep, Letta, Claude's 24-hour summary) batch, and show
their work.

## Decision

1. **The consuming agent decides; capsa prepares and records; capsa calls
   no model.** `Inbox` lists the waiting episodes grouped by likeness with
   the nearest concepts as candidates — suggestions, labelled as such — and
   `Consolidate` marks a page handled. Every write is an ordinary
   `PutConcept` or `EditConcept` with its audit row. Rejected: a built-in
   LLM worker. It is a write path that hands plaintext to a generative
   model, and design.md §7 keeps the reranker off by default for a weaker
   reason. An opt-in worker (`CAPSA_LLM_BASE_URL`) stays the design's
   second caller, v0.3, built on the same service methods.
2. **A consolidation never deprecates, and never edits a human-reviewed
   concept.** Retiring a concept removes it from every search on the
   strength of one note — an episode is one token's claim, a `human:`
   verifier is a person's. This narrows the sketch's deprecation clause; the
   sketch's own next sentence ("a human `verified` event is never touched
   automatically") already agreed. The service refuses a write that cites
   episodes onto a human-reviewed concept (`ErrHumanReviewed`) and names the
   way out: a draft beside it and a review task. New concepts are `draft`,
   which in capsa is current knowledge — found from the moment they are
   written, and every hit says so. The trust tier never rises: a test holds
   it for a put, an edit and a forged `verified` event.
3. **The backlog vector is temporary.** An episode is the shortest, most
   personal text capsa keeps, and embedding inversion recovers short texts
   best (embedding-inversion.md). So `memory_episodes.embedding` exists only
   while the episode waits and is nulled at the mark: the long-lived log
   stays vector-free, and the queue pays one embedding per episode rather
   than one per read. Permanent vectors wait for the per-bundle rotation.
4. **Provenance is an `x-` key now, `sources` when episodes export.**
   `x-capsa-derived-from` costs about 15 bytes an episode in every
   `memory_get` against some 170 for a `sources` entry, and a `sources`
   resource must be followable — an episode is in no bundle directory yet.
   The key is merged into the file as a line edit (a CRLF file stays CRLF,
   a block list gains item lines), and recorded twice more in the write's
   transaction: `memory_episode_sources`, the projection a file's key, and
   the audit row's `episodes`.
5. **A page is a prefix of the episodes in id order.** The first cut dropped
   clusters from the end, as the design said — but a cluster's ids are not
   monotonic (greedy in id order puts a late note into the first cluster),
   so "the last episode kept" could skip a note on the next page. The
   transport's rule won: the longest prefix whose answer fits the byte
   budget, the window's clusters restricted to it, the cursor the last
   episode of the prefix. Pages of two over five episodes in two clusters
   return every id exactly once.
6. **A group's centroid is the query; no provider call per cluster.** The
   design's cost table assumed one embedding request a cluster. The mean of
   the group's backlog vectors is already in the embeddings' space: the
   inbox costs one request per 64 un-embedded episodes and nothing else (a
   counting fake pins it).
7. **The queue keeps the embedding model, as the chunks do.** The
   retrieval branch (000005) records the model per chunk so a vector of
   another model is never ranked; the backlog vector gets the same column
   and the same rule: a waiting episode whose vector another model made is
   embedded again, two models' vectors are never compared as neighbours,
   and the candidate lookup names the configured model. On a page larger
   than the batch, right after a switch, an old vector groups nothing.

## Consequence

A queue an agent can see, read next to what it should update, and clear —
with every step visible afterwards: drafts in the list, `cited_by` in the
inbox and the console, `episode.consolidate` in the change feed, the
episodes in each write's audit row. What it makes harder: the embedding
boundary is crossed by one more kind of text (episode text reaches the
provider in plaintext — the boundary design.md §5 names, to be written into
SECURITY.md), and the thresholds (0.80, 0.60, 0.75) are estimates until the
eval calibrates them. The first slice has no lease: two consolidators that
read one page produce a no-op or a version conflict, never two truths.

## Case

**A poison note held the queue.** A text an encoder refuses (an episode may
be 64 KiB, past what some models take) failed its whole batch, and every
later episode stayed un-embedded. `embedEpisodeBatch` now retries a refused
batch one episode at a time — at most eight before the provider is taken
for down, so an outage costs one batch and eight probes, not a timeout per
episode — and sends the provider the first 16 KiB of a long note. The
inbox tells the two apart: nothing embedded is "embedding provider failed",
some refused is a count. Evidence: `TestEmbedEpisodes`.

**A page that never ended.** `Truncated` compared the page with the
bundle's total, so a cursor page always reported more and the reader looped
into an empty page. The window is now fetched with one episode more than
the page: the extra says whether a next page exists. Evidence:
`TestInboxCutIsAPrefixOfIds`, the budget variant.

**A contract that changed under a call that compiled.** The merge of
`feat/retrieval-identity` into this branch passed build and vet — journal
013's first rule — and failed twelve tests: `SearchVector` now refuses a
query vector without the model that made it, and the inbox's candidate
lookup passed a centroid and no model. Git sees a conflict in two edits of
one line; it sees nothing when one branch adds a condition to a function
another branch calls with the old arguments. Build and vet are the first
gate after a merge, not the last. Evidence: the merge `5c1e2da`, the fix
that follows it, `TestInboxKeepsTheEmbeddingModel`.

## Evidence

Commits `f6b8f12` (the store and the migration), `c0ce7d9` (`derived_from`),
`64a01d6` (the queue), `9e56c1f` (the worker), `8e3d745` (the routes),
`dbd34cf` (the console), `850da03` (the skill), `1fde4df` (the run by
hand's two findings), `5c1e2da` (the merge of `main`). `TestContentCoverageCanary`
queues and marks an episode and finds the marker only in its sealed
content; `TestTokenBundleRestrictionHoldsInEverySearchMode` covers the
inbox; `TestAuditFailureTakesTheWriteBack` covers the mark; the round of
twenty episodes by hand is in the branch's report. The skill:
`skills/capsa-consolidate/SKILL.md`.
