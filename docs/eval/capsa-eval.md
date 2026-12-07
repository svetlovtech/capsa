# `capsa eval`: measured through the product, in one command

Written 2026-12-05 (the port's steps P10b and P10c). `capsa eval` asks a question set of
the search and scores the answers by the definitions of
[recompute_agentops.py](../../scripts/recompute_agentops.py) — the script stays the reference. It replaces
the hand-assembled measurements behind [helixdb.md](helixdb.md): one command, one document
per arm, one comparison.

```
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector|fts [--rerank MODEL|none] [--arm ARM[,ARM…]] [--no-import] [-o DIR] [--raw PATH] [--split FILE.json] [--gate FILE[,FILE…]]
capsa eval score --questions SET.json HITS.json [-o FILE.json] [--split FILE.json]
capsa eval compare BEFORE.json [AFTER.json] [--json] [--max-drop-r5 N | --split FILE.json [--gate FILE.json]]
```

A question set is a JSON list of `{id, question, category, gold}`. It references private
documents, so it is passed by path and never written to the tree.

## `run` — one arm

1. **The import.** The corpus directory is imported under `--slug` (the default is
   `eval-<the directory's name>`), with `--wrap` on: the plain markdown becomes concepts, as
   `capsa import --wrap` does. A failed import leaves what it wrote and the error says how far
   it came. `--no-import` asks the questions of what is stored already: `--corpus` is optional
   there and `--slug` names the bundle — without a directory there is no default name — and the
   document's `corpus.files` is 0, nothing being scanned. **`--corpus` is the
   directory the question set was made against**: a gold file is matched as the tool spells a
   concept of that directory (its path under it, no bundle, no `.md`), so a directory above it
   gives every concept a leading folder — no gold is found and every arm scores 0, at the
   import's cost. That is how the first real run went (2026-12-05, 11:11 UTC): a correct
   import of 898 concepts and four arms at 0.
2. **The indexing step.** The chunks left pending are embedded, as `capsa import` does.
3. **The questions.** One `Search` a question, in process — no server, no token: the call
   `memory_search` makes, no bundle named, `limit` 50 (`-l`, 1 to 50).
   `TestRunAsksWhatMemorySearchAnswers` pins that the order is the MCP handler's own.
4. **The score.** File-level R@1, R@3, R@5, R@10, MRR@10 and R@5 by category: a hit is a gold
   file among the first *k* distinct files in answer order; MRR@10 counts the ranks 1 to 10
   over the answerable questions; a negative question is left out of the recall and counted
   when its answer returned anything. Rounded as Python rounds.

`--mode vector` asks the configured embeddings model and needs an endpoint; `--mode fts` asks
the words, with the service running as a server with none — the pass costs nothing.
`--rerank MODEL` names the reranker of the run's process only, on `CAPSA_RERANK_BASE_URL`
(`none`: no reranker; unset: as configured); a provider failing mid-run is the product's
fallback, and `arm.modes` records it. The command sets no other knob. `--arm NAME[+cut-05]` asks the two legs
of one question and ranks their chunks by a fusion with no model in it ([arms_fusion.md](arms_fusion.md)): it
goes with the vectors' door, takes no `--rerank` model, and records `arm.fusion` and `answer` — the mean hits
and bytes of an answer. `--arm` takes a list apart by commas: every arm is asked in one process — a question's
vector is made once — the import is the first arm's alone, each arm is written under `-o`'s directory of its
name, and `--gate` takes as many files as arms.

`--baseline no-memory|full-context` asks one of the two arms beside the product's — the baselines
([locomo.md](locomo.md), "The two baselines"). A baseline asks no search, so it takes no `--mode`, `--limit`,
`--rerank` model or `--arm`. **No memory** is the question and nothing else: no corpus, no server, every answer
empty, every rank 0. **The full context** reads the stored bundle once and takes its concepts longest first until
the window is full — the first that does not fit ends it; `--context-tokens N` is the window, the answering
model's own (the command looks no model's up), and the run is refused without it. The window is filled by an
estimate — a text's bytes over four, `window.estimated_tokens`, never a model's count: the tokens an answer costs
are the model's own usage, which the harness records. The document's `baseline` says what the window holds
(`concepts` of the corpus's `of`, its `bytes`) and which questions it serves: `fits`, the share of the answerable
questions with a gold concept in the window; `fits_all`, with every gold concept of the question in it; by
category. The scorer's figures are computed on the same answer as on any arm's — for the full context, on the
window's order. **The quality of an answer is not measured here**: a judge is a generative model, and it is the
harness's to call ([`scripts/locomo.py`](../../scripts/locomo.py)); capsa calls none, on this path as on every other.
Both arms are off by default: a run without `--baseline` is the product's.

## The JSON (schema 1)

`<UTC time>-<mode>.json` and `last.json` under `--out`. **Aggregates and ids only** — no
question, no path, no chunk text (`TestReportCarriesNoPrivateMaterial`):

- `arm`: the mode, the reranker, the limit, `modes`, and the configuration as `capsa config
  show` prints it (a secret as `set`); `binary`: the version and the commit of the build.
- `corpus` and `import`: the slug, the files and the concepts; whether the import ran, its
  wall (the indexing step included), what it created, updated and left unchanged, the chunks
  pending, embedded and failed. A fresh bundle's `import.pending_chunks` is all of its chunks.
- `answerable`, `negative`, `metrics`, `by_category` and **`rank`: the rank of the gold of
  every answerable question, by id** — what two arms are compared on.
- `gate`, with `--gate FILE`: the gate file the run was run under — its SHA-256, read before the import, the
  file's base name and the gate as it was then ([below](#the-gate-is-written-before-the-run)).
- `search_p50_ms`, `search_p95_ms`, `search_n`: the service call's wall. It carries the wait
  of an awaited write ([helixdb.md](helixdb.md), "The cost of one call"): not a search's own cost.

The answers themselves are written only with `--raw PATH`: the hit lists in the runner's
shape, mode 0600.

## `score` and `compare`

`score` scores a kept answer in the runner's shape — what `--raw` writes, or an older
runner's file — into the same document; one reader takes a run and a kept answer.

`compare BEFORE.json [AFTER.json]` sets one scored document against another; `AFTER`
defaults to `last.json` beside `BEFORE`. From the two files' ranks it prints:

- every metric with its difference, and R@5 by category;
- **the paired counts** at R@1, R@5 and R@10: the questions within the cut in both documents,
  in the before one alone, in the after one alone — two arms with one R@5 may share few;
- the questions whose rank changed, and **the drop** in questions: at R@5 the questions that
  left the first five; at MRR@10 the reciprocal rank lost (a question at rank 1 lost is one).

**The gate:** the exit code is 1 when R@5 or MRR@10 dropped by more than `--max-drop-r5 N`
questions — **1 by default**, the noise of a second import (a second embedding pass moves one
or two questions); 0 for a gate on one import. `--json` is the comparison as one document.
Two documents that scored different answerable questions are refused. Both commands read
files alone: no server, no configuration.

## The split — dev and holdout (written 2026-12-05)

Every public number of capsa was measured on the whole question set, and every recipe was chosen
after looking at it. The files under [splits/](../../eval/splits/) say, before any run, which column a question
is in — 20 % dev, the rest holdout, stratified over the category and, on LoCoMo, the conversation:

| file | the set | dev | holdout | answerable, dev · holdout |
|---|---|---|---|---|
| [locomo.json](../../eval/splits/locomo.json) | the 1,981 questions `scripts/locomo.py` makes (1,535 answerable, 446 negatives; ten conversations) | 393 | 1,588 | 304 · 1,231 |
| [nfcorpus.json](../../eval/splits/nfcorpus.json) | NFCorpus, 323 test questions | 65 | 258 | 65 · 258 |
| [scifact.json](../../eval/splits/scifact.json) | SciFact, 300 test questions | 60 | 240 | 60 · 240 |

- The per-conversation and the pooled LoCoMo measurement ask the same questions: one split is theirs.
- Neither BEIR set is too small for both columns, and the holdout's resolution is said: one
  answerable question is 0.08 points of R@5 on LoCoMo, 0.4 on NFCorpus and on SciFact — a move under
  that is not a move.
- A file holds **ids only** — never a question's text — and the seed, 42. Within a stratum the first
  round(0.2 · n) of its n questions, in an order keyed by the seed and the id, are dev; the rest are
  holdout. The maker is [`scripts/eval_split.py`](../../scripts/eval_split.py): it reads what the
  question sets' own makers wrote and changes neither; a file is made once and committed, and another
  seed goes under `--out` — never over a committed one. [`scripts/test_eval_split.py`](../../scripts/test_eval_split.py)
  holds the maker's rules and the committed files (each set's size and dev count).

**The columns.** `run` and `score` take `--split FILE`: the document then carries `split` — `dev`,
`holdout` and `all`, each `answerable` with R@1, R@3, R@5, R@10 and MRR@10, and the split's set and seed.
The columns are read from the ranks alone, so a kept document is split without its answers; the whole
set's figures stay the document's own, as its `metrics` record them — they are what the published tables
show. A negative has no rank and is counted in no column: `negative` and `negative_returned` stay figures
of the whole set, and so does R@5 by category — a rank says no category. A question in neither column of the
split (another set, or the set as another maker made it) and a document split as another set are refused.

**The gate is on the holdout.** `compare BEFORE.json AFTER.json --split FILE` gates on the holdout's
questions: the paired counts, the ranks changed and the drop are the holdout's, and the exit code is their
verdict; the whole set's comparison is printed above them without one. A question that left the first
five is the gate's when it is a holdout question, and nothing to it when it is a dev one.

**The gate is written before the run.** A threshold on the command line is chosen when the result is known;
a gate file is written before the first question is asked, and the run records it:

```json
{"schema":1,"name":"rerank-3-lite over the vectors","set":"locomo","metric":"R@5",
 "arm":"vector+mongodb/rerank-3-lite","max_drop_questions":0,
 "decision":"a pass: the arm is proposed as the default of the best preset; a fail: the verdict is published as measured and the arm stays opt-in"}
```

- `set` is the question set — the split file's; `metric` is the one judged, `R@5` or `MRR@10`; `arm` is the arm
  judged, as a run's JSON names it: the door asked and, when a reranker ordered the answers, `+` and the reranker
  (`fts`, `vector`, `vector+mongodb/rerank-3-lite`).
- `max_drop_questions` is the most the arm may drop of its metric against the before-document **over the
  holdout**, in questions — a question at rank 1 lost is one of MRR@10.
- `decision` is what is done with either verdict, written before the run; the comparison prints it after its own.
- A gate file lives under `docs/eval/gates/` and is committed before the run it judges: it names a set, an arm
  and a decision — never a question. A step that measures writes its gate first, and a gate is never edited
  after its run: another threshold is another gate, under its own name.

`capsa eval run … --gate FILE` records the file's SHA-256 (`gate.sha256`), read before the import, with the gate as
it was then. `capsa eval compare BEFORE.json AFTER.json --split FILE --gate FILE` refuses an after-document that
was run under another content of the file — or under none —, one that is another arm than the gate's, and a gate
written for another set than the split's; then the file's threshold, on its metric, over the holdout is the exit
code (1: the gate is failed). `--gate` needs `--split` and takes no `--max-drop-r5`: a threshold is written in
one place. A kept document scored by `score` carries no gate: a gate judges a run of `capsa eval run`.

## What a number is worth

- An arm is compared with the arm measured beside it, in one run. The paired counts need both
  files' ranks: a kept aggregate has none.
- The scorer in Go gave X1's three rows on X1's three kept answers, rank for rank on 70 of 70
  (`TestX1KeptAnswers`, 2026-12-05): vectors 80.0 % R@5 / MRR@10 0.641, with `rerank-3-lite`
  90.0 % / 0.761, the word search 58.6 % / 0.419. Those answers are private and were lost the
  same day with the reboot of the host — the test skips without them; the rows stand in
  [helixdb.md](helixdb.md), measured over `/mcp`.
- The in-process run reads the service's answer; over a transport the byte budget can drop
  hits from an answer whose metadata alone exceeds it.
- The README's «Quality and cost» quotes the reports under `docs/eval/`, and the tree keeps no
  JSON of a run: a report is what a public number rests on. `TestReadmeQuotesTheEvalReports`
  (`cmd/capsa/eval_test.go`) reads each quoted figure in the README and in its report, as each
  writes it — a decimal rounded as the README prints it — and fails on one changed on a side
  alone. [`scripts/readme_figures.py`](../../scripts/readme_figures.py) is the census: every
  figure of the section with the reports that carry it (seven are read; a price and a date are
  not a report's to hold), and exit 1 on one none does. A figure the README holds is the
  report's: the first census found one it was not — HelixDB's peak of 830.6 MiB, written 830.

X1's configuration, to reproduce it: an in-memory server of HelixDB v0.0.21, the 899 files
with `--wrap` (898 concepts, 5,758 chunks, 534 edges), `Qwen/Qwen3-Embedding-8B` of 1024
dimensions through OpenRouter, 75 questions (70 answerable, 5 negative) —
`capsa eval run --corpus <the files> --questions <the set> --slug agentops-okf-eval --mode vector`,
then `--no-import` for the other arms.

## The first real run (2026-12-05) — the example

That configuration, once: a fresh import into an in-memory server, the arms in sequence on the same
server, the binary built of `e4123dc`. The vector arm's `last.json`, its aggregates — `rank`, the
configuration and the answers are left out here; the file carries the first two:

```json
{"schema":1,"at":"2026-12-05T11:47:57.08506572Z",
 "arm":{"mode":"vector","reranker":null,"limit":50,"modes":{"vector":75},"configuration":{"…":"as capsa config show prints it"}},
 "binary":{"version":"dev","commit":"e4123dc612b51e7810de6d285221fe130f1f9717"},
 "corpus":{"slug":"agentops-okf-eval","files":898,"concepts":898,"pending_chunks":0},
 "import":{"ran":true,"wall_s":440.8,"concepts":898,"created":898,"updated":0,"unchanged":0,"pending_chunks":5758,"embedded":5758,"failed":0},
 "answerable":70,"negative":5,
 "metrics":{"R@1":51.4,"R@3":72.9,"R@5":80,"R@10":85.7,"MRR@10":0.637,"negative_returned":5},
 "by_category":[{"category":"exact","R@5":66.7,"n":15},{"category":"morph","R@5":73.3,"n":15},
                {"category":"paraphrase","R@5":86.7,"n":15},{"category":"xling","R@5":80,"n":10},
                {"category":"multi","R@5":100,"n":10},{"category":"current","R@5":80,"n":5}],
 "rank":{"<question id>":"the rank of its gold — 70 entries"},
 "search_p50_ms":1521.7,"search_p95_ms":8168.4,"search_n":75}
```

The four arms of that chain — `fts` and the reranked arm with `--no-import` — and X1's rows beside
them: **another day, measured over `/mcp` by a runner that is gone**, so nothing is paired with them.

| arm — one run, one server | R@1 | R@3 | R@5 | R@10 | MRR@10 | the 75 questions | X1 ([helixdb.md](helixdb.md)) |
|---|---|---|---|---|---|---|---|
| vectors — `--mode vector`, with the import | 51.4 | 72.9 | **80.0** | 85.7 | 0.637 | 176 s | 51.4 / 74.3 / **80.0** / 85.7, 0.641 |
| `--mode fts` | 30.0 | 50.0 | **58.6** | 67.1 | 0.419 | 17 s | 30.0 / 50.0 / **58.6** / 67.1, 0.419 |
| `--rerank mongodb/rerank-3-lite` | 62.9 | 87.1 | **88.6** | 88.6 | 0.746 | 161 s | 64.3 / 88.6 / **90.0** / 90.0, 0.761 |
| the vectors again, `--no-import` | 51.4 | 72.9 | **80.0** | 85.7 | 0.636 | 100 s | — |

R@5 by category (n = 15, 15, 15, 10, 10, 5): the vectors 10 / 11 / 13 / 8 / 10 / 4 and the words
7 / 9 / 12 / 2 / 8 / 3 are X1's hits; `rerank-3-lite` finds 11 / 14 / 14 / **9** / 10 / 4 against
X1's 11 / 14 / 14 / 10 / 10 / 4. The negatives returned something in every arm, 5 of 5.

**The decision the run was made for:** the vector arm finds 56 of 70 within the first five, as X1's
did, and its MRR@10 is 0.637 against 0.641 — within one question and within 0.02. The command's
search path is the tool's own; from here a number is measured with `capsa eval`.

`compare` on what the chain wrote, the vectors as the before: the paired counts at R@1, R@5 and
R@10 (both · only before · only after), the ranks changed and the gate's verdict.

| after | R@1 | R@5 | R@10 | ranks changed | the gate |
|---|---|---|---|---|---|
| `rerank-3-lite` | 28 · 8 · 16 | 56 · 0 · 6 | 59 · 1 · 3 | 32 of 70 | no regression — R@5 −6 questions, MRR@10 −7.635: a gain |
| `--mode fts` | 12 · 24 · 9 | 39 · 17 · 2 | 45 · 15 · 2 | 51 of 70 | **exit 1**: R@5 dropped 15 questions, MRR@10 15.277 |
| the vectors again, `--max-drop-r5 0` | 36 · 0 · 0 | 56 · 0 · 0 | 60 · 0 · 0 | 4 of 70 | **exit 1**: R@5 0 questions, MRR@10 0.086 — the noise of a second pass, which the default 1 lets pass |

`score` on the vector arm's `--raw` answers gives the document its `last.json` holds: at 0 allowed
the two compare equal, 0 ranks changed. The walls above are a shared host's — other steps were
building on it during the chain — and are not a latency measurement.
