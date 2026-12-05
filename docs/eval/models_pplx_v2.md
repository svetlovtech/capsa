# Retrieval eval: 75 questions, 4 methods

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
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
| fts-chunk | 36% | 56% | 69% | 81% | 0.495 | 76% | 7.0 | 0 |
| vector (local bge-m3) | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:pplx-v2-ctx | 67% | 87% | 90% | 97% | 0.784 | 93% | 2.0 | 0 |

## R@5 by category

| category | n | grep-literal | fts-chunk | vector (local bge-m3) | or:pplx-v2-ctx |
|---|---|---|---|---|---|
| exact | 15 | 47% | 87% | 93% | 87% |
| morph | 15 | 27% | 93% | 100% | 100% |
| paraphrase | 15 | 33% | 27% | 67% | 67% |
| xling | 10 | 20% | 60% | 100% | 100% |
| multi | 10 | 50% | 90% | 100% | 100% |
| current | 5 | 60% | 40% | 100% | 100% |
| negative (returned anything) | 5 | 100% | 100% | 100% | 100% |

## Unanswerable questions

- pplx-v2-ctx top-1 cosine: answerable 0.550 (n=70), unanswerable 0.557 (n=5)

## vector vs grep-focused (answerable): wins 0, ties 70, losses 0

| id | category | question | grep rank | vector rank |
|---|---|---|---|---|

## Paired vs local bge-m3 (answerable questions): wins / ties / losses, 95% CI of R@5 difference

| model | strict W/T/L | R@5 diff 95% CI | lenient W/T/L | R@5 diff 95% CI | lost question ids (strict) |
|---|---|---|---|---|---|
| pplx-v2-ctx | 19 / 40 / 11 | -7…+4 p.p. | 18 / 44 / 8 | -4…+4 p.p. | q06 q08 q17 q19 q24 q32 q33 q35 q38 q57 q68 |

pplx-v2-ctx     $0.020/M tokens=1178062 cost≈$0.024 30s | strict R@5=90% MRR=0.784 | lenient R@5=94% MRR=0.831
