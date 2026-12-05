# Retrieval eval: 75 questions, 11 methods

> **Which store (2026-12-05).** Nothing in this report was measured on the graph: HelixDB was
> measured on the other corpus, `agentops-okf`, and its three arms are in
> [helixdb.md](helixdb.md). Every row below is the store's that the graph replaced.

> **Which corpus, which questions (2026-12-04).** Every row of this report is
> on the first experiment's corpus — the repository's own markdown
> (`knowledge-base/…`, `backend/…`, `infra/…`) — and on its 75 questions as
> that experiment defined them, before they were merged into the
> `agentops-okf` set. It is not the corpus of [fts_neutral.md](fts_neutral.md),
> [fts_bm25.md](fts_bm25.md) or of the vector rows of
> [agentops_okf.md](agentops_okf.md), and no row here belongs beside those in
> one table. Every arm on `agentops-okf` is in [agentops_okf.md](agentops_okf.md).

File-level recall (a hit = a gold file in the top-k). Cost = bytes an agent reads up to the first hit (files for grep/fts-file, chunks for chunked methods).

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 24% | 43% | 50% | 66% | 0.375 | 44% | 313.8 | 0 |
| fts-chunk | 40% | 64% | 77% | 89% | 0.552 | 66% | 5.5 | 0 |
| vector (local bge-m3) | 64% | 89% | 94% | 97% | 0.761 | 77% | 3.0 | 0 |
| or:pplx-0.6b | 69% | 90% | 91% | 96% | 0.798 | 79% | 2.8 | 0 |
| or:bge-m3-hosted | 64% | 89% | 94% | 97% | 0.761 | 77% | 3.0 | 0 |
| or:e5-large | 60% | 84% | 90% | 91% | 0.729 | 71% | 3.1 | 0 |
| or:qwen3-8b | 71% | 94% | 96% | 99% | 0.827 | 84% | 1.8 | 0 |
| or:qwen3-4b | 69% | 89% | 94% | 99% | 0.802 | 83% | 1.8 | 0 |
| or:oai-3-small | 64% | 86% | 93% | 94% | 0.757 | 71% | 2.7 | 0 |
| or:titan-v2 | 60% | 90% | 93% | 93% | 0.748 | 76% | 3.0 | 0 |
| or:voyage-4-lite | 66% | 84% | 93% | 96% | 0.762 | 71% | 1.9 | 0 |

## R@5 by category

| category | n | grep-literal | fts-chunk | vector (local bge-m3) | or:pplx-0.6b | or:bge-m3-hosted | or:e5-large | or:qwen3-8b | or:qwen3-4b | or:oai-3-small | or:titan-v2 | or:voyage-4-lite |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| exact | 15 | 67% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% |
| morph | 15 | 33% | 93% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 93% |
| paraphrase | 15 | 60% | 33% | 73% | 73% | 73% | 73% | 93% | 93% | 80% | 73% | 87% |
| xling | 10 | 30% | 80% | 100% | 100% | 100% | 100% | 90% | 100% | 100% | 100% | 100% |
| multi | 10 | 50% | 90% | 100% | 90% | 100% | 90% | 100% | 90% | 100% | 100% | 90% |
| current | 5 | 60% | 60% | 100% | 80% | 100% | 60% | 80% | 60% | 60% | 80% | 80% |
| negative (returned anything) | 5 | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% |

## Unanswerable questions

- pplx-0.6b top-1 cosine: answerable 0.538 (n=70), unanswerable 0.499 (n=5)
- bge-m3-hosted top-1 cosine: answerable 0.624 (n=70), unanswerable 0.555 (n=5)
- e5-large top-1 cosine: answerable 0.853 (n=70), unanswerable 0.848 (n=5)
- qwen3-8b top-1 cosine: answerable 0.679 (n=70), unanswerable 0.676 (n=5)
- qwen3-4b top-1 cosine: answerable 0.672 (n=70), unanswerable 0.651 (n=5)
- oai-3-small top-1 cosine: answerable 0.543 (n=70), unanswerable 0.531 (n=5)
- titan-v2 top-1 cosine: answerable 0.474 (n=70), unanswerable 0.417 (n=5)
- voyage-4-lite top-1 cosine: answerable 0.657 (n=70), unanswerable 0.587 (n=5)

## vector vs grep-focused (answerable): wins 0, ties 70, losses 0

| id | category | question | grep rank | vector rank |
|---|---|---|---|---|
