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
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
| fts-chunk | 36% | 56% | 69% | 81% | 0.495 | 76% | 7.0 | 0 |
| vector (local bge-m3) | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:pplx-0.6b | 61% | 84% | 89% | 93% | 0.742 | 89% | 3.3 | 0 |
| or:bge-m3-hosted | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:e5-large | 53% | 79% | 84% | 87% | 0.670 | 83% | 4.1 | 0 |
| or:qwen3-8b | 70% | 89% | 93% | 97% | 0.804 | 96% | 2.2 | 0 |
| or:qwen3-4b | 61% | 84% | 93% | 99% | 0.754 | 99% | 1.9 | 0 |
| or:oai-3-small | 59% | 81% | 87% | 90% | 0.708 | 83% | 3.6 | 0 |
| or:titan-v2 | 54% | 83% | 87% | 90% | 0.692 | 89% | 4.2 | 0 |
| or:voyage-4-lite | 63% | 79% | 89% | 91% | 0.726 | 86% | 2.4 | 0 |

## R@5 by category

| category | n | grep-literal | fts-chunk | vector (local bge-m3) | or:pplx-0.6b | or:bge-m3-hosted | or:e5-large | or:qwen3-8b | or:qwen3-4b | or:oai-3-small | or:titan-v2 | or:voyage-4-lite |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| exact | 15 | 47% | 87% | 93% | 87% | 93% | 87% | 93% | 100% | 87% | 87% | 87% |
| morph | 15 | 27% | 93% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 100% | 93% |
| paraphrase | 15 | 33% | 27% | 67% | 73% | 67% | 60% | 87% | 93% | 73% | 73% | 80% |
| xling | 10 | 20% | 60% | 100% | 100% | 100% | 100% | 90% | 100% | 90% | 100% | 100% |
| multi | 10 | 50% | 90% | 100% | 90% | 100% | 90% | 100% | 90% | 100% | 100% | 90% |
| current | 5 | 60% | 40% | 100% | 80% | 100% | 60% | 80% | 40% | 60% | 40% | 80% |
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

## Paired vs local bge-m3 (answerable questions): wins / ties / losses, 95% CI of R@5 difference

| model | strict W/T/L | R@5 diff 95% CI | lenient W/T/L | R@5 diff 95% CI | lost question ids (strict) |
|---|---|---|---|---|---|
| pplx-0.6b | 17 / 41 / 12 | -9…+3 p.p. | 15 / 47 / 8 | -7…+0 p.p. | q03 q06 q07 q08 q19 q24 q57 q58 q61 q62 q66 q68 |
| bge-m3-hosted | 0 / 69 / 1 | +0…+0 p.p. | 0 / 70 / 0 | +0…+0 p.p. | q07 |
| e5-large | 15 / 36 / 19 | -14…+0 p.p. | 14 / 42 / 14 | -11…+1 p.p. | q04 q06 q07 q08 q09 q10 q13 q24 q32 q36 q42 q47 q49 q50 q58 q61 q66 q68 q70 |
| qwen3-8b | 19 / 42 / 9 | -4…+7 p.p. | 16 / 46 / 8 | -4…+7 p.p. | q08 q10 q17 q24 q42 q47 q60 q66 q68 |
| qwen3-4b | 19 / 37 / 14 | -7…+10 p.p. | 17 / 42 / 11 | -7…+7 p.p. | q02 q08 q10 q17 q33 q47 q56 q60 q61 q62 q66 q67 q68 q70 |
| oai-3-small | 19 / 35 / 16 | -11…+3 p.p. | 17 / 39 / 14 | -7…+3 p.p. | q06 q07 q08 q10 q12 q26 q33 q39 q46 q50 q52 q55 q62 q63 q66 q68 |
| titan-v2 | 11 / 42 / 17 | -11…+3 p.p. | 11 / 45 / 14 | -7…+3 p.p. | q02 q07 q08 q19 q23 q28 q32 q33 q34 q38 q40 q57 q58 q64 q66 q67 q68 |
| voyage-4-lite | 13 / 43 / 14 | -11…+6 p.p. | 12 / 47 / 11 | -9…+4 p.p. | q02 q03 q07 q08 q17 q22 q24 q28 q36 q38 q60 q62 q66 q68 |

pplx-0.6b       $0.004/M tokens=1151980 cost≈$0.005 36s | strict R@5=89% MRR=0.742 | lenient R@5=91% MRR=0.798
bge-m3-hosted   $0.010/M tokens=1307140 cost≈$0.013 1m50s | strict R@5=91% MRR=0.727 | lenient R@5=94% MRR=0.761
e5-large        $0.010/M tokens=1296074 cost≈$0.013 4m53s | strict R@5=84% MRR=0.670 | lenient R@5=90% MRR=0.729
qwen3-8b        $0.010/M tokens=1158397 cost≈$0.012 3m21s | strict R@5=93% MRR=0.804 | lenient R@5=96% MRR=0.827
qwen3-4b        $0.020/M tokens=1158397 cost≈$0.023 1m44s | strict R@5=93% MRR=0.754 | lenient R@5=94% MRR=0.802
oai-3-small     $0.020/M tokens=1155331 cost≈$0.023 49s | strict R@5=87% MRR=0.708 | lenient R@5=93% MRR=0.757
titan-v2        $0.020/M tokens=1160344 cost≈$0.023 3m35s | strict R@5=87% MRR=0.692 | lenient R@5=93% MRR=0.748
voyage-4-lite   $0.020/M tokens=1151980 cost≈$0.023 55s | strict R@5=89% MRR=0.726 | lenient R@5=93% MRR=0.762
