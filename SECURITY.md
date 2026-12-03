# Security policy

## Supported versions

| Version | Supported |
| ------- | --------- |
| the latest minor line (0.1.x on 2026-12-03) | yes |
| older | no |

Security fixes land on `main` and in the next patch release. There are no backport branches.

## Reporting a vulnerability

Use GitHub Private Vulnerability Reporting — it is enabled on this repository: **Security tab → Report a vulnerability**, or [github.com/svetlovtech/capsa/security/advisories/new](https://github.com/svetlovtech/capsa/security/advisories/new) directly. Do not open a public issue.

You will get an acknowledgement within a few days. If a fix is warranted, it ships in a patch release and the reporter is credited in the release notes unless they prefer otherwise. Please give the maintainers reasonable time to fix the issue before disclosing it.

## What capsa protects, and what it does not

capsa can seal **content at rest**. It is optional and off by default: a run without a content key stores plaintext, and that is a supported mode — nothing in it is a misconfiguration. What follows is the threat sealing answers, for those who choose it. The threat it is built for is a database or host compromise: a dump of the database, a stolen disk, a backup that leaks, a cloud account with read access to the tables. Against that, an attacker sees the structure of the knowledge base — paths, types, tags, statuses, who wrote what and when — but not the text of a concept, a chunk, an episode or a search query.

What is **not** protected:

- **The capsa process.** It holds the key and works with plaintext in memory. Anyone who can run code as the capsa user, attach a debugger, or read the process environment (`/proc/<pid>/environ` when the key comes from `CAPSA_CONTENT_KEY`) has the key. This is why `CAPSA_CONTENT_KEY_FILE` is preferred: a path is not spread into child processes, and a file carries permissions an environment cannot.
- **The embeddings provider — and the reranker, when one is configured.** A vector cannot be computed over ciphertext. Every chunk text and every query text is sent, in plaintext, to `CAPSA_EMBEDDINGS_BASE_URL` — OpenRouter, OpenAI or whichever endpoint is configured; with `CAPSA_RERANK_BASE_URL` set, the query and the top candidate texts also go to the rerank provider. A local endpoint (Ollama, TEI, vLLM) keeps that text on your host; a hosted one does not. The database never sees it in plaintext; the providers do.
- **Anyone with a valid token.** A token with the `read` scope reads plaintext through MCP; a token with `admin` reads plaintext through the admin API. Tokens are the access control; sealing is not.
- **Metadata.** See the list below: paths, types, tags, statuses, bundle titles and descriptions, token names, audit entries, query-log aggregates and the vectors themselves are stored in the clear. A concept path such as `incidents/2026-04-churn` says a lot on its own.
- **Transport.** capsa speaks plain HTTP and listens on loopback by default. It has no TLS. Expose it only behind a TLS reverse proxy, or keep it on loopback; a bearer token in a header is in the clear without TLS.
- **The vectors.** Embeddings are stored plaintext (`halfvec(1024)`). They are a function of the chunk text, and not a one-way one. They answer a similarity test against any content you can name — embed a guess, and the nearest chunks say what the memory holds about it — and *embedding inversion* reconstructs part of a chunk's text from its vector, the more the shorter the text, when the attacker has the embedding model; for open-weight models such as `bge-m3` and Qwen3-Embedding everyone has it. Sealing protects the stored text, not what a chunk means.
- **`content_hash`.** A SHA-256 of the whole file, stored plaintext so unchanged content is a no-op on re-import. It cannot be reversed, but it confirms a guess: if you have a candidate text, you can tell whether it is what a row holds.

## The exact list of sealed and plaintext columns

Sealed (AES-256-GCM, `enc1:<key-id>:<base64>` in the column):

| Table | Column | Bound to (AAD) |
| ----- | ------ | -------------- |
| `memory_concepts` | `title`, `description`, `body`, `content` | bundle id, path, column name |
| `memory_concepts` | `frontmatter` (jsonb; the sealed form is a JSON string) | bundle id, path, column name |
| `memory_concept_versions` | `content` | concept id, version, column name |
| `memory_chunks` | `heading`, `text` | concept id, ord, column name |
| `memory_episodes` | `content` | bundle id only |
| `memory_query_log` | `query` | table only |

Plaintext, by design (the filters, listings and joins need them):

| Table | Columns | Why |
| ----- | ------- | --- |
| `memory_bundles` | `slug`, `title`, `description`, `okf_version`, `settings`, `created_at`, `updated_at` | a bundle is addressed by its slug; its title is the listing |
| `memory_concepts` | `id`, `bundle_id`, `path`, `type`, `tags`, `status`, `stale_after`, `stale_malformed`, `superseded_by`, `trust_tier`, `content_hash`, `version`, `created_by`, timestamps | search filters, listings, version detection |
| `memory_concept_versions` | `version`, `content_hash`, `actor`, `created_at` | history |
| `memory_chunks` | `id`, `concept_id`, `ord`, `embedding` (vector), `tsv` (NULL when sealed) | ranking and joins |
| `memory_edges` | `bundle_id`, `src_id`, `dst_id`, `kind` | navigation |
| `memory_episodes` | `actor`, `happened_at`, `consolidated_at` | listing |
| `memory_tokens` | `name`, `token_hash` (hex SHA-256 of the plaintext), `prefix` (the first 12 characters of the plaintext), `scopes`, `bundle_ids`, timestamps | authentication and display |
| `memory_audit_log` | `token_id`, `actor`, `action`, `bundle_id`, `path`, `detail`, `created_at` | the audit trail. A task transition's `detail` carries the lease holder, the version and `lease_until`: identifiers and times, never a title, a reason or a body |
| `memory_query_log` | `token_id`, `tool`, `bundle_id`, `mode`, `latency_ms`, `results`, `top_score`, `created_at` | "do the agents use it?" |
| `memory_task_leases` | `concept_id`, `token_id`, `holder`, `claimed_at`, `lease_until` — the whole table | who holds a claimed task and until when; it holds no content, so there is nothing to seal |

Known limits of the binding: episodes and query-log rows are bound to their bundle and to their table, not to their row — the database assigns their ids at insert — so a sealed episode can be moved to another row of the same bundle without failing the open. Concepts, versions and chunks are bound to their row and column: a ciphertext copied elsewhere does not open.

The `tsv` column deserves a note: with no key it is a full-text index of every chunk (it stores the words as lexemes, which is content); with a key the store writes NULL, which is why full-text search is off when content is sealed.

## Tokens

- A token is `mem_` followed by 32 base64url characters of `crypto/rand`. It is shown once, at creation (`capsa token create` or `POST /api/admin/tokens`), and never again: the database stores its hex SHA-256 (`token_hash`) and the first 12 characters (`prefix`, to recognise a token in a listing). `TokenHash` is never serialized by any API.
- Scopes: `read`, `write`, `skills`, `admin`. `read` is the readers (`memory_search`, `memory_get`, `memory_list`, `skill_list`, `skill_get`, and the report of `okf_lint`); `write` is the writers (`memory_put`, `memory_remember`, `memory_deprecate`, `memory_edit`, the task tools, and `okf_lint` with `fix: "apply"`); `skills` writes concepts of `type: Skill` (`skill_put`, `skill_deprecate`) — `write` does not imply it and neither does `admin`, and `skills` alone writes nothing else; `admin` is every `/api/admin` route. An agent must not be able to rewrite the skills it runs under, which is why that scope stands apart: `service.PutConcept` refuses a Skill from a token without `skills`, whatever path the write takes. A token with no scope given gets `read`. Scope names are validated; an unknown scope is refused.
- Bundle restriction: `--bundles a,b` (CLI) or `"bundles": ["a","b"]` (API) limits the token to those bundles; the restriction is resolved to bundle ids at creation. An unrestricted token (empty list) may touch every bundle. The restriction holds in every search mode and on every MCP read and write: a foreign bundle answers 404 on a read, exactly like an unknown one (so the difference does not reveal that it exists), and 403 on a write. A restricted token cannot create a bundle through MCP (`memory_put`, `memory_remember`): its list, by definition, holds existing ones. On the admin API the code (`internal/api/admin.go`) draws the line between *its bundles* and *the whole installation*:
  - **Its bundles:** `GET /api/admin/bundles` lists only the bundles of the restriction; their concepts, episodes, a concept written back, a bundle deleted, and `GET /api/admin/search` (with the admin token as the caller, so the restriction holds whether or not the request names a bundle) all work inside them. A bundle outside the list reads as 404 and refuses a write with 403.
  - **The whole installation — 403:** `GET /api/admin/status`, `/stats`, `/queries`, `/audit`, `/tokens` (listing, creating, revoking), and `POST /api/admin/bundles`. These answer "this admin token is restricted to specific bundles; statistics, logs, tokens and bundle creation need an unrestricted admin token".

  So a restricted admin token never sees another bundle's slug, title or description, and never the audit or query logs. Give the `admin` scope only where that separation is acceptable; give an *unrestricted* admin token only where the whole installation may be read.
- Revocation: `capsa token revoke --name X` or `DELETE /api/admin/tokens/{id}` sets `revoked_at`; a revoked token answers 403 from then on. Revoking twice is not an error. There is no expiry — revoke tokens you no longer need.
- The MCP endpoint (`/mcp`, protocol revision 2026-07-28, stateless) accepts any valid token at the gate; each tool then checks its own scope (`internal/mcp`, `require`) and answers an `isError` result naming the scope it lacks (`this token (name) has no "write" scope`). A token's `tools/list` holds only the tools its scopes allow and the configured groups enable (`CAPSA_TOOLS`): a tool the scopes leave out is refused by name with the scope it needs, and a tool of a disabled group is an unknown tool. `write` does not imply `read` on the listing. A browser request with a foreign `Origin` is answered 403. The admin API checks `admin` at the gate (403 otherwise); its task, skill and lint routes are audited as `admin:<token name>`, and a Skill written through them needs the `skills` scope like any other write of one. A missing `Authorization` header is 401; an unknown or revoked token is 403; a token store that fails is 503, not "invalid token".
- **`capsa mcp` (stdio) acts as one token, read from `CAPSA_TOKEN`**: a stdio server has no request to carry a bearer, so it never has more rights than that token grants, and it refuses to start without one (exit 2). An environment variable is spread into every child process the client launches and can be read from the process's environment — the reason `CAPSA_CONTENT_KEY_FILE` is preferred over `CAPSA_CONTENT_KEY` applies here too: give a stdio server the least token that suffices, never the admin token, and never one with `skills` unless the client must change skills.
- **No answer is pushed, and none is larger than the byte budget.** The server sends no notification of its own and exposes no MCP resources ([docs/mcp.md](docs/mcp.md) §6a says why each was evaluated and left); an agent learns what it needs by asking. `CAPSA_MCP_MAX_RESULT_BYTES` bounds every answer as JSON, so a tool cannot be made to flood a context.
- **There is no default token and no bootstrap token.** A fresh database has none, and the only way to mint the first one is the CLI against the database (`capsa token create --name admin --scopes admin`), which is why the database credentials are the real root of the system: protect them accordingly.
- Token names are unique, 1–100 characters, and shown in logs and in the audit log. Name tokens after their owner (`agent`, `bob-laptop`).

## Operational guidance

- **Key first, then store — or no key at all.** Without a key the content is stored as plaintext, by design. To seal: generate with `capsa keygen`, keep it in a password manager, point `CAPSA_CONTENT_KEY_FILE` at a `chmod 600` file, and only then import what must be sealed. Rows written before the key existed stay plaintext until `capsa encrypt` rewrites them; the server logs how many are left at every start.
- **To turn encryption off, decrypt first and remove the key second.** Encryption is the presence of the key: while one is configured, a row written after `capsa decrypt --yes` is sealed again. So the order is `capsa decrypt --yes` (its answer's `next` field says the rest), then remove `CAPSA_CONTENT_KEY` and `CAPSA_CONTENT_KEY_FILE`, then restart. The other order leaves sealed rows and a server that refuses to start — `N content values are sealed but no content key is configured`; the way back is the key, once, and the decrypt. Plaintext from then on has the exposure of this section's "not protected" list: anyone with the database has the content.
- **A lost key is a lost database.** There is no escrow and no recovery. Back up the key with the same care as the database — separately from it.
- **Backups:** `pg_dump` of a sealed database is still sealed; a dump of a plaintext one is not. `capsa decrypt --yes` puts plaintext back into every row — use it only as a rollback or as the step before a key change, and re-encrypt (or destroy the dump) afterwards. `capsa export --slug X --dir D` writes a bundle as plaintext markdown (files `0600`, directories `0750`): treat the directory as you treat the content key file.
- **Key rotation:** `capsa decrypt --yes` with the old key, then `capsa encrypt --yes` with the new one. Both are mass rewrites; run them when agents are idle (the rewrite locks every row with `FOR UPDATE` and gives up after 30 s if a connection holds them). Between the two commands the content is plaintext in the database: rotate when nothing else runs, and destroy any dump taken in between.
- **Loopback by default.** `CAPSA_HTTP_ADDR` is `127.0.0.1:8116`. Bind another address only behind TLS.
- **The server refuses a wrong key at startup** (`proveKey` opens one sealed value of every table) and refuses sealed content with no key. It does not refuse a key with plaintext content: it warns with the count.
- **Limits:** JSON bodies are capped at 4 MiB, an episode at 64 KiB, a concept path at 500 characters, a bundle slug at 100 (`[a-z0-9_-]`). There is no rate limiting: put it in the reverse proxy if the endpoint is reachable by others.

## What capsa logs

Log lines carry identifiers — bundle slugs, concept paths, token names, the key id (8 hex characters of the key's fingerprint, safe to show) — and counts. They never carry content, query text, token plaintexts or the key. The query log stores the text of every search (sealed like the rest); the audit log stores who did what to which path, with the content hash and version as detail.

## Scope of this policy

Encryption (AES-256-GCM), token generation (`crypto/rand`), path handling (`os.Root` on import and export; symlinks skipped), and the bearer gate are in scope. The embedding provider's handling of your text is not — read its terms, or use a local endpoint.
