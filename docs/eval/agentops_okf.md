# Every arm on one corpus: agentops-okf

> **Which store (2026-12-05).** Every row of this page was measured on the store the graph
> replaced, except the page's own HelixDB row under "Word search in other engines". The product's
> three arms on the graph — vectors 51 / 74 / 80 / 86 %, with `rerank-3-lite` 64 / 89 / 90 / 90 %,
> the word search 30 / 50 / 59 / 67 % — are in [helixdb.md](helixdb.md). The arms measured on the graph after
> that run — the embedding recipe `v2`, the widths 512 and 256, the word search's normalisation — and the
> presets built from them are in [presets.md](presets.md), each with its run; the embedding
> models measured on the graph are in [models.md](models.md).

The reports under `docs/eval/` measured their arms on **two corpora**, and
for a while one table in the README put them side by side as if they were
one: the vectors and grep came from the repository-docs corpus of the first
experiment ([models_strict.md](models_strict.md): bge-m3 91 %, Qwen3-8B 93 %,
grep 37 % R@5), and the product's word search came from `agentops-okf`
([fts_neutral.md](fts_neutral.md): 24 %). This page is the correction: every
arm that has a number on `agentops-okf`, on that corpus alone, with its method
and its date. The README's table is this one.

**The corpus.** `agentops-okf`, an OKF bundle of 899 files imported through
the product (`capsa import --wrap`): 898 concepts, **5,758 chunks**, 534
edges. **The questions:** its 75 (70 answerable with a gold file, 5 negative),
written blind — by an agent that knew nothing of the retrieval methods. The
corpus and the questions are private material and are not in the tree; the
question set is described in [design.md](../design.md) §4.

**The metric**, the same for every row: file-level recall — a hit is a gold
file among the first k distinct files in answer order — and MRR over ranks 1
to 10. A question counts once whatever the chunking under it; the vectors'
rows are the experiment's over its own chunks, the product's rows are over the
5,758.

**No split.** The question set is private and its 70 answerable questions are too few for dev and holdout:
every figure on this page is one of the whole set, as the two public runs were before
[their two columns](holdout.md).

## The arms

| arm | R@1 | R@3 | R@5 | R@10 | MRR@10 | how | when |
|---|---|---|---|---|---|---|---|
| vectors, Qwen3-8B, no rerank | 57% | 80% | **87%** | 93% | 0.698 | the first experiment's loader and vectors, over its chunks | hit lists of 2026-12-02; recomputed 2026-12-04 |
| the same + qwen3-reranker-8b | **74%** | **91%** | **91%** | **91%** | **0.826** | the same, a cross-encoder over the candidates | the same |
| the same + rerank-3-lite | 76% | 91% | 91% | 91% | 0.833 | the same | the same |
| **vectors, the default model, no rerank — the product** | 51% | 71% | **80%** | 86% | 0.634 | `memory_search`, the vectors made by the product itself, `limit: 50` | measured 2026-12-04, [rerank.md](rerank.md) |
| **the same + `rerank-3-lite`, the best chunk of 20 concepts — the product** | **63%** | **87%** | **89%** | **89%** | **0.746** | the same, a cross-encoder over twenty documents | the same |
| the same + `rerank-3-lite`, the first 20 chunks | 61% | 83% | 84% | 84% | 0.720 | the same, the rule before [journal 024](../journal/024-2026-12-04-the-reranker-judges-documents.md) | the same |
| the same + Cohere `rerank-5-fast`, 20 concepts | 60% | 87% | 87% | 90% | 0.725 | the same | the same |
| the same + `qwen3-reranker-8b`, 20 concepts | 61% | 81% | 89% | 89% | 0.716 | the same | the same |
| **word search: BM25 through pg_search — the product** | 29% | 47% | **56%** | 60% | 0.390 | `memory_search`, no embeddings provider, `limit: 50` | measured 2026-12-04, [fts_bm25.md](fts_bm25.md) |
| the same + `rerank-3-lite`, 20 concepts, no embeddings endpoint | 49% | 69% | 69% | 69% | 0.583 | the same, a cross-encoder over the word search's twenty documents | measured 2026-12-04, [rerank.md](rerank.md) |
| word search: the `tsvector` build, the default — the product | 9% | 16% | 24% | 29% | 0.142 | `memory_search`, no embeddings provider, `limit: 50` | measured 2026-12-03, [fts_neutral.md](fts_neutral.md) |
| grep-literal (the experiment's harness) | 13% | 27% | 36% | 51% | 0.236 | the files, whole | hit lists of 2026-12-02; recomputed 2026-12-04 |
| grep-focused (the harness's) | 16% | 34% | 41% | 41% | 0.256 | the files, whole | the same |
| grep-stem (the harness's) | 3% | 13% | 23% | 36% | 0.113 | the files, whole | the same |

The first experiment's three vector rows and the three grep rows are
recomputed from the hit lists it left (`xr_agentops_qwen8.raw.json`,
`grep_agentops.raw.json`, not in the tree) with
[recompute_agentops.py](../../scripts/recompute_agentops.py) — the arithmetic of the
published harness in one file. The product's rows — its word search, and its
vectors with and without a reranker — are from the runs their reports
describe: over the product's own 5,758 chunks, with the vectors it made. Every row answers "returned anything" on the five
unanswerable questions (5 of 5, each arm).

## What the table says

- **Vectors, and it is not close.** Through the product: 80 % R@5 with no
  reranker and 89 % with `rerank-3-lite` judging twenty documents, against the
  best word search's 56 % (69 % with the same reranker) and grep's 36 %. The
  first experiment's 87 % and 91 % are over its own chunks: on the product's
  5,758 the same model gives 75.7 % before the service's lexical pass and the
  diversity rule, 80 % after them ([rerank.md](rerank.md)).
- **The product's word search is where a real BM25 is**, whichever engine
  makes it — and no longer under grep. Per category (R@5, n = 15, 15, 15, 10,
  10, 5), the product's vectors with no rerank against BM25: `exact` 67 %
  against 47 %, `morph` 73 % against 53 %, `paraphrase` 87 % against 73 %,
  `xling` 80 % against 20 %, `multi` 100 % against 80 %, `current` 80 % against
  60 %.
- **A hybrid was measured and is not the default**: reciprocal-rank fusion of
  the Qwen3-8B hit lists with an offline BM25 over the same texts gave R@5
  74 % at equal weight, 79 % with BM25 weighted 0.3 and 71 % weighted 3.0 —
  under the vectors' 87 % (the owner's comparison of 2026-12-04, the research
  report behind [journal 023](../journal/023-2026-12-04-word-search-is-bm25-through-pg-search.md);
  its scripts are not in the tree). Measured again on 2026-12-04 on the
  product's chunks, with the product's own BM25 over a copy of its index
  ([rerank.md](rerank.md)): a chunk-level fusion gives 80 % R@5 against the
  vector order's 75.7 % on `qwen3-embedding-8b`, with the first place lower
  and MRR unchanged, and the same shape on three other embedding models — the
  third and the tenth places up, the first down. Word search stays the
  fallback.

## Word search in other engines, the same texts and questions

The owner's comparison of 2026-12-04 that the decision came from — the same
5,758 texts and 75 questions, each engine's own BM25, not re-run here and not
through the product:

| implementation | R@1 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|
| pg_search 0.27.1, `text \|\|\| $1`, in capsa's query shape (join, bundle, status) | 29% | **56%** | 60% | 0.390 |
| the same, `text \|\|\| $1 OR heading \|\|\| $1` | 33% | 57% | 61% | 0.420 |
| Qdrant 1.20.3, BM25, `word` tokenizer | 27% | 57% | 64% | 0.397 |
| HelixDB 0.0.21, text index | 30% | **59%** | 67% | 0.419 |
| BM25 in the application, offline over the same chunks | 30% | **59%** | 66% | 0.418 |
| the same offline BM25, with the five-character cut | 13% | 26% | 43% | 0.201 |

## What has no number here

- **bge-m3, `pplx-embed-v2` and `voyage-4-lite` on this corpus through the
  product**: not run. Through OpenRouter by the harness, not through the
  product: 71.4, 77.1 and 70.0 % R@5 with no reranker, 84.3, 88.6 and 82.9 %
  with `rerank-3-lite` over twenty concepts ([rerank.md](rerank.md)). The 91 %
  of bge-m3 in [models_strict.md](models_strict.md) is the other corpus's.
- **The lenient gold set** exists for the vector and grep arms; it was not
  recomputed.
- **The multimodal candidate** of [models_pplx_v2.md](models_pplx_v2.md): the
  other corpus's.
- **Two local embedding models on this corpus** — Ollama on the box, CPU only,
  the harness, the concept's title before the chunk's text, measured
  2026-12-04 before the graph: `embeddinggemma-2:270m` 40.0 / 64.3 / 72.9 /
  82.9 %, MRR 0.543, 84.3 % with `rerank-3-lite`; `leoipulsar/harrier-0.6b`
  38.6 / 61.4 / 70.0 / 77.1 %, 0.523, 78.6 % reranked — the runs
  `gemma270-ctitle` and `harrier06-ctitle` ([rerank.md](rerank.md), "Two
  local models"). On the input as it is the local models have no complete run.

## Reproducing

The hit lists are arguments to [recompute_agentops.py](../../scripts/recompute_agentops.py):
`recompute_agentops.py QUESTIONS.json HITS.json …`, one line an arm, with R@5
by category. The product's rows: a scratch database on the ParadeDB image, no
embeddings endpoint, `memory_search` with `limit: 50` for each question — the
method of [fts_bm25.md](fts_bm25.md) and [fts_neutral.md](fts_neutral.md).
