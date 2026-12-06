# Personalized PageRank seeded by capsa's own search, on a term–chunk graph

Written 2026-12-06, before the first run: the gate and the recipe. The arms are in
`capsa eval run --arm` ([`internal/eval/arms_ppr.go`](../../internal/eval/arms_ppr.go)); **nothing in the
search changes** — a new default is the owner's word alone. The figures and the verdict go under «Results»
when the chain has run.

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
model `all-minilm:22m` on a local Ollama, the published table's, the reranker off; the three arms as one list
in one process, `--split` for the columns, `--raw` for the graded nDCG@10. SciFact and NFCorpus `test`, LoCoMo
pooled and each of its ten conversations. A time a query is the CPU of the graph and the rank over the leg's
answer — measured here, never quoted.

```bash
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector --rerank none --split docs/eval/splits/SET.json -o out/vector --raw out/vector.json
capsa eval run --slug NAME --no-import --questions SET.json --mode fts --split docs/eval/splits/SET.json -o out/fts --raw out/fts.json
capsa eval run --slug NAME --no-import --questions SET.json --arm ppr-passage,ppr-passage-fts,ppr-term --split docs/eval/splits/SET.json -o out/ppr --raw out/ppr
```

## Results

Not yet measured: the chain runs after the gate files are committed.

## What the arms need

- **A wider listing from the store** for a graph of 100 or 1 000 candidates: `internal/store` alone speaks to
  the graph and `SearchVector` / `SearchFTS` answer at most 50. Not written by this step.
- **The index's own count of a term** — how many chunks of the bundle carry it — would make `ppr-term`'s
  weight the index's instead of the candidates'; it is not exported either, and the arm counts among the
  candidates.
- **The category in a gate file**: `by_category` is a run's figure and no gate file's; the multi-hop half of
  the gate is read by hand from the documents.
