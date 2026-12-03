# capsa design

This document records why capsa is the way it is: what it stores, how a search is answered, how content is sealed, and which alternatives were measured and rejected. The benchmark reports it cites are in [`eval/`](eval/); the user-facing summary is the [README](../README.md). Numbers are quoted exactly as the reports hold them.

What is built is the state of `main` on 2026-12-03: phases 0–2, content sealing, the opt-in reranker stage, tasks and skills with their tools and admin routes, the OKF linter with its tool, the MCP server on the official SDK as revision 2026-07-28 with stdio and a byte budget, the admin console and the distribution chain ([§8](#8-phases)). In flight on branches that day, marked as such wherever they appear: `memory_edit` and `expected_version` on the writes, the change feed `memory_changes`, embedding model identity, and a skill as a folder. [mcp.md](mcp.md) is the contract of the server. The journal ([`journal/`](journal/)) says how it got here; the README is the user's page, and its tool table is the one table of the MCP contract.

## 1. Goals and non-goals

**Goals**

- Give an agent a memory it can *search by meaning*, in any language the embedding model covers, over documents that share no keyword with the question — and that costs the agent a few kilobytes of reading, not the whole corpus.
- Keep the knowledge in a format that outlives the tool: [OKF v0.3](https://okf.md) markdown bundles, exported 1:1. The database is a cache of the files, not the other way round.
- Seal the content at rest so that a database dump is not a knowledge leak.
- Run on one PostgreSQL. No second store, no message queue, no object storage: the binary carries its schema.
- Put no LLM in the retrieval path: a search is a vector comparison and a sort, costs nothing per call, and answers in milliseconds.
- Work with a local embeddings endpoint (TEI, Ollama) so that the text never leaves the host, or with a hosted one when quality is worth it.
- Log every search and every write: the query log is what decides whether the next phases get built.
- Let agents share work without tripping over each other: a task is claimed under a lease and only its holder closes it; a skill is text an agent follows, which it cannot rewrite under a mere `write` scope ([journal 004](journal/004-2026-12-02-tasks-and-skills.md)).
- Tell an agent what a consumer will make of a bundle before it is stored: errors are non-conformance only ([journal 005](journal/005-2026-12-02-okf-linter.md)).

**Non-goals**

- Automatic consolidation of raw memories into concepts, forgetting, contradiction handling. These are write-side functions with their own tests to come. Today `memory_remember` is an **append-only episode log**: `memory_search` does not search it, and nothing reads it back into concepts yet — which is why the tool's own description steers an agent to `memory_put` for knowledge that must be found later.
- Files and assets (PDF, images), text extraction.
- Typed relations in OKF (the spec defers them; `x-` keys are kept as-is).
- Agent-issued SQL over the knowledge base.
- Latent memory tokens. Soft tokens in a decoder's input-embedding space need
  the serving stack of the model that consumes them — a trained module per
  model family with access to its embedding space — and capsa hands text to
  any model over MCP (§7, "Evidence from outside").
- Multi-tenancy beyond the token's bundle restriction, rate limiting, TLS termination (put a reverse proxy in front), an LLM gateway.

## 2. Data model

One schema, `memory_*`, created by the binary from the embedded migrations (`migrations/000001_init.up.sql`, `000002_chunk_tsv_plain.up.sql`, `000003_tasks.up.sql`). The ledger is `schema_migrations` (golang-migrate); migrations run under a session advisory lock (`pg_advisory_lock(hashtextextended('capsa:migrations', 0))`) so replicas can start together. A dirty ledger is reported and never forced.

A **bundle** is a knowledge base: one OKF bundle, addressed by `slug`. A **concept** is one markdown file with YAML frontmatter; it is stored three ways — parsed (`type`, `title`, `description`, `tags`, `status`, …), as `frontmatter` jsonb with every key (unknown and `x-` keys included), and verbatim as `content` for a 1:1 export. A **chunk** is a heading-delimited piece of the body with its embedding. An **edge** is a markdown link between two concepts of the same bundle. An **episode** is a raw note an agent left through `memory_remember`. A **task lease** says who holds a claimed task and until when. **Tokens** carry scopes; the **audit log** records writes; the **query log** records searches. Tasks and skills are concepts — of `type: Task` and `type: Skill` ([§9](#9-tasks-and-skills)) — with no table of their own beyond the leases.

| Table | Columns | Notes |
| ----- | ------- | ----- |
| `memory_bundles` | `id uuid PK`, `slug text UNIQUE`, `title text`, `description text`, `okf_version text` (default `0.3`), `settings jsonb`, `created_at`, `updated_at` | `settings` records how the bundle is indexed (`embedding.provider`, `embedding.model`, `embedding.dim`, `chunk.min`, `chunk.max`); changing the model means re-indexing |
| `memory_concepts` | `id bigserial PK`, `bundle_id uuid FK → bundles (CASCADE)`, `path text`, `type text`, `title text`, `description text`, `tags text[]`, `status text` (default `stable`), `stale_after timestamptz`, `stale_malformed boolean`, `superseded_by text`, `trust_tier text` (default `unverified`), `frontmatter jsonb`, `body text`, `content text`, `content_hash text`, `version integer` (default 1), `created_by text`, `created_at`, `updated_at`; `UNIQUE (bundle_id, path)`; indexes `(bundle_id, path)`, `(bundle_id, status)` | `path` is the concept id: the bundle-relative file path without `.md`. `status` is raw — `draft`, `stable`, `deprecated`, or whatever the producer wrote; only draft and stable are current knowledge (§5.4). `trust_tier` is derived at write time from the current `verified` events (§5.3). `content_hash` is SHA-256 of `content` |
| `memory_concept_versions` | `id bigserial PK`, `concept_id bigint FK → concepts (CASCADE)`, `version integer`, `content text`, `content_hash text`, `actor text`, `created_at`; `UNIQUE (concept_id, version)` | one row per changed version; unchanged content is a no-op |
| `memory_chunks` | `id bigserial PK`, `concept_id bigint FK → concepts (CASCADE)`, `ord integer`, `heading text`, `text text`, `embedding halfvec(1024)`, `tsv tsvector`; `UNIQUE (concept_id, ord)`; GIN index on `tsv`, index on `concept_id` | `embedding` is NULL until the provider answered. `tsv` was a generated column in `000001`; `000002` made it a plain column the store writes, so it can be NULL when content is sealed (§5) |
| `memory_edges` | `id bigserial PK`, `bundle_id uuid FK → bundles (CASCADE)`, `src_id bigint FK → concepts`, `dst_id bigint FK → concepts`, `kind text`; `UNIQUE (src_id, dst_id, kind)`; index on `dst_id` | rebuilt from the links of every concept of the bundle after a write or an import; broken links are not edges |
| `memory_episodes` | `id bigserial PK`, `bundle_id uuid FK → bundles (CASCADE)`, `content text`, `actor text`, `happened_at timestamptz`, `consolidated_at timestamptz` | `consolidated_at` is NULL for every row today |
| `memory_tokens` | `id uuid PK`, `name text UNIQUE`, `token_hash text UNIQUE`, `prefix text`, `scopes text[]`, `bundle_ids uuid[]` (NULL = all), `created_at`, `last_used_at`, `revoked_at` | `token_hash` is hex SHA-256 of the plaintext; `prefix` its first 12 characters |
| `memory_audit_log` | `id bigserial PK`, `token_id uuid`, `actor text`, `action text`, `bundle_id uuid`, `path text`, `detail jsonb`, `created_at`; index `created_at DESC` | actions: `bundle.create`, `bundle.delete`, `bundle.import`, `bundle.lint_fix`, `concept.put`, `episode.remember`, `token.create`, `token.revoke`, and the transitions of [§9](#9-tasks-and-skills): `task.create`, `task.claim`, `task.complete`, `task.fail`, `task.release`, `skill.put` |
| `memory_query_log` | `id bigserial PK`, `token_id uuid`, `tool text`, `query text`, `bundle_id uuid`, `mode text` (`vector` or `fts`), `latency_ms integer`, `results integer`, `top_score real`, `created_at`; index `created_at DESC` | one row per `memory_search` |
| `memory_task_leases` | `concept_id bigint PK → concepts (CASCADE)`, `token_id uuid`, `holder text` (default empty), `claimed_at timestamptz`, `lease_until timestamptz`; index on `lease_until` | one row per claimed task; no content in it, so nothing sealed (migration `000003`) |

What the OKF consumer does with a file (`okf/okf.go`): only `type` is required; a file without frontmatter or without a `type` is not a concept and is skipped, not an error. Unknown keys and types are kept. `status` absent means `stable`. `stale_after` that does not parse marks the concept `stale_malformed`, which is never fresh. The trust tier comes from the *current* `verified` events only — an event is current when its `at` is not before `generated.at`, or when there is no `generated.at`; `human:` verifiers make `human-reviewed`, any other `machine-confirmed`, none `unverified`. `index.md` and `log.md` are reserved and never concepts; neither is stored, so an export regenerates `index.md` and writes no `log.md`. `capsa import --wrap` turns the plain markdown files of a directory (a README, an AGENTS.md) into concepts of type `Document` with synthesized frontmatter; their change detection is by the original file, so the timestamp in the frontmatter does not make every re-import a new version.

### Chunking

`okf.ChunkBody` splits the body along its ATX headings (a `#` inside a code fence is not a heading) into pieces of 700–1400 bytes (`DefaultChunkOptions`, the bounds the benchmark ran with). Small sections are packed in document order until they reach the minimum; a section longer than the maximum is cut at paragraph boundaries outside code fences, a single oversized paragraph at line boundaries. Every chunk carries the breadcrumb of its first section (`Parent > Child`) as its `heading`, and that breadcrumb is prepended to the text before embedding (`Chunk.Input`): the chunk keeps the context of its place in the document.

## 3. Retrieval pipeline

`service.Search` answers one `memory_search`. In order:

1. **Terms.** `Terms(text)` splits the query into lowercase runs of letters and digits of at least two characters, unique, at most 32. They feed the full-text fallback and the key-term boost.
2. **The shared filter.** `store.Filter` holds one bundle (when the request names one), the token's bundle restriction (`BundleIDs`), the type, the tags (a concept qualifies when it carries at least one of them) and `IncludeNotCurrent`. `filterSQL` is the WHERE clause of *both* search modes; the token's restriction lives there, not in the branch that resolves a bundle name, so it holds whether or not the request names a bundle. `TestTokenBundleRestrictionHoldsInEverySearchMode` guards this. By default only `draft` and `stable` concepts match: deprecated concepts and concepts of an unknown status drop out of search unless `include_deprecated` is set (`memory_list` has the same switch). A task's status — `open`, `in_progress`, `done`… — is outside that vocabulary on purpose, which is what takes tasks out of search and of the default listing; they have a listing of their own ([§9](#9-tasks-and-skills)).
3. **Vector search** when a provider is configured and answers. The query is embedded with the provider's query instruction (`CAPSA_EMBEDDINGS_QUERY_INSTRUCTION`) and `input_type: query`. `SearchVector` is an **exact scan**: `ORDER BY k.embedding <=> $q` over the embedded chunks, `score = 1 − cosine distance`, `LIMIT limit × 4`. At tens of thousands of chunks that is a few milliseconds; an HNSW index only pays off beyond that, and the schema declares none.
4. **Full-text fallback** when no provider is configured, or when the provider fails. `mode` becomes `fts` and `fallback_reason` says why (`no embedding provider configured`, or `embedding provider failed: …`). `SearchFTS` stems every term with the `russian` configuration (which stems Latin words too), matches each as a prefix (`lexeme:*`, OR'd), ranks with `ts_rank_cd(k.tsv, q, 1)` and returns up to `limit × 4`. Still better than grepping the files (§7), never as good as vectors. With content sealed `tsv` is NULL, so the fallback returns nothing: sealing makes the embedding endpoint a hard dependency of search.
5. **Re-scoring.** `rerank` applies the cheap, measured tweaks on top of the provider's order. A chunk that literally contains a query term of four or more characters (in `heading + text`, lowercased) gains `0.02` per term, capped at `0.06` — identifiers and numbers stay findable whatever the model makes of them. Then a stable sort by score, and at most two chunks per concept among the first five results (`diversityWindow`), so one long document cannot fill the answer. Cut to `limit` (default 8, maximum 50).
6. **Confidence.** `low_confidence` is true for a vector answer with no hits, a best score under `0.3`, or a top-two gap under `0.01`. It is advisory: the cosine of an unanswerable question overlaps that of an answerable one (§4), so a threshold cannot replace reading the chunks. The tool description tells the agent so.
7. **Log.** One `memory_query_log` row (tool, query — sealed, mode, latency, result count, top score) and a touch of the token's `last_used_at`.

The answer is JSON: `{mode, hits[{bundle, path, type, title, description, status, trust_tier, stale, heading, text, score, version}], low_confidence, fallback_reason?}`. `mode` is `vector`, `fts`, or `vector+rerank` when the reranker is on. `score` is the cosine similarity in `vector` mode and `ts_rank_cd` in `fts` mode; the two are not comparable. `stale` is true when `stale_after` has passed or was malformed. The agent reads chunks, then calls `memory_get` for a concept's whole file.

`memory_get` returns the concept (whole file, status, trust tier, staleness, supersession, version) with its neighbours over `memory_edges` — the graph is for navigation, not for ranking (§7). `memory_put` stores a whole file as a concept: a new path creates it, the same path with a changed `content_hash` stores a new version, unchanged content is a no-op; the chunks are replaced and embedded at once when the provider answers, else left for the worker. A `type: Skill` file is refused there without the `skills` scope. `memory_deprecate` rewrites only the `status` and `superseded_by` lines of the frontmatter and stores that as a new version. `memory_remember` appends a note to the bundle's episode log (≤ 64 KiB) — append-only, **not searched** by `memory_search`, and consolidated into concepts by nothing yet. It is the cheap way to keep session events and context; knowledge that must be found later goes through `memory_put`. `memory_edit` (a section-level edit by its heading, with `expected_version`) and `memory_changes` (the change feed over the audit log) are written in `internal/mcp` and not registered: each waits for a service method ([mcp.md](mcp.md) §9).

The order of a write and of a read, as the README draws them (the sources of its two sequence diagrams):

```mermaid
sequenceDiagram
  autonumber
  participant A as agent
  participant S as internal/service
  participant R as internal/store
  participant D as PostgreSQL
  participant E as embedding provider
  A->>S: memory_put(bundle, path, content)
  S->>S: parse the file: refuse one without a type, and a Skill needs the skills scope
  S->>R: upsert the concept
  R->>D: the row, sealed: title, description, frontmatter, body, content<br/>AAD memory:concept:<bundle id>:<path>:<column>
  R->>D: a version row when the content changed<br/>AAD memory:version:<concept id>:<version>:content
  S->>R: replace the chunks
  R->>D: heading and text sealed, AAD memory:chunk:<concept id>:<ord>:<column>,<br/>tsv NULL while sealed
  S->>E: the chunk texts, in plaintext
  E-->>S: vectors, halfvec(1024)
  S->>R: store the embeddings
  Note over S,E: no provider, or it failed: the chunks stay pending,<br/>and the worker embeds them at its next pass
  S->>R: rebuild the edges of the bundle and audit concept.put
  S-->>A: bundle, path, version, created, status, trust_tier
```

```mermaid
sequenceDiagram
  autonumber
  participant A as agent
  participant S as internal/service
  participant E as embedding provider
  participant R as internal/store
  participant X as reranker (optional)
  A->>S: memory_search(query, bundle?, type?, tags?)
  S->>E: the query, in plaintext
  E-->>S: the query vector
  S->>R: SearchVector with one filter
  Note over R: the WHERE clause both search modes share: bundle, type, tags,<br/>current concepts only, and the token's bundle restriction
  R->>R: exact cosine scan, LIMIT limit x 4, then open the sealed chunks
  R-->>S: the candidates
  opt a reranker is configured
    S->>X: the query and the top CAPSA_RERANK_CANDIDATES texts
    X-->>S: a relevance score per candidate
  end
  S->>S: the reranker's order, or lexRerank: a key-term boost of 0.02 per term, cap 0.06,<br/>then at most 2 chunks per concept among the first 5, then cut to the limit
  S->>R: one row in the query log (the query sealed) and touch the token
  S-->>A: mode, hits, low_confidence, fallback_reason, reranker
  Note over S,E: no provider, or it failed: the full-text fallback, mode fts
```

An import and an export are the two directions of the same projection:

```mermaid
flowchart LR
  dir["a directory of OKF markdown"] -->|"capsa lint --dir"| lint["46 rules; an error is<br/>non-conformance only"]
  dir -->|"capsa import --dir --slug"| scan["scan the directory<br/>index.md and log.md are reserved"]
  scan --> counts["lint counts in the import's JSON<br/>never block it"]
  scan --> concepts["memory_concepts<br/>the parsed columns, the frontmatter,<br/>the file verbatim; unchanged files are skipped"]
  concepts --> chunks["memory_chunks<br/>cut by headings, 700 to 1400 bytes"]
  concepts --> edges["memory_edges<br/>one row per link between two concepts"]
  chunks -->|"capsa index, or the worker"| vectors["embeddings, halfvec(1024)"]
  concepts -->|"capsa export --slug --dir"| out["the same files, byte for byte,<br/>plus a regenerated index.md"]
```

An **indexing worker** (`Server.RunWorker`, every `CAPSA_INDEX_INTERVAL_SECONDS`) embeds the chunks a write or an import left pending while the provider was down, 256 at a time. `capsa index` does the same from the CLI.

**Reranker stage (opt-in).** With `CAPSA_RERANK_BASE_URL` set, the top `CAPSA_RERANK_CANDIDATES` (default 20) vector candidates go to a cross-encoder over HTTP (`internal/rerank`: `/rerank` on the base URL, 30 s timeout) and come back in the provider's order; the result reports `mode: "vector+rerank"`. `CAPSA_RERANK_MIN_SCORE` (default 0, off) drops candidates the provider scored below it. The request shape is inferred from the host (`CAPSA_RERANK_API` overrides it): OpenRouter, Jina, vLLM and Text Embeddings Inference speak `generic` (`{model, query, documents, top_n}`, bearer); Voyage `voyage` (`top_k`, `truncation`, `x-api-key`); Cohere `cohere` (`documents: [{text}]`, bearer). A failing reranker never fails the search: the vector order answers and the result's fallback reason says the reranker did not. Off by default — vectors alone measured well, a reranker is one more network call per query, and it is a second provider that sees the query and the candidate texts in plaintext. Ollama has no rerank endpoint, so a local reranker is TEI or vLLM.

## 4. Embedding model

Any OpenAI-compatible `/embeddings` endpoint (`internal/embed/openai.go`): batches of 64, `dimensions: 1024` (MRL), retries 429 and 5xx three times with backoff, refuses an answer with the wrong dimension or fewer vectors than texts. The stored width is fixed: `memory_chunks.embedding` is `halfvec(1024)` and `CAPSA_EMBEDDINGS_DIM` must be 1024 — another size is refused with a clear message and needs a migration first. Vectors of different models are not comparable; switching the model means re-indexing every bundle. The endpoints the default settings are tested against: OpenRouter (`https://openrouter.ai/api/v1`, the default model, key), Ollama (`http://127.0.0.1:11434/v1`, `bge-m3` or `qwen3-embedding:0.6b`, both 1024 dims, no key), Text Embeddings Inference (`http://127.0.0.1:8080/v1`, no key), OpenAI itself (`https://api.openai.com/v1`, `text-embedding-3-small` or `-large` at `dimensions: 1024`, key). The query instruction is per model: Qwen3 expects one, `bge-m3` expects none — `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION=` (an explicitly empty value) turns it off; `envDefault` in `config.go` is what keeps an empty value from falling back to the default.

The default is `qwen/qwen3-embedding-8b` with the instruction prefix of its model card before every query. The decision rests on this measurement.

### The benchmark

75 questions over a real OKF bundle (899 files; the qwen3-8b run embedded 1,158,397 tokens): 70 answerable with a gold file each, 5 unanswerable. The questions were written by a separate agent that knew nothing of the retrieval methods (**blind**). Two gold sets: *strict* (the file the author named) and *lenient* (any file that contains the answer, one rule: ≥ 80 % of the answer's tokens). Categories: exact (15), morph (15), paraphrase (15), xling (10), multi (10), current (5), negative (5). The metric is **file-level recall** — a hit is a gold file in the top-k — and the cost is **bytes an agent reads up to the first hit** (whole files for grep, chunks for chunked methods). The question set is not published because it references private documents.

Strict gold set ([`eval/models_strict.md`](eval/models_strict.md)):

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
| fts-chunk | 36% | 56% | 69% | 81% | 0.495 | 76% | 7.0 | 0 |
| vector (local bge-m3) | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:pplx-0.6b | 61% | 84% | 89% | 93% | 0.742 | 89% | 3.3 | 0 |
| or:bge-m3-hosted | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:e5-large | 53% | 79% | 84% | 87% | 0.670 | 83% | 4.1 | 0 |
| or:qwen3-8b | 70% | 89% | 93% | 97% | 0.804 | 96% | 2.2 | 0 |
| or:qwen3-4b | 61% | 84% | 93% | 99% | 0.754 | 99% | 1.9 | 0 |
| or:oai-3-small | 59% | 81% | 87% | 90% | 0.708 | 83% | 3.6 | 0 |
| or:titan-v2 | 54% | 83% | 87% | 90% | 0.692 | 89% | 4.2 | 0 |
| or:voyage-4-lite | 63% | 79% | 89% | 91% | 0.726 | 86% | 2.4 | 0 |

Lenient gold set ([`eval/models_strict_lenient.md`](eval/models_strict_lenient.md)):

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 24% | 43% | 50% | 66% | 0.375 | 44% | 313.8 | 0 |
| fts-chunk | 40% | 64% | 77% | 89% | 0.552 | 66% | 5.5 | 0 |
| vector (local bge-m3) | 64% | 89% | 94% | 97% | 0.761 | 77% | 3.0 | 0 |
| or:pplx-0.6b | 69% | 90% | 91% | 96% | 0.798 | 79% | 2.8 | 0 |
| or:bge-m3-hosted | 64% | 89% | 94% | 97% | 0.761 | 77% | 3.0 | 0 |
| or:e5-large | 60% | 84% | 90% | 91% | 0.729 | 71% | 3.1 | 0 |
| or:qwen3-8b | 71% | 94% | 96% | 99% | 0.827 | 84% | 1.8 | 0 |
| or:qwen3-4b | 69% | 89% | 94% | 99% | 0.802 | 83% | 1.8 | 0 |
| or:oai-3-small | 64% | 86% | 93% | 94% | 0.757 | 71% | 2.7 | 0 |
| or:titan-v2 | 60% | 90% | 93% | 93% | 0.748 | 76% | 3.0 | 0 |
| or:voyage-4-lite | 66% | 84% | 93% | 96% | 0.762 | 71% | 1.9 | 0 |

R@5 by category, strict — the paraphrase row is where models differ:

| category | n | grep-literal | fts-chunk | vector (local bge-m3) | or:qwen3-8b | or:qwen3-4b |
|---|---|---|---|---|---|---|
| exact | 15 | 47% | 87% | 93% | 93% | 100% |
| morph | 15 | 27% | 93% | 100% | 100% | 100% |
| paraphrase | 15 | 33% | 27% | 67% | 87% | 93% |
| xling | 10 | 20% | 60% | 100% | 90% | 100% |
| multi | 10 | 50% | 90% | 100% | 100% | 90% |
| current | 5 | 60% | 40% | 100% | 80% | 40% |
| negative (returned anything) | 5 | 100% | 100% | 100% | 100% | 100% |

The multimodal candidate, [`eval/models_pplx_v2.md`](eval/models_pplx_v2.md) (`pplx-embed-v2-context-0.6b`, text and image, needs `input_type`):

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
| fts-chunk | 36% | 56% | 69% | 81% | 0.495 | 76% | 7.0 | 0 |
| vector (local bge-m3) | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:pplx-v2-ctx | 67% | 87% | 90% | 97% | 0.784 | 93% | 2.0 | 0 |

Cost and time of a full indexation, strict and lenient R@5 / MRR, as the reports hold them:

| model | $/1M tokens | tokens | cost | time | strict R@5 / MRR | lenient R@5 / MRR |
|---|---|---|---|---|---|---|
| pplx-0.6b | $0.004 | 1151980 | ≈$0.005 | 36s | 89% / 0.742 | 91% / 0.798 |
| bge-m3-hosted | $0.010 | 1307140 | ≈$0.013 | 1m50s | 91% / 0.727 | 94% / 0.761 |
| e5-large | $0.010 | 1296074 | ≈$0.013 | 4m53s | 84% / 0.670 | 90% / 0.729 |
| **qwen3-8b** | $0.010 | 1158397 | ≈$0.012 | 3m21s | **93% / 0.804** | **96% / 0.827** |
| qwen3-4b | $0.020 | 1158397 | ≈$0.023 | 1m44s | 93% / 0.754 | 94% / 0.802 |
| oai-3-small | $0.020 | 1155331 | ≈$0.023 | 49s | 87% / 0.708 | 93% / 0.757 |
| titan-v2 | $0.020 | 1160344 | ≈$0.023 | 3m35s | 87% / 0.692 | 93% / 0.748 |
| voyage-4-lite | $0.020 | 1151980 | ≈$0.023 | 55s | 89% / 0.726 | 93% / 0.762 |
| pplx-v2-ctx | $0.020 | 1178062 | ≈$0.024 | 30s | 90% / 0.784 | 94% / 0.831 |

Paired against local bge-m3 (70 answerable questions), wins / ties / losses and the 95 % CI of the R@5 difference (strict):

| model | strict W/T/L | R@5 diff 95% CI |
|---|---|---|
| pplx-0.6b | 17 / 41 / 12 | -9…+3 p.p. |
| bge-m3-hosted | 0 / 69 / 1 | +0…+0 p.p. |
| e5-large | 15 / 36 / 19 | -14…+0 p.p. |
| qwen3-8b | 19 / 42 / 9 | -4…+7 p.p. |
| qwen3-4b | 19 / 37 / 14 | -7…+10 p.p. |
| oai-3-small | 19 / 35 / 16 | -11…+3 p.p. |
| titan-v2 | 11 / 42 / 17 | -11…+3 p.p. |
| voyage-4-lite | 13 / 43 / 14 | -11…+6 p.p. |

### What the numbers say

1. **Dense vectors beat grep by a wide margin.** R@5 91 % against 37 %, MRR 0.727 against 0.224, and the agent reads about 3 KB instead of 400 KB. On the `exact` category (identifiers) vectors lose nothing: 93 % against 47 %.
2. **Full-text is a fallback, not a peer.** 69 % R@5, MRR 0.495. It is what answers when the provider is down, and it is better than grep; it is not a default.
3. **hosted bge-m3 equals local bge-m3** (0 / 69 / 1; the metrics match to the digit). Compare in the cloud, run locally: the quality carries over.
4. **qwen3-embedding-8b is the best quality at the cheapest paid tier** (the same $0.010/M as bge-m3): R@1 +10 p.p., paraphrase R@5 67 % → 87 %, all-gold@10 96 % against 90 %. Its MRR advantage over bge-m3 is real (paired 95 % CI of the MRR difference +0.012…+0.144, which excludes zero); its R@5 difference is not distinguishable (−4…+7 p.p.) because bge-m3 is already at 91 %. The price of the 8B model is that it does not fit a small local box: it is a hosted model, and the text goes to the provider. A query costs ~1.3 s against ~0.4 s for bge-m3.
5. **qwen3-4b is worse than 8b and dearer**: 16 losses, 40 % on the `current` category. Not taken, though it would run locally.
6. **The $0.020 tier** (oai-3-small, titan-v2, voyage-4-lite) **and e5-large** are at bge-m3's level or below for twice the price; e5-large also truncates at 512 tokens (638 chunks cut).
7. **pplx-embed-v2-context-0.6b** is at bge-m3's R@5 (90 %) with a better MRR (0.784) and the same paraphrase score (67 %); it accepts images, which makes it the candidate for a visual bundle (PDF pages, screenshots — searched without OCR, in the same space as text) if that need is confirmed. It requires `input_type`.
8. **No model abstains on cosine.** Top-1 cosine, answerable against unanswerable: qwen3-8b 0.679 against 0.676; bge-m3 0.624 against 0.555 (the widest gap, still overlapping); e5-large 0.853 against 0.848. Every method returned something for 100 % of the negative questions. This is why `low_confidence` is advisory and why the agent must read the chunks.
9. **Money does not decide at this size**: $0.005–0.024 for a full indexation, about $0.3 per million queries. The choice is quality against dependence and privacy. Hence: `qwen3-embedding-8b` as the hosted default, `bge-m3` locally (Ollama, no key) as the option with no external dependency — `CAPSA_EMBEDDINGS_BASE_URL` points at either.

## 5. Encryption design

**The Box** (`internal/store/crypt.go`). AES-256-GCM with a random 12-byte nonce per value. The key is 32 bytes in base64 (standard or URL alphabet, padded or raw), from `CAPSA_CONTENT_KEY` or from the file named by `CAPSA_CONTENT_KEY_FILE`. The file wins: an environment variable is spread into every child process a host launches (every stdio server an agent starts), while a path is not, and a file carries permissions an environment cannot — so the file must be readable by its owner alone (`chmod 600`; checked everywhere but Windows) and must not be empty. A key that is one byte repeated is refused as a placeholder. A nil Box stores plaintext.

**Sealed form.** `enc1:` + `<key-id>` + `:` + base64(nonce ‖ ciphertext), in the existing text columns — no schema change. The key id is the first 8 hex characters of SHA-256(key), so a value sealed with another key reads as exactly that ("sealed with key X; the configured key is Y"), not as "wrong key or moved row", and a rotation can tell the two apart. In the `frontmatter` jsonb column the sealed text is wrapped as a JSON string literal, which jsonb accepts as a document. The prefix is what tells a sealed value from a legacy plaintext one, so it is not authenticated: tampering with it makes a read fail or return garbage, never plaintext. A second prefix would mean a key or algorithm change and a migration of every stored value.

**AAD: every value bound to its row and column.** `cipher.AEAD.Seal(nonce, nonce, plain, aad)` takes the associated data `memory:<table>:<row…>:<column>`. A ciphertext copied to another row or column does not open. The row part lives in one place (`store.go`), and the write path, every read path, the rewrite and the startup key check all go through the same factories, so none of them drifts:

| Factory | AAD | Row identity |
| ------- | --- | ------------ |
| `conceptAAD(bundleID, path)` | `memory:concept:<bundle_id>:<path>:` + column | bundle id and path, which the concept row is unique on |
| `chunkAAD(conceptID, ord)` | `memory:chunk:<concept_id>:<ord>:` + column | concept id and ordinal |
| `versionAAD(conceptID, version)` | `memory:version:<concept_id>:<version>:` + column | concept id and version number |
| `episodeAAD(bundleID)` | `memory:episode:<bundle_id>:` | **bundle, not row**: the database assigns the id at insert |
| `queryAAD()` | `memory:query_log:` | **table, not row** |

Sealed: the `title`, `description`, `frontmatter`, `body` and `content` of a concept; the `content` of a version; the `heading` and `text` of a chunk; the `content` of an episode; the `query` of a query-log row. The files of a skill join the list when `feat/skill-folders` lands: a new content column is sealed the way the others are — an AAD factory, the write and read paths, `CountContent`, `rewriteContent`, the probes of `proveKey`, and `TestContentCoverageCanary` to find a path that forgets. The full list, with what stays open, is in [SECURITY.md](../SECURITY.md).

**What stays plaintext, and why.** The structural columns the filters and listings need — `path`, `type`, `tags`, `status`, `superseded_by`, `stale_after`, `trust_tier`, the bundle `slug`, `title` and `description` — because a WHERE clause cannot run over ciphertext without leaking the same thing to the database. The vectors (`embedding`), because a vector cannot be computed over ciphertext and is needed for ranking. `content_hash`, the SHA-256 of the file, because it is what makes unchanged content a no-op on re-import and re-put. Tokens (a SHA-256 of the plaintext, the first 12 characters, scopes), the audit log and the metadata of the query log, because they are what an operator reads to run the service. Sealing is for the *text*; the *shape* of the knowledge base is open, and [SECURITY.md](../SECURITY.md) says so.

**The embedding boundary.** The embedding provider sees plaintext: `openPending` opens the chunk texts before the indexer sends them, and a query is sent as the agent wrote it. The database does not. That is the accepted boundary of the design: a local endpoint (TEI, Ollama) keeps it on the host; a hosted one does not.

**Full-text under sealing.** `memory_chunks.tsv` is a function of the chunk text — it stores the words as lexemes, which is content. Migration `000002` turned it from a generated column into one the store writes: from the plaintext before sealing, or NULL when content is sealed. With a key the full-text search is off and answers come from the vector index only.

**Startup check** (`CheckContent`). `CountContent` counts the sealed and the plaintext values over every content column (in the jsonb column the prefix follows the quote). Sealed values and no key is an error — a service that starts that way answers every read with an error. With a key, `proveKey` opens the first sealed value of every table that has one (concepts, versions, chunks, episodes, query log) through the same row helpers the read paths use, so a wrong key is refused at startup rather than discovered one request at a time. Plaintext values with a key are a warning with the count ("run `capsa encrypt`"), not an error: rows written before the key existed are read as they are.

**Rewrite** (`capsa encrypt`, `capsa decrypt`; `crypt_rewrite.go`). `rewriteContent` walks every content column of every table and rewrites the values not yet in the target form, **in one transaction** with `SET LOCAL lock_timeout = '30s'` and `SELECT … FOR UPDATE` on every table. A write that lands meanwhile waits for the lock and then sees the rewritten row, instead of being overwritten with a seal of the text it replaced (`TestEncryptAllKeepsAConcurrentWrite`). A connection that holds content rows for 30 s — an agent writing, a transaction left open — fails the run with "run it again when agents are idle". Sealing a chunk sets its `tsv` to NULL; unsealing rebuilds it. The command is deliberate about its blast radius: `encrypt --dry-run` only counts; `decrypt` without `--yes` prints what it would change and exits non-zero.

The three moves and the one check, as the README draws them:

```mermaid
flowchart LR
  plain["plaintext rows<br/>no key set"] -->|"capsa encrypt --yes<br/>one transaction, FOR UPDATE on every row"| sealed["sealed rows<br/>enc1:key-id:base64(nonce and ciphertext)"]
  sealed -->|"capsa decrypt --yes"| plain
  sealed --> start["at every start: the key check<br/>opens one sealed value of every table"]
  start -->|"a wrong key, or sealed content and no key"| refuse["the server refuses to start"]
  start -->|"the key opens them"| serve["serves; every read opens its value<br/>with AAD memory:table:row:column"]
  sealed --> dump[("what the database sees: ciphertext for the text;<br/>paths, types, tags, statuses, vectors<br/>and content hashes in the clear")]
```

**Known limits.** Episodes and query-log rows are bound to their bundle and table, not to their row (their ids are assigned at insert), so a sealed episode can be moved within its bundle without failing the open. `content_hash` is a plaintext fingerprint: it confirms a guess. The vectors are a function of the content and are stored in the clear. Bundle titles and descriptions are not sealed. And a lost key is a lost database — there is no escrow, which is why the key is made deliberately (`capsa keygen`) and never at a first start.

## 6. API surfaces

Everything is one process over one database, bound to `CAPSA_HTTP_ADDR` (loopback by default).

| Route | Auth | What |
| ----- | ---- | ---- |
| `GET /healthz` | none | `{status: ok, service: capsa, version}` |
| `GET /readyz` | none | 200 `{status: ready}` when the database answers a ping, 503 otherwise; `capsa ready` probes it (loopback only) |
| `/mcp` (POST carries JSON-RPC) | bearer, any scope | MCP, revision 2026-07-28, stateless; each tool checks its own scope; `tools/list` is the configured groups ∩ the token's scopes, cached for a minute (private). `capsa mcp` is the same server over stdio, as one token |
| `/api/admin/*` | bearer, `admin` scope | the admin REST API, below |
| `/admin/` | none for the page; the data behind it needs the token | the admin console, embedded static files |

Errors are JSON: `{"detail": "…"}`. `bearer.Wrap` is the one gate for both the MCP endpoint and the admin API: a missing `Authorization` header is 401; an unknown or revoked token is 403; a token store that fails is 503 (not "invalid token" — that made agents re-issue good tokens); a missing scope is 403 with the token's name and the scope it lacks.

MCP tools (`internal/mcp`; [mcp.md](mcp.md) is the contract, and the README's "MCP tools" table is the one user-facing table): seventeen registered, in the house order of `tools/list` — the memory group `memory_search`, `memory_get`, `memory_list` (read), `memory_put`, `memory_deprecate`, `memory_remember` (write); `okf_lint` (read; `write` for `fix: apply`); the task group `task_list` (read), `task_claim`, `task_create`, `task_update` (write); the skill group `skill_list`, `skill_get` (read), `skill_put`, `skill_deprecate` (`skills`); and `memory_whoami`, every valid token's. Written and not registered: `memory_edit`, `memory_changes`. Every answer is one JSON object in `structuredContent` and as the text, with an `outputSchema` the SDK derives from the output struct; an error is an `isError` result naming the tool and the cause; nothing is larger than `CAPSA_MCP_MAX_RESULT_BYTES` ([§11](#11-the-surfaces-in-one-picture) has the picture).

Admin REST API (`internal/api/admin.go`), 29 routes behind `admin`, a bundle-restricted token seeing its bundles only (the routes of the whole installation answer 403):

| Method and path | Body / query | Response |
| --------------- | ------------ | -------- |
| `GET /api/admin/bundles` | — | `[{slug, title, description, okf_version, concepts, pending_chunks, settings}]`; a restricted token sees its own only |
| `POST /api/admin/bundles` | `{slug, title?, description?}` | 201 `{id, slug, title, description}`; 409 when the slug is taken |
| `DELETE /api/admin/bundles/{slug}` | — | `{deleted: slug}` — removes the bundle and, through the foreign keys, everything in it |
| `GET /api/admin/bundles/{slug}/concepts` | `?prefix=`, `?include_deprecated=true` | `{concepts: […]}` |
| `GET /api/admin/bundles/{slug}/concepts/{path...}` | — | the concept view |
| `PUT /api/admin/bundles/{slug}/concepts/{path...}` | `{content, expected_version?}` | 201 or 200 `{bundle, path, version, created, status, trust_tier}`; 409 on a version mismatch |
| `GET /api/admin/bundles/{slug}/episodes` | `?limit=` (default 50, clamped 20–200) | `{episodes: [{id, content, actor, happened_at}]}` |
| `GET /api/admin/search` | `?q=`, `?bundle=`, `?limit=` | the `memory_search` answer, with the admin token as the caller |
| `GET /api/admin/status` | — | `{embeddings, sealed_values, plaintext_values}` |
| `GET /api/admin/bundles/{slug}/lint`, `POST …/lint/fix` | `{apply: false}` for the fix | the lint report; with the fix, `{report, fixes[]}` |
| `GET /api/admin/bundles/{slug}/tasks`, `POST …/tasks` | `?status=&prefix=&limit=&cursor=`; the create body | `{tasks, next_cursor}`; the new task |
| `POST /api/admin/bundles/{slug}/tasks/{claim, claim-next, renew, complete, fail, release}` | `{"path"}` (the task in the body; `reason` with `fail`) | the task after the call |
| `GET /api/admin/bundles/{slug}/skills`, `GET/PUT …/skills/{name...}`, `POST …/skills/deprecate` | `{description, body, expected_version?}`; `{name, superseded_by?}` | the skill |
| `GET /api/admin/tokens` | — | `{tokens: […]}` — never the hash, never a plaintext |
| `POST /api/admin/tokens` | `{name, scopes[], bundles[]}` | 201 with the plaintext, once |
| `DELETE /api/admin/tokens/{id}` | — | `{revoked: id}` |
| `GET /api/admin/stats` | — | `{bundles, queries: [{tool, calls, vector_calls, avg_latency_ms, avg_results, last_used_at}], tokens}` |
| `GET /api/admin/queries` | `?limit=` (default 100, max 1000) | `{queries: […]}` |
| `GET /api/admin/audit` | `?limit=` (default 100, max 1000) | `{audit: […]}` |

Status mapping: 404 unknown bundle or row, 403 a bundle the token may not touch, 400 an invalid concept, path, scope or query (and the invalid task and skill errors), 409 a taken slug, a claimed task, a lease that ran out or a version conflict, 422 a malformed JSON body, 413 a body over 4 MiB. Every write through the API is audited as `admin:<token name>`.

The CLI (`cmd/capsa`) is the third surface and the operational one: `serve`, `ready`, `doctor [--fix]`, `token create|revoke` (`--client` prints a client's entry, over `http` or `stdio`), `config show|export|check`, `import`, `export`, `index`, `stats`, `lint [--dir|--slug] [--fix [--yes]]`, `mcp`, `keygen`, `encrypt [--dry-run]`, `decrypt [--yes]`, `version`. Exit codes: 0, 1 failure, 2 usage error. Output is indented JSON on stdout; diagnostics go to stderr through the logger. Every command that opens the database applies the migrations first, so an import works before the server has ever started.

## 7. Decisions

Kept, with the reason. The comparisons of this section were measured in the experiment that preceded capsa, on the question set §4 describes; the reports under [`eval/`](eval/) hold the model tables and not the hybrid, GraphRAG and LLM-rerank comparisons, which are quoted from the experiment's notes and cannot be re-run here.

- **OKF as the format.** Markdown with frontmatter and links is readable by agents and by people, diffs well, and survives the tool. The database is a projection of it; `export` is the inverse of `import`.
- **PostgreSQL only, pgvector for the vectors.** One thing to operate. The schema is embedded; the binary is the only thing that creates or changes tables.
- **Exact cosine scan, no ANN index.** "At tens of thousands of chunks that is a few milliseconds, and an HNSW index only pays off beyond that." Add the index when a bundle outgrows the scan; the query does not change.
- **`halfvec(1024)`.** 1024 dimensions through MRL is the width every model of the benchmark was measured at; half precision halves the storage.
- **Vector + key-term boost as the default ranking.** Free, +0 p.p. on the benchmark, but it protects identifiers; the per-concept cap keeps one long document from filling the answer.
- **No LLM in the retrieval path; a cross-encoder reranker only as an opt-in second stage.** Measured: vector + LLM rerank of the top 15 (DeepSeek) reached R@5 93 %, MRR 0.76 against 91 %, 0.73 for vectors alone — +2 p.p. and +0.03 MRR for 5–30 s and LLM tokens on every query. Reading the whole corpus into context is 1.2–1.6M tokens per query: not an option for the window or the price. A hosted or local cross-encoder (`CAPSA_RERANK_BASE_URL`) is cheaper than an LLM but still a network call per query and a second provider that sees the text, so it is off by default and never the fallback.
- **No hybrid RRF as a default.** Measured: hybrid RRF of vector and full-text scored R@5 89 %, MRR 0.68 — *lower* than vectors alone (91 %, 0.727); with the full-text leg weighted ×0.25, 89 %, 0.72 — still not above. Full-text ranking is the weaker signal (MRR 0.495) and reciprocal rank fusion drags the vector down with it. Full-text stays the fallback.
- **No GraphRAG for ranking.** Measured: graph expansion over the link edges scored MRR 0.61 against 0.68 — no gain on this corpus. The graph is kept for navigation: `memory_get` returns a concept's neighbours.
- **No Qdrant (or any second vector store).** It would mean two things to operate, two backups, and a consistency problem between sealed rows in PostgreSQL and plaintext vectors elsewhere — vectors are plaintext by necessity, so a second store would widen the boundary, not narrow it. pgvector keeps the vectors beside the rows the filter needs.
- **Bearer tokens with scopes, not JWT.** One table, no signing key to leak, revocation is a timestamp. Hashed at rest; the plaintext exists once.
- **Sealing is opt-in, and off by default.** A key is never generated implicitly (below), so the state without one is the first state, and it is a supported mode and not a lesser one: every feature works in plaintext. The texts have to say it where a reader decides — the owner, who had asked for the feature, read them as if encryption were mandatory (2026-12-03). Turning it off is a decrypt and then the key removed from the environment; the other order leaves sealed rows the server refuses to start on, which is the key check doing its job.
- **A startup key check.** A wrong key found one request at a time is a bad day; found at startup it is a log line.
- **Rewrite under `FOR UPDATE` in one transaction.** A seal of the text a concurrent write replaced is data loss; the lock makes the writer wait and see the rewritten row.
- **`low_confidence` advisory, not a refusal.** The cosine of an unanswerable question overlaps that of an answerable one for every model measured (§4.8); a threshold would refuse answerable questions. The agent reads the chunks.
- **A task is a concept with a lease, not a row in a jobs table.** The lifecycle lives in OKF's `status`, the dependencies in an `x-` key, so a bundle that holds tasks still exports 1:1 and reads in any consumer; the lease is the one thing the format cannot carry, and it holds no content ([journal 004](journal/004-2026-12-02-tasks-and-skills.md), [§9](#9-tasks-and-skills)).
- **`skills` is a scope of its own.** An agent must not rewrite the skills it runs under: `write` does not imply `skills`, `admin` does not either, and `skills` alone writes nothing else (journal 004).
- **The linter is permissive because the format is.** An error is non-conformance or a file that cannot be read; every SHOULD is a warning; the fixes are line edits only, checked by re-parsing ([journal 005](journal/005-2026-12-02-okf-linter.md), [`lint.md`](lint.md)).
- **The admin console is one page with no build step** — embedded static files, a CSP without `inline`, API strings through `textContent` — and was checked against a running instance, not against its source ([journal 006](journal/006-2026-12-02-readme-landing-admin.md), `internal/adminui/DESIGN.md`).
- **Every system gets a package from one release pipeline**, with what is still open written down rather than promised ([journal 009](journal/009-2026-12-02-distribution.md), [`releases.md`](releases.md)).
- **The configuration travels as one file.** `capsa config export` writes the shared settings — `CAPSA_DATABASE_URL`, the content key (the key file's value, so the file is self-contained), the embeddings block, the reranker block, `CAPSA_TOOLS`, `CAPSA_MCP_MAX_RESULT_BYTES`, `CAPSA_TASK_LEASE_SECONDS`, `CAPSA_INDEX_INTERVAL_SECONDS` — as a `0600` env file another machine uses as it is, and leaves the machine's own out (`CAPSA_HTTP_ADDR`, the log settings, `READINESS_ADDR`). What must match across machines: the key (a value sealed here is opened there or not at all — the startup check and `capsa config check` prove it), the embedding model with its instruction and prefix (vectors of another model do not compare), and the policy settings (what a token sees, how large an answer is, how long a lease holds). The embedding model's identity is **not recorded** yet: the design exists — the model per chunk, re-embed on change, §8 — and is not built, so `capsa config check` can only warn and ask for the comparison with the export. A token for a client comes with the client's own entry (`token create --client … --transport http|stdio`): over HTTP the URL and the bearer; over stdio the binary and, by reference, the env file — the content key is printed into the export file and nowhere else ([journal 015](journal/015-2026-12-03-the-configuration-travels-as-one-file.md)).
- **Changes are pulled, not pushed; and no private protocol.** A client learns what changed from the feed (`memory_changes`, in flight) and revalidates a cached catalog through `memory_whoami`'s `version` and `catalog_hash` under a one-minute TTL. Push was evaluated against the revision and against OpenCode's client: its events are the MCP Events extension, whose push needs a server's own notification, and the official Go SDK v1.9.0 cannot send one — so capsa waits for the SDK and builds nothing private; an OpenCode automation that polls the feed is the recipe in the meantime ([mcp.md](mcp.md) §6a).
- **The release carries the licences and notices of what it bundles.** `scripts/thirdparty.sh` inventories the modules of the six release targets — not the module graph, which names hundreds capsa never compiles — and fails closed on a licence it does not know or a `NOTICE` file left unreproduced; one was found, in `go.yaml.in/yaml/v3`, and is carried ([`licenses/`](licenses/README.md)).

Rejected outright: typed relations (the spec defers them), MCP resources (content goes through tools), an LLM gateway, agent-issued SQL, an auto-generated key (one that is generated and then lost takes the database with it), an environment variable as the preferred key source (the file wins; §5).

### Evidence from outside

One paper, read on 2026-12-03, kept for what it says about decisions already taken — and for what it does not. A. Fallahpour et al., *Memorilla: Latent Semantic Memory for LLMs*, [arXiv:2610.21375v3](https://arxiv.org/abs/2610.21375) (3 November 2026). What it is: a frozen encoder (Qwen3-Embedding-4B) embeds every chunk once, and a **trainable** module (194 million parameters, trained in three stages on about three million examples plus the benchmarks' own training splits) reads the whole store for each query and emits 16 soft tokens in a frozen decoder's input-embedding space (Qwen3-8B). Against RAG-50 (its cosine-retrieval baseline), Mem0, MemoRAG, xRAG, LLMLingua-2 and full context, on eight benchmarks: personalization (PersonaMem-v2, LaMP-4, LaMP-7 and the authors' PersonalizationV4), long-document QA (NarrativeQA, TriviaQA) and knowledge QA (FactKG, PubMedQA). One paper, one model family; each line below is what its text says.

- **Full context is not an upper bound.** It trails Memorilla on every benchmark but PubMedQA and on 20 of 21 metrics, and RAG-50 exceeds it on 15 — "supplying the entire collection hurts more often than it helps". This is outside evidence for retrieval over stuffing, which §7 chose because a whole corpus in context is 1.2–1.6 M tokens per query.
- **Conceptual questions favor the learned memory; entity-recall questions favor verbatim passages.** On NarrativeQA the memory leads RAG-50 by +4.91 ROUGE-L on "why" and +7.02 on "how", and trails by +3.45 on "who" and +2.93 on "which", "where retrieval can locate the entity name verbatim" (the authors note that question type also varies with answer length and entity frequency). In their limitations: it "can lose fine-grained factual details", and combining latent memory with text retrieval "for the exact entities that retrieval recovers" is named as future work. capsa stores and returns the verbatim text — that is the half the paper says recovers exact facts.
- **An open question, not a plan.** On FactKG, RAG-50 drops from 78.73 to 51.75 as a claim composes one to four facts, while the memory's margin grows from +4.23 p.p. at one entity to +7.59 at four or more (73.5 % of the claims have more than 50 chunks, so part of the gap is evidence RAG-50 never retrieves). capsa measured no gain from expanding hits along the link edges on its own corpus (§7, "No GraphRAG for ranking"); whether a benchmark of composed, multi-entity questions would tell another story is the question the paper leaves capsa with.
- **Tokens.** 394× fewer than full context and 113× fewer than RAG-50 in geometric mean (the "20 to 4,212×" of the conclusion is the range). On PubMedQA, whose four abstracts total 324 tokens, the compact baselines win (LLMLingua-2 at 69.00 % against 59.00 %); "the efficiency gains show up mainly for large collections".
- **The limits the authors state.** A Qwen encoder with a Qwen decoder; transfer across model families is future work; it "may not carry over directly to domains such as coding".

What capsa is not, because of it: Memorilla's memory tokens are useful only to the model whose embedding space they were trained for and whose serving stack injects them. capsa hands text to any model over MCP, so it stays on the text side — the side the paper itself names as the one that recovers exact facts. No Memorilla-like feature is planned.

## 8. Phases

The state on 2026-12-03. *In flight* means a branch was being written that day and nothing was merged: read it as planned, never as done.

| Phase | What | Status |
| ----- | ---- | ------ |
| 0 | Skeleton: schema, embedded migrations under an advisory lock, CI against `pgvector/pgvector:pg16`, `doctor` | done |
| 1 | OKF: import/export with a round trip, the v0.3 consumer rules, versions, edges | done |
| 2 | MCP over Streamable HTTP, tokens with scopes and bundle restriction, audit and query logs | done |
| — | Content sealing: the Box, AAD per row and column, the startup check, the rewrite, `tsv` as a plain column | done |
| 3 | Reranker stage (opt-in): a cross-encoder re-orders the top vector candidates | done as a stage; its evaluation arm — the numbers under `eval/` — is not written |
| 4 | Section-level `memory_edit` with a version check: edit one section of a concept, refuse a stale version | in flight — written in `internal/mcp`, registered once the service has `EditConcept`; `expected_version` on `memory_put` and `memory_deprecate` with it |
| 5 | Files and assets: blobs, upload, text extraction (pdf, docx, txt, md, html, csv, json) | planned; a first piece is in flight — a skill's own files, sealed ([§9](#9-tasks-and-skills)) |
| 6 | Tasks: concepts of type `Task` with a lease-based claim (two agents race, exactly one wins) | done: the domain layer, the four tools and the admin routes ([§9](#9-tasks-and-skills)) |
| 7 | Skills: a bundle of skills an agent reads and improves | done: the domain layer, the four tools and the admin routes; a skill as a folder in flight ([§9](#9-tasks-and-skills)) |
| 8 | stdio transport: a local MCP server that talks to the service | done (`capsa mcp`); the MCP Registry `server.json` is published by the release chain |
| 9 | Admin UI over the admin API | done (`/admin/`, `internal/adminui/`) |
| 10 | Consolidation of episodes into concepts, and forgetting | planned |
| — | The OKF linter: 46 rules, `capsa lint` with `--fix`, the service over stored bundles | done, with the `okf_lint` tool and the admin routes ([`lint.md`](lint.md)) |
| — | MCP revision 2026-07-28 on the official SDK: a stateless core, structured content, `isError`, `tools/list` filtered by scope and by `CAPSA_TOOLS`, server instructions, a byte budget | done; [`mcp.md`](mcp.md) is its contract. In flight, the third phase of that work: `memory_edit` with `expected_version` on the writes, and the change feed `memory_changes` |
| — | Distribution: archives, Linux packages, Scoop, a Homebrew cask, the install script, the GHCR image, the MCP Registry | done ([`releases.md`](releases.md)); the first release to carry the packages and the notices is the next one |

Phases 3 and up are built when the query log (`/api/admin/stats`) shows agents use the memory. The sketch for consolidation, so the direction is on record: after a number of new episodes, or on a timer, an LLM extracts entities and facts from them; for each candidate it sees the top-k similar concepts and decides ADD, UPDATE, DELETE or NOOP. UPDATE stores new content with `generated` refreshed and the episode added to `sources`; a contradiction becomes `status: deprecated` with `superseded_by`, which is OKF-native; a human `verified` event is never touched automatically (the trust tier may drop, which is what §5.3 of the spec intends). Forgetting would run nightly: a concept with a low strength, no pin and no incoming links from non-deprecated concepts for 14 days is marked forgotten and leaves the default search; 90 days later it is deleted. These are write-side functions and will be tested with deterministic scenarios, not a QA benchmark.

## 9. Tasks and skills

Two concept types the domain layer gives a meaning to; the model, the scopes rule, the service API and what is wired are in [`tasks-skills.md`](tasks-skills.md). What belongs here is the decision and the invariant.

A **task** is `type: Task`: its lifecycle in the OKF `status` field (`open`, `in_progress`, `done`, `failed`, `cancelled`), its dependencies in the extension key `x-capsa-depends-on`. A **skill** is `type: Skill` with a `name` and a `description`, stored under `skills/<name>`; its body is the instruction text an agent follows, and writing it takes the `skills` scope. Both are ordinary concepts — verbatim, versioned, sealed, exported 1:1 — so the format outlives the tool.

```mermaid
stateDiagram-v2
  direction LR
  [*] --> open: task_create
  open --> in_progress: task_claim takes the lease
  in_progress --> in_progress: the holder renews the lease, no version
  in_progress --> done: task_update complete
  in_progress --> failed: task_update fail, with a reason
  in_progress --> open: task_update release
  in_progress --> open: the lease ran out, the janitor writes open
  open --> cancelled: memory_put with status cancelled
  done --> [*]
  failed --> [*]
  cancelled --> [*]
  note right of open
    Two agents call task_claim at once: one INSERT wins,
    the other changes nothing and is told the task is claimed.
    Ready means open, every dependency done, no live lease.
  end note
  note right of in_progress
    Every transition is a new version of the concept.
    The lease row holds a token id, a holder and lease_until:
    no content, so nothing sealed.
  end note
```

The invariant: **a task never stays `in_progress` because a worker died.** The claim is one statement (`INSERT … ON CONFLICT (concept_id) DO UPDATE … WHERE lease_until <= now()`), so concurrent claimants serialize on the conflict and exactly one wins; the status write that follows is a version through the ordinary write path, and a claim whose status write fails gives its lease back. The janitor (`ReleaseExpiredTasks`, in the server's worker at start and at every `CAPSA_INDEX_INTERVAL_SECONDS`, with or without an embeddings provider) returns an `in_progress` task with no live lease to `open` as `process:lease-janitor`. The database clock decides when a lease has run out. Renewal is a second `task_claim` with the task's path: the service's `RenewTask` extends a live lease and writes no version, so a task that outlives `CAPSA_TASK_LEASE_SECONDS` (900 s by default) is kept by claiming it again before `lease_expires_at`.

A **skill as a folder** is in flight on `feat/skill-folders`: `<name>/SKILL.md` and the files it needs, stored with the skill and sealed like every content column, with `capsa import --skills` and `capsa export --skills` ([`skills.md`](`skills.md`, in flight)).

## 10. The linter

The rules, the severities and their decisions are in [`lint.md`](lint.md). The decision that belongs here: the engine is permissive because the format is — **an error is non-conformance only (§11.1), or a file that cannot be read as OKF** — and the fixes are deterministic line edits that are checked by re-parsing, so a fix can never damage a file it meant to tidy. The engine is public (`okf.LintBundle`, `okf.LintContent`, `okf.ApplyFixes`): any project that reads OKF can lint it.

## 11. The surfaces in one picture

```mermaid
flowchart LR
  agent["agent<br/>(an MCP client)"] --> bearer["internal/bearer<br/>one gate: token, scopes,<br/>bundle restriction"]
  bearer --> mcp["internal/mcp<br/>/mcp"]
  bearer --> api["internal/api<br/>/api/admin"]
  console["the admin console<br/>/admin/ (static files)"] --> api
  mcp --> svc["internal/service<br/>the domain logic, no SQL"]
  api --> svc
  cli["the capsa CLI<br/>import, lint, encrypt, token"] --> svc
  subgraph boundary["the sealing boundary: the only code that opens a sealed value"]
    store["internal/store<br/>all the SQL; seals on a write, opens on a read"]
  end
  svc --> store
  store --> pg[("PostgreSQL + pgvector<br/>concepts, chunks, versions, edges, leases")]
  svc -. "chunk texts and queries, in plaintext" .-> embed["an embedding provider<br/>Ollama, TEI, OpenRouter"]
  svc -. "the query and the top candidates" .-> rerank["a reranker, optional<br/>TEI, vLLM, Voyage, Cohere"]
```

One process over one database. Every request passes `internal/bearer` once; the handlers hold no logic; the service holds no SQL; and only `internal/store` ever opens a sealed value. The embedding provider and the reranker sit outside the process and see plaintext — the accepted boundary of §5. The release chain has its diagram in [`releases.md`](releases.md).
