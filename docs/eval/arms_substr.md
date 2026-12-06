# The substring arms: a literal match from the engine's index against the word search

Measured 2026-12-06 on the branch `feat/eval-arms` at `a9c503f` plus the arm's
own files (the run's JSON names the commit it was built on), through the
product in process (`capsa eval run`, the call `memory_search` makes), on one
server of the pinned image per arm — in memory, its WAL at 1 ms, no embeddings
endpoint: the word search alone. The corpus is [agentops_okf.md](agentops_okf.md)'s
(898 concepts, 5,758 chunks, 534 edges; the check of every import here). The
question sets are private and not in the tree: the 75 of every report on the
graph, and **the identifier set of this step** — 60 questions built from the
corpus's own identifiers, each in the harness's form, its gold the one to three
concepts that carry the identifier (49 of one, 9 of two, 2 of three).

## The question

A question that carries an identifier — a function's name, an error code, a
`CAPSA_*` setting — is answered by the vectors worse than by its letters. The
engine's substring index (its trigrams over a chunk's `text`, read by the grep
step; `docs/helixdb.md` §5) finds a literal match without a scan. Does a
literal match found by the engine beat the word search (BM25) on such
questions — and CX11's camelCase split, reverted there and rebuilt here for
the measurement from its two commits — and does it cost the other questions
anything?

## The identifier set

From the corpus's own text: every `CAPSA_*` setting, every linter's code, and
every name in a code span of the prose that is written as an identifier — a
lower→upper boundary, an underscore between letters, a dot between two name
parts with a capital in one. 517 distinct; **500 occur in one to three
concepts** (400 in one, 73 in two, 27 in three). Sixty are taken by a fixed
stride, twenty a mark, so the set is the same every run. The mark is the
engine's tokeniser's as it is (`_`, `-` and a dot separate terms):

- `words` — two terms or more, each of three characters at least, none in
  camelCase: the word search finds it unaided;
- `substring` — one term (camelCase, or letters glued to digits): the words as
  they are match the whole form alone;
- `both` — two terms or more and one of them camelCase or glued: the words find
  a part, a literal another.

## The arms

- **words** — the word search as it is.
- **camel** — the same binary with CX11's split (its commits `d9e51b3` and
  `e08cc4e`, cherry-picked for the measurement alone onto a branch that is not
  pushed), `CAPSA_FTS_NORM=1` at the import and at the run.
- **`substr`** — the word search's answer with the concepts whose text carries
  a question's identifier placed first, the matches read by the engine's index
  (`store.SearchGrep`: the grep step over `Chunk.text`, case-insensitive, a
  literal; the traversal's start is the token's restriction, as on every read).
  A needle is a token of the question written as an identifier — an inner
  capital, an underscore between letters, a digit beside a letter, or a code of
  capitals and digits apart by hyphens (`OKF-E-101`). A question without a
  needle is answered as the word search answers it.
- **`substr-rare`** — `substr` over the needles that at most 16 chunks carry.
- **`substr-few`** — `substr` over the needles that at most 3 concepts carry
  (the identifier set's own bound).

Nothing is changed in the product: the index is built by the run on its server
(`helixdb.EnsureSubstring`), no start builds it, no search of the product reads
it.

## The table — R@5 is a hit among the first five; p50 / p95 in ms a search

| arm | set | R@1 | R@5 | R@10 | MRR@10 | p50 / p95 | re-ranked |
|---|---|---|---|---|---|---|---|
| words | the 75 | 30.0 | **58.6** (41 of 70) | 67.1 | 0.419 | 123.7 / 148.0 | — |
| words | the identifier set | 20.0 | **60.0** (36 of 60) | 71.7 | 0.370 | 97.0 / 118.2 | — |
| camel | the 75 | 31.4 | **61.4** (43 of 70) | 68.6 | 0.441 | 117.7 / 149.3 | — | | — |
| camel | the identifier set | 40.0 | **71.7** (43 of 60) | 81.7 | 0.529 | 90.2 / 105.3 | — | | — |
| `substr` | the 75 | 25.7 | **50.0** (35) | 58.6 | 0.357 | 130.7 / 237.3 | 20 of 75 |
| `substr` | the identifier set | 58.3 | **88.3** (53 of 60) | 95.0 | 0.714 | 188.9 / 215.7 | 60 of 60 |
| `substr-rare` | the 75 | 30.0 | 58.6 (41) | 67.1 | 0.419 | 120.1 / 156.1 | 0 |
| `substr-rare` | the identifier set | 20.0 | 60.0 (36) | 71.7 | 0.370 | 99.9 / 128.4 | 0 |
| `substr-few` | the 75 | 30.0 | 58.6 (41 of 70) | 67.1 | 0.419 | | 110.0 / 136.5 (its run's words: 119.8 / 157.3) | 0 | |
| `substr-few` | the identifier set | 20.0 | 60.0 (36 of 60) | 71.7 | 0.370 | | 88.3 / 106.1 (its run's words: 87.9 / 101.2) | 0 | |

Paired question by question at R@5 against the words of the same run — both · only the
words · only the arm:

| arm | the 75 (70 answerable) | the identifier set (60) |
|---|---|---|
| camel | 39 · **2** · **4** | 36 · 0 · **7** |
| `substr` | 35 · **6** · 0 | 35 · **1** · **18** |
| `substr-rare` | 41 · 0 · 0 | 36 · 0 · 0 |
| `substr-few` | 41 · 0 · 0 | 36 · 0 · 0 |

R@5 by mark on the identifier set — `words` · `substring` · `both` (n = 20 each):
words 55 · 55 · 70; `substr` 80 · 95 · 90.

## The gates, written before the run

A hand wins when it is at least 5 points of R@5 above the word search on the
identifier set with a p95 within twice the word search's, and loses nothing on
the 75 questions (within one question).

| arm | identifier set: R@5 above the words | p95 within twice the words' | the 75: nothing lost (one question) | verdict |
|---|---|---|---|---|
| camel | **+11.7 points** (36 → 43 of 60) | 105.3 against 118.2 | **+2** (41 → 43) | **passes** |
| `substr` | **+28.3 points** (36 → 53 of 60) | 215.7 against 2 × 118.2 | **−6** (41 → 35) | fails: the cost to the others |
| `substr-rare` | 0 | — | 0 | no needle kept: not an arm here |
| `substr-few` | 0 | — | 0 | no needle kept: not an arm here |

## What it says

- **A literal match found by the engine answers the identifier questions far
  better than the word search — 88.3 % against 60.0 %, 18 gained and 1 lost —
  and the arm that takes every identifier-like token pays for it on the
  others: 6 of the 75 lost, none gained.** The 20 needles it cut from the 75
  are proper nouns and model names of ordinary questions, carried by 8 to 386
  concepts each; a literal of such a token is no identifier, and placing its
  concepts first pushes the answer's own down.
- **The two bounds that were to tell an identifier from a word kept no needle
  at all** — by chunks (16) and by concepts (3): every lookup of the identifier
  set answered 16 chunks or more in more than 3 concepts, where the files that
  carry the same needles are 1 to 3 for 40 of 59 (counted over the corpus's
  sections, not the engine's chunks). **The two counts disagree, and why was
  not found in this run**: the chunk's text is not the section's, or the
  lookup's path is not the concept's — the next step reads one lookup's
  answer (its paths and the chunks a needle sits in) before any bound is
  tried again.
- **CX11's split passes here and failed there.** On the identifier set it
  gains 11.7 points of R@5 and loses none (36 both, 7 gained); on the 75 it
  gains two and loses two (61.4 % against 58.6 %, MRR 0.441 against 0.419);
  CX11's gate refused it for one question on NFCorpus
  (the step CX11's report, 2026-12-06; its revert is on the store's branch). The two measurements stand: the split
  is worth 8 to 12 points on questions that carry a camelCase identifier, and
  it costs the public sets a question. Whether it returns is the owner's.
- **The latency**: a lookup a needle is a second read through the engine —
  the arm's p50 is 1.5 to 2 times the words' (189 against 97 ms on the
  identifier set, a needle in every question).

## Reproducing

A server of the pinned image, in memory; the corpus imported with `--wrap`
under the slug the question sets name; then, per set, `capsa eval run
--no-import --slug agentops-okf --questions <set> --mode fts --limit 50` and the
same with `--arm <arm>`. The camel arm is a binary of its own and an import of
its own (`CAPSA_FTS_NORM=1` writes `text_norm`). The identifier set and the
script that builds it are the step's report's, not the tree's.
