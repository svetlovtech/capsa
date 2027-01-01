# Glossary

One page names every term the documents use in passing. Each entry is one to three sentences from those documents, with a link to the page that says more.

### base

A bundle's access and its storage: who may read it — a user's grant, a token's restriction — and where it lives, in the [home](#home) or in a database of its own named by a row of the registry (`CAPSA_DATABASE_PER_BASE`, on by default).

Links: [the README](../README.md#configuration), [docs/postgresql.md §4](postgresql.md#a-base-in-a-database-of-its-own)

### bundle

A directory of OKF Markdown that goes in as files and comes back out as the same files: `capsa import` takes the directory in, and `capsa export` gives it back, byte for byte. A bundle is a boundary — what travels as a copy, and where a link resolves (inside its bundle, never across two); who may read it is its [base](#base)'s.

Links: [the README](../README.md#how-many-bundles), [docs/mcp.md](mcp.md)

### byte budget

No tool answer is larger than `CAPSA_MCP_MAX_RESULT_BYTES` (32 KiB by default): a longer one is cut and says so. A file comes back as a window with `truncated`; a page is cut with a [cursor](#cursor).

Links: [docs/mcp.md §4](mcp.md#4-the-byte-budget), [the README](../README.md#mcp-tools)

### capsa init

The command that sets up capsa on a host: the home's env file, a database, the console's login, two tokens shown once, an import and a client's entry. `--docker` starts the [compose file](#compose-file)'s services; `--database URL` prepares an existing PostgreSQL instance.

Links: [the README](../README.md#get-capsa), [the CLI reference](../README.md#cli-reference)

### chunk

A piece of a concept's body, small enough to embed — 700–1400 bytes of Markdown by default. The searches rank chunks: a chunk's words are in the word search's index from its write, and its vector is made by the [embeddings model](#embeddings-model).

Links: [docs/design.md](design.md#chunking), [the README](../README.md#how-a-search-answers)

### compose file

The file that starts capsa and its one PostgreSQL 17 instance with pgvector and pg_textsearch together: `docker compose up -d` runs both, and the data is the instance's named volume.

Links: [the README](../README.md#get-capsa), [docs/hardening.md](hardening.md)

### concept

A Markdown file with YAML frontmatter and a body; only `type` is required. It is the unit an agent reads whole with `memory_get`, writes under a version check, and searches by chunks and links.

Links: [the README](../README.md#a-concept), [docs/mcp.md](mcp.md)

### consolidation

Removed from capsa: no worker of capsa's consolidates or rewrites behind an LLM endpoint — an agent stores while the session lives, with its own tools. The `consolidate` tool group is refused as removed.

Links: [docs/design.md](design.md#1-goals-and-non-goals), [docs/mcp.md](mcp.md#3-the-catalog)

### corpus

A measurement set: the documents and the questions a benchmark asks, private or public. It enters the product as a [bundle](#bundle) under a slug: `capsa eval run --corpus DIR --questions SET.json` imports the corpus and asks its questions.

Links: [the README](../README.md#quality-and-cost), [docs/benchmark.md](benchmark.md)

### cursor

An opaque key a page returns, naming the last row the page kept; send it back for the next page. The change feed's cursor is the audit log's row id — `0` is the beginning, absent a baseline at the head.

Links: [docs/mcp.md §5](mcp.md#5-pagination), [the README](../README.md#mcp-tools)

### Document

A concept `type: Document` whose text was read from a file — by a reader of its format, never a model — and whose file, the source, is kept in the store under its SHA-256. The source travels with an export, and the console's reader opens it.

Links: [docs/files.md](files.md), [the README](../README.md#an-http-api-for-automations)

### embeddings model

The model that makes a chunk's vector. A vector's identity is the model, the [recipe](#recipe-v1-v2) and the [width](#width); the model is recorded on each chunk, so a vector another known model made is never ranked — it stays pending until `capsa index` makes it again.

Links: [the README](../README.md#embeddings), [docs/design.md](design.md#4-embedding-model)

### env file

The file in the home — `~/.config/capsa` by default — that holds every `CAPSA_*` setting; capsa reads it at start, and `ENV_FILE` names another. `capsa config export` carries it to another machine, where `capsa config check` asks it.

Links: [the README](../README.md#configuration), [.env.example](../.env.example)

### episode

Removed from capsa: the episode log — a queue of notes an agent appended for a later pass — is gone, and an agent stores while the session lives.

Links: [the CHANGELOG](../CHANGELOG.md), [docs/design.md](design.md#1-goals-and-non-goals)

### frontmatter

The YAML block between the two `---` lines at the top of a concept's file: `type` (the one required key), `title`, `description`, `status`, tags, and capsa's `x-capsa-*` keys. Unknown keys are kept as written.

Links: [the README](../README.md#a-concept), [the okf package](../okf/)

### home

The database `CAPSA_DATABASE_URL` names: the home holds the installation, and each database `CAPSA_DATABASES` names holds content beside it. `capsa init` also calls the settings directory it makes on the host the home.

Links: [the README](../README.md#configuration)

### hybrid

The default search mode: the [vector search](#vector-search) and the [word search](#word-search-bm25) run at once under the same filter, and a chunk's score is its reciprocal-rank share — `1 / (60 + rank)` summed over the legs that found it.

Links: [the README](../README.md#how-a-search-answers), [docs/design.md](design.md#3-retrieval-pipeline)

### inbox

Removed from capsa with the consolidate group its tool belonged to: what has no place yet is a concept with `status: draft`, found from its write and tidied later.

Links: [the README](../README.md#tasks-and-where-memory-goes), [docs/mcp.md](mcp.md#3-the-catalog)

### instance

A PostgreSQL server — the one `CAPSA_DATABASE_URL` reaches: the [home](#home) database and every [base](#base)'s database of its own (`CAPSA_DATABASE_PER_BASE`) live in it.

Links: [the README](../README.md#configuration), [docs/postgresql.md §4](postgresql.md#a-base-in-a-database-of-its-own)

### lease

A claim on a [task](#task): `task_claim` sets it in one guarded request, and exactly one of concurrent callers wins. While the lease is live, no write path changes the task but its holder's; `CAPSA_TASK_LEASE_SECONDS` (900 by default) is its length, and the server's clock decides when it has run out.

Links: [docs/tasks.md](tasks.md#the-lease), [docs/postgresql.md](postgresql.md#9-the-tasks-and-their-leases)

### ledger

The schema's ledger: the migrations the binary carries, applied at every start. Each migration runs in a transaction of its own and writes its row in the same transaction; an applied migration whose file changed is refused, never dropped.

Links: [docs/postgresql.md §3](postgresql.md#3-the-ledger)

### near edge

A link made from the stored vectors, by no model: from a concept to one of the three concepts of its bundle nearest to it by the vectors of its chunks. `memory_get` answers them when asked (`near: true`), or says `near_pending: true` while they are not made.

Links: [docs/design.md](design.md#near-edges), [the README](../README.md#mcp-tools)

### OKF

Open Knowledge Format: a bundle — a knowledge base, in the spec's own word — is a directory of OKF Markdown: typed concepts with YAML frontmatter and links. capsa implements the consumer side of the spec (OKF v0.3) in the `okf` package, and its linter checks a bundle's conformance.

Links: [the README](../README.md#why-capsa), [the okf package](../okf/)

### plugin

A feature the process can run without: compiled in, named by a lower-case id, keyed by its tool group, and on or off by `CAPSA_PLUGINS` or by the console's stored word. Off, its tools are unknown, its routes answer 404 and its screen leaves the rail; its data stays. The first is Tasks.

Links: [docs/plugins.md](plugins.md), [the README](../README.md#plugins)

### recipe (v1, v2, v3)

What text a chunk is embedded as: `v2`, the default, is the concept's title before the chunk's text; `v1` is the section's breadcrumb and the chunk's text; `v3` is the concept's description between the title and the chunk's text. A switch makes every vector again at the next index pass.

Links: [the README](../README.md#configuration), [docs/benchmark.md](benchmark.md)

### reranker

An optional cross-encoder, off by default, behind `CAPSA_RERANK_BASE_URL`: it re-orders the best chunk of each of the first twenty concepts in the answers of the modes it is on for. A failure falls back to the search's own order.

Links: [the README](../README.md#reranking-optional), [docs/design.md](design.md#3-retrieval-pipeline)

### scope (read, write, admin)

What a token may do. A read token sees the read tools; `write` does not imply `read`; adding or changing a `verified` event takes the `admin` scope. What a token sees in `tools/list` is the configured groups met with its scopes.

Links: [docs/mcp.md](mcp.md#3-the-catalog), [the README](../README.md#mcp-tools)

### status (draft, stable, deprecated)

The OKF lifecycle field of a concept. Absent means `stable`; `draft` and `stable` are current knowledge and are searched; `deprecated` is kept for links and history. A task's lifecycle lives in the same field, outside these three values, so tasks are not current knowledge.

Links: [the README](../README.md#a-concept), [docs/tasks.md](tasks.md#1-the-model)

### task

A concept of `type: Task`: a unit of work an agent claims with a [lease](#lease), does and closes. Its lifecycle is in the OKF `status` field, its dependencies in `x-capsa-depends-on` and its addressee, where it has one, in `x-capsa-assign` — the login of an account of the installation, as its accounts are named. `memory_search` and the default `memory_list` leave tasks out, and `task_list` shows them.

Links: [docs/tasks.md](tasks.md), [the README](../README.md#tasks-and-where-memory-goes)

### token

A bearer token (`sk-capsa-…`) an agent connects with: it carries the scopes and, optionally, the bases it may read, and its secret is shown once. A token has no export.

Links: [the README](../README.md#get-it), [SECURITY.md](../SECURITY.md)

### trust tier

Comes from the current `verified` events: a `human:` verifier makes `human-reviewed`, anything else `machine-confirmed`, and adding or changing one takes the `admin` scope.

Links: [the README](../README.md#a-concept), [SECURITY.md](../SECURITY.md#the-audit-log-the-change-feed-and-the-trust-tier)

### type

The one required frontmatter key: what the concept is, as `type: Service` is. `type: Task` carries a meaning of its own — the task model; unknown types are kept as written.

Links: [the README](../README.md#a-concept), [docs/tasks.md](tasks.md#1-the-model)

### vector search

The search by meaning, `mode: "vector"`: the query is embedded and searched over the chunks' vectors, and only a chunk whose vector the configured embeddings model made is ranked. It needs an embeddings endpoint; without one, or when it fails, the word search answers and the answer says why in `fallback_reason`.

Links: [the README](../README.md#how-a-search-answers), [docs/design.md](design.md#3-retrieval-pipeline)

### width

The number of dimensions of the model's vectors (`CAPSA_EMBEDDINGS_DIM`, 1024 by default, from 64 to 4000): what the provider is asked for and the width the vectors are stored at. capsa refuses to start on a database that holds vectors of another width.

Links: [the README](../README.md#configuration), [docs/postgresql.md](postgresql.md#5-the-searches)

### word search (BM25)

The search by words, `mode: "word"` — the answer names it `fts` — and always on: the query's words are matched whole on the BM25 index pg_textsearch keeps over every chunk, no stemming, no prefix. A question in one language does not find an answer written in another.

Links: [the README](../README.md#how-a-search-answers), [docs/benchmark.md](benchmark.md)
