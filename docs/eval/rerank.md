# The reranker judges documents, not chunks: the product on the 75 questions

> **Which store (2026-12-05).** This report was measured on the store the graph replaced. The
> same three arms of the product on HelixDB — no arm finds less — and the cost of one call are
> in [helixdb.md](helixdb.md).

Measured 2026-12-04 through `memory_search` over `/mcp`, on the `agentops-okf`
corpus of [agentops_okf.md](agentops_okf.md) — the 899 files imported with
`capsa import --wrap`, **5,758 chunks**, and its 75 questions (70 answerable, 5
negative) — with vectors **the product made itself**: its default embeddings
model (`qwen/qwen3-embedding-8b`, 1024 dimensions) through OpenRouter, at the
import. Two binaries ran on one scratch database on the ParadeDB image
(`paradedb/paradedb:0.27.1-pg17`): `main` at `7a40029`, and the branch that
changes what the reranker is given
([journal 024](../journal/024-2026-12-04-the-reranker-judges-documents.md)).
The rerankers are OpenRouter's, on their `generic` request shape. Every answer
is one `memory_search` with `limit: 50`; the runner and the metric are those of
[fts_bm25.md](fts_bm25.md) and [recompute_agentops.py](../../scripts/recompute_agentops.py).
The question set is not in the tree: it references private documents.

**The question.** `CAPSA_RERANK_CANDIDATES` (20) said how many of the best
*chunks* went to the reranker. The first twenty chunks of a vector order are
some thirteen concepts — a long document fills them — so the reranker judged
thirteen documents, and a file outside the first twenty chunks could not be
judged at all. The answer is of files. So the rule is now: the best chunk of
each of the first twenty *concepts*, out of a pool five candidates wide (a
search fetches `limit × 4` chunks, at least 100, when a reranker is on — the
first twenty concepts of this corpus's vector orders sit within the first
hundred chunks in 70 of 70 questions).

## Through the product

| arm | R@1 | R@3 | R@5 | R@10 | MRR@10 | distinct files in an answer |
|---|---|---|---|---|---|---|
| vectors, no reranker (`main`; the branch answers identically) | 51% | 71% | 80% | 86% | 0.634 | 27, at the fewest 7 |
| + `rerank-3-lite`, the first 20 chunks (`main`) | 61% | 83% | 84% | 84% | 0.720 | **13**, at the fewest 2 |
| + `rerank-3-lite`, the best chunk of 20 concepts (the branch) | **63%** | **87%** | **89%** | **89%** | **0.746** | **20**, always |
| + Cohere `rerank-5-fast`, the first 20 chunks | 57% | 80% | 83% | 84% | 0.687 | 13 |
| + Cohere `rerank-5-fast`, 20 concepts | **60%** | **87%** | **87%** | **90%** | **0.725** | 20 |
| + `qwen3-reranker-8b`, 20 concepts | 61% | 81% | 89% | 89% | 0.716 | 20 |
| the words alone (no embeddings endpoint) + `rerank-3-lite`, the first 20 chunks | 40% | 60% | 60% | 61% | 0.499 | 15 |
| the words alone + `rerank-3-lite`, 20 concepts | **49%** | **69%** | **69%** | **69%** | **0.583** | 20 |

Paired question by question, the first-20-chunks rule against the 20 concepts,
with `rerank-3-lite` and with `rerank-5-fast` alike: at R@5 **none lost and three
gained** (the same three questions); at R@1 three lost and four gained with
`rerank-3-lite`, two and four with Cohere. From the vector order with no
reranker to the branch with `rerank-3-lite`: at R@5 none lost and six gained.

R@5 by category (n = 15, 15, 15, 10, 10, 5), the hits per category:

| arm | exact | morph | paraphrase | xling | multi | current |
|---|---|---|---|---|---|---|
| vectors, no reranker | 10 | 11 | 13 | 8 | 10 | 4 |
| + `rerank-3-lite`, the first 20 chunks | 10 | 12 | 14 | 9 | 10 | 4 |
| + `rerank-3-lite`, 20 concepts | 11 | 14 | 14 | 9 | 10 | 4 |
| the words alone + `rerank-3-lite`, 20 concepts | 9 | 10 | 12 | 5 | 9 | 3 |

What the numbers say:

- **The rule is worth three questions of seventy with either reranker, and it
  costs nothing more**: the reranker still receives twenty texts, and the
  answer goes from thirteen distinct files to twenty. The gain is in `morph`
  (12 → 14), the questions whose answer is worded otherwise than the question —
  where a second chunk of a document already in the list added nothing and a
  document outside it was the answer.
- **`rerank-3-lite` is the reranker to recommend.** The same R@5 as
  `qwen3-reranker-8b` (89 %), a higher MRR (0.746 against 0.716), a twelfth of
  its price (§ Cost and latency).
- **An installation with no embeddings endpoint and a reranker finds 69 %** —
  from the word search's 56 % ([fts_bm25.md](fts_bm25.md)), with no vector in
  the database. `xling` is where it stays behind the vectors (5 of 10 against
  9): a word search crosses a language only through a shared identifier.
- **The vector order without a reranker is 80 % R@5 through the product** —
  the first measurement of the product's own vector search on this corpus. The
  87 % of the first experiment's rows
  ([agentops_okf.md](agentops_okf.md)) is that experiment's, over its own
  chunks: on the product's 5,758 the same model gives 75.7 % before the
  service's lexical pass and the diversity rule, and 80 % after them.
- **No reranker abstains.** Each of the five unanswerable questions got twenty
  answers from every reranked arm, as from every other arm on this set.

## The same rule on other vectors and other rerankers

Not through the product: the vectors of each model taken from OpenRouter in
batches by a harness, ranked in NumPy, the rerankers called on OpenRouter with
the same texts the product sends (the breadcrumb and the chunk), the files
scored by [recompute_agentops.py](../../scripts/recompute_agentops.py). On the product's
5,758 chunks:

| vectors | reranker | the first 20 chunks: R@1 / R@5 / R@10, MRR | 20 concepts: R@1 / R@5 / R@10, MRR |
|---|---|---|---|
| `qwen3-embedding-8b` | `rerank-3-lite` | 60 / 83 / 83, 0.706 | **64 / 90 / 90, 0.761** |
| `qwen3-embedding-8b` | `rerank-5-fast` | 56 / 81 / 83, 0.673 | **60 / 87 / 90, 0.725** |
| `pplx-embed-v2-context-0.6b` | `rerank-3-lite` | 61 / 81 / 83, 0.714 | **67 / 89 / 90, 0.771** |
| `bge-m3` | `rerank-3-lite` | 63 / 81 / 81, 0.719 | 61 / **84** / 84, 0.718 |
| `voyage-4-lite` | `rerank-3-lite` | 59 / 79 / 79, 0.683 | 59 / **83** / 83, 0.705 |

The direction holds on every pair: R@5 gains two to five questions and loses
none; the weakest is `bge-m3`, where MRR does not move. Thirty and forty concepts were
also tried on `qwen3-embedding-8b`: 90 % both, the same questions — twenty is
enough, and more only costs more. The harness's rows and the product's differ
by a question each way (84 % against 83 %, 89 % against 90 %): the product
stores its vectors as `halfvec` and made them in another pass.

## What else was measured on these chunks, and not taken

The same corpus and questions, the vectors by the harness above; R@5 of the
vector order (the best 100 chunks, distinct files) with MRR, and under
`rerank-3-lite` over the first 20 chunks where it was run. `qwen3-embedding-8b`
unless a model is named.

| what was varied | R@5, MRR | why not |
|---|---|---|
| **the product's chunks, the embedding input as it is** (the breadcrumb and the text) | 75.7 %, 0.594; 82.9 % reranked | the reference |
| the provider: PrimeIntellect, Nebius, DeepInfra, SiliconFlow | 75.7 % each | nothing to choose |
| 4096 dimensions; 512; 256 | 75.7; 75.7; 74.3 % | the width is not the lever |
| chunks 350/700 (10,839); 1/600 (13,780); every section apart, 1/1400 (6,978) | 75.7 % each; reranked 81.4, 84.3, 84.3 % | no gain |
| chunks 1400/2800 (3,261); 2800/5600 (2,027); 5600/11200 (1,407) | 81.4; 77.1; 80.0 %; reranked 87.1, 87.1, 88.6 % | a larger reranker bill (longer texts), and every stored bundle re-cut and re-embedded |
| chunks 1400/2800, `bge-m3`; `pplx-embed-v2`; `voyage-4-lite` | 70.0; 74.3; 70.0 % | the size was this model's: on the others it is not better |
| the text without the breadcrumb; the same on `bge-m3`, `voyage-4-lite` | 77.1 % (R@1 54.3 %); 70.0; 68.6 % | R@5 is not better on the others |
| **the concept's title instead of the breadcrumb**; the same on `bge-m3`, `pplx-embed-v2`, `voyage-4-lite` | **82.9 %, 0.685**; 80.0; 80.0; 74.3 % | the one other lever, on every model: the reranked answer is 83–86 % under the first-20-chunks rule and 87 % on `qwen3-embedding-8b` under the new one, under that rule's 90 % on the input as it is; without a reranker it is worth 3 to 9 points — the embedding recipe v2 of the roadmap, which re-embeds every chunk |
| the title and the description; the title and the breadcrumb | 84.3; 82.9 % | the title is what works |
| **a hybrid of the vectors and BM25**: reciprocal-rank fusion (k = 60) of the vectors' 20 best chunks with the word search's 20, over a copy of the product's index | 80.0 %, MRR 0.602 (R@1 45.7 %, R@3 75.7 %, R@10 84.3 %); `bge-m3` 74.3 %, 0.556; `pplx-embed-v2` 77.1 %, 0.580; `voyage-4-lite` 75.7 %, 0.577 | not better, only different: R@3 rises by 9 to 10 points on three models and falls by one question on the fourth, R@10 by up to 9, R@1 falls by 1 to 6, MRR stays within 0.02; with `rerank-3-lite` over the fused candidates 84.3 % against 82.9 %; on chunks 1400/2800 78.6 % against 81.4 %. Word search stays the fallback (rule 7) |

What the table says: the chunking and the input are **not** where this corpus's
missing questions are — not at R@5, not on more than one model, not without
re-embedding every bundle. The reranker's candidates were.

## Two local models, on the box's CPU

Measured 2026-12-04 by the same harness, over the product's 5,758 chunks and
its 75 questions, with the input of the row above that moved every model —
the concept's title before the chunk's text (`ctitle`; EmbeddingGemma's titled
form, `title: … | text: …`). Ollama on the box, CPU only, no API for the
vectors; the runs `gemma270-ctitle` (13:37–15:15 UTC) and `harrier06-ctitle`
(15:15–19:23 UTC) of that day's chain, each kept as a `summary.json` beside
its hit lists — the owner's material, like the questions. **Before the graph.**

| arm — the run | R@1 | R@3 | R@5 | R@10 | MRR@10 | + `rerank-3-lite`, 20 concepts |
|---|---|---|---|---|---|---|
| `embeddinggemma-2:270m`, 768 dimensions — `gemma270-ctitle` | 40.0 % | 64.3 % | 72.9 % | 82.9 % | 0.543 | 62.9 / 84.3 / 84.3 / 84.3 %, 0.731 |
| `leoipulsar/harrier-0.6b`, 1024 dimensions — `harrier06-ctitle` | 38.6 % | 61.4 % | 70.0 % | 77.1 % | 0.523 | 55.7 / 78.6 / 78.6 / 80.0 %, 0.666 |

With the concept's title before the text the default model gives 82.9 % and
87 % reranked under the new rule (the table above): the two local models find
10 and 13 points less at R@5 before the reranker, 3 and 8 after it. What the
pass costs: the 5,758 chunks embedded in 5,830 s
and 14,858 s (90 batches of 64; a batch 64 s and 156 s at the median), a
query's embedding 112 ms and 359 ms at the median (206 ms and 1,845 ms at
p95) — the query's wait is the local model's price — and the reranker 0.0102
and 0.0096 USD for the 75 questions. A third arm, `gemma270-title` (the
breadcrumb for the title, EmbeddingGemma's form of the input as it is), stopped
in its embedding pass — 38 of the 90 batches in 2,316 s, exit 1 — and has no
figure; the two arms on the input as it is (`gemma270-plain`, `harrier06`)
left with an error too.

## Cost and latency

Per 75 questions, as OpenRouter reported them on 2026-12-04; the latency as
seen from this box (p50 over the questions; p50 / p95 of the server's own
`memory_query_log` through the product):

| reranker | a pass | a query | from the box | through the product (`vector+rerank`) |
|---|---|---|---|---|
| `mongodb/rerank-3-lite` | $0.010 | $0.00014 | 292 ms | 755–770 / 2370–2860 ms |
| `cohere/rerank-5-fast` | $0.010 | $0.00013 | 353 ms | 750–1220 / 2990–3920 ms |
| `qwen/qwen3-reranker-8b` | $0.125 | $0.0017 | 559 ms | 1023 / 2720 ms |

The vector search alone, the embedding of the query included, was 312–458 /
1770–2760 ms; the word search with `rerank-3-lite` and no embeddings endpoint
316–377 / 390–520 ms. Twenty texts go to the reranker under either rule, so the
bill does not change: about 6,800 tokens a query, the candidate chunks' size.

## Caveats

One corpus and 70 answerable questions: a question is 1.4 points, and the three
gained here are within what a second embedding pass moves (one to two
questions, § 2). What carries the rule is that it lost nothing on any pair —
five here, four more through the product — and that its mechanism is visible:
an answer of thirteen files became an answer of twenty. The reranker is a
second provider that sees the query and the candidate texts in plaintext
(SECURITY.md); it stays opt-in. The vectors are `halfvec`; the gold is strict.

## Reproducing

A scratch database on the ParadeDB image; `capsa import --dir <the 899 files>
--slug agentops-okf --wrap` with `CAPSA_EMBEDDINGS_BASE_URL` on OpenRouter and
the default model (339 s, the vectors made at the import); `capsa serve` with
`CAPSA_RERANK_BASE_URL=https://openrouter.ai/api/v1` and a
`CAPSA_RERANK_MODEL`, or without them; one `memory_search` a question with
`limit: 50`, scored by [recompute_agentops.py](../../scripts/recompute_agentops.py). The
harness rows: the models' embeddings in batches of 64, the cosine in NumPy,
`/api/v1/rerank` with the chunk's breadcrumb and text. The scripts are not in
the tree; the answers of the product's runs are the owner's material, like the
questions.
