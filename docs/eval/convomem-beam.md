# ConvoMem and BEAM session retrieval

## Reproduce

```sh
python3 scripts/beam.py --cache cache/beam --out beam
python3 scripts/convomem.py --cache cache/convomem --out convomem --size 30
python3 scripts/conversation_baselines.py --repo . --prepared beam --out beam-baselines.json
python3 scripts/group_eval.py --prepared beam --arm fts --out result-beam-fts
```

Use `--arm vector` or `--arm rerank` and the endpoints described in [LongMemEval-S](longmemeval.md) for the other arms. Substitute the ConvoMem prepared directory for its runs. `--sample` on the ConvoMem converter selects one pinned preference batch. The full converter checks each of 825 pinned source files and retains only cases whose declared and actual context size both match. Each released session or conversation is one Markdown concept. Only BEAM supplies session time anchors. Neither release provides an independent as-of timestamp for these questions.

BEAM's 100K tier contains 20 conversations and 400 source questions. All 20 groups enter the run, comprising 2,127 session files, 355 answerable questions and 40 abstentions. Five questions lack a resolvable source message. The ConvoMem pilot has seven 30-document groups and 97 questions. Three further cases labelled 30 in that batch actually contain 200 conversations. The pilot covers one category of evidence.

## Product measurements

Every query searches its own graph. Each arm requests 50 concept paths and rejects mode fallbacks or an incomplete index. Recall counts a hit when any gold file occurs in the first k. MRR@10 gives credit to the first such file. The denominator is the number of answerable questions. The model pair is multilingual-e5-small (384 dimensions) and mmarco-mMiniLMv2-L12-H384-v1. [GitHub Actions run with per-arm reports](https://github.com/svetlovtech/capsa/actions/runs/47832475854).

| Set | Arm | R@5 % | R@10 % | MRR@10 |
| --- | --- | ---: | ---: | ---: |
| BEAM-100K | fts | 66.76 | 75.21 | 0.5167 |
| ConvoMem size 30 pilot | fts | 98.97 | 98.97 | 0.9510 |
| ConvoMem size 30 pilot | rerank | 98.97 | 100.00 | 0.9331 |
| ConvoMem size 30 pilot | vector | 100.00 | 100.00 | 0.9227 |

The literal grep counts case-folded occurrences of query terms using the LoCoMo rule. The random result is exact for five distinct uniformly drawn documents and each question's actual gold count. The converter outputs and the commands above reproduce the following baselines.

| Set | Random R@5 % | Grep R@5 % | Grep R@10 % | Grep MRR@10 |
| --- | ---: | ---: | ---: | ---: |
| BEAM-100K | 10.38 | 15.49 | 24.23 | 0.0762 |
| ConvoMem size 30 pilot | 31.03 | 34.02 | 55.67 | 0.2256 |

## Published comparison and licences

Basic Memory reports recovery of expected evidence on a 274-question size-10 ConvoMem sample. Its published retrieval table has a different context size and scoring unit. The BEAM section of its benchmark README describes answerer and rubric scoring. We found no matching published Basic Memory retrieval-only result for the full 100K tier or size 30. [Matrix v2](https://github.com/basicmachines-co/basic-memory/blob/main/benchmarks/benchmarks/results/matrix-v2-summary.md) and [harness README](https://github.com/basicmachines-co/basic-memory/blob/main/benchmarks/README.md), checked 2026-12-07.

| Published ConvoMem size 10 | Recall@5 | Recall@10 | MRR |
| --- | ---: | ---: | ---: |
| Basic Memory local | 0.982 | 0.996 | 0.929 |
| Literal grep | 0.954 | 1.000 | 0.863 |

The [ConvoMem dataset card](https://huggingface.co/datasets/Salesforce/ConvoMem) declares CC BY-NC 4.0. Basic Memory's benchmark README labels ConvoMem Apache-2.0. The [BEAM repository](https://github.com/mohammadtavakoli78/BEAM/tree/b2da22eac88bb0874c64665f13457eb99835774a#license) lists MIT for code and CC BY-SA 4.0 for data. Checked 2026-12-07. The upstream corpora are downloaded separately from capsa.

These numbers describe one run with one embedding model. A context size does not measure question difficulty; evidence categories and the number of gold items differ. BEAM-100K is the smallest tier of a benchmark designed to extend to millions of tokens.
