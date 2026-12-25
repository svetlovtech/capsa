# capsa beside mem0, Zep and Basic Memory

Each product is written as its own documents state it. Every fact was read on **2026-12-12**, from the page its link
names (the sources are at the end). What a product's documents did not give is written as not found. A cell holds for
the release named under the table and for that day. A quotation keeps the words of its page.

## What each product is

| A person asks | capsa | mem0 | Zep | Basic Memory |
|---|---|---|---|---|
| **What is stored** | OKF Markdown bundles — typed concepts with YAML frontmatter and links — in one PostgreSQL instance: by default a base made from now on in a database of its own beside the home database, and a base made before in the home database until `capsa migrate-bases` moves it. `capsa export` gives the concept files back, byte for byte. Two files are not among them: `index.md` is made again from the bundle's record, without prose an imported one may have had, and `log.md` is not written. The data's protection is the host's, with the recipes in [docs/hardening.md](hardening.md) ([Why capsa](../README.md#why-capsa)). | Memories in a vector store and a history store: as a library, «Local Qdrant» and «SQLite»; as the self-hosted server, «Postgres + pgvector» ([overview][m2]). | A Context Graph: «The Context Lake manages millions of Context Graphs on Konig, Zep's graph database service» ([Zep vs Graphiti][z2]). | «Markdown files that both you and your AI can read, write, and search» — «Just files plus a local SQLite index»; the semantic index «works on both SQLite (local) and Postgres (cloud)» ([README][b1], [semantic search][b3]). |
| **Who turns a conversation into memory** | The agent, with its own tools and its own tokens. No model stands between a note and its store; capsa records the decision ([Why capsa](../README.md#why-capsa)). | A model's call: «Mem0 requires an LLM to function», and the extraction is «one LLM call, no UPDATE/DELETE» ([README][m1]). | A model's call: Zep «uses Graphiti inside a managed system for extraction and retrieval» and adds «proprietary extraction LLMs» ([Zep vs Graphiti][z2]). Over MCP, a skill «tells the assistant when to search memory, when to save preferences, corrections, procedures, and decisions» ([Context MCP Server][z4]). | The agent: «Ask the LLM to capture it», and «A Markdown file appears in your project directory in real time»; `bm_write` «creates notes» and `bm_edit` «updates existing notes» ([README][b1]). |
| **What a search costs** | One embeddings call and a sort. No model is on the path ([Why capsa](../README.md#why-capsa)). | An embedding model — `text-embedding-3-small` from OpenAI by default; retrieval is «semantic, BM25 keyword, and entity matching scored in parallel and fused»; the reranker is «Disabled until configured» ([README][m1], [overview][m2]). | «Managed graph search and Context Block assembly»; the page names «proprietary extraction LLMs, reranker, and embedding models» among what Zep adds to Graphiti, and the guide to retrieval says «Select a reranker» ([Zep vs Graphiti][z2], [Retrieving context][z11]). Whether a model is asked at a search: not found in its documents on 2026-12-12. | An embedding by FastEmbed, the default provider and «(local)», under «Hybrid full-text + vector ranking»; «Optional search reranking» by a cross-encoder, «disabled by default» ([README][b1], [semantic search][b3]). |
| **How many things to run** | One binary and one instance: `docker compose up -d` runs both ([Why capsa](../README.md#why-capsa)). | Three ways: the library (`pip install mem0ai`), the self-hosted server («A Docker stack with a dashboard, per-user API keys, and a request audit log»), the platform ([README][m1], [overview][m2]). | Zep Cloud is «Our hosted solution»; BYOC: «Zep runs in your own cloud infrastructure»; Zep Community Edition «is deprecated and no longer supported» ([FAQ][z1]). The framework that «powers Zep Cloud», Graphiti: «You supply the graph database, LLM, and embedder, and you build the service around it» ([FAQ][z1], [Graphiti][z5]). | One install, `uv tool install basic-memory`: «Just files plus a local SQLite index. No servers required.» The cloud is «optional» ([README][b1]). |
| **How an agent reaches it** | Over the Model Context Protocol: Streamable HTTP at `/mcp`, or stdio through `capsa mcp` ([What capsa is](../README.md#what-capsa-is), [the contract](mcp.md)). | The library for Python (`pip install mem0ai`) and for Node (`npm install mem0ai`), a CLI, and an MCP server that «is hosted by Mem0» and needs a platform account ([README][m1], [Mem0 MCP][m4]). | «MCP or the Zep SDKs»: the Context MCP Server at `https://api.getzep.com/mcp`, whose tools «read and write each user's graph in the selected project»; the SDKs are for Python, TypeScript and Go ([README][z6], [Context MCP Server][z4]). | MCP: its table of clients gives the transport «stdio/https», and «Every tool is tagged with behavior hints» ([README][b1]). |
| **How a user leaves** | `capsa export`: the concept files, byte for byte. `index.md` is made again from the bundle's record — prose an imported one may have had is not kept — and `log.md` is not written ([Why capsa](../README.md#why-capsa)). | An export job of the platform: «a structured memory export using a customizable Pydantic schema and filters» ([Create Memory Export][m5]). For the open-source library: not found in its documents on 2026-12-12. | Not found in its documents on 2026-12-12: the reference of the graph's SDK lists its pages, and none is an export ([Graph][z7]); the index of the documents has «Exports» under Agent Skills alone ([the index][z3]). | The files are the store: «Export to local Markdown any time — same files, same format, same wikilinks» ([README][b1]). |
| **The licence** | Apache-2.0 ([LICENSE](../LICENSE)). | «Apache 2.0» ([README][m1], [the licence file][m3]). | Zep Cloud: no licence named in its documents on 2026-12-12; the FAQ calls it «Our hosted solution». The framework that «powers Zep Cloud», Graphiti, is Apache-2.0 ([FAQ][z1], [the licence file][z8]). | «License: AGPL v3»; the licence file is the «GNU AFFERO GENERAL PUBLIC LICENSE», «Version 3» ([README][b1], [the licence file][b2]). |
| **What is measured of retrieval, and by whom** | Its authors, through the product: «The corpus and its questions are not published, and nobody outside has reproduced these figures» ([the benchmark](benchmark.md)). | Its authors, of the managed platform: its scores «reflect Mem0's managed platform, which includes proprietary optimizations not available in the open-source SDK». The evaluation framework is open-sourced ([README][m1], [memory-benchmarks][m9]). | Its authors: the paper «Zep: A Temporal Knowledge Graph Architecture» ([Graphiti][z5]) and «Zep Research Publications» ([benchmarks][z10]). No figure of it is written here. | Its authors: a suite in its repository, «for comparing Basic Memory against competitor memory systems», on LoCoMo, with `mem0-local` and `zep-reference` among its providers ([benchmarks][b5]). No figure of it is written here. |

## The releases read

| Product | The release, and its day | Where |
|---|---|---|
| capsa | The documents of `main` on the day | this repository |
| mem0 | PyPI `mem0ai` 2.2.1 and the Node SDK v3.3.1, both on 2026-09-25 | [PyPI][m6], [the release][m7] |
| Zep | Version v4 of the documents; PyPI `zep-cloud` 4.2.0, uploaded on 2026-11-24 | [PyPI][z9], [the index of the documents][z3] |
| Basic Memory | v1.1.0, published on 2026-12-06 | [PyPI][b6], [the release][b4] |

## Measured on one harness

| What is measured | Where it stands |
|---|---|
| Retrieval of capsa, mem0, Zep and Basic Memory on one harness | No retrieval figure of these products stands on one harness. capsa's own are in [the benchmark](benchmark.md), measured by its authors. |

A figure enters that table when one run has measured every product it names:

- **One corpus.** The same questions ask the same documents, and the gold answer of each question is the same for each product.
- **One scorer.** The same recall and the same rank measure every answer, and the scorer is told which chunk of a concept counts as found.
- **Each product's default.** The model, the store and the settings are the ones its documents name that day, and they are written beside the figure with the day.

A figure of another's benchmark stays where it was measured: its corpus, its judge and its settings are its own.

## What capsa leaves out

In capsa's own words, each with the page that says why:

- Not a service for many: one person or a small team and their agents, not a store for tenants ([docs/design.md](design.md)).
- Not a reader of its own: a file is stored as written and its text is read by a reader of its format, never a model; a scan or a picture is stored and not read, and the operator's OCR writes its text ([Why capsa](../README.md#why-capsa), [docs/files.md](files.md)).
- No TLS of its own, and no rate limiting of the routes but the console's login: the reverse proxy in front of capsa does both ([docs/hardening.md](hardening.md)).
- No restored versions: `memory_get` reads a version and a write stores what was read ([docs/mcp.md](mcp.md)).
- The database's volume and its backups are the host's to protect ([docs/hardening.md](hardening.md)).

The way from Basic Memory to capsa is in the README: [From Basic Memory](../README.md#from-basic-memory).

Another product is described by what its own page says and by nothing else. No count of stars or of downloads, no growth curve and no price is on this page.

## Sources

**mem0**

- [m1]: the README of `mem0ai/mem0` — the algorithm, the LLM and the embeddings by default, the library, the server and the platform, the MCP, the licence.
- [m2]: the overview of the open-source project — the components by default, as a library and as a server.
- [m4]: Mem0 MCP — the server hosted by Mem0, for a platform account.
- [m5]: Create Memory Export — the export job of the platform.
- [m9]: the evaluation framework, open-sourced.
- [m3], [m6], [m7]: the licence file, PyPI and the release.

**Zep**

- [z2]: Zep vs Graphiti — the graph database, the extraction, the retrieval, the deployment.
- [z1]: the FAQ — Zep Cloud, Zep Community Edition, Graphiti, BYOC.
- [z4]: the Context MCP Server and the Zep Context skill.
- [z11]: Retrieving context — what a retrieval call answers.
- [z5]: the README of `getzep/graphiti` — what Graphiti is, what it needs, the paper.
- [z6]: the README of `getzep/zep` — examples and integrations, the SDKs.
- [z7]: the reference of the graph's SDK.
- [z3], [z8], [z9], [z10]: the index of the documents, the licence file of Graphiti, PyPI and the publications.

**Basic Memory**

- [b1]: the README of `basicmachines-co/basic-memory` — the files, the search, MCP, the export, the licence.
- [b3]: semantic search — the embedding providers and the default.
- [b5]: the benchmarks — what is measured, and by which providers.
- [b2], [b4], [b6]: the licence file, the release, PyPI.

[m1]: https://github.com/mem0ai/mem0/blob/main/README.md
[m2]: https://docs.mem0.ai/open-source/overview
[m3]: https://github.com/mem0ai/mem0/blob/main/LICENSE
[m4]: https://docs.mem0.ai/platform/mem0-mcp
[m5]: https://docs.mem0.ai/api-reference/memory/create-memory-export
[m6]: https://pypi.org/project/mem0ai/
[m7]: https://github.com/mem0ai/mem0/releases/tag/ts-v3.3.1
[m9]: https://github.com/mem0ai/memory-benchmarks

[z1]: https://help.getzep.com/v4/docs/resources/faq
[z2]: https://help.getzep.com/v4/zep-vs-graphiti
[z3]: https://help.getzep.com/llms.txt
[z4]: https://help.getzep.com/v4/docs/integrations/context-mcp-server
[z5]: https://github.com/getzep/graphiti
[z6]: https://github.com/getzep/zep
[z7]: https://help.getzep.com/v4/sdk-reference/graph/llms.txt
[z8]: https://github.com/getzep/graphiti/blob/main/LICENSE
[z9]: https://pypi.org/project/zep-cloud/
[z10]: https://github.com/getzep/zep/tree/main/benchmarks
[z11]: https://help.getzep.com/v4/retrieving-context

[b1]: https://github.com/basicmachines-co/basic-memory/blob/main/README.md
[b2]: https://github.com/basicmachines-co/basic-memory/blob/main/LICENSE
[b3]: https://github.com/basicmachines-co/basic-memory/blob/main/docs/semantic-search.md
[b4]: https://github.com/basicmachines-co/basic-memory/releases/tag/v1.1.0
[b5]: https://github.com/basicmachines-co/basic-memory/tree/main/benchmarks
[b6]: https://pypi.org/project/basic-memory/
