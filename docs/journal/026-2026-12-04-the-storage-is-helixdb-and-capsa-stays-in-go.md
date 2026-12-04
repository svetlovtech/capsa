# 026. The storage is HelixDB, and capsa stays in Go (2026-12-04)

## Context

The owner's direction of 2026-12-04, in the order it came: «HelixDB
используется как есть» — the standalone server, not a mode of ours; «Capsa -
это MCP сервер который делает подключение понятным и простым»; «Как хранить -
не сказано, но мы выбрали формат. OKF» — the format is chosen and is adapted
to the store; «Не делать скелет а сразу переделать»; and, on the language,
after the question "Golang или Rust": «MCP+WebGUI на Golang пишем». What he
wants from it is "All in 1": vectors, a graph and BM25 in one engine, files
held beside them, and one image to run.

**What the engine gives, measured before the decision.** A spike on the
image `ghcr.io/helixdb/helix-db:v0.0.21` (CLI 3.9.0), not through the
product: the benchmark's 75 questions over 5,758 chunks with `qwen8-1024`
vectors. HNSW finds **R@1 47.1 %, R@3 67.1 %, R@5 75.7 %, R@10 82.9 %, MRR
0.594** — the exact search's own numbers to the decimal; p50 16.7 ms, p95
22.2 ms; recall@10 against the exact 100 %, recall@100 97.3 %. The text
index (BM25): 30.0 / 50.0 / 58.6 / 67.1 %, MRR 0.419; p50 6.3 ms. A
reciprocal-rank fusion of the two (20 + 20): 45.7 / 77.1 / 81.4 / 82.9 %,
MRR 0.614. A walk of the OKF links (534 over 897 files) and a search inside
the neighbourhood found the answer in 2.9 % of the answerable questions. So
the engine moves no number: the same vectors give the same 75.7 % R@5 that
PostgreSQL gives on the same chunks ([journal 024](024-2026-12-04-the-reranker-judges-documents.md)).

**What it keeps.** With a volume given to its user, under `kill` and under
`stop`: 151, 151 and 152 acknowledged writes, 0 lost; a write's p50 101.0 ms,
which is the WAL interval (100 ms by default) and 1.68 ms with
`X-Helix-Await-Durable: false`. 386.7 MiB resident with the corpus and both
indexes. The image is 87.7 MB; `paradedb/paradedb:0.27.1-pg17` is 1.13 GB.

**The primitives a store of ours needs, probed on the same image.** A unique
index answers a duplicate with `unique_constraint_violation` (409, not
retryable). Two clients claiming one task, 300 rounds: 177 answers `ok`, 123
`transaction_conflict`, no double claim. One hundred tasks and four clients,
five rounds: 500 takes, 0 double, 0 left behind. A write with
`expected_version`, 150 rounds of four clients: no round with a wrong stored
state. A concept and five files in one request, the fifth invalid: nothing
written.

**Read the same day** (the documentation, fetched 2026-12-03 and live on
2026-12-04; GitHub): Apache-2.0, 6,345 stars, v3.9.0 released 2026-12-02.
Each request is one transaction under serializable snapshot isolation. A
self-hosted server has no authentication and no TLS. No built-in backup
([journal 025](025-2026-12-04-the-pillars-are-quality-effort-and-cost.md)).
The storage format moves one way between point releases. `bytes` cannot be
sent through the API. An embedded engine exists for Rust, TypeScript and
Python; in the Go SDK, v0.5.0, it is a stub (`ErrNativeBindingsUnavailable`).

## Decision

**capsa's storage is HelixDB, the standalone server, as it is.** PostgreSQL,
pgvector and pg_search leave. The OKF bundle is laid on the graph — a concept
and its chunks, the links as edges, a skill and its files, the episodes, the
tokens and the audit log — and so are the users of the admin console: one
store for everything capsa keeps.

**capsa stays in Go, in one binary.** What the store costs today is 4,795
lines of code and 5,999 of tests (`internal/store`, `internal/database`,
`internal/testdb`); the service's tests, 26 files and 8,229 lines, run the
store through the service and are the acceptance suite of the new one. The
MCP server, the CLI, the OKF parser and linter, the embedding and reranker
clients, the admin API and the release chain stay as they are.

**Rejected.** Rust, which the owner raised for the MCP server: it would have
given one binary through the embedded engine, at the price of 21,475 lines of
code and 25,490 of tests written again — and the engine is embedded nowhere
in Go. PostgreSQL kept beside HelixDB: two stores to install, to protect and
to keep in step. A skeleton before the redo: «Не делать скелет».

**Accepted with it, by the owner, under the pillars of
[journal 025](025-2026-12-04-the-pillars-are-quality-effort-and-cost.md).**
No built-in backup or point-in-time recovery: a copy of the data directory or
S3 versioning is the operator's, and `capsa export` is the portable one. No
authentication or TLS on the database: loopback, a private network or an
authenticating proxy. A storage format that moves one way: the data is copied
before an upgrade.

## Consequence

**What it gives.** One image with vectors, BM25 and the graph. A claim that
reads its lease and writes it in one request. Links an answer can walk. The
admin console's users beside the agents' tokens.

**What it costs and commits us to.**

- **One request is one transaction.** The service's `InTx` closures are
  rebuilt as single requests with conditions, and a bundle's import is no
  longer one transaction. Every write path is proved again by the tests that
  hold it today, before the old store goes.
- **An acknowledged write takes the WAL interval**: about 101 ms, where a
  write on PostgreSQL waited for no such interval. A read is not affected.
- **A conflicting write commits nothing** (409, `transaction_conflict`) and
  the store sends it again a bounded number of times; an outcome the server
  calls uncertain (503, not retryable) is never sent again blind.
- **An index has one dimension.** A model of another width means the vectors
  are made again, by `capsa index`.
- **No number is inherited.** The search quality is measured through the
  product on the new store before any of it is quoted.

AGENTS.md, README, SECURITY.md, the setup skill and design.md follow the
store, in the release that carries it.

## Evidence

This entry's Context holds the spike's aggregates (the corpus, its questions
and its answers are not published). The client and the schema:
`internal/helixdb`, with the commits after this entry.
