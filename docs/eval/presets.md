# The presets: quality × price × latency, and the values capsa ships with

Written on 2026-12-05 from the runs of the quality steps, each named beside its
row. A preset is a named choice of an embedding recipe, a model and its width, a
reranker and a search mode. The question set is the product's own benchmark:
75 questions over `agentops-okf` (898 concepts, 5,758 chunks; 70 answerable, 5
negative), one `memory_search` a question, `limit: 50`, scored by
[recompute_agentops.py](../../scripts/recompute_agentops.py). **Every row of the first two
tables was measured on the graph** — HelixDB v0.0.21, through the product — on
2026-12-05; the rows before the graph stand under their own label and never in
these columns ([agentops_okf.md](agentops_okf.md)).

## 1. Quality on the graph

| arm — recipe · width · reranker | R@1 | R@3 | R@5 | R@10 | MRR@10 | the run |
|---|---|---|---|---|---|---|
| `v1` · 1024 · none | 51.4 | 74.3 | 80.0 | 85.7 | 0.641 | [helixdb.md](helixdb.md), 2026-12-05 |
| `v1` · 1024 · `rerank-3-lite` | 64.3 | 88.6 | 90.0 | 90.0 | 0.761 | the same |
| **`v2` · 1024 · none** | **64.3** | **85.7** | **88.6** | **94.3** | **0.749** | run A |
| `v2` · 1024 · `rerank-3-lite` | 64.3 | 84.3 | 85.7 | 85.7 | 0.737 | run A |
| `v1` · 512 · none | 50.0 | 74.3 | 80.0 | 85.7 | 0.630 | run B |
| `v1` · 256 · none | 44.3 | 72.9 | 78.6 | 84.3 | 0.591 | run C |
| `v2` · 512 · none — the width shipped from the commit of the width until 2026-12-06 | — | — | **not measured here** — of the default model since, 81.4 % / 0.633 ([models.md](models.md) §7) | — | — | — |
| the words (BM25), `CAPSA_FTS_NORM` off | 30.0 | 50.0 | 58.6 | 67.1 | 0.419 | [helixdb.md](helixdb.md) |
| the words, `CAPSA_FTS_NORM` on | 30.0 | 52.9 | 61.4 | 68.6 | 0.429 | run D |
| the words, on, + `rerank-3-lite` | 52.9 | 74.3 | 75.7 | 77.1 | 0.638 | run D |

Paired at R@5 against the arm measured beside it (of 70): `v2` against `v1` at
1024 — both 55, only `v1` 1, only `v2` 7; `v2` with the reranker against `v1`
with it — both 60, 3 / 0: **the reranker inverts the order of the recipes**.
512 against 1024 — both 55, 1 / 1. The words on against off — both 39, 2 / 4.

**The runs.** Run A (04:28–05:03 UTC, the commit that introduced
`CAPSA_EMBEDDINGS_RECIPE`, 2026-12-05): `CAPSA_EMBEDDINGS_RECIPE=v2`
on `Qwen/Qwen3-Embedding-8B` through OpenRouter, the server in memory, the
before-arm the kept answers of the same morning's run. Run B and run C
(04:36–05:33 UTC, the same day): the same model, `CAPSA_EMBEDDINGS_DIM` 512
then 256, the width's pin lifted in an export of the branch and not yet in the
product, the before-arm the same kept answers. Run D (the normalisation): the
setting on, the corpus twice in the
index — once alone after the fill-pass it reads 60.0 at R@5 (morph 10 of 15
against 11).

## 2. Latency and price on the graph

| arm | the service, p50 / p95 | the store's call, p50 / p95 | the query's embedding, USD per 1,000 searches | the reranker, USD per 1,000 searches | an import of the 5,758 chunks |
|---|---|---|---|---|---|
| `v1` · 1024 · none | 829 ms / 29.1 s | 293 / 324 ms | 0.003–0.033 | 0 | 0.0062–0.0326 USD, 361–703 s |
| `v1` · 1024 · `rerank-3-lite` | 1 434 ms / 9.5 s | the same | the same | 0.14 | the same |
| `v2` · 1024 · none | not measured | not measured | 0.033 | 0 | 0.0179 USD, 440.5 s |
| `v1` · 512 · none | 1 448 / 7 202 ms | 210 / 244 ms | at most 0.015 | 0 | 0.0191 USD, 429.0 s |
| `v1` · 256 · none | 763 / 10 074 ms | 151 / 171 ms | at most 0.017 | 0 | 0.0177 USD, 432.6 s |
| the words, off | 15.3 s for the 75 questions | 55 ms ([helixdb.md](helixdb.md)); 58 / 72 (run D) | 0 | 0 | no vector to make; 15–18 s without embeddings |
| the words, on | 15.9 s for the 75 questions | 51 / 58 ms | 0 | 0 | the same; run D's reranked arm 0.0067 USD for 75 questions |

**The arithmetic, from what a run measured.** The service's time is
`latency_ms` of the pass's 75 calls, the provider's call included — that call
is most of it, and the p95 is the provider's (the slowest call of one morning:
46 s). The store's call is `BenchmarkX1CallCost`, 200 calls. A price is a
window's measured cost: `v2` — 0.0025 USD for 75 questions ÷ 75 × 1,000 =
0.033; 512 and 256 — the pass and the benchmark together 0.0011 and 0.0013 USD,
so the pass alone is under 0.015 and 0.017 per 1,000. The range 0.003–0.033 is
the README's ("What a search costs", after [design.md](../design.md) §12): two
hosted runs of the query's embedding. The reranker cost about
0.010 USD for 75 questions on `v1` — 0.13 per 1,000; 0.14 is the same figure
at 0.00014 a query, and on `v2` its window is not separable from another
step's import. **The price per 1M
tokens written** is measured since this page's first version, for the default
of that day only, `qwen3-embedding-8b` — and, in the same page, for [`pplx-embed-v2`](https://huggingface.co/perplexity-ai/pplx-embed-v2-context-0.6b) — open weights under MIT, 1024 wide, [hosted at OpenRouter](https://openrouter.ai/perplexity/pplx-embed-v2-context-0.6b) — since it is the default: 0.020 — by [models.md](models.md): 0.0108 USD per 1M written (a pass of 1.90M tokens, 0.0205 USD,
the endpoint's own `usage.cost` counted at a proxy, which the product drops). Before that no run
counted an import's tokens, and what each row had was the price of one import of this corpus, in
the last column. A hosted model's two runs of the same import differ five times
(0.0062 and 0.0326 USD) for a reason not measured.

**What a narrower width moves.** A 512-wide vector is 11.8 MB for this corpus
against 23.6 MB at 1024 (4 bytes × width × 5,758 — arithmetic, not a file the
in-memory server wrote) and the store's vector search answers in 210 ms at p50
against 293 (−28 %); at 256, 5.9 MB and 151 ms, under the quality floor (MRR
0.591 against 0.621 allowed). The service's time did not follow: it is the
provider's. The [resource benchmark](resources.md) ran at 1024 and says nothing
about another width.

## 3. Before the graph — never beside a row above

| arm (the harness, 2026-12-04, [rerank.md](rerank.md)) | R@5 / MRR | + `rerank-3-lite` | a query's embedding | the corpus embedded | price |
|---|---|---|---|---|---|
| `embeddinggemma-2:270m`, 768 wide, the title's recipe | 72.9 % / 0.543 | 84.3 % / 0.731 | 112 ms at the median, 206 at p95 | 5,830 s | 0 USD a search |
| the same on PostgreSQL: `rerank-5-fast`, `qwen3-reranker-8b` | 87 % / 0.725; 89 % / 0.716 | — | 353 and 559 ms a call | — | 0.13 and 1.70 USD per 1,000 searches |

## 4. The presets

| preset | what it is | R@5 / MRR on the graph | USD per 1,000 searches | the service, p50 / p95 | what a user sets | status |
|---|---|---|---|---|---|---|
| `local` | a local model, 0 USD a search | not measured through the product | 0 | not measured | `CAPSA_EMBEDDINGS_BASE_URL`, `CAPSA_EMBEDDINGS_MODEL`, `CAPSA_EMBEDDINGS_DIM` (768 for the model above), `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` | **a proposal**: its rows are the harness's |
| `cheap` | `v2`, the default model, no reranker | **84.3 % / 0.701 — `pplx-embed-v2`, the default since 2026-12-06, at the shipped 1024 wide**; the former default, `qwen3-embedding-8b`: 88.6 % / 0.749 at 1024 wide, **not measured at 512** | 0.04 for `pplx-embed-v2`; 0.033 for `qwen3-embedding-8b` at 1024 wide | 0.68 s / 0.91 s for `pplx-embed-v2`; 0.9 s / 1.8 s for `qwen3-embedding-8b` at 1024 wide ([models.md](models.md)) | the shipped values — nothing to set | **the shipped values** — by the owner's decision of 2026-12-06, against the rule (§5); the rule's own row stays beside it |
| `best` | `v1` + `rerank-3-lite` — the highest R@5 measured | 90.0 % / 0.761 | 0.14 + the embedding's 0.003–0.033 | 1 434 ms / 9.5 s | `CAPSA_EMBEDDINGS_RECIPE=v1` and the reranker's variables (the README, "Reranking") | **every number but one is on the graph** |

**The rule, applied.** A preset is offered when each of its numbers is measured
on the graph through the product. `best` is the highest R@5 measured, whatever
it costs: 90.0 %, the vectors of `v1` with `rerank-3-lite`. `cheap` is the least
expensive arm within three questions of it: `v2` alone, 88.6 % — one question
under `best`, no reranker to pay. No preset is offered today by the letter of
the rule: the price per 1M tokens written is measured for none, `cheap` has no
latency and no row at its width, `local` has nothing on the graph. (Written on
2026-12-05. Since the default moved to `pplx-embed-v2`, `cheap` has its row and
its latency in the table above — §5.)

**What was measured and not taken.** The reranker on `v2` found less than `v2`
alone (85.7 against 88.6) at 0.14 USD a thousand queries: it is not in `cheap`,
and it stays in `best` only as `v1`'s arm until a run on the shipped values
shows it above `v2` alone. The Russian normalisation of the word search: 61.4
against 58.6, two questions lost where one is allowed — `CAPSA_FTS_NORM` stays
opt-in. The hybrid (vectors + BM25, fused in Go): 75.7 % / 0.566 against the
vectors' 80.0 / 0.637 of the same run — out of the tree. The ranking signals
without a model (trust, freshness, the concept's type): none gains three
questions or 0.03 of MRR; the type costs seven — out of the tree.

**The other models — a line a model, each a candidate for a preset.** Seven
models on the graph — six on 2026-12-05 and one the night after — each on a
server of its own, recipe `v2`, 1024 wide, no reranker, against the before-arm
of the chain: the default of that day, `qwen3-embedding-8b`, 88.6 % / 0.739 at R@5 / MRR. Every number with its
run is in [models.md](models.md).

| model | R@5 / MRR@10 | W / T / L of 70 at R@5, against `qwen3-embedding-8b` | a search, p50 / p95 | an import of the 5,758 chunks | why it is not a preset |
|---|---|---|---|---|---|
| `google/gemini-embedding-2` | 85.7 % / 0.707 | 3 / 57 / 5 | 879 ms / 1.0 s | 0.353 USD, 232 s | the nearest in quality, at twenty times the price; a net loss of two |
| `google/gemini-embedding-001` | 85.7 % / 0.669 | 2 / 58 / 4 | 1.3 s / 1.4 s | 0.265 USD, 376 s | the same R@5 as the row above, 0.070 of MRR under `qwen3-embedding-8b`; fifteen times its price (measured the night after, against the default of the day before) |
| `perplexity/pplx-embed-v2-context-0.6b` | 84.3 % / 0.701 | 1 / 58 / 4 | 679 ms / 913 ms | 0.035 USD, 165 s | **the default since 2026-12-06**, by the owner's decision against the rule (§5) — by the rule: the fastest arm of the day, at twice the price; four lost |
| `baai/bge-m3` | 82.9 % / 0.668 | 2 / 56 / 6 | 869 ms / 1.2 s | 0.016 USD, 254 s | the open reference, `qwen3-embedding-8b`'s price; six lost |
| `qwen/qwen3-embedding-4b` | 80.0 % / 0.672 | 0 / 56 / 6 | 1.3 s / 3.3 s | 0.038 USD, 337 s | `qwen3-embedding-8b`'s smaller sibling; nothing gained |
| `mongodb/voyage-4-lite` | 78.6 % / 0.652 | 0 / 55 / 7 | 751 ms / 888 ms | 0.040 USD, 212 s | seven lost |

## 5. The defaults

The shipped values are `cheap`'s: quality first, then price. A default moves
only by the rule of its own step:

| setting | shipped | the rule | measured |
|---|---|---|---|
| `CAPSA_EMBEDDINGS_RECIPE` | `v2` — since the commit that followed this page's first one; `v1` before it | both R@5 and MRR better, at most one question lost | 88.6 against 80.0, 0.749 against 0.641, one lost of 70 — holds |
| `CAPSA_EMBEDDINGS_DIM` | `1024` — unset, the model's own width, since the default moved on 2026-12-06; `512` from the commit of the width until that day; 1024 before it | the narrowest width within one question and 0.02 of MRR | of `qwen3-embedding-8b`: 512 was equal at R@5, −0.011 — it held; 256 fails on MRR. Of `pplx-embed-v2` ([models.md](models.md) §7): 512 loses 2.9 points at R@5 and 0.065 at MRR, seven of the first place — 1024 holds, by the owner's decision |
| `CAPSA_RERANK_BASE_URL` | unset — opt-in | not below `v2` alone | 85.7 against 88.6 — stays off |
| `CAPSA_FTS_NORM` | `0` — opt-in | both better, at most one question lost | loses two — stays off |

**The model moved on 2026-12-06, by a decision and not by the rule.** The rule
below was not met: `pplx-embed-v2` finds 84.3 % / 0.701 against
`qwen3-embedding-8b`'s 88.6 % / 0.739 — one question won and four lost of 70
([models.md](models.md)) — and the owner decided for it: open weights under
MIT, so the same model runs on a host of one's own and nothing leaves it; the
fastest arm of the line-up (679 ms at p50 for a query); about 0.02 USD a
million tokens. **The shipped values are `cheap`'s
still, and `cheap` is `pplx-embed-v2`'s row now**, measured at the shipped
width, 1024 — its own. The width is not 512 any more: the default's own two
widths are [models.md](models.md) §7 — 81.4 % / 0.633 at 512 against 84.3 % /
0.701 at 1024. What a user who wants the last four
points sets: `CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b`, then `capsa
index`. The decision is [journal 040](../journal/040-2026-12-06-the-default-model-is-pplx-embed-v2.md).

Both are the default, each since a commit of its own: `cheap` is what an unset
configuration gives. What a switch costs a stored installation — the recipe's
first: every stored vector is another identity's (`<model>` is `v1`; `<model>@v2` is
`v2`) and is not ranked until `capsa index` has made it again — `capsa doctor`
names the count while they wait. The width's: nothing of the kind — a vector's
identity carries no width at 1024, the width every graph had before the width
was a setting, nor at 512, so no stored vector is renamed; but a graph that
holds 512-wide vectors — the width shipped between 2026-12-05 and
2026-12-06 — cannot take a 1024-wide index until the old vectors are cleared,
which no command does yet: such an installation keeps
`CAPSA_EMBEDDINGS_DIM=512`, and nothing changes for it. The figures of §2–4 are
at 1024 wide; at 512 one arm was measured against 1024 (§2: both 55 of 70, one
lost and one gained; MRR −0.011), and the default's own 512 is
[models.md](models.md) §7.

## What is still not measured

- `v2` at 512 under `qwen3-embedding-8b` — its price per 1,000 searches; its
  quality and its latency are §2's. The default model's own 512 is
  [models.md](models.md) §7.
- The reranker on the shipped values: above `v2` alone or not.
- The service's p50 / p95 of `v2` at 512; at 1024 wide it is measured (0.68 s /
  0.91 s for the default, [models.md](models.md)); a search at 512 of the default
  is 474 / 615 ms ([models.md](models.md) §7).
- The price per 1M tokens written for a preset but `cheap`: the default's is measured
  ([models.md](models.md)).
- `local` through the product: the host has no Ollama; the harness's rows stand.
