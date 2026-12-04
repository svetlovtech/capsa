# Every arm on one corpus: agentops-okf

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

## The arms

| arm | R@1 | R@3 | R@5 | R@10 | MRR@10 | how | when |
|---|---|---|---|---|---|---|---|
| vectors, Qwen3-8B, no rerank | 57% | 80% | **87%** | 93% | 0.698 | the first experiment's loader and vectors, over its chunks | hit lists of 2026-12-02; recomputed 2026-12-04 |
| the same + qwen3-reranker-8b | **74%** | **91%** | **91%** | **91%** | **0.826** | the same, a cross-encoder over the candidates | the same |
| the same + rerank-3-lite | 76% | 91% | 91% | 91% | 0.833 | the same | the same |
| **word search: BM25 through pg_search — the product** | 29% | 47% | **56%** | 60% | 0.390 | `memory_search`, no embeddings provider, `limit: 50` | measured 2026-12-04, [fts_bm25.md](fts_bm25.md) |
| word search: the `tsvector` build, the default — the product | 9% | 16% | 24% | 29% | 0.142 | `memory_search`, no embeddings provider, `limit: 50` | measured 2026-12-03, [fts_neutral.md](fts_neutral.md) |
| grep-literal (the experiment's harness) | 13% | 27% | 36% | 51% | 0.236 | the files, whole | hit lists of 2026-12-02; recomputed 2026-12-04 |
| grep-focused (the harness's) | 16% | 34% | 41% | 41% | 0.256 | the files, whole | the same |
| grep-stem (the harness's) | 3% | 13% | 23% | 36% | 0.113 | the files, whole | the same |

The three vector rows and the three grep rows are recomputed from the hit
lists the experiment left (`xr_agentops_qwen8.raw.json`,
`grep_agentops.raw.json`, not in the tree) with
[recompute_agentops.py](recompute_agentops.py) — the arithmetic of the
published harness in one file. The product's two rows are from the runs their
reports describe. Every row answers "returned anything" on the five
unanswerable questions (5 of 5, each arm).

## What the table says

- **Vectors, and it is not close.** 87 % R@5 against the best word search's
  56 % and grep's 36 %. With a cross-encoder on the candidates, 91 % and a
  first result that is right three times in four.
- **The product's word search is where a real BM25 is**, whichever engine
  makes it — and no longer under grep. Per category (R@5, n = 15, 15, 15, 10,
  10, 5), the vectors with no rerank against BM25: `exact` 87 % against 47 %,
  `morph` 73 % against 53 %, `paraphrase` 87 % against 73 %, `xling` 100 %
  against 20 %, `multi` 100 % against 80 %, `current` 80 % against 60 %.
- **A hybrid was measured and is not the default**: reciprocal-rank fusion of
  the Qwen3-8B hit lists with an offline BM25 over the same texts gave R@5
  74 % at equal weight, 79 % with BM25 weighted 0.3 and 71 % weighted 3.0 —
  under the vectors' 87 % (the owner's comparison of 2026-12-04, the research
  report behind [journal 023](../journal/023-2026-12-04-word-search-is-bm25-through-pg-search.md);
  its scripts are not in the tree). Word search stays the fallback.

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

- **bge-m3 on this corpus**: not run (about 1.5 hours on this machine's CPU).
  Its 91 % in [models_strict.md](models_strict.md) is the other corpus's.
- **The lenient gold set** exists for the vector and grep arms; it was not
  recomputed.
- **The multimodal candidate** of [models_pplx_v2.md](models_pplx_v2.md): the
  other corpus's.
- A reranker over the product's BM25 candidates: not measured.

## Reproducing

The hit lists are arguments to [recompute_agentops.py](recompute_agentops.py):
`recompute_agentops.py QUESTIONS.json HITS.json …`, one line an arm, with R@5
by category. The product's rows: a scratch database on the ParadeDB image, no
embeddings endpoint, `memory_search` with `limit: 50` for each question — the
method of [fts_bm25.md](fts_bm25.md) and [fts_neutral.md](fts_neutral.md).
