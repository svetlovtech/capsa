# RuBQ 2.0 paragraph retrieval

This benchmark asks the service behind `memory_search` to find answer-bearing
paragraphs in one bundle. Each arm imports the same 56,952 paragraphs from
9,105 Russian Wikipedia pages into its own disposable HelixDB graph, where
capsa stores them in plaintext.

## Corpus and questions

The converter downloads three SHA-256-verified JSON files from the authors'
pinned release. Each paragraph becomes one OKF concept. The source records
carry a paragraph UID, a Wikipedia page ID and text. The converter uses those
IDs to make the title and keeps each paragraph separately addressable.
[RuBQ 2.0 release and licence](https://github.com/vladislavneon/RuBQ/tree/fade3eae6a4807c35b19cfce20dfa805fc8c0cdf) ·
[Hugging Face paragraph data card](https://huggingface.co/datasets/d0rj/RuBQ_2.0-paragraphs)

A question's gold is its published `paragraphs_uids.with_answer` intersected
with the paragraph collection. `all_related` also contains passages without an
annotated answer. The prepared set pools the development and test splits,
retains the source query tags as categories, and asks the Russian text verbatim.
The source and dataset card list CC BY-SA 4.0 as checked on 2026-12-05.

| Split | Source questions | Scored | Excluded without gold |
| --- | ---: | ---: | ---: |
| Development | 580 | 444 | 136 |
| Test | 2,330 | 1,694 | 636 |
| Total | 2,910 | 2,138 | 772 |

Every cited answer-bearing paragraph UID resolved. The 772 excluded questions
had an empty answer-bearing paragraph list.

## Results

The [four-arm run](https://github.com/svetlovtech/capsa/actions/runs/47572033697)
on [`d6bad8d`](https://github.com/svetlovtech/capsa/commit/d6bad8ddd5c83a6152b4e3bb033b0caa5c14c228)
started on 2026-12-06 at 00:35 MSK (2026-12-05 at 21:35 UTC). Each arm
started from a fresh HelixDB 3.9.0 graph (container tag `v0.0.21`) with the
Compose recipe's 5 ms WAL flush interval, imported 56,952 paragraphs as
67,357 searchable chunks and ran all 2,138 questions in the requested mode.

| Arm | R@5 | R@10 | MRR@10 |
| --- | ---: | ---: | ---: |
| Random | 0.01494% | 0.02987% | 0.00008751 |
| [BM25](https://github.com/svetlovtech/capsa/actions/runs/47572033697/job/145836823496) | 40.1% | 50.3% | 0.286 |
| [BM25 with Russian normalisation](https://github.com/svetlovtech/capsa/actions/runs/47572033697/job/145836823174) | 52.2% | 63.0% | 0.366 |
| [Vector](https://github.com/svetlovtech/capsa/actions/runs/47572033697/job/145836823511) | 57.3% | 62.0% | 0.462 |
| [Vector + reranker](https://github.com/svetlovtech/capsa/actions/runs/47572033697/job/145836823465) | 59.5% | 63.5% | 0.493 |

Russian normalisation increased R@5 by 12.1 percentage points, R@10 by 12.7
percentage points, and MRR@10 by 0.080 on this dataset. Reranking increased
vector R@5 by 2.2 percentage points and MRR@10 by 0.031. Normalised BM25
reached 63.0% at rank ten, one percentage point above vector search alone.

The earlier normalised BM25 run on
[`f98e05e`](https://github.com/svetlovtech/capsa/commit/f98e05efe21c288099b6294b638e6f7de71098e9)
at HelixDB's default WAL flush interval reported the same scores. Its plain
BM25 job reached the original 45-minute runner limit.
[Initial measurement](https://github.com/svetlovtech/capsa/actions/runs/47568832336)

## Protocol

R@5 and R@10 are the fractions of scored questions with at least one gold
paragraph in the first five or ten distinct concept paths. MRR@10 averages the
reciprocal rank of the first gold path, with zero for a miss. The chance
baseline draws distinct paragraphs uniformly from the full bundle and computes
the expected metrics analytically for each question's number of gold
paragraphs.

The two BM25 arms change only `CAPSA_FTS_NORM`. Vector search uses
`intfloat/multilingual-e5-small` with 384 dimensions, recipe v1, and the model's
`query: ` and `passage: ` prefixes. The reranked arm passes capsa's candidates to
`cross-encoder/mmarco-mMiniLMv2-L12-H384-v1`. The workflow pins the local
Text Embeddings Inference image and both model revisions.
[Embedding model](https://huggingface.co/intfloat/multilingual-e5-small/tree/614241f622f53c4eeff9890bdc4f31cfecc418b3) ·
[Reranker](https://huggingface.co/cross-encoder/mmarco-mMiniLMv2-L12-H384-v1/tree/1427fd652930e4ba29e8149678df786c240d8825) ·
[Measurement workflow](../../.github/workflows/eval-rubq.yml)

The 2026-12-06 literature check found published RuBQ retrieval results in
ruMTEB and RusBEIR. Both use a deduplicated collection of 56,826 paragraphs.
RusBEIR lists 1,692 questions, and ruMTEB reports 2,845 examples in its retrieval
split. The table compares capsa's runs and the chance baseline for this
56,952-paragraph, 2,138-question protocol. The literature check found no
published run on this exact combination of corpus, question set and metrics.
[ruMTEB, appendix A.3.7](https://aclanthology.org/2025.naacl-long.12.pdf#page=16) ·
[RusBEIR dataset inventory](https://github.com/kaengreg/rusBeIR)

The evaluation measures retrieval of Wikipedia passages for factoid questions.
Conversations, changing facts in personal memory, and long-document retrieval
require their own datasets. The normalisation comparison covers the Russian
morphology in these questions and passages.

## Reproduce

From a clone, Python 3.11 or later rebuilds the corpus and question set in a
fresh directory. Keep the downloaded and generated data outside tracked files.

```bash
python3 scripts/rubq.py prepare --out .local/rubq-prepared
```

With Docker and the Go toolchain, run the two word arms.

```bash
for arm in fts fts-norm; do
  python3 scripts/rubq.py run --arm "$arm" --prepared .local/rubq-prepared --out ".local/rubq-$arm"
done
```

Set `CAPSA_EMBEDDINGS_BASE_URL`, `CAPSA_EMBEDDINGS_MODEL`, and
`CAPSA_EMBEDDINGS_DIM` for a vector run. Set `CAPSA_RERANK_BASE_URL` and
`CAPSA_RERANK_MODEL` for the reranked run. Use `--arm vector` or `--arm rerank`
with a fresh output directory. Each run writes a `summary.json` with the
binary commit, timestamp, graph image digest and measured metrics. The workflow
shows endpoint setup and the exact evaluation parameters.
