# The two columns: dev and holdout, read on the published runs

Written 2026-12-05. Every public number of capsa was measured on the whole question set, and every recipe
was chosen after looking at it. The [split files](../../eval/splits/) say, before any run, which 20 % of a set a recipe
may be tuned on (dev) and which 80 % its number is read on (holdout) — [capsa-eval.md](capsa-eval.md), "The
split". This page is their first use: the two published runs, re-scored in two columns from their kept
documents. **Nothing was asked of a model**: the answers were kept, and only their ranks were read again.

## How

The artifacts of the two runs — [LoCoMo](https://github.com/svetlovtech/capsa/actions/runs/47546593578)
(eight arms: per conversation and pooled, a literal grep, the words, the vectors, the vectors with a
cross-encoder) and [the public benchmark](https://github.com/svetlovtech/capsa/actions/runs/47534480485)
(NFCorpus and SciFact, the words and the vectors) — carry each arm's answers in the runner's shape. Each was
scored again by the product, with its split file:

```
capsa eval score --questions <the set> --split docs/eval/splits/locomo.json <an arm's kept answers> -o <document>
```

The document's `split.all` column is the published figure, arm for arm — 12 of 12 — so the columns below are
the same runs, read by another question of *which questions*. The artifacts stay outside the tree (LoCoMo is
CC BY-NC 4.0, and the answers name paths); what is kept here is aggregates.

**A limit said first.** These runs' recipes — the sets, the arms, the cross-encoder — were chosen with the
whole set in view, and the split was committed after them. Their holdout column is therefore **not an
untouched holdout**: a recipe that was tuned on all 1,535 answerable questions was tuned on the holdout's
too. What the columns say is how much a figure depends on *which* four fifths of the questions is asked —
the noise a published number carries — and, from here on, a gate is written before its run
([capsa-eval.md](capsa-eval.md), "The gate is written before the run").

## LoCoMo — 1,535 answerable: dev 304, holdout 1,231

R@5, R@10 and MRR@10 over the whole set (the published figure), over dev and over holdout. *Moved* is the
holdout's hits at R@5 against what the whole set's rate predicts for 1,231 questions, in questions.

| arm ([locomo.md](locomo.md)) | R@5 all · dev · holdout | R@10 all · dev · holdout | MRR@10 all · dev · holdout | moved |
|---|---|---|---|---|
| per conversation · literal grep | 36.9 · 32.2 · **38.0** | 60.6 · 57.6 · 61.3 | 0.225 · 0.224 · 0.226 | **+14** |
| per conversation · the words | 87.5 · 85.2 · **88.1** | 94.6 · 93.1 · 95.0 | 0.733 · 0.706 · **0.740** | **+7** |
| per conversation · the vectors | 76.0 · 75.7 · 76.0 | 87.5 · 89.1 · 87.1 | 0.565 · 0.543 · **0.571** | +1 |
| per conversation · vectors + cross-encoder | 80.9 · 82.6 · **80.5** | 89.8 · 90.8 · 89.5 | 0.667 · 0.688 · 0.662 | **−5** |
| pooled · literal grep | 19.3 · 20.7 · 19.0 | 27.9 · 28.6 · 27.7 | 0.123 · 0.132 · 0.121 | **−4** |
| pooled · the words | 84.9 · 82.2 · **85.5** | 92.6 · 91.1 · 93.0 | 0.724 · 0.701 · **0.730** | **+8** |
| pooled · the vectors | 73.3 · 73.7 · 73.2 | 84.5 · 85.5 · 84.2 | 0.542 · 0.520 · **0.548** | −1 |
| pooled · vectors + cross-encoder | 79.0 · 79.9 · **78.8** | 87.5 · 88.2 · 87.3 | 0.651 · 0.670 · 0.646 | **−3** |

One answerable question is 0.08 points of R@5 on the holdout and 0.33 on dev. **Named, with its run** — moved
by more than one question between the whole set and the holdout, in the LoCoMo run of 2026-12-05:

- **Per conversation, the literal grep: +14 questions** at R@5 (38.0 against 36.9) and +9 at R@10 — the
  largest move of the run. The words: **+7** (88.1 against 87.5) and +10 at R@1. The vectors with the
  cross-encoder: **−5** (80.5 against 80.9). The vectors alone: +1 at R@5 — and at R@1 +15 (43.7 on the
  holdout against 37.5 on dev): at R@1 the move is larger still in six of the eight arms.
- **Pooled, the words: +8** at R@5 (85.5 against 84.9); the literal grep **−4**; the vectors with the
  cross-encoder **−3**. The vectors alone: −1.
- **MRR@10 moves with them**: about six to nine questions of reciprocal rank in six arms — the words and the
  vectors gain on the holdout, the cross-encoder loses in both layouts.
- **The order of the arms is the same in every column**, and every gap between two neighbours is wider than
  the largest move: the smallest is 4.9 points of R@5 on the whole set and 4.5 on the holdout, the largest
  move between the columns 1.1. No conclusion of [locomo.md](locomo.md) changes; what changes is its error
  bar — a LoCoMo figure carries about one point of R@5 either way, 12 to 14 questions, at this size.

## NFCorpus and SciFact — 323 and 300 questions: dev 65 · 60, holdout 258 · 240

| set · arm ([public_benchmark.md](public_benchmark.md)) | R@5 all · dev · holdout | R@10 all · dev · holdout | MRR@10 all · dev · holdout | moved |
|---|---|---|---|---|
| NFCorpus · the words | 61.6 · 60.0 · 62.0 | 68.1 · 64.6 · 69.0 | 0.497 · 0.485 · 0.500 | +1 |
| NFCorpus · the vectors | 64.4 · 60.0 · **65.5** | 70.6 · 70.8 · 70.5 | 0.522 · 0.486 · **0.532** | **+3** |
| SciFact · the words | 72.7 · 73.3 · 72.5 | 79.0 · 78.3 · 79.2 | 0.605 · 0.584 · 0.610 | −0 |
| SciFact · the vectors | 75.3 · 78.3 · **74.6** | 81.3 · 88.3 · **79.6** | 0.635 · 0.641 · 0.633 | **−2** |

One question is 0.39 points of R@5 on NFCorpus's holdout and 0.42 on SciFact's — a move of one question is a
move of half a point. **Named, with its run** — in the public benchmark run of 2026-12-05: **NFCorpus, the
vectors: +3 questions** at R@5 (65.5 on the holdout against 64.4 on the whole set; the 65 of dev carry 60.0);
**SciFact, the vectors: −2** at R@5 and **−4** at R@10 (74.6 and 79.6 against 75.3 and 81.3). The two word
arms move by one question and by none. The vectors lead the words on both sets in every column; on SciFact
the lead is 2.6 points on the whole set and 2.1 on the holdout, on NFCorpus 2.8 and 3.5.

## What a number is worth from here

- The columns of the whole set stay in every table: they are what was published, and they are comparable with
  the literature, which knows no split of ours.
- A **new** run names its split (`--split`) and its gate file (`--gate`) before its first question, and the
  verdict is read on the holdout: a recipe tuned on dev is measured on questions it has never seen. A report
  written from today carries the two columns beside the whole set's, and names a move of more than one
  question.
- A set with no split file — [agentops_okf.md](agentops_okf.md)'s, private and 70 answerable questions — is
  measured on the whole set, as these runs were: it is too small for both columns, and it says so.
