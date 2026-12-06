# BEIR retrieval through capsa

NFCorpus asks for medical literature relevant to a non-specialist's question.
SciFact asks for abstracts that support or refute a scientific claim. Each run
imports the full corpus into its own empty HelixDB. Only queries in the BEIR
test judgments are scored. The test judgments never enter the searchable corpus.

## Results on 2026-12-05

With the local MiniLM model, the first five results contained a relevant
document for 64.4% of NFCorpus questions and 75.3% of SciFact claims. On the
same splits, word search reached 61.6% and 72.7%, respectively.

| Test split | capsa search | R@5 | R@10 | MRR@10 | capsa nDCG@10 | Published BM25 nDCG@10 | Run |
| --- | --- | ---: | ---: | ---: | ---: | ---: | --- |
| NFCorpus · 323 questions | Word | 61.6% | 68.1% | 0.497 | 0.29745 | 0.325 | [Output](https://github.com/svetlovtech/capsa/actions/runs/47534480485/job/145718751870) |
| NFCorpus · 323 questions | Vector | 64.4% | 70.6% | 0.522 | 0.32486 | 0.325 | [Output](https://github.com/svetlovtech/capsa/actions/runs/47534480485/job/145718751634) |
| SciFact · 300 claims | Word | 72.7% | 79.0% | 0.605 | 0.64156 | 0.665 | [Output](https://github.com/svetlovtech/capsa/actions/runs/47534480485/job/145718751817) |
| SciFact · 300 claims | Vector | 75.3% | 81.3% | 0.635 | 0.67097 | 0.665 | [Output](https://github.com/svetlovtech/capsa/actions/runs/47534480485/job/145718751864) |

All four jobs used Ubuntu 24.04 runners, checkout `9dbd1fe3dc10c4717612f43e0420090fb548e06a`
and HelixDB v0.0.21, image digest
`sha256:fad31d89f5d5b9236cca1bd7ede69a0dc55212679d87b14968efc45a252d77d3`.
Ollama 0.40.21 served `all-minilm:22m` locally on CPU at 384 dimensions, model
digest `1b226e2802dbb772b5fc32a58f103ca1804ef7501331012de126ab22f67475ef`.
All 5,897 NFCorpus chunks and all 7,608 SciFact chunks were indexed in their
vector arms. Every test query used its requested search mode. The hosted
default model was outside this public, key-free run. [Run and per-arm artifacts](https://github.com/svetlovtech/capsa/actions/runs/47534480485)

Over dev and over holdout — a committed split of each set — the vectors move by +3 questions of R@5 on
NFCorpus and −2 on SciFact, the words by one and by none: [holdout.md](holdout.md).

## Reproduce

Use a Linux Docker host, Git, Go (the toolchain in `go.mod`), curl and Python
3.11 or newer. From the checked-out measurement revision, prepare both datasets
with one command. Use a fresh directory for each set of outputs.

```bash
python3 scripts/public_benchmark.py prepare --out beir-data
bash scripts/public-benchmark.sh nfcorpus fts beir-data results/nfcorpus-fts
bash scripts/public-benchmark.sh scifact fts beir-data results/scifact-fts
```

For the local CPU vector runs, start Ollama in a separate terminal or container.
The commands below use its OpenAI-compatible endpoint on loopback.

```bash
docker run --rm -d --name capsa-beir-ollama -p 127.0.0.1:11434:11434 ollama/ollama:0.40.21
docker exec capsa-beir-ollama ollama pull all-minilm:22m
export CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1
export CAPSA_EMBEDDINGS_MODEL=all-minilm:22m CAPSA_EMBEDDINGS_DIM=384
bash scripts/public-benchmark.sh nfcorpus vector beir-data results/nfcorpus-vector
bash scripts/public-benchmark.sh scifact vector beir-data results/scifact-vector
docker stop capsa-beir-ollama
```

Each launcher starts a separate database because `capsa eval run` searches every
bundle it can see. It calls the same Go service as `memory_search`, in process,
with 50 chunk hits, wrapping plain Markdown, recipe v1, the default tokenizer,
and reranking disabled. It keeps the product report, raw ranked paths, image
digest, commit and graded score. It rejects a fallback on any vector query or a
partially indexed vector corpus.

## What the scores mean

The product's R@5 and R@10 are the percentages of test questions for which
**at least one** relevant document appears in the first five or ten distinct
paths. MRR@10 uses the reciprocal rank of the first relevant path and assigns
zero for a miss. Every positive relevance grade qualifies. NFCorpus in
particular can have many relevant documents per question.

For a like-for-like metric beside the published BM25 baseline,
`public_benchmark.py score` also calculates nDCG@10. It preserves the order of
each path's first hit, discounts the original test relevance grades by
`log2(rank + 1)`, and divides by the ideal ranking of that query before
averaging. The BEIR paper reports BM25 nDCG@10 of 0.325 on NFCorpus and 0.665
on SciFact. These are the authors' published test runs. [Thakur et al.,
Table 2, consulted 2026-12-05](https://arxiv.org/pdf/2104.08663#page=7)

The reference BM25 indexes documents. capsa indexes chunks and its scorer
collapses repeated hits to document paths. A document's title becomes a
Markdown heading; HelixDB's default BM25 indexes chunk text, tokenizes runs
of letters and digits, and applies no stemmer. The BEIR Elasticsearch analyzer
and field treatment differ. Document length, chunk boundaries and tokenization
can all affect these results.

## Scope

These two English test sets establish performance for the named corpus, model,
embedding recipe and product revision. They cannot rank all embedding models,
predict performance on another language or private knowledge base, or measure
answer generation, agent decisions, costs or end-user MCP latency.

## Data and licenses

The preparation script pins the original BEIR ZIPs by SHA-256. NFCorpus has
3,633 documents and 323 test queries; SciFact has 5,183 documents and 300 test
queries. The adapter preserves the title and text of each document and derives
gold paths from `qrels/test.tsv`. [BEIR dataset catalogue, consulted
2026-12-05](https://github.com/beir-cellar/beir#beers-available-datasets)

- **NFCorpus.** BEIR labels its distribution CC BY-SA 4.0. The original
  NFCorpus authors specify academic use and refer other uses of the included
  NutritionFacts.org material to its terms and author. [BEIR data card](https://huggingface.co/datasets/BeIR/nfcorpus)
  · [Boteva et al., original terms and citation](https://www.cl.uni-heidelberg.de/statnlpgroup/nfcorpus/)
- **SciFact.** BEIR labels its distribution CC BY-SA 4.0. AllenAI licenses
  its claims and evidence annotations under CC BY 4.0 and the S2ORC abstract
  corpus under ODC-By 1.0. [BEIR data card](https://huggingface.co/datasets/BeIR/scifact)
  · [AllenAI data licenses](https://github.com/allenai/scifact/blob/master/LICENSE.md)
