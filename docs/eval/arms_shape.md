# The shape of the answer: a cap per source, all against any, keywords one by one

Written 2026-12-06, before the first run: the gate and the recipe are fixed here and **the figures are not in
yet** — [Results](#results) is filled by the run and names it. The arms are `capsa eval run --arm
cap-2|all|kw-min` ([`internal/eval/arms_shape.go`](../../internal/eval/arms_shape.go)); **nothing in the search
or the schema changes** — a parameter of `memory_search` (a cap, a `match_mode`) is a change of its schema and its
bytes, the owner's to give.

## The question

Three shapes of an answer cost no model: a cap on how many hits one folder may take, the query's terms ANDed, and
a query read as separate keywords. Does any of them find more on capsa's chunks — or only make an answer shorter at
the same recall? The forms are competitors' — agentmemory's «up to 3 observations per session, then backfills»
(claimed, not measured), engram's `match_mode: all / any` (FTS5 AND by default; capsa's terms are always ORed,
`docs/design.md` §3) and codebase-memory-mcp's keywords one by one, a chunk's score the minimum cosine over them
(the author's own warning: a word the model does not know drags every chunk down). The ideas, never a line.

## The arms

| arm | the door it rides | what it does |
|---|---|---|
| `cap-2` | the vectors, `--rerank none` | a hit is taken in the leg's order while its **folder** — the path without its last segment — has fewer than two hits taken; the rest follow in score order until the limit (the backfill). The answer holds the leg's own hits, reordered: nothing is dropped. |
| `all` | the words, `--mode fts` or beside the vectors | of the word leg's answer, the chunks whose text carries **every term of the query** — cut as the engine's tokeniser cuts them (`termsOf`, held against the engine by a test of the PPR arms), in the leg's order. When no chunk carries all, the answer is the `any` list and the run counts the fallback. |
| `kw-min` | the vectors, `--rerank none` | the query is split on whitespace; every keyword is one vector search of the product by itself (`limit` as the run's), and a chunk's score is the **minimum** of the leg's cosines over the keywords that returned it — a chunk no keyword returned is no candidate; a chunk some did is scored 0 and follows, the most keywords first, a tie in the order of first appearance. A keyword the provider cannot embed is counted (`failed`), never dropped in silence: the minimum is over the keywords embedded. |

The control of `cap-2` and `kw-min` is **the vector leg** — `vector --rerank none`, one embedding of the whole
query — and of `all` **the word leg**, both asked in the same process, so a second import's noise is not read as
a move. The arms take no `+cut-05`.

## The corpora, the figures and the recipe

**LoCoMo pooled** — by category, multi-hop first — **SciFact** and **NFCorpus `test`** ([public_benchmark.md](public_benchmark.md),
[locomo.md](locomo.md)); the columns are the committed split's, dev and holdout ([capsa-eval.md](capsa-eval.md),
"The split"). nDCG@10 and R@5 for every arm, the run's JSON carrying `ndcg10` as for every arm.

- **`cap-2`:** the share of answers whose first five hold two or more folders, against the vector leg's —
  `shape.folders2_top5` in every run's JSON, over the answers that are not empty.
- **`all`:** R@5 and the mean number of hits on the questions of **two and three rare words**. A question's rare
  words are read from its own word leg's answer, no document frequency being readable through the product: the
  two (the three) terms of its query that the fewest of the fifty candidates carry — among the ones a candidate
  carries: a term none carries is no word of the answer —, ties in the query's order.
  Each question is then asked once more as those two words apart and once more as three, of the word leg and of
  `all` — four word searches a question, no model — and the gold is the question's own. The run's JSON counts
  the questions (`shape.all.rare2.questions`, `rare3`) and the hits; **their text is never written**: aggregates
  alone, as everywhere in a run's JSON. The fallbacks are counted (`fallback`).
- **`kw-min`:** multi-hop R@5 against the vector leg's, pooled and per category; the keywords asked, embedded and
  failed are in the run's JSON (`shape.kw_min`) — one embedding a keyword at its first ask, the provider's query
  cache answering the rest; the cost line of the run's report carries them.
- **The model and the serving** are the lane's: MiniLM (384) by text-embeddings-inference, the reranker off, no
  agent; `limit` 50; one in-memory HelixDB a set, the import the first list's alone; `cap-2,kw-min` asked as one list
  under `--mode vector` beside the vector leg, and `all` under `--mode fts` beside the word leg — so its
  document names the arm `fts+all`, as its gate files do. The gate files' hashes are recorded by every run.
- **The gate of an arm that reranks** (the ruling on exact matches, [arms_substr.md](arms_substr.md)): a concept
  whose title or path carries a question's identifier verbatim stays in the first five whatever `cap-2` and
  `kw-min` do. It is measured on the sixty questions built from the private corpus's own identifiers, beside the
  kept answers of the substring arms' run, for the two arms that reorder; `all` only drops chunks and is not
  measured on it.

## The gate — written before the first run

**An arm is a candidate for the product only at ≥ +2 points nDCG@10 on both BEIR sets, or ≥ +2 points R@5 on
LoCoMo multi-hop with BEIR within one question** — each over the holdout against its control of the same run.
**`cap-2` may also stay a candidate as a switch when it leaves R@5 within one question on every set and raises
the share of answers with two or more folders in their first five to ≥ 80 %.**

- The half that is a file's is under [gates/](gates/): `cx5-<arm>-<set>.json` — R@5 on the holdout at most one
  question under the control's, `compare BEFORE AFTER --split FILE --gate FILE` with the control as BEFORE; seven
  files, `cap-2` on the three sets and `all` and `kw-min` on the two BEIR sets. The gain is read from the
  documents' `ndcg10`, as a gate file judges a drop alone ([capsa-eval.md](capsa-eval.md)).
- **«Within one question» of BEIR is R@5's**, the file's metric: nDCG@10 has no question to count. One
  answerable question is 0.4 points of R@5 on NFCorpus and on SciFact, 0.08 on LoCoMo — a move under that is not
  a move.
- **A pass goes under «Needed: the owner's word»**: a parameter of `memory_search` — a cap, a `match_mode` — is
  a change of its schema and its bytes, his to give. Nothing in the search changes on a pass.
- **A fail is published as measured**: the arms stay in the runner and this page says what moved and what did
  not. No threshold is edited after its run: another is another gate, under its own name.

## Results

No figures yet: the gate and the recipe were written before the first run.

## Needed: the owner's word

Empty until a run passes the gate.
