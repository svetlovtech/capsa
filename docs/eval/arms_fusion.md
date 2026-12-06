# Fusion without a model: four rankings of the two legs, and a cut

Written 2026-12-05, before the first run. The arms are in `capsa eval run --arm`
([`internal/eval/arms_fusion.go`](../../internal/eval/arms_fusion.go)); **nothing in the search changes** —
an arm is a second ranking over the answers the service already gives, and a new default is the owner's word
alone. Measured 2026-12-05, after the gate and the gate files were committed: the figures and the verdict are under
«Results»; `fusion-abs` is the one arm without a run ([below](#what-the-arms-need)).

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

**104 documents — 13 sets × the two legs and the six arms** — measured 2026-12-05, 22:38 → 2026-12-06, 00:50 UTC on
the tree `6f17597`, by the recipe above: one chain, one `capsa eval run` a stage, every arm of a set asked in one
process. `fusion-abs` has no run («What the arms need»).

**The run.** The model `all-minilm:22m`, 384 wide, recipe `v2`, no query instruction and no document prefix, on a
local Ollama — the published table's model ([public_benchmark.md](public_benchmark.md)), so the vector leg is the
one xerj's figures are set against; the reranker off (both legs with `SkipRerank`); one in-memory HelixDB a set, the
import in the vector run; 0 USD. The sets: SciFact and NFCorpus, `test`, 300 and 323 questions; LoCoMo pooled (272
files, 1 535 answerable questions) and each of its ten conversations as a set of its own. **The legs reproduce the
published figures**: the word leg to every decimal on the three sets (nDCG@10 0,64156 on SciFact and 0,29745 on
NFCorpus; R@5 84,9 pooled on LoCoMo); the vector leg 0,6 and 0,9 points of R@5 under the published on SciFact and
NFCorpus and 1,8 under on pooled LoCoMo — another import, and a local model's vectors made again.

In every table: questions are the answerable ones; R@5 in per cent; **holdout** and **dev** are the columns of
[the split](capsa-eval.md#the-split--dev-and-holdout-written-2026-12-05) — SciFact 60 · 240, NFCorpus 65 · 258,
pooled LoCoMo 304 · 1 231, and a conversation's own two; *hits* and *bytes* are the mean of an answer
(`answer.bytes`: the heading and the chunk of every hit). nDCG@10 is the graded score of the kept answer by the
formula of `scripts/public_benchmark.py score`, read over any mode; Δ is in points against the vector leg's.

### BEIR — the `test` split, graded

| set | arm | questions | R@5 | R@5 holdout | R@5 dev | R@10 | MRR@10 | nDCG@10 | Δ nDCG@10, points | hits | bytes |
|---|---|---|---|---|---|---|---|---|---|---|---|
| scifact | `vector` | 300 | 74.7 | 73.3 | 80.0 | 81.3 | 0.637 | 0.67298 | — | 50.0 | 54392 |
| scifact | `fts` | 300 | 72.7 | 72.5 | 73.3 | 79.0 | 0.605 | 0.64156 | -3.1 | 50.0 | 60569 |
| scifact | `rrf-60` | 300 | 76.0 | 74.6 | 81.7 | 81.7 | 0.647 | 0.68110 | +0.8 | 85.3 | 97328 |
| scifact | `w-06` | 300 | 77.3 | 76.2 | 81.7 | 82.7 | 0.666 | 0.69933 | +2.6 | 85.3 | 97328 |
| scifact | `maxmin-03` | 300 | 75.7 | 75.0 | 78.3 | 81.0 | 0.640 | 0.67589 | +0.3 | 85.3 | 97328 |
| scifact | `rrf-60+cut-05` | 300 | 76.0 | 74.6 | 81.7 | 80.0 | 0.645 | 0.67578 | +0.3 | 9.5 | 11373 |
| scifact | `w-06+cut-05` | 300 | 77.3 | 76.2 | 81.7 | 82.0 | 0.665 | 0.69655 | +2.4 | 9.2 | 10874 |
| scifact | `maxmin-03+cut-05` | 300 | 75.7 | 75.0 | 78.3 | 80.7 | 0.639 | 0.67445 | +0.1 | 8.7 | 10390 |
| nfcorpus | `vector` | 323 | 63.5 | 64.0 | 61.5 | 70.0 | 0.513 | 0.32232 | — | 50.0 | 47258 |
| nfcorpus | `fts` | 323 | 61.6 | 62.0 | 60.0 | 68.1 | 0.497 | 0.29745 | -2.5 | 36.0 | 40863 |
| nfcorpus | `rrf-60` | 323 | 65.9 | 67.4 | 60.0 | 72.4 | 0.535 | 0.34005 | +1.8 | 75.0 | 75559 |
| nfcorpus | `w-06` | 323 | 65.3 | 66.7 | 60.0 | 70.9 | 0.528 | 0.33626 | +1.4 | 75.0 | 75559 |
| nfcorpus | `maxmin-03` | 323 | 65.0 | 65.5 | 63.1 | 70.0 | 0.525 | 0.33141 | +0.9 | 75.0 | 75559 |
| nfcorpus | `rrf-60+cut-05` | 323 | 65.6 | 67.4 | 58.5 | 70.6 | 0.533 | 0.31772 | -0.5 | 8.9 | 9490 |
| nfcorpus | `w-06+cut-05` | 323 | 65.3 | 66.7 | 60.0 | 70.0 | 0.527 | 0.31610 | -0.6 | 9.0 | 9389 |
| nfcorpus | `maxmin-03+cut-05` | 323 | 64.4 | 65.1 | 61.5 | 68.7 | 0.523 | 0.30792 | -1.4 | 8.2 | 8996 |

### LoCoMo — pooled and per conversation

| set | arm | questions | R@5 | R@5 holdout | R@5 dev | R@10 | MRR@10 | hits | bytes |
|---|---|---|---|---|---|---|---|---|---|
| locomo | `vector` | 1535 | 71.5 | 71.4 | 72.0 | 84.6 | 0.539 | 50.0 | 55523 |
| locomo | `fts` | 1535 | 84.9 | 85.5 | 82.2 | 92.6 | 0.724 | 50.0 | 64453 |
| locomo | `rrf-60` | 1535 | 84.6 | 84.5 | 85.2 | 92.6 | 0.658 | 76.8 | 90871 |
| locomo | `w-06` | 1535 | 86.5 | 86.6 | 86.2 | 92.0 | 0.720 | 76.8 | 90871 |
| locomo | `maxmin-03` | 1535 | 87.9 | 88.6 | 85.2 | 94.1 | 0.734 | 76.8 | 90871 |
| locomo | `rrf-60+cut-05` | 1535 | 84.6 | 84.5 | 85.2 | 90.9 | 0.657 | 9.9 | 12491 |
| locomo | `w-06+cut-05` | 1535 | 86.5 | 86.6 | 86.2 | 91.5 | 0.719 | 9.6 | 11955 |
| locomo | `maxmin-03+cut-05` | 1535 | 87.9 | 88.5 | 85.2 | 93.4 | 0.733 | 8.6 | 10985 |
| conv-26 | `vector` | 150 | 78.7 | 78.5 | 79.3 | 94.0 | 0.588 | 50.0 | 57890 |
| conv-26 | `fts` | 150 | 90.7 | 89.3 | 96.6 | 98.0 | 0.764 | 49.7 | 63383 |
| conv-26 | `rrf-60` | 150 | 88.7 | 88.4 | 89.7 | 98.7 | 0.724 | 60.0 | 71640 |
| conv-26 | `w-06` | 150 | 92.0 | 90.9 | 96.6 | 97.3 | 0.788 | 60.0 | 71640 |
| conv-26 | `maxmin-03` | 150 | 90.7 | 89.3 | 96.6 | 97.3 | 0.786 | 60.0 | 71640 |
| conv-26 | `rrf-60+cut-05` | 150 | 88.7 | 88.4 | 89.7 | 93.3 | 0.718 | 10.0 | 12310 |
| conv-26 | `w-06+cut-05` | 150 | 92.0 | 90.9 | 96.6 | 95.3 | 0.786 | 8.9 | 10790 |
| conv-26 | `maxmin-03+cut-05` | 150 | 90.0 | 89.3 | 93.1 | 94.7 | 0.780 | 6.2 | 7822 |
| conv-30 | `vector` | 81 | 75.3 | 76.9 | 68.8 | 91.4 | 0.563 | 47.0 | 53486 |
| conv-30 | `fts` | 81 | 87.7 | 89.2 | 81.2 | 95.1 | 0.730 | 46.5 | 53452 |
| conv-30 | `rrf-60` | 81 | 84.0 | 84.6 | 81.2 | 95.1 | 0.717 | 47.0 | 53493 |
| conv-30 | `w-06` | 81 | 90.1 | 92.3 | 81.2 | 93.8 | 0.748 | 47.0 | 53493 |
| conv-30 | `maxmin-03` | 81 | 87.7 | 89.2 | 81.2 | 96.3 | 0.740 | 47.0 | 53493 |
| conv-30 | `rrf-60+cut-05` | 81 | 84.0 | 84.6 | 81.2 | 95.1 | 0.717 | 10.0 | 12650 |
| conv-30 | `w-06+cut-05` | 81 | 90.1 | 92.3 | 81.2 | 93.8 | 0.748 | 9.3 | 11357 |
| conv-30 | `maxmin-03+cut-05` | 81 | 87.7 | 89.2 | 81.2 | 96.3 | 0.740 | 6.8 | 8700 |
| conv-41 | `vector` | 152 | 73.7 | 74.6 | 70.0 | 88.2 | 0.565 | 50.0 | 57489 |
| conv-41 | `fts` | 152 | 84.2 | 83.6 | 86.7 | 93.4 | 0.705 | 50.0 | 64522 |
| conv-41 | `rrf-60` | 152 | 86.2 | 86.9 | 83.3 | 90.1 | 0.684 | 70.2 | 83817 |
| conv-41 | `w-06` | 152 | 87.5 | 89.3 | 80.0 | 91.4 | 0.728 | 70.2 | 83817 |
| conv-41 | `maxmin-03` | 152 | 87.5 | 86.9 | 90.0 | 94.1 | 0.713 | 70.2 | 83817 |
| conv-41 | `rrf-60+cut-05` | 152 | 86.2 | 86.9 | 83.3 | 89.5 | 0.684 | 10.0 | 12926 |
| conv-41 | `w-06+cut-05` | 152 | 87.5 | 89.3 | 80.0 | 90.8 | 0.727 | 9.2 | 11869 |
| conv-41 | `maxmin-03+cut-05` | 152 | 86.8 | 86.1 | 90.0 | 91.4 | 0.708 | 6.8 | 8869 |
| conv-42 | `vector` | 199 | 70.9 | 68.8 | 79.5 | 87.9 | 0.496 | 50.0 | 56376 |
| conv-42 | `fts` | 199 | 84.9 | 85.6 | 82.1 | 92.5 | 0.721 | 50.0 | 63895 |
| conv-42 | `rrf-60` | 199 | 81.9 | 81.9 | 82.1 | 93.5 | 0.645 | 65.9 | 77453 |
| conv-42 | `w-06` | 199 | 83.9 | 84.4 | 82.1 | 93.0 | 0.697 | 65.9 | 77453 |
| conv-42 | `maxmin-03` | 199 | 85.4 | 85.6 | 84.6 | 93.5 | 0.722 | 65.9 | 77453 |
| conv-42 | `rrf-60+cut-05` | 199 | 81.9 | 81.9 | 82.1 | 91.5 | 0.642 | 10.0 | 12562 |
| conv-42 | `w-06+cut-05` | 199 | 83.9 | 84.4 | 82.1 | 89.9 | 0.694 | 9.5 | 11807 |
| conv-42 | `maxmin-03+cut-05` | 199 | 84.9 | 85.6 | 82.1 | 91.5 | 0.718 | 7.7 | 9616 |
| conv-43 | `vector` | 178 | 84.3 | 86.0 | 77.1 | 89.9 | 0.655 | 50.0 | 54646 |
| conv-43 | `fts` | 178 | 90.4 | 91.6 | 85.7 | 96.1 | 0.806 | 50.0 | 65196 |
| conv-43 | `rrf-60` | 178 | 89.3 | 89.5 | 88.6 | 96.1 | 0.738 | 70.0 | 81432 |
| conv-43 | `w-06` | 178 | 91.0 | 90.2 | 94.3 | 96.6 | 0.798 | 70.0 | 81432 |
| conv-43 | `maxmin-03` | 178 | 90.4 | 91.6 | 85.7 | 96.6 | 0.806 | 70.0 | 81432 |
| conv-43 | `rrf-60+cut-05` | 178 | 89.3 | 89.5 | 88.6 | 94.9 | 0.737 | 10.0 | 12713 |
| conv-43 | `w-06+cut-05` | 178 | 91.0 | 90.2 | 94.3 | 95.5 | 0.797 | 8.4 | 10525 |
| conv-43 | `maxmin-03+cut-05` | 178 | 90.4 | 91.6 | 85.7 | 96.1 | 0.805 | 6.3 | 8228 |
| conv-44 | `vector` | 123 | 73.2 | 73.7 | 70.8 | 82.9 | 0.536 | 50.0 | 58803 |
| conv-44 | `fts` | 123 | 86.2 | 85.9 | 87.5 | 92.7 | 0.695 | 50.0 | 64692 |
| conv-44 | `rrf-60` | 123 | 77.2 | 75.8 | 83.3 | 89.4 | 0.613 | 67.6 | 82243 |
| conv-44 | `w-06` | 123 | 82.1 | 82.8 | 79.2 | 90.2 | 0.693 | 67.6 | 82243 |
| conv-44 | `maxmin-03` | 123 | 85.4 | 84.8 | 87.5 | 92.7 | 0.705 | 67.6 | 82243 |
| conv-44 | `rrf-60+cut-05` | 123 | 77.2 | 75.8 | 83.3 | 87.0 | 0.611 | 10.0 | 12716 |
| conv-44 | `w-06+cut-05` | 123 | 82.1 | 82.8 | 79.2 | 89.4 | 0.692 | 9.0 | 11329 |
| conv-44 | `maxmin-03+cut-05` | 123 | 85.4 | 84.8 | 87.5 | 91.9 | 0.705 | 7.9 | 10031 |
| conv-47 | `vector` | 149 | 80.5 | 82.2 | 74.2 | 89.9 | 0.622 | 50.0 | 54190 |
| conv-47 | `fts` | 149 | 88.6 | 90.7 | 80.6 | 96.6 | 0.775 | 50.0 | 62428 |
| conv-47 | `rrf-60` | 149 | 91.9 | 94.1 | 83.9 | 98.0 | 0.749 | 68.4 | 78133 |
| conv-47 | `w-06` | 149 | 93.3 | 94.9 | 87.1 | 98.7 | 0.807 | 68.4 | 78133 |
| conv-47 | `maxmin-03` | 149 | 92.6 | 94.9 | 83.9 | 97.3 | 0.775 | 68.4 | 78133 |
| conv-47 | `rrf-60+cut-05` | 149 | 91.9 | 94.1 | 83.9 | 97.3 | 0.749 | 10.0 | 11943 |
| conv-47 | `w-06+cut-05` | 149 | 93.3 | 94.9 | 87.1 | 97.3 | 0.806 | 8.7 | 10247 |
| conv-47 | `maxmin-03+cut-05` | 149 | 92.6 | 94.9 | 83.9 | 96.6 | 0.774 | 6.7 | 8226 |
| conv-48 | `vector` | 191 | 70.7 | 70.6 | 71.1 | 81.7 | 0.565 | 50.0 | 56126 |
| conv-48 | `fts` | 191 | 92.1 | 91.5 | 94.7 | 95.3 | 0.747 | 50.0 | 64183 |
| conv-48 | `rrf-60` | 191 | 85.9 | 83.0 | 97.4 | 95.8 | 0.675 | 67.4 | 78950 |
| conv-48 | `w-06` | 191 | 93.2 | 92.2 | 97.4 | 97.9 | 0.773 | 67.4 | 78950 |
| conv-48 | `maxmin-03` | 191 | 94.2 | 93.5 | 97.4 | 97.9 | 0.775 | 67.4 | 78950 |
| conv-48 | `rrf-60+cut-05` | 191 | 85.9 | 83.0 | 97.4 | 94.8 | 0.674 | 10.0 | 12767 |
| conv-48 | `w-06+cut-05` | 191 | 93.2 | 92.2 | 97.4 | 97.4 | 0.773 | 9.4 | 11946 |
| conv-48 | `maxmin-03+cut-05` | 191 | 94.2 | 93.5 | 97.4 | 97.9 | 0.775 | 7.7 | 9998 |
| conv-49 | `vector` | 156 | 67.9 | 65.3 | 78.1 | 84.6 | 0.504 | 50.0 | 56844 |
| conv-49 | `fts` | 156 | 85.3 | 86.3 | 81.2 | 92.3 | 0.657 | 50.0 | 62310 |
| conv-49 | `rrf-60` | 156 | 81.4 | 83.1 | 75.0 | 91.7 | 0.617 | 61.4 | 71601 |
| conv-49 | `w-06` | 156 | 87.8 | 87.9 | 87.5 | 91.0 | 0.687 | 61.4 | 71601 |
| conv-49 | `maxmin-03` | 156 | 88.5 | 88.7 | 87.5 | 94.2 | 0.685 | 61.4 | 71601 |
| conv-49 | `rrf-60+cut-05` | 156 | 81.4 | 83.1 | 75.0 | 91.0 | 0.616 | 10.0 | 12566 |
| conv-49 | `w-06+cut-05` | 156 | 87.8 | 87.9 | 87.5 | 91.0 | 0.687 | 9.3 | 11462 |
| conv-49 | `maxmin-03+cut-05` | 156 | 87.8 | 88.7 | 84.4 | 92.3 | 0.681 | 7.4 | 9445 |
| conv-50 | `vector` | 156 | 69.2 | 69.0 | 70.0 | 84.0 | 0.524 | 50.0 | 52790 |
| conv-50 | `fts` | 156 | 84.0 | 86.5 | 73.3 | 94.2 | 0.713 | 50.0 | 64254 |
| conv-50 | `rrf-60` | 156 | 80.1 | 81.0 | 76.7 | 95.5 | 0.641 | 69.6 | 78589 |
| conv-50 | `w-06` | 156 | 85.9 | 85.7 | 86.7 | 94.2 | 0.712 | 69.6 | 78589 |
| conv-50 | `maxmin-03` | 156 | 85.9 | 88.1 | 76.7 | 94.2 | 0.712 | 69.6 | 78589 |
| conv-50 | `rrf-60+cut-05` | 156 | 80.1 | 81.0 | 76.7 | 93.6 | 0.639 | 10.0 | 12669 |
| conv-50 | `w-06+cut-05` | 156 | 85.9 | 85.7 | 86.7 | 92.9 | 0.710 | 9.6 | 11898 |
| conv-50 | `maxmin-03+cut-05` | 156 | 85.9 | 88.1 | 76.7 | 92.9 | 0.710 | 7.7 | 9814 |

### R@5 by category, pooled LoCoMo

| arm | 1 · multi-hop (n = 282) | 2 · temporal (n = 320) | 3 · open-domain (n = 92) | 4 · single-hop (n = 841) |
|---|---|---|---|---|
| `vector` | 74.8 | 67.5 | 59.8 | 73.2 |
| `fts` | 70.9 | 81.9 | 62.0 | 93.2 |
| `rrf-60` | 85.1 | 81.6 | 70.7 | 87.2 |
| `w-06` | 85.5 | 85.3 | 66.3 | 89.5 |
| `maxmin-03` | 79.8 | 84.7 | 66.3 | 94.3 |
| `rrf-60+cut-05` | 85.1 | 81.6 | 70.7 | 87.2 |
| `w-06+cut-05` | 85.5 | 85.3 | 66.3 | 89.5 |
| `maxmin-03+cut-05` | 79.4 | 84.7 | 66.3 | 94.3 |

The category splits the arms: `rrf-60` is the best of them on the multi-hop and the open-domain questions (85,1 and
70,7 against the vector leg's 74,8 and 59,8) and the least of the three on single-hop (87,2 against `maxmin-03`'s
94,3); on the temporal ones `w-06` leads (85,3). The vector leg is behind the word leg in three categories of four
and ahead on one (multi-hop, 74,8 against 70,9).

### The gate

| arm | Δ nDCG@10 SciFact | Δ nDCG@10 NFCorpus | ≥ +2 on both | LoCoMo pooled, holdout | the ten conversations, holdout |
|---|---|---|---|---|---|
| `rrf-60` | +0.8 | +1.8 | **no** | exit 0; R@5 -161 questions | exit=0; R@5 -22 to -2 questions |
| `w-06` | +2.6 | +1.4 | **no** | exit 0; R@5 -187 questions | exit=0; R@5 -33 to -6 questions |
| `maxmin-03` | +0.3 | +0.9 | **no** | exit 0; R@5 -212 questions | exit=0; R@5 -35 to -8 questions |
| `rrf-60+cut-05` | +0.3 | -0.5 | **no** | exit 0; R@5 -161 questions | exit=0; R@5 -22 to -2 questions |
| `w-06+cut-05` | +2.4 | -0.6 | **no** | exit 0; R@5 -187 questions | exit=0; R@5 -33 to -6 questions |
| `maxmin-03+cut-05` | +0.1 | -1.4 | **no** | exit 0; R@5 -211 questions | exit=0; R@5 -35 to -8 questions |

`capsa eval compare <vector> <arm> --split docs/eval/splits/locomo.json --gate docs/eval/gates/<arm>.json` on the
eleven LoCoMo sets: 66 exit codes of 0 — a drop written negative is a gain. The gate files are those of commit
`cea571d` (2026-12-05, 22:21 UTC, before the first run at 22:38); each run recorded their SHA-256 and `compare`
refused nothing.

### The verdict

**No arm wins.** No arm is +2 points nDCG@10 above the vector leg on both BEIR sets: NFCorpus is where every one
falls short, its best gain being `rrf-60`'s +1,8. `w-06` is the closest — +2,6 on SciFact, over the line, and +1,4
on NFCorpus, 0,6 under it. The cut costs nDCG@10 and not R@5: on NFCorpus the three cut arms are 0,5 to 1,4
points under the vector leg and 2,0 to 2,3 under their own arm without it; on SciFact 0,1 to 0,5 under their own
arm. **The LoCoMo half every arm passes, and by far:** on pooled LoCoMo's holdout the six arms find R@5 for
161 to 212 more questions of 1 231 than the vector leg (at most one allowed to drop), no gate file is refused on
any conversation, and every arm is above the vector leg on every conversation and in every category.

**The RRF question is closed a third time, with the public sets.** xerj's RRF at k = 60 measured 0,6993 on SciFact
and 0,3448 on NFCorpus against capsa's vector arm at 0,671 and 0,325 — their measurement, their chunks. On capsa's
chunks, at the same k, it is 0,681 and 0,340: ahead of capsa's own vector leg by 0,8 and 1,8 points, 1,8 and 0,5
under their figures, and under the gate on both sets. The largest lead any fusion has over the vector leg on either
set is `w-06`'s +2,6 on SciFact — where it lands on 0,6993, the figure quoted for xerj's RRF, by coincidence of
two forms.

A fusion of the two legs is ahead of the vector leg on R@5 everywhere — six arms, thirteen sets — and, uncut, on
nDCG@10 on both public sets; under the gate everywhere. **The arms stay in the runner and nothing in the search
changes.**

### The cut (`cut-05`)

The cut against its own arm without it: R@5 in questions, exact, by `capsa eval compare` (a positive number is a
question lost); the bytes are the two documents' `answer.bytes`.

| set | arm | questions | R@5 lost to the cut (all) | lost on the holdout | hits | bytes uncut → cut | bytes taken |
|---|---|---|---|---|---|---|---|
| scifact | `rrf-60+cut-05` | 300 | 0 | 0 | 9.5 | 97328 → 11373 | 88 % |
| scifact | `w-06+cut-05` | 300 | 0 | 0 | 9.2 | 97328 → 10874 | 89 % |
| scifact | `maxmin-03+cut-05` | 300 | 0 | 0 | 8.7 | 97328 → 10390 | 89 % |
| nfcorpus | `rrf-60+cut-05` | 323 | 1 | 0 | 8.9 | 75559 → 9490 | 87 % |
| nfcorpus | `w-06+cut-05` | 323 | 0 | 0 | 9 | 75559 → 9389 | 88 % |
| nfcorpus | `maxmin-03+cut-05` | 323 | 2 | 1 | 8.2 | 75559 → 8996 | 88 % |
| locomo | `rrf-60+cut-05` | 1535 | 0 | 0 | 9.9 | 90871 → 12491 | 86 % |
| locomo | `w-06+cut-05` | 1535 | 0 | 0 | 9.6 | 90871 → 11955 | 87 % |
| locomo | `maxmin-03+cut-05` | 1535 | 1 | 1 | 8.6 | 90871 → 10985 | 88 % |
| conv-26 | `rrf-60+cut-05` | 150 | 0 | 0 | 10 | 71640 → 12310 | 83 % |
| conv-26 | `w-06+cut-05` | 150 | 0 | 0 | 8.9 | 71640 → 10790 | 85 % |
| conv-26 | `maxmin-03+cut-05` | 150 | 1 | 0 | 6.2 | 71640 → 7822 | 89 % |
| conv-30 | `rrf-60+cut-05` | 81 | 0 | 0 | 10 | 53493 → 12650 | 76 % |
| conv-30 | `w-06+cut-05` | 81 | 0 | 0 | 9.3 | 53493 → 11357 | 79 % |
| conv-30 | `maxmin-03+cut-05` | 81 | 0 | 0 | 6.8 | 53493 → 8700 | 84 % |
| conv-41 | `rrf-60+cut-05` | 152 | 0 | 0 | 10 | 83817 → 12926 | 85 % |
| conv-41 | `w-06+cut-05` | 152 | 0 | 0 | 9.2 | 83817 → 11869 | 86 % |
| conv-41 | `maxmin-03+cut-05` | 152 | 1 | 1 | 6.8 | 83817 → 8869 | 89 % |
| conv-42 | `rrf-60+cut-05` | 199 | 0 | 0 | 10 | 77453 → 12562 | 84 % |
| conv-42 | `w-06+cut-05` | 199 | 0 | 0 | 9.5 | 77453 → 11807 | 85 % |
| conv-42 | `maxmin-03+cut-05` | 199 | 1 | 0 | 7.7 | 77453 → 9616 | 88 % |
| conv-43 | `rrf-60+cut-05` | 178 | 0 | 0 | 10 | 81432 → 12713 | 84 % |
| conv-43 | `w-06+cut-05` | 178 | 0 | 0 | 8.4 | 81432 → 10525 | 87 % |
| conv-43 | `maxmin-03+cut-05` | 178 | 0 | 0 | 6.3 | 81432 → 8228 | 90 % |
| conv-44 | `rrf-60+cut-05` | 123 | 0 | 0 | 10 | 82243 → 12716 | 85 % |
| conv-44 | `w-06+cut-05` | 123 | 0 | 0 | 9 | 82243 → 11329 | 86 % |
| conv-44 | `maxmin-03+cut-05` | 123 | 0 | 0 | 7.9 | 82243 → 10031 | 88 % |
| conv-47 | `rrf-60+cut-05` | 149 | 0 | 0 | 10 | 78133 → 11943 | 85 % |
| conv-47 | `w-06+cut-05` | 149 | 0 | 0 | 8.7 | 78133 → 10247 | 87 % |
| conv-47 | `maxmin-03+cut-05` | 149 | 0 | 0 | 6.7 | 78133 → 8226 | 89 % |
| conv-48 | `rrf-60+cut-05` | 191 | 0 | 0 | 10 | 78950 → 12767 | 84 % |
| conv-48 | `w-06+cut-05` | 191 | 0 | 0 | 9.4 | 78950 → 11946 | 85 % |
| conv-48 | `maxmin-03+cut-05` | 191 | 0 | 0 | 7.7 | 78950 → 9998 | 87 % |
| conv-49 | `rrf-60+cut-05` | 156 | 0 | 0 | 10 | 71601 → 12566 | 82 % |
| conv-49 | `w-06+cut-05` | 156 | 0 | 0 | 9.3 | 71601 → 11462 | 84 % |
| conv-49 | `maxmin-03+cut-05` | 156 | 1 | 0 | 7.4 | 71601 → 9445 | 87 % |
| conv-50 | `rrf-60+cut-05` | 156 | 0 | 0 | 10 | 78589 → 12669 | 84 % |
| conv-50 | `w-06+cut-05` | 156 | 0 | 0 | 9.6 | 78589 → 11898 | 85 % |
| conv-50 | `maxmin-03+cut-05` | 156 | 0 | 0 | 7.7 | 78589 → 9814 | 88 % |

- **`rrf-60+cut-05` and `w-06+cut-05` are candidates**: at most one question of R@5 lost on any set and none on any
  holdout, for 76–89 % of the bytes against the 30 % the gate asks. `maxmin-03+cut-05` is within one question on
  the holdout of every set and loses two on the whole of NFCorpus's `test`: a candidate on the gate's column — the
  holdout, as every gate of the split — with that said.
- **On `rrf-60` the cut is a truncation.** The cut kept all ten hits on every set: RRF's scores lie close together
  — the best a fusion gives is a hit of both legs at rank 1 (2 ÷ 61), and a hit of one leg at rank 1 is exactly
  half of it, which the cut keeps. What it takes from a long list is what a top-ten answer drops anyway.
- **What «the bytes» measures.** The gate's share is against the arm without the cut, whose answer is the union of
  two legs of fifty: 47–85 hits, 53–97 KB a question. Against the vector leg's own answer of fifty hits (the
  runner's default) the cut arms take 76–87 %; against an answer of the arm's first ten hits they take 0–38 % of
  the hits (10 → 6,2–10). The cut is a saving on a long answer and a small one on a short.

So the cut stays a candidate, on an arm yet to be chosen since none won. **Not measured:** the cut on one leg alone
(the vector leg's own answer at half its best) — `--arm` fuses two legs — and the cut on the answer
`memory_search` gives: eight chunks by default (1 to 50), where the runner asks fifty of a leg.

### Needed: the owner's word

Nothing is asked for the search: no arm won the gate, and a new default stays his by the rule of P1a. For a next
step:

- **`fusion-abs`** waits for `internal/store` to export a query's BM25 bound — Σ idf × (k1 + 1) over the engine's
  terms — as `Options.BM25Max`; it is the one arm of the four without a figure.
- **The cut on one leg** is the question the cut's figures leave open; it is a small arm to add beside these.
- **`w-06` is 0,6 points under the gate on NFCorpus.** A gate is never edited after its run; another threshold is
  another gate, under its own name — the owner's to write.

## The default model, 2026-12-06

The owner's word of 2026-12-06 ([#165](https://github.com/svetlovtech/capsa/issues/165)) asked for a hybrid search on
capsa's own data. The first measurement answers it on a model nobody ships — MiniLM, the public table's — and never
on the benchmark corpus: 898 concepts, 5,758 chunks, 75 questions, 70 answerable. This section asks the same
question on **the default model** — `perplexity/pplx-embed-v2-context-0.6b`, 1024 wide, recipe `v2` — on three
corpora: the benchmark corpus, which was never in a fusion run; SciFact and NFCorpus, `test`; LoCoMo pooled and
its ten conversations. **Is a fusion ahead of each leg alone, and by the gate?** The arms, the legs and the recipe
are the page's, unchanged: one chain, one `capsa eval run` a stage, every arm of a set asked in one process, the
two legs with `SkipRerank`, the embeddings through OpenRouter, the reranker off, one in-memory server of the pinned
image a set.

### The gate, written before the run

The three lines above stand as they were written. A fourth is added for the benchmark corpus, which no split
divides — every figure of it is read on the whole set — and committed here before its run:

4. **On the benchmark corpus an arm stays** when it is not below the vector leg at R@5 by more than **one question
   of 70**, nor at R@1 by more than **two**. The paired counts are read at both cuts — the vector leg alone, both,
   the arm alone — and MRR@10 with its interval. The line does not make a fusion a default: with line 1 it says
   whether a fusion is ahead of both legs where the first measurement never looked.

`[hy1-rrf-60](gates/hy1-rrf-60.json)` · `[hy1-rrf-60+cut-05](gates/hy1-rrf-60+cut-05.json)` ·
`[hy1-w-06](gates/hy1-w-06.json)` · `[hy1-w-06+cut-05](gates/hy1-w-06+cut-05.json)` ·
`[hy1-maxmin-03](gates/hy1-maxmin-03.json)` · `[hy1-maxmin-03+cut-05](gates/hy1-maxmin-03+cut-05.json)`

A gate file judges one metric on a holdout's column ([capsa-eval.md](capsa-eval.md)), and this set has no split: the
runs record the files' SHA-256, the R@5 half is `capsa eval compare` over all 70 at the file's threshold, and the
R@1 half is read from its paired counts. `fusion-abs` has no gate file and no run here: `Options.BM25Max` is not
exported on `main`.


### The benchmark corpus — the first set measured

Measured 2026-12-06, 22:49 → 22:57 UTC on the tree `cc15afa`: one in-memory server, the import in the vector run (898
concepts, 5,758 chunks embedded, none failed or pending), the embeddings through OpenRouter at **0,035 USD** for the set. The
two legs reproduce the published figures **to the decimal**: the vector leg is `models.md` §7's row of 1024 (58,6 / 78,6 /
84,3 / 92,9, MRR@10 0,701), the word leg X1's (30,0 / 50,0 / 58,6 / 67,1, 0,419). Questions are the 70 answerable, read on
the whole set. The paired counts are `capsa eval compare`'s, **the vector leg alone · both · the arm alone**; the interval is a
paired bootstrap of the difference over the questions (10 000 resamples, seed 42); Δ is in points of R@5 against each leg.

| arm | R@1 | R@3 | R@5 | R@10 | MRR@10 | R@1 paired | R@5 paired | Δ R@5 vs vectors | Δ R@5 vs words | Δ MRR@10 vs vectors [95 %] | Δ MRR@10 vs words [95 %] | hits | bytes | the fourth line |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| `vector` | 58.6 | 78.6 | 84.3 | 92.9 | 0.701 | — | — | — | +25.7 | — | +0.282 [+0.164, +0.399] | 50 | 58052 | — |
| `fts` | 30.0 | 50.0 | 58.6 | 67.1 | 0.419 | — | — | -25.7 | — | -0.282 [-0.398, -0.164] | — | 50 | 60765 | — |
| `rrf-60` | 40.0 | 71.4 | 78.6 | 88.6 | 0.566 | 16 · 25 · 3 | 8 · 51 · 4 | -5.7 | +20.0 | -0.136 [-0.220, -0.055] | +0.147 [+0.076, +0.219] | 86.9 | 103245 | **no**: R@5 -4, R@1 -13 |
| `w-06` | 44.3 | 72.9 | 77.1 | 88.6 | 0.604 | 15 · 26 · 5 | 8 · 51 · 3 | -7.1 | +18.6 | -0.098 [-0.186, -0.010] | +0.185 [+0.116, +0.256] | 86.9 | 103245 | **no**: R@5 -5, R@1 -10 |
| `maxmin-03` | 37.1 | 60.0 | 70.0 | 75.7 | 0.497 | 24 · 17 · 9 | 13 · 46 · 3 | -14.3 | +11.4 | -0.204 [-0.318, -0.089] | +0.078 [+0.043, +0.117] | 86.9 | 103245 | **no**: R@5 -10, R@1 -15 |
| `rrf-60+cut-05` | 40.0 | 71.4 | 78.6 | 80.0 | 0.556 | 16 · 25 · 3 | 8 · 51 · 4 | -5.7 | +20.0 | -0.145 [-0.232, -0.062] | +0.137 [+0.067, +0.210] | 9.4 | 10883 | **no**: R@5 -4, R@1 -13 |
| `w-06+cut-05` | 44.3 | 72.9 | 77.1 | 84.3 | 0.599 | 15 · 26 · 5 | 8 · 51 · 3 | -7.1 | +18.6 | -0.103 [-0.192, -0.013] | +0.180 [+0.111, +0.252] | 9.6 | 10852 | **no**: R@5 -5, R@1 -10 |
| `maxmin-03+cut-05` | 37.1 | 60.0 | 70.0 | 75.7 | 0.497 | 24 · 17 · 9 | 13 · 46 · 3 | -14.3 | +11.4 | -0.204 [-0.318, -0.089] | +0.078 [+0.043, +0.117] | 9.5 | 11168 | **no**: R@5 -10, R@1 -15 |

**On the benchmark corpus no fusion is ahead of the vector leg: all six fail the fourth line.** Every arm is 5,7 to 14,3
points of R@5 under it — four to ten questions of 70 where one is allowed — and ten to fifteen questions under at R@1 where
two are; every interval of MRR@10 against the vector leg lies below zero. They are ahead of the word leg everywhere, but the
word leg is 25,7 points under the vector one: the fusion lands between the two legs and nearer the words. `rrf-60` is the
least behind at R@5 (one question over `w-06`), `w-06` at R@1 and MRR@10; `maxmin-03` is the most behind at every cut. The
cut changes nothing at R@1 and R@5 and costs MRR@10: the first five are its own arm's.
