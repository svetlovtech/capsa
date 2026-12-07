# Measured on the graph: the product on the 75 questions, HelixDB against PostgreSQL

Measured 2026-12-05 on the branch `feat/helix-store` at `ddb8d7b` (the binary
`bin/capsa` built at 03:11 UTC, by the wiring step's smoke test), through
`memory_search` over `/mcp` against **HelixDB v0.0.21** — the image's binary,
the one `internal/testdb` copies out, with its graph in memory (no data
directory: no number here has a disk read in it) and its WAL at the default.
Corpus and questions are those of [agentops_okf.md](agentops_okf.md): the 899
files imported with `capsa import --wrap` — 898 concepts, **5,758 chunks**,
534 edges — and its 75 questions (70 answerable, 5 negative); the question set
is not in the tree, it references private documents. The vectors are the
product's own: `Qwen/Qwen3-Embedding-8B`, 1024 dimensions, through OpenRouter,
made at the import. The runner (one `memory_search` a question, `limit: 50`),
the scorer ([recompute_agentops.py](../../scripts/recompute_agentops.py)) and the door are
those of [rerank.md](rerank.md) and [fts_bm25.md](fts_bm25.md), where the
PostgreSQL rows were measured on 2026-12-04 — pg_search 0.27.1 on PostgreSQL
17.12. Another step's workload ran on the same host while the arms ran, and
every provider's latency below is that morning's.

**The first measurement on the graph.** Every report under `docs/eval/` before
this one was measured on the store the graph replaced.

## Three arms, two stores

| arm — the run on HelixDB | R@1 | R@3 | R@5 | R@10 | MRR@10 | PostgreSQL, 2026-12-04: R@1 / R@3 / R@5 / R@10, MRR |
|---|---|---|---|---|---|---|
| vectors, no reranker — `hx-vectors`, 03:33–03:40 UTC, 75 of 75 in `vector` | 51% | 74% | **80%** | 86% | 0.641 | 51 / 71 / **80** / 86 %, 0.634 ([rerank.md](rerank.md)) |
| + `rerank-3-lite`, the best chunk of 20 concepts — `hx-rr3`, 03:40–03:44, `vector+rerank` | 64% | 89% | **90%** | 90% | 0.761 | 63 / 87 / **89** / 89 %, 0.746 (the same) |
| the word search: BM25 on the engine's index, no embeddings endpoint — `hx-fts`, 03:44, `fts` | 30% | 50% | **59%** | 67% | 0.419 | 29 / 47 / **56** / 60 %, 0.390 ([fts_bm25.md](fts_bm25.md)) |

**No arm finds less than PostgreSQL did.** At R@5 the vectors find the same 56
of the 70 answerable questions, the reranked arm one more (63 against 62) and the
word search two more (41 against 39). The five unanswerable questions got an
answer from every arm (5 of 5), as on PostgreSQL. The scorer reproduces each
run's own figures, rank for rank.

Paired question by question with the PostgreSQL arm of its row, of the 70
answerable:

| | vectors | + `rerank-3-lite` | the word search |
|---|---|---|---|
| the gold file at the same rank | 61 | 69 | 47 |
| a higher rank on HelixDB / a lower one | 7 / 2 | 1 / 0 | 14 / 9 |
| R@5: both · only PostgreSQL · only HelixDB | 56 · 0 · 0 | 62 · 0 · **1** | 39 · 0 · **2** |
| R@3: both · only PostgreSQL · only HelixDB | 50 · 0 · **2** | 61 · 0 · **1** | 31 · 2 · 4 |
| R@1: both · only PostgreSQL · only HelixDB | 36 · 0 · 0 | 44 · 0 · **1** | 19 · 1 · 2 |
| R@10: both · only PostgreSQL · only HelixDB | 60 · 0 · 0 | 62 · 0 · **1** | 42 · 0 · **5** |
| the same files in the same order, of 75 answers | 0 | 12 | 0 |
| distinct files in an answer: median (the fewest) | 27 (7), as there | 20, always, as there | 31 (12) against 33 (15) |

- **The vectors find the same questions in another order.** No question
  changes sides at R@1, R@5 or R@10; two come into the first three, and MRR
  moves from 0.634 to 0.641. The answers are not one list: of fifty files,
  the same set on 23 questions. That store scanned exactly under 100,000
  chunks ([design.md](../design.md), "The index appeared past 100,000
  chunks"), so on this corpus **the graph's vector index loses nothing to an
  exact search at R@5** — the same questions, seven ranked higher and two
  lower.
- **The reranker keeps its margin: one question of seventy over the vectors,
  as there.** The answer is twenty files, always. The one gained is in
  `xling`, which is now 10 of 10; the other 19 files of an answer are not
  the same twenty as PostgreSQL's (19 in common at the median), the vectors
  being of another pass.
- **The word search is the engine's own BM25, and the product adds nothing
  to it.** Through the product 30.0 / 58.6 / 67.1 % and MRR 0.419; the
  owner's run of HelixDB 0.0.21's text index outside the product, on
  2026-12-04 — 30 / 59 / 67 %, 0.419 ([agentops_okf.md](agentops_okf.md),
  "Word search in other engines"). pg_search's statement and the product on
  it gave one row in the same way (29 / 56 / 60 %, 0.390). What the graph
  gains over pg_search is in `morph` (8 → 9 of 15) and `paraphrase`
  (11 → 12) at R@5, and five files more by the tenth place; it loses one
  question at R@1 and two at R@3. The engine's tokeniser is another's — an
  identifier splits at `_` and `-` here where pg_search kept it whole, and
  the heading is not matched ([fts_bm25.md](fts_bm25.md) for there) — which
  of the two moved a question was not measured.

## R@5 by category (n = 15, 15, 15, 10, 10, 5), the hits per category

| arm | exact | morph | paraphrase | xling | multi | current |
|---|---|---|---|---|---|---|
| vectors, no reranker — HelixDB | 10 | 11 | 13 | 8 | 10 | 4 |
| the same — PostgreSQL | 10 | 11 | 13 | 8 | 10 | 4 |
| + `rerank-3-lite`, 20 concepts — HelixDB | 11 | 14 | 14 | **10** | 10 | 4 |
| the same — PostgreSQL | 11 | 14 | 14 | 9 | 10 | 4 |
| the word search — HelixDB | 7 | **9** | **12** | 2 | 8 | 3 |
| BM25 through pg_search — PostgreSQL | 7 | 8 | 11 | 2 | 8 | 3 |

`xling` is the word search's limit here as there: a question in one language
whose answer is written in another is crossed by a shared identifier or not
at all.

## The cost of one call

At the store — `BenchmarkX1CallCost`
(`internal/store/x1_cost_bench_test.go`), 200 calls each at 03:46 UTC against
the product's server once the three arms were over: the corpus in memory, the
writes inside a bundle of the benchmark's own (`x1-bench`, left behind).

| call — `limit: 50` for the two searches | p50 | p95 |
|---|---|---|
| a page — `ListConceptsPage`, 20 rows | **3.0 ms** | 3.8 ms |
| a concept write, awaited | **101.1 ms** | 101.8 ms |
| the query log's row, awaited | 101.2 ms | 101.7 ms |
| the same, unawaited — as the product sends it | **1.1 ms** | 1.5 ms |
| the vector search | **292.9 ms** | 324.1 ms |
| the word search | **55.3 ms** | 64.7 ms |

Through `/mcp` — the wall clock from the box over loopback: the bearer check,
the handler, the service, the byte budget and the answer's JSON. The runs
`hx-lat2` (03:51 UTC), `hx-lat3` (03:54) and `hx-lat4` (03:56) were on an
empty server with no embeddings provider, a bundle of small files of the
smoke test's; `hx-lat` (03:44) on the corpus.

| call | run | n | p50 | p95 |
|---|---|---|---|---|
| `memory_list`, 20 rows of the corpus | `hx-lat` | 60 | 6.8 ms | 8.6 ms |
| `memory_list`, 50 rows of the corpus | `hx-lat` | 30 | 11.7 ms | 15.2 ms |
| `memory_get`, one concept | `hx-lat2` | 60 | 4.3 ms | 6.7 ms |
| `memory_put`, a create | `hx-lat2` | 60 | 101.2 ms | 102.8 ms |
| `memory_put`, the same file sent again (not refused) | `hx-lat2` | 30 | 100.9 ms | 101.9 ms |
| `memory_search` by words, `limit: 20`, back to back | `hx-lat3`, `hx-lat4` | 30, 30 | 100.9, 100.9 ms | 101.7, 102.0 ms |
| the same, right after an awaited `memory_put` | the same | 30, 30 | 100.5, 100.2 ms | 102.4, 101.9 ms |
| the same, 150 ms after the previous call | the same | 30, 30 | 51.8, 51.9 ms | 53.2, 54.0 ms |
| `memory_get`, right after a search | `hx-lat4` | 30 | 4.8 ms | 6.1 ms |
| `memory_list`, 20 rows, right after a search | `hx-lat4` | 30 | 5.2 ms | 7.2 ms |

- **A write is 100 ms awaited and 1 ms unawaited, whatever the write**: the
  engine's flush interval, paid once by a request that waits for it. Through
  the product a `memory_put` is the store's 101 ms to the millisecond, and
  the same file sent again costs the same — whether a request reaches the
  engine for it was not looked at. PostgreSQL has no number for a write or a
  page at the store level: nothing to set beside these rows.
- **A search through the product waits after another call, and a plain read
  does not.** By words on a small bundle a `memory_search` costs 100.9 ms
  back to back and 100.5 ms right after an awaited write; 52 ms when it is
  sent 150 ms after the previous call; 23.9 ms on one call of thirty in
  `hx-lat2` — the first of them, after sixty `memory_get` — against 100.7 ms
  on the twenty-nine others. A `memory_get` or a `memory_list` sent right
  after a search costs 4.8 and 5.2 ms, a millisecond over back to back (3.7
  and 4.2). On the corpus the same search is 116 ms through the product and
  55 ms at the store. What was looked at: at the store, 200 word searches back to back,
  no write between two, cost 55 ms at p50 with no such wait, and the
  unawaited row 1.1 ms — so the wait is neither in the ranking nor in the
  row's own call. **Where it is was not found, and it is not explained
  here.** The query log's row is what a search does that a plain read does
  not, but a search right after an awaited write, no row between them, waits
  the same. The measurement that would split the engine's scheduling from the
  product's: the store's `SearchFTS` right after an awaited write and right
  after an unawaited row, on a server with the corpus — the benchmark does
  not show it, its searches come 200 calls after its last write.
- **The vector search is 293 ms against the word search's 55 ms** on the same
  graph, for the same fifty chunks back: one request shape
  (`internal/store/search.go`) — the traversal from the allowed bundles to
  the chunks, sixteen fields projected a hit — that differs in the ranking
  step and in one predicate on the chunks, the vector's model. Which of the
  two carries the 238 ms was not measured. PostgreSQL has no number for the
  product's vector statement: the nearest is an exact scan of a scratch
  build of that store's vector extension — 6.2 ms over 4,096 vectors and
  23.5 ms over 16,384 ([design.md](../design.md)).
- **The word search at the store is 55 ms at p50 against 29 ms on average
  for pg_search's statement**, the same limit and the same corpus — 125 ms
  at most there, 64.7 ms at p95 here ([fts_bm25.md](fts_bm25.md)). Not
  looked into further.

The service's own latency — the query log's `latency_ms`, 75 calls an arm,
the providers' calls included (the query's embedding through OpenRouter; the
reranker's):

| mode | p50 | p95 | at the least | at the most | mean |
|---|---|---|---|---|---|
| `vector` (`hx-vectors`) | 829 ms | 29.1 s | 491 ms | 46.2 s | 5.4 s |
| `vector+rerank` (`hx-rr3`) | 1 434 ms | 9.5 s | 752 ms | 15.1 s | 2.7 s |
| `fts` (`hx-fts`) | 116 ms | 139 ms | 93 ms | 149 ms | 117 ms |

The runner's wall for the 75 questions: 411.9 s, 209.9 s and 15.3 s. On
PostgreSQL the same three through the product were 312–458 / 1770–2760 ms,
755–770 / 2370–2860 ms and 316–377 / 390–520 ms (p50 / p95,
[rerank.md](rerank.md), 2026-12-04 — its word search had `rerank-3-lite`
configured and no embeddings endpoint). **Both arms with a provider are
slower on the graph: 829 ms against 312–458 at p50 for the vectors, 1 434
against 755–770 reranked.** Of the vector arm's 829 ms the store's call is
293 ms, measured on the same graph; the rest is the query's embedding call,
the service's re-scoring and the answer, and was not split. The server's log
of that arm has no line about the provider (start, the relink pass, stop);
the slowest call took 46 s, and this run gave an embeddings request 120 s
(`CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`, set for the import).

## The import

| | HelixDB, 2026-12-05 | PostgreSQL |
|---|---|---|
| the 898 files stored, their chunks pending | **15 s** — the import began at 03:21:49, `bundle imported` at 03:22:04 | 5.7–6.7 s for the 899, no embeddings endpoint ([fts_bm25.md](fts_bm25.md)) |
| the import's wall, the vectors made in it | 361 s the first time, **703 s** the second | 339 s ([rerank.md](rerank.md)) |

The files are written unawaited with one awaited write at the end, so the
flush interval is not paid a file: about 17 ms a file. **Two to three
times PostgreSQL's, and not looked into further.** The rest of the wall is
the embedding pass, and it is the provider's: the second import's took 688 s
(`bundle imported` to the end), and the same 5,758 chunks cost 0.0062 USD the
first time and 0.0326 the second — OpenRouter's routing that morning, not
looked into.

## Cost in API

`/api/v1/credits`, `usage`, before and after: 5.671024921 → 5.720311601 —
**0.049 USD** for the run: the two imports 0.0062 and 0.0326, the three arms
0.0105 (the reranker alone was 0.010 a pass on PostgreSQL's run,
[rerank.md](rerank.md)).

## Caveats

One corpus and 70 answerable questions: a question is 1.4 points, and every
difference from PostgreSQL here is one or two questions, except the word
search's five at R@10. The vectors were made in another pass than
PostgreSQL's — each import embeds anew, through a provider that may route
otherwise — and PostgreSQL kept them as `halfvec`, the graph as `f32`: two
reasons for two vector orders, not told apart. The gold is strict. The server
kept its graph in memory: with a data directory (`HELIX_DATA_DIR`) a page and
a search may cost more and an awaited write depends on the disk — none of
that is measured, and the flush interval is the engine's default, not varied.
Another step's workload was on the host during the arms. Not measured: a
scale other than 5,758 chunks, the local
models of [rerank.md](rerank.md), a decoy bundle beside the corpus (the
56 % → 46 % of [fts_bm25.md](fts_bm25.md) there), the lenient gold.
The hybrid of the two searches was measured after this page (2026-12-05,
through the product, the same questions and the same scorer): fused by
reciprocal rank it scored R@5 75.7 % and MRR 0.566 against the vectors'
80.0 % and 0.637 — below at every cut, seven questions down at R@1 — and
by the rule written before the run it is neither the default nor in the
tree: the mode left the code, and this page and the step's report keep
the numbers it earned.

## Reproducing

A HelixDB server of the pinned image, its graph in memory; `capsa import
--dir <the 899 files> --slug agentops-okf --wrap` with
`CAPSA_EMBEDDINGS_BASE_URL` on OpenRouter and the default model; `capsa
serve` with `CAPSA_RERANK_BASE_URL` on OpenRouter and
`CAPSA_RERANK_MODEL=mongodb/rerank-3-lite`, then without them and without an
embeddings endpoint; one `memory_search` a question with `limit: 50`, scored
by [recompute_agentops.py](../../scripts/recompute_agentops.py) — the R@5 by category among
it. The paired counts are that scorer's rank of two answers side by side,
question by question. The store's calls: `go test ./internal/store/ -run
'^$' -bench X1CallCost -benchtime 200x` against the same server
(`X1_HELIX_URL`, `X1_BUNDLE=agentops-okf`, `X1_EMBED_MODEL=<the model>`); the
calls over `/mcp` as in [rerank.md](rerank.md). The scripts and the answers
are the owner's material, like the questions.
