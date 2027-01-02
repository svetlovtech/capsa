# Security policy

## Supported versions

| Version | Supported |
|---|---|
| the latest release line | yes |
| older | no |

Security fixes land on `main` and in the next patch release. There are no
backport branches.

## Reporting a vulnerability

Use GitHub Private Vulnerability Reporting — it is enabled on this repository:
**Security tab → Report a vulnerability**, or
[github.com/svetlovtech/capsa/security/advisories/new](https://github.com/svetlovtech/capsa/security/advisories/new).
Do not open a public issue. You will get an acknowledgement within a few days; a
fix ships in a patch release, and the reporter is credited in the release notes
unless they prefer otherwise. Please give the maintainers reasonable time to fix
the issue before disclosing it.

## What capsa protects, and what it does not

capsa keeps its knowledge in one PostgreSQL instance — the concepts, their chunks and
vectors, the tokens' hashes and the two logs are the instance's
data — and anyone who can reach the instance as capsa's role reads everything, so its
protection is the instance's and its host's. What the instance's port answers is
`pg_hba.conf`'s: a password, or `trust` on a host whose local users are trusted already
([`docker-compose.yml`](docker-compose.yml) publishes the port
on loopback only), so the boundary is the network and the connection string:

| Where | How the data is protected |
|---|---|
| The database's port | On loopback or on a private network with capsa, never exposed. Where the address names a host that is neither loopback, a private address nor a single-label name, the configuration refuses it without a verified transport: `sslmode=verify-full` in `CAPSA_DATABASE_URL`, or `verify-ca` over a private CA. |
| The database's storage | The database's own — fsync on, `capsa doctor` warns when it is off — on an encrypted volume, read by the host's own users alone. |
| Backups | A file by `capsa backup`, or a dump by `pg_dump`: the whole store — the home, the content databases and every base's database the registry names —, as sensitive as the database itself. `capsa backup` writes its file with mode `0600` — on Windows, where a mode is the read-only attribute alone, the folder's access list is its protection; keep it as the database's own disk is kept. |
| A key that slips into a bundle | A warning: the linter names a line that looks like a secret (`CAPSA-W007`, [docs/lint.md](docs/lint.md)) and `capsa import` refuses the directory before anything is written unless `--allow-secrets` is given. |

[docs/hardening.md](docs/hardening.md) has each recipe, run as written.

What is **not** protected:

| Threat | What it means | What to do |
|---|---|---|
| The capsa process | It holds the knowledge in memory and the database's connection string in its environment. Anyone who can run code as the capsa user, attach a debugger or read `/proc/<pid>/environ` reads the knowledge and reaches the database as capsa. The one child process the server starts itself is the program that reads a PDF's text (`CAPSA_TEXT_PDF_COMMAND`, else `pdftotext` on the path): it inherits an allow-list of six names — `PATH`, `HOME`, `LANG`, `LC_ALL`, `LC_CTYPE` and `TMPDIR`, each only where set — and none of the server's other environment, so no database address, no provider's key and no administrator's password reaches it. In the all-in-one image (`ghcr.io/svetlovtech/capsa-standalone`) the server runs as an unprivileged user of the image's own, PostgreSQL as `postgres` by its image's own entrypoint, and the entrypoint alone as root, to start the two. | The host's isolation of that user. |
| The default embeddings model is hosted | Unset, `CAPSA_EMBEDDINGS_MODEL` is `perplexity/pplx-embed-v2-context-0.6b`, served through OpenRouter: every text of the bundle leaves the host for a third party. | The model's weights are open under MIT: run it on a host of one's own (`CAPSA_EMBEDDINGS_BASE_URL` to a local server, the same model's name) — nothing leaves the host, and the vectors are the hosted service's to a cosine of 0.997 at the median (2026-12-06). |
| The embeddings providers, and the reranker when one is configured | Every chunk text and every query text is sent as written to `CAPSA_EMBEDDINGS_BASE_URL` — and to `CAPSA_EMBEDDINGS_FALLBACK_URL` when the first fails in a way that can change. Under a model that takes pictures — the default does ([docs/files.md](docs/files.md) §5) — a picture's bytes are sent the same way: to the first endpoint, and to the fallback when it takes pictures too. With `CAPSA_RERANK_BASE_URL` set, the query and the best chunk of each candidate — of the word search, of the vector search, of the modes its switches leave on (`CAPSA_RERANK_WORDS`, `CAPSA_RERANK_VECTOR`) — also go to the rerank provider. capsa follows no redirect from either endpoint: a 3xx is a failure with its status, so the text goes where the operator's address says and nowhere else. No text of what a provider answers reaches a log line, an error or a tool answer: a reranker's score is a hit's score, a failure of the embeddings endpoint or of the reranker is named by its class alone, and an answer capsa cannot use by capsa's own verdict on it — which a number of the answer may name (an index given twice). The import's document (`embeddings.fallback`, the HTTP API's answer alike) names the fallback's host when it answered, and the server's start line names it wherever one is set — the host alone, never its key or its userinfo. | A local endpoint (Ollama, TEI, vLLM) keeps that text on the host. `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` sends OpenRouter's `provider.data_collection: deny` with every call, a picture's request as a text's — a request to the providers behind OpenRouter, not a guarantee: OpenRouter describes the flag as "use only providers which do not collect user data" and calls its own data-policy tags "not a definitive source of third party data policies" (its embeddings and provider-routing pages, read 2026-12-03). |
| The release check | `capsa serve` asks GitHub whether a newer release is out: one `GET` of `https://api.github.com/repos/svetlovtech/capsa/releases/latest` a minute after the start and then once every 24 hours, and when `POST /api/admin/update/check` is called, at most once a minute. No token and no body: the request carries its path, the headers GitHub's documentation asks for and a `User-Agent` of `capsa/<version>`, so GitHub sees the host's address as it does on any request and the version capsa says it is — no slug, no count, no setting. A failure is silence: the route answers `failed` with the class of the failure (`timeout`, `unreachable`, `status` or `shape`), never a message. | `CAPSA_UPDATE_CHECK=off` turns it off: nothing is asked, and the admin API's update routes answer `state: off`. |
| The search inside the database | The vector index and the BM25 index over the chunks' text are the database's own, made by PostgreSQL from the rows capsa writes — derived copies of every chunk's words and vectors, in the database. They widen nothing a token may see: the token's restriction by base stands in the SQL of every search. | They are protected as the database is; a dump carries them. The server is PostgreSQL, a program capsa neither links nor ships (its driver pgx is MIT, [docs/licenses/README.md](docs/licenses/README.md)), and its image is pulled by name by whoever runs it. |
| Anyone with a valid token | A token with `read` reads the knowledge through MCP; one with `admin` reads it through the admin API. | Tokens are the access control: the least scope, the least bases. A token made for an account is never above it, whatever it was made with (below, **a token follows its account**). |
| The structure | Paths, types, tags, statuses, bundle titles and descriptions, token names, audit entries, query-log aggregates and the vectors are stored as written; a concept path such as `incidents/2026-04-churn` says a lot on its own. | The database's protection. |
| Transport | capsa speaks plain HTTP, listens on loopback by default and has no TLS; a bearer token in a header can be read on the way without TLS. | Keep it on loopback, or behind a TLS reverse proxy. `capsa mcp` is a bridge: it sends `CAPSA_TOKEN` to the address `CAPSA_SERVER_URL` names — the two belong together: give the bridge an `https` address, or the loopback address of a tunnel. |
| The vectors | A vector is a function of the chunk text, and an attacker who has the data can read it back towards that text by running the same model (its name is in the bundle's settings) and searching for texts whose embeddings lie close to a stored one. Measured on other models: 92 % of 32-token inputs were recovered exactly from GTR-base embeddings (Morris et al., 2023), and 47.4 % of health-related instructions and 24.5 % of general ones of 60–80 characters from OpenAI's `text-embedding-3-small` (*How Much Do Modern Embeddings Reveal? Inversion Attacks on Commercial Embedding APIs*, BlackboxNLP 2026, arXiv 2611.05716 — English only). No published experiment covers `bge-m3`, Qwen3-Embedding or Russian, and capsa has measured none; capsa's chunks are short — the attacker's easy case. Even without inversion, a vector confirms a guess and lets a dump be sorted by topic. | Treat a stored vector as the text it came from, with the formatting lost. There is no setting that turns this off. |
| The fingerprints | `content_hash`, a SHA-256 of the whole file, makes an unchanged file a no-op on re-import. It cannot be reversed, but it confirms a guess: with a candidate text you can tell whether it is what a row holds. | The database's protection. |

## The exact list of content and structural properties

The database's tables are the store's contract ([docs/postgresql.md](docs/postgresql.md));
`internal/store/postgres/migrations/` is the schema. Content — the knowledge
itself — is stored as written:

| Table | Where the content stands | What it is |
|---|---|---|
| `concepts` | `data`: `title`, `description`, `frontmatter`, `body`, `content` | a concept's file |
| `versions` | `data`: `content` | a concept's file as an earlier write left it |
| `chunks` | `text` | a concept's sections, as the searches read them |
| `task_notes` | `data`: the note's text | a task's journal note; it never enters a file |
| `query_log` | `data`: `query` | the text of a search |
| `audit_log` | `data`: `detail` | identifiers and counts, by construction — never a title, a reason, a body or a file's content |

Structural columns (the filters, the listings and the pages need them):

| Table | Columns | What for |
|---|---|---|
| `bundles` | `slug`; `data`: `title`, `description`, `okf_version`, `settings` | a bundle is addressed by its slug; `settings` names the embedding model, which lets a reader of a dump run it on the vectors |
| `concepts` | `bundle_id`, `path`, `key`, `type`, `status`, `content_hash`, `near_queued`, timestamps; for a Task only: the eight lease columns (`lease_token`, `lease_holder`, `lease_claimed_at`, `lease_until`, and who held it — `lease_session`, `lease_harness`, `lease_machine` — and `lease_announced_at`: when the janitor announced that the lease is about to run out, once; NULL when it was not announced, or a renewal cleared it) | search filters, listings, version detection, the lease |
| `chunks` | `embedding`, `embedding_model`, `pending` | ranking; the model that made the vector is an identifier |
| `versions` | `content_hash`, `actor`, `created_at` | history |
| `tokens` | `name`, `hash` (the SHA-256 of the token), `data`: `prefix` (the first 16 characters), `scopes`, `bundle_ids`, `tool_groups`, `expires_at`; `user_id`, the account a token is made for — absent on the installation's token | authentication and display |
| `audit_log` | `action`, `bundle_id`, `path`, `seq`, `at` | the audit trail, and the source of the change feed |
| `query_log` | `mode`, `latency_ms`, `results`, `top_score`, `at`; `data`: the hit keys (at most eight `slug/path` — the concepts a search answered; identifiers, never a text) | "do the agents use it?" |
| `usage` | `day`, `role`, `kind`, `model`, `host`, `calls`, `errors`, `texts`, `tokens`, `no_usage` | what the providers were asked, counted a day: a day, names and counts — `host` is hostname and port alone, never the user info of an address |
| `concept_reads` | `concept_id`, `shown_vector`, `shown_word`, `shown_w`, `opened`, `last_shown_at`, `last_opened_at` | a concept's reads: how many times a search's answer showed it by each leg and at what places, how many times it was opened directly, and when each last happened — counts and stamps, no text; no search reads them |
| `users` | `login`, `password_hash`, `created_at`, `disabled_at`, `role` | the console's accounts; `password_hash` is PBKDF2-HMAC-SHA-256 of the password — a stored verifier, which lets whoever holds the database guess the password offline; `login` is unique by index; `role` is `admin` or `user` |
| `sessions` | `hash`, `created_at`, `expires_at`, `last_seen_at` | a sign-in; `hash` is the SHA-256 of a 32-byte random token its holder alone carries, so nothing stored opens a session |
| `user_bundles` | `user_id`, `bundle_id`, `level`, `tool_groups` | the bases a console user is given, the level of each grant (`read`, `write` or `owner`) and the tool groups it names (empty: every group): ids and the groups' names alone, no text; a row goes with its user or its bundle |
| `journal` | `token_id`, `actor`, `kind`, `name`, `bundle`, `target`, `status`, `ms`, `seq`, `at` | the journal: one row a call of an MCP tool or of a route of `/api/v1` or `/api/admin` — identifiers alone, by construction, nothing a call carried; `target` is the key of the concept a call's read found (`slug/path`, the store's own) for a tool or a route that reads one — an identifier, as the query log's hit keys are — and empty for every other call and for a read that found none; kept `CAPSA_JOURNAL_RETENTION_DAYS` (90 by default) |
| `tags`, `concept_tags`, `meta`, `counters` | a tag's `name`; `meta`'s `embedding-model` (the model the chunks were last indexed with); the query log's counters | the search by tag; the identity of the vectors; the order of the change feed |

A concept of `type: Skill` is an ordinary concept, served by nothing.

The store's other tables carry identifiers alone: `concept_tags` and `links`
(a link's `kind`), `near_edges` (a concept to one of its nearest, by the
stored vectors — no model makes them).

The word search's BM25 index stores every chunk's text as terms, with the whole
installation's term statistics; pg_textsearch keeps it in step from the write
itself, so a chunk is findable by its words from the moment it is written.

## Tokens

- A token is `sk-capsa-` followed by 32 base64url characters of `crypto/rand` (41 characters in
  all). It is shown once, at creation (`capsa token create` or `POST /api/admin/tokens`), and
  never again: the database stores its SHA-256 and its first 16 characters
  (`prefix`, to recognise a token in a listing). A token of the earlier `mem_` shape
  authenticates as before: a token is read by the hash of its whole value, never by its prefix.
- Scopes: `read`, `write`, `admin`. `read` is the readers (`memory_search`,
  `memory_get`, `memory_list`, `memory_changes`, `task_list`, and
  the report of `okf_lint`); `write` is the writers (`memory_store`, `memory_edit`,
  `memory_deprecate`, the task tools,
  and `okf_lint` with `fix: "apply"`); `admin` is every `/api/admin` route, and
  eleven of its routes take besides the scope they name (the console's,
  below); the console's seven others a bearer takes by the `admin` scope
  alone. A
  token with no scope given gets `read`; an unknown scope is refused. The scope
  `skills` is refused as removed; a token whose stored scopes still carry it is
  not locked out — the gate ignores a scope that no longer exists.
- A restriction by base: `--bundles a,b` (CLI) or `"bundles": ["a","b"]` (API)
  limits the token to those bases — the flag and the field name their bundles.
  An unrestricted token may touch every bundle. The restriction holds in every
  search mode, on every read and on every write, over MCP and on the HTTP API: a
  foreign bundle answers as an unknown one (`not found` over MCP, 404 on the
  HTTP API), so the difference does not reveal that it exists. A write answers
  the same way: its text carries the slug the caller asked for and says nothing
  of whether that bundle is there. A 403 is about the token or about one of its
  own bundles: a scope it lacks, a route of the whole installation, a bundle
  made read-only by its manifest, a task another token's lease holds. A
  restricted token creates no bundle through MCP: a slug outside its list
  answers `not found`, there or not. On the admin API (`internal/api/admin.go`):
  - **Its bundles:** `GET /api/admin/bundles` lists only the bundles of the
    restriction; their concepts, a concept written back, a bundle
    deleted, and `GET /api/admin/search` (with the admin token as the caller, so
    the restriction holds whether or not the request names a bundle) all work
    inside them.
  - **The console's lines:** eighteen routes of `/api/admin`, never on
    `/api/v1` — thirteen the table of `internal/api/v1.go` writes and five the
    tasks' plugin mounts through `OnConsole`. Eleven a bearer reaches with the
    scope they name — `read` or `write` — or with `admin`, and a session
    reaches: `GET /api/admin/search` and `/pulse` with `/pulse/freshness` and
    `/pulse/growth`, a base's map (`/bundles/{slug}/graph`), a task's lease,
    the board and a task's form behind `read`; a task's move, edit and reorder
    behind `write`. A bearer with `read` or `write` reads and works in the
    bundles it may through them — what `/api/v1` already answers it — and a
    base outside its restriction is 404, as an unknown one, on a read and on a
    write alike; the search and the pulse name no bundle, and answer over the
    bundles of the restriction. The seven others a bearer of `read` or `write`
    alone never reaches: `/journal`, which a bearer takes by the `admin` scope
    alone and a session reads within what it may; and the six of a base under
    an owner's hand — a session as an owner of the base or an administrator, a
    bearer by the `admin` scope alone: delete the base, patch its record, list,
    give and take its members, and list the live tokens restricted to it.
  - **The whole installation — 403:** `GET /api/admin/status`, `/stats`,
    `/usage`, `/queries`, `/audit`, `/journal`, `/tokens` (listing, creating,
    revoking) and a token's webhook (`PUT /api/admin/tokens/{id}/webhook`,
    set or cleared), the six routes of `/api/admin/users`, and `POST
    /api/admin/bundles`.

  A restricted admin token never sees another bundle's slug, title or
  description, and never the audit or query logs. Give the `admin` scope only
  where that separation is acceptable.
- A bundle's policy: `x-capsa-write: read_only` in the frontmatter of a bundle's root `index.md`
  makes the bundle read-only for every token, whatever its scope — `admin` too. Only
  `capsa import` writes it; a write through MCP answers `isError`, and the admin API 403.
- Tool groups: `--tools a,b` (CLI), `"tools": ["a","b"]` (API) or the «Tool
  groups» field of the console's Tokens screen — `core` (the six tools every
  agent needs: `memory_whoami`, `memory_search`, `memory_get`, `memory_links`,
  `memory_store`, `memory_edit`), `memory`, `tasks`, `lint`, and `literal`
  (`memory_grep`, off by default). An unknown name is refused (exit 2 on the CLI,
  400 on the API) and nothing is minted. **The groups narrow a listing and grant
  nothing**: a scope still takes its tools away, and a group the installation
  leaves out is on no token's listing. They are set at creation alone — to
  change them, revoke the token and create it again.
- **A token follows its account.** A token may be made for an account (`capsa token create --for LOGIN`,
  or `POST /api/admin/tokens` with a session's cookie), and it is never above the account's rights as they
  stand at each request: its scopes, its bases and its tool groups are cut to what the account holds then.
  When a person leaves — a base taken from them, the account disabled — every token of theirs loses it at
  its next request, and nobody has to find and revoke the tokens by hand: a member removed from a base
  answers 404 for it through every token, as an unknown base, and a disabled account's token is refused
  as a revoked one. The cut is read with the token, in one statement, and nothing of it is cached beyond
  the request. The mint asks that the account holds each right the token names, so no token is made above
  it either. An administrator makes no token for another administrator, and an owner's token for a member
  is restricted to the owner's base. The installation's tokens — bound to no account — are an
  administrator's alone: the command line's, a bearer of the `admin` scope and an administrator's session.
  Turning a plugin on or off is an administrator's alone too
  (`PUT /api/admin/plugins/{id}`), and the change feed has its row.
  A plugin runs in the process with the binary's rights: it is compiled in,
  and the boundary between it and the core is the contract's types, not a
  sandbox — a plugin writes through the core's one write, under the caller's
  token and its restriction, and reads through the core's filter; it never
  speaks to the database. A plugin is trusted as its code is trusted, and
  none enters a binary but one built from the tree that carries it
  ([docs/plugins-contract.md](docs/plugins-contract.md)).
  Who makes a token for whom is in [docs/roles.md](docs/roles.md).
- Revocation: `capsa token revoke --name X` or `DELETE /api/admin/tokens/{id}`;
  a revoked token answers 403 from then on. Revoking twice is not an error,
  and the name is free again: the next token may take it.
  A token has no expiry unless one is given at its creation (`capsa token
  create --expires 30d`, the admin API's `expires_at`): from its moment on it
  answers as a revoked one does, 403, and nothing is deleted — the listing
  shows when it ran out, and its name stays its holder's until the token is
  revoked. An expiry is never edited: revoke the token and create it again.
  Revoke the tokens you no longer need.
- The MCP endpoint (`/mcp`, stateless) accepts any valid token at the gate; each
  tool then checks its own scope (`internal/mcp`, `require`) and answers an
  `isError` result naming the scope it lacks. A token's `tools/list` holds only
  the tools its scopes and the configured groups (`CAPSA_TOOLS`) allow; `write`
  does not imply `read` on the listing. A browser request with a foreign
  `Origin` is answered 403. The admin API checks `admin` at the gate (403
  otherwise); its task and lint routes are audited as `admin:<token name>`, and
  a session's token is named `user:<login>`. A
  missing `Authorization` header is 401; an unknown or revoked token is 403; a
  token store that fails is 503, not "invalid token".
- **The automation's API adds nothing to what a token's scopes allow.**
  `/api/v1` ([docs/api.md](docs/api.md)) mounts the admin API's handlers a second
  time, each behind the least scope that fits it, behind a bearer alone: it
  reads no cookie and sends no CORS header. The restriction by base holds on
  every route; `GET /api/v1` names the routes the calling token may call and
  nobody else's; a write is audited as `api:<token name>`. A token with `read`
  and `write` and no `admin` reaches, of `/api/admin`, the console's eleven lines
  alone — which carry what `/api/v1` carries — and no route of the whole
  installation; so an automation is given that token, never the admin one. `docs/api/openapi.yaml` is generated
  from the handlers' own types (`TestOpenAPIDocument`).
- **`capsa mcp` acts as one token, read from `CAPSA_TOKEN`**: it is the bridge
  of a server, it sends the token as the bearer on every request, and it
  refuses to start without one (exit 2). The variable is read by every child
  process the client launches: give the bridge the least token that suffices,
  never the admin token. `CAPSA_SESSION`, `CAPSA_HARNESS` and `CAPSA_MACHINE`
  of the bridge's environment go to the server as headers — the client's own
  word about who is working, shown beside a lease and trusted for no right. The
  entry `capsa token create --transport stdio` prints — the one `capsa init`
  writes for a client it finds — is the bridge's: it carries the token itself
  and `CAPSA_SERVER_URL`, the server's address, and names no env file, so no
  API key and no database address of the configuration enter a client's file.
  The token does: put `https` in front of `/mcp`, or reach the server through
  a tunnel's loopback address, so plain `http` never carries it.
- **Nothing reaches a client outside its own request or stream, and no answer is
  larger than the byte budget.** The server sends no notification of its own
  over a session and exposes no MCP resources; an event stream is a
  subscription the token asked for — its token looked up again at each delivery,
  its restriction by base held on every frame
  ([docs/mcp.md](docs/mcp.md) §6a). `CAPSA_MCP_MAX_RESULT_BYTES` bounds every
  answer as JSON, a stream's replayed page among them.
- **There is no default token and no bootstrap token.** A fresh database has none,
  and the only way to mint the first one is the CLI against the server (`capsa
  token create --name admin --scopes admin`): reaching the server is the real
  root of the system.
- Token names are 1–100 characters, may recur, and are shown in logs and in
  the audit log: `id` tells two tokens of one name apart, and every audit row
  carries both. Name tokens after their owner (`agent`, `bob-laptop`).
- **A token may name a webhook, and a change is posted to it — identifiers
  alone.** A token is made with an HTTPS address (`capsa token create --webhook
  URL`), and the address is changed or cleared afterwards (`PUT
  /api/admin/tokens/{id}/webhook` with `{"url": …}`, or `{}` to clear; `admin`
  alone). What the receiver gets is the change feed's own row and nothing more
  — `{cursor, at, kind, actor, bundle, path, version}` — never a title, a body,
  a query or a secret. The post is `POST`, JSON, with three headers:
  `X-Capsa-Event` (the kind), `X-Capsa-Timestamp` (Unix seconds) and
  `X-Capsa-Signature: sha256=<hex>`, the HMAC-SHA256 of `<timestamp>.<body>`
  under the webhook's secret. The secret is 32 random bytes in hex, minted with
  the token, shown once — beside the token at its creation, and once at a
  change — and kept beside the address in the database, protected as the
  database's own disk is ([docs/hardening.md](docs/hardening.md)): no setting
  takes a key, and the secret is the token's own, never a server-wide one. A
  receiver verifies the signature with the secret it was shown and
  refuses an old timestamp. A listing shows the address's host and whether a
  secret stands — never the secret. The address is refused unless it is
  `https` with a host, a port of 443 or none, no userinfo and no fragment — and
  the host must be on the public Internet: loopback, the private ranges,
  link-local, the unspecified address and multicast are refused, and so are the
  ranges that are neither private nor public — the shared address space of an
  overlay network (`100.64.0.0/10`, where a tailnet's addresses are) and IPv6's
  ways of carrying an address of IPv4 among them, so `[64:ff9b::c0a8:0101]`
  does not name `192.168.1.1` past the rule. It is the rule `memory_attach`
  fetches a file by, written once for both, and no setting lifts it for a
  webhook. It is asked by the literal and by what the host resolves to at the
  check (`localhost` by its name too), and once more at the dial: a webhook is
  never a door back into the server's own network. **An operator must know two things.** A webhook
  sees the change feed of the bundles its token may read — the token's
  restriction and the currency rule hold as on every read, and the token's own
  writes are posted too — so the receiver is told everything an audit of those
  bundles would tell. And a leaked secret lets an attacker forge posts to the
  receiver; it reads nothing, and the remedy is to clear the address and set it
  again, which mints a new secret. A write waits for no post: the delivery is
  the worker's pass, behind a cursor the token keeps — at most 50 changes a
  pass, five attempts a change with a backoff, and a change given up moves the
  cursor past it and is counted on the token.

**A connection's credential never leaves the database but for the provider.**
A source's connection (Google Drive and Dropbox to-day) keeps what its
provider is called with — a refresh token with the application's id and
secret — in `connection_secrets`, protected as the database's own disk is
([docs/hardening.md](docs/hardening.md)): the service reads it in the one
method that builds the provider's source, and it is in no listing, no log
line, no error and no answer. The source's client talks to the provider's
documented hosts alone — nothing a request or a file carries names a host. A
file's bytes are fetched when an agent asks for them at the read door, never
in the pass and never on a write's path, counted as they flow under the
connection's bound and `CAPSA_FILE_MAX_MB`, stored by their hash and refused
whole when the stream is not what the pass read.

**A provider's webhook is the one inbound route, and its credential is a
signature.** `GET /api/v1/hooks/dropbox` and `POST /api/v1/hooks/dropbox`
(Dropbox, 2026-12-21) stand outside the bearer and are not loopback-only: the
provider calls them from its own hosts, which no allowlist of capsa's names.
The `GET` reads a query — a challenge of at most 512 bytes — and echoes it as
`text/plain` with `X-Content-Type-Options: nosniff`, and nothing else. The `POST`
reads at most 4 KiB of the body (over it, 413) and interprets none of it before a
connection's secret verified `X-Dropbox-Signature` — the HMAC-SHA256 of the raw
body under the application's secret of a Dropbox connection, compared in a time
that depends on nothing of it; a body no secret signed, or one naming no
connection's account, is 403, and nothing is read of it past the check. What a
verified notification does is one thing: the connections of the accounts named
are made due — `next_pass_at` to now, no cursor, no audit row — and their pass
calls the provider's documented hosts alone (`api.dropboxapi.com`,
`content.dropboxapi.com`) and fetches nothing it would not fetch at its tick.
**An operator must know one thing.** The route answers any caller: its address
is for the provider's webhook console alone, and a flood of unsigned calls costs
one HMAC a connection of the provider each — nothing else.

## The console's login and sessions

A person signs in with a login and a password and gets a session in a cookie.
An administrator manages the users from the command line, in the console's
Users screen or over the admin API: `GET` and `POST /api/admin/users`, and `PUT
/api/admin/users/{login}/password`, `/role`, `/bundles` and `/disabled` answer
an administrator's session or a bearer of the `admin` scope alone — a session
of a `user` is 403 from all six. Each is one call of the service: the same
refusals and the same audit rows by every hand, under the caller's name. A password sent to them reaches no log line, no error
and no answer, and a user is never answered with a hash. Every answer of the
JSON doors — `/mcp`, `/api/admin` and `/api/v1` — carries
`X-Content-Type-Options: nosniff` and `Cache-Control: no-store`, a gate's
refusal included, as the console's files and the hooks' challenge already do:
a browser keeps no answer of the API, and a token's value shown once rides one.
The three routes of the login (`/api/admin/login`, `/logout`, `/me`), the
console's two patterns (`/admin`, `/admin/`) and the root (`/`, which leads to
the console from loopback) answer a peer that is not loopback, and a loopback
peer that names another host in `Host`, with 404 whatever the method — the same
status, body and `Content-Type` an unknown path gets, so a hidden route is never
named by a 405. The name must be `localhost` or a loopback address, with or
without a port: a site on another name that resolves to loopback (DNS
rebinding) is served nothing, and a proxy on the loopback must send a loopback
`Host`. Access from outside is the operator's tunnel or proxy. `/metrics` is
one more of these routes: it answers the counts of the process — identifiers from
fixed sets and numbers, never a slug, a login, a token, a query or a concept's
text — to a loopback peer under a loopback name alone, and is written by capsa
with no client library ([docs/hardening.md](docs/hardening.md), Scraping). A refusal is one
line in the server's log at `warn` — the peer's address and the route's name,
identifiers only — at most one line a minute for each kind, by the peer and by
the name. Every sentence of this section is held by a test, in
`internal/service/users_test.go`,
`internal/api/login_test.go`, `internal/bearer/gate_test.go`,
`internal/bearer/loopback_test.go` and `server_test.go`.

Two probes stand outside the rule above: `GET /healthz` answers the status of
the process and names the service and the version that runs, and `GET
/readyz` asks the database through the store's probe and says whether it is
answering. Neither takes a credential, and neither is loopback-only: a
deployment's probe — a compose file's, an orchestrator's, a proxy's — reaches
the server from outside the host, so closing the two to loopback would break
every deployment. This is the stated exception to the loopback-only routes;
the two reveal the version that runs and the database's answer, and nothing
of the content ([docs/hardening.md](docs/hardening.md), What is protected as
it comes).

- **The password is stored as PBKDF2-HMAC-SHA-256 at 600,000 iterations** —
  OWASP's work factor for that algorithm (its Password Storage Cheat Sheet, read
  2026-12-06) — with a salt of 16 random bytes and a key of 32:
  `pbkdf2-sha256$600000$<salt>$<key>`. The key derived from the typed password
  and the stored one meet in `crypto/subtle.ConstantTimeCompare` and in nothing
  else. A login that does not exist is verified against a dummy hash of the same
  scheme, count and lengths, so it costs the same work and answers the same 401
  as a wrong password; which of the three was wrong — the login, the password, a
  disabled user — the audit log alone says. Whoever reaches the server holds the
  hash and can guess the password offline, each guess at the price of one PBKDF2,
  and the typed password is in the process's memory for the length of the request.
- **The session is 32 random bytes in an `HttpOnly`, `SameSite=Strict`,
  host-only cookie** (`capsa_session`, `Path=/`), and the database holds its SHA-256
  alone. `Secure` is set when the request says it came over TLS
  (`X-Forwarded-Proto: https`, the proxy's word) and is not otherwise. A session
  lives **twelve hours, absolute**: no use moves its end.
- **The cookie is read by the admin API alone**, only on a request from the
  console's own origin (`Sec-Fetch-Site: same-origin` or `none`, or an `Origin`
  whose host is `Host`) from a loopback peer — and there it acts as a token with
  the user's role: an admin's with the `admin` scope and no restriction; a
  user's with the scopes of their level on the base a route names — `read`, or
  `read` and `write` — or the union of their grants where it names none, and
  never `admin`. `/mcp` reads no cookie, and `/api/v1` reads none: it takes a
  bearer alone.
- **A user has a role, `admin` or `user`, and a grant on a base carries a
  level, `read`, `write` or `owner`** (`capsa user add --role`,
  `capsa user role`, `capsa user bundles`). A user works in the bases they are
  given, each at their level: a base they are not given is 404, as an unknown
  one; every route of the whole installation — tokens, users, status, logs, the
  making of a bundle — is 403. An owner of a base manages it on the console's
  own lines: gives a member `read` or `write` and takes one off, one grant in
  one write, changes the title and the description, deletes the base under its
  slug typed again and lists the tokens restricted to it — never above that:
  `owner` is an administrator's to give, no owner's grant is moved by an
  owner's hand, and nobody revokes a token but its account and an
  administrator. A member below `owner` is 403 on these lines, and a bearer
  reaches them by `admin` alone. The matrix — who may do what, and what is not
  built — is [docs/roles.md](docs/roles.md).
  The grants are read at each request, so one given, taken or moved is seen at
  the next request. A grant names too the tool groups the member may use on its
  base; one door holds a caller's groups — a token's own or a grant's — to every
  route of the admin API and of `/api/v1`: a route of a group they do not hold is
  403, `memory` is never refused, and an admin's session has every group.
  A user is given at least one base, and the last admin who can sign in — an
  enabled one — is neither demoted nor disabled: a disabled admin does not
  count. One statement counts the enabled admins under the lock of their rows,
  so two admins demoting themselves at once leave one, and a demotion and a
  disabling at once leave one. A user made before the role was recorded is an
  admin. A user whose last base is deleted is closed out: the next request of a
  live session of theirs is 401, and the login is 403 naming the cause — the
  password was right, so the throttle counts nothing.
- **A page of another site can spend neither a password nor a session.** The
  login from another origin is 403 with nothing read, hashed or written; with
  the cookie, a write on the admin API from another origin is 403 before the
  route — nothing is minted and the session is not ended. `SameSite=Strict` is
  the browser's half of this.
- **A stored source runs nowhere.** A source is anybody's bytes — an agent
  attaches a page by URL, a token puts a file — and a browser navigated to an
  HTML or an SVG one under the console's origin would run its scripts where the
  session cookie is read, so the file door answers a source `inline` for a PDF,
  a PNG, a JPEG, a GIF, a WebP and a plain text alone — the console's own list —
  and every other type as an attachment named by its hash: an HTML, an SVG,
  any type whose subtype ends in `+xml`, which a browser reads as XML, and a
  picture of a type the list does not name. `X-Content-Type-Options: nosniff`
  stands on the answer. The door of a source answers under
  `Content-Security-Policy: sandbox; default-src 'none'` as well, so a stored
  source executes nothing in the origin of the console.
- **Revocation.** A logout deletes the session, with its audit row, and clears
  the cookie; `capsa user disable` deletes every session of the user in the same
  call; a session that ran out, or one of a disabled user, is refused at the
  gate with the cookie cleared. **A password changed ends every session of the
  user**: `capsa user passwd` writes the new hash and deletes the sessions in one
  transaction, so a password changed for fear of a leak closes what the old one
  opened. `--keep-sessions` keeps them, for a rotation by a script. The audit row
  of the change carries how many sessions ended and whether they were kept —
  never a password, never a hash. No route changes a caller's own password: the
  command line is that door. An administrator sets a user's password by `PUT
  /api/admin/users/{login}/password` — an administrator's session or an `admin`
  bearer — through the service's one call, and every session of the user ends
  there as `capsa user passwd` ends them: the route keeps none.
- **The sign-in is throttled.** The fifth failed login of one login name, or of
  one peer, inside a minute is 429 for the rest of the minute, the right
  password included. An attempt is counted when it starts, not when it ends:
  a burst of logins sent together runs no more than four verifications of the
  password at once under one name or from one peer inside one window, and the
  rest is refused before the password is hashed. A new window does not wait for
  the old one's verifications to end: the ones still running at a window's edge
  stand beside the new window's four. The refusals are one audit row a window:
  the first of a key's window writes it, and the attempts after it write none
  until the minute ends. The count holds 4,096 names and peers at most, and
  it fails closed: while it is full, a name or a peer that is not in it is
  refused as a spent one is — before it has failed once; those refusals are
  one audit row a minute, and a window that ends frees its place. So a caller
  that fills the count locks every login outside it out for up to a minute
  — chosen over a full count that a guess at any name outside it passes
  uncounted. The count is in the memory of one process, so replicas count
  apart. The peer is the TCP peer and never a header: behind a tunnel or a
  proxy every browser is that one peer — unless the proxy is named in
  `CAPSA_TRUSTED_PROXIES`, and then its `X-Forwarded-For` names the browser to
  the throttle alone. Name the proxy's address alone, never a network a browser
  can reach capsa from: a browser that reaches capsa through a trusted address
  chooses the key it is counted by, and the proxy must send the address it saw
  itself ([docs/hardening.md](docs/hardening.md)). Nothing else reads the
  header: the console and `/mcp` keep the TCP peer. There is no lockout and no
  second factor.
- **No log line, error or HTTP answer carries a password or a session's token**,
  and no log call of the service names one.
- **The journal holds identifiers alone.** One row a call of an MCP tool and of
  a route of `/api/v1` or `/api/admin`: the token's id and name, the tool's
  name or the method and the route's pattern, the slug the call names, the
  key of the concept it read where a call reads one — `memory_get`, and the
  GET of one concept's file —, the outcome and the wall time. The slug is
  what the call sent as `bundle` — an argument or a `{slug}` of the path: a
  refused call's too, and only when it is spelled as a slug. The key is
  `slug/path`, and is the store's own: it is written for a concept the read
  found alone, spelled as the bundle's slug and the concept's path are stored
  — never as the client sent them. A concept that is not stored, a refused
  path and a bundle the token may not read write no key: the reading call's
  own text, a token's value sent as a path among it, can reach no key. A key
  is a concept's name as the store holds it — an identifier, as a slug is
  and as the audit log's paths and the query log's hit keys are — and no
  rule of a key judges a name by what it spells: a concept stored under a
  name that spells a token carries it in that name, in the `path` of its
  read's answer, and a row keeps the key as the answer gave it. Never a
  query, a body or another argument. The journal takes no credential from a
  call — not the bearer, not an argument's text, not a request's raw path:
  it reads no token but its id and name. So a key can hold a token's value
  only as the name of a concept the store already holds under it — the
  store's own name, not the journal's doing. A concept's key stands in
  `target` alone. It is read at `GET /api/admin/journal` by a
  bearer through the `admin` scope alone, and by a session the rows it may
  read — its own calls, and every row of a base it owns, the key among them —
  and at `GET /api/admin/bundles/{slug}/reads`, the administrator's alone on
  the admin API, which groups a base's keys by caller and by document and
  answers a path with counts and stamps — and kept
  `CAPSA_JOURNAL_RETENTION_DAYS` (90 by default; `0` keeps every row).
- **The audit log records a sign-in by identifiers.** `session.login` names the
  user as `user:<login>` when it opens, and a write made from the console is
  audited as `admin:user:<login>`: the session carries the login of its user.
  A refusal carries `reason: password`,
  `disabled`, `throttled` or `no_bundle` and the peer, and names the user only
  when the login exists — a password typed into the login's field reaches no row.
  `user.add`, `user.role` and `user.bundles` carry the login, the role and the
  slugs of the grant.
- **The first administrator can be named by the environment.** With `CAPSA_ADMIN_PASSWORD` set, every
  start asserts the account of `CAPSA_ADMIN_LOGIN` (default `admin`): it exists, it is an enabled
  admin, and its stored hash verifies against the setting — a missing account is made, a `user` is
  promoted, a disabled one is enabled, a password that does not verify is replaced, each with its
  audit row under the actor `env:admin`. While the settings name it, no hand changes it: a command or
  a route that would set its password, change its role, disable it or make a user on its login again
  is refused, naming the setting, before anything is written and without an audit row; `user enable`
  succeeds as a no-op. The protection is read from the configuration at the call — with the password
  unset again, the account is an ordinary administrator. The password is a setting like the database's
  address: it comes from the environment or the env file, `capsa config show` masks it, and no log
  line and no error carries it.
- **The first user comes from `capsa user add` or from the environment.** No route makes one, and
  while none exists every login answers 401 and nothing of the admin API is open.

## The audit log, the change feed and the trust tier

- **Every write carries its audit row or not at all.** The change feed
  (`memory_changes`) reads the audit log, so a write without its row would be a
  change no connected agent hears about. A write is one request and the row is
  its last entry, under the same condition: a refused write writes no row. The
  one best-effort row is a lint run's summary. An import is a sequence of
  requests: a run that fails leaves what it wrote, and its row says so
  (`complete: false`).
- **Ids follow commits.** Every audit row takes its number from a counter read
  and grown inside the write's own request, so a cursor never skips a change.
- **The feed carries identifiers, never content**: cursor, time, kind, the
  token's name, bundle, path and the version after the change, for thirty-four
  kinds of change — eight of a concept, eleven of a task, four of a bundle, four
  of a connection, three of a file or an asset, two of a skill and two of a
  plugin. The token's restriction by base holds on it as on every read.
- **A `verified` event is an admin's to write.** The trust tier believes the
  file: `verified: [{by: human:alice, …}]` on its own text would dress it as
  read by a person, which is the cheapest poisoning path there is. A `verified`
  event that is added or changed takes the `admin` scope, whatever path the
  write takes; an unchanged list passes, and so does a removal.
- **A changed text un-verifies.** A put whose text differs from the stored file
  while `generated.at` did not move is a generation capsa stamps, and a section
  edit that changes a verified concept stamps it too: either way the concept
  reads as unverified until a person confirms it again (OKF §5.3). An identical
  re-put is still a no-op.
- **A claimed task is its holder's to write** ([docs/tasks.md](docs/tasks.md)
  §3): `memory_store`, `memory_edit`, a deprecation and a linter's fix over MCP or
  the admin API are refused while another token holds the lease. A writer with
  no token of its own holds no lease either, so any live lease on the task
  refuses its write — `capsa lint --slug --fix` leaves a claimed task alone, and
  so does `capsa import`, which neither overwrites nor prunes it. The janitor
  alone changes a task somebody held: it removes the lease that ran out before
  the write, which then runs under the same rule.

## A bundle's files beyond a Document's source: the design's boundaries

[docs/files.md](docs/files.md) designs an asset — a file whose facts, text
chunks and vectors are in capsa and whose bytes are in a file store — and a
connection that follows a folder at a provider. Both are built — the asset and
its file stores, the sources and their connections; §8 of the page names each
piece and its files — and the paragraphs below bind them: a change to a piece
re-reads them the day it starts.

- **SSRF.** A fetch follows the provider's API hosts alone: a source is built
  from the connection's provider, never from a URL a file carries, and a link
  the source gives is answered as text, never followed. The S3 client talks to
  the endpoint the setting names. The local store opens a path under
  `CAPSA_FILES_DIR` through an `os.Root`, and a hash that is not 64 lower-case
  hex characters is refused before a path is made — nothing of a request
  reaches a file's name but a hash the bytes proved.
- **A served file.** The content type is the asset's own, as the reader of its
  bytes named it — never a client's. The route answers a file as an attachment
  under a name it makes; HTML and SVG never inline, `X-Content-Type-Options:
  nosniff` always, a CSP as strict as the console's.
- **The credentials' home.** A connection's credentials live in the database,
  in a table of their own — as a token's name and a webhook's secret do — and
  in no listing, log line or answer: the service reads them in the one method
  that calls the provider. Their protection is the database's, which is the
  host's ([docs/hardening.md](docs/hardening.md)); a backup carries them as it
  carries the tokens.
- **The bytes.** A file store's protection is the host's — a directory on an
  encrypted volume, a bucket under the account's own policy
  ([docs/hardening.md](docs/hardening.md)). A hash proves the bytes, never who
  may read them: the door of a file is behind the token's scope and its restriction
  by base on every route, as a concept's read is.

## Operational guidance

[Protect an installation](docs/hardening.md) is the guide for the person who runs capsa and
the agent that installs it: what the compose file protects as it comes, what it does not,
three ways to reach `/mcp` from another machine, and a checklist at the install.

- **Harden the database**: on loopback or a private network, never exposed —
  the compose file publishes its port on loopback alone, and a server of the
  operator's own asks the role's password through `pg_hba.conf`; the configuration
  refuses `CAPSA_DATABASE_URL` on a host that is neither loopback, a private
  address nor a single-label name without a verified transport — `sslmode=verify-full`,
  or `verify-ca` over a private CA; its storage on an
  encrypted volume; backups under a key.
  [`docker-compose.yml`](docker-compose.yml) is the smallest example.
- **The env files.** On Unix builds the file of the working directory is read
  only where the running user owns it and nobody else may write it: a `.env`
  that is another user's, that the group or the other may write, or that is a
  link is passed over as if it stood not — the environment and the home's file
  stand — and one line on stderr says so, never what the file holds; a build
  for another system reads a regular file that is no link without those
  checks, so the operator keeps the directory to themselves there. The file is
  opened once and asked what the rule asks of it, and the same opened file is
  parsed: what is read is what was checked. Where the working directory is the
  home's own (`~/.config/capsa`), its `.env` is the home's file: one that passes
  the working-directory checks is read as the working directory's, over the
  environment; one the checks refuse is read as the home's, under the
  environment, without the notice. The file `ENV_FILE` names
  and the home's (`~/.config/capsa/.env`) are the operator's own, asked nothing:
  run capsa from a directory only you write to, or name `ENV_FILE`.
- **What `capsa init` changes on an existing instance.** On a server capsa did not
  start it changes one thing: the parameter `shared_preload_libraries`, said before
  it is written; it never restarts and never signals the server — the packages of the
  two extensions and the restart are the administrator's. The role it makes may log in
  and make a database (`NOSUPERUSER CREATEDB NOCREATEROLE NOREPLICATION`) and owns its
  database. `CREATEDB` is what a base in a database of its own needs
  (`CAPSA_DATABASE_PER_BASE`, on by default), and it gives that role no way into a
  database of another's on the instance: on the image the repository pins (PostgreSQL
  17.12, measured on 2026-12-13) the role may neither copy one it does not own —
  `CREATE DATABASE … TEMPLATE <another's>` is refused — nor alter or drop it, and
  connected to one it reads no table of another's and creates nothing in it; what it may
  do is make databases of its own, which take the server's disk (`CREATE DATABASE` and
  §21.2, PostgreSQL 17 docs, read on 2026-12-13). `off` is the way of an installation
  that wants no wider right: every base lives then in the home. The superuser's address
  serves this one preparation and is kept nowhere:
  no file, no log, no error and no summary carries it.
- **Under the shipped settings the server's log carries no parameter of capsa's
  statements.** Where the repository starts the database, the compose file's server
  preloads `pg_stat_statements` and `auto_explain` beside `pg_textsearch`:
  `pg_stat_statements` is on, and `auto_explain` is loaded and off
  (`auto_explain.log_min_duration = -1`). A plan that auto_explain logs carries the
  values of a custom plan — a concept's body, a search's text among them — so it is
  turned on for a time, by an administrator, and off again; its guard
  (`auto_explain.log_parameter_max_length = 0`) stays beside the preload, because the
  module's default writes every parameter of a statement into the server's log. A test
  reads the command line wherever the repository starts the server, and one reads the
  log and the view for a value ([docs/postgresql.md](docs/postgresql.md) §1).
  `pg_stat_statements` tracks no utility statement there: one is kept as it was written,
  and `capsa init` names a role's password in one.
  On a server of the operator's own the guard is the operator's line to add.
- **The database's storage is durable by default.** `capsa doctor` warns when
  its storage has fsync off (`storage`): acknowledged writes may be lost at a
  crash or a power cut.
- **Backups:** a file by `capsa backup`, or a dump by `pg_dump`, is the
  knowledge base itself — the home, the content databases and every base's
  database the registry names — as sensitive as the database. `capsa backup`
  writes its file with mode `0600` — on Windows the folder's access list alone; keep it
  as the database's own disk is kept ([the backup and the restore](docs/hardening.md)).
  `capsa export --slug X --dir D` writes a bundle as markdown (files `0600`,
  directories `0750`) and a `type: Document` concept's source under `files/` as
  it was written ([docs/files.md](docs/files.md)): treat the directory as you
  treat the database.
  Its sidecar (`.capsa/vectors.jsonl.gz`, from `capsa export --vectors`) is derived
  from that text: treat it the same.
  An export over the HTTP API (`GET /api/v1/bundles/{slug}/export`) answers the same
  files as one archive in gzip: treat it the same.
  `capsa config export` writes an env file with the API keys in it: mode `0600`,
  never committed.
- **Loopback by default.** `CAPSA_HTTP_ADDR` is `127.0.0.1:8116`. Bind another
  address only behind TLS.
- **Limits:** JSON bodies are capped at 4 MiB, an import's archive at 256 MiB as it came
  and 256 MiB unpacked (100,000 files, a name of 1,024 bytes), a concept
  path at 500 characters, a bundle slug at 100 (`[a-z0-9_-]`). Nothing is rate
  limited but the console's login: put it in the reverse proxy if the endpoint
  is reachable by others.
- **An import over HTTP** (`POST /api/v1/bundles/{slug}/import`) unpacks the
  archive into a private directory under the server's temporary directory
  (`TMPDIR`) for the length of the request and removes it at its end — on a
  refusal, an error and a panic inside the request alike; a process killed
  outright leaves it to the host's cleaning of its temporary directory, as
  any program's. The directory is made by
  the server's own user with mode `0700`: nobody else on the host reads what it
  holds, and the disk it is on is kept as the database's is
  ([docs/hardening.md](docs/hardening.md)). A file of the archive is written
  through that directory's root under a plain name alone — no `..`, no
  absolute path, no link — so nothing in the archive directs a write outside
  it. The import that runs there is the one `capsa import` runs: the secret
  gate stands before the first write.

The store is PostgreSQL ([design.md](docs/design.md), §7): capsa's tables in
its home database, in an instance of the operator's or in the image capsa
ships, and each content database that the table of named databases points to
in the same instance or beside it. The boundary is the one this policy draws
([hardening.md](docs/hardening.md)): a server on loopback or behind the
operator's proxy, an encrypted volume, encrypted backups — the operator's
trade-off, promised as nothing. The backup of an installation is one file by
`capsa backup`, or a dump by `pg_dump` of its home database, of each
content database it names and of every base's database the registry names: either holds the installation's tokens, users,
versions and audit log, and its content. It is as sensitive as the database:
`capsa backup` writes its file with mode `0600`, on Windows the folder's access list alone,
and it is kept as the database's own disk is kept.
The address of the database may carry a password, and a provider's address a
key in its user information or in its query: the user information of an
address — the user name and the password alike, since nothing in an address
tells a key from a role — is masked wherever capsa quotes it, and a redacted
`capsa config export` writes a placeholder in its place that the load refuses
until the real values are put back. An address is quoted by its scheme and its
host alone — by a refusal, by `capsa config show` and by `capsa config
check` — and never by its path or its query, where a key travels as it does in
the user information; a redacted export writes such an address as `<set>`, the
whole address one to put back. The two extensions are packages of PostgreSQL's own repositories;
installing them on a server and `CREATE EXTENSION` are an administrator's,
done once; capsa runs on an ordinary role after it and installs nothing
itself. There is no key and no setting takes one.

## What capsa logs

Log lines carry identifiers — bundle slugs, concept paths, token names — and
counts. They never carry content, query text, a token's value or a key. The
query log stores the text of every search: a content property, in the server's
care like the rest; the audit log stores who did what to which path, with the
content hash and version as detail. The usage rows are names and counts: a
text sent to a provider is in none of them, as in no log line. A concept's
reads are counts and stamps.
The journal stores identifiers alone — a call's token, tool or route, slug,
the key of the one concept a call reads, outcome and wall time — and nothing
else a call carried.
A webhook's delivery logs counts, statuses and the token's name — never a
body, never the secret, and never the address beyond its host.

## Scope of this policy

Token generation (`crypto/rand`), path handling (`os.Root` on import and export;
symlinks skipped), the bearer gate and the console's password hash and session
tokens are in scope. The embedding provider's handling of your text is not —
read its terms, or use a local endpoint.
