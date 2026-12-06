# The priors without a model: use count, age with reinforcement, incoming links

Written 2026-12-06, before the first run: the gate and the recipe are fixed here, and **the figures are not
measured yet** — a run that fills [Results](#results) is the next one. The arms are in `capsa eval run --prior`
([`internal/eval/arms_priors.go`](../../internal/eval/arms_priors.go)); **nothing in the search or the schema
changes** — a counter in the store is a change of the schema, the owner's to give, and a default is his alone.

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
  propose it.
- **A concept's date as the service reports it**: today it is read from the frontmatter of `memory_get`'s
  `content`; `created_at` and `updated_at` are the store's and no view of the service carries them.
- **A gate file that judges a gain** (`min_gain_points` on a metric it names): the form takes a drop of R@5 or
  MRR@10 alone.

## Results

Not measured: the arms, the grid and the gate were committed before any run, and the first run is the next
step's. A table a row at a time — every prior × λ × corpus × split with its run — is filled from the run's
documents, aggregates only.
