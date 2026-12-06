# Personalized PageRank seeded by capsa's own search, on a term–chunk graph

Written 2026-12-06: the gate and the recipe before the first run, the figures and the verdict after it —
**no arm wins the gate** ([Results](#results)). The arms are in `capsa eval run --arm`
([`internal/eval/arms_ppr.go`](../../internal/eval/arms_ppr.go)); **nothing in the search changes** — a new
default is the owner's word alone.

## The question

Nobody has shown that Personalized PageRank pays on a graph built without a model. capsa can build one from
what it already has — chunks and the BM25 vocabulary — and seed it with its own vector arm. Does the second
step (term → chunk → a shared term → chunk) buy multi-hop recall on capsa's chunks, or does it reproduce what
the dense arm already finds? capsa refused expansion over link edges for ranking (MRR 0,61 against 0,68,
[design.md §7](../design.md)) — an edge walk, not PPR seeded by its own dense search. On pooled LoCoMo the word
leg finds 70,9 % R@5 on multi-hop against 82,3 % for the reranked vectors ([locomo.md](locomo.md)); the fusion
arms took it to 85,1 % ([arms_fusion.md](arms_fusion.md)).

## The graph

- Built by the runner's code above the product's search, never in the store: **nodes are the top chunks of one
  leg's answer — the vector leg for `ppr-passage`, the word leg for the other two — and their terms; an edge
  is «a chunk carries a term».** The terms are cut from a chunk's text as the engine's tokeniser cuts it
  ([design.md §3](../design.md)): lowercased runs of Unicode letters and digits, everything else separating
  terms — `_`, `-` and an apostrophe split an identifier, camelCase is not split, a run of Han or kana is one
  term. `TestPPRTheRuleAgainstTheEngineOnTenChunks` holds the rule against the engine's own index: for every
  term of ten made-up chunks the word search's answer is exactly the set the rule predicts, both ways.
- **How wide.** The product answers at most 50 hits a call, so inside the product the graph is the top 50 of a
  leg and their terms. A chunk outside them is in no graph: **the second step re-ranks the leg's candidates**,
  and R@10 of a PPR arm cannot pass R@50 of its leg. A wider graph (100, 1 000) needs a listing the store does
  not export ([below](#what-the-arms-need)).
- A transition is a neighbour's even share; a node with no neighbour keeps none. Damping 0,5 for both arms.

## The arms

| arm | the leg | the seeds | a chunk's score | where it comes from |
|---|---|---|---|---|
| `ppr-passage` | the vectors | every chunk node: its own score, min–max inside the candidates, × 0,05; the terms only receive | its PPR | HippoRAG 2 ([arXiv 2502.14802](https://arxiv.org/abs/2502.14802)), Tables 4–5: without passage nodes −6,1 recall@5, 0,05 the best of five |
| `ppr-passage-fts` | the words | the same, over the word leg's candidates | its PPR | the same graph over the other leg |
| `ppr-term` | the words | the terms the query carries, by exact match; 1 each | Σ over its terms of PPR × 1 ÷ the candidates carrying the term | HippoRAG v1 ([arXiv 2405.14831](https://arxiv.org/abs/2405.14831)), Table 5: PPR against the query's nodes only +16,7 recall@5, node specificity +2,0 — on a graph of entities an LLM extracted |

The ideas, never a line. No LLM filter in any arm (it is worth 0,7 in their own ablation). A leg of one score
seeds every chunk as its best; a query whose terms no candidate carries leaves the leg's order; a tie keeps it.
The legs are asked by name with `SkipRerank`, as the fusion arms' are, so a leg is the `--mode vector --rerank
none` run's or the `--mode fts` run's. A run records `arm.fusion` (`ppr-term`), the mode (`vector+ppr`,
`fts+ppr`) and `answer`. The two arms over the words alone go with `--mode fts` too: they need no embeddings
endpoint.

**`ppr-passage`'s seed is one leg's scores alone**, so its × 0,05 is a constant of the seed vector and the
ranks are the graph's: in HippoRAG 2 the query's nodes are seeded at 1 beside it, and the weight is what
keeps the passages under them. Here nothing else is seeded — the step's question is what capsa's own search
seeds, not the query's terms.

## The gate, written before the run

1. **An arm wins** when it is **≥ +2 points R@5 above the best arm on multi-hop in both LoCoMo pools** —
   pooled and per conversation — where the best arm is the highest R@5 on the multi-hop category among the
   arms measured beside it on that pool: the two legs and the three fusions of
   [arms_fusion.md](arms_fusion.md) on pooled LoCoMo, the same on each conversation.
2. **And loses nothing on BEIR beyond one question**: R@5 on the holdout at most one question under the best
   measured arm's — `w-06` on SciFact, `rrf-60` on NFCorpus — as [the split](capsa-eval.md#the-split--dev-and-holdout-written-2026-12-05)
   counts it.
3. **The verdict:** a win is a step of its own and the owner's word — nothing in the search changes here. No
   win: the arm stays in the runner and this page says what was measured.

The BEIR half is a [gate file](capsa-eval.md#the-gate-is-written-before-the-run) per arm and set, committed
before any run; `capsa eval compare <the best arm> <the PPR arm> --split … --gate …` is its verdict. The
multi-hop half is read from the documents' `by_category` — a gate file judges a metric over the holdout and
carries no category.

`[ppr-passage · scifact](gates/cx3-ppr-passage-scifact.json)` · `[nfcorpus](gates/cx3-ppr-passage-nfcorpus.json)` ·
`[ppr-passage-fts · scifact](gates/cx3-ppr-passage-fts-scifact.json)` · `[nfcorpus](gates/cx3-ppr-passage-fts-nfcorpus.json)` ·
`[ppr-term · scifact](gates/cx3-ppr-term-scifact.json)` · `[nfcorpus](gates/cx3-ppr-term-nfcorpus.json)`

A gate is never edited after its run: another threshold is another gate, under its own name.

## The recipe

As the fusion arms' ([arms_fusion.md](arms_fusion.md)): per set, one in-memory HelixDB and one import; the
reranker off; the arms as one list in one process, the two legs beside them, `--split` for the columns, `--raw`
for the graded nDCG@10. SciFact and NFCorpus `test`, LoCoMo pooled and each of its ten conversations. A time a
query is the CPU of the graph and the rank over the leg's answer — measured here, never quoted.

**The model of the first run** (2026-12-06): `sentence-transformers/all-MiniLM-L6-v2` — the model of Ollama's
`all-minilm:22m`, the published table's — served by text-embeddings-inference on this host's CPU, OpenAI-compatible
at `/v1/embeddings`, 384 wide, at 0 USD; Ollama's image no longer fit the disk. Its tokenizer truncates a text
at 256 tokens, so **a leg of this run is the reference on every pool, not the published figures'** — the same
list carries `rrf-60` and `w-06` for that reason.

```bash
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector --rerank none --split docs/eval/splits/SET.json -o out/vector --raw out/vector.json
capsa eval run --slug NAME --no-import --questions SET.json --mode fts --split docs/eval/splits/SET.json -o out/fts --raw out/fts.json
capsa eval run --slug NAME --no-import --questions SET.json --arm ppr-passage,ppr-passage-fts,ppr-term,rrf-60,w-06 --split docs/eval/splits/SET.json -o out/ppr --raw out/ppr
```

## Results

**Measured 2026-12-06** through the product (`capsa eval run`) on commit `5eebea7`: one in-memory HelixDB and one
import a set, `limit` 50, the three PPR arms in one list with `rrf-60` and `w-06`, the two legs beside them, the
reranker off, MiniLM by [the recipe](#the-recipe). Percentages over a set's answerable questions; a column
named holdout or dev is over that half of [the split](capsa-eval.md#the-split--dev-and-holdout-written-2026-12-05).

### The gate's verdict: no arm wins

Both halves refuse the three arms.

**The multi-hop half.** On pooled LoCoMo the best arm on the category is `rrf-60` and `w-06`, 85.1 % — 240
of 282 questions:

| arm | R@5 on multi-hop | questions | against the best arm |
|---|---|---|---|
| `ppr-passage` | 75.5 | 213 of 282 | −9,6 points, 27 questions under |
| `ppr-passage-fts` | 71.6 | 202 of 282 | −13,5 points, 38 questions under |
| `ppr-term` | 58.2 | 164 of 282 | −26,9 points, 76 questions under |

Per conversation ([the table below](#multi-hop-r5-by-conversation)) no arm is +2 points above the best arm on
any pool. The most one does is tie it — each of the three ties the best arm on two conversations — and on the
other seven every arm is 1 to 7 questions under it.

**The BEIR half.** `capsa eval compare <the best arm's document> <the arm's> --split … --gate …`, once per
[gate file](#the-gate-written-before-the-run): six times exit 1, REGRESSION — R@5 on the holdout under the best
measured arm's by

| arm | SciFact, holdout of 240 — `w-06` | NFCorpus, holdout of 258 — `rrf-60` |
|---|---|---|
| `ppr-passage` | 6 questions (at most 1 allowed) | 8 questions |
| `ppr-passage-fts` | 8 questions | 13 questions |
| `ppr-term` | 38 questions | 35 questions |

On BEIR the fifty hold less of the answers than on LoCoMo, read from `rank`: R@50 of the vectors is 90,7 % on
SciFact and 80,5 % on NFCorpus, of the words 86,7 % and 74,9 % (`rrf-60`: 95,0 % and 83,0 %). There a wider
graph has room to find what the fifty lack; on LoCoMo, [below](#what-the-second-step-did-it-reproduced-what-its-leg-had-found),
the room is the rank's.

### What the second step did: it reproduced what its leg had found

Against its own leg, in R@5 over all the questions of a set:

| set | n | `ppr-passage` against the vectors | `ppr-passage-fts` against the words | `ppr-term` against the words |
|---|---|---|---|---|
| SciFact | 300 | +0,0 points, 0 questions | +0,3, +1 | −13,4, −40 |
| NFCorpus | 323 | +0,6, +2 | +0,6, +2 | −8,3, −27 |
| LoCoMo pooled | 1,535 | +1,6, +24 | +0,4, +6 | −10,7, −164 |
| LoCoMo, multi-hop | 282 | +0,7, +2 | +0,7, +2 | −12,7, −36 |

**The candidates were not what the multi-hop questions lacked.** Read from the documents' `rank` on pooled
LoCoMo, the vector leg's fifty hold the first relevant session of **99,3 % of the multi-hop questions** (280 of
282) and the word leg's fifty 98,6 % (278); the two together hold all 282. Between the vector leg's R@5 (74,8 %)
and its R@50 lay 24,5 points of room, and the graph of the terms the fifty share spent 0,7 of them. What ranks
those fifty better is the other leg's score: `rrf-60` and `w-06`, on the union of the two legs' candidates
(R@50 99,6 % and 99,3 % on the category), stand at 85,1 % ([arms_fusion.md](arms_fusion.md)).

`ppr-term` — the question's terms as the seeds, a term weighted by 1 ÷ the candidates carrying it — is under
the word search it re-ranks on every set but one conversation (41: +2,6 points), and on every category of pooled
LoCoMo. **Why the second step buys nothing here was not measured.** What the arms' definitions say: a term's
node is shared by every chunk that carries the word, an edge has no weight, and so the commonest words are
shared most — HippoRAG's graph is of entities a model extracted from short passages, this one of every term of a
chunk's text. A graph of the rarer terms alone is [a next arm](#what-the-arms-need), not a finding.

### The figures

SciFact and NFCorpus `test` (300 and 323 answerable; the graded nDCG@10 over the `--raw` answers):

| set | arm | nDCG@10 | R@5 | R@10 | MRR@10 | R@5 holdout | R@5 dev |
|---|---|---|---|---|---|---|---|
| SciFact | vectors | 0.673 | 74.7 | 81.3 | 0.637 | 73.3 | 80.0 |
| | words | 0.642 | 72.7 | 79.0 | 0.605 | 72.5 | 73.3 |
| | `ppr-passage` | 0.674 | 74.7 | 81.7 | 0.635 | 73.8 | 78.3 |
| | `ppr-passage-fts` | 0.645 | 73.0 | 79.0 | 0.609 | 72.9 | 73.3 |
| | `ppr-term` | 0.538 | 59.3 | 67.7 | 0.506 | 60.4 | 55.0 |
| | `rrf-60` | 0.681 | 76.0 | 81.7 | 0.647 | 74.6 | 81.7 |
| | `w-06` | 0.699 | 77.3 | 82.7 | 0.666 | 76.2 | 81.7 |
| NFCorpus | vectors | 0.323 | 63.5 | 70.0 | 0.513 | 64.0 | 61.5 |
| | words | 0.297 | 61.6 | 68.1 | 0.497 | 62.0 | 60.0 |
| | `ppr-passage` | 0.322 | 64.1 | 69.0 | 0.515 | 64.3 | 63.1 |
| | `ppr-passage-fts` | 0.298 | 62.2 | 67.5 | 0.493 | 62.4 | 61.5 |
| | `ppr-term` | 0.245 | 53.3 | 60.4 | 0.408 | 53.9 | 50.8 |
| | `rrf-60` | 0.340 | 65.9 | 72.4 | 0.535 | 67.4 | 60.0 |
| | `w-06` | 0.337 | 65.3 | 70.9 | 0.528 | 66.7 | 60.0 |

LoCoMo pooled (1,535 answerable: 304 dev, 1,231 holdout) — the figures over all the questions and R@5 by
category; R@50, read from `rank`, follows:

| arm | R@5 | R@10 | MRR@10 | R@5 holdout | R@5 dev | 1 · multi-hop (282) | 2 · temporal (320) | 3 · open-domain (92) | 4 · single-hop (841) |
|---|---|---|---|---|---|---|---|---|---|
| vectors | 71.5 | 84.6 | 0.539 | 71.4 | 72.0 | 74.8 | 67.5 | 59.8 | 73.2 |
| words | 84.9 | 92.6 | 0.724 | 85.5 | 82.2 | 70.9 | 81.9 | 62.0 | 93.2 |
| `ppr-passage` | 73.1 | 85.2 | 0.546 | 72.6 | 75.0 | 75.5 | 70.6 | 60.9 | 74.6 |
| `ppr-passage-fts` | 85.3 | 92.7 | 0.723 | 85.8 | 83.2 | 71.6 | 82.5 | 65.2 | 93.1 |
| `ppr-term` | 74.2 | 84.0 | 0.581 | 75.1 | 70.7 | 58.2 | 72.2 | 47.8 | 83.2 |
| `rrf-60` | 84.6 | 92.7 | 0.659 | 84.4 | 85.2 | 85.1 | 81.6 | 70.7 | 87.0 |
| `w-06` | 86.4 | 92.0 | 0.720 | 86.4 | 86.2 | 85.1 | 85.0 | 66.3 | 89.5 |

The same documents' `rank` — where the first relevant session stands at most — as R@50, the ceiling of every
arm that re-ranks a leg's fifty; a PPR arm's is its leg's, question for question:

| arm | all | 1 · multi-hop | 2 · temporal | 3 · open-domain | 4 · single-hop |
|---|---|---|---|---|---|
| vectors · `ppr-passage` | 98.1 | 99.3 | 98.4 | 94.6 | 98.0 |
| words · `ppr-passage-fts` · `ppr-term` | 99.0 | 98.6 | 98.8 | 95.7 | 99.5 |
| `rrf-60` | 99.7 | 99.6 | 100.0 | 97.8 | 99.8 |
| `w-06` | 99.5 | 99.3 | 100.0 | 96.7 | 99.6 |

#### Multi-hop R@5 by conversation

R@5 on the multi-hop category, every pool's arms beside one another; **bold** is the pool's best arm.

| pool | multi-hop questions | vectors | words | `ppr-passage` | `ppr-passage-fts` | `ppr-term` | `rrf-60` | `w-06` |
|---|---|---|---|---|---|---|---|---|
| pooled | 282 | 74.8 | 70.9 | 75.5 | 71.6 | 58.2 | **85.1** | **85.1** |
| conv-26 | 32 | 81.2 | 78.1 | 81.2 | 81.2 | 78.1 | 81.2 | **90.6** |
| conv-30 | 11 | 63.6 | **90.9** | 72.7 | **90.9** | **90.9** | **90.9** | **90.9** |
| conv-41 | 31 | 77.4 | 71.0 | 80.6 | 74.2 | 83.9 | 83.9 | **90.3** |
| conv-42 | 37 | 81.1 | 75.7 | 81.1 | 75.7 | 75.7 | 83.8 | **86.5** |
| conv-43 | 31 | **90.3** | 83.9 | **90.3** | 83.9 | 87.1 | 87.1 | **90.3** |
| conv-44 | 30 | **80.0** | **80.0** | **80.0** | **80.0** | **80.0** | 76.7 | 73.3 |
| conv-47 | 20 | 80.0 | 75.0 | 80.0 | 75.0 | 70.0 | **85.0** | 80.0 |
| conv-48 | 21 | 85.7 | 85.7 | 85.7 | 85.7 | 85.7 | **90.5** | **90.5** |
| conv-49 | 37 | 81.1 | 89.2 | 78.4 | 89.2 | 89.2 | 94.6 | **97.3** |
| conv-50 | 32 | 65.6 | 68.8 | 71.9 | 68.8 | 68.8 | 75.0 | **81.2** |

R@5 per conversation over all its answerable questions, the holdout's and the dev's half of the split:

| pool | n | vectors | words | `ppr-passage` | `ppr-passage-fts` | `ppr-term` | `rrf-60` | `w-06` |
|---|---|---|---|---|---|---|---|---|
| conv-26 | 150 | 78.5 · 79.3 | 89.3 · 96.6 | 83.5 · 82.8 | 90.1 · 93.1 | 87.6 · 89.7 | 88.4 · 89.7 | 90.9 · 96.6 |
| conv-30 | 81 | 76.9 · 68.8 | 89.2 · 81.2 | 81.5 · 68.8 | 87.7 · 75.0 | 84.6 · 81.2 | 84.6 · 81.2 | 92.3 · 81.2 |
| conv-41 | 152 | 74.6 · 70.0 | 83.6 · 86.7 | 78.7 · 70.0 | 84.4 · 90.0 | 86.1 · 90.0 | 86.9 · 83.3 | 89.3 · 80.0 |
| conv-42 | 199 | 68.8 · 79.5 | 85.6 · 82.1 | 70.6 · 82.1 | 86.2 · 82.1 | 85.0 · 79.5 | 81.9 · 82.1 | 84.4 · 82.1 |
| conv-43 | 178 | 86.0 · 77.1 | 91.6 · 85.7 | 85.3 · 80.0 | 91.6 · 85.7 | 92.3 · 82.9 | 89.5 · 88.6 | 90.2 · 94.3 |
| conv-44 | 123 | 73.7 · 70.8 | 85.9 · 87.5 | 72.7 · 79.2 | 86.9 · 87.5 | 84.8 · 83.3 | 76.8 · 83.3 | 82.8 · 79.2 |
| conv-47 | 149 | 82.2 · 74.2 | 90.7 · 80.6 | 83.1 · 77.4 | 90.7 · 80.6 | 86.4 · 83.9 | 94.1 · 83.9 | 94.9 · 87.1 |
| conv-48 | 191 | 70.6 · 71.1 | 91.5 · 94.7 | 72.5 · 76.3 | 91.5 · 94.7 | 90.2 · 89.5 | 83.0 · 97.4 | 92.2 · 97.4 |
| conv-49 | 156 | 65.3 · 78.1 | 86.3 · 81.2 | 64.5 · 75.0 | 86.3 · 81.2 | 81.5 · 71.9 | 83.1 · 75.0 | 87.9 · 87.5 |
| conv-50 | 156 | 69.0 · 70.0 | 86.5 · 73.3 | 70.6 · 70.0 | 85.7 · 73.3 | 82.5 · 70.0 | 81.0 · 76.7 | 85.7 · 86.7 |

### The time a query

A search's wall through the service, by the nearest rank: the median and, in brackets, the 95th percentile, in
milliseconds — the documents' `search_p50_ms` and `search_p95_ms`. A PPR arm's wall is its leg's search and the
step together, so the step's own cost is the difference from its leg.

| set | questions | vectors | `ppr-passage` | words | `ppr-passage-fts` | `ppr-term` |
|---|---|---|---|---|---|---|
| SciFact | 300 | 473 [550] | 478 [609] | 306 [387] | 319 [392] | 310 [358] |
| NFCorpus | 323 | 325 [395] | 303 [336] | 171 [245] | 170 [212] | 170 [199] |
| LoCoMo pooled | 1,981 | 55 [86] | 90 [136] | 47 [64] | 67 [95] | 66 [86] |
| the ten conversations | 105–260 each | 22–58 [34–96] | 27–47 [41–67] | 14–35 [21–55] | 18–32 [22–46] | 17–29 [22–45] |

The difference of two medians runs from −22 to +36 ms: other lanes were building on the host while the chain
ran, and a vector leg's wall carries an embeddings call. **An order, not a figure to quote — the step costs tens
of milliseconds a query at the most**, over 50 candidates and their terms, and on NFCorpus the two arms over the
words show none. A benchmark of the rank alone was not run.

### Cost

0 USD: the model was served on the host.

## What the arms need

- **A wider listing from the store** for a graph of 100 or 1 000 candidates: `internal/store` alone speaks to
  the graph and `SearchVector` / `SearchFTS` answer at most 50. Not written by this step. Measured: on BEIR the
  fifty leave room for it (R@50 80–91 %), on LoCoMo they leave none to speak of (98–99 %).
- **The index's own count of a term** — how many chunks of the bundle carry it — would make `ppr-term`'s
  weight the index's instead of the candidates'; it is not exported either, and the arm counts among the
  candidates. The same count would cut the graph to its rarer terms — the next arm to try after this run, under
  a gate written first; a graph over the union of the two legs' candidates and PPR seeded by both legs' scores
  are two more.
- **The category in a gate file**: `by_category` is a run's figure and no gate file's; the multi-hop half of
  the gate is read by hand from the documents.
