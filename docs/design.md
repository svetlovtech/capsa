# capsa design

This document records why capsa is the way it is: what it stores, how a search is answered, why there is no encryption, and which alternatives were measured and rejected. The benchmark reports it cites are in [`eval/`](eval/); the user-facing summary is the [README](../README.md). Numbers are quoted exactly as the reports hold them.

What is built is the state of `main` on 2026-12-04, after the documentation pass for 0.2.0 and the removal of encryption: phases 0–2, plaintext only (the sealing of 0.1.0 removed), the opt-in reranker stage, tasks and skills as folders with their tools and admin routes, the OKF linter with its tool, the MCP server on the official SDK as revision 2026-07-28 with stdio and a byte budget, twenty tools in five groups, the consolidation queue, the embedding model recorded per chunk, the store on HelixDB, one server ([journal 026](journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)), the word search as BM25 on the engine's own index (2026-12-04, [journal 023](journal/023-2026-12-04-word-search-is-bm25-through-pg-search.md)), the admin console and the distribution chain ([§8](#8-phases)). Nothing is in flight. [mcp.md](mcp.md) is the contract of the server. The journal ([`journal/`](journal/)) says how it got here; the README is the user's page, and its tool table is the one table of the MCP contract.

## 1. Goals and non-goals

**Goals**

- Give an agent a memory it can *search by meaning*, in any language the embedding model covers, over documents that share no keyword with the question — and that costs the agent a few kilobytes of reading, not the whole corpus.
- Keep the knowledge in a format that outlives the tool: [OKF v0.3](https://okf.md) markdown bundles, exported 1:1. The database is a cache of the files, not the other way round.
- Be as safe as the one HelixDB server that holds it — and claim nothing more. capsa stores plaintext and has no encryption: the text 0.1.0 could seal was removed in 0.2.0 ([journal 020](journal/020-2026-12-03-encryption-is-removed.md)), after the plaintext mode had become the main path ([journal 018](journal/018-2026-12-03-the-plaintext-mode-is-the-main-path.md)). The server has no authentication of its own beyond the optional `CAPSA_HELIX_API_KEY`, and its protection is the documented one — loopback or an authenticating proxy, an encrypted volume, encrypted backups ([§5](#5-encryption-removed-and-what-stays-to-read-a-010-database)).
- Run on one HelixDB server, named by `CAPSA_HELIX_URL`. No second store, no message queue, no object storage: the graph's vectors, word index and links are one engine's, and the binary builds a missing index of the graph at start.
- Put no LLM in capsa: a search is a vector comparison and a sort, costs nothing per call, and answers in milliseconds; what a remembered note becomes is an agent's decision, which capsa records and never makes.
- Work with a local embeddings endpoint (TEI, Ollama) so that the text never leaves the host, or with a hosted one when quality is worth it.
- Log every search and every write: the query log is what decides whether the next phases get built.
- Let agents share work without tripping over each other: a task is claimed under a lease and only its holder closes it; a skill is text an agent follows, which it cannot rewrite under a mere `write` scope ([journal 004](journal/004-2026-12-02-tasks-and-skills.md)).
- Tell an agent what a consumer will make of a bundle before it is stored: errors are non-conformance only ([journal 005](journal/005-2026-12-02-okf-linter.md)).

**Non-goals**

- Consolidation *by capsa itself*: no model is called to turn raw memories into concepts, to forget, or to handle a contradiction. The queue is built (`memory_remember` appends, `memory_inbox` lists, an agent writes with `derived_from`, `memory_consolidate` marks — [journal 016](journal/016-2026-12-03-the-agent-decides-capsa-proposes.md)); the decision stays the agent's. A built-in worker behind an opt-in `CAPSA_LLM_BASE_URL` is planned for v0.3, and its paragraph comes here before its code.
- Sealed search: an index over sealed vectors in the capsa process, a keyed turn of the vectors, a keyed fingerprint — measured and not built ([§7](#7-decisions), [journal 018](journal/018-2026-12-03-the-plaintext-mode-is-the-main-path.md)).
- Files and assets (PDF, images), text extraction — beyond a skill's own text files.
- Typed relations in OKF (the spec defers them; `x-` keys are kept as-is).
- Agent-issued queries over the knowledge base.
- Latent memory tokens. Soft tokens in a decoder's input-embedding space need
  the serving stack of the model that consumes them — a trained module per
  model family with access to its embedding space — and capsa hands text to
  any model over MCP (§7, "Evidence from outside").
- Multi-tenancy beyond the token's bundle restriction, rate limiting, TLS termination (put a reverse proxy in front), an LLM gateway.

## 2. Data model

The store is one HelixDB server, named by `CAPSA_HELIX_URL` (the pinned image is `ghcr.io/helixdb/helixdb:v0.0.21`; an optional `CAPSA_HELIX_API_KEY`). The binary embeds no schema and runs no migrations: the graph's shape — every label, every property, every index — is the contract's one home, the package comment of `internal/helixdb/schema.go`, and every process builds a missing index of the graph at its start (`helixdb.Ensure`); an index that exists with another definition is refused, never dropped. One request is one transaction under serializable snapshot isolation; there is no transaction across requests and no lock: a write is one native request whose audit row is its last entry, and a page is a native read with one bound ([§7](#7-decisions), [helixdb.md](helixdb.md)).

A **bundle** is a knowledge base: one OKF bundle, addressed by `slug`. A **concept** is one markdown file with YAML frontmatter; it is stored three ways — parsed (`type`, `title`, `description`, `tags`, `status`, …), as `frontmatter`, one JSON string with every key (unknown and `x-` keys included), and verbatim as `content` for a 1:1 export. A **chunk** is a heading-delimited piece of the body with its embedding and the model that made it. An **edge** is a markdown link between two concepts of the same bundle. An **episode** is a raw note an agent left through `memory_remember`; while it waits in the consolidation queue it carries a temporary vector, and its `CITES` edges say which concepts were written from which episodes. A **skill file** is one of the text files a skill loads beside its `SKILL.md`. A **task lease** says who holds a claimed task and until when. **Tokens** carry scopes; the **audit log** records writes and feeds the change feed; the **query log** records searches. Tasks and skills are concepts — of `type: Task` and `type: Skill` ([§9](#9-tasks-and-skills)) — with nothing of their own beyond the lease properties on the task's node and the files behind a skill.

| Label | What it holds, and what hangs under it |
| ----- | -------------------------------------- |
| `Bundle` | `slug` (unique), `title`, `description`, `okf_version`, `settings` (how the bundle is indexed, one JSON string), the two times; under it the concepts and the episodes (`HAS_CONCEPT`, `HAS_EPISODE`) |
| `Concept` | the whole file — `content` verbatim, `body`, `frontmatter` as one JSON string — and the fields the filters and listings need as top-level properties: `path`, `type`, `title`, `description`, `tags`, `status` (raw — `draft`, `stable`, `deprecated`, or whatever the producer wrote; only draft and stable are current knowledge), `stale_after`, `stale_malformed`, `superseded_by`, `trust_tier` (derived at write time from the current `verified` events), `content_hash` (SHA-256 of `content`), `version` (from 1), `created_by`, the two times, `link_paths` (the paths its links name); `key` = `slug + "/" + path`, unique and ranged — the listing's one bound, cut to a bundle's prefix by the client. Under it its chunks (`HAS_CHUNK`), its versions (`HAS_VERSION`), a skill's files (`HAS_FILE`), its links (`LINKS`, OKF's kind a property of the edge) and its tags (`HAS_TAG` to `Tag` nodes). For a task only: the lease is four properties of the node itself — `lease_token`, `lease_holder`, `lease_claimed_at`, `lease_until` — absent when nobody holds it |
| `Chunk` | `ord`, `heading`, `text`, `embedding`? (absent until the provider answered; pending when another known model made it), `embedding_model`? (the model that made it, as the provider names it — absent for a vector made before the model was recorded, which keeps being ranked and is made again); its words are in the engine's BM25 index from its write |
| `Version` | `version`, `content`, `content_hash`, `actor`, `created_at` — one node per changed version; unchanged content is a no-op |
| `SkillFile` | `path`, `media_type`, `size`, `sha256`, `content`, `created_at` — the files of a skill, relative to its folder; current only — a version keeps each `SKILL.md`, nobody keeps an old file |
| `Episode` | under its bundle: `content`, `actor`, `happened_at`, `seq` (from the episode counter — the episode's id and the queue's order), `pending`, `consolidated_at`? (absent while it waits), `outcome` (`applied`, `noop` or `review` — an enum word, never content), and while it waits a backlog `embedding` with its model; `CITES` edges to the concepts written from it |
| `Token` | `name` (unique), `hash` (hex SHA-256 of the plaintext; unique), `prefix` (its first 12 characters), `scopes`, `bundle_ids` (absent = all), the times |
| `Audit` | `seq` (from the audit counter — ids follow commits and have no gap), `at`, `token_id`?, `actor`, `action`, `bundle`?, `path`?, `detail` (a JSON string), `changed`? — the audit trail and the source of the change feed. Actions: `bundle.create`, `bundle.delete`, `bundle.import`, `bundle.import_skills`, `bundle.lint_fix`, `concept.put`, `concept.edit`, `concept.deprecate`, `concept.delete`, `episode.remember`, `episode.consolidate`, `token.create`, `token.revoke`, and the transitions of [§9](#9-tasks-and-skills): `task.create`, `task.claim`, `task.renew`, `task.complete`, `task.fail`, `task.release`, `skill.put`, `skill.replace_files` |
| `QueryLog` | `tool`, `query`, `bundle`?, `mode` (`vector` or `fts`), `latency_ms`, `results`, `top_score`?, `at` — one node per `memory_search` |
| `Counter` | `audit` orders the change feed, `episode` numbers the episodes from 1 — read and grown inside the write that takes a number from it |

What the OKF consumer does with a file (`okf/okf.go`): only `type` is required; a file without frontmatter or without a `type` is not a concept and is skipped, not an error. Unknown keys and types are kept. `status` absent means `stable`. `stale_after` that does not parse marks the concept `stale_malformed`, which is never fresh. The trust tier comes from the *current* `verified` events only — an event is current when its `at` is not before `generated.at`, or when there is no `generated.at`; `human:` verifiers make `human-reviewed`, any other `machine-confirmed`, none `unverified`. `index.md` and `log.md` are reserved and never concepts; neither is stored, so an export regenerates `index.md` and writes no `log.md`. `capsa import --wrap` turns the plain markdown files of a directory (a README, an AGENTS.md) into concepts of type `Document` with synthesized frontmatter; their change detection is by the original file, so the timestamp in the frontmatter does not make every re-import a new version.

### Chunking

`okf.ChunkBody` splits the body along its ATX headings (a `#` inside a code fence is not a heading) into pieces of 700–1400 bytes (`DefaultChunkOptions`, the bounds the benchmark ran with). Small sections are packed in document order until they reach the minimum; a section longer than the maximum is cut at paragraph boundaries outside code fences, a single oversized paragraph at line boundaries. Every chunk carries the breadcrumb of its first section (`Parent > Child`) as its `heading`, and that breadcrumb is prepended to the text before embedding (`Chunk.Input`): the chunk keeps the context of its place in the document.

## 3. Retrieval pipeline

`service.Search` answers one `memory_search`. In order:

1. **Terms.** `Terms(text)` splits the query into lowercase runs of letters and digits of at least two characters, unique, at most 32. They feed the key-term boost of the vector search alone; the word search takes the query's text whole, and the index's tokeniser splits it.
2. **The shared filter.** `store.Filter` holds one bundle (when the request names one), the token's bundle restriction (`BundleIDs`), the type, the tags (a concept qualifies when it carries at least one of them) and `IncludeNotCurrent`. It is the one prefilter *both* search modes walk through — the traversal starts at the bundles it names — so the token's restriction holds whether or not the request names a bundle; it is never a filter applied after a whole-index search, where an excluded hit would still consume the limit. `TestTokenBundleRestrictionHoldsInEverySearchMode` guards this. By default only `draft` and `stable` concepts match: deprecated concepts and concepts of an unknown status drop out of search unless `include_deprecated` is set (`memory_list` has the same switch). A task's status — `open`, `in_progress`, `done`… — is outside that vocabulary on purpose, which is what takes tasks out of search and of the default listing; they have a listing of their own ([§9](#9-tasks-and-skills)).
3. **Vector search** when a provider is configured and answers. The query is embedded with the provider's query instruction (`CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` — unset gives the named model what it needs) and `input_type: query`; a repeated query takes its vector from the cache (`embed.NewCached`, 4 096 entries, keyed by the model's name). `SearchVector` traverses the filter — bundles → concepts → chunks — and ranks with the engine's own vector index, which orders by the distance alone; the service asks a pool of `limit × 4` candidates (wider when a reranker is on), scores `1 − cosine distance`, and sets the order among equal distances itself, so the answer does not depend on the index. Only the chunks the configured model made are ranked, a vector made before the model was recorded included — it is pending (`capsa stats` counts it as `stale_embeddings`) and keeps being ranked until it is made again; a vector another *known* model made is never ranked. The vector indexes are the engine's, built at every start with the provider's width — there is no row-count threshold to wait for and no ef-search setting to tune; the engine's own figures on its index are in [helixdb.md](helixdb.md) §5; through the product on the graph the vectors find 80.0 % R@5 and MRR@10 0.641 ([`eval/helixdb.md`](eval/helixdb.md), 2026-12-05). A first endpoint that fails in a way that can change is asked once more at the fallback (`CAPSA_EMBEDDINGS_FALLBACK_URL`), which serves the same model.
4. **Word search** when no provider is configured, or when the provider fails. `mode` becomes `fts` and `fallback_reason` says why (`no embedding provider configured`, or `embedding provider failed: …`). `SearchFTS` is BM25 on the engine's own index over a chunk's text: every chunk is in the index from its write — no vector to build, no backfill — and the query's text goes in as a parameter, so no syntax of ours reaches a query parser; the engine's tokeniser splits it (lowercased runs of Unicode letters and digits, everything else separating terms — `_`, `-` and an apostrophe split an identifier, camelCase is not split, a run of Han or kana characters is one term; no stemming, no prefix, no language named), the heading is not matched, a chunk carrying any of the terms is a match, and the terms are ORed. The ranking runs over the one prefilter both modes share, then the diversity rule and no key-term boost. It is a fallback, not a peer: measured through the product on the benchmark corpus it found 56 % R@5 where the vectors found 87 % ([`eval/fts_bm25.md`](eval/fts_bm25.md), 2026-12-04) — measured before the graph, on the store it replaced; on the graph it found 58.6 % R@5 and MRR 0.419 ([`eval/helixdb.md`](eval/helixdb.md), 2026-12-05). What it does not do: cross a language, find a word by a prefix or an inflection, or find an identifier by more than one of its parts (an underscore splits it — one of its runs finds it). And it always answers a query that carries a letter or a digit: the match is a disjunction.
5. **Re-scoring.** `rerank` applies the cheap, measured tweaks on top of the provider's order. A chunk that literally contains a query term of four or more characters (in `heading + text`, lowercased) gains `0.02` per term, capped at `0.06` — identifiers and numbers stay findable whatever the model makes of them. Then a stable sort by score, and at most two chunks per concept among the first five results (`diversityWindow`), so one long document cannot fill the answer. Cut to `limit` (default 8, maximum 50).
6. **Confidence.** `low_confidence` is true for a vector answer with no hits, a best score under `0.3`, or a top-two gap under `0.01`. It is advisory: the cosine of an unanswerable question overlaps that of an answerable one (§4), so a threshold cannot replace reading the chunks. The tool description tells the agent so.
7. **Log.** One `QueryLog` node (tool, query text, mode, latency, result count, top score) and a touch of the token's `last_used_at`.

The answer is JSON: `{mode, hits[{bundle, path, type, title, description, status, trust_tier, stale, heading, text, score, version}], low_confidence, fallback_reason?}`. `mode` is `vector`, `fts`, or `vector+rerank` when the reranker is on. `score` is the cosine similarity in `vector` mode and the BM25 score in `fts` mode; the two are not comparable. `stale` is true when `stale_after` has passed or was malformed. The agent reads chunks, then calls `memory_get` for a concept's whole file.

**No `mode` argument on `memory_search`** (2026-12-03). An on-demand word search — `fts` with an embedder configured — and a literal one were both considered and dropped by the owner: simpler is better; the default model and `bge-m3` win every category of the benchmark, identifiers included (on `agentops-okf`, `exact` 87 % for the default vectors against the word search's 47 % and the harness's grep's 60 %, §4), and a merged ranking measured worse than vectors alone on both corpora (RRF 89 % R@5 against 91 % on the first, 74–79 % against 87 % on `agentops-okf`, §7). Either returns when an eval shows a category where words with an embedder beat vectors — and one arm is a sliver of that, not yet the evidence: `or:qwen3-4b`, a smaller model, was under the word search on the five `current` questions of the first corpus.

`memory_get` returns the concept (whole file, status, trust tier, staleness, supersession, version) with its neighbours over the `LINKS` edges — the graph is for navigation, not for ranking (§7). `memory_put` stores a whole file as a concept under `expected_version` (absent: no check; `0`: creates only; `n`: must match): a new path creates it, the same path with a changed `content_hash` stores a new version, unchanged content is a no-op success; the chunks whose text changed are replaced and embedded at once when the provider answers, else left for the worker — the rest keep their vectors. `memory_edit` changes one section of a body (replace, append, delete, rename) under `expected_version`; the frontmatter never moves through it, and a Task is refused. `memory_changes` lists what changed since a cursor — the audit log's row id — with identifiers and versions only. A `type: Skill` file is refused there without the `skills` scope. `memory_deprecate` rewrites only the `status` and `superseded_by` lines of the frontmatter and stores that as a new version. `memory_remember` appends a note to the bundle's episode log (≤ 64 KiB) — append-only, **not searched** by `memory_search`. It is a queue: `memory_inbox` lists what waits, an agent consolidates it with a write that cites the episodes (`derived_from`), `memory_consolidate` marks them (phase 10), and no model is called on the way. Knowledge that must be found at once still goes through `memory_put`.

The order of a write and of a read, as the README draws them (the sources of its two sequence diagrams):

```mermaid
sequenceDiagram
  autonumber
  participant A as agent
  participant S as internal/service
  participant R as internal/store
  participant D as HelixDB
  participant E as embedding provider
  A->>S: memory_put(bundle, path, content, expected_version?)
  S->>S: parse the file: refuse one without a type, and a Skill needs the skills scope
  S->>R: upsert the concept in one request
  R->>D: lookup, then the guarded write: title, description, frontmatter, body, content, in plaintext
  R->>D: the chunks whose text changed replaced in the same request — each one's words<br/>in the word search index from the write — and a version node when the content changed
  S->>E: the new chunk texts, in plaintext
  E-->>S: vectors, 1024 wide, the model recorded per chunk
  S->>R: store the embeddings
  Note over S,E: no provider, or it failed: the chunks stay pending,<br/>and the worker embeds them at its next pass
  S->>R: the links resolved inside the write; the audit row as the request's last entry
  S-->>A: bundle, path, version, created, status, trust_tier, changed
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
  S->>E: the query, in plaintext (a cached vector when it repeats)
  E-->>S: the query vector
  S->>R: SearchVector with one filter
  Note over R: the prefilter both search modes share: bundle, type, tags,<br/>current concepts only, the token's bundle restriction,<br/>and the model that made each vector
  R->>R: the filter's traversal, then the engine's ranking over the vector index —<br/>a pool of limit x 4 candidates (wider with a reranker), then the chunks' text and titles
  R-->>S: the candidates
  opt a reranker is configured
    S->>X: the query and the best chunk of each of the first CAPSA_RERANK_CANDIDATES concepts
    X-->>S: a relevance score per candidate
  end
  S->>S: the reranker's order, or lexRerank: a key-term boost of 0.02 per term, cap 0.06,<br/>then at most 2 chunks per concept among the first 5, then cut to the limit
  S->>R: one row in the query log (the query text, mode, latency) and touch the token
  S-->>A: mode, hits, low_confidence, fallback_reason, reranker
  Note over S,E: no provider, or it failed: the word search, mode fts
```

An import and an export are the two directions of the same projection:

```mermaid
flowchart LR
  dir["a directory of OKF markdown"] -->|"capsa lint --dir"| lint["46 rules; an error is<br/>non-conformance only"]
  dir -->|"capsa import --dir --slug"| scan["scan the directory<br/>index.md and log.md are reserved"]
  scan --> counts["lint counts in the import's JSON<br/>never block it"]
  scan --> concepts["Concept nodes<br/>the parsed properties, the frontmatter,<br/>the file verbatim; unchanged files are skipped"]
  concepts --> chunks["Chunk nodes<br/>cut by headings, 700 to 1400 bytes"]
  concepts --> edges["LINKS edges<br/>one per link between two concepts"]
  chunks -->|"capsa index, or the worker"| vectors["the vectors on the chunks, 1024 wide,<br/>the model recorded per chunk"]
  concepts -->|"capsa export --slug --dir"| out["the same files, byte for byte,<br/>plus a regenerated index.md"]
```

An **indexing worker** (`Server.RunWorker`, every `CAPSA_INDEX_INTERVAL_SECONDS`) embeds the waiting episodes first and then the chunks a write or an import left pending while the provider was down, 256 at a time — a batch the provider refuses is tried one chunk at a time, at most eight before the provider is taken for down, and a refused chunk stays pending behind the pass, so one text a model cannot take does not hold the queue back. Nothing of the content is rebuilt at start: a chunk's words are in the word search index from its write. `capsa index` does the embedding from the CLI, and exits 1 without an endpoint — its one document, `{embedded, failed}`, printed first; a chunk that stays pending is counted in `failed` and makes the command exit 1.

**Reranker stage (opt-in).** With `CAPSA_RERANK_BASE_URL` set, the best chunk of each of the first `CAPSA_RERANK_CANDIDATES` (default 20) concepts of the vector order goes to a cross-encoder over HTTP (`internal/rerank`: `/rerank` on the base URL, 30 s timeout) and come back in the provider's order; the result reports `mode: "vector+rerank"`. `CAPSA_RERANK_MIN_SCORE` (default 0, off) drops candidates the provider scored below it. The request shape is inferred from the host (`CAPSA_RERANK_API` overrides it): OpenRouter, Jina, vLLM and Text Embeddings Inference speak `generic` (`{model, query, documents, top_n}`, bearer); Voyage `voyage` (`top_k`, `truncation`, `x-api-key`); Cohere `cohere` (`documents: [{text}]`, bearer). A failing reranker never fails the search: the vector order answers and the result's fallback reason says the reranker did not. Off by default — vectors alone measured well, a reranker is one more network call per query, and it is a second provider that sees the query and the candidate texts in plaintext. Ollama has no rerank endpoint, so a local reranker is TEI or vLLM.

## 4. Embedding model

Any OpenAI-compatible `/embeddings` endpoint (`internal/embed/openai.go`): batches of 64, `dimensions` at the configured width (512 by default since 2026-12-05; MRL), `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS` a request (30 s by default; a batch that runs out of it is split in halves down to one text — [journal 022](journal/022-2026-12-03-a-batch-splits-on-a-timeout.md)), retries what can change three times with backoff, refuses an answer with the wrong dimension or fewer vectors than texts. The text a chunk is embedded as is `CAPSA_EMBEDDINGS_RECIPE` — `v2` by default since 2026-12-05, the concept's title before the chunk's text (on the graph 88.6 % against 80.0 % R@5, [presets.md](eval/presets.md)); `v1` is the breadcrumb and the text. The width is `CAPSA_EMBEDDINGS_DIM` — 512 by default since 2026-12-05, 1024 before it, from 64 to 4096 — and the engine's vector indexes are built at it; a vector's identity is the model, the recipe and the width — none at 1024, the width every graph had before the width was a setting ([presets.md](eval/presets.md) §5). **A change of width on a graph that holds vectors is not supported yet**: on HelixDB v0.0.21 the old vectors must be cleared first, and no path of capsa clears them (the README's configuration table). Vectors of different models are not comparable, and the store says which model made each: a chunk's `embedding_model`. A model switch is `CAPSA_EMBEDDINGS_MODEL` changed and `capsa index` run; until then the old vectors are not ranked and the new ones are made in the background (a vector made before the model was recorded keeps being ranked and is made again too). A second endpoint serving the same model (`CAPSA_EMBEDDINGS_FALLBACK_URL`) is asked once when the first fails in a way that can change. The endpoints the settings were tested against, at 1024 wide: OpenRouter (`https://openrouter.ai/api/v1`, the default model, key), Ollama (`http://127.0.0.1:11434/v1`, `bge-m3` or `qwen3-embedding:0.6b`, both 1024 dims, no key), Text Embeddings Inference (`http://127.0.0.1:8080/v1`, no key), OpenAI itself (`https://api.openai.com/v1`, `text-embedding-3-small` or `-large` at `dimensions: 1024`, key). The query instruction follows the model when `CAPSA_EMBEDDINGS_QUERY_INSTRUCTION` is left unset (`queryInstructionOf`): Qwen3 expects one and gets Qwen's; `bge-m3` expects none and gets none. An explicit value is sent as written, an explicitly empty one sends none — `envInstruction` in `config.go` is what keeps an empty value from falling back to the default.

The default is `qwen/qwen3-embedding-8b` with the instruction prefix of its model card before every query. The decision rests on this measurement.

### The benchmark

75 questions over a real OKF bundle (899 files; the qwen3-8b run embedded 1,158,397 tokens): 70 answerable with a gold file each, 5 unanswerable. The questions were written by a separate agent that knew nothing of the retrieval methods (**blind**). Two gold sets: *strict* (the file the author named) and *lenient* (any file that contains the answer, one rule: ≥ 80 % of the answer's tokens). Categories: exact (15), morph (15), paraphrase (15), xling (10), multi (10), current (5), negative (5). The metric is **file-level recall** — a hit is a gold file in the top-k — and the cost is **bytes an agent reads up to the first hit** (whole files for grep, chunks for chunked methods). The question set is not published because it references private documents.

**Two corpora, and no table mixes them.** The question set of the first experiment was written over a repository-docs corpus, and that is where the ten-model comparison below was measured ([`eval/models_strict.md`](eval/models_strict.md)](eval/models_strict.md)). The 75 questions were then merged and re-pointed at a second corpus, `agentops-okf` (899 files, 5,758 chunks through the product), and that is where everything measured since runs: the product's two word searches and the vector arms recomputed on it ([`eval/agentops_okf.md`](eval/agentops_okf.md)](eval/agentops_okf.md)). Until 2026-12-04 a row of one corpus stood in a table of the other; every table here is one corpus now.

On `agentops-okf`, the product and the first experiment's vectors on the same questions — measured before the graph, on the store it replaced ([journal 026](journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)); the graph's rows were added from a run through the product on 2026-12-05 ([`eval/helixdb.md`](eval/helixdb.md)) and the rows measured before the graph are kept for the comparison:

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | how |
|---|---|---|---|---|---|---|
| **search by words: BM25 on the engine's index — the product on the graph** | **30%** | **50%** | **59%** | **67%** | **0.419** | `memory_search`, no provider, 2026-12-05 ([`eval/helixdb.md`](eval/helixdb.md)) |
| **vectors, the default model, no rerank — the product on the graph** | 51% | 74% | **80%** | 86% | **0.641** | the same |
| **the same + `rerank-3-lite` over 20 concepts — the product on the graph** | **64%** | **89%** | **90%** | **90%** | **0.761** | the same |
| search by words: BM25 — the store before the graph | 29% | 47% | 56% | 60% | 0.390 | `memory_search`, no provider, 2026-12-04 ([`eval/fts_bm25.md`](eval/fts_bm25.md)) |
| the word search until then: `tsvector`, the five-character cut | 9% | 16% | 24% | 29% | 0.142 | `memory_search`, no provider, 2026-12-03 ([`eval/fts_neutral.md`](eval/fts_neutral.md)) |
| the word search + `rerank-3-lite` over 20 concepts — the store before the graph | 49% | 69% | 69% | 69% | 0.583 | `memory_search`, no provider, 2026-12-04 ([`eval/rerank.md`](eval/rerank.md)) |
| vectors, the default model, no rerank — the store before the graph | 51% | 71% | 80% | 86% | 0.634 | `memory_search`, the vectors the product made, 2026-12-04 ([`eval/rerank.md`](eval/rerank.md)) |
| the same + `rerank-3-lite` over 20 concepts — the store before the graph | 63% | 87% | 89% | 89% | 0.746 | the same |
| grep-literal (the harness's) | 13% | 27% | 36% | 51% | 0.236 | hit lists of 2026-12-02, recomputed 2026-12-04 |
| the experiment's vectors, or:qwen3-8b, no rerank | 57% | 80% | 87% | 93% | 0.698 | the experiment's loader over its own chunks; recomputed 2026-12-04 |
| or:qwen3-8b + qwen3-reranker-8b | 74% | 91% | 91% | 91% | 0.826 | the same |

**The repository-docs corpus.** The vector rows of the tables below are the spike's loader's; its `fts-chunk` row (69 % R@5) was the spike's own query builder, with a hand-written stop list and the five-character cut — never the product's, and on neither corpus does the product answer that well.

Strict gold set ([`eval/models_strict.md`](eval/models_strict.md)):


| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
| vector (local bge-m3) | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:pplx-0.6b | 61% | 84% | 89% | 93% | 0.742 | 89% | 3.3 | 0 |
| or:bge-m3-hosted | 60% | 86% | 91% | 96% | 0.727 | 90% | 3.3 | 0 |
| or:e5-large | 53% | 79% | 84% | 87% | 0.670 | 83% | 4.1 | 0 |
| or:qwen3-8b | 70% | 89% | 93% | 97% | 0.804 | 96% | 2.2 | 0 |
| or:qwen3-4b | 61% | 84% | 93% | 99% | 0.754 | 99% | 1.9 | 0 |
| or:oai-3-small | 59% | 81% | 87% | 90% | 0.708 | 83% | 3.6 | 0 |
| or:titan-v2 | 54% | 83% | 87% | 90% | 0.692 | 89% | 4.2 | 0 |
| or:voyage-4-lite | 63% | 79% | 89% | 91% | 0.726 | 86% | 2.4 | 0 |

Lenient gold set ([`eval/models_strict_lenient.md`](eval/models_strict_lenient.md)); the product was not run on this set:

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 24% | 43% | 50% | 66% | 0.375 | 44% | 313.8 | 0 |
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

| category | n | grep-literal | vector (local bge-m3) | or:qwen3-8b | or:qwen3-4b |
|---|---|---|---|---|---|
| exact | 15 | 47% | 93% | 93% | 100% |
| morph | 15 | 27% | 100% | 100% | 100% |
| paraphrase | 15 | 33% | 67% | 87% | 93% |
| xling | 10 | 20% | 100% | 90% | 100% |
| multi | 10 | 50% | 100% | 100% | 90% |
| current | 5 | 60% | 100% | 80% | 40% |
| negative (returned anything) | 5 | 100% | 100% | 100% | 100% |

By category on `agentops-okf`, measured before the graph (2026-12-04; the graph's hits by category are in [`eval/helixdb.md`](eval/helixdb.md)) — the word search as BM25 against the product's vectors with no rerank, R@5: `exact` 47 % against 67 %, `morph` 53 % against 73 %, `paraphrase` 73 % against 87 %, `xling` 20 % against 80 %, `multi` 80 % against 100 %, `current` 60 % against 80 % ([`eval/fts_bm25.md`](eval/fts_bm25.md), [`eval/rerank.md`](eval/rerank.md)).

The multimodal candidate, [`eval/models_pplx_v2.md`](eval/models_pplx_v2.md) (`pplx-embed-v2-context-0.6b`, text and image, needs `input_type`; the spike's full-text row left out as above):

| method | R@1 | R@3 | R@5 | R@10 | MRR@10 | all-gold@10 | avg KB to answer | no-result |
|---|---|---|---|---|---|---|---|---|
| grep-literal | 6% | 29% | 37% | 61% | 0.224 | 53% | 420.7 | 0 |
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
2. **The word search is a fallback, and since 2026-12-04 a real one.** Through the product on `agentops-okf` — `memory_search` with no embeddings provider, measured before the graph, on the store it replaced ([journal 026](journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)) — the BM25 word search found 56 % R@5 and MRR 0.390 (2026-12-04), where the `tsvector` build found 24 % and 0.142 (2026-12-03); grep found 36 % and the vectors 87 %. On the graph, through the product, it finds 58.6 % R@5 and MRR 0.419 ([`eval/helixdb.md`](eval/helixdb.md), 2026-12-05). It is what answers when the provider is down, and an installation that wants search by meaning gets an endpoint: the vectors were 31 points above the best words on this corpus, and all of it in meaning — paraphrase, another language, another inflection. The earlier reports under `eval/` carry an `fts-chunk` row at 69 % R@5: that was the spike's own loader and query builder on its own corpus, not capsa's path.
3. **hosted bge-m3 equals local bge-m3** (0 / 69 / 1; the metrics match to the digit). Compare in the cloud, run locally: the quality carries over.
4. **qwen3-embedding-8b is the best quality at the cheapest paid tier** (the same $0.010/M as bge-m3): R@1 +10 p.p., paraphrase R@5 67 % → 87 %, all-gold@10 96 % against 90 %. Its MRR advantage over bge-m3 is real (paired 95 % CI of the MRR difference +0.012…+0.144, which excludes zero); its R@5 difference is not distinguishable (−4…+7 p.p.) because bge-m3 is already at 91 %. The price of the 8B model is that it does not fit a small local box: it is a hosted model, and the text goes to the provider. A query costs ~1.3 s against ~0.4 s for bge-m3.
5. **qwen3-4b is worse than 8b and dearer**: 16 losses, 40 % on the `current` category. Not taken, though it would run locally.
6. **The $0.020 tier** (oai-3-small, titan-v2, voyage-4-lite) **and e5-large** are at bge-m3's level or below for twice the price; e5-large also truncates at 512 tokens (638 chunks cut).
7. **pplx-embed-v2-context-0.6b** is at bge-m3's R@5 (90 %) with a better MRR (0.784) and the same paraphrase score (67 %); it accepts images, which makes it the candidate for a visual bundle (PDF pages, screenshots — searched without OCR, in the same space as text) if that need is confirmed. It requires `input_type`.
8. **No model abstains on cosine.** Top-1 cosine, answerable against unanswerable: qwen3-8b 0.679 against 0.676; bge-m3 0.624 against 0.555 (the widest gap, still overlapping); e5-large 0.853 against 0.848. Every method returned something for 100 % of the negative questions. This is why `low_confidence` is advisory and why the agent must read the chunks.
9. **Money does not decide at this size**: $0.005–0.024 for a full indexation, about $0.3 per million queries. The choice is quality against dependence and privacy. Hence: `qwen3-embedding-8b` as the hosted default, `bge-m3` locally (Ollama, no key) as the option with no external dependency — `CAPSA_EMBEDDINGS_BASE_URL` points at either.

## 5. Encryption: removed, and what stays to read a 0.1.0 database

**capsa stores plaintext and has no encryption.** The decision of [journal 018](journal/018-2026-12-03-the-plaintext-mode-is-the-main-path.md) — sealing opt-in and off by default, the plaintext mode the main path — held until the evening of 2026-12-03, when the owner removed the option itself; [journal 020](journal/020-2026-12-03-encryption-is-removed.md) has the record, and this section was rewritten after it. What 0.1.0 built is described below as it was; none of it is in the binary any more — no Box, no `capsa decrypt`, no startup check — and a 0.1.0 database does not carry over to the graph except through files (`capsa export` there, `capsa import` here; episodes, tokens, the audit log and the query log have no export). Nothing here is a mode a user can choose.

**What the graph holds.** Every content property in plaintext: the `title`, `description`, `frontmatter`, `body` and `content` of a concept; the `content` of a version; the `heading` and `text` of a chunk; the `content` of an episode; the `query` of a query-log row; the `content` of a skill's file. The structural properties the filters and listings need — `path`, `type`, `tags`, `status`, `superseded_by`, `stale_after`, `trust_tier`, the bundle `slug`, `title` and `description` — were plaintext under 0.1.0 too, because a WHERE clause cannot run over ciphertext without leaking the same thing to the database; so were the vectors (`embedding`) and the model names that made them (`embedding_model`), `content_hash` and a skill file's `sha256` (they make unchanged content a no-op), the tokens, the audit log and the metadata of the query log. That is what sealing never covered: it was for the *text*, and a dump still showed the shape of the knowledge and the vectors, which are a function of the text. The full lists are in [SECURITY.md](../SECURITY.md). What replaces it is the server's own protection: a HelixDB server has no authentication of its own beyond the optional `CAPSA_HELIX_API_KEY`, so the boundary is the network — loopback, a private network or an authenticating proxy where it must leave the host, its data directory on an encrypted volume, TLS between capsa and the server when they are not on one host, and backups whose cipher is on (the README has the recipe, with each setting's source).

**No setting takes a key.** There is none to give: `CAPSA_CONTENT_KEY` and `CAPSA_CONTENT_KEY_FILE` are no settings, and nothing reads them. No write seals: a chunk's words are in the word search index from its write — the index is never withheld.

**What capsa 0.2.x held, and the way over.** capsa 0.2.x could still open a database that 0.1.0 had sealed: the text was sealed with a key the operator gave, under AES-GCM, and 0.2.x carried a reader for it, a command named `capsa decrypt` that opened the whole database, and a check at every start. None of that code is in this tree, and nothing on the graph reads such a database. The way from a 0.1.0 database to this one is files only, in three steps, on the old binary first: `capsa decrypt --yes` there, with the key 0.1.0 was given; then `capsa export` there; then `capsa import` here. Episodes, tokens, the audit log and the query log have no export and do not come over. The record of how it worked and of why the option was removed is in [journal 018](journal/018-2026-12-03-the-plaintext-mode-is-the-main-path.md) — the decision that made sealing opt-in — and [journal 020](journal/020-2026-12-03-encryption-is-removed.md) — the removal; the detail of how it worked is left to those two entries.

**A lost 0.1.0 key is a sealed database for good:** there is no escrow and no recovery.

**The embedding boundary.** The embedding provider sees plaintext: `openPending` reads the chunk texts the indexer sends, a waiting episode's text goes to it for the queue's backlog vector, and a query is sent as the agent wrote it. The database stores them in plaintext as well. Both endpoints see every text when a fallback is configured. That is the accepted boundary of the design: a local endpoint (TEI, Ollama) keeps it on the host; a hosted one does not — and `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` is a request to the providers behind OpenRouter, not a guarantee.

## 6. API surfaces

Everything is one process over one database, bound to `CAPSA_HTTP_ADDR` (loopback by default).

| Route | Auth | What |
| ----- | ---- | ---- |
| `GET /healthz` | none | `{status: ok, service: capsa, version}` |
| `GET /readyz` | none | 200 `{status: ready}` when the HelixDB server is reached, 503 otherwise; `capsa ready` probes it (loopback only) |
| `/mcp` (POST carries JSON-RPC) | bearer, any scope | MCP, revision 2026-07-28, stateless; each tool checks its own scope; `tools/list` is the configured groups ∩ the token's scopes, cached for a minute (private). `capsa mcp` is the same server over stdio, as one token |
| `/api/admin/*` | bearer, `admin` scope — or, on this API alone, the session cookie of a login | the admin REST API, below |
| `POST /api/admin/login`, `POST /api/admin/logout`, `GET /api/admin/me` | the login's own door; a loopback peer and the console's own origin alone | a session in an `HttpOnly` cookie, its end, and who it belongs to (`{login}`) |
| `/admin/` | none for the page, a loopback peer alone (404 from any other); the data behind it needs the token or the session | the admin console, embedded static files |

Errors are JSON: `{"detail": "…"}`. `bearer.Wrap` is the one gate for both the MCP endpoint and the admin API: a missing `Authorization` header is 401; an unknown or revoked token is 403; a token store that fails is 503 (not "invalid token" — that made agents re-issue good tokens); a missing scope is 403 with the token's name and the scope it lacks. On the admin API the gate is `bearer.WrapAdmin`: a bearer as on `/mcp`, or the session's cookie — admitted from the console's own origin (`SameOrigin`: `Sec-Fetch-Site` is `same-origin` or `none`, or `Origin`'s host is `Host`; else 403, the session untouched) and from loopback alone (the TCP peer, never a header), as a token with the `admin` scope and no bundle restriction; a session that ended is 401 with the cookie cleared. Counted by the engine's own diagnostics (2026-12-05): a login that opens is two requests and a refused one two; the gate is one read before any route under a session (`/me` three in all), and the logout four.

MCP tools (`internal/mcp`; [mcp.md](mcp.md) is the contract, and the README's "MCP tools" table is the one user-facing table): twenty-one registered, in five groups and the house order of `tools/list` — the memory group `memory_search`, `memory_get`, `memory_list`, `memory_changes` (read), `memory_edit`, `memory_put`, `memory_deprecate`, `memory_remember` (write); the `consolidate` group `memory_inbox` (read) and `memory_consolidate` (write); `okf_lint` (read; `write` for `fix: apply`); the task group `task_list` (read), `task_claim`, `task_create`, `task_update`, `task_note` (write); the skill group `skill_list`, `skill_get` (read), `skill_put`, `skill_deprecate` (`skills`); and `memory_whoami`, every valid token's. `memory` is always on; the other four are `CAPSA_TOOLS`. Every answer is one JSON object in `structuredContent` and as the text, with an `outputSchema` the SDK derives from the output struct; an error is an `isError` result naming the tool and the cause; nothing is larger than `CAPSA_MCP_MAX_RESULT_BYTES` ([§11](#11-the-surfaces-in-one-picture) has the picture).

Admin REST API (`internal/api/admin.go`), 41 routes behind `admin` — a bearer, or the session's cookie — and the login's three beside them (`internal/api/login.go`: `login` outside the bearer, `logout` and `me` behind the same gate). A bundle-restricted token sees its bundles only (the routes of the whole installation answer 403):

| Method and path | Body / query | Response |
| --------------- | ------------ | -------- |
| `GET /api/admin/bundles` | — | `[{slug, title, description, okf_version, created_at, concepts, chunks, indexed, pending_chunks, episodes_waiting, settings}]` — every count of every bundle in one request; a restricted token sees its own only |
| `POST /api/admin/bundles` | `{slug, title?, description?}` | 201 `{id, slug, title, description}`; 409 when the slug is taken |
| `DELETE /api/admin/bundles/{slug}` | — | `{deleted: slug}` — removes the bundle and, with its relationships, everything in it |
| `GET /api/admin/bundles/{slug}/concepts` | `?prefix=`, `?include_deprecated=true` | `{concepts: […]}` |
| `GET /api/admin/bundles/{slug}/concepts/{path...}` | — | the concept view |
| `PUT /api/admin/bundles/{slug}/concepts/{path...}` | `{content, expected_version?}` | 201 or 200 `{bundle, path, version, created, status, trust_tier}`; 409 on a version mismatch |
| `GET /api/admin/bundles/{slug}/versions/{path...}`, `GET …/version/{n}/{path...}` | `?limit=`, `?before=` on the list | the concept's versions newest first — `version`, `actor`, `created_at`, `size`, `content_hash`, a page with `next_before` — and one of them whole; the kind comes before the path because the mux cannot follow a `{path...}` wildcard with a literal |
| `GET /api/admin/bundles/{slug}/chunks/{path...}` | `?limit=`, `?after=` | the concept's chunks in ordinal order — `ord`, `heading`, `size`, `hash`, `embedding_model`, `pending` — a page with `next_after`; never the text, never the vector |
| `GET /api/admin/bundles/{slug}/lease/{path...}` | — | the lease on a task — `{lease: {holder, claimed_at, expires_at, live}}`, or `null` — as data for the reader; never the token's id |
| `GET /api/admin/bundles/{slug}/episodes` | `?limit=` (default 50, clamped 20–200) | `{episodes: [{id, content, actor, happened_at, consolidated_at, outcome, cited_by}], remaining}` — each note with its state and the concepts written from it |
| `GET /api/admin/search` | `?q=`, `?bundle=`, `?limit=`, `?mode=vector\|word`, `?rerank=on\|off` | the `memory_search` answer with `latency_ms` and each hit's `source`, `ord` and `search_score`, with the admin token as the caller |
| `POST /api/admin/bundles/{slug}/episodes/consolidate` | `{episodes, outcome, paths, task}` | the mark, as `memory_consolidate` makes it — for a person clearing junk from the queue |
| `GET /api/admin/bundles/{slug}/episodes/inbox` | `?after=` (an episode id), `?limit=` (default 50, at most 100) | the agent's inbox (`memory_inbox`'s own read): the waiting episodes after the cursor — `remaining`, `oldest_at`, `mode` (`vector`, or `time` without an embeddings provider: no candidates), `fallback_reason`, `truncated` with `next_cursor`, `clusters` (`episodes`, `suggest`, `candidates` — the paths best first), `episodes` and `candidates` (each with the heading and an excerpt of its best chunk; a score, never a vector) |
| `GET /api/admin/bundles/{slug}/episodes/{id}` | `?offset=`, `?limit=` | one waiting episode in a window of its text — up to 4 KiB at a character's edge, `truncated` with `next_offset` the rest; a consolidated episode answers 404, and so does a bundle outside the token's restriction |
| `GET /api/admin/status` | — | `{embeddings, episodes_waiting, stale_embeddings, reranker?, chunks_indexed, chunks_total, memory: {heap_in_use_bytes, resident_bytes}}`, and with `?rows=1` `bundles: [{slug, concepts, chunks, indexed, pending}]` — the pair is two counts over the label (every chunk, less the ones pending for the configured identity); the rows are the listing's counts, a bundle a row, which walk every chunk (75 ms at 1,003 chunks) and are asked apart; `memory` is capsa's own process, never the engine's |
| `GET /api/admin/bundles/{slug}/lint`, `POST …/lint/fix` | `{apply: false}` for the fix | the lint report; with the fix, `{report, fixes[]}` |
| `GET /api/admin/bundles/{slug}/tasks`, `POST …/tasks` | `?status=&prefix=&limit=&cursor=`; the create body | `{tasks, next_cursor}`; the new task |
| `POST /api/admin/bundles/{slug}/tasks/{claim, claim-next, renew, complete, fail, release}` | `{"path"}` (the task in the body; `reason` with `fail`) | the task after the call |
| `GET /api/admin/bundles/{slug}/skills`, `GET/PUT …/skills/{name...}`, `POST …/skills/deprecate` | `{description, body, expected_version?}`; `{name, superseded_by?}` | the skill |
| `GET /api/admin/tokens` | — | `{tokens: […]}` — never the hash, never a plaintext |
| `POST /api/admin/tokens` | `{name, scopes[], bundles[]}` | 201 with the plaintext, once |
| `DELETE /api/admin/tokens/{id}` | — | `{revoked: id}` |
| `GET /api/admin/stats` | — | `{bundles, queries: [{tool, calls, vector_calls, avg_latency_ms, avg_results, last_used_at}], tokens, resends: {writes, resends, exhausted}}` — the last one is the server process's own count of the requests its write sender took, sent again after a conflict, and gave up on |
| `GET /api/admin/queries` | `?limit=` (default 100, max 1000) | `{queries: […]}` |
| `GET /api/admin/audit` | `?limit=` (default 100, max 1000) | `{audit: […]}` |

Status mapping: 404 unknown bundle or concept, 403 a bundle the token may not touch, 400 an invalid concept, path, scope, query or mode (and the invalid task and skill errors), 409 a taken slug, a claimed task, a lease that ran out or a version conflict, 422 a malformed JSON body, 413 a body over 4 MiB. Every write through the API is audited as `admin:<token name>`.

**The search playground** is the React console's first screen (`/admin/search`), fed by `GET /api/admin/search` with a named leg (`mode`) and `rerank=off`, by `/status` (which legs and which reranker the server has) and by `/queries`. For the developer of agents — «why did the search return this» — it runs one query leg by leg, vector and word, each with its own limit, bundle and reranker setting, and shows **one table per leg, never merged and never sorted across**: the scores of the legs are not comparable, and a hit in two legs keeps its place in each. A table's head names the mode the server answered with, the reranker and the latency (`latency_ms`), and says when the answer is a fallback or is flagged low confidence. A hit's margin carries its place, its score in tabular figures, the vector's score beside the reranker's (`search_score`) and its source as a chip with a text label, the model that made its vector («pending» while the index pass owes it another — a chunk found by its words before its vector is current); its body is the text as the agent reads it, the heading and «more like this chunk». Under each table, openable, **what the agent gets** (`agent_answer`, `agent_bytes`): the same answer as `memory_search` shapes it — a JSON string with the tool's keys alone and its count of bytes, before the tool's byte budget (the fitting to the budget is the MCP server's own and does not reach the admin route; a test pins the document and the count of bytes against `/mcp` on an answer under the budget — a client's library orders the keys its own way). A leg before its first search says what to do; an empty answer says what to try — the other leg, other words — and the word leg adds that a word is matched whole. Under the tables the newest rows of the query log — mode, latency, count, filtered by tool and mode — and a row runs its query again from what the page holds: a query is content, kept in the page's memory alone, never in a URL or a storage. The search route writes no access log, and a test pins that no log line carries the query.
**The content browser** is the console's second screen (`/admin/browse`, 2026-12-05), fed by the admin API's catalogue, a concept's read and write, and the routes above its versions, chunks and lease: a bundle's catalogue on the left and a concept on the right — read through the old page's subset of CommonMark as DOM nodes, its chunks under its facts (a heading, a size, the model that made the vector — never the text, never the vector), its versions one beside the current one and restored as a new version through the editor's path, and the editor whose save carries the version it opened. A task's lease is data here (who, since when, until when; never the token's id). Driven against a stub of the routes and against a live instance: 53 checks, 0 failures each (`internal/adminui/DESIGN.md`, "Checking the page", item 7). **Measured on a live instance (2026-12-05, one engine on loopback, no embeddings endpoint):** the reader's first request — a concept's read — is 961 B and 5.6 ms at the median on `testdata/smoke` (its chunks 143 B, its versions 176 B, each about 5 ms); the catalogue's unpaged route is 907 B and 3.0 ms there, and on a synthetic bundle of 1,000 concepts (about 250 B a row) 254 KB, 60.8 ms at the median and 98.2 ms at the 95th percentile — 12 ms and 25 KB behind a prefix. The screen keeps that one request and sorts in place: it grows with the bundle, and `service.ListConceptsPage` — paged, on no route today — is the remedy when a bundle outgrows it.

**The state** is the console's third screen (`/admin/state`, 2026-12-05), fed by `/healthz` and `GET /api/admin/status` — polled every five seconds while the tab is visible, paused when it is hidden — and, once a mount and on a refresh, by `GET /api/admin/status?rows=1` (the indexing a row a bundle: the listing walks every chunk, 75 ms at 1,003 chunks, so a poll does not ask it) and by `/stats`. It carries the strip's nine figures: search (the vectors on or off, the reranker), **«chunks indexed of all»** (`chunks_indexed` of `chunks_total`: the chunks with a vector of the configured identity), the episodes waiting, content («stored in the clear: capsa seals nothing» — the same on every installation), the bundles, the concepts, the chunks pending, the tokens, and **capsa's own memory** (the heap in use and the resident size of its process: capsa reads no state from the engine, and the screen says so); then the indexing **a row a bundle** (concepts, chunks, indexed, pending) and the tools' **averages**. A figure that is wrong carries its reason and its way forward on an «Issue:» line — no embeddings endpoint: set `CAPSA_EMBEDDINGS_BASE_URL`; chunks of another model or without a vector: run `capsa index`; episodes waiting: the queue. Every number carries its age in words and no dot pulses. A session is never restricted to bundles (it carries the `admin` scope alone and every bundle), so the screen always has the whole installation's figures; a bearer restricted with `--bundles` is refused `/status` whole, and reads a bundle's row on `/bundles`. The query log answers averages alone today, and the screen says that p50 / p95 are not there: nothing is computed in the browser from a sample. Driven against a live instance on 2026-12-06 (no embeddings endpoint, a pending backlog, the engine stopped under the page and the retry, the four widths, dark mode, the a11y gate): 29 checks, 0 failures ([`internal/adminui/DESIGN.md`](../internal/adminui/DESIGN.md), «Checking the page»); the line after a model switch is not driven yet, for it needs an embeddings endpoint. Measured the same day on one in-memory engine with no provider: the bare answer is 167 B and 14–16 ms at the median at 1,003 chunks (four requests a call), against 3,407 B and 97 ms with the rows; at 50 bundles the rows are 3,330 B.
**The consolidation queue** is the console's fourth screen (`/admin/queue`, 2026-12-05), fed by the two episode routes above, by `/status` and by `/bundles`. `/queue` is the head: how many episodes wait over every bundle, and the bundles — a bundle's own count and age are on its queue. `/queue/<slug>` is the bundle's inbox as the agent sees it (`memory_inbox`): the waiting episodes after the cursor in groups by likeness — a group's episodes (the number, who remembered it, when, how long), its suggestion as a chip with the word «heuristic» beside it, never a decision, and its candidates as links into the content browser, best first, with the heading and an excerpt of the best chunk and the score in the margin. Without an embeddings endpoint the page is mode `time` — the episodes in the order they came, no candidates — and the screen says so; the head carries how many wait and since when (the oldest); an episode opens whole in a dialog. Below it the episode log and the mark bar of the old page, carried as they were (the newest notes with their state and «Cited by», a ticked note marked `noop`, `applied` or `review` behind one question). **The console consolidates nothing** — a concept written from an episode is the agent's work, and the screen says so in one line; an episode's text is content a person reads, and a test pins that it reaches no log line. Not driven against a live instance yet.

**The board** is the console's fifth screen (`/admin/board`, 2026-12-05), fed by `GET /api/admin/bundles/{slug}/tasks/board` — every column in one read — and by the transitions above. `/board` lists the bundles; `/board/<slug>` is the five columns — open, in progress, done, failed, cancelled — a card a task in the board's order (by rank), its place in the margin, the **first ready card of Open marked as what `task_claim next` takes**; a card carries the title, the path, what it waits for by the tasks' names, **the holder** — the session, the harness, the machine, since when, until when — and the notes' count. **A move is the transition an agent would make**: Open → in progress is a claim by the session's token (the audit row names the person), in progress → done is complete, → open is release, a closed card → in progress is a reopen and a claim, → cancelled is cancel; keyboard first (a focused card moves between the columns and within one with the arrows, and the announce names the column and the place), the pointer second, nothing animated. **A drag is a wish until the answer comes**: the service's refusals hold — a card an agent claimed does not move for anybody else — and the answer carries the reason with the card as it is now, so it comes back with who holds it and until when. Cancel and fail ask once, reopen is the menu's; a task is created on the board. **Kept current** by a page of the audit every five seconds while the tab is visible: a `task.*` row reads the board again, and a line says «updated N s ago» — no pulsing dot, no websocket (the CSP and the loopback stay as they are); a failed poll is a status with its reason and a retry. Not built yet: the card's editor (title, description, body, dependencies), the newest note on the card, and the drive against a live instance.

**Tokens and bundles** is the console's sixth screen (`/admin/tokens`, 2026-12-06), fed by `GET /api/admin/tokens` and `GET /api/admin/bundles` — each read once a mount and on a refresh, each a whole list in one request. The tokens are a table: the name, the prefix, **the scopes as chips** (each with the tools it opens on it), the bundles the token may touch or «all», when it was made, **when it was used last** (`last_used_at`: the time and its age, «never» for a token no request carried) and its state, with **the revoke behind one question** — the agents using it stop at once, and the row stays marked revoked. The minting form is the old page's as it was: a name, the four scopes in their order (`read`, `write`, `skills`, `admin`; none checked means read) and the bundles. **A minted token is shown in one dialog that cannot be opened again**: its plaintext is that dialog's memory alone, with a copy and the line that says it is shown once — nothing of it reaches a storage of the browser, and with the login a token is an agent's, never a person's way in. The bundles are a table — the slug, the title, **the counts** (concepts, chunks indexed of all, **the episodes waiting**), when it was made — created beside it and **deleted behind one question** that says what goes with them; one line names the import's way: the files are the portable copy (`capsa export` here, `capsa import` there; episodes, tokens and the logs do not travel). `/bundles` answers the counts of every bundle in one request — `created_at` and `episodes_waiting` joined the row with this screen. **Never shown:** a token's secret after the dialog that minted it, a hash, a session id in a storage; **never in a log line**: a token, its hash — a test pins it for the mint and the revoke (`internal/api/tokens_test.go`). Driven against a live instance on 2026-12-06 (a login; three bundles, a concept and two tokens seeded through the admin API, and a search made with one of them over `/mcp`; the mint with the four scopes and a bundle restriction, the dialog and its copy; a revoke kept, refused once and done, and `/mcp` refusing the token; a bundle made, a slug taken, a bundle deleted and a delete refused with its reason; the four widths, dark mode, the a11y gate): 41 checks, 0 failures ([`internal/adminui/DESIGN.md`](../internal/adminui/DESIGN.md), «Checking the page»). The first live run found three defects and they are fixed: the API keeps a token's scopes sorted by name, so the table showed them in another order than the form that minted them (they are the form's now, in the table and in the dialog); the dialog of a minted token left its focus to the browser's rule (the field takes it now, the token selected whole); and the hidden header of the Actions column gave the page a sideways scroll at every width (the clipping wrap is its containing block now). **Measured** on 2026-12-06 (an in-memory engine, no embeddings provider; the answer's bytes, then p50 / p95 ms over 60 calls, each two requests to the engine a call — the bearer gate's lookup of the token and the listing, never one a bundle): `GET /api/admin/tokens` — 874 B and 2.6 / 4.0 at 5 tokens, 17,395 B and 5.5 / 6.9 at 100 (174 B a token); `GET /api/admin/bundles` with the counts — 801 B and 2.7 / 4.0 at 2 bundles (3 chunks, one episode waiting), 17,595 B and 6.2 / 9.7 at 50 (350 B a row). A bundle-restricted admin token lists its one bundle there and is refused `/tokens` (403).

The CLI (`cmd/capsa`) is the third surface and the operational one: `serve`, `ready`, `doctor [--fix]`, `token create|revoke` (`--client` prints a client's entry, over `http` or `stdio`), `config show|export|check`, `import`, `export`, `index`, `stats`, `lint [--dir|--slug] [--fix [--yes]]`, `mcp`, `version`. Exit codes: 0, 1 failure, 2 usage error. Output is indented JSON on stdout; diagnostics go to stderr through the logger. Every command that opens the database ensures the graph's indexes first, so an import works before the server has ever started.

## 7. Decisions

Kept, with the reason. The comparisons of this section were measured in the experiment that preceded capsa, on the question set §4 describes; the reports under [`eval/`](eval/) hold the model tables and not the hybrid, GraphRAG and LLM-rerank comparisons, which are quoted from the experiment's notes and cannot be re-run here.

- **OKF as the format.** Markdown with frontmatter and links is readable by agents and by people, diffs well, and survives the tool. The database is a projection of it; `export` is the inverse of `import`.
- **One HelixDB server: the vectors, the words and the graph in one engine.** One thing to operate — one image (`ghcr.io/helixdb/helixdb:v0.0.21` is pinned), named by `CAPSA_HELIX_URL`, an optional `CAPSA_HELIX_API_KEY`. No schema is embedded and there are no migrations: the graph's shape — every label, every property, every index — is the contract's one home in `internal/helixdb/schema.go`, and every process builds a missing index at start, refusing one that exists with another definition ([journal 026](journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)). Rejected beside it: Rust for the server (the engine is embedded nowhere in Go — it would have been the store written again in another language) and the relational store kept beside HelixDB (two things to install, to protect and to keep in step).
- **No transaction across requests, and no lock.** One request is one transaction, and there is none over a sequence: what a lock did is a condition inside one request, and a write that conflicts commits nothing and is sent again whole, a bounded number of times. A sequence of requests — an import, a relink pass — is written unawaited with one awaited write at its end, and its audit row says whether it completed ([journal 026](journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md), [journal 028](journal/028-2026-12-04-okf-lies-on-the-graph.md)).
- **A write carries its audit row or not at all.** A write is one native request whose entries run in order, each conditional on the lane before it; the audit row is its last entry, under the same lane — a refused write writes no row, and a request commits whole. So the change feed cannot name a change whose content a reader cannot find, nor miss one ([journal 028](journal/028-2026-12-04-okf-lies-on-the-graph.md), [helixdb.md](helixdb.md) §4).
- **An import is not atomic.** The engine caps a request at 16 MiB and a planner budget an import would blow, so an import is many requests: a failed run leaves what it wrote, its audit row carries `complete: false`, and the command exits 1 ([journal 026](journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)).
- **A page is a native read with one bound.** A label-scoped source with the range predicate on one sort property, then `order_by`, `limit`: a Cypher `ORDER BY … LIMIT` with a projection walks every entry from the cursor to the end of the index and cuts afterwards, and two bounds walk the whole range between them ([journal 029](journal/029-2026-12-04-a-page-is-a-native-read.md), [helixdb.md](helixdb.md) §3).
- **Word search is BM25, an index of the store and not our code** (the owner's decision of 2026-12-04, [journal 023](journal/023-2026-12-04-word-search-is-bm25-through-pg-search.md); it was an extension of the relational store before the graph, and it is the engine's own index over a chunk's text since [journal 026](journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)). At measured parity with an offline BM25 over the same texts (56 % against 59 % R@5) the owner chose the ranking that lives in the store, in the write's own request, over a term-statistics table and a re-ranking pass of ours. Through the product, measured before the graph: 56 % R@5 and MRR 0.390, against the `tsvector` search's 24 % and 0.142 ([`eval/fts_bm25.md`](eval/fts_bm25.md)); on the graph, through the product (2026-12-05): 58.6 % R@5 and MRR 0.419 ([`eval/helixdb.md`](eval/helixdb.md)). What it costs is in the entry: on the relational store, a second extension a superuser created, a covering index, and the installation's statistics (3,000 decoy chunks in another bundle moved this corpus from 56 % to 46 %); on the graph, the engine's tokeniser — whole terms, no stemming, no prefix — and statistics that are the installation's still. A chunk's words are in the index from its write on both.
- **The index appeared past 100,000 chunks — on the relational store before the graph.** Below `VectorIndexMinRows` every search was an exact scan — 100 % recall, 6.2 ms over 4,096 vectors and 23.5 ms over 16,384 on that box (bge-m3 vectors, a scratch build of that store's vector extension, 0.8.7, 2026-12-03) — and the index was deliberately not built sooner: the planner took it as soon as it existed (it did at 4,096 rows in that run), and it answered with a recall below exact where exact was still fast (97 % at ef 100 on 4,096, 80 % on 16,384). Past the threshold, where the scan was slower than an agent notices (about 0.14 s at 10^5 — an estimate from the two points), `ensureVectorIndex` built the HNSW index `CONCURRENTLY` at start, and `hnsw.ef_search` was `CAPSA_VECTOR_EF_SEARCH` (100: 93.1 % of the exact top-10 in the researcher's run, 80.2 % on a harder corpus of near-copies; 99.1 % / 98.0 % at 400 — the same runs, named in the store that was) with that extension's `hnsw.iterative_scan = strict_order` (0.8+) keeping a search filtered to a small bundle filling its page ([journal 017](journal/017-2026-12-03-what-the-merged-rounds-decided.md)). The graph has no such threshold and no such knob: the vector indexes are the engine's, built at every start with the provider's width, and what they cost and answer is the engine's — measured on the image in [helixdb.md](helixdb.md) §5, and through the product on the graph at one scale — 5,758 chunks: 80.0 % R@5, the same 56 of the 70 answerable questions as the exact scan found ([`eval/helixdb.md`](eval/helixdb.md), 2026-12-05).
- **The vector search orders by the distance alone.** With the tie-breakers the statement of the relational store used to carry (`score DESC, path, ord`) its planner could not use the HNSW index at all; the order among equal distances is set by the service — still, on the graph, and for the same end: the answer does not depend on the index.
- **A legacy vector keeps being ranked.** A chunk's vector made before the model was recorded per chunk has no recorded model. Refusing it would turn search by meaning off for the whole corpus until it was made again; ranking it costs nothing in the common case, where it is the configured model's. So it is ranked, and it is pending: `capsa index` or the worker makes it again with the model recorded, and `capsa stats` counts it meanwhile as `stale_embeddings`. The mixing the record stops is a vector of another *known* model, which is never ranked.
- **A retried write is a no-op success, not a conflict.** The version is compared after the content hash: a write's read gives the stored version and the request carries it as `expected` (a stale lane is sent again after a fresh read, a bounded number of times), so a put or an edit whose content is what is stored, at or past the version it read, changes nothing and answers `changed: false` with the stored version. The protocol makes a client re-issue a request whose answer was lost; refusing the re-issue forced the agent to re-read the concept to learn that its own text was the head. Changed content at another version, and unchanged content below the expected version, stay conflicts. (Journal 010 chose the other way; [journal 017](journal/017-2026-12-03-what-the-merged-rounds-decided.md) records the reversal.)
- **A whole-file put stamps the generation when its text changes.** A put whose text differs from the stored file while `generated.at` did not move is a generation capsa stamps, so a `verified` badge does not survive a changed text: the concept reads as unverified until a person confirms it again (OKF §5.3). An identical re-put is still a no-op; a caller that moved the stamp forward declared the generation itself. And a `verified` event that is added or changed takes `admin`, whatever path the write takes — the cheapest poisoning path there is. (Again the reversal of journal 010, in [journal 017](journal/017-2026-12-03-what-the-merged-rounds-decided.md).)
- **The bundle's row lock is gone with the relational store.** The edge rebuild there was whole-bundle — read every concept, delete every edge, insert what the files say — and two puts that ran under each other could put back a link a later write had removed, until a failing pin test showed it (`TestEdgesRebuildUnderTheBundleLock`); every writer took the lock before a concept was locked and held it to the commit, so the two waited instead of deadlocking. On the graph a link is resolved inside the request that writes its source, and an edge's uniqueness is its write's — the engine has no unique index on edges — so the race is not there to lock away; the one whole-bundle act left, closing the links that point at a newly created path, is a small request per concept, at start and after an import ([journal 028](journal/028-2026-12-04-okf-lies-on-the-graph.md)).
- **The counter is the order, and the row is last.** On the relational store two transactions that took audit ids 10 and 11 could commit 11 first — a reader storing `next = 11` would never see 10, the one thing the feed exists to prevent — so every insert took an advisory lock and wrote its row last. On the graph every audit row's number comes from a counter node read and grown inside the write's own request, and the row is the write's last entry: ids follow commits and have no gap, and the feed cannot skip a change. The price is contention — writers to different concepts conflict on the counter and send again.
- **512 dimensions by default.** 1024 through MRL was the default until 2026-12-05 and is the width every model of the benchmark was measured at: the reports' figures are at 1024. 512 is the default since — the narrowest width within one question and 0.02 of MRR of 1024 (equal at R@5, −0.011; the store's vector search 28 % faster, half the bytes a chunk), [presets.md](eval/presets.md) §5. `CAPSA_EMBEDDINGS_DIM` takes from 64 to 4096 — the width the graph's vector indexes are built at — and a graph stored at 1024 keeps `1024`.
- **Vector + key-term boost as the default ranking.** Free, +0 p.p. on the benchmark, but it protects identifiers; the per-concept cap keeps one long document from filling the answer.
- **No LLM in the retrieval path; a cross-encoder reranker only as an opt-in second stage.** Measured: vector + LLM rerank of the top 15 (DeepSeek) reached R@5 93 %, MRR 0.76 against 91 %, 0.73 for vectors alone — +2 p.p. and +0.03 MRR for 5–30 s and LLM tokens on every query. Reading the whole corpus into context is 1.2–1.6M tokens per query: not an option for the window or the price. A hosted or local cross-encoder (`CAPSA_RERANK_BASE_URL`) is cheaper than an LLM but still a network call per query and a second provider that sees the text, so it is off by default and never the fallback. Measured through the product since 2026-12-04 ([`eval/rerank.md`](eval/rerank.md), [journal 024](journal/024-2026-12-04-the-reranker-judges-documents.md)): the cross-encoder is given the best chunk of each of the first twenty concepts, and `rerank-3-lite` takes the vector order from 80 % to 89 % R@5 at about $0.00014 a query on the store before the graph, from 80.0 % to 90.0 % on the graph ([`eval/helixdb.md`](eval/helixdb.md), 2026-12-05); over the first twenty chunks — some thirteen documents — it gave 84 % before the graph.
- **No hybrid RRF as a default.** Measured twice, on two corpora, the same way. On the first experiment's corpus: hybrid RRF of vector and full-text scored R@5 89 %, MRR 0.68 — *lower* than vectors alone (91 %, 0.727); with the full-text leg weighted ×0.25, 89 %, 0.72. On `agentops-okf`, with a real BM25 as the word leg (the owner's comparison of 2026-12-04): RRF 74 % at equal weight, 79 % with the words weighted 0.3, 71 % weighted 3.0 — under the vectors' 87 %. Reciprocal rank fusion drags the vector down with the words, good words or not. Word search stays the fallback.
- **No GraphRAG for ranking.** Measured: graph expansion over the link edges scored MRR 0.61 against 0.68 — no gain on this corpus. The graph is kept for navigation: `memory_get` returns a concept's neighbours.
- **No Qdrant (or any second vector store).** It would mean two things to operate, two backups, and a consistency problem between the rows of a relational store and the vectors elsewhere: a second store would widen the boundary, not narrow it. the engine keeps the vectors on the nodes the filter walks.
- **Bearer tokens with scopes, not JWT.** One label, no signing key to leak, revocation is a timestamp. Hashed at rest; the plaintext exists once.
- **A person signs in with a session cookie; the admin API alone reads it.** ([journal 027](journal/027-2026-12-04-the-admin-console-is-react-behind-a-login-with-a-kanban.md), 2–3.) A user is a `User` node with a login and a PBKDF2-HMAC-SHA256 hash of the password (600,000 iterations — the OWASP Password Storage Cheat Sheet's figure, read 2026-12-05); a session is 32 random bytes of which the store holds the SHA-256 alone, carried in an `HttpOnly`, `SameSite=Strict`, `Path=/` cookie. The admin API admits the cookie beside a bearer, as a token with the `admin` scope and no bundle restriction, from the console's own origin and from loopback alone; `/mcp` keeps `Wrap` and reads no cookie, and a test pins it. The console, its files and the routes of the login answer 404 to a peer that is not loopback: access from outside is the operator's tunnel or proxy, never a port of capsa's. A refusal explains nothing — an unknown login, a wrong password and a disabled user are one 401 that costs the same work against a dummy hash — and the fifth failure of one login or one peer inside a minute is 429 for the rest of it, its password not hashed; the audit row alone carries the reason. A token pasted into a browser tab stays what it was for scripts, and is no way for a person. The state of the throttle is one process's: replicas throttle apart, each as strictly. **Defaults taken** (the owner's choice was open): the session's length, twelve hours absolute; its scope, `admin` alone — `skills` is not implied, as for a token; `Secure` only when `X-Forwarded-Proto` says https, because behind a tunnel the cookie must still be sent; 429, not 401, for a throttled login; `capsa user enable` beside the four commands planned. **Open for the owner:** behind the operator's proxy every browser is one peer for the throttle — four failures inside a minute from anyone who reaches it close the login for all through it; a setting naming a trusted proxy whose forwarded address is believed is the fix, and it is not built.
- **Encryption is removed; capsa stores plaintext.** This supersedes the decision of [journal 018](journal/018-2026-12-03-the-plaintext-mode-is-the-main-path.md) (sealing opt-in and off by default), which this section held until the evening of 2026-12-03; [journal 020](journal/020-2026-12-03-encryption-is-removed.md) has the record. What 0.1.0's sealing protected was the text in a dump read without the key; what it never protected was the structure and the vectors — a function of the text, readable back towards it (the numbers are in 020 and in [SECURITY.md](../SECURITY.md)); what it cost was search by words, a key to lose, a second path on every read and write (13 call sites that sealed, 32 that opened) and every content path tested twice. The owner, who had asked for the feature, read the product as if encryption were mandatory (2026-12-03), made the plaintext mode the main path in the evening, and then removed the option itself. What capsa claims is honest and small: as safe as the one HelixDB server that holds it — no authentication of its own beyond an optional key, so loopback or a proxy, an encrypted volume, encrypted backups — which the hardened-server recipe makes a lot. An installation that needs its text closed to whoever administers the store is not answered — if the requirement returns, it returns as a design with its own journal.
- **Sealed search is not built.** Under the sealing of 0.1.0 the text was sealed and search ran on vectors only, with the structure and the vectors plaintext in a dump. Three ways to close that were measured against what they would buy. An in-memory index over sealed vectors in the capsa process: exact search with nothing vector-like at rest, for a second search implementation, a filter evaluated twice, a coherence protocol that does not exist today, 400 MB of RAM per 100,000 chunks per replica in float32 and about a second to open every vector at start (0.8 s on one thread), and — for a million chunks — a scan of 0.17–0.8 s per query on four cores (a slow shared VM; the ratios hold, the seconds are lower bounds — 2026-12-03, a report that is not in the tree). A keyed orthogonal turn of the vectors, one per bundle: cosine is preserved and the index stays, but it is an obfuscation, not encryption — with 50 known chunks an attacker ranked the right document in the top 10 for 92.5 % of probes and with 100 found it at rank 1 (Kurilenko, arXiv 2606.27976, measured at width 192), and with 1 000 known chunks a learned alignment reconstructs text nearly as well as with no turn (ALGEN, arXiv 2502.11308); every chunk whose source is public or guessable is a known chunk. A keyed fingerprint (an HMAC of the text) to stop `content_hash` confirming a guess: bought little beside the vectors. All three are not built; the sealing they were meant to complete was removed with [journal 020](journal/020-2026-12-03-encryption-is-removed.md), and the database's protection is the documented path.
- **A startup key check.** A wrong key found one request at a time is a bad day; found at startup it is a log line.
- **Rewrite under `FOR UPDATE` in one transaction** (0.2.x's decrypt, gone with the database it rewrote). A decrypt that wrote the opened text over what a concurrent write replaced would be data loss; the lock makes the writer wait and see the rewritten row.
- **`low_confidence` advisory, not a refusal.** The cosine of an unanswerable question overlaps that of an answerable one for every model measured (§4.8); a threshold would refuse answerable questions. The agent reads the chunks.
- **A task is a concept with a lease, not a row in a jobs table.** The lifecycle lives in OKF's `status`, the dependencies in an `x-` key, so a bundle that holds tasks still exports 1:1 and reads in any consumer; the lease is the one thing the format cannot carry, and it holds no content ([journal 004](journal/004-2026-12-02-tasks-and-skills.md), [§9](#9-tasks-and-skills)).
- **`skills` is a scope of its own.** An agent must not rewrite the skills it runs under: `write` does not imply `skills`, `admin` does not either, and `skills` alone writes nothing else (journal 004).
- **The linter is permissive because the format is.** An error is non-conformance or a file that cannot be read; every SHOULD is a warning; the fixes are line edits only, checked by re-parsing ([journal 005](journal/005-2026-12-02-okf-linter.md), [`lint.md`](lint.md)).
- **The admin console is one page with no build step** — embedded static files, a CSP without `inline`, API strings through `textContent` — and was checked against a running instance, not against its source ([journal 006](journal/006-2026-12-02-readme-landing-admin.md), `internal/adminui/DESIGN.md`).
- **Every system gets a package from one release pipeline**, with what is still open written down rather than promised ([journal 009](journal/009-2026-12-02-distribution.md), [`releases.md`](releases.md)).
- **The configuration travels as one file.** `capsa config export` writes the shared settings — `CAPSA_HELIX_URL` and `CAPSA_HELIX_API_KEY`, the embeddings block, the reranker block, `CAPSA_TOOLS`, `CAPSA_MCP_MAX_RESULT_BYTES`, `CAPSA_TASK_LEASE_SECONDS`, `CAPSA_INDEX_INTERVAL_SECONDS` — as a `0600` env file another machine uses as it is, and leaves the machine's own out (`CAPSA_HTTP_ADDR`, the log settings, `READINESS_ADDR`). What must match across machines: the embedding model with its instruction and prefix (vectors of another model do not compare), and the policy settings (what a token sees, how large an answer is, how long a lease holds). The model is recorded per chunk (a chunk's `embedding_model`), so a second machine that embeds with another model does not mix vectors — its chunks are made again by `capsa index` there — but the instruction and the prefix are not recorded, and another instruction changes the vectors silently: `capsa config check` warns about the embeddings block on every run ([journal 015](journal/015-2026-12-03-the-configuration-travels-as-one-file.md)).
- **Changes are pulled, not pushed; and no private protocol.** A client learns what changed from the feed (`memory_changes`) and revalidates a cached catalog through `memory_whoami`'s `version` and `catalog_hash` under a one-minute TTL. Push was evaluated against the revision and against OpenCode's client: its events are the MCP Events extension, whose push needs a server's own notification, and the official Go SDK v1.9.0 cannot send one — so capsa waits for the SDK and builds nothing private; an OpenCode automation that polls the feed is the recipe in the meantime ([mcp.md](mcp.md) §6a).
- **The release carries the licences and notices of what it bundles.** `scripts/thirdparty.sh` inventories the modules of the six release targets — not the module graph, which names hundreds capsa never compiles — and fails closed on a licence it does not know or a `NOTICE` file left unreproduced; one was found, in `go.yaml.in/yaml/v3`, and is carried ([`licenses/`](licenses/README.md)).

Rejected outright: typed relations (the spec defers them), MCP resources as a second read path for concepts (content goes through tools — a rejection that v0.3's Skills over MCP narrows for the `io.modelcontextprotocol/skills` extension alone, with its journal entry when that work starts; §8), an LLM gateway, agent-issued queries, an auto-generated key (one that is generated and then lost takes the database with it), an environment variable as the preferred key source (the file wins; §5).

### Evidence from outside

One paper, read on 2026-12-03, kept for what it says about decisions already taken — and for what it does not. A. Fallahpour et al., *Memorilla: Latent Semantic Memory for LLMs*, [arXiv:2610.21375v3](https://arxiv.org/abs/2610.21375) (3 November 2026). What it is: a frozen encoder (Qwen3-Embedding-4B) embeds every chunk once, and a **trainable** module (194 million parameters, trained in three stages on about three million examples plus the benchmarks' own training splits) reads the whole store for each query and emits 16 soft tokens in a frozen decoder's input-embedding space (Qwen3-8B). Against RAG-50 (its cosine-retrieval baseline), Mem0, MemoRAG, xRAG, LLMLingua-2 and full context, on eight benchmarks: personalization (PersonaMem-v2, LaMP-4, LaMP-7 and the authors' PersonalizationV4), long-document QA (NarrativeQA, TriviaQA) and knowledge QA (FactKG, PubMedQA). One paper, one model family; each line below is what its text says.

- **Full context is not an upper bound.** It trails Memorilla on every benchmark but PubMedQA and on 20 of 21 metrics, and RAG-50 exceeds it on 15 — "supplying the entire collection hurts more often than it helps". This is outside evidence for retrieval over stuffing, which §7 chose because a whole corpus in context is 1.2–1.6 M tokens per query.
- **Conceptual questions favor the learned memory; entity-recall questions favor verbatim passages.** On NarrativeQA the memory leads RAG-50 by +4.91 ROUGE-L on "why" and +7.02 on "how", and trails by +3.45 on "who" and +2.93 on "which", "where retrieval can locate the entity name verbatim" (the authors note that question type also varies with answer length and entity frequency). In their limitations: it "can lose fine-grained factual details", and combining latent memory with text retrieval "for the exact entities that retrieval recovers" is named as future work. capsa stores and returns the verbatim text — that is the half the paper says recovers exact facts.
- **An open question, not a plan.** On FactKG, RAG-50 drops from 78.73 to 51.75 as a claim composes one to four facts, while the memory's margin grows from +4.23 p.p. at one entity to +7.59 at four or more (73.5 % of the claims have more than 50 chunks, so part of the gap is evidence RAG-50 never retrieves). capsa measured no gain from expanding hits along the link edges on its own corpus (§7, "No GraphRAG for ranking"); whether a benchmark of composed, multi-entity questions would tell another story is the question the paper leaves capsa with.
- **Tokens.** 394× fewer than full context and 113× fewer than RAG-50 in geometric mean (the "20 to 4,212×" of the conclusion is the range). On PubMedQA, whose four abstracts total 324 tokens, the compact baselines win (LLMLingua-2 at 69.00 % against 59.00 %); "the efficiency gains show up mainly for large collections".
- **The limits the authors state.** A Qwen encoder with a Qwen decoder; transfer across model families is future work; it "may not carry over directly to domains such as coding".

What capsa is not, because of it: Memorilla's memory tokens are useful only to the model whose embedding space they were trained for and whose serving stack injects them. capsa hands text to any model over MCP, so it stays on the text side — the side the paper itself names as the one that recovers exact facts. No Memorilla-like feature is planned.

## 8. Phases

The state on 2026-12-03, at the end of the documentation pass for 0.2.0. Nothing is in flight; what follows the release is named as v0.3.

| Phase | What | Status |
| ----- | ---- | ------ |
| 0 | Skeleton: the store's schema and its doctor, CI against a server of the pinned image (`ghcr.io/helixdb/helixdb:v0.0.21`, copied out of it for every test binary) | done |
| 1 | OKF: import/export with a round trip, the v0.3 consumer rules, versions, edges | done |
| 2 | MCP over Streamable HTTP, tokens with scopes and bundle restriction, audit and query logs | done |
| — | Content sealing (0.1.0): the Box, AAD per row and column, the startup check, the rewrite, `tsv` as a plain column — removed in 0.2.0; the read side and `capsa decrypt` stayed until the graph took them too ([journal 020](journal/020-2026-12-03-encryption-is-removed.md)) | done, then removed |
| 3 | Reranker stage (opt-in): a cross-encoder re-orders the candidates — the best chunk of each of the first 20 concepts | done, and measured through the product: 80 → 89 % R@5 with `rerank-3-lite` on the store before the graph, 80.0 → 90.0 % on the graph ([`eval/rerank.md`](eval/rerank.md), [`eval/helixdb.md`](eval/helixdb.md), [journal 024](journal/024-2026-12-04-the-reranker-judges-documents.md)) |
| 4 | Section-level `memory_edit` with a version check: edit one section of a concept, refuse a stale version | done, with `expected_version` and `changed` on every write, the change feed `memory_changes`, and `fields` on the search and the list |
| 5 | Files and assets: blobs, upload, text extraction (pdf, docx, txt, md, html, csv, json) | planned; a first piece is done — a skill's own text files, stored with the skill, with `capsa import --skills` ([`skills.md`](skills.md)) |
| 6 | Tasks: concepts of type `Task` with a lease-based claim (two agents race, exactly one wins) | done: the domain layer, the four tools and the admin routes ([§9](#9-tasks-and-skills)) |
| 7 | Skills: a bundle of skills an agent reads and improves | done: the domain layer, the four tools and the admin routes; and a skill as a folder ([§9](#9-tasks-and-skills)) |
| 8 | stdio transport: a local MCP server that talks to the service | done (`capsa mcp`); the MCP Registry `server.json` is published by the release chain |
| 9 | Admin UI over the admin API | done (`/admin/`, `internal/adminui/`) |
| 10 | Consolidation of episodes into concepts, and forgetting | done, the first slice — the queue: `memory_remember` appends, `memory_inbox` lists what waits with its candidates, an agent writes with `derived_from`, `memory_consolidate` marks; capsa calls no model ([journal 016](journal/016-2026-12-03-the-agent-decides-capsa-proposes.md)). v0.3: `memory_restore` and reopening an episode, the built-in worker behind an opt-in `CAPSA_LLM_BASE_URL`. Forgetting: planned |
| — | The OKF linter: 46 rules, `capsa lint` with `--fix`, the service over stored bundles | done, with the `okf_lint` tool and the admin routes ([`lint.md`](lint.md)) |
| — | MCP revision 2026-07-28 on the official SDK: a stateless core, structured content, `isError`, `tools/list` filtered by scope and by `CAPSA_TOOLS`, server instructions, a byte budget | done, with twenty tools in five groups; [`mcp.md`](mcp.md) is its contract. Not built: push (the SDK cannot send a server's own notification) and MCP resources — the latter revisited for Skills over MCP in v0.3 |
| — | The embedding model recorded per chunk, the query-vector cache, the fallback endpoint; and the word search as BM25 (2026-12-04) | done (journals 023 and 026; §3, §7) |
| — | Sealed search: an in-memory index over sealed vectors, a keyed turn of the vectors, a keyed fingerprint | not built — measured and rejected with the direction ([journal 018](journal/018-2026-12-03-the-plaintext-mode-is-the-main-path.md)); the plaintext mode is the main path |
| — | Distribution: archives, Linux packages, Scoop, a Homebrew cask, the install script, the GHCR image, the MCP Registry | done ([`releases.md`](releases.md)); the first release to carry the packages and the notices is the next one |

Phases 3 and up are built when the query log (`/api/admin/stats`) shows agents use the memory. The sketch for consolidation was a run by capsa itself: after a number of new episodes, or on a timer, an LLM extracts entities and facts and decides ADD, UPDATE, DELETE or NOOP against the top-k similar concepts, a contradiction becoming `status: deprecated` with `superseded_by`. Two clauses of it were narrowed on 2026-12-03 ([journal 016](journal/016-2026-12-03-the-agent-decides-capsa-proposes.md)): **capsa calls no model** — it proposes (the queue, the clusters, the candidates) and an agent decides, every write a version with its audit row citing the episodes — and **a consolidation never deprecates and never edits a `human-reviewed` concept**: a contradiction with a verified concept is a new draft linked to the old one and a review task for a person, never a deprecation by an agent's pass; the service refuses the write (`ErrHumanReviewed`). The built-in worker of v0.3 (`CAPSA_LLM_BASE_URL`) would be a second caller of the same service methods under the same refusals — and a write path that puts a generative model on the plaintext boundary, so its paragraph comes here before its code. Forgetting is still a sketch: a concept with a low strength, no pin and no incoming links from non-deprecated concepts for 14 days is marked forgotten and leaves the default search; 90 days later it is deleted. It is a write-side function and will be tested with deterministic scenarios, not a QA benchmark.

## 9. Tasks and skills

Two concept types the domain layer gives a meaning to; the model, the scopes rule, the service API and what is wired are in [`tasks-skills.md`](tasks-skills.md). What belongs here is the decision and the invariant.

A **task** is `type: Task`: its lifecycle in the OKF `status` field (`open`, `in_progress`, `done`, `failed`, `cancelled`), its dependencies in the extension key `x-capsa-depends-on`. A **skill** is `type: Skill` with a `name` and a `description`, stored under `skills/<name>`; its body is the instruction text an agent follows, and writing it takes the `skills` scope. Both are ordinary concepts — verbatim, versioned, stored, exported 1:1 — so the format outlives the tool.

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
  open --> cancelled: task_update cancel
  in_progress --> cancelled: task_update cancel, by the holder
  cancelled --> open: task_update reopen
  done --> open: task_update reopen
  failed --> open: task_update reopen
  done --> [*]
  failed --> [*]
  cancelled --> [*]
  note right of open
    Two agents call task_claim at once: one request wins,
    the other changes nothing and is told the task is claimed.
    Ready means open, every dependency done, no live lease.
  end note
  note right of in_progress
    Every transition is a new version of the concept.
    The lease is four properties of the task's node — a token id,
    a holder, lease_until — and no content.
  end note
```

The invariant: **a task never stays `in_progress` because a worker died.** The claim is one guarded request — an open task with no live lease, or one that ran out, on the server's clock — so concurrent claimants have exactly one winner and the others change nothing; the status write that follows is a version through the ordinary write path, and a claim whose status write fails gives its lease back. The janitor (`ReleaseExpiredTasks`, in the server's worker at start and at every `CAPSA_INDEX_INTERVAL_SECONDS`, with or without an embeddings provider) returns an `in_progress` task with no live lease to `open` as `process:lease-janitor`. The server's clock decides when a lease has run out. Renewal is a second `task_claim` with the task's path: the service's `RenewTask` extends a live lease and writes no version, so a task that outlives `CAPSA_TASK_LEASE_SECONDS` (900 s by default) is kept by claiming it again before `lease_expires_at`. The other invariant is the write's: a claimed task is changed by its holder's hand only, on every path — a put, a linter's fix, the CLI's, an import, which leaves a claimed task alone and counts it ([tasks-skills.md](tasks-skills.md) §3, [journal 021](journal/021-2026-12-04-the-lease-invariants-doors.md)).

A **skill as a folder** is done: `<name>/SKILL.md` and the files it needs — UTF-8 text, 64 KiB a file, 64 files a skill — are stored with the skill concept — content properties, in plaintext like every value — and written in the concept's own request with it, and go in and out with `capsa import --skills` and `capsa export --skills` ([`skills.md`](skills.md), [journal 014](journal/014-2026-12-03-a-skill-is-a-folder.md)).

## 10. The linter

The rules, the severities and their decisions are in [`lint.md`](lint.md). The decision that belongs here: the engine is permissive because the format is — **an error is non-conformance only (§11.1), or a file that cannot be read as OKF** — and the fixes are deterministic line edits that are checked by re-parsing, so a fix can never damage a file it meant to tidy. The engine is public (`okf.LintBundle`, `okf.LintContent`, `okf.ApplyFixes`): any project that reads OKF can lint it.

## 11. The surfaces in one picture

```mermaid
flowchart LR
  agent["agent<br/>(an MCP client)"] --> bearer["internal/bearer<br/>one gate: token, scopes,<br/>bundle restriction"]
  bearer --> mcp["internal/mcp<br/>/mcp"]
  bearer --> api["internal/api<br/>/api/admin"]
  console["the admin console<br/>/admin/ (static files)"] --> api
  mcp --> svc["internal/service<br/>the domain logic; it never speaks to the graph"]
  api --> svc
  cli["the capsa CLI<br/>import, lint, eval, token"] --> svc
  subgraph boundary["the content boundary: the only code that reads and writes content"]
    store["internal/store<br/>every request to the graph; every content property's read and write"]
  end
  svc --> store
  store --> hxdb["internal/helixdb<br/>the client of one server"]
  hxdb --> hx[("one HelixDB server<br/>concepts, chunks, versions, links, leases — a graph with a vector index and BM25")]
  svc -. "chunk texts and queries, in plaintext" .-> embed["an embedding provider<br/>Ollama, TEI, OpenRouter"]
  svc -. "the query and the top candidates" .-> rerank["a reranker, optional<br/>TEI, vLLM, Voyage, Cohere"]
```

One process over one server. Every request passes `internal/bearer` once; the handlers hold no logic; the service never speaks to the graph; and only `internal/store` reads or writes content — and builds a request. The embedding provider and the reranker sit outside the process and see plaintext — the accepted boundary of §5. The release chain has its diagram in [`releases.md`](releases.md).

## 12. Economy

What a call, a write and a day of work on this code cost, as measured — every number with the run it comes
from. Three levels: the product's own run, the development, the infrastructure. The reports named here (X1,
G1, P1b, P1c, P1d, P1e) are the port pipeline's (`run/reports/<ID>.md` in its mirror); the presets' rows — quality,
price and latency on the graph, each with its run — are in [presets.md](eval/presets.md).

### The product's run

HelixDB v0.0.21, its graph in memory; the corpus of 898 concepts and 5,758 chunks; the vectors
`Qwen/Qwen3-Embedding-8B` through OpenRouter, 1024 dimensions; measured 2026-12-05 through the product
([eval/helixdb.md](eval/helixdb.md), the runs `hx-*` at `ddb8d7b`).

| what | measured | per 1,000 calls · per 1 M chunks | source |
|---|---|---|---|
| a page of 20 concepts | 3.0 ms p50, 3.8 ms p95 at the store; 6.8 / 8.6 ms over `/mcp` | no tokens, 0 USD | eval/helixdb.md |
| a write | awaited 101.1 ms; unawaited 1.1 ms — the WAL's interval, paid once by a request that waits for it | 0 USD; 1.7 min awaited, 1.1 s unawaited | eval/helixdb.md; [helixdb.md](helixdb.md) §6 |
| a search by words | 55.3 ms at the store; 116 ms p50 / 139 ms p95 through the product | no tokens, 0 USD | eval/helixdb.md |
| a search by vector | 292.9 ms at the store; 829 ms p50 / 29.1 s p95 through the product — the tail is the provider's | the query's embedding: 0.0025 USD a pass of 75 questions (0.033 USD per 1,000) in one run; in X1's two vector arms 0.0005 USD over the reranker's 0.010 (0.003 USD per 1,000). The two differ ten times; why, is not measured | reports P1b and X1 |
| + `rerank-3-lite`, 20 candidates | 1,434 ms p50 / 9.5 s p95; R@5 90.0 % against 80.0 %, MRR 0.761 against 0.641 | **0.14 USD per 1,000** — about 6,800 tokens a query, the candidates' texts | [eval/rerank.md](eval/rerank.md), "Cost and latency"; report P1c |
| an agent's session | `tools/list` at the start: 26,497 B, 6,305 tokens, 20 tools — the price of the catalog every client reads | per session, not per call | report MCP1b (the stand), 2026-12-05 |
| 1,000 chunks embedded | 5,758 chunks: 15 s to store, 361–703 s with their vectors; 0.0062–0.0326 USD on five imports (X1 two, P1b one, P1d two) — the same tokens at five prices, OpenRouter's routing | **1.1–5.7 USD per 1 M chunks**; 63–122 s per 1,000 chunks; 1.16 M tokens for the corpus (§4.4), about 200,000 per 1,000 chunks — 0.002 USD at 0.010 USD per 1 M | eval/helixdb.md, "The import"; reports P1b, P1d; §4.4 |
| the vectors' memory | 23.6 MB at 1024 (f32: 4.1 KB a chunk); the server 178 MiB after the load, 462 MiB with two indexes, 741 MiB after 150 searches | 4.1 MB per 1,000 chunks | [helixdb.md](helixdb.md) §6 |
| the width 512 | the store's vector search 209.7 ms (−28 %); 11.8 MB (−50 %); R@5 80.0 % (equal), MRR 0.630 (−0.011) — an export of the branch with the width unpinned, not a build of it | 2.1 MB per 1,000 chunks | report P1d |

**The rules.** A search pays one provider call and a write pays by the chunk that changed; the reranker stays
opt-in — its 0.14 USD per 1,000 is 4 to 47 times the rest of a search's price, for ten points of R@5. A bulk
sequence ends with one awaited write: 1,000 awaited writes are 1.7 minutes, the same writes unawaited 1.1 s.
The width is the presets' decision (512 halves the bytes and makes the search 28 % faster at an equal R@5).
Not measured, a step each: the query-vector cache's share of hits on a real load (4,096 entries,
`internal/embed/cache.go`); what a second import embeds again; the provider's own usage per call.

### The development

The port and what follows it are made by unattended workers, one step per run (`run/WORKER.md`), in two
classes of model: `strong` (glm-5.4) for judgment and new code, `fast` (glm-5.3-flash) for mechanics. 47 runs
were logged from 2026-12-04 21:55 to 2026-12-05 06:23 UTC (`run/runs/tokens.log`); without the pump's own
probes: 40 runs that closed 32 steps.

| class | runs | a run, median | a step (its runs summed): median · third quartile · the most | a run's wall, median | a run's output, median |
|---|---|---|---|---|---|
| `strong` | 22 | 7.12 M tokens | 7.87 M · 10.62 M · W1f, 28.1 M in 3 runs | 1,076 s | 25,953 |
| `fast` | 18 | 3.12 M | 3.35 M · 8.71 M · W1c, 51.1 M in 2 runs | 778 s | 10,502 |

- 289.0 M tokens in all: 282.8 M (97.9 %) are reads of the context the model already had, 5.3 M came
  uncached, 0.84 M were written.
- A cold worker reads little before it starts: a median of 161,879 tokens until its first write (22,418
  uncached, 142,976 cached; four model steps) — 2.1 % of a `strong` run's tokens, 6.2 % of a `fast` one's.
  The reading is not what a run costs; its length is.
- A warm agent — a session that already holds the context — is not in the log at all: there is no number.
- No price: the gateway reports a cost of 0 in every event of every run, and no file of the pipeline names
  either model's price. The tokens are the measure.
- 9 of the 40 runs went past 25 minutes, the longest 2,112 s; six steps needed a second or a third run —
  W1c, W1f, P1d, P1f, S1, X1.
- The two most expensive steps of the log ran `fast`: W1c (51.1 M) and W1d (28.4 M), the test mechanics of
  the wiring. The size of a step sets its cost, not its class.

**The rules.** The norm of a step is the median of its class — 8 M tokens for a `strong` step, 3.5 M for a
`fast` one — and its ceiling the third quartile, 10 M and 8 M: past the ceiling a step is split. The worker
writes where it stopped at its next commit, and the rest becomes a row of its own with a task file of its
own — never a second run on the same row. A task is written to fit one run of 25 minutes: one package, or
one family of files. The class follows the task, and a large mechanical task is split before it is made
`fast`: `fast` for merges, formatters, the gates and a measured run with no decision to take (P1c 1.8 M, M1
0.8 M, G1 1.6 M); `strong` for new code, a decision rule, a number that goes into a document, and a step that
may block (a `fast` step that blocks is re-queued once on the strong model). A split is cheap — the cold
start is 2–6 % — and a run that goes on pays its whole context again at every step.

### The infrastructure

| what | measured | source |
|---|---|---|
| the suite | 1,238 tests, none skipped, at `ddb8d7b`, `-race -p 1`: store 61 s, service 84 s, mcp 50 s, helixdb 11.7 s, api 5.0 s with a server (212 s); the seven packages without one 32 s | report G1 |
| a build | 6–8 s for the binaries of the branch | reports P1d, P1e |
| the host | 4 CPUs; 7,750 MB of RAM, 1,981 MB available at 06:24 UTC on 2026-12-05 (1,407 MB while a test ran at 05:38, 2,265 MB at 05:42); the swap, 2,047 MB, full in every sample; 18 GB free of 72 | `free -m`, `df`; report P1e |
| the engine | ready in 0.13 s, 49 MiB; 178 → 462 → 741 MiB on the corpus; cache budgets 960 MiB of a 1.3 GiB limit; an index build OOM-killed at a 900 MiB limit | [helixdb.md](helixdb.md) §6 |
| the WAL | 100 ms by default: an awaited write 101 ms, 2.3–3.3 ms at 1 ms; unawaited about 1 ms, and a crash loses 250–298 of 300 such writes; one awaited write makes the earlier ones durable | [helixdb.md](helixdb.md) §6 |
| the credits | 4.18 of 10 USD left at 06:24 UTC on 2026-12-05; the measurements since X1's first reading took 0.150 — X1 0.049, P1d 0.039, P1b at most 0.033, P1c nothing; the rest no report attributes | `/api/v1/credits`; the reports X1, P1b, P1c, P1d |

**The rules.** One build or one test at a time, `-p 1`, behind the lock: a test run leaves 1.4 GB available
with the swap full. The suite runs a package at a time — the five packages that need a server are 212 of the
244 timed seconds. Every measurement reads the credits before and after (one free GET) and writes both in its
report; a run costs at most 1 USD, and a whole one — two imports and three arms — is 0.05 USD, so the 4.18
left are some 80 of those.
