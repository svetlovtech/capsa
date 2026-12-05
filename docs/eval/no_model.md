# Provider calls during import, search and MCP reads

The probe imports the BEIR NFCorpus collection into a disposable HelixDB
graph, which stores it in plaintext. It runs the test questions through
`capsa eval run --mode vector --rerank none` and then reads twenty concepts
using authenticated `memory_get` calls over `/mcp`.
[BEIR corpus preparation](public_benchmark.md)

## Measured run

The [NFCorpus provider count](https://github.com/svetlovtech/capsa/actions/runs/47569657434)
started at 00:10 MSK on 2026-12-06 (21:10 UTC on 2026-12-05) on capsa
[`2eb2d01`](https://github.com/svetlovtech/capsa/commit/2eb2d01780bbfe36ee9d6f8be1a4acd0c7a546d5)
with HelixDB v0.0.21. It imported 3,633 documents, indexed 5,897 chunks at
64 dimensions and asked 323 test questions.

| Phase | Embedding calls |
| --- | ---: |
| Import | 93 |
| Vector queries | 323 |
| Startup | 0 |
| 20 MCP reads | 0 |

The endpoint counted zero generative requests, zero reranker requests, and
6,170,158 bytes across all request bodies. The earlier run used an identical
vector for every input and recorded the same counts and request body bytes.
[Counter output](no_model_nfcorpus.json) ·
[Earlier run](https://github.com/svetlovtech/capsa/actions/runs/47568832196)

## What the counter measures

The counting endpoint serves deterministic, nonzero vectors and records HTTP
requests by route, plus the number of bytes in request bodies. It rejects and
counts chat, completion and other recognised generation routes. The report
separates embedding calls during import, query, server startup and MCP reads.
Reranker routes form their own class. The run leaves the optional
`CAPSA_RERANK_BASE_URL` unset.

The count covers requests to the configured loopback endpoint. A model used by
the agent on the MCP client side is outside the measurement. The vectors
exercise the request path and are unsuitable for scoring retrieval quality.

## Reproduce

From a clone with Python 3.11 or later, Docker and the Go toolchain:

```bash
python3 scripts/no_model.py
```

The script starts its own HelixDB and HTTP endpoint on loopback. It requires no
provider key or external model service. Its JSON appears on stdout and in
`docs/eval/no_model_run.json`. Pass `--out` to retain a separate result. A
detected generative request makes the command exit nonzero.

## Proposed README wording

> The NFCorpus provider-count benchmark measures zero generative calls through
> capsa's import, vector search and MCP read paths. Embedding calls are counted
> separately.
