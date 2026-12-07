# 024. The reranker judges documents, not chunks (2026-12-04)

## Context

The owner's direction of 2026-12-04: the best search a knowledge base can
give, for as little as possible, with the simplest thing that works. The day's
first measurement said the product's vectors were not what the README showed:
on the product's own 5,758 chunks the default model gave 75.7 % R@5 in a
harness, where the first experiment's rows said 87 % — over its own chunks,
with its own loader. Four hosted models sat in one band, 70–77 %; four
providers of one model answered alike; 4096, 1024, 512 and 256 dimensions
alike. The model was not the lever.

What was varied on those chunks, and what it gave
([rerank.md](../eval/rerank.md)):

- **The chunk size.** 350/700, 1/600 and every section apart: no gain.
  1400/2800: 81 % on the default model — and no gain on `bge-m3`,
  `pplx-embed-v2` or `voyage-4-lite`; 2800/5600 and 5600/11200: no more than
  1400/2800, at a longer reranker bill.
- **The embedding input.** Without the breadcrumb: nothing to keep. The
  concept's title instead of it: 83 % on the default model, and 3 to 9 points
  on three other models — the one lever that is real on every model, and it
  needs every stored chunk embedded again.
- **A hybrid** of the vectors and the word search, fused by reciprocal rank
  over chunks, with the product's own BM25 over a copy of its index: the third
  and the tenth places gain, the first loses, on four models; MRR stays.

None of it was a change the stored data did not have to make. Then the
reranker's candidates were looked at. `CAPSA_RERANK_CANDIDATES` (20) sent the
cross-encoder the first twenty *chunks* of the vector order; on this corpus
those are some thirteen concepts. The reranker judged thirteen documents, its
answer held thirteen files — two, at the fewest — and a file outside the first
twenty chunks could not be judged at all. The answer is of files.

## Decision

**The reranker is given the best chunk of each of the first
`RerankCandidates` concepts**, in the search's order (`service.onePerConcept`),
and a search fetches a pool five candidates wide when a reranker is on
(`limit × 4`, at least 100 chunks): the first twenty concepts of this corpus's
vector orders sit within its first hundred chunks, in 70 of 70 questions. The
setting's meaning changes from chunks to concepts; its default stays 20.

- **Why not a wider pool alone:** thirty and forty concepts answered the same
  questions as twenty on the default model — more only costs more.
- **Why not the chunk size:** the gain was one model's, it costs a longer
  reranker bill, and every stored bundle would be re-cut and re-embedded.
- **Why not the title:** real, on every model — and it re-embeds every stored
  chunk. It is the embedding recipe v2 of the roadmap, for 0.3, with an
  identity of the recipe beside the model's.
- **Why not the hybrid:** not better, only different. The word search stays
  the fallback (rule 7).
- **Why the reranker stays opt-in:** it is still a second provider that sees
  the query and the candidate texts, and a network call on every query.

## Consequence

Measured through the product on the benchmark corpus
([rerank.md](../eval/rerank.md)): with `rerank-3-lite` the vector order goes
from 80 % R@5 with no reranker to 89 % (MRR 0.634 → 0.746) — 84 % under the
old rule; with Cohere `rerank-5-fast` 87 % against 83 %; an installation with
no embeddings endpoint goes from the word search's 56 % to 69 % with the same
reranker over its candidates. Paired question by question nothing is lost at
R@5 under either reranker, and three questions are gained. The reranker still
receives twenty texts, so the bill does not change (about $0.00014 a query
with `rerank-3-lite`); an answer that held thirteen files at the most and two
at the fewest now holds twenty, always.

What it makes harder: with a reranker on, the candidate pool is five times
wider — a hundred rows read instead of twenty to eighty — which the two
searches take without a measurable cost at this corpus's size, and what was
not measured above it. And `CAPSA_RERANK_CANDIDATES` means something else
than it did: an installation that tuned it for chunks now tunes it for
concepts.

## Evidence

[rerank.md](../eval/rerank.md) — the product's runs, the same rule on other
vectors and rerankers, and every arm measured on these chunks and not taken;
[agentops_okf.md](../eval/agentops_okf.md) — the product's rows on the one
corpus, and the correction of the vector rows; README, "Retrieval quality" and
"Reranking". The tests: `TestOnePerConcept`, and
`TestSearchRerankerSeesOneChunkPerConcept` in `internal/service/search_test.go`,
which fails on the first-twenty-chunks rule — one long concept sends it
twenty chunks. The product's runs: a scratch database on the ParadeDB image,
the corpus imported with the default embeddings through OpenRouter (the vectors
the product made), `memory_search` with `limit: 50` for each of the 75
questions, scored by [recompute_agentops.py](../../scripts/recompute_agentops.py).
