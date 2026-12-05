# Fusion without a model: four rankings of the two legs, and a cut

Written 2026-12-05, before the first run. The arms are in `capsa eval run --arm`
([`internal/eval/arms_fusion.go`](../../internal/eval/arms_fusion.go)); **nothing in the search changes** —
an arm is a second ranking over the answers the service already gives, and a new default is the owner's word
alone. **No table below is measured yet**: this page carries the arms, the gate and the recipe; the figures go
in when the runs are made, each with its run.

## Why

capsa measured RRF twice on its own corpora and refused it as a default; it never measured a fusion of absolute
scores, never a weighted one, and never any fusion on the two public BEIR sets. The forms are competitors', as
ideas and never as lines:

| arm | the form | where it comes from |
|---|---|---|
| `fusion-abs` | `0,5 · cos + 0,5 · BM25 ÷ bound`, the bound of a query being Σ idf × (k1 + 1) over its terms | MilaMem under HEAMS, `(1−w)·BM25_norm + w·cosine` at w = 0,5 ([arXiv 2611.20144](https://arxiv.org/abs/2611.20144)) |
| `rrf-60` | `Σ 1 ÷ (60 + rank)` over the legs that returned the chunk | the RRF of k = 60 that xerj's `benchmarks/beir-hybrid` measured |
| `w-06` | `0,6 · v ÷ v_max + 0,4 · f ÷ f_max`, each over its leg's best among the candidates | MemPalace's `searcher/ranking.py` |
| `maxmin-03` | `max(v, f) + 0,3 · min(v, f)`, f over its best among the candidates | Basic Memory's `FUSION_BONUS = 0,3` (AGPL — the idea only) |
| `cut-05` | a switch on any of them: of the first ten fused hits, the ones at half the best or above — the first one always | MilaMem's cut |

The arm «BM25 top-30 → the same encoder» is not set: xerj measured it below the fusion.

## What a leg is

- The two legs are the runner's own doors, asked by name (`service.Query{Mode: "vector" | "word"}`) with
  `SkipRerank`: no model orders them. Their union is ranked per **chunk** — bundle, path and the chunk's place
  in its concept — and a chunk one leg did not return has none of that leg's score.
- **A leg's score is the service's own**, as every published vector figure was measured: for the vectors the
  cosine with the key-term boost on top (`lexRerank`, at most +0,06), after the diversity rule (two chunks of a
  concept among the first five); for the words the BM25 as the engine scored it, after the same rule. A cosine is
  read in [0, 1]; a NaN is none.
- A tie keeps the vector leg's order, then the word leg's. The scorer collapses the chunks to files as it
  always did: a hit is a gold file among the first *k* distinct ones.
- A run records `arm.fusion` (`rrf-60`, `w-06+cut-05`), the mode `vector+fts`, and `answer` — the mean hits of
  an answer and the bytes of its text (heading and chunk) over the questions: **the cut is read by `answer`
  against R@5**. A leg that answers as another — the vector leg falling back to the words — refuses the run:
  the words fused with the words are no arm.

## The gate, written before the run

1. **An arm wins** when it is ≥ +2 points nDCG@10 above the vector arm on **both** BEIR sets (SciFact and
   NFCorpus, `test`, [the split](capsa-eval.md#the-split--dev-and-holdout-written-2026-12-05)) and its R@5 on
   LoCoMo is not below the vector arm's by **more than one question**.
2. **The cut stays a candidate** when it leaves R@5 within one question and takes **≥ 30 % of the bytes**
   (`answer.bytes` against the same arm without the cut).
3. **The verdict:** a win is written under «Needed: the owner's word» — a new default is his, and nothing in the
   search changes here. No win: the arms stay in the runner, this page says what was measured, and the RRF
   question is closed a third time, with the public sets this time.

The LoCoMo half is a [gate file](capsa-eval.md#the-gate-is-written-before-the-run) per arm, committed here
before any run — R@5 on the holdout, at most one question dropped — and `capsa eval compare` is its verdict;
the nDCG@10 half is read from the graded score of the kept answers, as [public_benchmark.md](public_benchmark.md)
scores it:

`[cx2-rrf-60](gates/cx2-rrf-60.json)` · `[cx2-rrf-60+cut-05](gates/cx2-rrf-60+cut-05.json)` ·
`[cx2-w-06](gates/cx2-w-06.json)` · `[cx2-w-06+cut-05](gates/cx2-w-06+cut-05.json)` ·
`[cx2-maxmin-03](gates/cx2-maxmin-03.json)` · `[cx2-maxmin-03+cut-05](gates/cx2-maxmin-03+cut-05.json)` ·
`[cx2-fusion-abs](gates/cx2-fusion-abs.json)`

A gate is never edited after its run: another threshold is another gate, under its own name.

## What the arms need

`fusion-abs` divides by the query's BM25 bound — Σ idf × (k1 + 1) over the query's terms, as the engine's
index counts them (k1 1,2, b 0,75, [helixdb.md](helixdb.md)) — and **the store exports no such figure**: only
`internal/store` speaks to the graph, and the index's term statistics are not read anywhere. The runner takes it
as `Options.BM25Max`, a function of a query, and refuses the arm before the import without one. Until the store
lane exports the bound, `fusion-abs` is in the runner and measures nothing; the other three need nothing beyond
the legs' scores.

## The recipe

Per set, one directory of outputs per arm, on one server and one import: the vector arm with the import, then
`--no-import` for every other arm, each with `--raw` for the graded nDCG@10 and `--split` for the columns. The
fusions are asked as **one list in one process**: a question's vector is made once — the provider's query cache
answers every arm after the first — so a set costs one pass of the embeddings, not one per arm; the import is the
first arm's alone, each arm is written under `-o`'s directory of its name, and `--gate` takes as many files as
arms.

```bash
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector --split docs/eval/splits/SET.json -o out/vector --raw out/vector.json
capsa eval run --slug NAME --no-import --questions SET.json --mode fts --split docs/eval/splits/SET.json -o out/fts --raw out/fts.json
capsa eval run --slug NAME --no-import --questions SET.json --arm rrf-60,w-06,maxmin-03,rrf-60+cut-05,w-06+cut-05,maxmin-03+cut-05 --split docs/eval/splits/SET.json -o out/fused --raw out/fused
capsa eval run --slug NAME --no-import --questions SET.json --arm rrf-60+cut-05 --split docs/eval/splits/SET.json --gate docs/eval/gates/cx2-rrf-60+cut-05.json -o out/rrf-60-cut --raw out/rrf-60-cut.json
capsa eval compare out/vector/last.json out/rrf-60-cut/last.json --split docs/eval/splits/SET.json --gate docs/eval/gates/cx2-rrf-60+cut-05.json
python3 scripts/public_benchmark.py score …   # the graded nDCG@10 of a kept answer
```

Both legs are asked with `SkipRerank`, by name: on a server with no reranker the vector leg's hits are the
`--mode vector` run's and the word leg's the `--mode fts` run's.

LoCoMo is asked pooled and per conversation ([locomo.md](locomo.md)); the gate files are LoCoMo's — a BEIR
set is compared with `--split` alone, and its nDCG@10 is read from the kept answers.

## Results

Not measured yet. A row is written here when its run is: every arm × set × split, the model, the width and the
recipe named, and the bytes of the cut against R@5.
