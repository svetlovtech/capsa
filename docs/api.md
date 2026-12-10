# The HTTP API for automations: `/api/v1`

capsa has two HTTP doors besides `/mcp`. The **admin API** (`/api/admin`, the README's
«Admin page and admin API») is the console's and the installation's: every route behind the
`admin` scope, a session's cookie admitted too. The **automation's door** is `/api/v1`: the
same service, a subset of the routes, each behind **the least scope that fits it** — `read`
for a read, `write` for a write — and a bearer token alone: the door reads no cookie, since
a bearer token has no place in a browser. An automation that searches, stores a concept or
claims tasks needs a token with `read` and `write`, never `admin`.

The contract is one document, [`openapi.yaml`](api/openapi.yaml), generated from the code and
held true by a test (below). This page is what the document cannot say: the rules, the errors
and what was left out.

## The rules

- **A token and its scopes.** `Authorization: Bearer mem_…`, a token made with `capsa token
  create --name automation --scopes read,write`. Every route states its scope in the
  document (`x-scope`) and in the index; a token without it answers 403.
- **The bundle restriction holds on every route**, as everywhere (AGENTS.md §5, rule 3): a
  token made with `--bundles ops` sees `ops` alone. A foreign bundle answers **404 on every
  route**, a read and a write alike — exactly like an unknown one, so the difference reveals
  nothing.
  A read that names no bundle answers the token's own view: `GET /bundles` lists the bundles
  of the restriction alone, a search and the change feed show what the token may see.
- **A write is audited and versioned as `api:<token name>`**, as a write of the admin API is
  `admin:<token name>`: the audit log names the door beside the token. A claim through this
  door is held from `http-api` (the lease's `harness`).
- **No answer is larger than the page the service answers.** The document's `limit` is the
  page's size; `0` is the default page. Nothing here is the MCP byte budget's: a client of
  this door reads JSON, not a context.
- **What a token may read through `/api/v1` it may read through `/mcp`**, with the
  same scopes: the door adds nothing to what a token's scopes already allow.

## The index

`GET /api/v1` answers every active token, whatever its scopes:

```json
{"version":"v1","routes":[{"method":"GET","path":"/api/v1/search","scope":"read","summary":"A search, the answer memory_search gives"}],"not_in_v1":[…]}
```

`routes` are the lines the calling token may call — a method, a path, a scope each; `not_in_v1`
what the door has not. An automation finds its way without the document.

## The routes, by resource

The authoritative list is the document; this is its map. Every path is under `/api/v1`.

| Resource | Route | Scope | Answers |
| --- | --- | --- | --- |
| **search** | `GET /search` (`?q=`, `?bundle=`, `?limit=`, `?mode=vector\|word`, `?rerank=on\|off`) | `read` | the `memory_search` answer itself: `mode` (`vector`, or `fts` when the words answered), `hits`, `low_confidence`, `fallback_reason` — none of the console's explanation |
| **bundles** | `GET /bundles` | `read` | the bundles the token may see, with `concepts`, `chunks`, `indexed`, `pending_chunks` |
| | `GET /bundles/{slug}/export` | `read` | one gzip'd tar stream: the files `capsa export` writes, the generated `index.md` among them (below) |
| | `POST /bundles/{slug}/import` — `multipart/form-data`, a file's part a file of the bundle | `write` | `ImportStats`: `concepts`, `created`, `updated`, `unchanged`, `edges`, `pending_chunks`, `lint`, `complete` (below) |
| **concepts** | `GET /bundles/{slug}/concepts` (`?prefix=`, `?include_deprecated=true`) | `read` | `{concepts: […]}` |
| | `GET /bundles/{slug}/concepts/{path}` | `read` | the current file: `content`, `version`, `status`, `trust_tier`, `neighbors` |
| | `PUT /bundles/{slug}/concepts/{path}` — `{"content", "expected_version"}` | `write` | `bundle`, `path`, `version`, `created`, `status`, `trust_tier`; **201** when created, 200 when stored over |
| | `PATCH /bundles/{slug}/concepts/{path}` — `memory_edit`'s `section`, `content`, `append`, `delete`, `rename`, with `expected_version` | `write` | the same without `created`, and `changed`, `op` (`replace`, `append`, `delete`, `rename`); the edit of a task's body is 400 |
| | `DELETE /bundles/{slug}/concepts/{path}` (`?superseded_by=`, `?expected_version=`) | `write` | the deprecated concept, still readable: `status: deprecated`, `superseded_by`, `version`; the parameters are in the query — a body on `DELETE` has no defined semantics |
| | `GET /bundles/{slug}/versions/{path}` (`?before=`, `?limit=`) | `read` | `versions` — number, actor, time, size, hash; never the content |
| | `GET /bundles/{slug}/version/{n}/{path}` | `read` | one version as it was written |
| | `GET /bundles/{slug}/chunks/{path}` (`?after=`, `?limit=`) | `read` | `chunks` — ordinal, heading, size, hash, the state of the vector |
| **lint** | `GET /bundles/{slug}/lint` | `read` | a stored bundle against the OKF rules (`docs/lint.md`) |
| | `POST /bundles/{slug}/lint/fix` — `{"apply": true}` | `write` | the report and `fixes`; without `apply` a dry run |
| | `GET /bundles/{slug}/hygiene` | `read` | where the mess of a stored bundle is: the counts of the whole bundle, the same by folder, by type and by writer, the unknown keys most used and the most wanted missing targets — identifiers and counts only (`docs/lint.md`) |
| **tasks** | `GET /bundles/{slug}/tasks` (`?status=`, `?prefix=`, `?limit=`, `?cursor=`) | `read` | `{tasks, next_cursor}` |
| | `POST /bundles/{slug}/tasks` — the `task_create` arguments (`title`, `body`, `path`, `depends_on`) | `write` | `bundle`, `path`, `title`, `status`, `version`; **201** |
| | `POST /bundles/{slug}/tasks/claim` — `{"path", "holder"}` | `write` | `{task: {…, holder, lease_expires_at}}`; 409 under another token's live lease |
| | `POST /bundles/{slug}/tasks/claim-next` — `{"prefix", "holder"}` | `write` | `{task: …}`, `task` null when nothing is ready |
| | `POST /bundles/{slug}/tasks/renew` — `{"path"}` | `write` | the task as claimed |
| | `POST …/tasks/complete`, `…/release`, `…/cancel`, `…/reopen` — `{"path"}` | `write` | `bundle`, `path`, `status`, `version` |
| | `POST …/tasks/fail` — `{"path", "reason"}` | `write` | the same |
| | `GET /bundles/{slug}/tasks/notes?path=` (`?before=`, `?limit=`) | `read` | `{notes, next_before}` — a task's journal, the newest note first |
| | `POST /bundles/{slug}/tasks/notes` — `{"path", "text"}` | `write` | `{bundle, path, note}`; **201** |
| **changes** | `GET /changes` (`?since=`, `?bundle=`, `?limit=`, `?newest=true`) | `read` | the change feed of `memory_changes`: identifiers and versions, never a body |

A task's transitions name the task in the **body**, never in the path: the server's mux cannot
follow a `{path}` wildcard with a literal. Only the lease's holder completes, fails or releases
a claimed task; an open task is cancelled, and a closed one reopened, by any token with `write`
([`docs/tasks.md`](tasks.md) §3).

## A whole bundle in, a whole bundle out

Two routes move a whole bundle for a script. Neither is an MCP tool: the catalog is what a model
picks from on every turn, and an import is asked for by a person or a script, never picked
([`docs/design.md`](design.md) §6).

```bash
curl -s -X POST -H "Authorization: Bearer $CAPSA_TOKEN" \
  -F 'concepts/ship.md=@concepts/ship.md' -F 'index.md=@index.md' \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/import'
curl -s -OJ -H "Authorization: Bearer $CAPSA_TOKEN" \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/export'
```

- **`POST /bundles/{slug}/import`** takes `multipart/form-data`: each file's part is a file of the
  bundle, and the part's name is its path — `concepts/ship.md`, `index.md`. A part with no
  filename is a field of the form and is not taken. The import is the one `capsa import` runs
  over a directory, with no option: no prune, no `--yes`, no wrap, no allowed secret, no
  exclusion, no sidecar of vectors. The bundle must exist: an unknown one is 404, and the route
  creates none. The answer is `ImportStats`; its audit row is the import's (`bundle.import`) under
  `api:<token name>`, and a request that changed nothing writes none.
- **The body is at most 64 MiB**; over it the import answers 413. No part is held in the server's
  memory whole: a file is streamed into a private directory (0700, under the OS temp), which is
  gone when the request ends — a failed one too. The server sets no bound on a request's time: an
  import of many files holds its request until the import ends.
- **A part's name is a path in the bundle**: relative, `/`-separated, no empty segment, no `..`,
  no backslash, no leading slash. Anything else is 400 and nothing is stored — the request is
  refused before the import runs. A body that is not a multipart form, or one that is cut inside a
  file, is 422, and nothing is stored. A line that looks like a secret is 422 with the bundle, the
  count of lines and the rule (`CAPSA-W007`); an answer, a log line and an error carry the bundle's
  slug and the counts, never a file's name or its content.
- **`GET /bundles/{slug}/export`** answers one body, `Content-Type: application/gzip` and
  `Content-Disposition: attachment; filename=<slug>.tar.gz`: a tar stream of the files `capsa
  export` writes into a directory, byte for byte, the generated `index.md` among them and no
  other file. The archive is a copy of the bundle's content: whoever downloads it protects it
  ([`docs/hardening.md`](hardening.md)). The bundle restriction holds as on every read: a foreign
  bundle is 404, like an unknown one. An export writes no row.
- **The server's worker finishes an import** as it finishes any write: the vectors of the pending
  chunks and the near edges are its passes, not the route's.

## The version check: `expected_version`

It means on this door what it means on `memory_store` and `memory_edit`: **absent is no check,
`0` creates only, `n` must match.** A concept that changed since the caller read it answers
**409** and is left alone; a write of unchanged content is a success (`created: false`), never a
conflict. The check is a read before the write, not an atomic compare-and-set — it catches a
stale automation, not two writes landing together. The same value is `0` on `PUT` for «only if
new», which is how an automation makes a concept once. `PATCH` takes it in the body as `PUT`
does — an edit of a concept that is there with `0` is 409, since it would create only. The
deprecation takes it in the query, and a version under `1` is refused with 400: a deprecation
needs a stored version.

## Errors

Every error is JSON `{"detail": "…"}`, with the status the admin API answers for the same cause:

| Status | When |
| --- | --- |
| 400 | an invalid argument (`rerank=maybe`, a cursor that is not a number, `newest` with `since`), an invalid concept, path or task body; an edit that cannot be made (two operations at once, a task's body); an `expected_version` under `0` |
| 401 | no `Authorization` header — a session cookie alone is 401 here: the door reads no cookie |
| 403 | an inactive or unknown token; a token without the route's scope; a bundle made read-only by its manifest; a write to a task another token's lease holds |
| 404 | a bundle or a concept not there — or a bundle outside the token's restriction, on a read and on a write: the same answer; a heading an edit names that the body has not |
| 409 | a version conflict (`expected_version`), a task claimed or held under another token's lease, a transition the task's state refuses |
| 413 / 422 | a body over 4 MiB (an import's over 64 MiB) / a malformed one; an import's part that is not a path in the bundle (400), a line that looks like a secret |
| 503 | the token store or the graph is not answering — the token is fine, try again |

## The document, and how it is kept true

[`openapi.yaml`](api/openapi.yaml) is an OpenAPI document, revision 3.1.0 — the version the design
named; looked up at <https://spec.openapis.org/> on 2026-12-07, where the latest published is
3.2.1 and the 3.1 line stands at 3.1.2, the same feature set. **Nobody writes it by hand.** It
is built from two things in the code:

1. **The table of routes** (`internal/api/v1.go`, `routes`): the one list a route of either
   door is a line of — a method, a pattern, a scope, a handler, whether `/api/v1` has it, and
   beside each line what the document says of its query parameters.
2. **The handlers' own types**: the body a handler decodes and the answer it writes are Go
   types, and `github.com/google/jsonschema-go` derives each schema from them — the properties
   and their types are the code's, the comment above a field its description.

`TestOpenAPIDocument` builds the document again and fails on one byte of difference — a path,
a method, a scope, a parameter, a field. `go test ./internal/api/ -run TestOpenAPIDocument
-update-openapi` rewrites the file after a change, and the diff is read in the pull request.
`TestV1Routes` walks every line with a token that has its scope and validates each answer
against the document's schema; `TestRouteTable` pins that a line of `/api/v1` carries the least
scope — a `GET` never `write`, another method never `read`.

What the document does not check: that a handler reads every query parameter its line
declares. The declaration is beside the route, in one table, and a parameter the handler reads
that the line does not name is a defect of the line — caught in review, not by the test.

## Not in v1

- **CORS** — a bearer token has no place in a browser; the door sends no `Access-Control-*`
  header.
- **Rate limits** beyond the login's (SECURITY.md) and **webhooks**: nothing is pushed
  (`docs/mcp.md` §6a); an automation polls `GET /changes`.
- **The installation's routes**, which stay under `/api/admin` alone behind `admin`: tokens,
  the login, status, stats, the query log, the audit log, the pulse, the graph,
  the task board and its move, the reorder, and the creating and the deleting of a bundle.
- **The lease route** (`GET …/lease/{path}`): the answer is the task's own through a claim.

## Three calls

A search, a concept stored, the next task claimed — the README shows them with
their answers, run by hand on a scratch server; these are the same calls without its
`jq`, on a server at the default address with `testdata/smoke` imported as `smoke`:

```bash
curl -s -H "Authorization: Bearer $CAPSA_TOKEN" 'http://127.0.0.1:8116/api/v1/search?q=beacon&bundle=smoke&limit=1'
curl -s -X PUT -H "Authorization: Bearer $CAPSA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"content":"---\ntype: How-to\n---\nDeploy\nOne step.\n","expected_version":0}' \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/concepts/howto/ship'
curl -s -X POST -H "Authorization: Bearer $CAPSA_TOKEN" \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/tasks/claim-next'
```

A task is claimed only when one is ready: `POST /bundles/{slug}/tasks` makes it first.
