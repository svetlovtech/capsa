# `capsa eval`: measured through the product, in one command

Written 2026-12-05 (the port's steps P10b and P10c). `capsa eval` asks a question set of
the search and scores the answers by the definitions of
[recompute_agentops.py](recompute_agentops.py) — the script stays the reference. It replaces
the hand-assembled measurements behind [helixdb.md](helixdb.md): one command, one document
per arm, one comparison.

```
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector|fts [--rerank MODEL|none] [--no-import] [-o DIR] [--raw PATH]
capsa eval score --questions SET.json HITS.json [-o FILE.json]
capsa eval compare BEFORE.json [AFTER.json] [--json] [--max-drop-r5 N]
```

A question set is a JSON list of `{id, question, category, gold}`. It references private
documents, so it is passed by path and never written to the tree.

## `run` — one arm

1. **The import.** The corpus directory is imported under `--slug` (the default is
   `eval-<the directory's name>`), with `--wrap` on: the plain markdown becomes concepts, as
   `capsa import --wrap` does. A failed import leaves what it wrote and the error says how far
   it came. `--no-import` asks the questions of what is stored already. **`--corpus` is the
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
fallback, and `arm.modes` records it. The command sets no other knob.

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

X1's configuration, to reproduce it: an in-memory server of HelixDB v0.0.21, the 899 files
with `--wrap` (898 concepts, 5,758 chunks, 534 edges), `Qwen/Qwen3-Embedding-8B` of 1024
dimensions through OpenRouter, 75 questions (70 answerable, 5 negative) —
`capsa eval run --corpus <the files> --questions <the set> --slug agentops-okf-eval --mode vector`,
then `--no-import` for the other arms.
