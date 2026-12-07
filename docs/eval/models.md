# The embedding models on the graph: the line-up of a day through the product

> **Which store, which corpus (2026-12-05).** Every row of the first table was measured on
> HelixDB v0.0.21, through the product, on `agentops-okf` (898 concepts, 5,758 chunks) and its
> 75 questions. The reports of the line-ups before the graph — [models_strict.md](models_strict.md)
> (nine models, the first experiment's corpus), [models_pplx_v2.md](models_pplx_v2.md),
> [rerank.md](rerank.md) — were measured on the store the graph replaced, two of them on another
> corpus: **no row of theirs stands beside a row of this page** ([agentops_okf.md](agentops_okf.md)).

**The question.** Which embedding model should capsa ship as its default, and which should the
README name as the alternatives — on the graph, through the product? The line-up was read on
2026-12-03/04; `qwen3-embedding-8b` won it and was the default until 2026-12-06. Until this page no model but the
default had been measured on the graph.

**The answer by the rule — and the owner decided otherwise the same day: the default is `pplx-embed-v2` since 2026-12-06 (the end of this page, journal 040).** On the same 75 questions, in one run, no other model served
that day found as much at any cut: `qwen3-embedding-8b`'s 88.6 % at R@5 is 2.9 points over the two nearest
(`google/gemini-embedding-2`, at twenty times its price, and `google/gemini-embedding-001`, at
fifteen — measured the night after) and 4.3 over the nearest that costs
twice (`perplexity/pplx-embed-v2-context-0.6b`); `bge-m3`, the open reference, found 82.9 %. On the two
public sets of section 6 — under the public benchmark's recipe `v1` — the default is over the
published BM25 on both (nDCG@10 0.379 against 0.325 on NFCorpus, 0.755 against 0.665 on SciFact, at
1024 wide) and over `bge-m3` on both; the former default, `qwen3-embedding-8b`, reaches 0.411 and 0.767
there — within two points of the leaderboard's own number for it, and 7.9 and 16.0 points over `bge-m3`.
The rule of the step is under "The rule, applied".

## 1. The method

- **One server a model.** One graph cannot hold the vectors of two models, so every arm had an
  in-memory `helix-server` of its own on its own port and its own import; both were gone before
  the next arm began. The binary is the step's base commit; the recipe is `v2` (the default).
- **Through the product.** `capsa eval run --mode vector`: the import of the corpus with its
  vectors, then one `memory_search` a question, `limit: 50`, no reranker, the words only as the
  fallback. The scorer is [recompute_agentops.py](../../scripts/recompute_agentops.py)'s, in Go.
- **The before-arm is of the same run.** `D` — the default — was measured first, in the same
  chain as the others, so every paired count is between two imports of one run. One arm is the
  exception, and its row says so: `google/gemini-embedding-001` was measured the night after
  (2026-12-06, 00:07–00:15 UTC), after the key's daily reset, against the same `D` of 2026-12-05 —
  a before-arm of another day, not an import of its own.
- **1024 wide for every model.** The shipped width: the same memory a vector, one width for
  every row. `dimensions` is advertised by no model in the catalogue, and answered by all eight
  when asked (one synthetic request a model before its arm). A native-width arm is not measured.
- **What a model gets of its own.** Nothing beyond what the product sets for the family of the
  default: the query instruction is the product's own for the `qwen3-embedding` family and none
  for any other model, no document prefix, and `CAPSA_EMBEDDINGS_INPUT_TYPE` on, so every request
  says `query` or `document`. That is what each measured model's card asks for, bar the prefixes
  and task types under "What the product cannot say for a model".
- **Tokens and price are counted at the endpoint.** A counting proxy on loopback stood between
  the product and OpenRouter — the product made every call — and kept each response's `usage`
  (`prompt_tokens`, `cost`), which the product itself drops. A pass's USD is that `cost` summed;
  the key's balance was read before and after every arm, and the two agree to a percent. A list
  price is the catalogue's per 1M input tokens, read 2026-12-05. Latency is the service's
  `latency_ms` of the 75 calls, the provider's call included — so it is the hosted endpoint's
  as much as the search's.
- **The key's limit is 1 USD a day** (`GET /api/v1/key`: `limit 1`, `limit_reset daily`, read
  2026-12-05). A pass costs 0.02 to 0.35 USD; this page's measurements took 0.78 USD of one
  day's limit, and the chain's seventh arm had its questions refused (section 2) — one model
  waited for the reset and was measured the night after.

## 2. Quality on the graph — one run, 2026-12-05, 21:17–21:55 UTC, and one arm the night after

Recipe `v2`, 1024 wide, no reranker; R@5 by file, MRR over ranks 1 to 10; paired at R@5 against
`D` over the 70 answerable questions (W: the model alone finds it, T: both, L: the default
alone — six questions neither arm of any pair finds at R@5).

| model, as the endpoint spells it | R@1 | R@3 | R@5 | R@10 | MRR@10 | W / T / L of 70 at R@5, against `D` | the run |
|---|---|---|---|---|---|---|---|
| `qwen/qwen3-embedding-8b` — `D`, the default | **62.9** | **87.1** | **88.6** | **94.3** | **0.739** | — | this run |
| `google/gemini-embedding-2` | 58.6 | 81.4 | 85.7 | 91.4 | 0.707 | 3 / 57 / 5 | the same |
| `google/gemini-embedding-001` | 52.9 | 80.0 | 85.7 | 88.6 | 0.669 | 2 / 58 / 4 | 2026-12-06, 00:07–00:15 UTC, against this run's `D` |
| `perplexity/pplx-embed-v2-context-0.6b` | 58.6 | 78.6 | 84.3 | 92.9 | 0.701 | 1 / 58 / 4 | the same |
| `baai/bge-m3` | 55.7 | 75.7 | 82.9 | 90.0 | 0.668 | 2 / 56 / 6 | the same |
| `qwen/qwen3-embedding-4b` | 55.7 | 78.6 | 80.0 | 90.0 | 0.672 | 0 / 56 / 6 | the same |
| `mongodb/voyage-4-lite` | 54.3 | 71.4 | 78.6 | 88.6 | 0.652 | 0 / 55 / 7 | the same |

`D` reproduces run A of [presets.md](presets.md) at R@5 and R@10 to the digit (88.6, 94.3) and
differs at R@1, R@3 and MRR by one question (62.9 against 64.3, 0.739 against 0.749): the noise
of a second import. The five unanswerable questions returned a result on every arm
(`negative_returned` 5 of 5): no model tells them apart, and the cut of a vector search is not
where an answer is refused. `gemini-embedding-001` finds as many as `gemini-embedding-2` in the
first five (85.7) and as few as `voyage-4-lite` in the first ten (88.6, against the default's 94.3).

**Left out, and named.** `openai/text-embedding-3-large` (0.13 a 1M) — its pass was embedded and
paid (5,758 chunks, 2.00M tokens, 0.25 USD at the balance) and its 75 questions were answered by
the word search: the endpoint refused every query's embedding with «Key limit exceeded (daily
limit)». Its figures that day are the words' (58.6 % at R@5, MRR 0.419 — the row of
[helixdb.md](helixdb.md)), not the model's: not a row. A second pass is about 0.26 USD, a launch
of its own on a day with room. `nvidia/nemotron-3.5-embed-8b:free` is served by no endpoint under the
key's data policy (404, «0 endpoints out of 1 requested are available matching your guardrail
restrictions and data policy») and `qwen/qwen3-embedding-0.6b` is not served at all.

## 3. Latency and price on the graph — the same run, and the arm of the night after

| model | a search, p50 / p95 | the import, s | tokens, the pass / the 75 queries | USD, the pass / the 75 queries | list price, USD per 1M tokens | the key's balance, USD |
|---|---|---|---|---|---|---|
| `qwen/qwen3-embedding-8b` — `D` | 891 ms / 1 827 ms | 350 | 1.899M / 3 915 | 0.0205 / 0.00004 | 0.01 | 0.0205 |
| `google/gemini-embedding-2` | 879 ms / 1 009 ms | 232 | 1.764M / 2 597 | 0.3528 / 0.00052 | 0.20 | 0.3535 |
| `google/gemini-embedding-001` | 1 272 ms / 1 353 ms | 376 | 1.764M / 2 071 | 0.2646 / 0.00031 | 0.15 | 0.2649 |
| `perplexity/pplx-embed-v2-context-0.6b` | **679 ms / 913 ms** | **165** | 1.741M / 2 174 | 0.0348 / 0.00004 | 0.02 | 0.0351 |
| `baai/bge-m3` | 869 ms / 1 217 ms | 254 | 1.636M / 2 166 | 0.0164 / 0.00002 | 0.01 | 0.0164 |
| `qwen/qwen3-embedding-4b` | 1 276 ms / 3 331 ms | 337 | 1.899M / 3 915 | 0.0380 / 0.00008 | 0.02 | 0.0383 |
| `mongodb/voyage-4-lite` | 751 ms / 888 ms | 212 | 1.887M / 2 340 | 0.0377 / 0.00005 | 0.02 | 0.0398 |
| `openai/text-embedding-3-large` — the pass only, not a row | — | 202 | 2.001M / — | 0.2601 / — | 0.13 | 0.2539 |

**How to read it.** A token count is the provider's tokeniser's, so the pass is 1.64M to 2.00M
tokens for the same 5,758 chunks — not the 1.16M the first experiment's tokeniser counted on its
own corpus. The import's seconds are the pass's (the whole process ran 221 to 471 s, the 75
questions included). The default's pass cost 0.0108 USD per 1M tokens written against a list
price of 0.010 — the first time the price per 1M written is measured for a preset; the other
six passes came to their list price to four digits (`gemini-embedding-001`: 0.1500). The query's
embedding, from the 75 calls' own `cost`: 0.0005 USD per 1 000 searches for the default, 0.0003
for `bge-m3`, 0.0006 for `pplx-embed-v2-context-0.6b`, 0.0006 for `voyage-4-lite`, 0.0010 for
`qwen3-embedding-4b`, 0.0041 for `gemini-embedding-001` and 0.0069 for `gemini-embedding-2`. The
chain of 2026-12-05 — seven passes and six sets of questions — cost 0.76 USD at the balance;
`gemini-embedding-001`'s arm, the night after, 0.26.

`pplx-embed-v2-context-0.6b` is the fastest arm of the day on both counts — 165 s for the pass
and 679 ms at p50 for a search — and loses four questions at R@5. A search's p95 is the hosted
provider's: the default's 1.8 s and `qwen3-embedding-4b`'s 3.3 s are one slow call in seventy-five.

## 4. The line-up, read for the day (2026-12-05, 20:55–21:07 UTC)

**The catalogue.** `https://openrouter.ai/api/v1/embeddings/models` — 43 models;
`/api/v1/models?output_modalities=embeddings` — 48; `/api/v1/models` lists none, `?category=embeddings`
answers 400 and `/embeddings` 404. `supported_parameters` is `[]` for all 48, so `dimensions` is
advertised by no model — and answered by every one asked here.

| model, the catalogue's id | price, USD per 1M input tokens | native width; takes one | MTEB(Multilingual, v2.1), Borda rank of 511 | MTEB(rus, v1.1), of 259 | the page, read the same day |
|---|---|---|---|---|---|
| `qwen/qwen3-embedding-8b` (the default) | 0.01 | 4096; yes | 4 | 5 | [openrouter.ai/qwen/qwen3-embedding-8b](https://openrouter.ai/qwen/qwen3-embedding-8b) |
| `google/gemini-embedding-2` | 0.20 | 3072; 128–3072 | 196 (`-preview`, 28 of 121 tasks scored) | — | [openrouter.ai/google/gemini-embedding-2](https://openrouter.ai/google/gemini-embedding-2), [Google's embeddings page](https://aistudio.google.com/docs/embeddings) |
| `perplexity/pplx-embed-v2-context-0.6b` | 0.02 | 1024; no | absent | absent | [the maker's card](https://huggingface.co/perplexity-ai/pplx-embed-v2-context-0.6b) |
| `baai/bge-m3` | 0.01 | 1024; no | 48 | 34 | [openrouter.ai/baai/bge-m3](https://openrouter.ai/baai/bge-m3) |
| `qwen/qwen3-embedding-4b` | 0.02 | 2560; yes | 6 | 9 | [openrouter.ai/qwen/qwen3-embedding-4b](https://openrouter.ai/qwen/qwen3-embedding-4b) |
| `mongodb/voyage-4-lite` | 0.02 | 1024 default; 256–2048; yes | 422 (2 of 121 tasks scored) | — | [openrouter.ai/mongodb/voyage-4-lite](https://openrouter.ai/mongodb/voyage-4-lite) |
| `openai/text-embedding-3-large` — not a row | 0.13 | 3072; yes | 45 (118 of 121) | — | [openrouter.ai/openai/text-embedding-3-large](https://openrouter.ai/openai/text-embedding-3-large) |
| `google/gemini-embedding-001` | 0.15 | 3072; 128–3072 | 5 | 168 (5 of 23 tasks scored) | [openrouter.ai/google/gemini-embedding-001](https://openrouter.ai/google/gemini-embedding-001) |

The board is the MTEB leaderboard's (`mteb-leaderboard-backend.hf.space/v1`), read for the day.
**Two Perplexity models are in the earlier reports, never one row:** `pplx-embed-v1-0.6b` (0.004
a 1M, no prefix at all, 1024 with MRL; Borda 245 of 511) is the `or:pplx-0.6b` of
[models_strict.md](models_strict.md), and `pplx-embed-v2-context-0.6b` (0.02 a 1M, `input_type`
required, images too) is the `or:pplx-v2-ctx` of [models_pplx_v2.md](models_pplx_v2.md). Both are
served; the second is measured here as the candidate for a visual bundle; the first is not
measured. **Of the newer or higher than these,** by the board and under 1 USD a 1M tokens, the
candidates were `gemini-embedding-001` (5), `text-embedding-3-large` (45) and `gemini-embedding-2`;
the board's top 10 holds no other model the endpoint serves (its first two, `harrier-oss-v1-27b` and
`KaLM-Embedding-Gemma3-12B-2511`, are not in the catalogue). The makers' pages name neither BEIR
set; the board does, for three of these models, and its SciFact / NFCorpus numbers stand beside
ours in section 6.

## 5. What the product cannot say for a model (written down, not built)

1. **It counts neither tokens nor cost**: `internal/embed` drops the endpoint's `usage`. The proxy
   of section 1 is how this page counts them; a user cannot.
2. **Every request carries `dimensions` and `input_type: query|document`**, and nothing else of a
   model's recipe: no `task_type` (Gemini's), no prefix token (pplx v2's own `[Q] ` / `[D] `), no
   `output_dtype`. A model with Cohere's vocabulary (`search_query` / `search_document`) cannot be
   told the kind; none was measured. pplx v2's `input_type` reaches it through the setting; its
   prefixes do not. Both Gemini models were measured as the product sends every request — with
   `input_type` and `dimensions`, no `task_type` — and with the vectors as the endpoint returned
   them: `gemini-embedding-001`'s card says to normalise them by hand at any width but 3072; the
   product normalises nothing, and its index ranks by cosine.
3. **A model's own query instruction is the product's only for the `qwen3-embedding` family**;
   `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` is one string for every other model, set by hand.

A per-model recipe the configuration lacks is a finding of this page, not a change.

## 6. The public sets — BEIR, recipe `v1`: one run, 2026-12-06, 08:06–09:27 UTC, and the width's arms from 19:41

SciFact and NFCorpus as [public_benchmark.md](public_benchmark.md) runs them — the set's documents
as a bundle, its test questions, one `memory_search` a question, `limit: 50`, no reranker — for the
default of that day and `bge-m3`, and — the last two rows, from the arms of section 7 — for the
default since 2026-12-06. **The recipe here is `v1`**, the public benchmark's own, so the vectors of
this table are not those of section 2 (`v2`), and **a row here stands beside a published number of
the same set and beside no row of sections 2 and 3**. nDCG@10 is `public_benchmark.py score`'s: a
path's first hit keeps its order, discounted by the test split's own grades. The BM25 is the BEIR
paper's ([Table 2](https://arxiv.org/pdf/2104.08663#page=7): 0.325 on NFCorpus, 0.665 on SciFact —
documents, not chunks); "the board" is the MTEB leaderboard's own nDCG@10 for the model on that set
(read 2026-12-05).

| set — questions, documents, chunks | model | nDCG@10 | R@5 | R@10 | MRR@10 | BM25, published | the board's own | a search, p50 / p95 | the import, s | tokens, the pass / the queries | USD, the pass / the queries |
|---|---|---|---|---|---|---|---|---|---|---|---|
| NFCorpus — 323, 3 633, 5 897 | `qwen/qwen3-embedding-8b` — `D`, the default until 2026-12-06 | **0.411** | **71.8** | **77.4** | **0.621** | 0.325 | 0.4145 (Qwen3-Embedding-8B) | 1 043 ms / 4 299 ms | 681 | 1.344M / 8 065 | 0.0143 / 0.00008 |
| NFCorpus | `baai/bge-m3` | 0.333 | 65.0 | 70.9 | 0.544 | 0.325 | 0.3141 (bge-m3) | 949 ms / 1 229 ms | 559 | 1.478M / 2 585 | 0.0148 / 0.00003 |
| NFCorpus | `perplexity/pplx-embed-v2-context-0.6b` — the default since 2026-12-06 | 0.379 | 70.3 | 75.2 | 0.595 | 0.325 | absent from the board (section 4) | 656 ms / 793 ms | — | 1.350M, the arm | 0.0270, the arm |
| SciFact — 300, 5 183, 7 608 | `qwen/qwen3-embedding-8b` — `D`, the default until 2026-12-06 | **0.767** | **85.0** | **90.0** | **0.736** | 0.665 | 0.7846 (Qwen3-Embedding-8B) | 1 089 ms / 2 967 ms | 1 126 | 1.769M / 11 909 | 0.0190 / 0.00013 |
| SciFact | `baai/bge-m3` | 0.607 | 68.7 | 74.3 | 0.579 | 0.665 | 0.6437 (bge-m3) | 1 120 ms / 2 226 ms | 775 | 2.014M / 7 602 | 0.0201 / 0.00008 |
| SciFact | `perplexity/pplx-embed-v2-context-0.6b` — the default since 2026-12-06 | 0.755 | 82.7 | 87.3 | 0.726 | 0.665 | absent from the board (section 4) | 894 ms / 1 138 ms | — | 1.779M, the arm | 0.0356, the arm |

**Beside BM25.** The former default is over the published baseline on both sets: 8.6 points of
nDCG@10 on NFCorpus (0.411 against 0.325 — a quarter over) and 10.2 on SciFact (0.767 against
0.665); so is the default since 2026-12-06 — 5.4 and 9.0 points (0.379 and 0.755). `bge-m3`
is 0.8 over it on NFCorpus and 5.8 under on SciFact (0.607): the open reference does not clear BM25
there. **Beside the board.** The former default is where its own number is on NFCorpus (0.3 under, 0.411
against 0.4145) and 1.8 under on SciFact (0.767 against 0.785); `bge-m3` is 1.9 over its own on
NFCorpus (0.333 against 0.314) and 3.6 under on SciFact (0.607 against 0.644). The board's is the
model on its task; ours is the model through the product at 1024 wide (the default cut from 4096),
over chunks whose hits collapse to a document. **The two sets rank the two models as the private
corpus does:** the former default over `bge-m3` by 7.9 and 16.0 points of nDCG@10, by 6.8 and 16.3 of R@5.

**Beside the benchmark page's rows** ([public_benchmark.md](public_benchmark.md), 2026-12-05,
another run — set beside these, not paired): the word search's 0.297 and 0.642, and
`all-minilm:22m` 384 wide at 0.325 and 0.671. The former default is 8.7 and 9.6 points of nDCG@10 over the
small local model; `bge-m3` is 0.8 over it on NFCorpus and 6.4 under on SciFact.

**What the four arms cost.** 0.068 USD at the key's balance (0.0143 + 0.0191 + 0.0148 + 0.0202) —
the step's 1.12 USD of its 3. The import's seconds say nothing of a model here: the host was
shared with four other workers, and a batch of 64 took 6.0 to 9.5 s on mean against 2.8 to 3.9 the
night before for the same two models on larger chunks. A search's latency is the hosted endpoint's
and the host's, as in section 3. The four imports stored every file, and no chunk was left failed
or pending.

**The default model's two rows** are the arms of 1024 in section 7's public table (2026-12-06, from
19:41 UTC; the shipped binary 0.2.0, this section's method, a counting proxy, `CAPSA_FTS_NORM=0`;
paired against 512 there). The default model reaches nDCG@10 0.379 on NFCorpus and 0.755 on SciFact:
under the former default by 3.2 and 1.2 points, over the published BM25 on both and over `bge-m3` on
both. Two cells say «the arm»: the tokens and the USD are the whole arm's, the pass and its questions
together as the proxy counted them — the import's seconds and the questions' own share were not
kept. The board has no row for the model on either set (section 4).

**Left out, and named.** `google/gemini-embedding-2` — the best of the others on the private corpus
(85.7 % at R@5) — is not on a public set: its two are about 0.6 USD (3.1M tokens at 0.20 by the
default's token count), more than the key had left of its day with every other step on it. It is a
launch of its own, or left out by a ruling. No other model was run on a public set, and none under
recipe `v2`.

## 7. The width of the default model: 512 against 1024

The owner asked on 2026-12-06 whether `pplx-embed-v2` should run narrower. The API answers
`dimensions` 512 or 1024 only — 768, 384, 256 and 128 → HTTP 400, «Output dimensions must be one of
[512, 1024]» (read on 2026-12-06) — and the card gives the model 1024 wide. The method is section
2's: the shipped binary 0.2.0, recipe `v2` (the default), no reranker, `limit: 50`, a server of
its own a width (`ghcr.io/helixdb/helixdb:v0.0.21`), the same 75 questions over the same bundle.
The arm of 1024 reproduces section 2's row to the digit (58.6 / 78.6 / 84.3 / 92.9 / 0.701), so
the two arms stand beside that table. One run, 2026-12-06, 19:30–19:37 UTC; the figures are
fractions of the 70 answerable questions and, in parentheses, their count; paired by question at
each cut against 1024 (W: 512 alone finds it, T: both, L: 1024 alone); p is the two-sided exact
binomial on the discordant pairs.

| width | R@1 | R@3 | R@5 | R@10 | MRR@10 | W / T / L of 70, against 1024, at each cut | p, two-sided | a search, p50 / p95 |
|---|---|---|---|---|---|---|---|---|
| 1024 | **58.6** (41) | **78.6** (55) | **84.3** (59) | **92.9** (65) | **0.701** | — | — | 587 / 764 ms |
| 512 | 48.6 (34) | 74.3 (52) | 81.4 (57) | 88.6 (62) | 0.633 | 0 / 34 / 7 at R@1; 1 / 51 / 4 at R@3; 1 / 56 / 3 at R@5; 0 / 62 / 3 at R@10 | 0.016; 0.375; 0.625; 0.250 | 474 / 615 ms |

MRR@10 is 0.065 lower at 512; a bootstrap over the questions (20,000 resamples, the seed
20261206) gives a 95 % interval of [−0.110, −0.027]. R@5 is 2.9 points lower at 512, its
interval [−8.6, +2.9]: **seventy questions cannot tell two points of R@5 apart.** Of the questions both
find, the gold sits higher under 512 in 4, lower in 15, at the same rank in 47. The five
unanswerable questions returned a result on both arms (5 of 5). Every question was answered in
vector mode (75, no fallback); 0 chunks failed, 0 are pending. Both arms embedded the same 5,833
vectors and 1,742,892 prompt tokens — 0.0349 USD each at 0.02 a 1M: the price is the same a token.
A search is about a fifth faster at 512, 587 against 474 ms at p50 — the hosted endpoint's time,
mostly.

**The public arms — NFCorpus (323 questions, 3,633 documents, 5,897 chunks) and SciFact (300, 5,183,
7,608).** Recipe `v1`, as [public_benchmark.md](public_benchmark.md) runs them
(`CAPSA_FTS_NORM=0`) — the public benchmark's own recipe, so these rows stand beside section 6's
and beside no row above. The same binary and proxy, a server of its own an arm, run from 19:41 UTC
on 2026-12-06 and ended at 21:02 UTC. The arm of SciFact at 512 ran again: its first pass was cut
after the three others had ended.

| set | width | R@1 | R@3 | R@5 | R@10 | MRR@10 | nDCG@10 | a search, p50 / p95 | tokens, the arm | USD, the arm |
|---|---|---|---|---|---|---|---|---|---|---|
| NFCorpus | 1024 | **50.8** | **66.6** | **70.3** | **75.2** | **0.595** | **0.379** | 656 / 793 ms | 1,349,726 | 0.0270 |
| NFCorpus | 512 | 48.9 | 63.8 | 68.4 | 73.7 | 0.574 | 0.369 | 599 / 849 ms | 1,349,726 | 0.0270 |
| SciFact | 1024 | **65.0** | 78.0 | **82.7** | 87.3 | **0.726** | 0.755 | 894 / 1 138 ms | 1,778,569 | 0.0356 |
| SciFact | 512 | 63.7 | **78.7** | 82.0 | **89.0** | 0.723 | **0.756** | 693 / 918 ms | 1,776,869 | 0.0355 |

Paired by question — 1024 alone finds it / both / 512 alone finds it, the reverse of the order of
the table above; p is the same test, where the run computed it. On NFCorpus: R@1 14 / 150 / 8
(p = 0.29), R@3 16 / 199 / 7 (p = 0.093), R@5 10 / 217 / 4 (p = 0.18), R@10 9 / 234 / 4 (p = 0.27);
MRR@10 is 0.021 lower at 512, a 95 % bootstrap interval of [−0.041, −0.002]. On SciFact: R@1
14 / 181 / 10 (p = 0.54), R@3 7 / 227 / 9, R@5 9 / 239 / 7 (p = 0.80), R@10 3 / 259 / 8; MRR@10
−0.004, an interval of [−0.026, +0.019]; nDCG@10 0.7546 against 0.7557 — the table's 0.755 and
0.756 is that difference rounded.

**Read so — the benchmark corpus.** 512 is not better on any cut and is worse where an agent reads
first — the first place (10 points, seven questions, none won back) and MRR. At R@5 the loss, two
questions net, is inside the noise of 70 questions; the direction is the same on every cut.

**Read so — three corpora.** 512 is never better than 1024. Where the two differ, 512 is the lower:
clearly on the benchmark corpus (the first place by 10 points, MRR by 0.065), a little on NFCorpus
(one to three points at every cut, MRR lower beyond the interval; nDCG@10 0.379 against 0.369), and
not at all on SciFact (nDCG@10 0.755 against 0.756 — a thousandth, the other way; R@5 82.7 against
82.0). **1024 is the recommended width — the shipped default**, by the owner's word of 2026-12-06; it
is the model's own width on its card. What 512 gives: a search a fifth faster at the median on every
set (587 → 474, 656 → 599, 894 → 693 ms), a vector half as wide, the same price a token.

**Not measured here.** A reranker over either width; another recipe (the benchmark's arm is `v2`'s,
the public arms `v1`'s); the local weights; a second import (the noise of a re-run is one question
at a cut, as section 2 says of the default); any model but the default at 512.

## 8. The rule, applied

The default moves only for a model that gains three questions at R@5 or 0.03 of MRR over the
default on the same questions, at a price not above twice `qwen3-embedding-8b`'s. **No model gains one
question.** The largest gain of the day is `gemini-embedding-2`'s three found and five lost — a
net loss of two at R@5 and 0.032 of MRR — at twenty times the price. The nearest within the
price rule, `pplx-embed-v2-context-0.6b` at twice the price, loses four at R@5 and 0.038 of MRR.
`gemini-embedding-001`, measured the night after, gains none either: two found and four lost,
0.070 of MRR under — at fifteen times the price, outside the price rule besides.
So by the rule the default stayed — for a few hours. **The owner's word of
2026-12-06 made `pplx-embed-v2` the default against this rule** ([journal
040](../journal/040-2026-12-06-the-default-model-is-pplx-embed-v2.md)): four
lost of 70 at R@5, 0.038 of MRR, for open weights under MIT (the same model on
a host of one's own), the fastest arm of the line-up and about 0.02 USD a
million tokens. `config.go`, `.env.example`, the README
and the skill say so since, at the model's own width, 1024. A stored
installation keeps its graph — under the two variables, or on a fresh graph
and an import — and the former default's vectors are another identity's under
the new one: `capsa index`, or `CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b`.

## 9. What is still not measured

- `gemini-embedding-2` on the public sets (section 6) and `text-embedding-3-large`'s questions;
  any public set under recipe `v2`.
- Any model at its native width (`qwen3-embedding-8b` at 4096, `qwen3-embedding-4b` at 2560), and at
  512 any model but the default: its two widths are
  [section 7](#7-the-width-of-the-default-model-512-against-1024) — the benchmark corpus under `v2`,
  the two public sets under `v1`; the former default's 512 under `v1` is [presets.md](presets.md) §2.
- `pplx-embed-v1-0.6b` (0.004 a 1M): served, cheap, on the board at 245 of 511 — not measured.
- A second day of the same arms: every paired count here is one import against one import.

## Reproducing

An arm: an in-memory HelixDB of its own; `CAPSA_EMBEDDINGS_MODEL`, `CAPSA_EMBEDDINGS_DIM=1024`,
`CAPSA_EMBEDDINGS_INPUT_TYPE=true`, `CAPSA_EMBEDDINGS_RECIPE=v2`, no reranker; `capsa eval run
--corpus <the bundle's own directory> --questions <the set> --slug agentops-okf --mode vector
--out <a directory>`. The scan root is the bundle's own directory — the gold carries the bundle's
prefix, and a root one level up scores 0.0. `capsa eval compare D/last.json <arm>/last.json
--json` gives the paired counts. A public arm is the same under `CAPSA_EMBEDDINGS_RECIPE=v1`, with
the set's corpus directory as `--corpus`, its test questions as `--questions`, the set's name as
`--slug` and `--raw` kept for `public_benchmark.py score`, which gives nDCG@10 — the way of
[public_benchmark.md](public_benchmark.md). The corpus and the questions are private material and
are not in the tree; the question set is described in [design.md](../design.md) §4.
