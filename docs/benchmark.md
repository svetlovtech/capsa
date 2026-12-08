# The benchmark

Every figure the README's «Quality and cost» quotes is held here, copied from the run that measured it: nothing is rounded anew and nothing is claimed that was not measured. A row names its conditions — the model, the width, the embedding recipe, the corpus and the day of the run; a measurement without its day is not one. No question's text, no path and no chunk is written here: aggregates and ids alone. A question set that references private documents is not in the tree and never was.

## The method

**Measured through the product.** A figure is the answer of the search an agent gets — the call `memory_search` makes, in process (`capsa eval run`), or over `/mcp` — never a spike's own loader over exported vectors. The import is the product's (`capsa import`), the chunker is the OKF one, and the scorer's definitions are those of `scripts/recompute_agentops.py`, ported to the letter in `internal/eval`.

**The corpora.** (1) A private OKF bundle — 899 files imported as 898 concepts, 5,758 chunks, 534 edges — and its 75 blind questions, written by an agent that knew none of the retrieval methods: 70 answerable, each with one gold file, and 5 unanswerable. The question set is not published. Two gold sets exist, *strict* (the file the author named) and *lenient* (any file that contains the answer); every figure here is on the strict one. Six categories: exact (15), morph (15), paraphrase (15), xling (10), multi (10), current (5). One question of 70 is 1.4 points. (2) LoCoMo: ten conversations, 272 sessions, 5,882 turns, 1,986 questions — 1,535 answerable and 446 adversarial — asked per conversation and pooled; the answer quality on a seeded sample of 160 questions. (3) Two test sets of BEIR: NFCorpus (323 questions, 3,633 documents, 5,897 chunks) and SciFact (300, 5,183, 7,608). (4) RuBQ 2.0: 56,952 paragraphs of Russian Wikipedia as 67,357 chunks, 2,138 questions.

**The metrics.** R@k is file-level recall: a hit is a gold file among the first *k* distinct files of the answer, in answer order — the file, never the chunk. MRR@10 averages the reciprocal rank of the first hit over the answerable questions, zero for a miss or a rank past ten. A negative question is left out of the recall and counted when its answer returned anything. nDCG@10 (BEIR) keeps the order of a document's first hit and discounts it by the test split's own relevance grades. The answer accuracy is a judge's verdict: a generative model — the harness's to call (`scripts/locomo.py judge`), never capsa's — grades each answer against the release's reference answer and replies `CORRECT` or `WRONG`. Paired counts (W / T / L) set two arms' answers side by side, question by question.

**The splits.** A public set's figure is the whole set's. `eval/splits/<set>.json` says, before any run, which 20 % of a set is dev — where a recipe may be tuned — and which is holdout — where its number is read: seed 42, stratified by the category and, on LoCoMo, by the conversation (`scripts/eval_split.py`). One answerable question is 0.08 points of R@5 on LoCoMo, 0.4 on NFCorpus and on SciFact.

**The gate.** A threshold is written before a run, never after its result is known. `capsa eval compare` exits 1 when R@5 or MRR@10 dropped by more than `--max-drop-r5` questions — 1 by default, the noise of a second import; 0 for a gate on one import. `--gate FILE` judges the holdout's questions by a file committed before the run it judges: a set, a metric (`R@5` or `MRR@10`), an arm, `max_drop_questions` and the decision either verdict brings; the run records the file's SHA-256 and refuses another content, another arm or another set. A gate is never edited after its run.

**On a corpus of your own.** A question set is a JSON list of `{id, question, category, gold}`, passed by path. Measure the arm of today, change what you want judged, measure again, compare:

```bash
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector -o out/before
# the change: CAPSA_EMBEDDINGS_MODEL, a width, a recipe — then `capsa index`
capsa eval run --slug NAME --no-import --questions SET.json --mode vector -o out/after
capsa eval compare out/before/last.json out/after/last.json            # the paired counts, the drop
capsa eval compare out/before/last.json out/after/last.json --split eval/splits/locomo.json --gate gate.json
capsa eval score --questions SET.json HITS.json -o scored.json         # a kept answer, the same document
```

## The search modes on the graph

HelixDB 3.9.0 (the image `v0.0.21`), the private corpus, one `memory_search` a question with `limit: 50`, 2026-12-05.

| Search mode | R@1 | R@3 | R@5 | R@10 | MRR@10 | Conditions |
|---|---|---|---|---|---|---|
| Vectors, no reranker | 51 % | 74 % | **80 %** | 86 % | 0.641 | `qwen3-embedding-8b`, 1024 wide, recipe `v1`, through a hosted provider |
| The same with the cross-encoder `rerank-3-lite` — the best chunk of each of the first 20 concepts (opt-in) | 64 % | 89 % | **90 %** | 90 % | 0.761 | the same vectors, the reranker's call added |
| The word search: BM25 on the engine's own index, no embeddings endpoint | 30 % | 50 % | **59 %** | 67 % | 0.419 | no model, nothing billed |
| The fusion of the two, reciprocal-rank fusion in Go — measured and not shipped | — | — | 75.7 % | — | 0.566 | `qwen3-embedding-8b`, 2026-12-05; the vectors of that run: 80.0 % / 0.637 |

Through the product the word search is 30.0 / 58.6 / 67.1 % and MRR 0.419, and the engine's index asked outside the product on the same corpus gave the same figures (30 / 59 / 67 %, 0.419): the product adds nothing to the engine's BM25. The fusion is below the vectors at every cut, seven questions down at R@1, and is neither the default nor in the tree.

R@5 by category (hits, of 15 · 15 · 15 · 10 · 10 · 5): vectors 10 · 11 · 13 · 8 · 10 · 4; with `rerank-3-lite` 11 · 14 · 14 · 10 · 10 · 4; the words 7 · 9 · 12 · 2 · 8 · 3. `xling` is the word search's limit: a question in one language whose answer is written in another is crossed by a shared identifier or not at all.

## The recipes, the widths and the presets

`qwen3-embedding-8b` on the graph, the private corpus, no reranker unless named, 2026-12-05:

| Recipe · width · reranker | R@1 | R@3 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| `v1` · 1024 · none | 51.4 | 74.3 | 80.0 | 85.7 | 0.641 |
| `v1` · 1024 · `rerank-3-lite` | 64.3 | 88.6 | 90.0 | 90.0 | 0.761 |
| `v2` · 1024 · none — the recipe shipped | 64.3 | 85.7 | 88.6 | 94.3 | 0.749 |
| `v2` · 1024 · `rerank-3-lite` | 64.3 | 84.3 | 85.7 | 85.7 | 0.737 |
| `v1` · 512 · none | 50.0 | 74.3 | 80.0 | 85.7 | 0.630 |
| `v1` · 256 · none | 44.3 | 72.9 | 78.6 | 84.3 | 0.591 |
| the words, `CAPSA_FTS_NORM` off | 30.0 | 50.0 | 58.6 | 67.1 | 0.419 |
| the words, `CAPSA_FTS_NORM` on | 30.0 | 52.9 | 61.4 | 68.6 | 0.429 |
| the words, on, + `rerank-3-lite` | 52.9 | 74.3 | 75.7 | 77.1 | 0.638 |

The reranker inverts the order of the recipes (85.7 against 88.6 on `v2`) and is not below `v2` alone, so it stays out of the shipped values; the Russian normalisation of the words reads 61.4 against 58.6 and loses two questions where one is allowed, so it stays opt-in.

**The presets** — a named choice of a recipe, a model, its width and a reranker or none; the private corpus on the graph, 2026-12-05 and 2026-12-06:

| Preset | What it is | R@5 / MRR@10 | USD per 1,000 searches | p50 / p95 |
|---|---|---|---|---|
| `local` | a local model; nothing leaves the host, nothing is billed | not measured through the product | 0 | not measured |
| `cheap` | recipe `v2`, the default model `pplx-embed-v2` at 1024 wide — the shipped values, nothing to set | **84.3 % / 0.701** | 0.04 | 0.68 s / 0.91 s |
| `best` | recipe `v1` of `qwen3-embedding-8b` with `rerank-3-lite` — the highest R@5 measured | 90.0 % / 0.761 | 0.14, plus the query's embedding | 1 434 ms / 9.5 s |

`best` is the highest recall measured, whatever it costs — an arm with the cross-encoder, which is not adopted: it stays opt-in and off by default (the owner's decision of 2026-12-07). `cheap` is the default's arm, and **its rule is read among the first eight distinct files of an answer** (2026-12-05 and 2026-12-07, «The first eight distinct files» below): the arm that finds within one question of the best measured cut — 64 of 70 against 65 — at the lowest latency of the line-up, 679 ms at p50, with weights small enough to run on a CPU. Among the first five the default is three questions behind, 59 against 62. The page the tool answers by default is eight distinct files whenever the answer has them since 2026-12-07 — one chunk of a concept among its first eight hits — the cuts of the table are read from answers of fifty hits, whose pool is wider than a page of eight asks and is re-scored on its own, so the default page's own figures are not measured: its cut at eight is neither the table's nor bounded by it; under the rule before it such a page held as few as three distinct files, and was not measured either. It is **not** the least expensive arm a token: `qwen3-embedding-8b` lists at 0.01 USD per 1M against its 0.02. For the former default, `qwen3-embedding-8b`, `cheap` is 88.6 % / 0.749, 0.033 USD per 1,000 searches and 0.9 s / 1.8 s at 1024 wide under recipe `v2`. **The default model is `pplx-embed-v2` since 2026-12-06**, by the owner's decision of that day: open weights under MIT, so the same model runs on a host of one's own; the fastest arm of the line-up; about 0.02 USD a million tokens. **The owner's ruling of 2026-12-07 keeps it**: among the first five it finds R@5 84.3 % and MRR@10 0.701 against the former default's 88.6 % and 0.739 — one question won and four lost of 70 — and among the first eight distinct files no measured arm is ahead of it by more than one question, the 9b of its own family included (R@5 88.6 % and MRR@10 0.732; 63 of 70 at that cut; 688.5 ms at p50).

**The local weights and the hosted service give the same vectors** (2026-12-06): a cosine of 0.997 at the median between the two on the probe's texts, and the same six of nine misses on the probe's questions — a difference of serving, named; no text reaches 0.999.

**The width of the default model: 512 against 1024** — `pplx-embed-v2`, recipe `v2`, the private corpus, one run on 2026-12-06; in parentheses the count of 70:

| Width | R@1 | R@3 | R@5 | R@10 | MRR@10 | A search, p50 / p95 |
|---|---|---|---|---|---|---|
| 1024 | 58.6 (41) | 78.6 (55) | 84.3 (59) | 92.9 (65) | 0.701 | 587 / 764 ms |
| 512 | 48.6 (34) | 74.3 (52) | 81.4 (57) | 88.6 (62) | 0.633 | 474 / 615 ms |

The first place is lost on seven questions of 70 and won on none (0 / 34 / 7 at R@1); MRR@10 is 0.065 lower at 512, a 95 % bootstrap interval of [−0.110, −0.027]. On the two public sets, recipe `v1` (the same day): NFCorpus nDCG@10 0.379 at 1024 against 0.369 at 512, SciFact 0.755 against 0.756 — 512 is never better and clearly worse on the private corpus. **1024 is the shipped width.** A vector half as wide: 11.8 MB for the benchmark's 5,758 chunks against 23.6 MB at 1024 (4 bytes × width × chunks — arithmetic, not a file the in-memory server wrote), and the store's vector search answers in 210 ms at p50 against 293 (−28 %) under `qwen3-embedding-8b`, recipe `v1`.

## The line-up of embedding models

Seven models on the graph, each on a server of its own; recipe `v2`, 1024 wide, no reranker, the private corpus; one run on 2026-12-05 (21:17–21:55 UTC), `google/gemini-embedding-001` the night after — and the 9b of the default's family on 2026-12-07 (21:37–21:42 UTC), one run under the same recipe, width and conditions. W / T / L is paired at R@5 against `qwen3-embedding-8b`, the default of that day, over the 70 answerable questions; the 9b's is against `pplx-embed-v2-context-0.6b`, the default. Prices are the hosted router's list, USD per 1M input tokens, read on 2026-12-05, the 9b's on 2026-12-07; tokens and cost are counted at the endpoint.

| Model | R@5 / MRR@10 | W / T / L of 70 | A search, p50 / p95 | The corpus embedded | USD per 1M | The query's embedding, USD per 1,000 |
|---|---|---|---|---|---|---|
| `qwen/qwen3-embedding-8b` | 88.6 % / 0.739 | — | 891 ms / 1 827 ms | 350 s, 0.0205 USD | 0.01 | 0.0005 |
| `perplexity/pplx-embed-v2-context-9b` — measured 2026-12-07 | 88.6 % / 0.732 | 3 / 59 / 0, against the 0.6b | 688.5 ms / 773.3 ms | 195.8 s, 0.2089 USD | 0.12 | 0.0035 |
| `google/gemini-embedding-2` | 85.7 % / 0.707 | 3 / 57 / 5 | 879 ms / 1 009 ms | 232 s, 0.3528 USD | 0.20 | 0.0069 |
| `google/gemini-embedding-001` | 85.7 % / 0.669 | 2 / 58 / 4 | 1 272 ms / 1 353 ms | 376 s, 0.2646 USD | 0.15 | 0.0041 |
| `perplexity/pplx-embed-v2-context-0.6b` | 84.3 % / 0.701 | 1 / 58 / 4 | **679 ms / 913 ms** | **165 s**, 0.0348 USD | 0.02 | 0.0006 |
| `baai/bge-m3` | 82.9 % / 0.668 | 2 / 56 / 6 | 869 ms / 1 217 ms | 254 s, 0.0164 USD | 0.01 | 0.0003 |
| `qwen/qwen3-embedding-4b` | 80.0 % / 0.672 | 0 / 56 / 6 | 1 276 ms / 3 331 ms | 337 s, 0.0380 USD | 0.02 | 0.0010 |
| `mongodb/voyage-4-lite` | 78.6 % / 0.652 | 0 / 55 / 7 | 751 ms / 888 ms | 212 s, 0.0377 USD | 0.02 | 0.0006 |

Every cut of the same run (R@1 · R@3 · R@5 · R@10, MRR@10): `qwen3-embedding-8b` 62.9 · 87.1 · 88.6 · 94.3, 0.739; `gemini-embedding-2` 58.6 · 81.4 · 85.7 · 91.4, 0.707; `gemini-embedding-001` 52.9 · 80.0 · 85.7 · 88.6, 0.669; `pplx-embed-v2-context-0.6b` 58.6 · 78.6 · 84.3 · 92.9, 0.701; `bge-m3` 55.7 · 75.7 · 82.9 · 90.0, 0.668; `qwen3-embedding-4b` 55.7 · 78.6 · 80.0 · 90.0, 0.672; `voyage-4-lite` 54.3 · 71.4 · 78.6 · 88.6, 0.652. Of the seven served that day no model found as much at any cut as `qwen3-embedding-8b`: the nearest in quality is twenty times its price, the nearest at twice its price loses four questions. `pplx-embed-v2` is the fastest arm of the day — 165 s for the corpus against 350 s, 679 ms against 891 ms at p50. Six questions no arm of any pair finds at R@5. The five unanswerable questions got an answer from every model: no model tells them apart.

**The 9b of the default's family** (2026-12-07): every cut 58.6 · 87.1 · 88.6 · 94.3, 0.732 — the one arm that draws with `qwen3-embedding-8b`, equal at three, five and ten and behind it at one (58.6 against 62.9, MRR@10 0.732 against 0.739), at twelve times its price a token; it embeds the corpus in 195.8 s against 350 s and answers in 773.3 ms at p95 against 1 827 ms. Paired against the 0.6b of 2026-12-05 (`capsa eval compare`): at R@5 59 found by both, 3 by the 9b alone, none by the 0.6b alone; at R@1 37 · 4 · 4; at R@10 65 · 1 · 0; 21 ranks moved of 70, no regression. By category at R@5 (0.6b → 9b): exact 73.3 → 80, morph 73.3 → 80, current 80 → 100; paraphrase 93.3, xling 90 and multi 100 as they were. Its measured cost was 0.209 USD: the documents 0.2089, the 75 queries 0.0003 — 0.0035 USD a thousand searches. `pplx-embed-v2` stays the fastest arm of the line-up: 679 ms against the 9b's 688.5 ms at p50.

**The price per 1M tokens written** is measured for the two defaults: 0.0108 USD for `qwen3-embedding-8b` (a pass of 1.899M tokens, 0.0205 USD) and 0.020 for `pplx-embed-v2` (a pass of 1,742,892 prompt tokens, 0.0349 USD, in the width's run of 2026-12-06). With a local endpoint it is 0.

### The first eight distinct files

R@k counts a hit wherever the gold file sits among the first *k* **distinct files** of an answer (`internal/eval/score.go`: the rank of the gold among the distinct paths of the fifty hits a question gets with `limit: 50`). An agent reads a page, so the same runs are read again by that rank — hits of 70 at each cut, the private corpus, recipe `v2`, 1024 wide, no reranker, one `memory_search` a question with `limit: 50`: the line-up of 2026-12-05, the 9b on 2026-12-07. **A page of eight hits holds this cut's files since 2026-12-07.** `memory_search` answers chunk hits (`limit`, 1 to 50, eight by default: [mcp.md](mcp.md) §6), and `diversify` keeps one chunk of a concept among the first eight hits (`internal/service/search.go`), so the page the tool answers by default is eight distinct files whenever its candidate pool holds them. **The table's cuts are not the default page's own:** they are read from answers of fifty hits, whose pool (`limit × 4`: 200 candidates) is wider than a page of eight asks (32) — a concept that fills a page's pool leaves the page shorter than eight, and the re-scoring (`lexRerank`'s boost and the sort) orders each pool on its own, so a file can sit on the page and outside the table's cut, or the reverse: the page's own figures are not measured, and its cut at eight is neither the table's nor bounded by it. Under the rule before — two chunks of a concept among the first five, nothing capped after — such a page held as few as three distinct files, and was not measured either. A file's rank among the distinct ones of an answer does not move with the rule — a hit that is the first of its concept is never skipped under either — but the set of files in an answer can grow: a file the old rule's duplicates pushed past the fiftieth hit may enter it, so a figure can only rise, and none was measured again. The figures are read from the fifty-hit answers, whose candidate pool is wider than a page of eight asks (`limit × 4`, [design.md](design.md) §3): the page as the tool returns it is not measured apart from them.

| Cut — the gold's rank among the distinct files, at most | `pplx-embed-v2-context-0.6b`, the default | `pplx-embed-v2-context-9b` | `qwen3-embedding-8b` |
|---|---|---|---|
| 1 | 41 | 41 | 44 |
| 3 | 55 | 61 | 61 |
| 5 | 59 | 62 | 62 |
| 8 | **64** | 63 | 65 |
| 10 | 65 | 66 | 66 |
| 50 | 66 | 67 | 67 |

| Arm of the line-up | Hits of 70 among the first eight distinct files |
|---|---|
| `qwen/qwen3-embedding-8b` | 65 |
| `perplexity/pplx-embed-v2-context-0.6b` — the default | 64 |
| `google/gemini-embedding-2` | 63 |
| `perplexity/pplx-embed-v2-context-9b` | 63 |
| `google/gemini-embedding-001` | 62 |
| `baai/bge-m3` | 62 |
| `mongodb/voyage-4-lite` | 60 |
| `qwen/qwen3-embedding-4b` | 58 |

Paired at eight, the 9b against the 0.6b: one won, 67 tied, two lost. The word search (BM25) is 35 at three, 41 at five and 47 at ten — its R@3, R@5 and R@10 in the first table of this page. The arm of the cross-encoder — `qwen3-embedding-8b`, recipe `v1`, with `rerank-3-lite`, 2026-12-05: conditions no row of this section's tables has — finds 63 at five and 63 at ten. Two questions no arm of the line-up finds in its first fifty; at five, four.

**The reading.** The cuts up to five differ by where in the answer the gold file sits: at fifty the three arms find 66, 67 and 67 of 70, so a short cut measures the order as much as the finding. Among the first eight distinct files the default is behind `qwen3-embedding-8b` by one question (64 against 65) and ahead of every other arm; among the first five it is behind by three (59 against 62); and the page of eight hits the tool answers by default holds one chunk of a concept among its first eight since 2026-12-07; its own figures are not measured — the table's cuts are read from a wider pool — and under the rule before it was not measured either. The word search is eighteen questions behind it at ten (47 against 65).

## Latency and price of a search

`qwen3-embedding-8b` on the graph, the private corpus; the service's time is the query log's own over 75 calls, the provider's call included; the store's call is 200 calls; 2026-12-05:

| Arm | The service, p50 / p95 | The store's call, p50 / p95 | The query's embedding, USD per 1,000 searches | An import of the 5,758 chunks |
|---|---|---|---|---|
| `v1` · 1024 · none | 829 ms / 29.1 s | 293 / 324 ms | 0.003–0.033 | 0.0062–0.0326 USD, 361–703 s |
| `v1` · 1024 · `rerank-3-lite` | 1 434 ms / 9.5 s | the same | the same, and the reranker's 0.14 | the same |
| `v1` · 512 · none | 1 448 / 7 202 ms | 210 / 244 ms | at most 0.015 | 0.0191 USD, 429.0 s |
| `v1` · 256 · none | 763 / 10 074 ms | 151 / 171 ms | at most 0.017 | 0.0177 USD, 432.6 s |
| the words | 15.3 s for the 75 questions | 55 ms at p50 | 0 | no vector to make |

The slowest call of that morning took 46 s — a hosted embeddings provider; the least of the vector arm was 491 ms, the most 46.2 s, its mean 5.4 s. **Two hosted runs of the same query's embedding differ ten times** (0.003 and 0.033 USD per 1,000) for a reason not measured. The reranker cost about 0.010 USD for 75 questions on `v1` — 0.13 per 1,000; 0.14 is the same figure at 0.00014 a query. The query's embedding, from the 75 calls' own cost on 2026-12-05: 0.0005 USD per 1,000 searches for the default of that day. The pass over the 5,758 chunks cost 0.0062 and 0.0326 USD on two imports of one morning — the provider's routing, not looked into.

## The cost of one call at the store

The private corpus in memory, 200 calls each, `limit: 50` for the two searches, 2026-12-05:

| Call | p50 | p95 |
|---|---|---|
| A page, 20 rows | **3.0 ms** | 3.8 ms |
| A concept write, awaited | **101.1 ms** | 101.8 ms |
| The query log's row, awaited | 101.2 ms | 101.7 ms |
| The same, unawaited — as the product sends it | **1.1 ms** | 1.5 ms |
| The vector search | **292.9 ms** | 324.1 ms |
| The word search | **55.3 ms** | 64.7 ms |

A write is 100 ms awaited and 1 ms unawaited, whatever the write: the engine's flush interval, paid once by a request that waits for it. Through `/mcp` a `memory_put` is the store's 101 ms to the millisecond. On the corpus the word search is 116 ms through the product and 55 ms at the store; on a small bundle a search costs 100.9 ms back to back and 52 ms when it is sent 150 ms after the previous call — a search waits after another call and a plain read does not; where the wait is was not found. The vector search is 293 ms against the word search's 55 ms on the same graph, for the same fifty chunks back; which of the request's two differences carries the 238 ms was not measured. Through the product, the vector arm's 829 ms is the store's 293 ms and the query's embedding call, not split further. The vector search is 293 ms against the word search's 55 ms; both are one request shape (`internal/store/search.go`).

**The import.** The 898 files are stored in 15 s, their chunks pending — about 17 ms a file, the flush interval not paid a file. The wall with the vectors made in it was 361 s the first time and 703 s the second; the rest is the embedding pass, and it is the provider's.

## The public sets

**BEIR, hosted models** — recipe `v1`, 1024 wide, no reranker, `limit: 50`; one run on 2026-12-06 (08:06–09:27 UTC) for `qwen3-embedding-8b` and `bge-m3`, the default model's two rows from the width's arms of the same day. The BM25 is the BEIR paper's own (documents, not chunks); "the board" is the MTEB leaderboard's nDCG@10 for the model on that set, read on 2026-12-05.

| Set | Model | nDCG@10 | R@5 | R@10 | MRR@10 | BM25, published | The board's own |
|---|---|---|---|---|---|---|---|
| NFCorpus | `qwen3-embedding-8b` | **0.411** | 71.8 | 77.4 | 0.621 | 0.325 | 0.4145 |
| NFCorpus | `baai/bge-m3` | 0.333 | 65.0 | 70.9 | 0.544 | 0.325 | 0.3141 |
| NFCorpus | `pplx-embed-v2-context-0.6b` — the default | 0.379 | 70.3 | 75.2 | 0.595 | 0.325 | absent from the board |
| SciFact | `qwen3-embedding-8b` | **0.767** | 85.0 | 90.0 | 0.736 | 0.665 | 0.7846 |
| SciFact | `baai/bge-m3` | 0.607 | 68.7 | 74.3 | 0.579 | 0.665 | 0.6437 |
| SciFact | `pplx-embed-v2-context-0.6b` — the default | 0.755 | 82.7 | 87.3 | 0.726 | 0.665 | absent from the board |

The default model is over the published BM25 on both sets and over `bge-m3` on both; the former default, `qwen3-embedding-8b`, reaches 0.411 and 0.767.

**BEIR, the words and a local model** — HelixDB `v0.0.21`, `all-minilm:22m` at 384 wide on a CPU, recipe `v1`, `limit: 50`, no reranker, 2026-12-05:

| Set | Search | R@5 | R@10 | MRR@10 | nDCG@10 | BM25, published |
|---|---|---|---|---|---|---|
| NFCorpus · 323 questions | Word | 61.6 % | 68.1 % | 0.497 | 0.29745 | 0.325 |
| NFCorpus · 323 questions | Vector | 64.4 % | 70.6 % | 0.522 | 0.32486 | 0.325 |
| SciFact · 300 claims | Word | 72.7 % | 79.0 % | 0.605 | 0.64156 | 0.665 |
| SciFact · 300 claims | Vector | 75.3 % | 81.3 % | 0.635 | 0.67097 | 0.665 |

A small local model reaches nDCG@10 0.325 and 0.671; the word search 0.297 and 0.642. Over dev and over holdout the vectors move by three questions of R@5 on NFCorpus and lose two on SciFact, the words by one and by none. These are English retrieval sets, not memory: they say where the search stands among retrieval systems, not how well it answers an agent.

## LoCoMo: session retrieval and the answer quality

**The retrieval** — 2026-12-05, `all-minilm:22m` at 384 wide on a CPU, recipe `v1`, 50 chunk hits; the reranked arm is a local 8-bit TinyBERT cross-encoder over the best chunk of each of up to 20 candidate documents; 1,535 answerable questions:

| Pool | Arm | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|
| Per conversation | Literal grep | 36.9 % | 60.6 % | 0.225 |
| Per conversation | Word (BM25) | 87.5 % | 94.6 % | 0.733 |
| Per conversation | Vector | 76.0 % | 87.5 % | 0.565 |
| Per conversation | Vector + TinyBERT | 80.9 % | 89.8 % | 0.667 |
| Pooled | Literal grep | 19.3 % | 27.9 % | 0.123 |
| Pooled | Word (BM25) | 84.9 % | 92.6 % | 0.724 |
| Pooled | Vector | 73.3 % | 84.5 % | 0.542 |
| Pooled | Vector + TinyBERT | 79.0 % | 87.5 % | 0.651 |

Chance is 23.72 % at R@5 per conversation and 2.52 % pooled. For multi-hop questions the order changes: pooled, the reranked vectors find 82.3 % against the word search's 70.9 %.

**The answer quality** — 160 questions (seed 2026: 29 multi-hop, 33 temporal, 9 open-domain, 89 single-hop, over the ten conversations); the answering model and the judge are one model, `z-ai/glm-5.3-flash` through a hosted router at 0.150 USD a million prompt tokens and 0.500 a million completion tokens, its list read on 2026-12-06; 0.54 USD in all. capsa's ranking is the word search's, 50 chunk hits per conversation, its first five distinct sessions; a reply that said neither word is not judged and leaves the denominator (three of 480):

| Arm | Answer correct | Multi-hop (29) | Temporal (33) | Open-domain (9) | Single-hop (89) | Evidence in the context | Prompt tokens an answer | USD a question |
|---|---|---|---|---|---|---|---|---|
| No memory — the question alone | 0.6 % | 0.0 % | 0.0 % | 0.0 % | 1.1 % | 0 % | 61 | 0.0001 |
| capsa — the word search's first five sessions | **75.9 %** | 27.6 % | 74.2 % | 77.8 % | 92.1 % | 80.0 % | 4,521 | 0.0008 |
| The full context — a 16,000-token window | 58.5 % | 50.0 % | 45.5 % | 77.8 % | 64.0 % | 63.1 % | 14,955 | 0.0025 |

Given the evidence, both answer — capsa 114 of 128, the window 83 of 101 — and without it a few (6 of 30, 10 of 58). The window is filled longest first with no look at the question. Retrieval alone, pooled: the word search's first five sessions hold the evidence of 84.8 % of the questions at about 4,280 tokens; a 128,000-token window of 57.8 % at 127,423 tokens; the whole corpus, 272 sessions of 232,849 tokens by the estimate (a text's bytes over four), of 100 %.

## RuBQ 2.0

56,952 paragraphs of Russian Wikipedia as 67,357 chunks in one bundle; 2,138 questions of 2,910 scored (444 of the development split, 1,694 of the test), asked in Russian verbatim; HelixDB `v0.0.21` with the compose file's 5 ms flush interval; the vector arm `intfloat/multilingual-e5-small` at 384 wide, recipe `v1`, with the model's own prefixes; the reranker a local multilingual cross-encoder; 2026-12-05:

| Arm | R@5 | R@10 | MRR@10 |
|---|---|---|---|
| Chance, computed analytically | 0.01494 % | 0.02987 % | 0.00008751 |
| BM25 | 40.1 % | 50.3 % | 0.286 |
| BM25 with the Russian normalisation (`CAPSA_FTS_NORM`) | 52.2 % | 63.0 % | 0.366 |
| Vector | 57.3 % | 62.0 % | 0.462 |
| Vector + reranker | 59.5 % | 63.5 % | 0.493 |

The normalisation is worth 12.1 points of R@5 here and stays opt-in: on the private corpus it loses two questions where one is allowed.

## The resources

One GitHub Actions runner of four vCPUs, 15.61 GiB, synthetic bundles of 1,000 and 10,000 concepts, a fresh pair of servers and an empty data directory for each run, 1, 8 and 32 clients admitted for five minutes a level, every client on one connection to `/mcp`; the vector arms `all-minilm:22m` at 384 wide on a CPU; 2026-12-05. The table is the 32-client stage:

| Corpus | Search | capsa peak MiB | HelixDB peak MiB | Search p95 ms | Errors / calls |
|---|---|---|---|---|---|
| 1,000 | Word | 37.2 | 522.5 | 1189.96 | 94 / 7,516 |
| 10,000 | Word | 29.2 | 575.9 | 3840.98 | 0 / 3,901 |
| 1,000 | Vector | 35.2 | 429.9 | 1649.27 | 16 / 6,552 |
| 10,000 | Vector | 31.4 | 830.6 | 5129.75 | 0 / 2,996 |

From idle to that stage capsa goes from 16.2 MiB to 37.2 and HelixDB from 68.2 MiB (the 10,000 vector run, idle) to 830.6. Every error is a task claim and its follow-on update on the 1,000-concept corpus, under 32 clients at once — measured before a claim was sent again within a budget of time; the stage read again after that change: 1,454 calls, 2 errors (0.1 %).

`memory_search`, p50 / p95 / p99 in ms, by clients:

| Run | 1 client | 8 clients | 32 clients |
|---|---|---|---|
| 1,000 concepts, words | 98.66 / 99.74 / 100.59 | 100.81 / 200.65 / 284.35 | 688.81 / 1189.96 / 1394.79 |
| 10,000 concepts, words | 199.33 / 200.56 / 300.36 | 491.38 / 697.30 / 708.09 | 2515.87 / 3840.98 / 4128.07 |
| 1,000 concepts, vectors | 98.80 / 99.89 / 100.35 | 201.74 / 388.04 / 408.40 | 1095.53 / 1649.27 / 1857.96 |
| 10,000 concepts, vectors | 401.35 / 402.51 / 403.65 | 895.97 / 1203.33 / 1314.91 | 3063.57 / 5129.75 / 6075.40 |

`memory_put`, awaited, at 32 clients: p50 1651.72 ms on 1,000 concepts by words, 2870.61 by vectors, 5803.99 on 10,000 by words and 7640.92 by vectors — a write awaited seconds at that load.

## The store before the graph

History, under its own label and never beside a row above: the same corpus and questions through the product on 2026-12-04, pg_search 0.27.1 on PostgreSQL 17.12, the store the graph replaced.

| Arm — the store before the graph | R@1 | R@3 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| Vectors, no reranker | 51 % | 71 % | 80 % | 86 % | 0.634 |
| + `rerank-3-lite`, the best chunk of 20 concepts | 63 % | 87 % | 89 % | 89 % | 0.746 |
| + Cohere `rerank-5-fast`, 20 concepts | 60 % | 87 % | 87 % | 90 % | 0.725 |
| + `qwen3-reranker-8b`, 20 concepts | 61 % | 81 % | 89 % | 89 % | 0.716 |
| + `rerank-3-lite`, the first 20 chunks — the rule before | 61 % | 83 % | 84 % | 84 % | 0.720 |
| The words: BM25 through pg_search | 29 % | 47 % | 56 % | 60 % | 0.390 |
| The words: a `tsvector` with five-character prefixes (2026-12-03) | 9 % | 16 % | 24 % | 29 % | 0.142 |
| The words + `rerank-3-lite`, 20 concepts | 49 % | 69 % | 69 % | 69 % | 0.583 |

No arm finds less on the graph. The reranker's bill, as the provider reported it that day: `rerank-3-lite` $0.010 a pass of 75 questions and $0.00014 a query, `cohere/rerank-5-fast` $0.00013, `qwen3-reranker-8b` $0.0017. Through the product there the vectors alone were 312–458 / 1770–2760 ms (p50 / p95), reranked 755–770 / 2370–2860 ms, the words with `rerank-3-lite` and no embeddings endpoint 316–377 / 390–520 ms.
