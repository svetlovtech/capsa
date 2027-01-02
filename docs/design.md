# capsa design

Why capsa is the way it is: what it stores, how a search is answered, how the
    data is protected, and which alternatives were measured and rejected. The
    figures are in [the benchmark](benchmark.md), the user's page is the
    [README](../README.md), and the server's contract is [mcp.md](mcp.md). A
    number here is measured and names its day.

## The components

```mermaid
flowchart LR
    agents["The agents' clients — an MCP client over<br>Streamable HTTP, or a stdio client through<br>capsa mcp, the bridge (CAPSA_SERVER_URL, CAPSA_TOKEN)"]
    console["The console — a browser on loopback"]
    proxy["The reverse proxy"]
    capsa["capsa serve — one listener,<br>loopback by default (CAPSA_HTTP_ADDR)<br>/mcp · /api/admin · /api/v1 · /admin/<br>/healthz · /readyz"]
    db["PostgreSQL — the store's tables<br>HNSW over the vectors (pgvector)<br>BM25 over the words (pg_textsearch)"]
    embed["The embeddings endpoint —<br>an OpenAI-compatible model,<br>local or hosted, with a mirror<br>(CAPSA_EMBEDDINGS_FALLBACK_URL)"]
    rerank["The reranker (optional)"]

    agents -- "CAPSA_TOKEN as a bearer" --> capsa
    console -- "the session's cookie,<br>which the admin API alone reads" --> capsa
    proxy -. "TLS is spoken here,<br>when capsa is reached from another machine" .-> capsa
    capsa -- "CAPSA_DATABASE_URL" --> db
    capsa -- "CAPSA_EMBEDDINGS_BASE_URL" --> embed
    capsa -- "CAPSA_RERANK_BASE_URL" --> rerank
```

The bridge carries its client's stdio to the same `/mcp` and sends the token
    as a bearer, as the HTTP client does. The proxy stands only where capsa is
    reached from another machine; on the host itself the console reaches the
    loopback listener directly. The database's rows are the host's to protect
    ([hardening.md](hardening.md)); who may call what is the token's scopes and
    the loopback rule ([SECURITY.md](../SECURITY.md)).

The diagram does not show the server's background worker — the lease janitor,
    the pending chunks' vectors and words, the near edges — nor the journals
    beside the store (the audit trail, the query log).

## One server holds all of it

- One PostgreSQL 17 server holds the store (its tables), search by meaning
  (pgvector) and search by words (BM25 by pg_textsearch). The MCP server, the
  admin API and the console are one capsa binary. To run: two processes. No
  search engine, no second store, no cache beside them. An agent
  installs it with `capsa init` ([the setup
  skill](../skills/capsa-setup/SKILL.md)).
- The two extensions are one install: both are packages of PostgreSQL's own
  repository (PGDG) and both ship in the database's image (`Dockerfile.db`); on
  an existing instance an administrator installs the packages once and runs
  `CREATE EXTENSION`, which takes a superuser ([postgresql.md](postgresql.md)).
- The data can be taken out at any moment. A bundle is a directory of OKF
  Markdown files: `capsa import` stores it and `capsa export` gives the same
  files back, byte for byte. Each concept's file comes back as it was stored;
  `index.md` is made again from the bundle's record, without the prose an
  imported one may have had, and `log.md` is not written.

The store's contract is [postgresql.md](postgresql.md).

## 1. Goals and non-goals

Goals:

- An agent searches by meaning, in any language the embedding model covers, and
  reads a few kilobytes, not the whole bundle.
- The knowledge stays in a format that outlives the tool: OKF v0.3 Markdown
  bundles. The database is a projection of the files.
- One PostgreSQL database (`CAPSA_DATABASE_URL`): no second store, no message
  queue, no object storage of capsa's own — a file's bytes stand in a file
  store the operator names, a directory or a bucket ([files.md](files.md)).
- No LLM in capsa. A search is a comparison and a sort; what a remembered
  note becomes is the agent's decision, which capsa records.
- Every search and every write is logged: the query log decides what is built
  next.

Non-goals:

- A model on a write (§3): an agent stores while the session lives, and no
  worker of capsa's consolidates or rewrites behind an LLM endpoint.
- Files and assets: a file goes in through the HTTP API as written, its text is read by
  a reader of its format — never a model — and becomes a `Document` that keeps the source's
  hash (§7). An OCR engine of capsa's own is ruled out for the same reason: extraction of a
  scan differs from one production to the next, and a tool of the operator's brings its text
  to the doors every writer uses.
- Restoring an old version: `memory_get` reads one (`version`) and a write stores what was
  read — the agent's act, not a tool's, by choice.
- Typed relations in OKF (the spec defers them).
- Agent-issued queries over the knowledge base.
- Latent memory tokens: they are useful only to the model whose embedding space
  they were trained for, and capsa hands text to any model (§7).
- Multi-tenancy beyond the token's restriction by base (capsa is for one person or a
  small team and their agents), rate limiting and TLS termination (the reverse proxy
  or the gateway in front of capsa does it, by choice), an LLM gateway.

## 2. Data model

The schema — every table, column and index — is the migrations under
    `internal/store/postgres/migrations/`, embedded in the binary and applied
    by the ledger at every start (`Config.NewStore`). A migration that is
    applied is never edited: the ledger refuses a changed one. An index that
    exists with another definition is refused, never dropped: that is a
    person's decision, and `capsa doctor` names it. The one exception is the
    vector index: when the database has none at the provider's width it is
    dropped and built again at that width, and a start that finds it there
    changes nothing — the check is of the width, not of the whole definition —
    and with no width configured, nothing is built (`ensureVectorIndex`,
    `internal/store/postgres/search_vector.go`).

A bundle is one OKF bundle, named by its `slug`. A concept is one Markdown file
    with YAML frontmatter, stored verbatim and parsed. A chunk is a piece of the
    body under one heading, with its vector and the model that made it. The two
    logs hold identifiers, never a body. One person's
    memory is one bundle, and it splits only where an agent must not read the
    other part ([how many bundles](../README.md#how-many-bundles)).

What the OKF consumer does with a file (`okf/okf.go`):

- Only `type` is required. A file without frontmatter or without a `type` is
  skipped, not refused. Unknown keys and types are kept.
- `status` absent means `stable`. Only `draft` and `stable` are current
  knowledge.
- A `stale_after` that does not parse marks the concept `stale_malformed`, which
  is never fresh.
- The trust tier comes from the current `verified` events only: a `human:`
  verifier makes `human-reviewed`, another `machine-confirmed`, none
  `unverified`.
- `index.md` and `log.md` are reserved and never concepts.

### Chunking

`okf.ChunkBody` splits the body along its ATX headings (a `#` inside a code
    fence is not a heading) into pieces of 700–1400 bytes. Every chunk carries its
    heading's breadcrumb.

## 3. Retrieval pipeline

`service.Search` answers one `memory_search`. The request's `mode` asks the
legs: `hybrid` — the default, absent `mode` — runs both at once under the one
filter and fuses their answers; `vector` and `word` ask one leg. In order:

1. Terms. `terms(text)` splits the query into lowercase runs of letters and
  digits of at least two characters: unique, at most 32. They feed the key-term
  boost alone.
2. The shared filter. `store.Filter` holds one bundle when the request names
  one, the token's restriction by base, the type, the tags and
  `IncludeNotCurrent`. Both legs start at the bundles it names, so the
  restriction holds whether or not a bundle is named, in every mode
  (`TestTokenBundleRestrictionHoldsInEverySearchMode`). Only `draft` and
  `stable` concepts match by default (§2); a task's status is outside that
  vocabulary. `PathPrefix` keeps the concepts whose path starts with it, in
  the same request and in every mode. `CreatedAfter` and `CreatedBefore` keep
  the concepts whose first write in the store falls between them, in the same
  request and in every mode. The time is the store's own: every node carries
  it, and a first write does not move with a later one. The document's own
  date is not on the node, so it is not a filter. `Stale` is not in the request:
  staleness is under no index, so the service applies it to the candidates a
  search read, before the reranker chooses its documents and the answer is cut.
  For `only` and `exclude`, each leg uses the pool of a maximum-size page,
  even for a small request. The default pool for these filters is 200 chunks
  per leg per database (4 × 50). If the filter rejects that entire pool the
  answer can still be empty. A search with no stale filter keeps its usual width.
3. The vector leg, when a provider is configured and answers. The service asks a
  pool of `limit × 4` candidates (wider with a reranker) from pgvector's
  index, which orders by distance alone, and sets the order among equal
  distances itself. Only a vector of the configured model is ranked; one with
  no recorded model keeps being ranked and is pending (`capsa stats`:
  `stale_embeddings`) until `capsa index` makes it again.
4. The word leg, which is always read in the hybrid and answers alone when no
  provider is configured or the provider fails. It is BM25 by pg_textsearch
  under the tokeniser `simple`. By default the words are normalised
  (`CAPSA_FTS_NORM`): a chunk's heading and text are stored lower-cased, `ё`
  made `е`, a Russian, an English, a French, a Spanish or an Arabic word reduced to
  its stem by the product's own Go stemmers — the word is sent to one by the letters it is
  written with, its accents folded first, an Arabic word's article going before its stemmer runs
  where the definition would take it — where it refuses it, four letters or fewer standing where its
  prefixes' step reads, the stem is the definition's: اللغة is اللغ, apart from لغة; a word of another language is left
  as it is, lower-cased — and the query is made the same way, a query's word
  of ASCII letters alone asked with its French and its Spanish stem beside its
  English one; a word is found
  in another case or form, the heading's words among them, and there is no
  prefix. While a chunk of the database has no normalised words, written with
  the setting off, the search reads a chunk's text as written and finds no less
  than before; the worker of `capsa serve` gives the waiting chunks their words.
  With `0` a word is matched whole: no stemming, no crossing of a language.
  Measured through the product on PostgreSQL, 75 questions
  ([the benchmark](benchmark.md)): 60.0 % R@5 and MRR@10 0.427 under the
  default (2026-12-12), 52.9 % and 0.375 with `CAPSA_FTS_NORM=0` (2026-12-11).
5. The order. The hybrid's answer is reciprocal-rank fusion at k = 60, one
  copy in the service: a chunk's score is `1 / (60 + rank)` summed over the
  legs that found it, each rank one-based in its leg; a tie keeps the vector
  leg's rank, then the word leg's. The answer's `mode` is `hybrid`, `vector`
  for the vector leg alone, `fts` for the words — by name or as the fallback,
  with `fallback_reason` saying why. In the `vector` mode alone, a chunk that
  contains a query term of four or more characters gains `0.02` a term, capped
  at `0.06`, so identifiers stay findable; a fused order takes no lexical
  pass. Then one chunk per concept among the first eight hits. Cut to `limit`
  (8 by default, 50 at most).
6. Confidence. Vector search and hybrid search (including reranked hybrid)
  read the original vector cosines of the chunks that reached the page,
  highest first. A lexical boost can change the order and which hits survive.
  A word-only hit contributes no cosine. No surviving cosines, a best cosine
  under `0.3`, or a top-two gap under `0.01` sets `low_confidence`. The flag is
  advisory (§7). Word search and reranked vector search leave it false.
7. Log. One row of the query log (tool, query, mode, latency, result count, top
  score, the keys of at most eight concepts answered).

The reranker is opt-in, behind `CAPSA_RERANK_BASE_URL`. Once one is
configured, the switch of the mode that answered decides whether it runs:
`CAPSA_RERANK_WORDS` for the word search, on by default, and
`CAPSA_RERANK_VECTOR` for the vector search and the hybrid, off by default. It
runs after `stale` is applied and before item 5, and judges the best chunk of
each of the first twenty concepts. Its order is final — the lexical tweaks of
item 5 do not touch it — and `mode` carries `+rerank`, with `reranker` naming
the model, only when it ran. The admin route's `rerank=on` or `rerank=off`
chooses over the switch for one search; `memory_search` takes the mode's
default. One call is bounded by `CAPSA_RERANK_TIMEOUT_SECONDS` (30 s). A
reranker that fails, or runs out of its bound, is a fallback in either mode:
the leg's own order stands and `fallback_reason` says why.

The writes, the optional reranker stage and the indexing worker are in
    [mcp.md](mcp.md) and the README's configuration table. No model is called on
    a write. An agent stores while the session lives — `memory_store`, a draft
    when its place is unsure, a task through `task_create` — and nothing waits for
    a later pass. Knowledge that must be found later goes through `memory_store`.
    A write's own embedding waits one request's time for each request its chunks
    take — of each endpoint, where a fallback is configured, the fallback's time
    kept for it — and no longer: past it the concept is stored, its chunks wait
    for the worker's pass, and the breaker counts the provider's timeout.

### Near edges

A near edge goes from a concept to one of the three concepts of its bundle
nearest to it by the vectors of its chunks. The vectors are there already: the
pass that makes the edges calls no provider and no model, and a model switch
makes them again as it makes the vectors. The worker runs the pass after the
chunks' vectors, a page of 256 concepts a tick; `capsa index` runs it to the
end. `memory_get` answers them when asked (`near: true`), or says
`near_pending: true` while they are not made. The answer a write gives
(`memory_store`'s `near`) stays a search at once: a new path's chunks have no
vector yet, so it cannot wait for the pass.

| Question | Decision | Reason |
|---|---|---|
| Which vector asks | The mean of the concept's vectors, one search a concept | It costs what the first chunk's search costs and every chunk counts; every chunk's search is four searches and four times the time |
| What is not measured | Which key finds the neighbours a reader would pick (§3): the mean's against every chunk's search | To measure it: on a bundle with real vectors and links, the share of a concept's links among its three nearest. The key may change on that figure |
| What the score is | The cosine the store answers for that search | The index ranks; capsa compares nothing |
| The candidates | The bundle's `draft` and `stable` concepts; three are kept | The write's answer gives the same three |
| The edge | One row of the store's near edges, a concept to a concept, with `score` and `embedding_model` | The model that made an edge is read off the edge |
| How a waiting concept is found | Two properties of the concept: `near_queued`, its key while it waits, and `near_model`, the identity that made its edges | A concept with no neighbour would be searched again at every pass |
| A model switch | The adopt pass makes every concept wait again; an edge of another model is not answered meanwhile | An edge another model made is never answered, as such a vector is never ranked |
| A changed write | Drops the concept's edges, out and in, and makes the concept and the concepts that pointed to it wait again | Its vectors are new, and so is the score of an edge that points to it |
| A target rewritten while a page is made | After the page's write one read asks the targets again; a concept whose target moved waits again | A write before the search or after the page's write is seen without it |
| A delete | The edges go with the concept | Nothing is left pointing at what is gone |
| Where the pass runs | In the worker's interval after the vectors, a page of 256 concepts a tick; `capsa index` runs it to the end | The import already waits for the indexer |
| A reranker | Never asked | No model in the pass |

## 4. Embedding model

Any OpenAI-compatible `/embeddings` endpoint. A vector's identity is the model
    (`CAPSA_EMBEDDINGS_MODEL`), the recipe (`CAPSA_EMBEDDINGS_RECIPE`: `v2`, the
    concept's title before the chunk's text) and the width
    (`CAPSA_EMBEDDINGS_DIM`, 1024 by default, 64 to 4000, at which the vector
    indexes are built — pgvector's index takes up to 2,000 dimensions over
    `vector` and 4,000 over `halfvec`, its README at v0.8.7 read 2026-12-30:
    above 2,000 the index is over `halfvec`, and a wider width than 4,000 is
    refused at the configuration). The model is recorded on each chunk, so vectors of two
    models are never mixed in a ranking: a model switch is the setting changed and
    `capsa index` run. The width is part of that record (`<model>@768` at
    every width but the first), so a change of width under one model is the
    same path: every vector is pending whatever its recorded identity — one
    made before the width was a setting carries the bare name of its model and
    is left out by none — `capsa index` makes it again at the new width and
    counts them (`at_another_width`), and a vector of the old width is ranked
    by no store meanwhile. Nothing is cleared by hand. A store judges by the
    width it opened at, so a server left running at the old one adopts that
    width again and its worker makes the vectors at it: every running server is
    restarted at the new width before the pass.

The default model is `perplexity/pplx-embed-v2-context-0.6b`, 1024 wide: open
    weights under MIT, served hosted or from a local endpoint. Its price is the
    provider's ([the benchmark](benchmark.md)). `bge-m3` on a local endpoint is the
    option with no external dependency.

## 5. What the database holds, and the boundaries

The database holds every content property as written, the properties the
    filters need, the vectors with the model that made each, the tokens and the
    two logs. The full lists are in [SECURITY.md](../SECURITY.md).

How the data is protected is in [hardening.md](hardening.md): the database
    answers the connections that carry its credentials, so the boundary is the
    network and the credentials.

No setting takes a key: there is none to give. Tokens, the audit log
    and the query log have no export.

The embedding provider sees the text as written: the chunk texts the indexer
    sends, and a query as the agent wrote it.  A local
    endpoint keeps it on the host; a hosted one does not, and
    `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` is a request to the providers behind
    OpenRouter, not a guarantee.

## 6. API surfaces

One process, bound to `CAPSA_HTTP_ADDR` (loopback by default). The routes and
    their bodies are in [api.md](api.md), the tools in [mcp.md](mcp.md), the
    console's screens in
    [`internal/adminui/DESIGN.md`](../internal/adminui/DESIGN.md).  The gate
    (`internal/bearer`) is one for `/mcp` and the admin API:

- A missing `Authorization` header is 401; an unknown or revoked token is 403; a
  missing scope is 403 with the scope it lacks; a token store that fails is 503,
  not "invalid token", which made agents re-issue good tokens.
- The admin API alone reads the session's cookie, from the console's own origin
  and from loopback alone, as a token with the `admin` scope and no restriction.
  `/mcp` reads no cookie, and a test pins it.
- A login explains nothing: an unknown login, a wrong password and a disabled
  user are one 401 that costs the same work against a dummy hash. The fifth
  failure of one login or one peer inside a minute is 429 for the rest of the
  minute.
- A write through the API is audited as `admin:<token name>`; the status codes
  are in [api.md](api.md).

## 7. Decisions

A day is given where the decision has one. The tables behind the comparisons are
    in [the benchmark](benchmark.md).

| Day | Decision | Reason | Rejected |
|---|---|---|---|
| — | OKF Markdown is the format | Agents and people read it, it diffs, and it survives the tool | A schema of capsa's own |
| — | One database holds the concepts, their vectors and their words | One thing to operate, and a backup is `pg_dump`; nothing to keep in step between a document store and a vector index | A second vector store: two to operate, and a consistency problem |
| — | The store is PostgreSQL 17 with pgvector and pg_textsearch | Both extensions are under the PostgreSQL Licence, the database's own. The install is one container, or the home database on an existing instance after an administrator has put the two packages on the server, set `shared_preload_libraries` and run `CREATE EXTENSION`; each content database the installation names holds content beside the home. The backup is `pg_dump` of the home database and of each content database it names. The word search's tokeniser names no language; the product's own stemmer, which stems Russian alone, is on the path by default (§3, item 4) | ParadeDB's image and `pg_search` (AGPL-3.0); `VectorChord-bm25` (AGPL-3.0 or Elastic License v2); `pgx-bm25` and `pg_fts` (under the PostgreSQL Licence, but too young: `pgx-bm25` has two commits and was first released 2026-10-07); a plugin that answers queries walking links by a pattern (Apache AGE under Apache-2.0 is the proven one; the links make a tree two hops deep and four kinds of one-hop links, and no request of the store walks further, so tables and a recursive CTE hold them; PostgreSQL 19.0, released 2026-11-19, came out without queries of that kind of its own; both looked up on 2026-12-10) |
| — | No transaction across requests, and no lock outlives one | A conflicting write commits nothing and is sent again whole; a link is resolved inside the request that writes its source. A write to an existing base is one transaction holding its base's row `FOR SHARE` (`holdBase` when the base stands); a token's creation and a concept write that makes a new base hold none. The three advisory locks — the audit row's number, a blob's write, the chunks' adoption — live to their transaction's end ([postgresql.md](postgresql.md)) | A lock across requests |
| 2026-12-12 | A path that is not found answers its nearest: at most three paths of the bundle by pg_trgm's similarity, above a floor of 0.5, with no index on the path | An agent mistypes a path, and without the nearest it spends a round trip on `memory_list`. The floor keeps a path unlike any answered as before; the read is one bounded statement behind the gate of every read, so a token never learns a path of a bundle it may not read. No model, no embedding, no setting ([mcp.md](mcp.md) §6) | A suggestion by a model or an embedding; a trigram index on the path, which an error this rare does not need; a suggestion for a `path_prefix` that matches nothing (an empty page is no error), on the admin API's 404 (the console's palette is its own) or by content — none is built |
| — | A write carries its audit row or not at all | The row is the request's last entry, its number the greatest standing plus one under an advisory lock that lives to the commit: the change feed cannot skip a change ([postgresql.md](postgresql.md)) | An audit written after the write |
| — | An import is not atomic | A failed run leaves what it wrote, its row says `complete: false` | One request an import |
| — | A page is one indexed query with a keyset cursor | One query, the cursor opaque, the walk along the index from the cursor ([postgresql.md](postgresql.md)) | An offset page |
| — | A bundle's vectors are written beside its files, not into them | The files stay byte for byte what an export wrote. The sidecar names the identity of its vectors (the model, the recipe, the width) and carries the hash of the text each was made from. An import takes it under the same identity, and a vector only where the hashes equal | Vectors written into the files; an import that embeds the bundle again |
| 2026-12-04 | Word search is BM25 on the store's own index, the tokeniser `simple` | The ranking lives in the store, and its statistics are the installation's. Through the product on PostgreSQL it finds 60.0 % R@5 and MRR@10 0.427 under the default since 2026-12-12 — the normalised words, an English word reduced to its stem — 58.6 % and 0.410 under an earlier rule, an identifier whole, and 52.9 % and 0.375 with `CAPSA_FTS_NORM=0` (2026-12-11; [the benchmark](benchmark.md)) | A term-statistics table and a re-ranking pass |
| — | The vector index is pgvector's HNSW, built when the database has none at the provider's width; an index of another width is replaced | No threshold, no knob; the service sets the order among equal distances | A vector index of capsa's own |
| — | A vector with no recorded model keeps being ranked, and is pending | Refusing it would turn search by meaning off for a whole bundle; a vector of another known model is never ranked | Refusing every vector without a model |
| — | A retried write is a no-op success | The version is compared after the content hash: a client re-issues a request whose answer was lost | A conflict on any mismatch |
| — | A whole-file put stamps the generation when its text changes | A `verified` badge does not survive a changed text (OKF §5.3) | A badge that outlives its text |
| — | 1024 dimensions by default | The default model's own width | 512: a vector half as wide and so half the bytes, and no figure of its recall through the product on this store |
| — | Vectors with a key-term boost as the default ranking — until 2026-12-10, the hybrid's row (the boost stays in the `vector` mode) | Free, and identifiers stay findable | Vectors alone |
| — | No LLM in retrieval; a cross-encoder reranker only as an opt-in second stage | An LLM in the ranking costs a model's call and its tokens on every query, and a search waits for it. A cross-encoder is asked only when one is configured, and its failure falls back to the search order | An LLM in retrieval; the reranker by default |
| 2026-12-09 | A configured reranker is on for the words and off for the vectors; a request chooses | The word search's order is the terms' statistics alone, and a cross-encoder reads the text; over the vectors it is a setting away (`CAPSA_RERANK_VECTOR`), for whoever measures a gain on a corpus of their own | One switch for both modes; the reranker over the vectors by default |
| 2026-12-03 | `memory_search` has no `mode` argument — reversed 2026-12-10, the hybrid's row | The vectors found more than the word search in every category measured, identifiers included | A word search on demand; a literal search |
| 2026-12-09 | Near edges are made from the vectors a concept already has, by the mean of its chunks' vectors; no model is asked | One search a concept costs what the first chunk's search does and every chunk counts | Every chunk's search (not measured, §3); a reranker |
| — | No hybrid of vectors and words — until 2026-12-10, the next row | Reciprocal rank fusion found less than the vectors alone on the corpora measured then (2026-12-04) | Reciprocal rank fusion |
| 2026-12-10 | The hybrid of the vectors and the words is `memory_search`'s default — reciprocal-rank fusion at k = 60, one copy in the service; `mode` asks `vector` or `word` alone | The owner's decision for 0.5.0: the corpus will grow, and the hybrid gains with it. Through the product on the part of SciFact the CI gate asks it answers 89.0 % R@5, above the vector leg and the word leg (2026-12-17; [the benchmark](benchmark.md)) | Vectors alone as the default; waiting for a larger corpus to measure the hybrid first |
| 2026-12-16 | `memory_search` answers a listing — every key of a hit but the passage; `fields` naming `text` brings the passage, and a title is never empty in the answers of the three reading tools | An agent chooses among titles, ids and where the match is, then reads the documents it needs, one `memory_get` each, instead of paying for eight passages to read two; a listing fits the byte budget where passages were cut, and the passage is one argument away | The passage in every hit, shortened to fit |
| 2026-12-16 | The graph has a door: `memory_links` answers a concept's links by title, id and kind, both ways, one hop, paged; `memory_get`'s neighbours carry their title and their type | The owner's decision: an agent asks for the documents it needs and for the context along the graph, and the MCP shows a title and an id there too. One read in the store answers a page after a position — no index, no migration. A deeper walk is the agent's: it calls the tool again on a neighbour | A second hop in the tool; the content of a neighbour in its answer |
| — | No GraphRAG for ranking | Expansion over the links scored below the vector search alone when it was measured | Ranking over the links |
| — | Bearer tokens with scopes | No signing key to leak; revocation is a timestamp | JWT |
| — | A session cookie for a person, read by the admin API alone | The console and the login answer a loopback peer under a loopback name in `Host`. Defaults taken: twelve hours a session, 429 for a throttled login. Behind a proxy every browser is one peer to the throttle, unless the proxy alone is named in `CAPSA_TRUSTED_PROXIES`: its `X-Forwarded-For` then tells the browsers apart to the throttle, and to nothing else ([hardening.md](hardening.md)) | A person's way in through a token |
| — | `low_confidence` is advisory | No model tells an unanswerable question from an answerable one by cosine: every model measured answered the unanswerable questions put to it | A threshold that refuses |
| — | A task is a concept with a lease | The lifecycle is OKF's `status`, so a bundle with tasks exports 1:1 (§9) | A jobs table |
| — | The linter is permissive | An error is non-conformance or a file that cannot be read; a fix is a line edit checked by re-parsing ([`lint.md`](lint.md)) | A strict linter |
| — | Changes are pulled; push is a stream the client subscribes to | The official Go SDK cannot send a server's own notification over a session, so a subscription's stream carries each change as a row of the feed ([mcp.md](mcp.md) §6a) | A notification outside a subscription; a private protocol |
| 2026-12-03 | No latent memory tokens | Useful only to the model whose embedding space they were trained for; capsa hands text to any model ([arXiv:2610.21375v3](https://arxiv.org/abs/2610.21375)) | Soft tokens in a decoder's embedding space |
| 2026-12-11 | An `llms.txt` at the root is the first page a web chat reads: what capsa is, its documents by section, and what capsa is not (the convention of llmstxt.org, v2.1, read 2026-12-11) | A web chat's first answer should be capsa's own words; a store's facts drift when everything else is read before them | Leaving the repository without one: a web chat answers from whatever a crawler cached last |
| 2026-12-12 | A PDF, a scan or an image is read outside capsa: no OCR engine and no text extraction of its own | Extraction differs from one production to the next — a scanned invoice, a slide deck and a photographed whiteboard are each their own problem — so one built in would serve few and make capsa heavier, and retrieval no better. A tool of the operator's writes Markdown and comes in through `capsa import`, `memory_store` or the HTTP API (§6) | An OCR engine of capsa's own |
| 2026-12-13 | A file is stored as written through the HTTP API, and its text — read by a reader of its format, never a model — becomes a `Document`; no OCR is capsa's | The row above moved: the documents were asked to stand in PostgreSQL beside their text. A source sent once is kept by its hash, and what a reader made of it is searched as any concept's. A scan or a picture stays the operator's — a reader of capsa's would serve few and read nothing where it matters | A file read by a model; an OCR engine of capsa's; a multipart body |
| 2026-12-19 | Several capsa servers are one door: `capsa hub` carries a call to the server it names, as the bridge carries to one ([docs/hub.md](hub.md)) | A client with several servers had N entries and N catalogs of the same tools; a call belongs to one server, and a server's answer is the server's own | A tool a server — N times the catalog; a hub with a token of its own — a door others reach needs rights of its own; a ranking across servers — the models differ |

**Why the BM25 is pg_textsearch's.** Both extensions capsa needs, pgvector and
pg_textsearch, are under the PostgreSQL Licence — the database's own, a
permissive one: the image ships them and asks only that their notice travel
with it ([licenses/README.md](licenses/README.md)). The other BM25 of
PostgreSQL, ParadeDB's `pg_search`, is under AGPL-3.0, a copyleft licence: an
image that carries it is a work under that licence too, and a service that
offers a changed version of it owes its users its source; ParadeDB sells a
commercial licence beside it (the repository's `LICENSE`, looked up on
2026-12-12). It was measured before it was left, on the seventy-five, on a
stand ([the benchmark](benchmark.md)): `pg_search` found 57.1 % R@5 and MRR@10
0.395; pg_textsearch through the product finds 52.9 % and 0.375 under `simple`
and 60.0 % and 0.427 as the default stands since 2026-12-12. Engines of one
quality, three questions of seventy apart: the licence chose.

2026-12-09: a bundle's manifest is the frontmatter of its root `index.md`, under capsa's prefix
(`x-capsa-links`, `x-capsa-write`, `x-capsa-required`). It stands there because that file is the bundle's reserved entry
(OKF §3.1) and a bundle travels as files: what stands in another place does not go with it. An
import keeps the manifest under `manifest` in the bundle's `settings` and an export writes it into
the `index.md` it makes. The export makes that file again, so a key left only in the file would be
lost, and one left only in the store would not travel. The store says what the last import's file
said: an import without the keys takes them away, and a value of the wrong shape (`CAPSA-W008`)
stores nothing. A bundle made through MCP was never imported and has no manifest.

2026-12-09: a field the manifest maps is an edge. The mapping is the bundle's and not a setting of
the installation: `about:` means one thing in one bundle and another in the next, and one server
holds many bundles. A setting would also stay behind when the files travel, and the edges are made
from the files. The edge goes from the concept that carries the field to the concept it names; no
reverse edge is made. capsa defines no relation: the bundle names the kind, and capsa draws it. A
mapped field is not an unknown key (`CAPSA-W005`), and the edge it makes counts for `CAPSA-I015`.
Not built: a reverse edge by the mapping, an edge between bundles.

2026-12-09: an import stores a file only over its own last write, and a prune takes back only
what an import gave. Capsa is the store of record: an agent writes into it while the session
lives, and a directory synced from files must not take that write away in silence. The base is
the content hash of the concept's newest version an import wrote, and the file and the store are
each compared with it: the file alone changed is stored, the store alone changed stands
(`kept`), and both changed is a conflict that `--yes` or the file settles. A concept with no
version on record is stored as before (`taken_unknown_base`), so that a store from before
versions were kept is not a wall. A bundle that must stay a mirror of its files says
`x-capsa-write: read_only`, and every write but the import's is refused.

2026-12-12: an Obsidian vault is an adapter at the door, not a format of storage.
`capsa import --from obsidian` converts a vault once, in memory, into OKF — a wikilink
becomes a link, a tag of the body goes into the frontmatter, a note without a type is a
`Document` — and what is stored is OKF, as for any bundle. The round trip is idempotent
and not byte for byte: the same vault imported again changes nothing, and so does what an
export wrote; the adapter reads no clock. A link resolves by name over the whole vault,
without regard to case: an ambiguous name goes to the shortest path and then to the first
in byte order, and is counted; an unresolved one stays as written and is no edge, and no
stub is made for a note nobody wrote. Not built, and why: a live two-way sync (a conflict
and a deletion have no end, and the store of record would be two things), the storage of
attachments (capsa takes Markdown alone: the path is written, the file is not stored), an
Obsidian plugin, and the semantics of Dataview and Canvas. A rename in Obsidian is a delete
and a create.

Rejected outright: typed relations, MCP resources as a second read path for concepts
(the `io.modelcontextprotocol/skills` extension alone may narrow this, if anyone
    asks for it, with a commit that says why), an LLM gateway and agent-issued
    queries, and a two-way sync with a vault on disk.

**A concept's reads (2026-12-11).** capsa keeps, for each concept, how many
times a search's answer showed it — by the leg that placed the hit, and with
its place in the answer — and how many times it was opened directly. They are
kept so that a person and an agent see what is asked for and what never is:
`memory_list` sorts by them and keeps the lists of the never-shown and the
never-opened, and the agent curates. They are not a signal of the search: no
statement of a search names the table, and a figure fed back into a ranker
would feed the ranker its own bias. They are not a verdict: `use` is a key to
sort by, every input of it stands beside it, and nothing is deleted,
deprecated or rewritten by a count. Nothing decays: a half-life is the
bundle's to choose and it buries the rare-but-critical fact; the time of the
last read stands in the row for the one who wants to weigh it.

**A review is a list, never a verdict (2026-12-12).** The linter already
knows what a cleanup looks for — a concept past its own date, a broken link, an
island — and on a large bundle its findings are a page no agent reads to the
end. So `memory_health` takes `review` and ranks what the one lint of the
hygiene found: a candidate for each concept that carries a finding of one of
six rules, the rare and the grave first. It answers a path, the rule and the
figures — the count of findings and the days since the last write — and
nothing of the content: the agent reads the concept before it changes
anything. No score joins the reasons, because the order of six rules is a
choice a person can read and argue with, and a score is not; and `age_days` is
a figure to sort by, never a verdict, because a period by type would be one
the product invents against the specification. Nothing is written and no model
is called.

**A bundle's lint is made once between two of its writes (2026-12-12).** The
hygiene and the review are one lint of the whole bundle, and the console's
page asked for that lint at every load. So a bundle's lint is kept in the
memory of the service under an exact key: the bundle and the greatest number
of its rows of the change feed. Every write of a bundle carries its row, so the
number moves with a write of that bundle and with nothing else — a write of
another bundle is no miss, and every read between two writes is answered from
the lint made after the first. The number is read before the bundle's files,
in the database of the bundle's base when it has one, and a listing read after
it holds nothing older than it. At most 64 bundles keep their lint, the least
recently used leaves, and one lint runs at a time a bundle: its callers wait on
it. What is never done: no time is a key and no entry grows old by a clock —
a time would answer what stood before a write — and nothing is served beyond a
write. Two things follow, and are meant to. The lint is as of the day it was
made: a concept that turns stale with the calendar, in a bundle nobody writes,
is found at the bundle's next write. And a candidate's version is the version
the listing answered beside the content that was linted, never a read after
the lint. The answers are as they were — the shape, the order and the figures
— and only the time changed.

**A delete puts a document in the trash, and a column says so (2026-12-16).** A
mistaken delete was the one write nobody could undo: it took the row, the
versions, the chunks and the links, and an import of the same file built a
new concept with no history. So a delete hides a document and takes nothing.
The column `concepts.deleted_at` names the instant of the delete and is NULL
for a live document — not a status, which is OKF's own and which a restore
would have to give back the one it had; not a copy in another table, which
would take the versions, the chunks and the links apart from the document
they belong to. The row, the versions, the chunks and the links stay in
place, so a restore is one request: the column cleared, the version grown by
one, an audit row in the same transaction. Every read of the store stands
under one predicate, `deleted_at IS NULL`, and a document in the trash answers
as an unknown one on every door and in every tool — 404, never a sign that
something stands there. The passes are not reads: the retention of the
versions and a base's move treat a document in the trash as any other. Two
doors trash a document, each under the rules of its write: the expected
version, and a live lease that keeps a Task. One is the import's prune. The
other is `DELETE /bundles/{slug}/concepts/{path}` on both HTTP doors, and the
route has two meanings: with `superseded_by` it deprecates, as `memory_deprecate`
does — the document stays, readable, and a value left empty means no
replacement; without the parameter it puts the document in the trash and
answers 204. Before, the route deprecated with no replacement; the documents
deleted that way are gone for good — nothing was kept to bring back. A
file that says what the document stores leaves it in the trash — a delete in
capsa is a decision a directory synced from files does not take away in
silence, and the import counts it `kept_trashed` — and so does a file that
says what the last import wrote, counted `kept`; a file that differs from
both — and the two differ from each other — is a conflict, which `--yes` alone writes, and the document is live
again; a file that differs from what the document stores while the document
is as the last import wrote it is written as any file, and is live again. The store holds the rule at the write: an import's
write of what a trashed concept holds changes nothing, so a delete that
lands between the import's read and its write is not undone either. The
export of a base carries none of them, so a base with nothing in its trash
exports as it did. `POST
/bundles/{slug}/restore/{path}` brings one back on both HTTP doors. Nothing
purges the trash yet.

**A token's webhook is delivered behind the feed's cursor, by the worker's
pass (2026-12-20).** A token may name a webhook, and every change the token
may read is posted to it. Three things were chosen against the obvious, each
for a rule the tree already holds. First, no outbox in the write's request: a
write carries its audit row and nothing else, and the feed is the audit log —
so the delivery reads the feed behind a cursor the token keeps
(`webhook_cursor`), on the worker's ticker, in a janitor's place that needs no
provider. The write waits for no post and its request is as it was; a receiver
that is down slows nothing, and the pass is bounded — at most 50 changes a
token, a post's timeout of ten seconds, five attempts a change, the next one
in 1, 5, 15 and 60 minutes, and after the fifth the change is given up: the
cursor moves past it and the token's delivery says so. Second, the signing
secret is the token's own, minted with it and kept beside the address, and
the signature is HMAC-SHA256 over `<timestamp>.<body>`: a server-wide secret
would make one webhook's leak the leak of every one, and would put a key in
the configuration, which no setting takes — and a token's secret, shown once
like the token, goes with the token and changes with the address alone. The
payload is the feed's row and nothing more because the feed carries
identifiers, and nothing more is there to send: a title or a body never
enters a post. Third, loopback and private addresses are refused, by the
literal and by what the host resolves to at the check: the post is made by the
server, from the server's own place in its network, so a webhook to a private
address would be the one door by which a token makes capsa speak to a host
the network keeps from the outside.

2026-12-20 — **A bundle's files beyond a Document's source are designed, not
built** ([files.md](files.md), the second half). An asset is a concept of the
type `Asset`: its facts in a table of its own, its text's chunks and their
vectors in `chunks` as every concept's — one vector index and one word index,
the restriction by base and the page of the pending served with no second copy —
and its bytes in a file store, never in the database: the local directory under
`CAPSA_FILES_DIR` and S3 behind one interface, a blob content-addressed by its
SHA-256 and bounded by `CAPSA_FILE_MAX_MB` alone, a stream counted as it flows.
A connection is bound to one bundle; a source follows a folder by a cursor the
database keeps, a pass of the worker reads a page of its changes with a backoff,
and a provider's webhook is a wake-up alone. A file is fetched when an agent
asks and never on a write's path. Rejected: a table of an asset's chunks of
their own (two indexes to keep in step); the bytes in the database (a base of
pictures would make its dump theirs); a credentials file a setting names (a
connection is made from the console and its token refreshed by the worker —
a file would need a write's path and a reload of its own).

**The plugin contract is one method, and its stability is a test's, not a
version's (2026-12-20).** A plugin implements one required method — `Rules`,
the types it brings, as data the registry holds from the start — and every
other contribution of it is an optional interface that the door mounting it
asserts by type; the core offers one small `Host` whose every method names an
invariant that stays the core's: the lease on a write and the audit row, the
token's restriction by base, the search's filter, the byte budget, the ledger.
The contract is a package of the main module (`sdk/`), versioned with the
binary, and what holds it is the one method, a conformance suite over every
built-in plugin and the fake `Host`, and a compatibility file that must
compile unchanged. Rejected: a six-method `Extension`, where the next kind of
contribution breaks every plugin; a nested module with `sdk/vX.Y.Z` tags — a
compiled-in plugin is built with its binary, so the tag describes what the
tree already has, while the module costs a second root, a tag or a replace
before every release, and under a v0 product promises nothing by the modules
reference; and an out-of-process plugin, by the `plugin` package's own
warnings. The contract, the seams in their order and the tasks' migration:
[plugins-contract.md](plugins-contract.md).

**The query log warms no vectors, and the warm-up of the frequent queries
takes no source from it (2026-12-31).** The vector of a query is cached in the
memory of the process — an LRU of 4,096 entries (`internal/embed/cache.go`),
keyed by the model, the kind and the text — so a search of the vector or the
hybrid mode asks the provider for a query's vector once a process: the first
ask after a start pays the call, and a query new to the process pays it
whatever a cache holds. The proposal was a pass of the worker embedding at a
start the vectors of the queries the query log asks most. What rule 1 leaves
of it: the log keeps the text of every search as written — a content property,
for `CAPSA_QUERYLOG_RETENTION_DAYS` — and the store reads that text for the
rows it answers alone: a row of the history, and the misses grouped by it; a
word search's query reaches no provider at all. A pass that took the log for
its source would read the text for no row and would send to the provider
queries it was never asked, and what it could save is one call a query a
process: at 361 searches in seventeen days (2026-12-30) the 4,096 entries hold
193 days of searches, and no vector of a running process is evicted. Refused:
no pass reads the log, and no setting is born of it. What rule 1 leaves is an
explicit list kept by a person — a file of the queries to warm, named by a
setting, a line of it in no log line — and never the log. Built so:
`CAPSA_WARM_QUERIES_FILE` names the file, and the worker's `warm-queries`
pass embeds its lines as queries — at the start and again when the file's
bytes change, the hash noted when the call stood, so a failed call is asked
again — at most 256 lines of 1,024 bytes, a line of the file in no log line
and in no error (`internal/service/warm.go`, `worker.go`). Rejected: a digest
of each query in the log's fold (a digest is asked of no provider: a vector is
made of a text); the rows of the vector and the hybrid modes alone as the
source (the store's line moved for a saving not measured); a larger cache (the
same — nothing is evicted).

## 8. Phases

- Skeleton, OKF import and export with a round trip, MCP over Streamable HTTP
  with tokens, the audit and query logs — done.
- The reranker stage, opt-in — done (§3).
- `memory_edit` on one section with a version check — done, with the change
  feed.
- Files and assets — done: a file goes in through the HTTP API as written, its text —
  read by no model — becomes a concept `type: Document` that keeps its source's hash; no OCR
  is capsa's (§7).
- Tasks: concepts of type `Task` with a claim under a lease — done (§9,
  [tasks.md](tasks.md)).
- stdio transport (`capsa mcp`), the admin console, the OKF linter
  ([`lint.md`](lint.md)), the distribution chain ([`releases.md`](releases.md))
  — done.
- Near edges, made from the stored vectors and answered by `memory_get` with
  `near: true` — done (§3), and drawn by the console's Map, where a control chooses them or the links.
- The store on PostgreSQL 17, with pgvector and pg_textsearch (§7) — done
  (2026-12-10).

- Memory and forgetting — an agent stores while the session lives and capsa
  calls no model; no queue is built or planned: the episode log stays gone.
  `memory_restore` brings a concept back from the trash; a version's restore is
  not planned, by choice: `memory_get` reads a version and a write stores what
  was read. capsa forgets nothing; the agent curates (`skills/capsa-curate`), a
  pass that starts from the bundle's review.

A `verified` event is an admin's to write, and a text that changes under the
    mark reads as unverified until a person confirms it again. A contradiction
    with a verified concept is a new draft linked to the old one and a task for a
    person — the agent's own work, through the store and the task tools.

## 9. Tasks

The model and what is wired are in [`tasks.md`](tasks.md). A task is `type:
    Task`: its lifecycle in the OKF `status` field, its dependencies in
    `x-capsa-depends-on`.

The invariant: a task never stays `in_progress` because a worker died. The claim
    is one guarded request — an open task with no live lease, or one that ran out,
    on the server's clock — so concurrent claimants have exactly one winner. Every
    transition is a new version through the ordinary write path, and a claim whose
    status write fails gives its lease back. The janitor (`ReleaseExpiredTasks`)
    returns an `in_progress` task with no live lease to `open`. Renewal extends a
    live lease and writes no version. A claimed task is changed by its holder's
    hand only, on every write path ([tasks.md](tasks.md) §3).

## 10. The linter

The rules and their decisions are in [`lint.md`](lint.md). The engine is public
    (`okf.LintBundle`, `okf.LintContent`, `okf.ApplyFixes`): any project that
    reads OKF can lint it.

## 11. Economy

A search by meaning pays one provider call, the query's embedding; a search by
    words pays none; a write pays by the chunk that changed. The reranker stays
    opt-in: it is a second call on every search it is on for, and what it adds
    is measured on a corpus of the operator's own (`capsa eval run`,
    [the benchmark](benchmark.md)). A price is the provider's, and none is
    quoted here.

- One build or one test at a time, with `-p 1`: a test run leaves about 1.4 GB
  available with the swap full.
- Not measured: the query-vector cache's share of hits on a real load.

What the providers are asked is counted, and nothing is estimated. Every HTTP
exchange with the embeddings endpoint and with the reranker is reported by the
client that sent it and lands on a row of the usage table — a row per day,
role, kind, model and host, with its calls, errors, texts and the tokens the
provider's answer reported. The rows are in the database because the counts
must outlive the process: a server that restarts and the command line's
short-lived processes keep them. A provider that reports no usage has its calls counted and
its tokens not; capsa owns no tokeniser, so it estimates none. The money is a
setting — a price in USD per million tokens for each role — because capsa knows
no provider's price list and a number remembered is a wrong number; unset, the
tokens stand alone. The meter holds its deltas in memory and grows the rows in
one request, unawaited, ten seconds after its last flush, and once more before
a process ends: contention is the price of a counter, and one request a call
would pay it for nothing. `GET /api/admin/usage` answers the rows.

## 12. Plugins

A plugin is compiled in and keyed by its tool group. Nothing is loaded at run
time: the code stays in its packages, and the registry (`internal/plugin`, a
leaf) is the index — an id, a tool group, a console section and a default. The
group is the key because every door already reads one: the catalog is built from
the groups a token holds, a route is its group's (`.of`) and the worker and the
hook ask one question, `PluginOn`. Off, the door that closes on a group
`CAPSA_TOOLS` leaves out closes on the plugin's group: an unknown tool, a 404, a
section out of the rail. The data stays where it is — a task is a concept still,
and the lease rules and the search's exclusion of tasks are the core's. The state
has two sources and one rule (`plugin.Resolve`): the setting is the whole truth
when it is set, the console's row decides when it is not; a process holds the
answer in memory and reads the table at its first ask and once a tick, never on a
request.
