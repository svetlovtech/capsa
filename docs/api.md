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

- **A token and its scopes.** `Authorization: Bearer sk-capsa-…`, a token made with `capsa token
  create --name automation --scopes read,write`. Every route states its scope in the
  document (`x-scope`) and in the index; a token without it answers 403.
- **The restriction by base holds on every route**, as everywhere (AGENTS.md §5, rule 3): a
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
  same scopes: the door adds nothing to what a token's scopes already allow. The
  one read of this door that no tool answers is the review's seventh reason,
  `source_changed` — its candidates and its marks — which `memory_health` leaves out.

## The index

`GET /api/v1` answers every active token, whatever its scopes:

```json
{"version":"v1","routes":[{"method":"GET","path":"/api/v1/search","scope":"read","summary":"A search, the answer memory_search gives"}],"document":["/api/openapi.yaml","/api/openapi.json"],"not_in_v1":[…]}
```

`routes` are the lines the calling token may call — a method, a path, a scope each; a line a provider
calls carries no scope and is named to every token alike, for its credential is a signature, not a
token (`hooks`, below); `document` the two
paths the document below is served at; `not_in_v1` what the door has not. An automation finds its way
without the document.

## The routes, by resource

The authoritative list is the document; this is its map. Every path is under `/api/v1`.

| Resource | Route | Scope | Answers |
| --- | --- | --- | --- |
| **search** | `GET /search` (`?q=` — over 8,192 characters it is searched as its first 8,192, `?bundle=`, `?limit=`, `?mode=vector\|word`, `?rerank=on\|off`, `?path_prefix=`, `?stale=`, `?created_after=`, `?created_before=`, `?exclude_path_prefixes=` (given once a prefix, at most 16 of 256 characters: never the concepts under those paths), `?source=` (1 to 256 characters: only the concepts with a `sources` entry whose `resource` starts with it), `?generated_after=`, `?generated_before=` (the document's own date, `generated.at`, the same two shapes: at or after it and at or before it) — all as `memory_search` takes them —, `?inspect=true` — a look, not a use: not logged, no show counted, no row in the journal) | `read` | the `memory_search` answer itself: `mode` (`vector`, or `fts` when the words answered), `hits`, `low_confidence`, `fallback_reason`, `query_runes` (the query's length when it was over the bound and was cut) — none of the console's explanation |
| **bundles** | `GET /bundles` | `read` | the bundles the token may see, with `concepts`, `chunks`, `indexed`, `pending_chunks` and `links` — its edges: the links that leave its concepts, whoever made them; the near edges are not counted |
| | `POST /bundles/{slug}/import` — `application/gzip`: a tar archive of the bundle directory (`?prune=`, `?wrap=`, `?yes=`, `?allow-secrets=`, `?exclude=` — it repeats) | `write` | the import's counts, as `capsa import` prints them: `concepts`, `created`, `updated`, `removed`, `edges`, `complete`, `lint`, …, and `kept_trashed` and `kept_trashed_paths` — the files that say what a concept in the trash stores, which stay there — a delete is not undone in silence; a file that says what the last import wrote is `kept`, and the concept stays there; a file that differs from both, which differ from each other, is a conflict, which `yes` writes and so brings its concept back; the counts and the paths are as the import read the archive — a restore or a delete that lands after a file's way was decided is answered by the write's own rule; **200** also when a prune waits for `yes` (`prune.needs_yes`, `prune.would_delete`): the files are stored, nothing was deleted. `capsa import` with `CAPSA_SERVER_URL` set sends this, its flags in the query — [below](#a-bundle-in-and-out) |
| | `GET /bundles/{slug}/export` (`?since=`) | `read` | `application/gzip`: the same bundle as a tar archive, streamed — `.capsa/export.json` first, then the files as `capsa export` writes them. `capsa export` with `CAPSA_SERVER_URL` set reads this — [below](#a-bundle-in-and-out); with `since` below a move of the base into a database of its own it is 409, the detail naming the remedy |
| | `PUT /bundles/{slug}/files/{path}` — one file as the raw body, its type in `Content-Type`, its length in `Content-Length`, `X-Capsa-Title` optional | `write` | 201: the `Document` made of the file's text — `path`, `version`, the source's `sha256` and `bytes`, the text's `characters`, its `reader` and the milliseconds of the read, and `chunks` — [below](#a-file-in) |
| | `POST /bundles/{slug}/files` — `multipart/form-data`: the first part that names a file is the file, its filename the file's name under the bundle, its `Content-Type` the media type; `X-Capsa-Title` optional | `write` | 201: the asset — `path`, `version`, the text's `characters`, its `reader` and `ms`, `chunks`, and `asset`, its row (`id`, `sha256`, `media_type`, `size`, `state` `read`, `kind` `upload`, …). The bytes go to the file store `CAPSA_FILES_DIR` under their SHA-256 and the text is a `type: Asset` concept, by the same write as `memory_attach` with `content_base64`; with no store set the upload is 503, naming the setting. The whole body is under `CAPSA_FILE_MAX_MB`, the envelope with it: over it is 413 and nothing is stored; a body that is not multipart is 415. Not built: the door that reads an asset's bytes |
| | `GET /bundles/{slug}/files/{sha256}` | `read` | the source as it was stored, under its `Content-Type` — [below](#a-file-in) |
| | `GET /bundles/{slug}/assets/{path}` (`?content=1`) | `read` | an asset's row by the concept's path; with `content=1` its bytes from the file store, under the row's mime type — [below](#a-file-in) |
| **concepts** | `GET /bundles/{slug}/concepts` (`?prefix=`, `?include_deprecated=true`; asked by reads — `?sort=use|opened|shown|last_read|path`, `?order=`, `?unopened=true`, `?unshown=true`, `?limit=`, `?cursor=` — each row carries `reads` and a cut page `next_cursor`; a cursor of another listing is 400) | `read` | `{concepts: […]}` |
| | `GET /bundles/{slug}/concepts/{path}` (`?inspect=true`) | `read` | the current file: `content`, `version`, `status`, `trust_tier`, `neighbors`, `reads` — each GET is one opening; with `inspect=true` the reads are answered as they stand, no opening is counted and the journal keeps no row: a look, not a use, for a curation's read |
| | `PUT /bundles/{slug}/concepts/{path}` — `{"content", "expected_version"}` | `write` | `bundle`, `path`, `version`, `created`, `status`, `trust_tier`; **201** when created, 200 when stored over |
| | `POST /bundles/{slug}/restore/{path}` | `write` | a concept brought back from the trash — live and readable again, its `version` grown by one; 404 a path not in the trash, as an unknown one; 409 a path that is live; 403 a read-only base. The trash is the import's prune's and the `DELETE` route's; the server's worker purges what is older than `CAPSA_TRASH_DAYS` |
| | `GET /bundles/{slug}/trash` (`?limit=`, `?cursor=`, `?inspect=true`) | `read` | `{concepts: […], days, next_cursor}` — the base's trash, the newest deletion first: `path`, `type`, `title`, `version` (the one it was deleted at), `deleted_at`, `days_left` to the purge from `CAPSA_TRASH_DAYS`, and `restorable` — false with its `reason` (`lease`: a live lease sits on it; `live`: a live concept stands on its path); `days` is `CAPSA_TRASH_DAYS` as the server holds it — absent when the setting names no day. 404 an unknown base, and one outside a restricted token's list; a cursor of another base is 400; with `?inspect=true` the journal keeps no row |
| | `PATCH /bundles/{slug}/concepts/{path}` — `memory_edit`'s `section`, `content`, `append`, `delete`, `rename`, with `expected_version` | `write` | the same without `created`, and `changed`, `op` (`replace`, `append`, `delete`, `rename`); the edit of a task's body is 400 |
| | `DELETE /bundles/{slug}/concepts/{path}` (`?superseded_by=`, `?expected_version=`) | `write` | two meanings. Without `superseded_by` the concept goes to the trash: 204 and no body, hidden from every read from then on — 404, as an unknown one — until it is brought back; `expected_version` is judged as on every write (409 for another version, 400 for 0). With `superseded_by` the concept is deprecated and kept readable: `status: deprecated`, `superseded_by` — none when the value is empty — and `version`. The parameters are in the query — a body on `DELETE` has no defined semantics |
| | `GET /bundles/{slug}/versions/{path}` (`?before=`, `?limit=`, `?inspect=true`) | `read` | `versions` — number, actor, time, size, hash; never the content; while `CAPSA_VERSIONS_KEEP` is set an old version may be gone; with `?inspect=true` the journal keeps no row of the call — the answer is the same, and this route counts no opening and no show either way |
| | `GET /bundles/{slug}/version/{n}/{path}` (`?inspect=true`) | `read` | one version as it was written; a version the retention deleted answers 404; `?inspect=true` as on the list of the versions |
| | `GET /bundles/{slug}/chunks/{path}` (`?after=`, `?limit=`, `?inspect=true`) | `read` | `chunks` — ordinal, heading, size, hash, the state of the vector; `?inspect=true` as on the list of the versions |
| | `GET /bundles/{slug}/succession/{path}` | `read` | the walk over `superseded_by` from a concept, for a session that knows only an obsolete name: `bundle`, `path`, `status`, `version`, `steps` — each the concept left (`path`, `status`, `version`: the way into the decision as it was written, through the route above) and the concept it names (`to`, absent when the target was not read) — and then `successor` (`path`, `status`, `version`), a current concept named only where one way reaches it, or `stop` with why the walk ended: `current` (the concept asked is not deprecated), `none` (a deprecated concept of the chain names no successor), `missing` (a target the base no longer holds), `restricted` (a target the token is not given — nothing of it is named, not its path), `cycle` (the chain closes on a concept already met; a self-reference is a cycle of one), `not_current` (the target is in the base but its status is neither draft nor stable — no successor is named of it), `two_ways` (a concept of the chain named, over its deprecated versions, more than one successor that still exists: `ways` lists them, the current naming first), `unbounded` (past eight steps, or thirty-two reads — a concept, or a version of one read for what it named: every version of a concept of the chain is read before one way is declared, and a history the bound stops before its end names no successor). A step exists only where a frontmatter names it: nothing is read from similarity or from time, and the grammar has no key for a reason, so none is shown — the rationale is read where it was cited, in the version. Identifiers, statuses and versions only: no title, no line of a body |
| **lint** | `GET /bundles/{slug}/lint` | `read` | a stored bundle against the OKF rules (`docs/lint.md`) |
| | `POST /bundles/{slug}/lint/fix` — `{"apply": true}` | `write` | the report and `fixes`; without `apply` a dry run |
| | `GET /bundles/{slug}/hygiene` | `read` | where the mess of a stored bundle is: the counts of the whole bundle, the same by folder, by type and by writer, the unknown keys most used and the most wanted missing targets — identifiers and counts only (`docs/lint.md`) |
| | `GET /bundles/{slug}/review` (`?reason=`, `?list=`, `?limit=`, `?cursor=`) | `read` | a page of the bundle's review: `total`, `by_reason`, `candidates` — a path, a type, a status, a version and each reason's rule and name with its figures — and `next_cursor` when more follow; 50 a page by default and at most 100; identifiers and figures only, no title and no line of a body. Six reasons are as `memory_health` answers them with `review` (`age_days`, a figure and never a verdict; `findings` from two on; [`docs/mcp.md`](mcp.md) §6); after them a seventh the tool does not answer, `source_changed`: a current note whose source of the same base — a link, a source or a resource — was written after the note's last write, a candidate once however many of its sources changed, with `sources_changed`, `oldest_change_days`, `sources` — each a path and the version that stands —, `digest` (SHA-256 of them, hex: what a mark sends back in their place) and `certain`: true when the note's version below the one that stands — the newest earlier one an import did not write; an imported one is skipped, so a note whose earlier versions were all imported has none — already carried the link, read from its own links and never from the manifest's mapping of today; false when there is no such version or its link is younger: the link history is incomplete. `reason=source_changed` asks its page alone; `?list=reviewed` (of that reason alone) answers the marks that still stand — `mark`, `marked_by`, `marked_at` — in place of its open candidates. In `all` nothing interleaves: its rows stand after the six's, and `total` is the sum — a note in both lists is counted twice |
| **tasks** | `GET /bundles/{slug}/tasks` (`?status=`, `?prefix=`, `?limit=`, `?cursor=`) | `read` | `{tasks, next_cursor}` |
| | `POST /bundles/{slug}/tasks` — the `task_create` arguments (`title`, `body`, `path`, `depends_on`) | `write` | `bundle`, `path`, `title`, `status`, `version`; **201** |
| | `POST /bundles/{slug}/tasks/claim` — `{"path", "holder"}` | `write` | `{task: {…, holder, lease_expires_at}}`; 409 under another token's live lease |
| | `POST /bundles/{slug}/tasks/claim-next` — `{"prefix", "holder"}` | `write` | `{task: …}`, `task` null when nothing is ready |
| | `POST /bundles/{slug}/tasks/renew` — `{"path"}` | `write` | the task as claimed |
| | `POST …/tasks/complete`, `…/release`, `…/cancel`, `…/reopen` — `{"path"}` | `write` | `bundle`, `path`, `status`, `version` |
| | `POST …/tasks/fail` — `{"path", "reason"}` | `write` | the same |
| | `POST …/tasks/receipt` — `{"path", "receipt", "reason"}`: the addressee's answer to an assign, `seen` or `declined` with its reason | `write` | the same, with `receipt` and — on a decline — `receipt_reason`; 403 to another account's token |
| | `GET /bundles/{slug}/tasks/notes?path=` (`?before=`, `?limit=`) | `read` | `{notes, next_before}` — a task's journal, the newest note first |
| | `POST /bundles/{slug}/tasks/notes` — `{"path", "text"}` | `write` | `{bundle, path, note}` — the note carries `renewed` and `lease_expires_at` when the caller held a live lease and the note renewed it; **201** |
| **changes** | `GET /changes` (`?since=`, `?bundle=`, `?limit=`, `?newest=true`) | `read` | the change feed of `memory_changes`: identifiers and versions, never a body |
| **hooks** | `GET /hooks/dropbox` (`?challenge=`) · `POST /hooks/dropbox` | none — the provider's own call | the challenge echoed as `text/plain` · `{"woken": n}`: the connections of the accounts named are made due at once |

**A provider's webhook** is the one pair of the door that carries no token, and it is not loopback-only:
Dropbox calls `GET /hooks/dropbox` once to verify the address — the `challenge` of the query is echoed as
`text/plain` — and `POST /hooks/dropbox` when a folder changed. The body names accounts alone; its
`X-Dropbox-Signature` is the HMAC-SHA256 of the body under the application's secret, verified against the
connections of the provider **before the body is read**: the connections of the accounts named are made due
at once, their pass follows by its cursor, and no row is written — a wake is not a change. A body over 4 KiB
is 413; a signature no connection's secret made, or a body naming no connection's account, is 403 with
nothing changed; a base's database that cannot be opened is 503, after the wakes that stood
([`docs/files.md`](files.md) §3). In the document the two operations stand under `security: []` — the root's
bearer security does not reach them — and the notification declares its required header
`X-Dropbox-Signature`: the hex HMAC-SHA256 of the raw body.

A task's transitions name the task in the **body**, never in the path: the server's mux cannot
follow a `{path}` wildcard with a literal. Only the lease's holder completes, fails or releases
a claimed task; an open task is cancelled, and a closed one reopened, by any token with `write`
([`docs/tasks.md`](tasks.md) §3).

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
| 400 | an invalid argument (`rerank=maybe`, a cursor that is not a number, `newest` with `since`, an empty query, `since` that is not a cursor), an invalid concept, path or task body; an edit that cannot be made (two operations at once, a task's body); an `expected_version` under `0`; an import's archive that is not one or that ends early, an entry that is not a regular file or a directory, a name that is not plain — and the secret gate: the archive holds a line that looks like a secret (`allow-secrets` stores it as written) |
| 401 | no `Authorization` header — a session cookie alone is 401 here: the door reads no cookie |
| 403 | an inactive or unknown token; a token without the route's scope; a bundle made read-only by its manifest; a write to a task another token's lease holds |
| 404 | a bundle or a concept not there — or a bundle outside the token's restriction, on a read and on a write: the same answer; a heading an edit names that the body has not |
| 409 | a version conflict (`expected_version`), a task claimed or held under another token's lease, a transition the task's state refuses |
| 413 / 422 | a JSON body over 4 MiB / a malformed one; an import's archive over one of its bounds ([below](#a-bundle-in-and-out)) |
| 415 | an import's body of another content type than `application/gzip` |
| 400 | a file's stream that ends before the length its client declared; a `sha256` that is not 64 lower-case hex characters |
| 413 | a file over `CAPSA_FILE_MAX_MB` — the size and the limit, and never a cut |
| 422 | a file's reader that failed or ran past its bound, the reader named ([below](#a-file-in)) |
| 503 | the token store or the database is not answering — the token is fine, try again |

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

### Where it is served

The server answers the document itself, built again at the request — never a file read, never a
copy kept:

| Path | Answers | Content type |
| --- | --- | --- |
| `GET /api/openapi.yaml` | the document as the repository holds it, byte for byte | `application/yaml` |
| `GET /api/openapi.json` | the same tree as JSON — OpenAPI 3.1 is JSON's own subset | `application/json` |

**Who reads them:** a bearer of any active token — the interface's description holds no data of a
base, so `read`, `write` or `admin` alike — and a session of the console, from loopback and from the
console's own origin, as its files are admitted. An anonymous caller has 401. No CORS header, as
nowhere. `GET /api/v1` names both paths (`document`), and the console's page **API** renders
`/api/openapi.json`.

The two paths are not lines of the table and are not in the document: the document does not describe
itself, and a change to them regenerates nothing. A test pins that the served YAML equals the
committed file, so a route added without `-update-openapi` is caught twice.

**A call from the console's page goes to `/api/admin`**, the door that reads a session's cookie:
`/api/v1` reads a bearer alone, as above. The page writes the path of each route under the admin
door, as the console's own screens do; a route of `/api/v1` alone — the edit and the deprecation of a
concept — has no twin there, and the door answers 405 as it is.

## A file in

A directory is a bundle; a file is a source. `PUT /bundles/{slug}/files/{path}` takes one file as
the raw body — no multipart, which is 415 — and stores it as written: a blob named by its SHA-256,
bounded by `CAPSA_FILE_MAX_MB` (50 MB by default; over it the answer is 413 with the size and the
limit, and nothing is stored — a file is never cut). The rights are asked before a byte is read:
`write`, and the bundle within the token's restriction — one outside it answers 404, as an unknown
one.

The format is read from `Content-Type` and confirmed on the first eight bytes — a PDF named `.txt`
is a PDF. The text is read by a reader of the format, never a model: HTML, TXT, DOCX and XLSX by
the binary itself; a PDF by the program `CAPSA_TEXT_PDF_COMMAND` names, and when none is named a
PDF is stored as written and no text is read — `text.reader` says so, and it is not an error. A
picture or a scan is stored the same way: no OCR is capsa's. A type no reader takes is 415, its
type named; a reader that fails or runs past its bound is 422, the reader named, and nothing is
stored — the file, the concept and its audit row stand together or not at all.

The text becomes a concept `type: Document` at the file's path without its extension, made as any
concept is, whose frontmatter keeps the source's hash (`x-capsa-source-sha256`) and its reader
(`x-capsa-source-reader`). The same source again is no change: the concept stands at its version —
unless the store did not hold the source: the write is then a version its row names.

```bash
curl -s -X PUT -H "Authorization: Bearer $CAPSA_TOKEN" -H 'Content-Type: text/plain' \
  --data-binary @runbook.txt 'http://127.0.0.1:8116/api/v1/bundles/smoke/files/runbook.txt'
curl -s -H "Authorization: Bearer $CAPSA_TOKEN" \
  'http://127.0.0.1:8116/api/v1/bundles/smoke/files/<sha256>' -o runbook.txt
```

`GET /bundles/{slug}/files/{sha256}` answers the source back as it was stored, under the blob's
`Content-Type` and with a `Content-Disposition` by the console's own list of types — `inline` for a
PDF, a PNG, a JPEG, a GIF, a WebP and a plain text alone, an attachment under the hash's name for
every other type. The two routes stand under `/api/admin` too, behind the admin scope.

`GET /bundles/{slug}/assets/{path}` answers an asset by its concept's path — the file's name without
its extension, as `memory_attach` and `memory_file` name it: the row of the assets (`name`, `path` the
file's name, `media_type`, `size`, `sha256`, `kind`, `state`, the times), and with `?content=1` the bytes
from the file store, under the row's mime type and with no `Content-Length` — the size is the row's.
`nosniff` and the console's `Content-Security-Policy` stand on the answer, and its `Content-Disposition`
is the same rule: `inline` for the list above, an attachment named by the sha256 for every other type —
an HTML and an SVG always. A path that is no asset — not there, in the trash, a concept of another type
— is 404; a blob the store holds not is 404 naming it; no file store set is 503 naming `CAPSA_FILES_DIR`.
An agent fetches the bytes by the `url` that `memory_file` answers, with its own token. The route stands
under `/api/admin` too.

## The admin door: `/api/admin`

The document describes this door too. A route of the table whose line carries a document is an operation
under `/api/admin` beside its twin under `/api/v1`; its body and its answer are the same, and three keys say
who reaches it there:

- `x-scope` — the scope a **bearer token** is held to: `admin` on the installation's routes, the line's own
  `read` or `write` on the console's, where a token of that scope goes and a token of `admin` alone does not.
- `x-session-scope` — the scope **the cookie of the console's login** is held to: a scope's name, or `any`
  where a session of every active account reaches the line and the handler asks the service who may do what.
  An administrator's session answers `admin` on every route.
- `x-owner: true` — a line of an owner of the base it names: an owner or an administrator passes, a member
  below owner is 403 naming the level.

The operations of this door take `bearerAuth` or `sessionCookie`: the cookie is admitted from the console's
own origin and from loopback alone, and never on `/api/v1`. Their ids begin with `admin-`, so a line both
doors mount has two ids and never meets itself.

**In no document, and named here.** Seventeen lines stay out, each for a reason the test names beside it
(`undocumentedLines`, `internal/api/openapi_test.go`): eleven take a body declared inside their handler or answer
a map made on the spot — a document typed by hand would drift from the code, and naming the type is a handler's
change; five are the tasks plugin's rows of the console, whose seam takes no document yet. The test fails on a
route of `/api/admin` that stands in neither the document nor the tables below, and on a reason the tree no
longer holds. A client of the admin API reads them here, by resource, with the scope each stands behind:
`admin` — a bearer of the admin scope or an administrator's session; `read`/`write` — a member's session
given the base at that level, and a bearer of the same scope; `any` — the session of every active account, and
a bearer of the admin scope.

| Resource | Routes of the installation — `admin` |
|---|---|
| Bases | `POST /api/admin/bundles` — a body `{slug, title, description}`; 201 with the record |
| Users | `POST /api/admin/users` — 201 with the account; `PUT /api/admin/users/{login}/password`, `PUT /api/admin/users/{login}/role`, `PUT /api/admin/users/{login}/bundles`, `PUT /api/admin/users/{login}/disabled` |
| Tokens | `PUT /api/admin/tokens/{id}/webhook` — a body `{url}`, absent or empty clears the webhook; the secret is shown once |
| Connections | `DELETE /api/admin/bundles/{slug}/connections/{id}` — answers `{deleted: id}` |

| Resource | Routes of every account's token — `any` |
|---|---|
| Tokens | `GET /api/admin/tokens`, `POST /api/admin/tokens`, `DELETE /api/admin/tokens/{id}` |

| Resource | Routes of the console — `read`, and `write` on a write |
|---|---|
| The pulse | `GET /api/admin/pulse` |
| Tasks | `GET /api/admin/bundles/{slug}/tasks/board`, `POST /api/admin/bundles/{slug}/tasks/move`, `GET /api/admin/bundles/{slug}/tasks/edit`, `POST /api/admin/bundles/{slug}/tasks/edit`, `POST /api/admin/bundles/{slug}/tasks/reorder` |

**Answering a loopback peer alone, in no client's document:** the login's `POST /api/admin/login`,
`POST /api/admin/logout` and `GET /api/admin/me`, the console at `/admin/`, the root's redirect and
`GET /metrics`. They are not lines of the table; the document is a client's, and a client never reaches them.

## Not in v1

- **CORS** — a bearer token has no place in a browser; the door sends no `Access-Control-*`
  header.
- **Rate limits** beyond the login's (SECURITY.md) and **a token's webhook**: nothing is pushed
  (`docs/mcp.md` §6a); an automation polls `GET /changes`.
- **The installation's routes**, which stay under `/api/admin` alone behind `admin`: tokens,
  the login, status, stats, the query log, the audit log, the pulse, a bundle's link graph (the Map's read),
  the task board and its move, the reorder, the creating and the deleting of a bundle, and the
  reviewed set — a base's regression cases, kept from a logged search (`POST …/eval/cases` takes
  the entry's id, the intended file and its section: a question's text is never sent) and dropped,
  and the review's mark — `POST /api/admin/bundles/{slug}/review/seen` takes the note's path and
  version, the digest of its changed sources as the page carried it, and the word — `confirmed`, or
  `dismissed` (absent: confirmed) — and `DELETE …/review/seen?path=` clears it (404 when no mark
  stands): a mark is for the revisions named alone — the note's version and the digest of
  every source's, compared with what stands at the write (409 when one moved since,
  and nothing is written; a candidate is marked whole or never) — until the note or a source is written or a source is deleted: a
  write stands the candidate again, and a deleted source ends the mark — the
  note stands a candidate again while other changed sources remain and leaves
  the review when none remains. The body of a mark is at most 4 KiB: a
  path, a version, a digest and a word — the sources are not sent. No concept is written; the
  audit row (`review.seen`, `review.unseen`) carries identifiers alone.
- **The lease route** (`GET …/lease/{path}`): the answer is the task's own through a claim.
- **`GET /metrics`**, as the login's routes: outside the OpenAPI document. It answers the
  process's counts to a loopback peer alone ([docs/hardening.md](hardening.md), Scraping).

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

## A bundle in and out

MCP is where an agent reads and writes concepts; a whole directory is carried by this door. The two
routes take and give **a tar archive in gzip** — the standard library's `tar` and `gzip`, nothing
else — and nothing else about the bundle changes: **an import over HTTP is a local import**, run on
the archive's files, and **an export over HTTP is what `capsa export` writes into a directory**.

```bash
curl -s -X POST -H "Authorization: Bearer $CAPSA_TOKEN" -H 'Content-Type: application/gzip' \
  --data-binary @smoke.tar.gz 'http://127.0.0.1:8116/api/v1/bundles/smoke/import'
curl -s -H "Authorization: Bearer $CAPSA_TOKEN" 'http://127.0.0.1:8116/api/v1/bundles/smoke/export' -o smoke.tar.gz
```

**The import.** The body is the bundle directory as `capsa export` writes it — the archive of an
export goes back in as it is — or any directory packed the same way (`tar -czf smoke.tar.gz -C
smoke .`). It holds regular files alone: each name relative to the root with `/`, no `..`, no
absolute path, no empty name; a leading `./`, which `tar -C dir .` writes before every entry, is
not part of the name; a directory entry may be listed and is ignored; an entry of any other type
— a link, a device — is refused. The server unpacks the archive into a private temporary
directory and runs the import a directory on the server's disk gets, under the token's name
(`api:<token name>`): the lint and its secret gate, the three ways of a file (kept, stored,
conflict) — and a file that says what a concept in the trash stores, which the import
leaves there, counting it `kept_trashed` and naming it — and one that says what the last import wrote is `kept`,
the concept staying there; a file that differs from both, which differ from each other, is a conflict, which `yes` writes and so brings the
concept back — the lease
rule, the prune and its `yes` are the local import's, and the audit row
reads in the change feed as a local import's — a change of the whole bundle, naming no path. The
query is the command's flags, a boolean `true` or `1` and false otherwise: `prune`, `wrap`, `yes`,
`allow-secrets`, and `exclude` (it repeats). The answer is the import's counts (200). **A prune
that would take more than a tenth of what an import gave is 200 too**: the files are stored and
nothing was deleted; the answer carries `prune.needs_yes` and `prune.would_delete`, and the
caller asks again with `yes`.

**The bounds of an import** — constants of the package and of the document: the body at most
256 MiB as it came and 256 MiB unpacked, at most 100,000 files, a name at most 1,024 bytes. Over
one is **413**: nothing is stored and no row is written. A body that is not gzip, is not a tar
archive or ends early is **400**, as is anything listed above that an archive must not hold: the
lint's gate too — the secret gate refuses before the first write, and `allow-secrets` stores the
archive as written.

**The export.** The answer is the archive, `Content-Disposition: attachment;
filename="<slug>.tar.gz"`, streamed with no temporary file. Unpacked, it is what `capsa export`
writes into a directory: each concept's `<path>.md` exactly as the export writes it (a task
carries its `x-capsa-rank`) and `index.md`, in path order. The vectors sidecar is not carried. The
entries carry no time and the mode `0644`, so the archive of one bundle is the same bytes at every
export until the bundle changes.

The first entry, `.capsa/export.json`, is `{"since": …, "cursor": …, "whole": …, "removed": […]}`:

- `since` — the cursor the export was asked for (`?since=`), `0` for a whole one. Without `since`
  the archive holds every concept and `index.md`, and `removed` is empty.
- `cursor` — the head of the change feed when it was read: where the next export starts.
  `?since=<cursor>` gives what `capsa export --since` writes into an earlier export's directory —
  the concepts the feed changed since, and every concept when the feed showed a change of the whole
  bundle (`whole: true`, after an import) — and `index.md`.
- `removed` — the paths of the concepts a delete took away since that cursor, whose files a
  directory would lose; none in a whole export.

`capsa import` and `capsa export` are clients of the two operations: with `CAPSA_SERVER_URL` set and no database, the commands carry a bundle through them with the same flags and print the same document — the import streams the directory as the archive (a symbolic link refuses it before anything is sent) and its document says `indexing: "server"`; the export unpacks the archive into the directory as the local export writes it, and `--since` is `?since=`. The vectors sidecar is not carried in either direction.


The temporary directory of an import, and how it is protected, is [`SECURITY.md`](../SECURITY.md).
