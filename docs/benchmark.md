# The benchmark

Every figure the README's «Quality and cost» quotes is held here with its day and its conditions; nothing is rounded anew and nothing is claimed that was not measured. No question's text, no path and no chunk is written here: aggregates and ids alone. A question set that references private documents is not in the tree and never was.

## What these figures are

Three kinds of figures stand here. Each says who measured it and what a reader can check.

**The public sets.** Their harnesses stood on the store before 0.5.0 and left with it; they are made again on PostgreSQL. Each figure below is the document's own row, with its day, and its commands as they were run.

| Set | The figure | Its day | The commands | What it needs |
|---|---|---|---|---|
| NFCorpus (BEIR) | nDCG@10 0.379 by vectors, `pplx-embed-v2`, recipe `v1`, 1024 wide; 0.29745 by words | 2026-12-06; the words 2026-12-05 | `python3 scripts/public_benchmark.py prepare --out DIR`, then `bash scripts/public-benchmark.sh nfcorpus vector DIR OUT` (`fts` for the words) | vectors: an embeddings endpoint (a local model, or a hosted one and its key), the model's name and its width; words: no model |
| SciFact (BEIR) | nDCG@10 0.755 by vectors, the same model and recipe; 0.64156 by words | the same two days | the same two commands with `scifact` | the same |
| RuBQ 2.0 | R@5 57.3 % by vectors, `intfloat/multilingual-e5-small`, recipe `v1`; 40.1 % by words | 2026-12-05 | the workflow «Eval RuBQ» (`gh workflow run eval-rubq.yml`), or `python3 scripts/rubq.py prepare --out DIR` and `python3 scripts/rubq.py run --arm vector --prepared DIR --out OUT` | a local model in a container, on a CPU; no key |

The rows are in [The public sets](#the-public-sets) and in [RuBQ 2.0](#rubq-20).

**The private corpus.** Measured by the authors, through the product, retrieval alone. The corpus and its questions are not published, and nobody outside has reproduced these figures. The sections from «The search modes on the store before 0.5.0» to «The cost of one call at the store» are on it, and so is «The two stores on one corpus (2026-12-10)», whose rows at the store were read through a loader, not the product.

**The answer's quality.** On the private corpus no figure is published: what is measured there is retrieval, and nothing is promised about how well a conversation is answered. One figure stands on a public set, LoCoMo: 75.9 % of 160 questions answered correctly from the word search's first five sessions, the verdict of a judge model the harness calls (2026-12-06, «LoCoMo: session retrieval and the answer quality»). One judge on one set is not a promise for another corpus.

## Measure on your own corpus

**A question file.** A JSON list, one object a question, as `internal/eval` reads it (`LoadQuestions` in `score.go`): `id`, `question`, `category` and `gold`. `gold` is the list of the files that answer the question, each written `<bundle>/<path>.md`; a file without the bundle's name is refused. An empty `gold` makes a negative: a question no file answers, left out of the recall and counted only as «returned anything». `category` is any name; R@5 by category groups the questions by it, and an empty one is in no group. A file that is not a list, or a key of another type, is refused; a key the four do not name is ignored, and an absent one reads as empty.

**The command.** Measure the arm of today, change what you want judged, measure again, compare:

```bash
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector -o out/before
# the change: CAPSA_EMBEDDINGS_MODEL, a width, a recipe — then `capsa index`
capsa eval run --slug NAME --no-import --questions SET.json --mode vector -o out/after
capsa eval compare out/before/last.json out/after/last.json            # the paired counts, the drop
capsa eval compare out/before/last.json out/after/last.json --split eval/splits/locomo.json --gate gate.json
capsa eval score --questions SET.json HITS.json -o scored.json         # a kept answer, the same document
```

**Where a result is shared.** An issue of this repository with the label [`benchmark`](https://github.com/svetlovtech/capsa/labels/benchmark). It carries aggregates alone: no question, no path, no chunk. It names the size of the corpus, the model, the day and the conditions.

## The method

**Measured through the product.** A figure is the answer of the search an agent gets — the call `memory_search` makes, in process (`capsa eval run`) or over `/mcp` — never a spike's own loader. The import is the product's, the chunker is the OKF one, and the scorer is `internal/eval`, the definitions of `scripts/recompute_agentops.py`. An arm that names a reranker (`--rerank MODEL`) asks for it on every question, whatever the switch of the mode says; its JSON names the model only when an answer came in its order, and a run where none did exits 1.

**The corpora.** (1) A private OKF bundle — 899 files imported as 898 concepts, 5,758 chunks, 534 edges — and its 75 blind questions, written by an agent that knew none of the retrieval methods: 70 answerable, each with one gold file, and 5 unanswerable. One of the 70 names a gold file the corpus does not hold (q15, `exact`; measured 2026-12-09): no arm can find it, so a recall figure's ceiling is 69 of 70. The denominator stays 70. The question set is not published. Two gold sets exist, *strict* (the file the author named) and *lenient* (any file that contains the answer); every figure here is on the strict one. Six categories: exact (15), morph (15), paraphrase (15), xling (10), multi (10), current (5). One question of 70 is 1.4 points. (2) LoCoMo: ten conversations, 272 sessions, 5,882 turns, 1,986 questions — 1,535 answerable and 446 adversarial — asked per conversation and pooled; the answer quality on a seeded sample of 160 questions. (3) Two test sets of BEIR: NFCorpus (323 questions, 3,633 documents, 5,897 chunks) and SciFact (300, 5,183, 7,608). (4) RuBQ 2.0: 56,952 paragraphs of Russian Wikipedia as 67,357 chunks, 2,138 questions.

**The metrics.** R@k is file-level recall: a hit is a gold file among the first *k* distinct files of an answer. MRR@10 is the mean reciprocal rank of the first hit over the answerable questions, zero for a miss. nDCG@10 (BEIR) keeps the order of a document's first hit. The answer accuracy (LoCoMo) is a judge's verdict, `CORRECT` or `WRONG` — a generative model the harness calls ([scripts/locomo.py](../scripts/locomo.py) `judge`), never capsa. Paired counts (W / T / L) set two arms' answers side by side, question by question.

**The splits.** A public set's figure is the whole set's. `eval/splits/<set>.json` says, before any run, which 20 % of a set is dev — where a recipe may be tuned — and which is holdout — where its number is read: seed 42, stratified by the category and, on LoCoMo, by the conversation (`scripts/eval_split.py`). One answerable question is 0.08 points of R@5 on LoCoMo, 0.4 on NFCorpus and on SciFact.

**The gate.** A threshold is written before a run, never after its result is known. `capsa eval compare` exits 1 when R@5 or MRR@10 dropped by more than `--max-drop-r5` questions — 1 by default, the noise of a second import; 0 for a gate on one import. `--gate FILE` judges the holdout by a file committed before the run it judges; the run records its SHA-256 and refuses another content.

## The search modes on the store before 0.5.0

The store before 0.5.0 (image `v0.0.21`), the private corpus, one `memory_search` a question with `limit: 50`, 2026-12-05.

| Search mode | R@1 | R@3 | R@5 | R@10 | MRR@10 | Conditions |
|---|---|---|---|---|---|---|
| Vectors, no reranker | 51 % | 74 % | **80 %** | 86 % | 0.641 | `qwen3-embedding-8b`, 1024 wide, recipe `v1`, through a hosted provider |
| The same with the cross-encoder `rerank-3-lite` — the best chunk of each of the first 20 concepts (opt-in) | 64 % | 89 % | **90 %** | 90 % | 0.761 | the same vectors, the reranker's call added |
| The word search: BM25 on the store's own index, no embeddings endpoint | 30 % | 50 % | **59 %** | 67 % | 0.419 | no model, nothing billed |
| The fusion of the two, reciprocal-rank fusion in Go — measured before it shipped | — | — | 75.7 % | — | 0.566 | `qwen3-embedding-8b`, 2026-12-05; the vectors of that run: 80.0 % / 0.637 |

Asked outside the product on the same corpus, the store's own index gave the same figures (30 / 59 / 67 %, 0.419): the product adds nothing to the store's BM25. The fusion is below the vectors at every cut on this corpus. The hybrid of the two is the search's default since 0.5.0, by the owner's decision of 2026-12-10; its figures on PostgreSQL stand in this document when the benchmark measures them.

R@5 by category (hits, of 15 · 15 · 15 · 10 · 10 · 5): vectors 10 · 11 · 13 · 8 · 10 · 4; with `rerank-3-lite` 11 · 14 · 14 · 10 · 10 · 4; the words 7 · 9 · 12 · 2 · 8 · 3. `xling` is the word search's limit: a question in one language whose answer is written in another is crossed by a shared identifier or not at all.

## The recipes, the widths and the presets

`qwen3-embedding-8b` on the store before 0.5.0, the private corpus, no reranker unless named, 2026-12-05:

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

With the cross-encoder `v2` reads 85.7 against 88.6 without it, so the reranker stays opt-in. The Russian normalisation of the words reads 61.4 against 58.6 and loses two questions where one is allowed, so it stays opt-in.

**The presets** — a named choice of a recipe, a model, its width and a reranker or none; the private corpus on the store before 0.5.0, 2026-12-05 and 2026-12-06:

| Preset | What it is | R@5 / MRR@10 | USD per 1,000 searches | p50 / p95 |
|---|---|---|---|---|
| `local` | a local model; nothing leaves the host, nothing is billed | not measured through the product | 0 | not measured |
| `cheap` | recipe `v2`, the default model `pplx-embed-v2` at 1024 wide — the shipped values, nothing to set | **84.3 % / 0.701** | 0.04 | 0.68 s / 0.91 s |
| `best` | recipe `v1` of `qwen3-embedding-8b` with `rerank-3-lite` — the highest R@5 measured | 90.0 % / 0.761 | 0.14, plus the query's embedding | 1 434 ms / 9.5 s |

`cheap` is the shipped values. Among the first eight distinct files of an answer it finds 64 of 70 against `best`'s 65 — within one question — at the lowest latency of the line-up, 679 ms at p50; among the first five it is three questions behind, 59 against 62 (2026-12-05 and 2026-12-07, «The first eight distinct files» below). Its rule is read among the first eight distinct files because that is the page `memory_search` answers by default; the table's cuts come from answers of fifty hits, and the default page's own figures are not measured. It is not the least expensive arm a token: `qwen3-embedding-8b` lists at 0.01 USD per 1M against its 0.02. On `qwen3-embedding-8b`, `cheap` is 88.6 % / 0.749, 0.033 USD per 1,000 searches and 0.9 s / 1.8 s at 1024 wide under recipe `v2`. The default model is `pplx-embed-v2`: open weights under MIT, the fastest arm of the line-up, about 0.02 USD a million tokens; among the first five it finds R@5 84.3 % and MRR@10 0.701 against `qwen3-embedding-8b`'s 88.6 % and 0.739, and among the first eight distinct files no measured arm is ahead of it by more than one question, the 9b of its own family included (63 of 70).

**The local weights and the hosted service give the same vectors** (2026-12-06): a cosine of 0.997 at the median between the two on the probe's texts, and the same six of nine misses on the probe's questions — a difference of serving, named; no text reaches 0.999.

**The width of the default model: 512 against 1024** — `pplx-embed-v2`, recipe `v2`, the private corpus, one run on 2026-12-06; in parentheses the count of 70:

| Width | R@1 | R@3 | R@5 | R@10 | MRR@10 | A search, p50 / p95 |
|---|---|---|---|---|---|---|
| 1024 | 58.6 (41) | 78.6 (55) | 84.3 (59) | 92.9 (65) | 0.701 | 587 / 764 ms |
| 512 | 48.6 (34) | 74.3 (52) | 81.4 (57) | 88.6 (62) | 0.633 | 474 / 615 ms |

The first place is lost on seven questions of 70 and won on none (0 / 34 / 7 at R@1); MRR@10 is 0.065 lower at 512 (a 95 % bootstrap interval of [−0.110, −0.027]). On the two public sets, recipe `v1`, the same day: NFCorpus nDCG@10 0.379 at 1024 against 0.369 at 512, SciFact 0.755 against 0.756 — 512 is never better. **1024 is the shipped width.** A vector half as wide: 11.8 MB for the benchmark's 5,758 chunks against 23.6 MB at 1024 (4 bytes × width × chunks — arithmetic), and the store's vector search answers in 210 ms at p50 against 293 (−28 %) under `qwen3-embedding-8b`, recipe `v1`.

## The line-up of embedding models

Eight models on the store before 0.5.0, each on a server of its own; recipe `v2`, 1024 wide, no reranker, the private corpus; one run on 2026-12-05, `google/gemini-embedding-001` the night after, the 9b of the default's family on 2026-12-07. W / T / L is paired at R@5 against `qwen3-embedding-8b` over the 70 answerable questions, the 9b's against `pplx-embed-v2-context-0.6b`. Prices are the hosted router's list, USD per 1M input tokens, read on 2026-12-05 and on 2026-12-07; tokens and cost are counted at the endpoint.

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

R@k counts a hit wherever the gold file sits among the first *k* **distinct files** of an answer (`internal/eval/score.go`: the rank of the gold among the distinct paths of the fifty hits of a `limit: 50` call). `memory_search` answers chunk hits, eight by default ([mcp.md](mcp.md) §6), and `diversify` keeps one chunk of a concept among the first eight hits, so the page the tool answers by default is eight distinct files whenever its candidate pool holds them. The tables' cuts are read from answers of fifty hits, whose candidate pool (`limit × 4`, [design.md](design.md) §3: 200 candidates) is wider than a page of eight asks (32), and each pool is re-scored on its own: the default page's own figures are not measured, and its cut at eight is neither the table's nor bounded by it. Hits of 70 at each cut — the private corpus, recipe `v2`, 1024 wide, no reranker, one `memory_search` a question with `limit: 50`: the line-up of 2026-12-05, the 9b on 2026-12-07.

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

Paired at eight, the 9b against the 0.6b: one won, 67 tied, two lost. The word search (BM25) is 35 at three, 41 at five and 47 at ten. The cross-encoder's arm — `qwen3-embedding-8b`, recipe `v1`, `rerank-3-lite`, 2026-12-05 — finds 63 at five and 63 at ten. Two questions no arm finds in its first fifty; at five, four.

**The reading.** At fifty the three arms find 66, 67 and 67 of 70, so a short cut measures the order as much as the finding. The word search is eighteen questions behind the default at ten (47 against 65).

## Latency and price of a search

`qwen3-embedding-8b` on the store before 0.5.0, the private corpus; the service's time is the query log's own over 75 calls, the provider's call included; the store's call is 200 calls; 2026-12-05:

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

## The two stores on one corpus (2026-12-10)

The private corpus — 898 concepts, 5,758 chunks, 75 questions, 70 with an answer in it — on the store before 0.5.0 and on PostgreSQL, read on 2026-12-10. One embedding model on both sides, `pplx-embed-v2-context-0.6b` at 1024 wide on a local endpoint; the same vectors; the top-20 of each store's own order; one scorer. The store before 0.5.0 was read through the product's binary, PostgreSQL through a loader over the same vectors. The latency of the first measurement, the vectors and `pg_search`, was taken on a quiet host; that of the second, pg_textsearch and `pgx-bm25`, beside an embedding pass of two cores — an upper bound, not a comparison.

The product's own figures on the store before 0.5.0 ([«The search modes on the store before 0.5.0»](#the-search-modes-on-the-store-before-050), 2026-12-05) stand beside these tables: 80.0 % R@5 by vectors and 58.6 % by words. This section's rows of the store before 0.5.0 are the store's own order — one question apart (57 of 70 and 40 of 70).

This section's rows at the store were read through a loader, not the product; the words' rows through the product stand below. The vectors' and the hybrid's figures through the product are added when that measurement is made, measured as the rest of this document is.

In every row the latency is of the measurement its quality figures come from. A cold figure is the first pass after a restart of the server, alone: 75 searches. A warm one is the two passes after it, pooled: 150. The percentile is the nearest rank, as `capsa eval` counts it.

**Vectors.** R@1 / R@5 / MRR@10 and the warm p50 of a search at the store:

| Store and index | R@1 | R@5 | MRR@10 | warm p50 |
|---|---|---|---|---|
| The store before 0.5.0 (the pinned image) | 52.9 % | 81.4 % | 0.664 | 288 ms |
| PostgreSQL 17, pgvector 0.8.7, HNSW at `hnsw.ef_search` 40 (its default) | 50.0 % | 77.1 % | 0.628 | 2.5 ms |
| The same at `hnsw.ef_search` 100 | 51.4 % | 80.0 % | 0.650 | 3.7 ms |
| PostgreSQL 17, the exact scan, no index | 52.9 % | 81.4 % | 0.664 | 56 ms |

The order of HNSW against the exact one, the top-20 of each question: the same for 51 questions of 75 at `ef_search` 40 and for 68 of 75 at `ef_search` 100. The last two rows of the vectors are each one pass of 75 searches, taken after the three of the row at 40; their p50 is that pass's.

**Words.** The question's text, its terms ORed — R@1 / R@5 / MRR@10 and the cold and the warm p50 / p95:

| Store and index | R@1 | R@5 | MRR@10 | cold p50 / p95 | warm p50 / p95 |
|---|---|---|---|---|---|
| The store before 0.5.0, its BM25 | 30.0 % | 57.1 % | 0.416 | 77.6 / 102.3 ms | 67.3 / 83.1 ms |
| PostgreSQL 17, `pg_search` 0.28.0 | 28.6 % | 57.1 % | 0.395 | 6.9 / 9.7 ms | 6.8 / 10.3 ms |
| PostgreSQL 17, `pgx-bm25` 1.0.1, its default `english` index | 31.4 % | 60.0 % | 0.427 | 5.5 / 8.9 ms | 5.1 / 9.6 ms |

The pg_textsearch rows of this read are not trusted: two BM25 indexes stood on one column, and the statement of `simple` was answered in the `russian` index's order (reproduced to the position, 2026-12-11). They are replaced by the rows through the product.

**The words through the product** — on PostgreSQL, one `memory_search` a question with `limit: 50`, no embeddings endpoint, no reranker, 2026-12-11:

| Search | R@1 | R@3 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| The word search, the default under `simple` | 25.7 % | 42.9 % | **52.9 %** | 62.9 % | 0.375 |
| The same with `CAPSA_FTS_NORM=1` (opt-in) | 27.1 % | 52.9 % | **58.6 %** | 65.7 % | 0.410 |

Under the configuration that names no language the word search on PostgreSQL finds less than the store before's 58.6 % / 0.419 (2026-12-05); with the opt-in normalisation it finds what the store before did. R@5 by category (hits, of 15 · 15 · 15 · 10 · 10 · 5): the default 6 · 8 · 11 · 2 · 8 · 2; with the normalisation 7 · 10 · 11 · 2 · 7 · 4.

R@5 by category:

| Arm | exact, 15 | morph, 15 | paraphrase, 15 | xling, 10 | multi, 10 | current, 5 |
|---|---|---|---|---|---|---|
| pgvector, `hnsw.ef_search` 40 | 80.0 % | 46.7 % | 93.3 % | 90.0 % | 80.0 % | 80.0 % |
| pgvector, `hnsw.ef_search` 100 | 80.0 % | 60.0 % | 93.3 % | 90.0 % | 80.0 % | 80.0 % |
| pgvector, the exact scan | 80.0 % | 66.7 % | 93.3 % | 90.0 % | 80.0 % | 80.0 % |
| `pg_search` and the old store's BM25 | 40.0 % | 60.0 % | 80.0 % | 20.0 % | 80.0 % | 60.0 % |

`pgx-bm25` was measured under `english` alone: with two of its indexes on one column the planner served both arms from that one, so a `russian` index of its own was not measured. The pg_textsearch arms stood the same two indexes on one column, and their rows above are not trusted.

**Cost at 5,758 chunks.** The store before 0.5.0: 88 MiB at rest and 470 MiB after the searches, 199–395 MB on disk. PostgreSQL, the image with `pg_search` and pgvector: 392 MB at rest and 290 MB after, 216 MB on disk. pg_textsearch's index under `simple` is 4.69 MB, built in 0.81 s; with `russian`, 3.35 MB in 1.00 s. A cluster holding the two indexes is 78 MB, of which an empty cluster is 47; its RSS is 116 MB at rest.

**The tokeniser of pg_textsearch under `simple`**, probed on invented words: `backend_runet_ip` makes three terms (a split at `_`, as the product's word search does); `camelCase` stays one term, lowercased; `don't` makes `don` and `t`; a run of Han characters is one term; a hyphenated word gives both parts and the whole word — wider than the product's rule, which splits at a hyphen; an ORed query returns every row holding any term. Under `russian` the behaviour moves: stop words and stemming (`как` makes no term, `don't` makes none).

**The conditions.** PostgreSQL 17 from the ParadeDB image `0.28.0-pg17`, with pgvector 0.8.7 and `pg_search` 0.28.0 inside, for the first measurement, started with `--shm-size 512MB`; the index built by one session; `hnsw.ef_search` at 40 and at 100. pg_textsearch 1.6.1 and `pgx-bm25` 1.0.1 were built from source at their tags on `postgres:17`. Every version was looked up on 2026-12-10.

## The public sets

**BEIR, hosted models** — recipe `v1`, 1024 wide, no reranker, `limit: 50`; one run on 2026-12-06 (08:06–09:27 UTC) for `qwen3-embedding-8b` and `bge-m3`, the default model's two rows from the width's arms of the same day. The harness of the BEIR tables was `scripts/public-benchmark.sh`, which left with the store before 0.5.0. The BM25 is the BEIR paper's own (documents, not chunks); "the board" is the MTEB leaderboard's nDCG@10 for the model on that set, read on 2026-12-05.

| Set | Model | nDCG@10 | R@5 | R@10 | MRR@10 | BM25, published | The board's own |
|---|---|---|---|---|---|---|---|
| NFCorpus | `qwen3-embedding-8b` | **0.411** | 71.8 | 77.4 | 0.621 | 0.325 | 0.4145 |
| NFCorpus | `baai/bge-m3` | 0.333 | 65.0 | 70.9 | 0.544 | 0.325 | 0.3141 |
| NFCorpus | `pplx-embed-v2-context-0.6b` — the default | 0.379 | 70.3 | 75.2 | 0.595 | 0.325 | absent from the board |
| SciFact | `qwen3-embedding-8b` | **0.767** | 85.0 | 90.0 | 0.736 | 0.665 | 0.7846 |
| SciFact | `baai/bge-m3` | 0.607 | 68.7 | 74.3 | 0.579 | 0.665 | 0.6437 |
| SciFact | `pplx-embed-v2-context-0.6b` — the default | 0.755 | 82.7 | 87.3 | 0.726 | 0.665 | absent from the board |

The default model is over the published BM25 on both sets and over `bge-m3` on both; the former default, `qwen3-embedding-8b`, reaches 0.411 and 0.767.

**BEIR, the words and a local model** — the store before 0.5.0 (image `v0.0.21`), `all-minilm:22m` at 384 wide on a CPU, recipe `v1`, `limit: 50`, no reranker, 2026-12-05:

| Set | Search | R@5 | R@10 | MRR@10 | nDCG@10 | BM25, published |
|---|---|---|---|---|---|---|
| NFCorpus · 323 questions | Word | 61.6 % | 68.1 % | 0.497 | 0.29745 | 0.325 |
| NFCorpus · 323 questions | Vector | 64.4 % | 70.6 % | 0.522 | 0.32486 | 0.325 |
| SciFact · 300 claims | Word | 72.7 % | 79.0 % | 0.605 | 0.64156 | 0.665 |
| SciFact · 300 claims | Vector | 75.3 % | 81.3 % | 0.635 | 0.67097 | 0.665 |

A small local model reaches nDCG@10 0.325 and 0.671; the word search 0.297 and 0.642. These are English retrieval sets, not memory: they say where the search stands among retrieval systems, not how well it answers an agent.

## LoCoMo: session retrieval and the answer quality

**The retrieval** — the harness was `scripts/locomo-run.sh`, which left with the store before 0.5.0, with [scripts/locomo_ranker.py](../scripts/locomo_ranker.py); 2026-12-05, `all-minilm:22m` at 384 wide on a CPU, recipe `v1`, 50 chunk hits; the reranked arm is a local 8-bit TinyBERT cross-encoder over the best chunk of each of up to 20 candidate documents; 1,535 answerable questions:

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

56,952 paragraphs of Russian Wikipedia as 67,357 chunks in one bundle; 2,138 questions of 2,910 scored (444 of the development split, 1,694 of the test), asked in Russian verbatim; the store before 0.5.0 (image `v0.0.21`) with the compose file's 5 ms flush interval; the vector arm `intfloat/multilingual-e5-small` at 384 wide, recipe `v1`, with the model's own prefixes; the reranker a local multilingual cross-encoder; 2026-12-05. The harness was `scripts/rubq.py`, which left with the store before 0.5.0:

| Arm | R@5 | R@10 | MRR@10 |
|---|---|---|---|
| Chance, computed analytically | 0.01494 % | 0.02987 % | 0.00008751 |
| BM25 | 40.1 % | 50.3 % | 0.286 |
| BM25 with the Russian normalisation (`CAPSA_FTS_NORM`) | 52.2 % | 63.0 % | 0.366 |
| Vector | 57.3 % | 62.0 % | 0.462 |
| Vector + reranker | 59.5 % | 63.5 % | 0.493 |

The normalisation is worth 12.1 points of R@5 here and stays opt-in: on the private corpus it loses two questions where one is allowed.

## The resources

One GitHub Actions runner of four vCPUs, 15.61 GiB, synthetic bundles of 1,000 and 10,000 concepts, a fresh pair of servers and an empty data directory for each run, 1, 8 and 32 clients admitted for five minutes a level, every client on one connection to `/mcp`; the vector arms `all-minilm:22m` at 384 wide on a CPU; 2026-12-05. The harness was `scripts/resources.sh`, which left with the store before 0.5.0. The table is the 32-client stage:

| Corpus | Search | capsa peak MiB | store peak MiB | Search p95 ms | Errors / calls |
|---|---|---|---|---|---|
| 1,000 | Word | 37.2 | 522.5 | 1189.96 | 94 / 7,516 |
| 10,000 | Word | 29.2 | 575.9 | 3840.98 | 0 / 3,901 |
| 1,000 | Vector | 35.2 | 429.9 | 1649.27 | 16 / 6,552 |
| 10,000 | Vector | 31.4 | 830.6 | 5129.75 | 0 / 2,996 |

From idle to that stage capsa goes from 16.2 MiB to 37.2 and the store before 0.5.0 from 68.2 MiB (the 10,000 vector run, idle) to 830.6. Every error is a task claim and its follow-on update on the 1,000-concept corpus, under 32 clients at once — measured before a claim was sent again within a budget of time; the stage read again after that change: 1,454 calls, 2 errors (0.1 %).

`memory_search`, p50 / p95 / p99 in ms, by clients:

| Run | 1 client | 8 clients | 32 clients |
|---|---|---|---|
| 1,000 concepts, words | 98.66 / 99.74 / 100.59 | 100.81 / 200.65 / 284.35 | 688.81 / 1189.96 / 1394.79 |
| 10,000 concepts, words | 199.33 / 200.56 / 300.36 | 491.38 / 697.30 / 708.09 | 2515.87 / 3840.98 / 4128.07 |
| 1,000 concepts, vectors | 98.80 / 99.89 / 100.35 | 201.74 / 388.04 / 408.40 | 1095.53 / 1649.27 / 1857.96 |
| 10,000 concepts, vectors | 401.35 / 402.51 / 403.65 | 895.97 / 1203.33 / 1314.91 | 3063.57 / 5129.75 / 6075.40 |

`memory_put`, awaited, at 32 clients: p50 1651.72 ms on 1,000 concepts by words, 2870.61 by vectors, 5803.99 on 10,000 by words and 7640.92 by vectors — a write awaited seconds at that load.

## The figures of 2026-12-04

Under its own label and never beside a row above: the same corpus and questions through the product on 2026-12-04.

| Arm | R@1 | R@3 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| Vectors, no reranker | 51 % | 71 % | 80 % | 86 % | 0.634 |
| + `rerank-3-lite`, the best chunk of 20 concepts | 63 % | 87 % | 89 % | 89 % | 0.746 |
| + Cohere `rerank-5-fast`, 20 concepts | 60 % | 87 % | 87 % | 90 % | 0.725 |
| + `qwen3-reranker-8b`, 20 concepts | 61 % | 81 % | 89 % | 89 % | 0.716 |
| + `rerank-3-lite`, the first 20 chunks — the rule before | 61 % | 83 % | 84 % | 84 % | 0.720 |
| The words, matched by a five-character prefix (2026-12-03) | 9 % | 16 % | 24 % | 29 % | 0.142 |
| The words + `rerank-3-lite`, 20 concepts | 49 % | 69 % | 69 % | 69 % | 0.583 |

The reranker's bill, as the provider reported it that day: `rerank-3-lite` $0.010 a pass of 75 questions and $0.00014 a query, `cohere/rerank-5-fast` $0.00013, `qwen3-reranker-8b` $0.0017. Through the product the vectors alone were 312–458 / 1770–2760 ms (p50 / p95), reranked 755–770 / 2370–2860 ms, the words with `rerank-3-lite` and no embeddings endpoint 316–377 / 390–520 ms.

## The repository-docs corpus

75 questions over a repository-docs corpus: 70 answerable with a gold file each, 5
unanswerable. Strict gold is the file the author named; lenient gold is any file that
holds the answer. The categories: exact (15), morph (15), paraphrase (15), xling (10),
multi (10), current (5), negative (5). Measured by a test harness over its own chunks, not
through the product; the hit lists are of 2026-12-02, recomputed 2026-12-04. No table
mixes this corpus with another. `or:` is the hosted router's name of a model. The question
set is not published.

Three rows of the same harness on `agentops-okf`, beside the product's rows of "The search
modes on the store before 0.5.0":

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | how |
|---|---|---|---|---|---|---|
| grep-literal (the harness's) | 13% | 27% | 36% | 51% | 0.236 | hit lists of 2026-12-02, recomputed 2026-12-04 |
| the experiment's vectors, or:qwen3-8b, no rerank | 57% | 80% | 87% | 93% | 0.698 | the experiment's loader over its own chunks; recomputed 2026-12-04 |
| or:qwen3-8b + qwen3-reranker-8b | 74% | 91% | 91% | 91% | 0.826 | the same |

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
| vector (local bge-m3) | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:pplx-0.6b | 61% | 84% | 89% | 93% | 0.742 | 89% | 3.3 | 0 |
| or:bge-m3-hosted | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:e5-large | 53% | 79% | 84% | 87% | 0.670 | 83% | 4.1 | 0 |
| or:qwen3-8b | 70% | 89% | 93% | 97% | 0.804 | 96% | 2.2 | 0 |
| or:qwen3-4b | 61% | 84% | 93% | 99% | 0.754 | 99% | 1.9 | 0 |
| or:oai-3-small | 59% | 81% | 87% | 90% | 0.708 | 83% | 3.6 | 0 |
| or:titan-v2 | 54% | 83% | 87% | 90% | 0.692 | 89% | 4.2 | 0 |
| or:voyage-4-lite | 63% | 79% | 89% | 91% | 0.726 | 86% | 2.4 | 0 |
Lenient gold set:
| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 24% | 43% | 50% | 66% | 0.375 | 44% | 313.8 | 0 |
| vector (local bge-m3) | 64% | 89% | 94% | 97% | 0.761 | 77% | 3.0 | 0 |
| or:pplx-0.6b | 69% | 90% | 91% | 96% | 0.798 | 79% | 2.8 | 0 |
| or:bge-m3-hosted | 64% | 89% | 94% | 97% | 0.761 | 77% | 3.0 | 0 |
| or:e5-large | 60% | 84% | 90% | 91% | 0.729 | 71% | 3.1 | 0 |
| or:qwen3-8b | 71% | 94% | 96% | 99% | 0.827 | 84% | 1.8 | 0 |
| or:qwen3-4b | 69% | 89% | 94% | 99% | 0.802 | 83% | 1.8 | 0 |
| or:oai-3-small | 64% | 86% | 93% | 94% | 0.757 | 71% | 2.7 | 0 |
| or:titan-v2 | 60% | 90% | 93% | 93% | 0.748 | 76% | 3.0 | 0 |
| or:voyage-4-lite | 66% | 84% | 93% | 96% | 0.762 | 71% | 1.9 | 0 |
R@5 by category, strict:
| category | n | grep-literal | vector (local bge-m3) | or:qwen3-8b | or:qwen3-4b |
|---|---|---|---|---|---|
| exact | 15 | 47% | 93% | 93% | 100% |
| morph | 15 | 27% | 100% | 100% | 100% |
| paraphrase | 15 | 33% | 67% | 87% | 93% |
| xling | 10 | 20% | 100% | 90% | 100% |
| multi | 10 | 50% | 100% | 100% | 90% |
| current | 5 | 60% | 100% | 80% | 40% |
| negative (returned anything) | 5 | 100% | 100% | 100% | 100% |
The multimodal candidate (`pplx-embed-v2-context-0.6b`, text and image, needs `input_type`):
| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
| vector (local bge-m3) | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:pplx-v2-ctx | 67% | 87% | 90% | 97% | 0.784 | 93% | 2.0 | 0 |
Cost and time of a full indexation, with strict and lenient R@5 / MRR:
| model | $/1M tokens | tokens | cost | time | strict R@5 / MRR | lenient R@5 / MRR |
|---|---|---|---|---|---|---|
| pplx-0.6b | $0.004 | 1151980 | ≈$0.005 | 36s | 89% / 0.742 | 91% / 0.798 |
| bge-m3-hosted | $0.010 | 1307140 | ≈$0.013 | 1m50s | 91% / 0.727 | 94% / 0.761 |
| e5-large | $0.010 | 1296074 | ≈$0.013 | 4m53s | 84% / 0.670 | 90% / 0.729 |
| qwen3-8b | $0.010 | 1158397 | ≈$0.012 | 3m21s | 93% / 0.804 | 96% / 0.827 |
| qwen3-4b | $0.020 | 1158397 | ≈$0.023 | 1m44s | 93% / 0.754 | 94% / 0.802 |
| oai-3-small | $0.020 | 1155331 | ≈$0.023 | 49s | 87% / 0.708 | 93% / 0.757 |
| titan-v2 | $0.020 | 1160344 | ≈$0.023 | 3m35s | 87% / 0.692 | 93% / 0.748 |
| voyage-4-lite | $0.020 | 1151980 | ≈$0.023 | 55s | 89% / 0.726 | 93% / 0.762 |
| pplx-v2-ctx | $0.020 | 1178062 | ≈$0.024 | 30s | 90% / 0.784 | 94% / 0.831 |
Paired against local bge-m3 (70 answerable questions): wins / ties / losses and the 95 % CI of the R@5 difference, strict.
| model | strict W/T/L | R@5 diff 95% CI |
|---|---|---|
| pplx-0.6b | 17 / 41 / 12 | -9…+3 p.p. |
| bge-m3-hosted | 0 / 69 / 1 | +0…+0 p.p. |
| e5-large | 15 / 36 / 19 | -14…+0 p.p. |
| qwen3-8b | 19 / 42 / 9 | -4…+7 p.p. |
| qwen3-4b | 19 / 37 / 14 | -7…+10 p.p. |
| oai-3-small | 19 / 35 / 16 | -11…+3 p.p. |
| titan-v2 | 11 / 42 / 17 | -11…+3 p.p. |
| voyage-4-lite | 13 / 43 / 14 | -11…+6 p.p. |

Paired against local bge-m3, the MRR advantage of `qwen3-8b` is real (95 % CI of the
difference +0.012…+0.144, which excludes zero) and its R@5 difference is not
distinguishable, because bge-m3 is already at 91 %. A query costs about 1.3 s for
`qwen3-8b` against about 0.4 s for `bge-m3`; one full indexation is 0.005 to 0.024 USD,
about 0.3 USD per million queries. `qwen3-8b` embeds the corpus in 1,158,397 tokens.

What the numbers say (the tables above):

1. Dense vectors beat grep by a wide margin: R@5 91 % against 37 %, MRR 0.727 against
   0.224, and the agent reads about 3 KB instead of 400 KB. On the `exact` category
   (identifiers) vectors lose nothing: 93 % against 47 %.
2. Hosted bge-m3 equals local bge-m3 (0 / 69 / 1): compare in the cloud, run locally.
3. `qwen3-embedding-8b` is the best quality at the cheapest paid tier (the same 0.010 USD
   per 1M tokens as bge-m3): R@1 +10 p.p., paraphrase R@5 67 % against 87 %, all-gold@10
   96 % against 90 %. It does not fit a small local box: it is a hosted model.
4. `qwen3-embedding-4b` is worse than the 8b and dearer: 16 losses, 40 % on the `current`
   category.
5. The 0.020 USD tier (oai-3-small, titan-v2, voyage-4-lite) and e5-large are at bge-m3's
   level or below for twice the price; e5-large truncates at 512 tokens (638 chunks cut).
6. `pplx-embed-v2-context-0.6b` is at bge-m3's R@5 (90 %) with a better MRR (0.784) and
   the same paraphrase score (67 %); it accepts images, which makes it the candidate for
   a visual bundle (PDF pages, screenshots, searched without OCR) if that need is
   confirmed. It requires `input_type`.
7. No model abstains on cosine. Top-1 cosine, answerable against unanswerable: qwen3-8b
   0.679 against 0.676; bge-m3 0.624 against 0.555 (the widest gap, still overlapping);
   e5-large 0.853 against 0.848. Every method returned something for 100 % of the
   negative questions.

## The console's reads

One engine on loopback, no embeddings endpoint unless said, curl's wall time over 60
calls; the board on 2026-12-06, the rest on 2026-12-05.

| The read | Measured | The remedy |
|---|---|---|
| a bundle's catalogue, unpaged | 907 B and 3.0 ms at the median on `testdata/smoke`; 254 KB, 60.8 ms at the median and 98.2 ms at the 95th percentile on a synthetic bundle of 1,000 concepts (about 250 B a row) | `service.ListConceptsPage`, paged and on no route today, when a bundle outgrows it |
| a concept's read in the browser | 961 B and 5.6 ms at the median on `testdata/smoke`; its chunks 143 B and its versions 176 B, each about 5 ms | — |
| the board's route | 5.2 KB and 7.9 ms at the median for 20 tasks (12.0 ms at the 95th percentile; 6 requests a call); 31.8 KB and 91 ms at the median for 1,000 behind the default page (122 ms at the 95th percentile), 99.0 KB and 103 ms behind `limit=200` (8 requests a call) | a column's count lists every task of the bundle (52.6 KB and 73 ms for all 1,000 on its own): eleven times the latency for fifty times the tasks |
| the board's poll (the audit's page of 5) | 1.7–1.8 KB and 3–4 ms with nothing changed, the same at 20 and at 1,000 tasks | — |
| `GET /api/admin/status` | 167 B and 14–16 ms at the median at 1,003 chunks; 3,407 B and 97 ms with `rows=1`, which walks every chunk (75 ms); at 50 bundles the rows are 3,330 B | asked once a mount, never by the poll |
| `GET /api/admin/tokens` | 874 B and 2.6 / 4.0 ms (p50 / p95) at 5 tokens; 17,395 B and 5.5 / 6.9 at 100 (174 B a token) | — |
| `GET /api/admin/bundles` with the counts | 801 B and 2.7 / 4.0 ms at 2 bundles; 17,595 B and 6.2 / 9.7 at 50 (350 B a row) | — |
| a poll of the change feed with nothing changed | 43–45 bytes and 5–7 ms at p50 (3 ms without a cursor), the same at 100 rows as at 10,000; a page of 100 rows is 13 KB (the feed) and 24 KB (the audit with its detail), 12–17 ms near the head at 1,000 rows, 16 ms near the head and 27–37 ms at cursor 0 or under a bundle's filter at 10,000 rows | — |
| `tools/list` at the start of a session, through `/mcp` | 26,497 B, 6,305 tokens for a catalog of 20 tools | — |
