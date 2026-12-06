# The priors without a model: use count, age with reinforcement, incoming links

Written 2026-12-06, before the first run: the gate and the recipe are fixed here, and **the figures are in
[Results](#results)** — the first run of that day and the second, the age arm alone after the fix of its date
layout. **No prior passes the gate**: the use count costs at every λ, age has nothing to add where a corpus carries
no date and costs on LoCoMo temporal, and incoming links find no link to count. The arms are in `capsa eval run
--prior` ([`internal/eval/arms_priors.go`](../../internal/eval/arms_priors.go)); **nothing in the search or the
schema changes** — a counter in the store is a change of the schema, the owner's to give, and a default is his alone.

## The question

A counter of what the search gave, the age of a concept and the number of links that point at it are three
priors that need no model. Do any of them move a public number — on a knowledge base, where age is not obviously
a good — and by how much, before anyone puts a counter into the schema? The priors of trust, freshness and the concept's
type were measured on 2026-12-05 — none passed its rule and the switches left the tree the same day — and are
not measured again here: this page asks the same of three signals the product does not read today. What capsa
has on `main`: the query log keeps a search's text, mode, latency, the count of its results and its top score —
not the paths it gave — and a concept's neighbours are `memory_get`'s to read.

## The arms

Each is a **second ranking over the door's own answer**: every hit's score gets the prior and the order is made
again, a tie keeping the search's. The counter lives in the run's memory alone.

| arm | a hit's score | where the number comes from | the form is whose |
|---|---|---|---|
| `use-λ` | `score + λ·count / max(count)` | the dev half of the questions is asked first, `limit` 8, and counts by (bundle, path) what its top-8 gave — a hit at a time, a chunk of the same concept twice; the max is over the concepts of the hit's own answer | MemOS `importance_score` — **its own weights: the rank 0,9, the two counters 0,05 each**; Honcho `times_derived` |
| `age-λ` | `score + e^(−λ·days)` | the concept's date — the frontmatter's `x-locomo-date`, `date` or `updated`, read as `memory_get` reads a concept — against the newest date among the dev half's answers | agentmemory `retention = min(1, salience·e^(−λ·days) + σ·Σ 1/days since an access)`, with salience 1 and no access term: **the weight is the formula's own, 1** |
| `links-λ` | `score + λ·links / max(links)` | the concepts whose OKF `links` point at the hit's, as `memory_get` reads neighbours; the max is over the answer's | one step of PageRank, by hand |

- **The grid of λ, written before the run: 0, 0,05, 0,1, 0,2** — for age a day, the formula's; for use and links the
  weight on the normalised count. **0 is the control**: every prior at 0 is the arm it rides on, asked in the same
  process, so a second import's noise is not read as a move.
- The score is the service's own — a cosine in [0, 1] before any reranker — so λ is a share of it. The
  knowledge-corpus vectors' best hit carries the key-term boost past 1 at times; nothing is normalised here.
- A concept of a corpus without dates is today's: **age moves nothing on the two BEIR sets by construction**, and
  that is a result, not a bug to fix in the arms.

## The corpora and the arms under them

LoCoMo **temporal** — the questions of the temporal category, whose gold is a session with a date — and the two
BEIR sets, NFCorpus and SciFact ([public_benchmark.md](public_benchmark.md)); the columns are the committed
split's, dev and holdout ([capsa-eval.md](capsa-eval.md), "The split"). The arms under each prior: **`vector`**,
as configured, and **`vector --rerank none`**. No agent and no reranker is in the run's cost cap, so where none
is configured the two are one arm, and the document says so.

Figures: nDCG@10, R@5 and MRR@10 with and without the prior, each over dev and over holdout. The run's JSON
carries `ndcg10` for every arm — binary gains over the distinct files of an answer's first ten — beside the
recall and MRR it always did; on a BEIR set the gate's nDCG@10 is the graded one, the grade as the gain, as
`scripts/public_benchmark.py score` defines it, read from the kept answers.

## The gate — written before the first run

**A prior is a candidate for the product only at ≥ +2 points nDCG@10 on both BEIR sets and ≥ +2 points R@5 on
LoCoMo temporal, at one λ for all three corpora**, each figure over the holdout against the arm without the
prior — the λ 0 arm of the same run. One λ for all three: a λ picked per corpus is fitted to it.

- **A pass goes under «Needed: the owner's word».** A counter in the store is a change of the schema, his to
  give; a default is his. Nothing in the search or the schema changes on a pass.
- **A fail is published as measured**: the arms stay in the runner and this page says what moved and what did
  not. MemOS's own weights are quoted beside the result, whatever it is.
- The gate file of the runner ([capsa-eval.md](capsa-eval.md), "The gate is written before the run") judges a
  *drop* of R@5 or MRR@10 and refuses another metric; this gate is a *gain* on nDCG@10, which that form cannot
  carry — so it is written here, in a commit before the run, and read from the run's documents by a script.

## The recipe

One in-memory HelixDB a set; MiniLM (384) — the published table's model — on text-embeddings-inference at
0 USD; one import a set, then the twelve arms as **one list in one process** (a question's vector is made once):

```
capsa eval run --corpus <the set> --questions <the set's questions> --slug eval-<set> --mode vector --rerank none \
    --split docs/eval/splits/<set>.json -o <out>/vector --raw <private>/<set>-vector.json>
capsa eval run --corpus <the set> --questions <the set's questions> --slug eval-<set> --no-import --rerank none \
    --prior use-00,use-05,use-10,use-20,age-00,age-05,age-10,age-20,links-00,links-05,links-10,links-20 \
    --split docs/eval/splits/<set>.json -o <out>/priors --raw <private>/<set>-priors
```

`use` and `age` ask the dev half first — a refused split is a usage error before the import costs anything.
The temporal questions are a subset of the LoCoMo set: the committed split names every one of its ids, so its
document is split by that file and a figure over a column is over the temporal questions of the column alone.

## What the arms need

- **An export of the paths a search gave** (the query log keeps counts and scores alone): without it the counter
  cannot live in the product, and this step writes nothing into the store. A pass at the gate is what would
  propose it — none passed, and it is not proposed.
- **A concept's date as the service reports it**: today it is read from the frontmatter of `memory_get`'s
  `content`; `created_at` and `updated_at` are the store's and no view of the service carries them.
- **A gate file that judges a gain** (`min_gain_points` on a metric it names): the form takes a drop of R@5 or
  MRR@10 alone.

## Results

**The first run — 2026-12-06, 13:07–14:39 UTC, the binary of `a9c503f`, MiniLM (384) on text-embeddings-inference at 0 USD, `limit` 50**, one in-memory HelixDB a set, the recipe above: the before-arm `vector --rerank none` with its import, the same arm as configured, then the twelve priors as one list in one process. No reranker was configured, so `vector-default` is `vector` — the same figures on the three sets, dev and holdout — and **every prior at λ 0 is `vector` too** (R@5 and MRR@10, dev and holdout): a second pass through the same import moves nothing, and what moves below is the prior's. SciFact: 5,183 concepts, 300 answerable questions (60 dev, 240 holdout); NFCorpus: 3,633 concepts, 323 (65, 258); LoCoMo temporal: 272 concepts, the temporal category's 320 questions (63, 257). A cell is `R@5 / MRR@10 / nDCG@10` over the column's answerable questions; nDCG@10 is the run's own, binary gains over the distinct files of an answer's first ten, and on a BEIR set the **graded** nDCG@10 — the gate's — follows.

**SciFact**

| arm | fed / counted / read / dated | dev: n · R@5 / MRR@10 / nDCG@10 | holdout: n · R@5 / MRR@10 / nDCG@10 | all: n · R@5 / MRR@10 / nDCG@10 | graded nDCG@10: dev / holdout / all |
|---|---|---|---|---|---|
| vector | — | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior use-00 | 0 / 0 / 0 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior use-05 | 60 / 383 / 0 / 0 | 60 · 81.7 / 0.657 / 69.7 | 240 · 73.3 / 0.629 / 66.6 | 300 · 75 / 0.634 / 67.2 | 69.7 / 66.6 / 67.2 |
| prior use-10 | 60 / 383 / 0 / 0 | 60 · 80 / 0.629 / 67.6 | 240 · 72.5 / 0.602 / 64.3 | 300 · 74 / 0.608 / 64.9 | 67.6 / 64.3 / 64.9 |
| prior use-20 | 60 / 383 / 0 / 0 | 60 · 80 / 0.61 / 66.2 | 240 · 67.5 / 0.511 / 57.3 | 300 · 70 / 0.531 / 59.1 | 66.2 / 57.3 / 59.1 |
| prior age-00 | 0 / 0 / 0 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior age-05 | 60 / 0 / 4313 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior age-10 | 60 / 0 / 4313 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior age-20 | 60 / 0 / 4313 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior links-00 | 0 / 0 / 0 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior links-05 | 0 / 0 / 4313 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior links-10 | 0 / 0 / 4313 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |
| prior links-20 | 0 / 0 / 4313 / 0 | 60 · 80 / 0.653 / 70 | 240 · 73.3 / 0.633 / 66.6 | 300 · 74.7 / 0.637 / 67.3 | 70.0 / 66.6 / 67.3 |

**NFCorpus**

| arm | fed / counted / read / dated | dev: n · R@5 / MRR@10 / nDCG@10 | holdout: n · R@5 / MRR@10 / nDCG@10 | all: n · R@5 / MRR@10 / nDCG@10 | graded nDCG@10: dev / holdout / all |
|---|---|---|---|---|---|
| vector | — | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior use-00 | 0 / 0 / 0 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior use-05 | 65 / 402 / 0 / 0 | 65 · 60 / 0.468 / 29.7 | 258 · 62.4 / 0.519 / 32.1 | 323 · 61.9 / 0.508 / 31.6 | 30.3 / 31.8 / 31.5 |
| prior use-10 | 65 / 402 / 0 / 0 | 65 · 60 / 0.473 / 29.4 | 258 · 61.6 / 0.5 / 31 | 323 · 61.3 / 0.495 / 30.7 | 29.9 / 30.8 / 30.6 |
| prior use-20 | 65 / 402 / 0 / 0 | 65 · 61.5 / 0.482 / 29.4 | 258 · 58.5 / 0.441 / 28.2 | 323 · 59.1 / 0.449 / 28.4 | 29.9 / 27.8 / 28.2 |
| prior age-00 | 0 / 0 / 0 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior age-05 | 65 / 0 / 3255 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior age-10 | 65 / 0 / 3255 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior age-20 | 65 / 0 / 3255 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior links-00 | 0 / 0 / 0 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior links-05 | 0 / 0 / 3255 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior links-10 | 0 / 0 / 3255 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |
| prior links-20 | 0 / 0 / 3255 / 0 | 65 · 61.5 / 0.472 / 30.6 | 258 · 64 / 0.523 / 32.8 | 323 · 63.5 / 0.513 / 32.3 | 31.3 / 32.5 / 32.3 |

**LoCoMo temporal**

| arm | fed / counted / read / dated | dev: n · R@5 / MRR@10 / nDCG@10 | holdout: n · R@5 / MRR@10 / nDCG@10 | all: n · R@5 / MRR@10 / nDCG@10 | graded nDCG@10: dev / holdout / all |
|---|---|---|---|---|---|
| vector | — | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |
| prior use-00 | 0 / 0 / 0 / 0 | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |
| prior use-05 | 63 / 209 / 0 / 0 | 63 · 63.5 / 0.427 / 51.3 | 257 · 67.7 / 0.491 / 55.4 | 320 · 66.9 / 0.478 / 54.6 | — |
| prior use-10 | 63 / 209 / 0 / 0 | 63 · 60.3 / 0.405 / 48.8 | 257 · 63 / 0.457 / 52.2 | 320 · 62.5 / 0.447 / 51.5 | — |
| prior use-20 | 63 / 209 / 0 / 0 | 63 · 52.4 / 0.358 / 43.1 | 257 · 52.1 / 0.369 / 43.6 | 320 · 52.2 / 0.367 / 43.5 | — |
| prior links-00 | 0 / 0 / 0 / 0 | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |
| prior links-05 | 0 / 0 / 272 / 0 | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |
| prior links-10 | 0 / 0 / 272 / 0 | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |
| prior links-20 | 0 / 0 / 272 / 0 | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |

**The second run — 2026-12-06, 15:20–15:23 UTC, the binary of `bb68d36`: the age arm alone, on the one corpus with dates.** The first run's `age` dated **no** concept of LoCoMo temporal either (`dated` 0 of 272) — not by construction: all 272 carry `x-locomo-date`, written as LoCoMo writes a session's date (a clock, an am or pm, a day and a month's name), and the arm's layouts stopped short of it. `bb68d36` adds the layout, with a test; the arm was run again as above — its `vector` is the first run's to the figure — and the first run's documents stay as they were written.

| arm | fed / counted / read / dated | dev: n · R@5 / MRR@10 / nDCG@10 | holdout: n · R@5 / MRR@10 / nDCG@10 | all: n · R@5 / MRR@10 / nDCG@10 | graded nDCG@10: dev / holdout / all |
|---|---|---|---|---|---|
| vector | — | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |
| prior age-00 | 0 / 0 / 0 / 0 | 63 · 63.5 / 0.449 / 53.2 | 257 · 68.5 / 0.519 / 58 | 320 · 67.5 / 0.505 / 57 | — |
| prior age-05 | 63 / 0 / 272 / 272 | 63 · 55.6 / 0.345 / 43.6 | 257 · 59.9 / 0.346 / 44.2 | 320 · 59.1 / 0.346 / 44.1 | — |
| prior age-10 | 63 / 0 / 272 / 272 | 63 · 57.1 / 0.36 / 46 | 257 · 63.8 / 0.395 / 48.4 | 320 · 62.5 / 0.388 / 47.9 | — |
| prior age-20 | 63 / 0 / 272 / 272 | 63 · 60.3 / 0.376 / 47.2 | 257 · 67.3 / 0.425 / 50.8 | 320 · 65.9 / 0.416 / 50.1 | — |

### The gate

Over the holdout, in points against the arm without the prior — the λ 0 arm of the same run; the BEIR figures are the graded nDCG@10. A candidate only at ≥ +2 on both BEIR sets **and** ≥ +2 of R@5 on LoCoMo temporal, at one λ.

| prior | λ | SciFact nDCG@10 | NFCorpus nDCG@10 | LoCoMo temporal R@5 | the verdict |
|---|---|---|---|---|---|
| use | 0.05 | +0.0 | −0.7 | −0.8 | no |
| use | 0.10 | −2.3 | −1.7 | −5.5 | no |
| use | 0.20 | −9.3 | −4.7 | −16.4 | no |
| links | 0.05 | +0.0 | +0.0 | +0.0 | no |
| links | 0.10 | +0.0 | +0.0 | +0.0 | no |
| links | 0.20 | +0.0 | +0.0 | +0.0 | no |
| age | 0.05 | +0.0 | +0.0 | −8.6 | no |
| age | 0.10 | +0.0 | +0.0 | −4.7 | no |
| age | 0.20 | +0.0 | +0.0 | −1.2 | no |

**No prior passes: nothing is a candidate, and «Needed: the owner's word» stays empty.** MemOS's own weights, beside the result: `importance_score` = **0,9** the rank + **0,05** and **0,05** its two counters — at the counters' 0,05 the use arm here costs 0,7 points of graded nDCG@10 on NFCorpus and 0,8 of R@5 on LoCoMo temporal, and gains nothing anywhere.

### What it says

- **The use count costs at every λ — on the holdout and on the dev half that fed it.** The dev half's top-8 held 383 concepts of SciFact, 402 of NFCorpus and 209 of LoCoMo temporal; a hit that another question's answer had counted is lifted above this question's own, and the more so the larger λ: SciFact's graded nDCG@10 +0.0 at 0.05 · −2.3 at 0.10 · −9.3 at 0.20, NFCorpus's −0.7 · −1.7 · −4.7, LoCoMo temporal's R@5 −0.8 at 0.05 · −5.5 at 0.10 · −16.4 at 0.20. On the dev half — where the counter is the very questions' own answer — it is no better: SciFact it buys one question of SciFact's R@5 (+1.7) and pays in nDCG@10 — −0.3 at 0,05, −3.8 at 0,2 — and on LoCoMo temporal's dev half R@5 −11.1 at 0,2. **What the search gave one question is no evidence for what another asks**: the bonus is a share of a score in [0, 1], and a hit that another question's answer counted — a count of 1 in an answer whose best is 1 — is lifted by the whole λ over this question's own better hits. MemOS's importance is a memory's standing in one conversation's history; a knowledge base's answer is its own question's. Not a candidate, and the counter is not proposed.

- **Incoming links move nothing because there are none: no concept of the three corpora carries an OKF link** (a count over the corpus files: no `links` entry, no wiki-link — and the arm, which read 4313, 3255 and 272 concepts, found one and the same number on every one: its figures are `vector`'s at every λ), so the answer's best is 0 and nothing is added at any λ. The arm was not exercised, and the gate says no to a figure of 0: **what incoming links do on a linked corpus is not measured here** — the BEIR sets are plain documents and LoCoMo's sessions are not linked to one another. A linked corpus is what the next run of this arm needs; none of the three corpora here is one. No candidate, and the schema gains no edge count.

- **Age: nothing to add on the BEIR sets, and on LoCoMo temporal — 272 of the 272 concepts read carry a date — the formula's term over the holdout: at 0.05: R@5 −8.6, MRR@10 −0.173, nDCG@10 −13.8 · at 0.10: R@5 −4.7, MRR@10 −0.124, nDCG@10 −9.6 · at 0.20: R@5 −1.2, MRR@10 −0.094, nDCG@10 −7.2.** The two BEIR sets carry no date at all (0 of 4313 and 3255 read): there every concept is today's and the bonus is one and the same, +0,0 by construction — as written before the run. The gate needs +2 on both BEIR sets, so age cannot pass it on these corpora whatever LoCoMo says; its LoCoMo figure is published as measured, and no default follows from it. Two things make the loss: the term's weight is the formula's own, 1 — as large as the whole score — so at λ 0,05 every session within a month of the clock outranks an older one whatever the question; and a temporal question asks for an event at a date of its own — of the 320 questions the gold session is within 30 days of the corpus's newest date for 9, 31 to 180 for 123, 181 to 365 for 112 and more than a year for 76 (the dates span 720 days). The loss shrinks as λ grows — the term reaches fewer sessions — and a smaller weight on it is not in the grid, so it is not measured: the grid was written before the run and is not widened after it.

- **Nothing changes in the search or the schema.** The arms stay in the runner; the export of the paths a search gave — which only a pass would have asked for — is not proposed; the counter, the edge count and the date field are the owner's to give, and nothing here asks him to.
