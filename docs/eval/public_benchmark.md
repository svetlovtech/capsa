# BEIR retrieval through capsa

NFCorpus asks for medical literature relevant to a non-specialist's question.
SciFact asks for abstracts that support or refute a scientific claim. Each run
imports the full corpus into its own empty HelixDB. Only queries in the BEIR
test judgments are scored. The test judgments never enter the searchable corpus.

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
docker run -d --name capsa-beir-ollama -p 127.0.0.1:11434:11434 ollama/ollama:0.40.21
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
