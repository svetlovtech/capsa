# Full-text fallback without a language: four arms on the 75 questions

> **Which store (2026-12-05).** Nothing in this report was measured on the graph: HelixDB was
> measured on the other corpus, `agentops-okf`, and its three arms are in
> [helixdb.md](helixdb.md). Every row below is the store's that the graph replaced.

> **Which corpus, which questions (2026-12-04).** This report is on
> `agentops-okf` — the 899 files, 5,758 chunks — and its 75 merged questions.
> So are [fts_bm25.md](fts_bm25.md) and the vector rows of
> [agentops_okf.md](agentops_okf.md); the vector and grep rows of
> [models_strict.md](models_strict.md) are another corpus's, where the vectors
> find 91–93 %. The sentence below that sets this row against "the vector
> stage's 91 %" mixes the two: on this corpus the vectors find 87 % (Qwen3-8B,
> no rerank) and 91 % with a reranker, and grep-literal 36 % —
> [agentops_okf.md](agentops_okf.md). Every arm on one corpus is there.
>
> **And the word search this report measures is gone.** Since 2026-12-04 it is
> BM25 through pg_search: 56 % R@5 on the same questions, 29 % R@1, MRR 0.390
> ([fts_bm25.md](fts_bm25.md)); the `tsvector` build, `CAPSA_FTS_CONFIG` and
> the backfill passes are no more, so the arms below cannot be re-run. The
> report stays as the record of what the product answered until then.

Measured 2026-12-03 on capsa `feat/fts-neutral` at `183b4f4` (the arm without the cut: the same
tree with the cut removed, a scratch build). PostgreSQL 16 with pgvector 0.8.7, `en_US.utf8`
(libc), on the box. No embeddings provider: every answer of every arm is the fallback
(`mode: fts`), taken through `memory_search` over `/mcp` with `limit: 50`.

Corpus: the 899 files of the benchmark list under `agentops-okf`, imported with
`capsa import --wrap` — 898 concepts, **5,758 chunks** — into a scratch database. Question set:
the strict gold of the spike that produced the earlier reports (75 questions, 70 answerable,
5 negative); neither the set nor the list is in the tree (the eval issue). Metric as in those
reports: file-level, a hit is a gold file among the first k distinct files in answer order;
MRR@10 counts ranks 1 to 10.

| arm | R@1 | R@3 | R@5 | R@10 | MRR@10 | paired R@5 W/T/L against `before` |
|---|---|---|---|---|---|---|
| `before`: the configuration `main` built its vectors with, on `main` b37dfcc | 10% | 21% | **31%** | 41% | 0.184 | — |
| `fts-simple`: every word whole, as a prefix, no cut | 3% | 10% | **20%** | 26% | 0.093 | 2 / 58 / 10 |
| `fts-simple-cut5`: the default of this change | 9% | 16% | **24%** | 29% | 0.142 | 1 / 63 / 6 |
| the override: `CAPSA_FTS_CONFIG` set to the configuration `before` used | 10% | 21% | **30%** | 41% | 0.182 | 0 / 69 / 1 |

Paired against `fts-simple` (no cut), the default is 4 / 65 / 1.

## R@5 by category (n = 15, 15, 15, 10, 10, 5: a question is 7, 7, 7, 10, 10, 20 points)

| category | n | before | fts-simple | fts-simple-cut5 | the override |
|---|---|---|---|---|---|
| exact | 15 | 27% | 13% | 20% | 27% |
| morph | 15 | 20% | 13% | 7% | 13% |
| paraphrase | 15 | 33% | 27% | 33% | 33% |
| xling | 10 | 40% | 40% | 40% | 40% |
| multi | 10 | 30% | 10% | 10% | 30% |
| current | 5 | 60% | 20% | 60% | 60% |
| negative (returned anything) | 5 | 5 | 5 | 5 | 5 |

## What the numbers say

- **The fallback's published row is not this door.** [`models_strict.md`](models_strict.md)
  gives `fts-chunk` R@5 69 % on the same questions. That was the spike: its own loader (6,002
  chunks against 5,758 here) and a query builder that already carried a hand-written stop list
  for two languages and the five-character cut. Through the product, the configuration it
  indexed with scores 31 % (`before`). The spike's query rebuilt in SQL over capsa's rows —
  stop list, cut, `exact | prefix`, in every combination — lands at 26–31 % too, so the
  difference is the rows, not the query. The `before` row is the fallback's number on this
  question set from now on.
- **The default costs 7 points of R@5 on this corpus** against a configuration chosen for its
  two scripts (1 / 63 / 6 paired; the gold ranks lower or is lost in 26 questions, higher in
  11). The categories that move are `exact` and `multi` as much as `morph`: with every word a
  prefix, a question's common words match most of the corpus and outweigh the one word that
  names the answer. For q03 the gold still matches — 89th of 3,600 matching chunks.
- **The cut is worth 4 points and half of the MRR** over words taken whole (20 → 24 %,
  0.093 → 0.142), as the pair measurements of the design predicted (78 % / 96 % of the
  morphological pair recall).
- **A stemming configuration loses nothing**: the override is the old behaviour within one
  question (0 / 69 / 1). The new code with the old configuration *is* the old ranking.
- **The cost is in the ranking, not the matching.** A diagnostic in SQL over the same rows,
  leaving out every term that matches more than a share of the chunks: at 20 %, R@5 30 %,
  R@10 47 %; at 10 %, 29 % / 49 %; at 5 %, 31 % / 44 % — and `morph` 7 % → 27 % and 33 %
  at 10 % and 5 %. It is language-neutral (a share, not a list) and it is not free: one count
  per term with the GIN index, fourteen terms a question here, 0.08 s a count in the
  diagnostic (cold, sequential) — a cached count is the design question. Left for the eval
  issue; nothing in this change depends on it.
- **The fallback is a quarter of the vector stage on every arm** (91 % R@5,
  `models_strict.md`). The vector path is where meaning is handled; these rows price the
  last resort, not the product.

## Sizes and times, on the same 5,758 rows

| | value |
|---|---|
| GIN index, before (the configuration `before` used, a fresh import) | 9,120 kB |
| GIN index, the default, after `VACUUM` and `REINDEX` | **6,448 kB** (−29 %) |
| `tsv` column, the default | 11 MB |
| migration `000006`: `capsa doctor` that applies it — the rebuild of every row and the reindex | **4.4 s** (1.7 ms a row is the spike's figure on its rows; 0.76 ms here) |
| the backfill of the bigram leg, `capsa index` over every row | 1.75 s |
| a change of `CAPSA_FTS_CONFIG`: every row rebuilt at the server's start | ≈ 5 s |

Right after the migration the table reads twice its size and the index 15 MB: two full-table
updates leave dead versions behind until `VACUUM`; the numbers above are after it.

**The bigram leg is not measured on this corpus.** Nine of the 5,758 chunks carry a character
of an unspaced script. The leg's shape is one lexeme a character of a run, two bytes and more
each, with a place: a corpus in such a script pays roughly one more lexeme per character of
every run, and that is an estimate, not a measurement.

## Caveats

One corpus, two scripts, 70 answerable questions: a category of 15 moves by 7 points on one
question, and the differences between `before`, the override and the 20 % diagnostic are
within three questions of each other. The unspaced and right-to-left scripts are covered by
the unit tests (`internal/store/fts_test.go`, `internal/service/fts_test.go`), not by this
corpus. The gold is strict; the lenient set was not run.

## Reproducing

A scratch database; `capsa import --dir <the 899 files> --slug agentops-okf --wrap`; no
embeddings endpoint; `capsa serve`; one `memory_search` a question with `limit: 50`. The
arms: the default is `fts-simple-cut5`; `fts-simple` is the same tree with the cut removed
(`SearchFTS`, one argument); the override is `CAPSA_FTS_CONFIG` set to the configuration
`migrations/000001` names. The runner is a page of Python over `/mcp`; the metric is
`okf-eval`'s `compare.py`, which the eval issue brings into the tree.
