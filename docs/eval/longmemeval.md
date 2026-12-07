# LongMemEval-S session retrieval

Each question sees its released haystack in a fresh HelixDB instance. A dated transcript is one Markdown concept. The importer indexes chunks and the answer returns distinct concepts. The filenames are hashes of the dated transcript bytes, so a filename gives away neither the gold label nor the original session identifier. Identical dated sessions can share a file. Multiple occurrences of a source ID map to every matching dated file within that haystack.

## Reproduce

```sh
python3 scripts/longmemeval.py --cache cache --out prepared --questions 500
python3 scripts/group_eval.py --prepared prepared --arm fts --out result-fts
python3 scripts/group_eval.py --prepared prepared --arm vector --out result-vector
python3 scripts/group_eval.py --prepared prepared --arm rerank --out result-rerank
```

The converter takes Python 3.11+, and checks the SHA-256 of the pinned [LongMemEval-S release](https://huggingface.co/datasets/xiaowu0162/longmemeval). The product runs need Go and Docker. The vector runs use the configured embeddings endpoint and the reranked run also needs the configured cross-encoder. The [first measurement](https://github.com/svetlovtech/capsa/actions/runs/47832314663) uses `intfloat/multilingual-e5-small`, 384 dimensions, recipe v1 and `query: ` / `passage: ` prefixes, with `cross-encoder/mmarco-mMiniLMv2-L12-H384-v1` on the reranked arm. Raw data stays outside Git. Sources checked 2026-12-07.

## First stratified slice

The first 100 questions use proportional quotas over six types, with ties and membership fixed by the converter. Eight abstentions have no gold answer. Recall is the percentage of answerable questions with at least one gold session in the top k; MRR@10 uses the first such session. The random top-5 baseline averages the exact chance of drawing any gold file without replacement in each question's own haystack (17.97%). For one gold file among forty it would be 12.5%.

| Type | Answerable / total | FTS R@5 % | FTS R@10 % | FTS MRR@10 | As-of R@5 % | Later sessions / later gold |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| all | 92/100 | 93.5 | 96.7 | 0.857 | 85.9 | 440/19 |
| multi-session | 25/27 | 100.0 | 100.0 | 0.870 | 100.0 | 0/0 |
| knowledge-update | 13/16 | 100.0 | 100.0 | 0.962 | 100.0 | 2/0 |
| single-session-preference | 6/6 | 50.0 | 66.7 | 0.396 | 50.0 | 0/0 |
| single-session-assistant | 11/11 | 100.0 | 100.0 | 1.000 | 100.0 | 0/0 |
| single-session-user | 12/14 | 100.0 | 100.0 | 0.958 | 100.0 | 0/0 |
| temporal-reasoning | 25/26 | 88.0 | 96.0 | 0.789 | 60.0 | 438/19 |

The as-of column removes returned sessions whose timestamp exceeds the question timestamp and keeps the original order. The product was asked for up to 50 distinct hits. The counts of later sessions include every candidate, including the abstention groups. The per-question counts, ranks and denominator are in the run's `summary.json`. In this slice, excluding future-dated sessions removes useful evidence: 19 gold session occurrences are dated after their question by the source. The data alone cannot distinguish an erroneous timestamp from an erroneous gold link.

The full run includes the remaining 400 questions in four disjoint parts. [Remaining-question run](https://github.com/svetlovtech/capsa/actions/runs/47833824579).

## Published comparisons

Basic Memory reports retrieval alone on a different stratified sample of 60 questions from the same S variant. Its local provider reported R@5 0.951, R@10 0.951 and MRR 0.900. Its literal grep scored 0.846, 0.937 and 0.832. Their harness measures the expected evidence retrieved; capsa counts a hit when any gold session occurs in the first k. The samples and the units differ. [Basic Memory matrix, retrieval section](https://github.com/basicmachines-co/basic-memory/blob/main/benchmarks/benchmarks/results/matrix-v2-summary.md), checked 2026-12-07.

The LongMemEval authors tested commercial assistants on 97 shorter histories of 3–6 sessions and scored the final answers. With GPT-4o, ChatGPT answered 57.73% correctly, Coze 32.99% and offline reading 91.84%. These measurements include the answerer and evaluation of its answer. A retrieval score measures access to evidence. [Original paper, Figure 3(a)](https://arxiv.org/html/2410.10813v2), checked 2026-12-07.

The question types differ in difficulty and evidence count. A few dozen sessions supplied for a single question cannot establish how well a product remembers a year's use. These runs use one embedding model and one cross-encoder.
