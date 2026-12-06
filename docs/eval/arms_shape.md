# The shape of the answer: a cap per source, all against any, keywords one by one

Written 2026-12-06: the gate and the recipe were fixed here before the first run, and [Results](#results) is what
it measured — **no arm passes the gate**. The arms are `capsa eval run --arm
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

Measured 2026-12-06 through the product, as the recipe above: `capsa eval run --arm …` on the tree of the arms' commit,
MiniLM (384) by text-embeddings-inference, the reranker off, `limit` 50, one in-memory HelixDB a set — SciFact, NFCorpus
and LoCoMo pooled, each with its import, its vector leg, its word leg, `cap-2,kw-min` as one list and `all` under
`--mode fts`. **No arm is a candidate: none gains, `cap-2` and `kw-min` lose, `all` changes nothing.** (NFCorpus's `all`
was measured twice: its first run died, the paragraph says why.)

### Every arm × corpus × split

R@5 and nDCG@10 in points, dev / holdout; the control is the leg the arm rides, asked in the same process. «Under» is
the holdout's R@5 against the control in questions — the half the gate files judge.

| corpus | run | R@5 dev / holdout | nDCG@10 dev / holdout | under | share ≥ 2 folders in the first five |
|---|---|---|---|---|---|
| SciFact (300; 60 / 240) | the vector leg | 80.0 / 73.3 | 70.0 / 66.6 | — | 0.0 % |
| | the word leg | 73.3 / 72.5 | 63.0 / 64.4 | — | 0.0 % |
| | `cap-2` | 80.0 / 73.3 | 70.0 / 66.6 | 0 | 0.0 % |
| | `kw-min` | 18.3 / 19.6 | 17.3 / 15.8 | 129 | 0.0 % |
| | `all` | 73.3 / 72.1 | 63.0 / 64.2 | 1 | 0.0 % |
| NFCorpus (323; 65 / 258) | the vector leg | 61.5 / 64.0 | 30.6 / 32.8 | — | 0.0 % |
| | the word leg | 60.0 / 62.0 | 30.8 / 29.4 | — | 0.0 % |
| | `cap-2` | 61.5 / 64.0 | 30.6 / 32.8 | 0 | 0.0 % |
| | `kw-min` | 47.7 / 41.5 | 23.6 / 19.5 | 58 | 0.0 % |
| | `all` | 58.5 / 62.0 | 30.0 / 28.0 | 0 | 0.0 % |
| LoCoMo pooled (1,535; 304 / 1,231) | the vector leg | 72.0 / 71.4 | 58.0 / 58.7 | — | 24.0 % |
| | the word leg | 82.2 / 85.5 | 73.2 / 74.6 | — | 49.5 % |
| | `cap-2` | 60.9 / 59.8 | 52.6 / 52.7 | 143 | 88.1 % |
| | `kw-min` | 13.5 / 14.9 | 9.5 / 10.6 | no file on LoCoMo | 94.0 % |
| | `all` | 81.2 / 85.0 | 71.9 / 73.8 | no file on LoCoMo | 47.0 % |

Over a whole set, R@5: `cap-2` 74.7 / 63.5 / 60.0 against the vector leg's 74.7 / 63.5 / 71.5 (SciFact / NFCorpus /
LoCoMo); `kw-min` 19.3 / 42.7 / 14.7 against the same leg; `all` 72.3 / 61.3 / 84.2 against the word leg's 72.7 / 61.6 / 84.9.

### `cap-2` — nothing on a flat corpus, a loss where folders mean something

- **SciFact and NFCorpus are flat**: 5,183 and 3,633 files, each in one folder — the corpus's root. No answer ever
  holds two folders (the share 0.0 % on the leg and under the cap) and the cap reorders nothing: the control's figures
  to the decimal, 0 questions under, nDCG@10 unmoved. The BEIR sets cannot speak for or against a cap.
- **LoCoMo**: 272 session files in 10 folders — a conversation's — 19 to 32 files each; and a question's gold lies in
  **one** conversation alone (1,535 of the 1,535 answerable). The cap raises the share of answers whose first five hold
  two or more folders from 24.0 % to 88.1 %, and R@5 falls from 71.5 to 60.0 over the set: on the holdout 71.4 → 59.8,
  **143 questions under** (146 lost and 3 gained at the fifth), R@10 84.6 → 74.7, nDCG@10 58.6 → 52.7. Every category
  loses: multi-hop 74.8 → 61.0, temporal 67.5 → 54.7, open-domain 59.8 → 48.9, single-hop 73.2 → 62.9.
- **Why, on the numbers**: a folder is a conversation there, and the cap is two hits a conversation. The question's
  evidence sits in several sessions of the right one; the leg's first five are mostly that conversation's chunks, the
  cap keeps two and fills the other three from **other** conversations — the share measures variety, not coverage. The
  backfill (the rest in score order) comes after the limit. **The share is the cap's own arithmetic**: five hits at
  two a folder are three folders at least — the 11.9 % left are the answers whose fifty hits all come from one
  conversation. A share can say that a cap diversifies; whether the second folder is the right one, only R@5 says.
- **The gate**: the switch's clause needs R@5 within one question on every set and the share at ≥ 80 %: the share is
  met (88.1 %), R@5 is 142 questions past it. Not a candidate, as a win or as a switch.

### `all` — little to AND, and no gain where there is something

- On the questions as asked, an `all` list exists for **3 of 300** SciFact answers, **152 of the 298** non-empty
  NFCorpus ones and **136 of 1,981** LoCoMo ones: a question carries a term that no chunk of the fifty has. So `all`
  is the `any` list on 99 %, 53 % and 93 % of the questions — and where it acts it costs, never gains: SciFact R@5
  72.7 → 72.3 (the holdout's one question under: 1 lost, 0 gained), nDCG@10 64.2 → 64.0; NFCorpus R@5 61.6 → 61.3
  (the holdout unmoved: 1 lost, 1 gained), nDCG@10 29.7 → 28.4, the answer 36.0 → 27.2 hits a question; LoCoMo R@5
  84.9 → 84.2, nDCG@10 74.3 → 73.4, multi-hop 70.9 → 69.5. On NFCorpus the word leg already answers 298 of 323
  questions: the 25 empty answers are the rest of its fallbacks.
- **The questions of two and three rare words** (asked apart, the gold the question's own; the answerable ones for R@5):

| corpus | rare words | questions | fallback | mean hits, `any` → `all` | R@5, `any` → `all` |
|---|---|---|---|---|---|
| SciFact | two | 300 | 165 | 34.5 → 20.4 | 90.0 → 94.3 |
| | three | 300 | 250 | 43.4 → 37.4 | 85.3 → 88.0 |
| NFCorpus | two | 298 | 92 | 33.4 → 19.9 | 88.3 → 93.0 |
| | three | 298 | 121 | 37.6 → 25.8 | 87.9 → 90.9 |
| LoCoMo pooled | two | 1,981 (1,535 answerable) | 997 | 26.2 → 12.3 | 82.1 → 89.6 |
| | three | 1,981 (1,535 answerable) | 1,466 | 39.9 → 30.0 | 81.8 → 85.1 |

  ANDing pays when the query is already the rare words alone — a shorter answer **and** a better one, +2.7 to +7.5
  points — and on a third to five sixths of even those queries nothing carries all. A caller who has chosen the words
  gains; `memory_search` receives a sentence, and on a sentence the mode is the `any` list or an empty answer.
- **The gate**: nDCG@10 −0.2 on SciFact and −1.3 on NFCorpus (−1.4 on its holdout) — the «both BEIR sets» clause is
  closed on both; multi-hop R@5 −1.4 on LoCoMo. Not a candidate.
- **NFCorpus `all` was measured twice.** The first run died on the set's 46th question: a question whose word answer
  is empty has no candidates, its rare words were none, and the arm asked the service an empty query, which it refuses.
  The fix counts such a question (`shape.all.rareN.without_words`: 25 here) and asks nothing; the stage ran again from
  the fixed tree on a fresh import, `--mode fts` reading no vector (54 s, 5,897 chunks left without a vector).

### `kw-min` — keywords one by one lose most of what one embedding finds

- R@5 over a set: **19.3 against 74.7** on SciFact, **42.7 against 63.5** on NFCorpus, **14.7 against 71.5** on LoCoMo;
  nDCG@10 16.1 against 67.3, 20.3 against 32.3, 10.4 against 58.6. The gate files: 129 and 58 questions under.
- **Multi-hop against one embedding of the whole query: 23.4 against 74.8** (n = 282) — 51.4 points; temporal 13.4
  against 67.5, open-domain 13.0 against 59.8, single-hop 12.4 against 73.2. No category is spared.
- **The cost**: 3,752 keyword searches on SciFact (12.5 a question), 1,064 on NFCorpus (3.3), 20,154 on LoCoMo (10.2) —
  one embedding a keyword at its first ask, **none failed**, no question left without a keyword; p50 5.2 s a question
  on SciFact against the leg's 0.43 s, 0.8 s against 0.39 s on NFCorpus, 0.73 s against 0.07 s on LoCoMo. MiniLM by
  text-embeddings-inference: 0 USD.
- **The answer is not cut**: the runner ranks the union of the keywords' answers — 493.5 hits a question on SciFact
  (446 KB against the leg's 54 KB), 149.2 on NFCorpus, 300.0 on LoCoMo. The figures within the first ten do not depend
  on the cut; the bytes are the union's, not an answer's.
- **Why, on the numbers** (not taken apart): every word is a keyword, a stop word as much as a name, and a chunk's
  score is the minimum cosine over them — the poorest keyword decides, and a chunk some keyword did not return is
  scored 0 behind every chunk that got one from each. A word embedded alone, without its sentence, is a poorer query
  than the sentence. The warning the arm was borrowed with, measured.

### The verdict of the gate (written before the run)

| gate file | the holdout's R@5 against the control | verdict |
|---|---|---|
| `cx5-cap-2-scifact`, `cx5-cap-2-nfcorpus` | unmoved, 0 under | no gain: not a candidate |
| `cx5-cap-2-locomo` | 143 under | **REGRESSION**: not a candidate, the switch's clause included |
| `cx5-kw-min-scifact` | 129 under | **REGRESSION** |
| `cx5-kw-min-nfcorpus` | 58 under | **REGRESSION** |
| `cx5-all-scifact` | 1 under | within the file's bound; nDCG@10 −0.2: no gain, not a candidate |
| `cx5-all-nfcorpus` | 0 under (R@10 −1.2) | within the file's bound; nDCG@10 −1.4 on the holdout: no gain, not a candidate |

The Addendum's gate (an exact match is never buried) was **not measured** for `cap-2` and `kw-min`: neither passes the
gate above, and the identifier questions are the private corpus's — another import, with its vectors. It stays open
for an arm that passes. Nothing in the search or the schema changes.

## Needed: the owner's word

Empty: no arm passed the gate. A cap, a `match_mode` or keywords one by one is not proposed to `memory_search`.
