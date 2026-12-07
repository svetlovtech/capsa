# Word search as BM25 through pg_search: the product on the 75 questions

> **Which store (2026-12-05).** This report was measured on the store the graph replaced. The
> product's word search on HelixDB — the engine's own BM25, 30 / 50 / 59 / 67 %, MRR 0.419 against
> the 29 / 56 / 60 % and 0.390 below — is in [helixdb.md](helixdb.md).

Measured 2026-12-04 on the branch `feat/pg-search` at `360cd88` (the binary
built from it), against pg_search 0.27.1 on PostgreSQL 17.12 (the image
`paradedb/paradedb:0.27.1-pg17`), on the box. No embeddings provider: every
answer of the run is the fallback (`mode: fts`), taken through `memory_search`
over `/mcp` with `limit: 50`, with the same runner and the same definitions as
[fts_neutral.md](fts_neutral.md). **Corpus and questions are the ones of that
report**: the 899 files of the benchmark list under `agentops-okf`, imported
with `capsa import --wrap` — 898 concepts, **5,758 chunks**, 534 edges — and
its 75 questions (70 answerable, 5 negative). The question set is not in the
tree: it references private documents (the eval issue). Every other arm on
this corpus is in [agentops_okf.md](agentops_okf.md).

What changed since that report: the words are no longer a `tsvector` built
with one text-search configuration and matched by five-character prefixes
with `ts_rank_cd` on top. They are an index of pg_search (ParadeDB): the
query's text is tokenised by the index's own tokeniser (`unicode_words`: word
boundaries by UAX #29, lowercased), a chunk carrying any of its terms is a
match, and the rank is BM25 over the whole installation's index
([journal 023](../journal/023-2026-12-04-word-search-is-bm25-through-pg-search.md)).

## The two word searches, same corpus, same questions, same door

| word search | R@1 | R@3 | R@5 | R@10 | MRR@10 | paired R@5 against the `tsvector` |
|---|---|---|---|---|---|---|
| `tsvector`, `simple`, the five-character cut — `memory_search`, 2026-12-03 ([fts_neutral.md](fts_neutral.md)) | 9% | 16% | **24%** | 29% | 0.142 | — |
| **BM25 through pg_search** — `memory_search`, 2026-12-04 | **29%** | **47%** | **56%** | **60%** | **0.390** | 26 / 40 / 4 |

The paired column counts, of the 70 answerable questions, those where BM25
finds the gold file in the top five and the `tsvector` does not (26), those
where both or neither do (40), and those where only the `tsvector` did (4).
The raw answers of the 2026-12-03 run still exist (the owner's material, like
the questions; not in the tree), and both runs were scored by
[recompute_agentops.py](../../scripts/recompute_agentops.py), which reproduces the published
row of that report from its own answers (8.6 / 15.7 / 24.3 / 28.6, MRR 0.142)
before it scores this one.

## R@5 by category (n = 15, 15, 15, 10, 10, 5)

| category | n | `tsvector`, the default | BM25 | hits, `tsvector` → BM25 |
|---|---|---|---|---|
| exact | 15 | 20% | **47%** | 3 → 7 |
| morph | 15 | 7% | **53%** | 1 → 8 |
| paraphrase | 15 | 33% | **73%** | 5 → 11 |
| xling | 10 | **40%** | 20% | 4 → 2 |
| multi | 10 | 10% | **80%** | 1 → 8 |
| current | 5 | 60% | 60% | 3 → 3 |
| negative (returned anything) | 5 | 5 | 5 | — |

## What the numbers say

- **2.3 times the recall of the `tsvector` search, on the same rows and the
  same questions** (24 % → 56 % R@5; MRR 0.142 → 0.390), and the product's
  answer is the SQL's: the owner's run of the statement over the exported
  texts, in capsa's query shape, gave 29 / 56 / 60 % and MRR 0.390
  (2026-12-04, [agentops_okf.md](agentops_okf.md)) — the service's diversity
  rule moves nothing here.
- **What was lost was the cut, not the language.** `morph` — a question in
  another inflection than the answer — goes from 7 % to 53 %, although a word
  is now matched whole and an inflected form is another word: the five-character
  prefix matched a quarter of the corpus and buried the answer, and IDF
  weighting is what the `tsvector` search never had. `multi` (10 % → 80 %)
  and `paraphrase` (33 % → 73 %) gain the same way.
- **`xling` is the one loss, and it is the method's.** A question in one
  language whose answer is written in another is not a word search's to find:
  BM25 crosses a language only through a shared identifier or number. The
  vectors find 100 % of that category on this corpus. This is the fallback,
  not search by meaning: an installation that asks across languages needs an
  embeddings endpoint.
- **BM25 always answers.** The match is a disjunction — any term — so each
  of the five unanswerable questions got an answer, as it did from the
  `tsvector` search, from grep and from the vectors on this set (5 of 5,
  each). `low_confidence` is a vector-mode signal and stays false here; an
  agent reads the chunks.
- **The key-term boost is not applied to BM25, and it moves nothing.** A
  scratch build with the vector search's lexical boost (+0.02 a term, a
  cosine-scale correction) on top of the BM25 scores answered identically:
  28.6 / 47.1 / 55.7 / 60.0 %, MRR 0.390, the same 31 questions lost.

## Sizes and times, on the same 5,758 rows

| | value |
|---|---|
| the ParadeDB index `memory_chunks_search` (id, concept_id, heading, text) | **5,024 kB** after one build, 5,760 kB after the import wrote it row by row (the `tsvector` GIN index was 6,448 kB and the column 11 MB, [fts_neutral.md](fts_neutral.md)) |
| `memory_chunks` whole (TOAST and indexes included) | 13 MB |
| the build, `CREATE INDEX CONCURRENTLY`, at a start that finds no index | **0.51 s** |
| a start that finds the index valid | no build, no statement |
| the import of the 899 files (`--wrap`, no embeddings endpoint), wall | 5.7–6.7 s over three runs |
| one search, `limit: 50`, 76 calls | **29 ms** average, 125 ms at most, 49.4 hits on average (the query log) |
| the statement's plan, for a query matching 494 chunks (EXPLAIN ANALYZE) | `Limit → Sort (top-N heapsort) → Parallel Custom Scan (ParadeDB Base Scan)`: 12.8 ms ordered by the score alone, 15.1 ms with the tie-breakers capsa adds (path, concept, place) — the same rows read, the scan is not pushed down to a top-k in either |

## Caveats

One corpus, two scripts, 70 answerable questions: a category of 15 moves by
7 points on one question, and of 10 by 10. The gold is strict; the lenient
set was not run. The index's statistics are the installation's: 3,000 decoy
chunks carrying the questions' words in another bundle moved this corpus's
R@5 from 56 % to 46 % in the owner's run of 2026-12-04 (the restricted
search still returned no foreign row) — BM25 weighing words that grew common,
and a reason the number of one installation is not another's. The tokeniser
is pg_search's default and names no language: an underscore keeps an
identifier one token (a query for its parts does not find it), text without
spaces is one token a character, and there is no stemming and no prefix. What
was not measured: another scale than 5,758 chunks, a hybrid with the vectors
(the owner's run of the same day found it lower than the vectors alone: RRF
74–79 % against 87 %), and a replica — ParadeDB's documentation says the
Community edition's index is not physically replicated and a promoted server
needs a `REINDEX` before it can be queried (its "Limitations" and "Guarantees"
pages, read 2026-12-04); capsa builds the index at every start when it finds
none or an invalid one.

## Reproducing

A scratch database on the ParadeDB image; `capsa import --dir <the 899 files>
--slug agentops-okf --wrap --index=false`; no embeddings endpoint; `capsa
serve`; one `memory_search` a question with `limit: 50`. The runner is a page
of Python over `/mcp`, as for [fts_neutral.md](fts_neutral.md); the metric is
[recompute_agentops.py](../../scripts/recompute_agentops.py), which scores the answers of
the product and the hit lists of the older experiment with one arithmetic.
