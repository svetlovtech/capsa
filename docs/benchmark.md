# The benchmark

Every figure the README's «Quality and cost» quotes is held here with its day and its conditions; nothing is rounded anew and nothing is claimed that was not measured. No question's text, no path and no chunk is written here: aggregates and ids alone. A question set that references private documents is not in the tree and never was.

## What these figures are

Two kinds of figure stand here, and each says who measured it and what a reader can check.

**The private corpus, through the product.** Measured by the authors on PostgreSQL, retrieval alone: the word search, [below](#the-word-search-through-the-product-2026-12-11). The corpus and its questions are not published, and nobody outside has reproduced these figures. No figure of the vector search or of the hybrid stands here on the private corpus, and none of a public corpus's whole; each is added when it is measured through the product, with its day and its conditions. The part of SciFact the CI gate asks has [a section of its own](#the-hybrids-arms-on-a-public-sets-part-2026-12-17).

**The answer's quality.** No figure is published: what is measured is retrieval, and nothing is promised about how well a conversation is answered.

## The word search through the product (2026-12-11)

**The words through the product** — on PostgreSQL, one `memory_search` a question with `limit: 50`, no embeddings endpoint, no reranker, 2026-12-11:

| Search | R@1 | R@3 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| `CAPSA_FTS_NORM=0`: the word search over a chunk's text under `simple` | 25.7 % | 42.9 % | **52.9 %** | 62.9 % | 0.375 |
| The word search over the normalised words, an identifier whole: the rule of every base made before | 27.1 % | 52.9 % | 58.6 % | 65.7 % | 0.410 |
| The rule before an English word was stemmed: the normalised words, an identifier cut at its boundaries | 28.6 % | 51.4 % | 60.0 % | 64.3 % | 0.420 |
| The word search, the default: the normalised words, an English word reduced to its stem — 2026-12-12 | 30.0 % | 52.9 % | **60.0 %** | 64.3 % | 0.427 |

R@5 by category (hits, of 15 · 15 · 15 · 10 · 10 · 5): with `CAPSA_FTS_NORM=0`, 6 · 8 · 11 · 2 · 8 · 2; with the normalisation and an identifier whole, 7 · 10 · 11 · 2 · 7 · 4; with an identifier cut at its boundaries, the default, 7 · 10 · 11 · 3 · 7 · 4.

**The conditions.** The private corpus of [the method](#the-method), and nothing asked of a provider. The word search runs under `simple`, on the extensions the database image pins ([Dockerfile.db](../Dockerfile.db): PostgreSQL 17, pgvector 0.8.7, pg_textsearch 1.6.1).

**The tokeniser of pg_textsearch under `simple`**, probed on invented words: `backend_runet_ip` makes three terms (a split at `_`, as the product's word search does); `camelCase` stays one term, lowercased; `don't` makes `don` and `t`; a run of Han characters is one term; a hyphenated word gives both parts and the whole word — wider than the product's rule, which splits at a hyphen; an ORed query returns every row holding any term. Under `russian` the behaviour moves: stop words and stemming (`как` makes no term, `don't` makes none). **The normaliser cuts what the tokeniser keeps:** under the default the normalised words hold `memoryList` as `memory list` and `bge3` as `bge 3` — a boundary between a lower-case letter and an upper-case one, and where a digit meets a letter — while the index over a chunk's text keeps the one term ([the measurement](#an-identifier-in-camelcase-found-by-its-parts-2026-12-11)).

## An identifier in camelCase, found by its parts (2026-12-11)

**Made, never chosen.** A script walked the private corpus and listed its words in camelCase — a lower-case letter followed by an upper-case one inside a run of letters: 1,072 words in 898 files (794 of two parts, 213 of three, 50 of four and 15 of five to seven), standing alone in 567 files. One question a word, in a frame fixed before the first run — `what is` and the word's parts, every one lower-cased — and for its gold every file whose text holds the word alone: **1,072 questions**, none dropped and none added by hand.

**The rule, written before the measurement:** the split stays as the normaliser's when these questions gain more than their noise in R@5 — five questions — and the seventy-five lose at most one question of R@5. **It stays.** The conditions are the ones above, through the product's binary, the rule named while it was measured by a setting the release does not carry:

| The words through the product, on the 1,072 questions | R@1 | R@3 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| An identifier whole — the rule of every base made before | 5.6 % | 14.3 % | 19.6 % | 27.1 % | 0.116 |
| Cut at its case boundaries alone | 48.5 % | 72.0 % | 79.3 % | 87.3 % | 0.617 |
| Cut at its case boundaries and where a digit meets a letter — the default | 56.2 % | 78.1 % | **84.1 %** | 90.8 % | 0.683 |

Paired question by question (`capsa eval compare`, the default against the first row): at R@5, 205 questions found under both rules, 5 under the first alone and 697 under the default alone — **692 gained**. On the seventy-five (the table above), the default against the first rule: R@5 41 · 0 · 1 — none lost, one found — and at ten 45 · 1 · 0. Of the two rules the one with the digit boundary is the better on both sets. The case boundaries alone find at five 645 questions the first rule does not and lose 5 (R@5 79.3 %, MRR@10 0.617); on the seventy-five R@5 58.6 % and MRR@10 0.413 (41 · 0 · 0).

**A base made by the first rule is made again by the pass:** the corpus imported by the binary of `main`, then `capsa index` — the words of 5,758 chunks made in 4.89 s, and in 6.15 s by the binary of the release on a host that ran another suite with it. Measured under the rule of the case boundaries alone, that bundle answers as one imported under it: R@5 79.4 % and MRR@10 0.618 on the 1,072, and on the seventy-five 58.6 % and 0.412 (R@5 41 · 0 · 0). Under the default, by the binary of the release: R@5 84.2 % and MRR@10 0.683 on the 1,072 — a fresh import under it answers 84.1 % and 0.683 — and on the seventy-five R@5 58.6 % and MRR@10 0.416, against the first rule R@5 40 · 1 · 1: one question under a fresh import, the rule's noise. Until the last chunk is made again, the word search reads a chunk's text.

## An English word is reduced to its stem (2026-12-12)

**Made, and kept: a stemmer lands only with its figure.** A term of Latin letters goes through the published Snowball English stemmer — written by hand beside the Russian one, no module added — and a query's terms by the same function; a mixed term, of letters and digits or of two scripts, is left as it was. **The rule, written before the measurement:** the stemmer lands when R@5 does not fall on the seventy-five, and a drop is not shipped. **R@5 stands and MRR@10 rises.** The conditions are those of [the words through the product](#the-word-search-through-the-product-2026-12-11), both runs on 2026-12-12: the same corpus and questions, `capsa eval run --mode fts` with `limit: 50`, no embeddings endpoint, no reranker, `ANALYZE` before each search. Before: the binary of `main`, the corpus imported whole. After: the stemmer's binary over that base, made again by `capsa index`.

| The words through the product, on the seventy-five | R@1 | R@3 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| Before — an English word as it was written | 28.6 % | 51.4 % | 60.0 % | 64.3 % | 0.420 |
| After — an English word reduced to its stem: the default | 30.0 % | 52.9 % | **60.0 %** | 64.3 % | 0.427 |

Paired question by question (`capsa eval compare`): at five, 42 questions found under both rules, none under the first alone and none under the second; at one, 20 · 0 · 1 — one found; the rank changed on 11 of the 70. R@5 by category is the third set of the line above, figure for figure. The row before reproduces the default's row of 2026-12-11.

**The pass's cost.** A base made by the rule before is made again by the worker of `capsa serve` or by `capsa index`: the words of 5,758 chunks were made in 6.96 s wall — the command whole, with its `ANALYZE`, on a host that ran other lanes — 827 chunks a second. Until a chunk is made again, it is searched as it was.

## An Arabic word is reduced to its stem (2026-12-25)

A term of Arabic letters goes through the Snowball Arabic stemmer, ported by hand beside the Russian and the English ones, no module added (`fts_norm_ar.go`), and a query's terms by the same function: the article and the endings of the sound plurals go, so a plural meets its singular with the article and without it. Two rules stand beside the definition: the ات of a sound plural without the article is cut whole, where the definition left the plural's alif, and the article goes before the definition runs, so a word with its article is stemmed as the same word without it.

Measured on 2026-12-25 through the product in the word mode, on ten documents and thirty questions:

| The words through the product, on the Arabic stand | R@5 | R@10 | MRR@10 |
|---|---|---|---|
| The port as published, and with the first rule | 66.7 | 66.7 | 0.667 |
| With both rules beside the definition | 60.0 | 60.0 | 0.600 |

With both rules, الحيوانات asked by الحيوان is a term's now and was the nearest words', and البلدان asked by بلد is no term's now. SciFact's 300 do not move by the word leg: R@5 86.3, R@10 90, MRR@10 0.783 before and after.

## When the words find nothing, the nearest words answer (2026-12-12)

**Made, and kept: a query one letter off a word found no concept, and an empty answer was the whole of it.** Now, when the word search answers no row — in the hybrid, when neither leg does — the chunks nearest to the query by trigram similarity answer in their place, and the answer says so: `fallback: "similar"`. **A word is still matched whole whenever the words find something**: the fallback runs at zero alone, and the reranker is not asked of its order. The measure is `pg_trgm`'s `word_similarity()`, the query against the nearest extent of a chunk over the normalised words, at 0.6 — the engine's default — and at most twenty chunks. `similarity()` of a short query against a whole chunk was measured first and is not the measure: it is small for every chunk — 0.25 for a word one letter off the chunk that carries it — so a threshold on it separates nothing. With `CAPSA_FTS_NORM=0` the fallback answers nothing: it reads the normalised column alone, and no index is built over a chunk's text.

**The set.** From the seventy-five of [the method](#the-method), one word each: the longest term of the question with one letter dropped or doubled — the letter's place fixed by the question's index and the term's place among the question's terms, never the first letter nor the last two, where a stemmer reads a suffix; the rule was written before the measurement. Seventy answerable and five negative. A whole question with every term perturbed still answered on all but three, because the word search ORs the terms: one word, one letter off, is the case.

**The conditions.** Those of [the words through the product](#the-word-search-through-the-product-2026-12-11), on 2026-12-12, on a host that ran other lanes: the private corpus (898 concepts, 5,758 chunks), `capsa eval run --mode fts` with `limit: 50`, no embeddings endpoint, no reranker. Before: the binary of `main`. After: the binary of this change, the corpus imported by it.

| On the seventy-five, one word one letter off | Empty answers | R@1 | R@5 | R@10 | MRR@10 |
|---|---|---|---|---|---|
| Before — the word search alone | 69 of 75 | 0 % | 0 % | 0 % | 0 |
| After — the nearest words answer when no row is found | 6 of 75 | 1.4 % | **7.1 %** | 12.9 % | 0.045 |
| The same terms spelled right, by the word search | 0 of 75 | 5.7 % | 12.9 % | 14.3 % | 0.082 |

Sixty-four of the seventy answerable questions got an answer where six had one. **The gold is a poor match for one word**: spelled right and searched by the words, the same seventy terms find it within five on 12.9 % — a query of one term finds little at best — and the fallback, one letter off, finds five of the seventy within five where none was found. **Each of the five negatives got an answer**: a word that is in no concept still finds near words in a corpus of this size, and the answer's mark is what tells a guess from a find.

**The constants, named by the measurement.** The rule, written before the sweep: the threshold is the lowest at which no negative gets an answer, and when every one answers a negative, the lowest of those that answer the fewest. **The negatives separated nothing** — every threshold answered all five — and the rule's second clause was written amiss, naming the lower threshold where it meant the stricter; so the threshold was taken by what the sweep shows, with the fallback's limit at a hundred:

| The threshold | Answered, of 75 | Gold within five, of 70 | within ten | within fifty | Rows an answer holds | Search p50 |
|---|---|---|---|---|---|---|
| 0.6 | 69 | 5 | 10 | 17 | 27.8 | 186 ms |
| 0.5 | 75 | 7 | 10 | 19 | 38.1 | 273 ms |
| 0.4 | 75 | 6 | 10 | 19 | 44.3 | 401 ms |
| 0.3 | 75 | 6 | 10 | 19 | 47.5 | 607 ms |

At ten the four find the same ten questions, and at five they stand within two of one another; the noise of a second import is one question. **0.6 stays**: the fewest rows, the least time, the same questions. **The limit stays at twenty.** At 0.6 the gold stands within the first twenty on fifteen of the seventy and beyond it on two more among the first fifty, both at the twenty-first place among chunks of one similarity. An answer of the nearest words is 16.0 kB on average (13.9 hits), within the byte budget of 32 kB; an answer of the first fifty is 32.9 kB (27.8 hits), over it. A second key of the order was measured at 0.6 — `similarity()` of the query against the whole chunk, the shorter chunk first — and is not kept: fourteen of the seventy within fifty against seventeen.

**The cost.** The migration builds `chunks_by_trgm`, a GIN index over `text_norm`, at the upgrade in the ledger's transaction, and the writes of `chunks` wait while it builds: 1.77 s on the corpus (5,758 chunks), by the migration's own statement. The index is 6,992 kB when built so, and 10,400 kB after the corpus was imported into an index built empty — beside 14 MB and 10 MB for the two indexes of the words. The query goes through the index (`<%`, a bitmap index scan) and the similarity is computed on the candidates alone: 0.17 ms when no chunk is near, 19 ms for a made-up word with thirty-two chunks at the threshold. Through the product an answer on the set took p50 103 ms and p95 412 ms, against p50 1.5 ms before, when it was empty.

## The words beside another bundle (2026-12-11)

**Measured, and not built: an index of the words for each bundle.** The word search has one BM25 index, and every bundle's chunks are in it: the weight of a word and the average length of a chunk are the whole index's, so a bundle's hits are ranked beside the chunks of every bundle stored with it. Whether a bundle loses by that was measured through the product on 2026-12-11 — `capsa eval run --mode fts --no-import`, the default limit (50), the 75 questions of the private corpus, no embeddings endpoint, no reranker, `ANALYZE` run by hand before each measured search. **A** is the private corpus alone. **B** is the same corpus with a bundle of another text beside it: RuBQ 2.0's paragraphs ([the method](#the-method)), every third by position, each one OKF document — 18,984 files, 22,336 chunks, 3.9 times the private corpus. Each was asked twice: over every bundle, and with `--restrict`, as a token of the private bundle alone is asked.

| Stored | The search | R@1 | R@3 | R@5 | R@10 | MRR@10 | At R@5: both · A alone · B |
|---|---|---|---|---|---|---|---|
| A | `CAPSA_FTS_NORM=0`, over every bundle | 25.7 % | 44.3 % | 52.9 % | 62.9 % | 0.376 | — |
| B | `CAPSA_FTS_NORM=0`, over every bundle | 27.1 % | 48.6 % | 58.6 % | 64.3 % | 0.400 | 37 · 0 · 4 |
| A | `CAPSA_FTS_NORM=0`, restricted to the bundle | 25.7 % | 42.9 % | 52.9 % | 61.4 % | 0.373 | — |
| B | `CAPSA_FTS_NORM=0`, restricted to the bundle | 27.1 % | 51.4 % | 58.6 % | 68.6 % | 0.414 | 37 · 0 · 4 |
| A | `CAPSA_FTS_NORM=1`, the default, over every bundle | 27.1 % | 52.9 % | 58.6 % | 65.7 % | 0.410 | — |
| B | `CAPSA_FTS_NORM=1`, the default, over every bundle | 37.1 % | 52.9 % | 61.4 % | 68.6 % | 0.471 | 40 · 1 · 3 |
| A | `CAPSA_FTS_NORM=1`, the default, restricted to the bundle | 27.1 % | 52.9 % | 58.6 % | 65.7 % | 0.410 | — |
| B | `CAPSA_FTS_NORM=1`, the default, restricted to the bundle | 37.1 % | 52.9 % | 64.3 % | 70.0 % | 0.475 | 40 · 1 · 5 |

A alone stands within one question of the two rows above: each state was imported again to be measured.

**The rule, written before the measurement:** a bundle loses when B is under A by more than one question of R@5 (1.4 points) on the restricted search — the noise of a second import is one question. **No bundle loses.** On the restricted search B is above A by four questions of R@5 with either setting (52.9 % → 58.6 % with `CAPSA_FTS_NORM=0`, 58.6 % → 64.3 % under the default); at R@10 by five with `CAPSA_FTS_NORM=0` (61.4 % → 68.6 %) and by three under the default (65.7 % → 70.0 %). `capsa eval compare` of A against B says «no regression» four times; at R@5, B alone has the hit on four questions where A has none with `CAPSA_FTS_NORM=0`, on three and five under the default, and A alone on one, under the default alone. So one index stays.

**What it does not say.** Beside a second copy of the corpus — the same words in the same distribution, 11,516 chunks, measured the same day the same way — the restricted search moved by one question at most; over every bundle a copy is gold wherever it ranks, so that figure cannot fall. A foreign corpus of the *same* words in another distribution was not measured: no public one is at hand. Why the figures rise is a reading, not a measurement: with another text beside it the words common to both lose weight and the corpus's own words keep theirs, and the average length of a chunk in the index falls. Which of the two carries the gain is not established.

**A latency finding, and no loss.** With `--restrict` the plan is the ordered scan of the same index with the bundle as a filter on its rows: it walks past the other bundle's chunks. The statement's median was 172–176 ms with the restriction and 111–131 ms over every bundle (161–171 ms with A alone), on a host shared with other work; the 600 plans of the measured searches were that one, and none sorted.

## The other BM25 of PostgreSQL, on a stand (2026-12-10)

**Measured before it was left: ParadeDB's `pg_search`.** Not through the product: a spike's own loader put the same 5,758 chunks into one table of PostgreSQL 17 with `pg_search` 0.28.0 (the image `paradedb/paradedb:0.28.0-pg17`, `shared_buffers` 512 MB), and one scorer read the store's own order, the first 20 chunks, at the level of files. The seventy-five of [the method](#the-method), on a host of 4 cores and 7.75 GiB:

| The word search, on the stand | R@1 | R@5 | R@10 | MRR@10 | A query, warm p50 |
|---|---|---|---|---|---|
| ParadeDB `pg_search` 0.28.0, its BM25 | 28.6 % | 57.1 % | 62.9 % | 0.395 | 6.8 ms |
| `tsvector` under `russian`, the terms ORed, `ts_rank_cd` | 10.0 % | 27.1 % | 45.7 % | 0.187 | 91 ms |

pg_textsearch through the product is the table of [the words through the product](#the-word-search-through-the-product-2026-12-11): 52.9 % and 0.375 under `simple` — three questions of seventy fewer than `pg_search` — and 60.0 % and 0.427 as the default stands since 2026-12-12, with capsa's normaliser and its stemmers before the engine. The stand's query had neither, so its row says what each engine's own ranking finds, never what a product built on `pg_search` would. The licence decided between them ([design.md](design.md), §7): `pg_textsearch` is under the PostgreSQL Licence and `pg_search` under AGPL-3.0. A warm query is a pass after a first one; the cold first pass is not a figure here.

## A provider's price

A model's price is its provider's, whatever the store. The hosted router's list, USD per 1M input tokens, read on 2026-12-05 and on 2026-12-07: `qwen3-embedding-8b` 0.01, `pplx-embed-v2` 0.02. With a local endpoint it is 0.

## Measure on your own corpus

**A question file.** A JSON list, one object a question, as `internal/eval` reads it (`LoadQuestions` in `score.go`): `id`, `question`, `category` and `gold`. `gold` is the list of the files that answer the question, each written `<bundle>/<path>.md`; a file without the bundle's name is refused. An empty `gold` makes a negative: a question no file answers, left out of the recall and counted only as «returned anything». `category` is any name; R@5 by category groups the questions by it, and an empty one is in no group. A file that is not a list, or a key of another type, is refused; a key the five do not name is ignored, and an absent one reads as empty. An example may also name its passage — `passage`, with `heading` (the section's text as the file writes it) and `fact` (a short verified fact the right excerpt contains); either alone is a judgment ([the passage judgment](#the-method)). A path-only example loads and scores as before.

**The command.** Measure the arm of today, change what you want judged, measure again, compare:

```bash
capsa eval run --corpus DIR --questions SET.json --slug NAME --mode vector -o out/before
# the change: CAPSA_EMBEDDINGS_MODEL, a width, a recipe — then `capsa index`
capsa eval run --slug NAME --no-import --questions SET.json --mode vector -o out/after
capsa eval compare out/before/last.json out/after/last.json            # the paired counts, the drop
capsa eval compare out/before/last.json out/after/last.json --split eval/splits/locomo.json --gate gate.json
capsa eval score --questions SET.json HITS.json -o scored.json         # a kept answer, the same document
```

**Do two sections of the same file agree?** Run both rankings on a stored corpus with embeddings enabled.

```sh
capsa eval run --no-import --slug NAME --questions SET.json --mode vector \
  --arm rrf-60,rrf-doc --limit 8 --rerank none -o out/compare
```

Both arms use reciprocal rank fusion with k = 60. `rrf-60` combines matches on the same chunk. `rrf-doc` ranks distinct files in order of first appearance in each leg, then combines the two ranks for each bundle and path. A file matched in both legs keeps the first vector snippet even when the word match is in a different section. Check the snippet separately before drawing conclusions from a better file rank. These arms work on the two lists the service returned. Measure production search separately with `--mode hybrid` and no `--arm`.

The gold files belong to the corpus imported under `--slug`, which may differ from the source directory name. An unrestricted run can return files from other bundles. They take places in the ranking and earn no credit, even for an identical relative path. In private `--raw` output, `other_bundles` maps those zero-based positions in `paths` to bundle slugs. Older lists without this field are scored as a single corpus. Rerun mixed-bundle measurements to recover the missing identities.

**A gate in CI.** The repository's own CI asks SciFact — a fixed part of it: every question with the documents it judges and the other documents by a seed — of the vector search under an open model, `nomic-embed-text`, served by an Ollama in the runner: on a pull request that changes what can move a recall, on a push to `main` on the same paths and every night. `capsa eval compare --gate` sets each run against a baseline the job itself wrote, under `eval/baselines/`, and a drop of recall is a red check ([the workflow](../.github/workflows/eval.yml)). **The gate's figure is a gate's**: it names its part, its model and its day, and is no figure of this benchmark — nothing here is quoted from it.

**Where a result is shared.** An issue of this repository with the label [`benchmark`](https://github.com/svetlovtech/capsa/labels/benchmark). It carries aggregates alone: no question, no path, no chunk. It names the size of the corpus, the model, the day and the conditions.

## The hybrid's arms on a public set's part (2026-12-17)

**Measured through the product, and nothing moved.** The part of SciFact that the CI gate asks ([above](#measure-on-your-own-corpus)) was asked five times on one stand, each run `capsa eval run` with `--rerank none` and `limit` 50: the vector search alone, the word search alone, the two fusion arms `rrf-60` and `rrf-doc`, and the product's own hybrid. `--arm` is a second ranking over what the search returned, with no model in it, and its fusions ask the vectors and the words: `rrf-60` over the chunks, `rrf-doc` over the files. `--mode hybrid` is the two legs fused by reciprocal rank in the service — the server's default — asked with no `--arm`.

**The conditions.** The day 2026-12-17; one host of four cores (4 × Intel Core Haswell, Linux 6.14); PostgreSQL 17 with pgvector and pg_textsearch, the tests' image; the embeddings by an Ollama (0.40.22) on the same host — `nomic-embed-text` (id `0a109f422b47`), 768 wide — capped at two CPUs; the binary built from `main` at `6ac4a25b`. The part is the one `subset()` of [scripts/eval_ci.py](../scripts/eval_ci.py) makes of SciFact — every question with the documents it judges, the other documents by the seed: **1,200 documents, 1,754 chunks, 300 answerable questions**. The split is [eval/splits/scifact.json](../eval/splits/scifact.json) (seed 42): dev 60, holdout 240. The five runs: `--mode vector`; `--mode fts`, the BM25 of pg_textsearch with no endpoint; `--mode vector --arm rrf-60`; `--mode vector --arm rrf-doc`; and `--mode hybrid`.

**The figures** — in percent, MRR@10 as a fraction; the whole part's 300 questions, then R@5 over dev and over holdout:

| What was asked | R@1 | R@3 | R@5 | R@10 | MRR@10 | nDCG@10 | R@5, dev | R@5, holdout |
|---|---|---|---|---|---|---|---|---|
| The vector search | 71.3 % | 82.3 % | 86.7 % | 89.0 % | 0.776 | 79.8 % | 91.7 % | 85.4 % |
| The word search | 73.7 % | 83.0 % | 87.3 % | 90.3 % | 0.792 | 81.3 % | 90.0 % | 86.7 % |
| The arm `rrf-60` | 66.3 % | 74.7 % | 77.0 % | 83.0 % | 0.715 | 73.2 % | 76.7 % | 77.1 % |
| The arm `rrf-doc` | 75.7 % | 85.0 % | 87.0 % | 91.7 % | 0.810 | 82.8 % | 86.7 % | 87.1 % |
| The product's hybrid | 74.3 % | 85.7 % | 89.0 % | 92.0 % | 0.806 | 82.8 % | 88.3 % | 89.2 % |

| What was asked | MRR@10, dev / holdout | nDCG@10, dev / holdout |
|---|---|---|
| The vector search | 0.833 / 0.762 | 84.9 % / 78.5 % |
| The word search | 0.818 / 0.786 | 83.4 % / 80.7 % |
| The arm `rrf-60` | 0.754 / 0.705 | 76.8 % / 72.3 % |
| The arm `rrf-doc` | 0.851 / 0.800 | 86.9 % / 81.8 % |
| The product's hybrid | 0.853 / 0.794 | 86.8 % / 81.8 % |

**What they say.** On this part the two legs are as good as each other: R@5 86.7 % and 87.3 %, 0.6 points between them — two questions of three hundred. The product's hybrid answers 89.0 % — 2.3 points above the vector leg and 1.7 above the word leg — with an MRR@10 (0.806) beside `rrf-doc`'s (0.810). `rrf-60` is below every other: 77.0 % at R@5, and the lowest of the five in each column of the first table. The vector search's figure is the CI gate's own on the same part — the baseline's first run, 2026-12-16: the stand reproduces the gate's figure, and quotes nothing from it.

**One part of one public corpus, a lexical one.** Another corpus may answer otherwise — a corpus decides — and **no default is moved by these figures**: the hybrid stays the search's default, and the word search answers alone when no provider is configured or when it fails, as [AGENTS.md](../AGENTS.md) says.

**The times, once, and as no promise.** They are not compared and they are no figure of the product. The two legs alone were asked on a quiet host at 05:03–05:06 UTC of the same day: the words p50 53 ms, p95 68 ms; the vectors p50 418 ms, p95 1,521 ms — the query's embedding through an Ollama on two CPUs. The arms and the product's hybrid were asked while the host carried another measurement's stand, in one process: the first arm makes a question's vector and the second takes it from the cache. The part's 1,754 chunks took 8,661 s to embed on this stand.

## The arm `rrf-60+dedupe` on the same part (2026-12-29, another stand)

**The conditions.** The same part of SciFact — the one `subset()` of [scripts/eval_ci.py](../scripts/eval_ci.py) makes: 1,200 documents, 1,754 chunks, 300 answerable questions; the same split ([eval/splits/scifact.json](../eval/splits/scifact.json), seed 42): dev 60, holdout 240. The day 2026-12-29; PostgreSQL 17 with pgvector and pg_textsearch, the tests' image; the embeddings `perplexity/pplx-embed-v2-context-0.6b` through OpenRouter, 1,024 wide, no query instruction; `capsa eval run --mode vector --arm rrf-60,rrf-60+dedupe,rrf-doc --limit 50 --rerank none`, and the product's hybrid beside, `--mode hybrid` with no arm. This is not the stand of the table above — its embeddings were an Ollama at 768 wide — and the two stands' figures are never set against each other in one comparison.

| What was asked | R@1 | R@3 | R@5 | R@10 | MRR@10 | nDCG@10 | R@5, dev | R@5, holdout |
|---|---|---|---|---|---|---|---|---|
| The arm `rrf-60` — OpenRouter, 1,024 wide | 73.0 % | 82.3 % | 85.0 % | 88.3 % | 0.783 | 79.7 % | 85.0 % | 85.0 % |
| The arm `rrf-60+dedupe` — OpenRouter, 1,024 wide | 73.0 % | 82.3 % | 85.0 % | 88.3 % | 0.783 | 79.7 % | 85.0 % | 85.0 % |
| The arm `rrf-doc` — OpenRouter, 1,024 wide | 78.3 % | 87.0 % | 90.0 % | 92.7 % | 0.833 | 84.8 % | 90.0 % | 90.0 % |
| The product's hybrid — OpenRouter, 1,024 wide | 78.7 % | 87.3 % | 92.0 % | 93.0 % | 0.838 | 85.6 % | 91.7 % | 92.1 % |

**What it says.** `rrf-60+dedupe` removes a file's later duplicates from the answer — 81.8 to 69.9 hits and 94.5k to 83.2k bytes a question — and moves no retrieval figure: its recall, its MRR, its nDCG and its found sets are `rrf-60`'s own, question for question. The chunk key's split does not explain the two rows' difference in the 2026-12-17 table: a dedupe after the fusion recovers none of the fourteen questions of this stand where `rrf-doc` reaches R@10 and `rrf-60` does not, and loses none of the ones both find; the file key inside the fusion does — it is `rrf-doc`'s, 90.0 against 85.0 % at R@5 on this stand. The arm exists for the answer's shape alone.

## The fusion's parameters on the same part (2026-12-29)

**Measured through the product, and nothing moved.** The fusion's three parameters were asked as arms on the part of SciFact that the CI gate asks, every one over the file key — the ranking of the arm `rrf-doc` — so the key is not confounded with the parameter: `k` of the reciprocal rank fusion (`rrf-doc-k00`, `-k10`, `-k20`; sixty is the control's, zero bounds the curve), the weights of the two legs (`rrf-doc-w03`, `-w05`, `-w07`: w over sixty plus the vector rank plus one minus w over sixty plus the word rank) and the distribution-based score fusion (`dbsf-03`, `-05`, `-07`: each leg's scores as z-scores over its own list, alpha times the vector's plus one minus alpha times the word's — the vector's read from `Hit.Cosine`, the cosine as the leg measured it, with no key-term boost in it; the boost still shapes the leg the arm reads: the files it returns, the chunk that stands for a file and the order the ties keep). `rrf-doc` is the control. Each run was `capsa eval run --mode vector --arm <the ten arms> --rerank none` under the split, at `--limit 8` — a measurement of its own at eight hits a question, not the tool's default page: `memory_search` answers ten hits when no limit is given (`limit`, 1 to 50; twenty on the day of this measurement) and `capsa eval` asks fifty — and at `--limit 50`, the eval's own default; the product's hybrid (`--mode hybrid`, no arm) was asked beside at eight.

**The conditions.** The day 2026-12-29; the host of the 2026-12-17 section (4 × Intel Core Haswell, Linux 6.14); PostgreSQL 17 with pgvector and pg_textsearch — the image `ghcr.io/svetlovtech/capsa-pg:17`, in a container; the embeddings by OpenRouter — `perplexity/pplx-embed-v2-context-0.6b`, 1,024 wide, `input_type` on — asked once for the part's 1,754 chunks, none failed; the binary built from `main` at `17743598` with the arms of this change. The part and the split are the 2026-12-17 section's: 1,200 documents, 1,754 chunks, 300 answerable questions; dev 60, holdout 240. The model is not the 2026-12-17 section's, and this is another run than the `rrf-60+dedupe` section's, of the same day and model; its figures are read apart from both: the control answers 92.1 % at R@5 on the holdout at eight here and 90.0 % at fifty.

**The rule, written before the run.** Each family's parameter is chosen on the dev half — the better R@5, MRR@10 beside — and read on the holdout by `capsa eval compare` against `rrf-doc`: a family is carried to a setting only if its chosen parameter wins a paired W − L the sign test reaches — p under 0.05 and the difference not under the MDE — with no loss on the dev.

**The figures at `--limit 8`** — R@5 in percent, MRR@10 as a fraction; W · L the paired wins and losses at R@5 on the holdout against the control, p the sign test's and the MDE in questions, as `capsa eval compare` prints them. **The caps are not one, and the hybrid's row is not an equal page.** An arm's answer is the union of its two legs' files, each leg eight hits — up to sixteen files, none cut away — while the product's hybrid answers eight chunks, so eight distinct files at most: a rank nine or ten can enter an arm's MRR@10 and never the hybrid's, and its R@5 is read over fewer files wherever its chunks share a file. The arms and their control are fused the same way, so the selection rule compares like with like; the hybrid's row is the product's answer at a page of eight, read beside the arms.

| The arm | R@5, dev | MRR@10, dev | R@5, holdout | MRR@10, holdout | W · L | p | MDE |
|---|---|---|---|---|---|---|---|
| `rrf-doc`, the control | 90.0 % | 0.864 | 92.1 % | 0.832 | — | — | — |
| `rrf-doc-k00` | 91.7 % | 0.873 | 92.9 % | 0.827 | 2 · 0 | 0.5000 | 4.0 |
| `rrf-doc-k10` | 90.0 % | 0.864 | 92.1 % | 0.832 | 0 · 0 | 1.0000 | 0.0 |
| `rrf-doc-k20` | 90.0 % | 0.864 | 92.1 % | 0.832 | 0 · 0 | 1.0000 | 0.0 |
| `rrf-doc-w03` | 86.7 % | 0.817 | 87.9 % | 0.819 | 1 · 11 | 0.0063 | 9.7 |
| `rrf-doc-w05` | 90.0 % | 0.864 | 92.1 % | 0.832 | 0 · 0 | 1.0000 | 0.0 |
| `rrf-doc-w07` | 93.3 % | 0.873 | 91.2 % | 0.831 | 2 · 4 | 0.6875 | 6.9 |
| `dbsf-03` | 90.0 % | 0.837 | 91.2 % | 0.816 | 3 · 5 | 0.7266 | 7.9 |
| `dbsf-05` | 93.3 % | 0.872 | 92.1 % | 0.839 | 3 · 3 | 1.0000 | 6.9 |
| `dbsf-07` | 93.3 % | 0.895 | 92.9 % | 0.850 | 3 · 1 | 0.6250 | 5.6 |
| The product's hybrid | 91.7 % | 0.863 | 92.1 % | 0.835 | 4 · 4 | 1.0000 | 7.9 |

**The figures at `--limit 50`** — the same columns, without the hybrid:

| The arm | R@5, dev | MRR@10, dev | R@5, holdout | MRR@10, holdout | W · L | p | MDE |
|---|---|---|---|---|---|---|---|
| `rrf-doc`, the control | 90.0 % | 0.862 | 90.0 % | 0.825 | — | — | — |
| `rrf-doc-k00` | 91.7 % | 0.874 | 92.9 % | 0.829 | 8 · 1 | 0.0391 | 8.4 |
| `rrf-doc-k10` | 90.0 % | 0.867 | 90.4 % | 0.828 | 2 · 1 | 1.0000 | 4.9 |
| `rrf-doc-k20` | 90.0 % | 0.864 | 90.8 % | 0.826 | 2 · 0 | 0.5000 | 4.0 |
| `rrf-doc-w03` | 86.7 % | 0.817 | 88.8 % | 0.814 | 0 · 3 | 0.2500 | 4.9 |
| `rrf-doc-w05` | 90.0 % | 0.862 | 90.0 % | 0.825 | 0 · 0 | 1.0000 | 0.0 |
| `rrf-doc-w07` | 91.7 % | 0.875 | 90.4 % | 0.826 | 1 · 0 | 1.0000 | 2.8 |
| `dbsf-03` | 88.3 % | 0.838 | 92.1 % | 0.826 | 7 · 2 | 0.1797 | 8.4 |
| `dbsf-05` | 90.0 % | 0.856 | 93.3 % | 0.840 | 9 · 1 | 0.0215 | 8.9 |
| `dbsf-07` | 95.0 % | 0.886 | 92.1 % | 0.850 | 8 · 3 | 0.2266 | 9.3 |

**What they say: a null on every family.** The dev half chose `k` 0 at both limits (91.7 % on the dev at eight and at fifty), `w` 0.7 (93.3 % and 91.7 %) and alpha 0.7 (93.3 % and 95.0 %); on the holdout none of the three wins a cell the sign test reaches, and the compare's words are *not distinguishable on this stand* for every row of the two tables but one. `rrf-doc-k00` at fifty comes nearest — 8 · 1, p = 0.0391 — and its 7 questions net are under the MDE of 8.4; at eight it is 2 · 0. `rrf-doc-w07` loses 0.9 points on the holdout at eight (2 · 4) and moves one question at fifty. `dbsf-07` is 3 · 1 (p = 0.6250) at eight and 8 · 3 (p = 0.2266) at fifty, with the highest MRR@10 of the holdout at both limits — 0.850 against the control's 0.832 and 0.825 — a figure the rule does not read. `dbsf-05` at fifty is 9 · 1, p = 0.0215, 8 questions net under an MDE of 8.9, and is not its family's choice: its MRR@10 on the dev is 0.856 against the control's 0.862. The one other row is a regression the sign test reaches: `rrf-doc-w03` at eight, 1 · 11, p = 0.0063, 10 questions net lost against an MDE of 9.7 — the word leg weighted above the vector one loses on this part. **RRF at sixty with equal weights stands.** `rrf-doc-w05` is the control by construction, and at eight `rrf-doc-k10` and `rrf-doc-k20` answer as it does on all 300 questions; at fifty they move 27 and 17 first ranks for +0.4 and +0.8 points on the holdout.

**One part of one public corpus, under one model.** Another corpus or another model may answer otherwise — a corpus decides — and no default is moved by these figures: a setting is a later row on these figures or on another stand's.

**The cost.** The key's balance at OpenRouter's credits endpoint, read before and after the runs: 9.125412561 credits used of 10 before, 9.136378181 after.

## The page's arms on SciFact's part (2026-12-29)

**Measured through the product, over one answer.** The page's arms are `--arm`s that ride the search's own answer in process and reorder or cut what came back: no model is asked, and nothing of the service changes. Seven. `elbow-10`, `elbow-15` and `elbow-20` cut the page where the answer's ordered scores fall most from one file to the next beyond theta — 0.10, 0.15 and 0.20 — within the places four to twelve, and keep the fixed eight files where no drop is found. `fold-lex-05` drops, and `demote-lex-05` moves below the kept eight, a concept whose chunk's words overlap a kept concept's by more than half — the Jaccard of the two sets, the words lower case and unstemmed. `bigram-025` adds a quarter of a term's contribution to a chunk of the word leg holding two query terms adjacent, orders the leg again and fuses it with the vectors as `rrf-60` does. `title-top` lifts to the top of the answer the concepts whose title holds a query term. The control is the product's order.

**The conditions.** The day 2026-12-29; the store by the image `capsa-pg:17` (PostgreSQL 17 with pgvector and pg_textsearch) in a container of its own; the embeddings by `perplexity/pplx-embed-v2-context-0.6b` through OpenRouter, 1,024 wide, no query instruction; the binary built from the branch that carries the arms. The part, the split, `--rerank none` and `limit` 50 as [above](#the-hybrids-arms-on-a-public-sets-part-2026-12-17): 1,200 documents, 1,754 chunks, 300 answerable questions; dev 60, holdout 240. Two runs gave the controls — `--mode hybrid --raw` and `--mode vector` (the cosines in process) — and every arm was asked in its mode's own process over the same answers, with `--split eval/splits/scifact.json`.

**The rules, written before the run.** The elbow: a claim of non-inferiority — the one-sided bound on the loss of R@5 no more than two points, at the mean rows under 6.4; theta calibrated on the dev half alone. The fold: a paired W − L at R@5 in a cell the sign test reaches, or the count of folded pages as the figure. `bigram-025` and `title-top`: the paired W and L on the holdout, the passage judgment flat or better. A null on an arm is a result and is written.

**The figures** — in percent, MRR@10 as a fraction; the whole part's 300 questions, then R@5 over dev and over holdout; the rows are the mean hits a question, from the 50 the search returns:

| Over the hybrid's answer | R@1 | R@5 | R@10 | MRR@10 | R@5, dev | R@5, holdout | rows | What the arm did |
|---|---|---|---|---|---|---|---|---|
| The product's hybrid, the control | 78.7 % | 91.7 % | 93.0 % | 0.838 | 91.7 % | 91.7 % | 50.0 | — |
| `elbow-10` | 78.7 % | 91.3 % | 92.3 % | 0.837 | 91.7 % | 91.2 % | 9.6 | a knee in 79 answers, 7.7 files a page |
| `elbow-15` | 78.7 % | 91.3 % | 92.3 % | 0.837 | 91.7 % | 91.2 % | 9.9 | a knee in 14, 7.9 files |
| `elbow-20` | 78.7 % | 91.7 % | 92.7 % | 0.838 | 91.7 % | 91.7 % | 9.9 | a knee in 5, 8.0 files |
| `fold-lex-05`, `demote-lex-05` | 78.7 % | 91.7 % | 93.0 % | 0.838 | 91.7 % | 91.7 % | 50.0 | no page folded, none demoted |
| `title-top` | 73.7 % | 85.0 % | 88.0 % | 0.785 | 91.7 % | 83.3 % | 50.0 | — |

| Over the vector search's answer | R@1 | R@5 | R@10 | MRR@10 | R@5, dev | R@5, holdout | rows | What the arm did |
|---|---|---|---|---|---|---|---|---|
| The vector search, the control | 78.7 % | 92.0 % | 94.3 % | 0.845 | 93.3 % | 91.7 % | 50.0 | — |
| `elbow-10` | 78.7 % | 92.0 % | 93.3 % | 0.844 | 93.3 % | 91.7 % | 9.7 | a knee in 30 answers, 7.8 files a page |
| `elbow-15` | 78.7 % | 92.0 % | 93.3 % | 0.844 | 93.3 % | 91.7 % | 9.9 | a knee in 8, 7.9 files |
| `elbow-20` | 78.7 % | 92.0 % | 93.3 % | 0.844 | 93.3 % | 91.7 % | 10.0 | a knee in 2, 8.0 files |
| `fold-lex-05`, `demote-lex-05` | 78.7 % | 92.0 % | 94.3 % | 0.845 | 93.3 % | 91.7 % | 50.0 | no page folded, none demoted |
| `title-top` | 75.0 % | 85.3 % | 89.3 % | 0.799 | 91.7 % | 83.8 % | 50.0 | — |
| `bigram-025`, its control the product's hybrid | 73.0 % | 85.0 % | 88.3 % | 0.782 | 85.0 % | 85.0 % | 81.8 | 27.5 of the word leg's hits raised a question |

**What they say.** Paired on the holdout with `capsa eval compare`. **The elbow is a null.** On the dev half the three thetas stand where the control does — 91.7 % over the hybrid, 93.3 % over the vectors — so nothing separates them there; the fewest rows at that parity is `elbow-10`, 9.6 rows against the fixed eight files (7.7 files a page): a knee is found in 79 answers of 300. On the holdout it loses one question of 240 at R@5, 0.5 points, inside the two the rule allows — but at 9.6 rows, not under 6.4, so the claim is not met as written; `elbow-20` cuts in five answers and moves nothing. **The fold is a null by its count:** no two concepts of an answer overlap by more than half on this part — 0 pages folded, 0 demoted — the figure the rule names. **`title-top` is a regression:** 3 won and 23 lost at R@5 on the hybrid's answer, p = 0.0001, the interval of the difference −12.8 to −4.3 points; over the vectors 85.3 % against 92.0 %. **`bigram-025` is a regression against the product's hybrid:** 1 won and 17 lost at R@5, p = 0.0001, the interval −10.5 to −3.3 points — the bonus reaches 27.5 of the word leg's 50 hits a question, and the fusion it feeds is `rrf-60`'s. The passage judgment is not asked: this part names no passage.

**One part of one public corpus, a lexical one.** A corpus decides; a corpus of longer documents, where one answer holds a concept twice, is where the fold has a page to fold. **No default is moved by these figures**: the product's order stays the answer, and the page's arms stay `--arm`s to ask of another corpus.

## The two arms of the words, landed and not yet measured (2026-12-31)

**Landed, nothing moved.** Two `--arm`s of the word leg, asked with `--mode fts` and no endpoint. `dual-token` indexes a chunk's words as two terms each — the stem the normaliser makes and the lower-cased surface form — in a column and a BM25 index of their own: the run makes and fills them after its import, never a start or the ledger, and ranks through the word search's own statement, the restriction by base standing as on every search. `prf-words` asks the word leg, joins the query with the mid-frequency terms of its best five chunks — a term's share of the indexed chunks within 0.005 to 0.10, at most ten, the shares read by one pass of PostgreSQL's own statistics over the normalised words — and asks the leg again; the answer blends the two passes, a hit's score its first-pass one and a quarter of its second-pass one. Both arms answer under the product's diversity rule, as `--mode fts` does — the store is asked four times the limit wide, and one chunk of a concept stays among the first eight hits; for `prf-words` the rule is applied after the blend. The feedback's sample is the best five chunks whatever `--limit` says, and the answer is that limit's page; a first pass a fallback answered — the words as written, the nearest words — stands as the search's own answer, unblended; and the arm is refused, before a question is asked, where a chunk of a database waits for its normalised words (`capsa index` makes them). **No figure stands here**: a run on `testdata/smoke` answers through both arms and measures nothing — three concepts are no corpus. A row of each is asked of a stand and written here with its day; until then the word search of the product reads neither.

```bash
capsa eval run --mode fts --corpus <a bundle> --questions <a file> --arm dual-token,prf-words
```

## The arm of the acronyms, landed and not yet measured (2026-12-31)

**Landed, nothing moved.** The hypothesis E03: a question and a document name one thing differently — the acronym in one, the long form in the other. A table `acronyms` holds each bundle's pairs, read out of the concepts' text at an import by the two Schwartz–Hearst patterns — `Long Form (ACRO)` and `ACRO (Long Form)` — with no model in it, in the import's own sequence; `capsa index` makes it for a bundle imported before. An acronym is two to six capital letters; a long form has as many words at least as the acronym has letters and digits and at most the lesser of twice as many and five more, its initials spelling the acronym in order over the function words between. `--arm acronyms` asks the search as the run's mode names it, with the question grown by the long form's words of each acronym-shaped term the table knows — the acronym kept, the table read under the token's restriction by base as on every read; a question the table grows nothing is answered as the search answers it. **No figure stands here**: the row of the arm is asked of the stand and written here with its day; until then no search of the product reads the table.

```bash
capsa eval run --corpus <a bundle> --questions <a file> --arm acronyms
```

## The vector index over halfvec at 2,048 dimensions (2026-12-30)

**The engine's figure, not the product's.** Above 2,000 dimensions the store builds the vector index over `embedding::halfvec(n)` — pgvector's index takes up to 2,000 dimensions over `vector` and 4,000 over `halfvec` — so the candidates come in half precision's order and the page is the index's ([postgresql.md](postgresql.md), the row of `chunks_by_vector`). What that costs in recall was asked of the engine alone, on a throwaway server: no bundle, no chunk and no model — one table of one vector column, and the store's statement as it stood that day: the order's expression over the vector as it stands, the three settings of the search's transaction, the page of ten. It is not a figure of the product on a corpus, and it is not set against the SciFact rows above.

**The conditions.** The day 2026-12-30; the extensions the database image pins ([Dockerfile.db](../Dockerfile.db): PostgreSQL 17, pgvector 0.8.7) in a container of its own; one table of **50,000 random vectors of 2,048** — each coordinate uniform from −1 to 1 — and **100 random queries** of the same make; the HNSW index over `(embedding::halfvec(2048)) halfvec_cosine_ops`, built in 55 s, 386 MB — the full vectors stay in the table, out of the index; in the transaction `hnsw.ef_search` 100, `hnsw.iterative_scan` `strict_order` and `hnsw.max_scan_tuples` 20000, the product's three; the page of ten. The truth of a query is the exact scan over the full vectors (`<=>` on `vector`, no index): its first ten by distance, then by id. Since 2026-12-31 the store's expression is `l2_normalize(embedding)::halfvec(n)` — a unit vector before the cast, which half precision needs for a vector of a large component ([postgresql.md](postgresql.md), the row of `chunks_by_vector`); the cosine distance is the same for a vector and its unit vector, and the figure was not taken again.

**The figures** — recall at 10, the share of the truth's ten that a statement's first ten hold; the mean over the 100 queries:

| The statement | Recall@10 |
|---|---|
| The page by the index, at half precision — the product's statement above 2,000 | 1.0000 |
| The same page re-ranked by the full vectors over the index's first hundred | 1.0000 |
| The exact scan at half precision, no index | 1.0000 |

The page holds the truth's ten on every query: 1.0000 at the least and at the most. Both of the index's statements ran as the index's own — `Index Scan`, ordered by `embedding::halfvec(2048) <=> …` — so the graph gave the order. The hundred queries, four statements each, took 3 min 18 s, the two exact scans over the full vectors most of it: written once, and no figure of the product.

**What they say, and what the set cannot say.** On this set half precision's order loses nothing: a coordinate rounded to half precision moved no vector across a query's cut, in the exact scan and in the index's. **The set cannot show a loss.** Random vectors have no neighbourhoods — none is a near-duplicate of another — so a small error in a distance moves none across the cut; a model's vectors stand otherwise, where chunks of one text lie close together and a small error can move one across another. The figure is the ceiling, not a figure of a model's vectors through the product; none of those is measured. **No default is moved by it, and nothing is built on it.** A re-rank of the page by the full vectors — the index's first hundred, ordered again in full precision — buys nothing here, 1.0000 against 1.0000, so it is not built on this figure; it is built when a model's vectors, measured through the product, show a loss it buys back.

## The method

**Measured through the product.** A figure is the answer of the search an agent gets — the call `memory_search` makes, in process (`capsa eval run`) or over `/mcp` — never a spike's own loader. The import is the product's, the chunker is the OKF one, and the scorer is `internal/eval`, the definitions of `scripts/recompute_agentops.py`. An arm that names a reranker (`--rerank MODEL`) asks for it on every question, whatever the switch of the mode says; its JSON names the model only when an answer came in its order, and a run where none did exits 1.

**The corpora.** (1) A private OKF bundle — 899 files imported as 898 concepts, 5,758 chunks, 534 edges — and its 75 blind questions, written by an agent that knew none of the retrieval methods: 70 answerable, each with one gold file, and 5 unanswerable. One of the 70 names a gold file the corpus does not hold (q15, `exact`; measured 2026-12-09): no arm can find it, so a recall figure's ceiling is 69 of 70. The denominator stays 70. The question set is not published. Two gold sets exist, *strict* (the file the author named) and *lenient* (any file that contains the answer); every figure here is on the strict one. Six categories: exact (15), morph (15), paraphrase (15), xling (10), multi (10), current (5). One question of 70 is 1.4 points. (2) LoCoMo: ten conversations, 272 sessions, 5,882 turns, 1,986 questions — 1,535 answerable and 446 adversarial — asked per conversation and pooled; the answer quality on a seeded sample of 160 questions. (3) Two test sets of BEIR: NFCorpus (323 questions, 3,633 documents, 5,897 chunks) and SciFact (300, 5,183, 7,608). (4) RuBQ 2.0: 56,952 paragraphs of Russian Wikipedia as 67,357 chunks, 2,138 questions.

**The public corpora are built by a command in the repository.** `python3 scripts/public_benchmark.py prepare --out DIR` ([scripts/public_benchmark.py](../scripts/public_benchmark.py)) downloads the two archives of BEIR, refuses one that differs from its pinned SHA-256, and writes an OKF v0.3 bundle a corpus: every document one concept of type `Document` — its text under its title's heading, listed in the bundle's `index.md` — with the test questions and their judgments beside it, as `capsa eval run` reads them. The same archive gives the same bytes. `capsa import --dir DIR/<set>/corpus --slug <set>` is the import, the product's own; no prepared bundle is committed to the tree. SciFact, as the command writes it, is published as a bundle anyone can clone: [`svetlovtech/capsa-eval`](https://github.com/svetlovtech/capsa-eval), at the tag `v0.1.0`. Its `scifact/` holds the bundle under `corpus/`, the test questions in `questions.json`, their judgments in `qrels.json`, and `NOTICE.md` beside them: the attribution and the two licences. The corpus, the questions and the judgments are byte for byte what the command wrote on 2026-12-13. On a clone, `capsa import --dir capsa-eval/scifact/corpus --slug scifact` is the import and `capsa eval run --corpus capsa-eval/scifact/corpus --questions capsa-eval/scifact/questions.json --slug scifact` the measure. The licences are the corpora's own, and two sources disagree on SciFact's: its own card (the `LICENSE.md` of its repository, read on 2026-12-13) puts the abstracts under ODC-By 1.0 and the claims under CC BY 4.0, and the paper of BEIR names CC BY-NC 2.0. A bundle of SciFact is published with attribution to its authors and never without it, and a reader of it is told of the two. NFCorpus is «free to use for academic purposes» alone (its site, read on 2026-12-13): a figure of it may be published; its bundle and its questions may not, and it is not published — the command builds the bundle for anyone, on the machine that measures.

**The metrics.** R@k is file-level recall: a hit is a gold file among the first *k* distinct files of an answer. MRR@10 is the mean reciprocal rank of the first hit over the answerable questions, zero for a miss. nDCG@10 (BEIR) keeps the order of a document's first hit. The answer accuracy (LoCoMo) is a judge's verdict, `CORRECT` or `WRONG` — a generative model the harness calls ([scripts/locomo.py](../scripts/locomo.py) `judge`), never capsa. Paired counts (W / T / L) set two arms' answers side by side, question by question.

**The passage judgment.** A hit on the right file can open the wrong section: two headings followed by the same words, or one sentence in two sections of a file. An example may therefore name its passage: a `heading` — the section's text as the file writes it — and a fact the right excerpt contains; either names the excerpt. `capsa eval run` judges each hit of such an example at run time, by text alone: no model is called. A hit is right when it is a gold file whose breadcrumb is the heading or ends with it, or whose text contains the fact — letters' case and whitespace aside. What the raw file records is a flag a hit, never a text; a hit list without flags — a kept answer of a path-only run, or one written before the judgment — scores by file alone. The passage figures — R@1, R@3, R@5, R@10 and MRR@10 at the same cutoffs — are read over the examples judged by passage alone, whose count (`judged`) stands beside them, and a hit there is the gold file judged by its first hit, the excerpt an answer opens on: a file whose first chunk opens the wrong section is no passage hit, whatever a later chunk of it holds. They count what an agent is shown, not what the file holds; they move no figure by file and judge no arm but by its answers; the arms — the product's, a fusion's, a prior's — are all scored by this one rule. `capsa eval compare` lists, by id alone, the questions whose right file is among the first five with a wrong excerpt, in each document. No passage figure of a real corpus stands in this document yet; the synthetic fixtures that hold the judgment are in `internal/eval/testdata/passage/`.

**The splits.** A public corpus's figure is the whole corpus's. `eval/splits/<set>.json` says, before any run, which 20 % of a corpus's questions is dev — where a recipe may be tuned — and which is holdout — where its number is read: seed 42, stratified by the category and, on LoCoMo, by the conversation (`scripts/eval_split.py`). One answerable question is 0.08 points of R@5 on LoCoMo, 0.4 on NFCorpus and on SciFact.

**The gate.** A threshold is written before a run, never after its result is known. `capsa eval compare` exits 1 when R@5 or MRR@10 dropped by more than `--max-drop-r5` questions — 1 by default, the noise of a second import; 0 for a gate on one import. `--gate FILE` judges the holdout by a file committed before the run it judges; the run records its SHA-256 and refuses another content.

**The verdict of a paired comparison (2026-12-29).** The paired counts said how many questions moved and never whether the stand could tell: on seventy questions one question is 1.4 points. `capsa eval compare` carries four figures beside them, read at the cut of five over W wins (the questions the after document found within five and the before one did not), L losses (the other way) and n answerable questions. `sign` is the exact two-sided sign test: p = min(1, 2 · Σᵢ C(W+L, i) / 2^(W+L)), the sum up to the lesser of W and L. `interval` is the ninety-five percent interval of the paired difference of proportions, after less before, in points, by Newcombe's method 10 (1998, *Statist. Med.* 17:2635 — a Wilson score interval for each margin, joined by the phi coefficient with its continuity correction): a closed form, no resampling and no seed. `mde` is the minimum detectable effect — the smallest difference the stand tells from none at a test of five in a hundred, two-sided, and eighty in a hundred of power: (z of 0.975 + z of 0.8) · √(π/n) with π = (W + L)/n, in points and in questions — printed with `underpowered` when |W − L| is under it. In questions it is 2.8016 · √(W + L), the discordant pairs' alone: on seventy questions the sign test is under 0.05 from (6, 0), (8, 1), (10, 2), (12, 3), and at each of those the MDE is the stricter — 6.9, 8.4, 9.7 and 10.9 questions against gains of 6, 7, 8 and 9 — so a gain reads from (8, 0), (9, 0), (11, 1), (13, 2), (15, 3). The fourth figure is the W and L of each category beside its n, when both documents carry the category of every id; a document written before 2026-12-29 leaves them absent. The words say **a gain** or **a regression** only where p is under 0.05 **and** the difference is not under the MDE; everything between is *not distinguishable on this stand*, whatever the count — fifty uncorrected tests on one stand give a 92 percent chance of a false promotion (1 − 0.95⁵⁰), and the counts by category are diagnostics, never gates. **A change is refused when a category loses three questions net**, a rule of this method over the printed counts — the exit code keeps its own: a drop beyond `--max-drop-r5` is a drop whatever the words say. `capsa eval replay DIR…` reads the `last.json` documents under directories — and their immediate subdirectories', a file as it is — and prints the four figures of every pair that scored the same questions, with the days of their documents: a ledger of what was kept, and no search is asked.

**Distinct files.** R@k counts a hit wherever the gold file sits among the first *k* **distinct files** of an answer (`internal/eval/score.go`: the rank of the gold among the distinct paths of the fifty hits of a `limit: 50` call). `memory_search` answers chunk hits, ten by default ([mcp.md](mcp.md) §6), and `diversify` keeps one chunk of a concept among the first eight hits, so the eight first of the page the tool answers by default are eight distinct files whenever its candidate pool holds them. The table's cuts are read from answers of fifty hits, whose candidate pool (`limit × 4`, [design.md](design.md) §3: 200 candidates) is wider than a page of ten asks (40), and each pool is re-scored on its own: the default page's own figures are not measured here, and its cut at ten is neither the table's nor bounded by it.
