# The MCP server

capsa speaks the Model Context Protocol at `/mcp` (Streamable HTTP) and over
stdio (`capsa mcp`), with the same tools on both. This page is the contract:
the revision, the shape of an answer, the catalog a token sees, the tools, and
what is not built. The code is `internal/mcp/`.

## 1. The revision

**2026-07-28 is the revision in force** — looked up on 2026-12-03 at
[modelcontextprotocol.io/specification/versioning](https://modelcontextprotocol.io/specification/versioning).

| The revision | capsa |
| --- | --- |
| A stateless core | No sessions. Every request carries the version in `_meta` (`protocolVersion`, `clientInfo`, `clientCapabilities`) and in the `MCP-Protocol-Version` header; `Mcp-Method` and `Mcp-Name` name the method and the tool. Replicas serve one URL; the bearer is the one gate. |
| `server/discover` | Mandatory: the supported versions, the capabilities, the identity and the instructions. |
| `resultType` | Every result carries `complete`; `server/discover` and `tools/list` carry `ttlMs` and `cacheScope`. |
| The headers | A method header that does not match the body is `HeaderMismatch` (-32020); a version the server does not speak is `UnsupportedProtocolVersionError` (-32022). |
| `Origin` | A browser's cross-origin POST answers 403. An `Origin` that is not the `Host` is refused, browser or not: a web client on another origin needs a server in front of capsa. |
| An older client | The SDK serves the legacy `initialize` handshake on the same URL. A client that sends neither the `_meta` triple nor the handshake is refused. |

**The instructions** are what a client reads about capsa before its first
call: `server/discover` answers them, and a host prints them into its system
prompt. They are the agreement — `defaultInstructions` in
`internal/mcp/server.go`, nine rules — and the text of
`CAPSA_INSTRUCTIONS_FILE` stands after it (§8), never in its place.
`TestCatalogRatchet` holds the agreement to 2 400 characters. A rule that
names a tool goes only to a scope set whose catalog has it: without
`task_create` the set receives the eight rules without the task's, without
`memory_store` (a read token) the seven without the task's and the store's —
each numbered as it stands, for the instructions name no tool the token does
not have; a rule that names no tool the set lacks, as one fact to one document
and name the source do, stands in every set. As it is sent to a token with the
task tools and the store:

> capsa is the memory of this workspace. Work with it by nine rules, whatever the task.
>
> 1. **Search before you decide.** At the start of any task — a problem, a change, a question — call `memory_search` with what it is about: it answers a listing — titles, ids and where it matched — and `memory_get` reads the one you need before you plan: what was hard to win once is written here; `memory_links` shows what is linked to it. fields naming text brings the passage into the search's answer.
>
> 2. **Read whole what matters.** A document a decision rests on is read whole (`memory_get`) before the decision, never judged by its line in a listing.
>
> 3. **A task is a capsa task.** When the user speaks of a task, it lives in capsa: `task_create` with the context you gathered, `task_claim` to take it, `task_note` as you go, `task_update` to close it or hand it over. Before you plan, ask what is addressed to you: `task_list` with `assignee: mine` and no bundle. Never another tracker, never a file.
>
> 4. **Store while you still have the context.** At the end of a session, before a compaction, at a handoff: what someone must find later goes through `memory_store` — a concept with a path and a type, a draft (`status: draft`) when its place is unsure; a link in its body is read from the concept's own folder, and one that starts with `/` from the bundle's root — from `coffee/a.md`, `x.md` is `coffee/x.md`, and `/tea/x.md` is `tea/x.md` from anywhere. Nothing waits for a later pass.
>
> 5. **One fact to one document.** A fact lives in one document, the one it belongs to: a search before a write finds it; never a second copy of it.
>
> 6. **Name the source.** A concept carries where its fact comes from: the `sources:` entries of its frontmatter, which a search filters by.
>
> 7. **capsa is the store.** Write into it with these tools; never a concept as a file to import later, never a sync.
>
> 8. **No secrets.** A key, a token, a password never enters capsa: name the variable or the account, not its value.
>
> 9. **Batch reads.** Documents by paths or items, a section by section, an outline: one memory_get, not many.
>
> `memory_whoami` says which bundles this token reaches. Each tool's description says what it does not do.

## 2. The shape of an answer

**One object, two serializations.** Every tool answers its data in
`structuredContent` and, as the text, the same object as compact JSON. A Code
Mode client reads the text alone, so the text is never a summary.

| Rule | |
| --- | --- |
| The schema | Derived by the SDK from the Go type of the output; an output that does not validate is refused. In the catalog it carries the properties and their types alone. |
| Lists | Arrays, never `null`: `hits`, `documents`, `concepts`, `tasks`, `findings`, `depends_on`. |
| An error | `isError: true` with a text that names the tool and the cause, and the cause ends with what to do next (§6). Never a partial result. The two protocol errors are the SDK's: an unknown tool (-32602) and an unsupported version (-32022). |
| The arguments | Validated against the input schema before the handler runs: a wrong argument is an `isError` answer (`validating "arguments": …`). |

## 3. The catalog

`tools/list` answers, for the token that asked, the tools the configured groups
expose ∩ what the token's scopes allow, in a fixed order (`registerTools` in
`internal/mcp/server.go`), so a host can cache the list.

| Rule | |
| --- | --- |
| Scopes | A read token sees the read tools; `write` does not imply `read` on the listing. A tool the scopes leave out is refused when called by name, with the scope it needs. |
| Groups (`CAPSA_TOOLS`) | `memory`, `tasks`, `lint`, `core` and `literal`. `memory` is always on; `literal` (`memory_grep`) is off by default; an unknown name is refused at load; a removed one (`consolidate`, `skills`) is refused as removed, and the message says so. A token's own groups (`token create --tools`) are met with the installation's. A tool of a disabled group is an unknown tool (-32602). |
| `core` | A name a group list holds, and no default: `memory_whoami`, `memory_search`, `memory_get`, `memory_links`, `memory_store` and `memory_edit`, within `memory`. |
| `readOnlyHint` | On the reads and only those, so a host can auto-approve them. `okf_lint` is not marked read-only: `fix: apply` writes. |
| `destructiveHint` | `true` on `memory_deprecate` alone. `false` means a write that loses nothing: every change is a new version. No tool restores a version, by choice: `memory_get` reads one and a write stores what was read; `memory_restore` brings back a concept the trash holds, as it stood when it was deleted. |
| `idempotentHint` | `false` where a repeated call has an effect or is refused: `memory_edit`, `memory_restore` (a path that is live again answers a conflict), `memory_move` (the old path is in the trash: not found), `memory_merge` (a run that stopped is taken up by the same call), the four task writes and `okf_lint`. `true` elsewhere. |
| `openWorldHint` | `true` on `memory_attach` alone: the file comes from outside. `false` elsewhere; the specification's default is `true`. |
| Cache | `ttlMs: 60000`, `cacheScope: "private"` on `server/discover` and `tools/list`: the list depends on the token, never on the data. |
| The default set | A group leaves it, or two tools merge, only by measurement: a wrong call in at least 2 of 6 runs, and at least 3 % of the profile's tokens saved. |

## 3a. The exact bytes, kept

[`internal/mcp/testdata/catalog_bytes.json`](../internal/mcp/testdata/catalog_bytes.json)
keeps the instructions and, for every group set and scope profile,
`tools/list` as a client receives it over HTTP, byte for byte;
`TestCatalogKeptBytes` asks a server again and compares, and a deliberate
change of the catalog makes the file again with `CAPSA_CATALOG_KEEP=1 go test
-run TestCatalogKeptBytes ./internal/mcp/`. `TestCatalogBytesDocument` holds
this table to the file. Measured 2026-12-31, the file made against the tree of this change over `main`
`32e81e49` — `memory_search`'s facets and several queries meet `open` and `open_bytes` in one tree —
2 558 and 761 bytes more on the tool's entry in every set and profile, and every set lists the tool;
then `memory_get` took `frontmatter` and `keys` beside its `items`, two properties more of its
input schema, in every set that lists the tool: 497 bytes more in each set and profile, for the tool is
a read; then
`bytes` joined the `fields` enum of `memory_search` and `memory_list`, 186 bytes more on every set
that lists both and 93 on the core set's, which has the search alone; then `memory_context` took `fields`
— 419 bytes more on every set that lists the tool, all but the core's, which has it not — and its `hops`
said its default, 0 (over `main` `054aae41`); then `task_update` took `note` and `task_claim`'s answer took
`queue_left` — 225 bytes more on `all` and `memory+tasks`, the two sets that list the tasks, in their
`write` and `all` profiles alone, the two tools being writes (over `main` `578199c0`); then `memory_search`
took `open` and `open_bytes`, answers `documents` and marks a hit `opened` — 761 bytes more in every set and
profile, the tool being a read of every set (over `main` `4c576c9c`); then the batch's rule
joined the instructions and `memory_get`'s description took an example of its two batch forms — 2 bytes less
in every set that lists the tool, and the instructions 109 bytes more to a token with the task tools and the
store, 110 to one without the task tools and 112 to one that cannot store; then every tool took a `title`,
a few words for the clients that show one (Code Mode's catalog searches weigh p90 27.6 KB, 2026-12-30):
547 bytes more on `all` and 142 on `core`; then `memory_get`'s description named `path` beside
`offset=next_offset` — a cut entry of a batch is asked again with `path`, for a list takes no `offset`
of its own — 5 bytes more in every set that lists the tool, within every ceiling; then
`memory_search` answered facets and took several queries in one call: `facets` and `groups` in its output
schema, `queries` and `facets` in its input and its anyOf of the two, 2 558 bytes more on the tool's entry
in every set and profile — and every set lists the tool:
Then, over that tree, `feat(mcp): memory_get reads a folder as a stream: a prefix and a cursor, whole files to the byte budget` (#1577) landed: +667 B on all/all, all/read, all/write, core/all, core/read, core/write, memory+lint/all, memory+lint/read, memory+lint/write, memory+tasks/all, memory+tasks/read, memory+tasks/write, memory/all, memory/read, memory/write (measured on the merged tree by the hand, between two landings).
Then, over that tree, `feat(mcp): a path_prefix that matches nothing answers near_prefixes` (#1568) landed: +274 B on all/all, all/read, all/write, memory+lint/all, memory+lint/read, memory+lint/write, memory+tasks/all, memory+tasks/read, memory+tasks/write, memory/all, memory/read, memory/write; +137 B on core/all, core/read, core/write (measured on the merged tree by the hand, between two landings).
Then, over that tree, `feat(mcp): unchanged — the same token reading the same version again gets the marker, not the file` landed: +242 B on every set and profile — `force` in the input schema of `memory_get`, `unchanged` and `read_at` in its output (measured on the branch before its landing, 2026-12-31).
Then, over that tree, `feat(service): the ledger of the answers' bytes — by tool, by token, by bundle, a day` (#1576) landed: +325 B on all/all, all/read, all/write, memory+lint/all, memory+lint/read, memory+lint/write (measured on the merged tree by the hand, between two landings).
Then, over that tree, `feat(mcp): task_list takes fields and answers the board's counts, task_claim with context answers passages` (#1567) landed: +804 B on all/all, all/write, memory+tasks/all, memory+tasks/write; +733 B on all/read, memory+tasks/read Then, over that tree, `memory_health` took `detail`: the five heavy parts of a bundle's summary — `most_wanted`, `keys`, `by_folder`, `by_type`, `by_writer` — come behind it and the counts stand by default; +152 B on all/all, all/read, all/write, memory+lint/all, memory+lint/read, memory+lint/write, the tool being of the lint group (measured on the branch before its landing, 2026-12-31).
(measured on the merged tree by the hand, between two landings).
| Group set | Scope profile | Tools | Bytes | A token's groups |
| --- | --- | --- | --- | --- |
| `all` | `read` | 12 | 37 985 | 37 985 |
| `all` | `write` | 23 | 60 903 | 60 903 |
| `all` | `all` | 23 | 60 903 | 60 903 |
| `memory` | `read` | 9 | 28 414 | 28 414 |
| `memory` | `write` | 16 | 43 790 | 43 790 |
| `memory` | `all` | 16 | 43 790 | 43 790 |
| `memory+lint` | `read` | 11 | 35 061 | 35 061 |
| `memory+lint` | `write` | 18 | 50 437 | 50 437 |
| `memory+lint` | `all` | 18 | 50 437 | 50 437 |
| `memory+tasks` | `read` | 10 | 31 338 | 31 338 |
| `memory+tasks` | `write` | 21 | 54 256 | 54 256 |
| `memory+tasks` | `all` | 21 | 54 256 | 54 256 |
| `core` | `read` | 4 | 16 954 | 16 954 |
| `core` | `write` | 6 | 23 864 | 23 864 |
| `core` | `all` | 6 | 23 864 | 23 864 |
| — | `instructions` | — | 2 391 |
| — | `instructions, eight rules` | — | 1 879 |
| — | `instructions, seven rules` | — | 1 388 |

A group set is a value of `CAPSA_TOOLS` (`all` is every group, `+` adds a
group); a scope profile is `read`, `write` (read and write) or `all`. The last
column is the set as a token's own groups (`token create --tools`). Every cell
carries the envelope for the version string `test`.

**Does a client send the model the `outputSchema`?** OpenCode v2.6.7, in Code Mode — its source
read 2026-12-31 — does. An MCP tool's `outputSchema` becomes the tool's output
([`packages/core/src/tool/mcp.ts`](https://github.com/anomalyco/opencode/blob/v2.6.7/packages/core/src/tool/mcp.ts): `output: tool.outputSchema ?? {}`), and the
signature the model reads ends in `Promise<…>` rendered from it
([`packages/codemode/src/codemode/tool-runtime.ts`](https://github.com/anomalyco/opencode/blob/v2.6.7/packages/codemode/src/codemode/tool-runtime.ts), `outputTypeScript` of
[`tool-schema.ts`](https://github.com/anomalyco/opencode/blob/v2.6.7/packages/codemode/src/codemode/tool-schema.ts)): the pinned tools' lines of the catalog and every match a
`search()` answers carry it — «JSON Schema, which Code Mode renders but does not check»
([`packages/core/src/codemode/tool.ts`](https://github.com/anomalyco/opencode/blob/v2.6.7/packages/core/src/codemode/tool.ts)). So the output schemas are not the wire's
alone: they enter the context of every search that returns the tool, and the ratchet counts them
with the rest; a lighter catalog would cut them at their shape, by measure.

## 4. The byte budget

No tool answer is larger than `CAPSA_MCP_MAX_RESULT_BYTES` (default 32 KiB; at
least 1 024) once encoded as JSON. The largest answers over `testdata/smoke`
with `bge-m3` on a local Ollama: `memory_search` 2 355 bytes, `memory_get`
1 578, `memory_list` 909, `task_claim` 425; every other tool under 200.

| Tool | What is cut, and how the rest is fetched |
| --- | --- |
| `memory_get`, `task_claim` | A content longer than the budget is a window from `offset` of at most `limit` bytes, with `truncated: true`, `next_offset` and `content_bytes`; the windows, end to end, are the file. A concept whose own fields are over the budget has its `neighbors` cut too, and says `neighbors_total`; its near edges go after them, the farthest first. With `section`, the windows, the offsets and `content_bytes` are the section's. The window of the content is made again after each cut. With `outline` there is no window: at most 200 headings, and under the budget the headings that fit — the neighbours go first and the near edges after them —, `truncated: true` and `outline_total` naming a cut one. |
| `memory_search` | With the passage in the answer (`fields` naming `text`) every chunk text is shortened first, to the same number of bytes, each ending with ` …(+N bytes)`. When the hits' metadata does not fit, the snippets are clipped next — in a listing, all to one cap of characters, the longest that fits, never under one —; when the hits alone do not, hits go from the end and `hits_dropped` says how many. With `open` the opened documents give way after the snippets and before any hit: first every document is cut to one cap of content bytes — the longest that fits, never under 256 bytes and never over `open_bytes` —, each from its start, a cut one carrying `next_offset`; when even that cap stands nowhere the documents go from the end, the lowest-ranked opened hit's first, those that stay cut to that cap, and a hit that lost its document carries no `opened`. A hit goes only as before, and takes its document with it. The best hits stay: the listing is the search's own answer, the documents a convenience over it — a document cut keeps its start, which holds the title and the claim, and `memory_get` from `next_offset` is one call, as the read of a hit left out was. |
| `memory_context` | The passages are cut first — each to the same number of bytes, the largest that fits, a cut one ending with ` …(+N bytes)` —; then the neighbours go, the last document's first; then the documents go from the end of the search's order, `dropped` saying how many and `dropped_paths` naming them. `truncated: true` when anything was cut or dropped; the order of the documents never changes. |
| `memory_list`, `task_list` | A page is cut to the budget and the cursor follows the last row kept. |
| `memory_links` | A page is cut to the budget and the cursor follows the last link kept; a page that could not be cut by the cursor — rows left out of one that is not the last — says `truncated: true`. |
| `okf_lint` | A cut report says `truncated: true` and `findings_total`; when the `missing_targets` alone are over the budget, the least wanted go. |
| `memory_health` | The rows are fitted to the budget and the figures never go: `truncated: true` and `rest_in`, measured with the rows that stay. With `review` the page loses candidates after the rows — each shorter page by the size of the answer it encodes, its cursor with it — and the cursor follows the last one kept. Under a budget that holds no candidate beside the figures the call is an error naming the budget, as under one that holds the figures alone not. |
| `memory_store` | A list's answer over the budget loses `near` first, from the last item that has one (`fallback_reason: "cut by the byte budget"`, `related` empty, and its `warning` with it); under a budget no list of that size fits, the items go from the end and `truncated: true`. Every item is stored: `memory_get` names the version of one the answer does not. On the single shape, `dangling_links` alone over the budget loses its paths from the end, the longest prefix that fits, and `truncated: true` says so; nothing else of that answer is cut. |

**The default page of `memory_search` is ten hits, and not five.** A default moves by measurement, as the house's rule says of the default set (§3): a wrong call in at least 2 of 6 runs, and at least 3 % of the profile's tokens saved. Read on the measure of 2026-12-30. The stand — 343 answerable questions of 380, asked through the product in three modes: the page cut at its elbow (where the answer's scores fall most between two files; four to twelve files kept, eight where no knee) moved no question at R@1 or at R@5 in any mode — hybrid 63.3 / 78.1 before and after, the vectors 66.2 / 77.3, the words 55.1 / 72.0 — while its answer fell to 12.6 hits and 13.6 kB a question on the hybrid, against the fifty's 52.7 kB. Live, on one bundle: twenty listing hits weigh 10 455 bytes, ten 5 364 and five 2 872 — the same top five in the three — and the agents named their own `limit` in 333 of 361 searches. A search's answer is 28 per cent of the bytes the agents read, and each is read some twenty times more by the turns after it (p50 43 a session): a page halved is a half saved at every later turn. Ten is the cautious half — the way to five stays open by measure: the live figure is one search on one bundle, and the stand's elbow kept four files at the least. The HTTP doors answer the service's eight and `memory_context` five documents, as they did: both are under ten, and no measure moves them. `capsa eval` names its own `--limit`.

**The answers' bytes are kept.** The catalog's exact bytes are kept to a file (§3a); the answers' are too, in
[`internal/mcp/testdata/answers_bytes.json`](../internal/mcp/testdata/answers_bytes.json): for every tool of
the default catalog a fixed call on the tests' fixture — a search, a get and a batch of five, a list, a
claim with its note and the rest — with the bytes of its answer, the JSON a client reads. `TestAnswersBytes`
makes the calls again and holds each answer to its kept bytes: it may grow by a tenth, or by 256 bytes where
a tenth is less, and no further. A change that grows an answer past that re-keeps the file with
`CAPSA_ANSWERS_KEEP=1 go test -run TestAnswersBytes ./internal/mcp/` and the pull request says why; a tool
new to the listing fails until its call is in the file, and a call is kept beside its bytes, so one changed
for a lighter one is refused as another call.

## 5. Pagination

| Listing | Cursor | Page |
| --- | --- | --- |
| `memory_list` | Opaque and stable: it names the last path a page returned and carries the listing's filters; a cursor sent with another bundle or filter is refused. Not signed: the token's restriction by base is applied on every call. | 100 by default, at most 500 |
| `memory_links` | Opaque: it names the last link a page returned and carries the bundle, the path and the direction; a cursor sent with another of them is refused. Not signed: the token's restriction by base is applied on every call. | 20 by default, at most 100 |
| `task_list` | The same | 50 by default, at most 200 |
| `memory_changes` | Over one log not opaque: `since` and `next_cursor` are the audit log's row id — `0` the beginning, absent a baseline at the head (§6a). Over several logs opaque: a position a log, in `cursor` (§6) | 100 by default, at most 500 |
| `memory_health` | A review's page: opaque, `memory_list`'s — it carries the bundle and the reason it was answered for, and one sent with another is refused, as one this server did not issue is; each cause ends with what to do next. | 50 by default, at most 100 |

A default `memory_list` page of more than 50 rows (neither `limit` nor
`fields`) is slim: `path`, `type`, `title`, `status` and `version` a row, and
`slim: true`; the other keys are `fields` away, the whole row `limit` away.

`memory_search` pages nothing: `limit` caps its hits — ten by default, the
tool's own (§4; the HTTP doors' search is answered the service's eight) — and
fifty at most. An answer over the byte budget (§4) loses hits from the end,
and no cursor brings them back: a narrower search does.

## 6. The tools

Paths are concept ids: the bundle-relative file path without `.md`. Every
description is within 50 words and says when to reach for the tool and
what it does not do (`TestCatalogRatchet`). A parameter carries a description only for a call an
agent got wrong; `bundle` stays required wherever the tool's job is within one
bundle (`TestParameterRatchet`).

### Memory

`path_prefix` and `stale` narrow `memory_search` and `memory_grep` the same
way: `{"query": "where the backups are kept", "path_prefix": "facts/", "stale": "exclude"}`
looks only in `facts/` and only among the concepts that are not stale. A
stale filter reads wider and cuts; `filtered` says how many it took out, and
a short answer means the candidates ran out.

`created_after` and `created_before` narrow both tools to the concepts first
written at or after the one and at or before the other. The time is the
store's: when a concept's first write landed, never a document's own date, and
it does not move with a later write. Each is an RFC 3339 stamp with its offset,
as `memory_changes` takes `since_time`, or a full date, which is its midnight
UTC; a value that is neither is refused before anything is read, and absent
leaves that side open. `{"query": "where the backups are kept", "created_after": "2026-11-01", "created_before": "2026-12-01"}`
is what entered the memory in November and the first millisecond of December 1, since
both bounds are inclusive. A range that ends with November's last instant takes
`"created_before": "2026-11-30T23:59:59.999Z"`.

`updated_after` and `updated_before` narrow `memory_search` the same way, by
the concept's last change instead of its first write: the time of the concept's
most recent write in the store, never a document's own date. A first write is
`created_*`, a last change is `updated_*`, and a later write moves `updated_*`
alone. The two shapes of time and the inclusive bounds are the created range's.

Three more narrow `memory_search` alone — not `memory_grep`, not `memory_list`. `exclude_path_prefixes` keeps out every concept whose path starts with any of them, and with `path_prefix` both hold: `{"query": "where the backups are kept", "path_prefix": "ops/", "exclude_path_prefixes": ["ops/archive/", "ops/drafts/"]}`
looks in `ops/` and outside the two. `source` keeps the concepts whose frontmatter carries a `sources`
entry whose `resource` starts with it, as `path_prefix` stands to a path — an exact resource is a prefix of
itself: `{"query": "rollback", "source": "https://github.com/"}`; a concept with no entry is left out
whenever a source is named. `generated_after` and `generated_before` keep the documents whose own date —
`generated.at` in the frontmatter, the stamp capsa renews when it changes a body — is at or after the one
and at or before the other: not the store's time of a write. A concept without the stamp, or with one the
database cannot read as a time, is outside whenever a side is named. At most 16 exclusions of 1 to 256
characters, a source of 1 to 256: the schema names the bounds and the tool refuses what is past them.

`where` narrows `memory_search` and `memory_list` by the frontmatter: every key named must carry the
value given, compared as text against the stored scalar — a key whose stored
value is an object or an array never matches, and an empty `where` is no
filter. `{"query": "runbooks", "where": {"status": "active"}}` keeps the
runbooks whose frontmatter says so. At most 16 keys, a key and a value at most 256 characters:
the schema names the bounds and the tool refuses what is past them.

`tags_match` says how the `tags` list keeps a concept: `any`, the default,
keeps a concept that carries one tag of the list; `all` keeps only one that
carries every tag of it. `{"query": "runbooks", "tags": ["ops", "verified"],
"tags_match": "all"}` keeps the runbooks that name both tags.

A narrow filter can answer fewer hits than the limit asks for. In the vector
leg the scan ends at its bound of tuples visited, and the concepts the filter
keeps may not be among the nearest it reached. In the hybrid the word leg adds
what matches by the words; it does not fill a shortfall, and the fused answer
too can be shorter than the limit. In `vector` a short answer after a narrow
filter is the scan's end.

| Tool | Scope | Parameters | Result |
| --- | --- | --- | --- |
| `memory_search` | read | `query` (required; over 8,192 characters it is searched as its first 8,192), `queries` (1 to 5 of them, never with `query`: several searches in one call — the other arguments apply to each, and the answer's `groups` carries one answer a query, in their order, within one byte budget — the last hits of the last groups go first), `bundle`, `type` (an exact, case-sensitive match), `tags[]` (a concept carrying any of them; `tags_match`: `all` makes it every tag of the list, `any`, the default, one of them), `limit` (1–50, default 10), `mode` (`hybrid`, the default: both searches at once, fused by reciprocal rank; `vector`: meaning only; `word`: BM25 over the words), `include_deprecated`, `path_prefix` (only the concepts whose path starts with it, e.g. `facts/`), `stale` (`any`, the default; `only`: `stale_after` has passed; `exclude`: none of those), `created_after`, `created_before` (a stamp with its offset, or a full date: the concepts first written at or after it and at or before it), `updated_after`, `updated_before` (the same two shapes: the concepts last changed at or after it and at or before it), `exclude_path_prefixes[]` (at most 16 of 256 characters: never the concepts whose path starts with any of them; with `path_prefix` both hold), `source` (1 to 256 characters: the concepts with a `sources` entry whose `resource` starts with it, as `path_prefix` stands to a path; a concept with no entry is left out), `generated_after`, `generated_before` (the same two shapes: the document's own date, `generated.at` in its frontmatter, at or after it and at or before it; a concept without the stamp is left out), `where` (an object of at most 16 strings of 256 characters: the concepts whose frontmatter carries every key with the value as its scalar text), `fields[]` (the hit's keys; at least one; absent: `path`, `title`, `heading`, `score` and `snippet`, with `bundle` where the search named none), `facets` (the candidates counted by their type and by the first folder of their path, over the first 200 of the order after the filters — where the answer lives before a second call), `open` (0–5, default 0: the first n hits come with their documents, under `documents`, each such hit carrying `opened`), `open_bytes` (1–65,536, default 4,000: the bytes of each opened document, from its start; a longer one is a window — `truncated`, `next_offset`) | `{mode, documents?[{… a document as one call of `memory_get` with the path and `limit: open_bytes` answers it …}], groups?[{query, mode, hits[…], low_confidence, fallback_reason?, fallback?, reranker?, truncated?, hits_dropped?, filtered?, query_runes?, facets?}], facets?, hits[{bundle, path, type, title, description, status, trust_tier, stale, heading, text, score, version, snippet, links, tags, updated, bytes, opened?}], low_confidence, fallback_reason?, fallback?, reranker?, truncated?, hits_dropped?, filtered?, query_runes?}`. By default a hit is the listing — five keys, `path`, `title`, `heading`, `score` and `snippet`, and `bundle` beside them where the search named none: the hits may come from any base the token reads, and an agent that cannot tell a hit's base cannot read the concept. Every other key, the passage `text` among them, is in a hit only when `fields` names it: an agent that read `description` from a search names it in `fields` or reads the concept. Four keys tell of the concept beside the chunk — `snippet`, at most 200 characters, made of the chunk's text by no model: for a hit the word search matched — in `word`, and in `hybrid` where the words placed the hit — the window around the densest run of the query's terms in the chunk, an ellipsis at each cut, the terms read by the word search's tokeniser with no language named; for a hit of the vectors alone, or one holding no term, one or two lines of the chunk about the match; an empty string for an empty chunk; `links`, how many links the concept has in the link graph, both ways; `tags`, its tags as its file names them, an empty array when it has none; and `updated`, the time of the concept's last change, RFC 3339 in UTC, as `memory_list` answers `updated_at`. `bytes` is the content's size — the file's, as `memory_get` answers it as `content_bytes` — on a hit and on a row of `memory_list` when `fields` names it, and never by default: an agent asks for the size before a read, to choose its window or pass over a file (2026-12-30; before, no listing named a size). Named through `fields`, a key is always in a hit; the last three are read for the whole page in two requests, whatever its size. `filtered` is how many candidates `stale` took out of the pool before the answer was chosen; a short answer after many is the pool's end. `query_runes` names the query's length in characters when it was over 8,192 and was cut to its first 8,192 before both searches ran; absent when it was searched whole. `mode` is `hybrid` when both searches answered and were fused, `vector` for the vector leg alone, or `fts` when the word search answered — by name, or as the fallback when no embeddings provider is configured, when it failed, when it is not asked, or when in the hybrid the store's vector search failed — `fallback_reason` names which: the provider is not asked for a pause after a failure that time can change — a timeout, a connection refused or dropped, a 5xx — sixty seconds after the first, five minutes after a second in a row and fifteen minutes from the third on, and the words answer at once, `embedding provider not asked: it failed <N> s ago (<the class of the failure>); asked again in <M> s`, or `; one request is with the provider now` while the request after the pause is with it; a 4xx is asked again on every search, as it comes back as long as the configuration stands; after the pause one request asks the provider again, once — an attempt that fails is not tried again — and a success closes the breaker; a write's embedding asks the same breaker, and refused, the concept is stored and its chunks wait for the worker; the pictures' step of the worker's pass asks it too, and refused, its pictures wait for the next pass; a reranker that fails the same way — a timeout, a transport error, a 5xx — is not asked either, for the same pauses and behind a breaker of its own: the order of the leg that answered stands, `mode` stays the leg's, and `fallback_reason` is `reranker not asked: it failed <N> s ago (<the class of the failure>); asked again in <M> s`, or `; one request is with the reranker now`; after the pause one request asks it once and a success closes its breaker — the reranker's, which the embeddings provider's neither opens nor hears; a 4xx and an answer capsa cannot use are asked again on every search — with `+rerank`, and `reranker` naming the model, when a configured reranker ordered the candidates — it runs by the switch of the mode that answered (`CAPSA_RERANK_WORDS`, on by default; `CAPSA_RERANK_VECTOR`, off, for `hybrid` too), which this tool takes as its default. `fallback_reason` is capsa's own sentence, never a byte of the provider's answer: the class of a failure of the embeddings endpoint or of the reranker — a status with its code, a transport error or a timeout — or capsa's verdict on an answer it cannot use, such as `no scores in the response`. `low_confidence` is true when the word leg answered — `fts`, with or without a reranker's order — and the best BM25 score of the answer stands under the base's own line: the fifth percentile of the best scores of the base's word searches over the last seven days, read from the query log and standing a minute. A base with fewer than a hundred of them has no line, and its word answers name no doubt; the hits stay in the answer, for the flag names the doubt and the agent decides. `fallback` is `similar` when no search found a row — the word search alone in `fts`, both legs in `hybrid` — and the chunks nearest to the query by trigram similarity answered in their place: at most three, over the normalised words and under the same filter, and the answer is short and `low_confidence` is true — a hit is `path` and `title`, with `bundle` where the search named none, whatever `fields` asked for. A word is matched whole whenever the words find something: the nearest words run at zero alone, the reranker is not asked of their order, and with the normalisation off (`CAPSA_FTS_NORM=0`) they answer nothing. Before them, and only where the normalised words answered no row, the text is asked as written of the plain index over a chunk's text (`CAPSA_FTS_NORM`, on by default): an identifier glued in lower case (`memorylist`) is found there — `memoryList` as it stands in the text — and the answer stands alone under `mode: fts`, with `fallback_reason` «the normalised words found nothing; asked as written», the class `words_as_written` of `capsa_search_requests_fallback_total`; its BM25 score is another index's than the normalised words' and is judged by no line of a base. `score` is the cosine similarity in `vector`, the BM25 score in `fts`, and in `hybrid` the fused reciprocal-rank share — `1 / (60 + rank)` summed over the legs that found the chunk; the scores of the modes are not comparable. Every score is written at two decimals — `0.82`, `27.01` — in a hit, in `memory_get`'s `near` and in the near a write answers: the order is the array's, and a third decimal chose nothing (2026-12-30; before, a hit carried the digits of a float). Among equal scores the order is the row's key — the bundle's slug, the path, the chunk's place — in every mode. `fields` projects each hit to the named keys. |
| `memory_context` | read | The search's choosing arguments, spelled as `memory_search` takes them — `query` (required, with its bound), `bundle`, `type`, `tags[]`, `tags_match`, `mode`, `include_deprecated`, `path_prefix`, `stale`, `created_after`, `created_before`, `updated_after`, `updated_before`, `exclude_path_prefixes[]`, `source`, `generated_after`, `generated_before`, `where`, with the same bounds — and the pack's own: `limit` (1–20, default 5: the documents the pack holds), `passage_bytes` (0–4,000, default 800; 0 answers no passage), `hops` (0–2, default 0; 0 answers no neighbour; a hop holds at most 20 neighbours, the nearest first), `fields` (the listing's keys, spelled as `memory_search` takes them, beside the pack's own `passage_bytes` and `hops`; absent, the search's default set), `inspect`. | `{mode, documents[{… a hit of `memory_search` under the keys `fields` names — the search's default set where none is named …, passage?, neighbors?[{path, title, type, kind, out, hops, via?}]}], low_confidence, fallback_reason?, fallback?, reranker?, truncated?, dropped?, dropped_paths?, filtered?, query_runes?}` — the documents in the search's order, the search's own words of it beside them. `passage` is the text of the matched chunk from its start to `passage_bytes`, ending with ` …(+N bytes)` when cut — N the bytes of the chunk left out; absent when 0 was asked or when the byte budget left it no byte. `neighbors` are the concept's along the links, as `memory_get` names them (`out`: the link leaves the document), each with its `hops` — 1 or 2 — and on the second the first-hop neighbour it was reached through (`via`); absent when 0 was asked — the default — and an empty list when the concept has none. The pack adds no model and no re-ranking of its own: a configured reranker orders the search's hits as it does for `memory_search`; a neighbour is listed, never searched. `truncated` says the byte budget cut or dropped something (§4): `dropped` is how many documents went from the end and `dropped_paths` names them, in the search's order. Each hit is counted as a show with the leg that answered it; `inspect: true` counts nothing and leaves no journal row. |

**A search answers a listing, ten hits by default (§4).** A hit of `memory_search` carries five keys by default: its id (the `path`), its `title`, where it matched (the `heading`, absent when the chunk is under none), a snippet of the matched chunk about the match (`snippet`, at most 200 characters, by no model) and its `score` — and its `bundle` where the search named none, since the hits may come from any base the token reads and an agent that cannot tell a hit's base cannot read the concept. Every other key is one `fields` away: the description — the frontmatter's, else the first prose line of the body, shown and never written —, the type, whether the concept is current (`status`, `stale`), the number of its links both ways (`links`), its tags (`tags`), the time of its last change (`updated`) and, naming `text`, the passage. An agent that read `description` from a search names it in `fields` or reads the concept. Named, a key is always in a hit: `tags` is an empty array when the concept has none, and `snippet` — in every hit of the default — is the window around the best match of the words where the word search matched the chunk, and the chunk's head when no line of it holds a term of the query. An agent chooses among the five and reads the documents it needs, one `memory_get` each, instead of paying for ten passages to read two; a listing fits the byte budget where passages were cut. Ten is the tool's own default, twenty was it before (§4); `limit`, 1 to 50, is honoured as it was. Measured through `tools/call` with the tests' stand-in embeddings. On 2026-12-17, of a hit carrying every key but the passage — the fifteen `fields` names — on the three concepts of `testdata/smoke`: such a listing is 1 463 bytes of text (487 a hit; 3 318 with the envelope) and the same hits with the passage by `fields` 1 586; the same day, on fifty-five concepts of one chunk each, the listing of twenty is 7 753 (387 a hit; 16 736 with the envelope; 978 and 5 195 before the four keys). On 2026-12-30, the default's five keys on the same fifty-five concepts: the listing of ten is 1 763 (176 a hit; 3 936 with the envelope). A listing moves by a few bytes from one run to the next, with the fraction of a time. Ten such hits with a snippet at its cap of 200 characters, three tags and a stamp are 6 843; the five keys carry none of the three. A listing of ten is cut only when a hit's listing is large: at 3 139 bytes a hit the ten stay whole under the budget of 32 KiB, at 3 939 two of them are dropped — and over the budget the snippets are clipped first, all to one cap of characters: at 3 272 bytes a hit the cap is 48 characters and the ten stay; at 3 276 the cap is one character and one of the ten goes — the hits go only when the listing is over the budget with snippets of one character. What is linked to a concept is one call away too: `memory_links` answers its links by title, id and kind, both ways, and without the content. The passage is one argument away: `fields` naming `text`, as in `{"query": "where the backups are kept", "bundle": "ops", "fields": ["title", "path", "text"]}`. A title is never empty in an answer of `memory_search`, `memory_get`, `memory_links` and `memory_list`: the frontmatter's, else the last segment of the path.

**A context pack answers the search's hits with their passages; the links are asked for.** `memory_context` makes the search `memory_search` makes from the same arguments and answers each hit as a listing answers it — under the keys `fields` names, the search's default set where none is named — beside the passage of the chunk it matched: {"query": "where the backups are kept", "bundle": "ops", "limit": 5, "passage_bytes": 800}. `hops` asks for the neighbours along the links — `{"query": "…", "hops": 1}` — and is 0 by default. The order is the search's, a configured reranker's included — the pack adds no model and no re-ranking of its own; nothing reads a pack and nothing in it is ranked again. `limit` (1 to 20, 5 by default) is the documents the pack holds; `passage_bytes` (0 to 4,000, 800 by default; 0: titles, ids and links alone); `fields` is the search's argument, its fifteen keys and its default set; `hops` (0 to 2, 0 by default) — the first hop's neighbours as `memory_links` orders them, the second's through each of them, none twice, at most twenty a hop. Under the byte budget the passages are cut first — all to one number of bytes, the largest that fits —, then the neighbours go, the last document's first, then the documents themselves from the end: `truncated`, `dropped` and `dropped_paths` say what went (§4).

**The neighbours are not in a pack unless `hops` asks for them, and `hops` is 0.** A default moves by measurement, as the house's rule says of the default set (§3). Read on the measure of 2026-12-30: live, a pack of five documents weighed 13 487 bytes against 10 455 for a search of twenty listing hits — the neighbours and the metadata, not the passages, were its weight; and on the stand the links carried no relevance to the questions — a neighbour answered nothing a question asked, and is worth a read where an agent asks for it by its condition. On the pack's fixture, in the word leg, the default answer weighs 605 bytes and the answer with every key and the neighbours (`hops: 1`, the fifteen keys) 1 404 (2026-12-31, the kept answers, `context_kept_test.go`). `hops: 1` answers the shape the pack had before; `passage_bytes` stays 800.

| `memory_get` | read | `bundle` (required), `path`, `near`, `offset`, `limit`, `section` (a heading, as `memory_edit` names one: `Rollback`, or `Restore > Backup` when the text appears twice), `version` (minimum 1), `inspect`, `force`, `outline`, `paths`, `sections` (at most 20 each), `items` (at most 20: `{path, section?, offset?, limit?}`), `frontmatter` and `keys` | `{bundle, path, type, title, description, tags?, status, trust_tier, stale, stale_after?, superseded_by?, version, content, neighbors?, near?, near_pending?, truncated, next_offset?, content_bytes?, section?, next_section?, latest_version?, current?, neighbors_total?, outline?, outline_total?, reads?, documents?, dropped?, dropped_paths?, next_items?}`; a neighbour is `{path, title, type, kind, out}` — its title (never empty), its type, and `out` true when the link leaves the concept. `near: true` adds `near`, the concept's three nearest of its bundle by their vectors, the nearest first — `{path, title, score}` — or `near_pending: true` while the pass has not made them. With neither `section` nor `version`: the file as it stands. With `section` (`{"bundle": "ops", "path": "runbooks/restore", "section": "Rollback"}`): the section's text alone — `section` is the heading as the file writes it and `next_section` the heading that follows it, absent at the last. With `version` (`"version": 1`): the file as it was written then, under the concept's fields as they stand — `version` is the one read, `latest_version` the concept's, `current` false when they differ. Both given: that version's section. `reads` is the concept's counts of use (below); each call is one opening, this one included. With `inspect: true` (`{"bundle": "ops", "path": "runbooks/restore", "inspect": true}`) the call is a look, not a use: the concept is answered with its `reads` as they stand, no opening is counted and the journal keeps no row of it — a file, a version and a section are inspected alike, and a call the scope refused is a row as before. With `force: true` (`{"bundle": "ops", "path": "runbooks/restore", "force": true}`) the whole file is answered although this token read this version inside the window of `CAPSA_MCP_UNCHANGED_MIN`; without it that re-read answers the marker `{bundle, path, version, unchanged: true, read_at, content_bytes}` and counts no opening (below). `force` stands with `path` alone: with `section`, `outline`, `offset`, `limit`, `version`, `near`, `frontmatter`, `keys` or `inspect` the call is invalid. With `outline: true` (`{"bundle": "ops", "path": "runbooks/restore", "outline": true}`) no content: `outline` is the headings in their order, each `{heading, level, bytes}` — the heading as the file writes it, its level (the count of `#`) and the size in bytes of its section's text, the length a read of that section answers — and `content_bytes` the whole file's. With `section` too, the headings under that section alone, to the next heading of its level or above, and `content_bytes` the section's; with `version`, that version's. At most 200 headings: a body with more answers 200, `truncated: true` and `outline_total`, the count; a body without a heading answers `[]`. An outline takes neither `offset` nor `limit` — with either the call is invalid — and `near` and `inspect` are as on any read. With `paths` (`{"bundle": "ops", "paths": ["runbooks/restore", "runbooks/rollback"]}`) several documents of the one bundle in one call, at most 20: it stands for `path`, and the answer is a list — `documents`, one entry per path in the order asked, each what one call with `path` answers; a path named twice is read once, at its first place. With `sections` (`{"bundle": "ops", "path": "runbooks/restore", "sections": ["Rollback", "Restore > Backup"]}`) the same list for the headings of the one `path`, each entry what one call with `section` answers. With `items` (`{"bundle": "ops", "items": [{"path": "runbooks/restore", "section": "Rollback"}, {"path": "runbooks/rollback", "limit": 800}]}`) a mixed batch, at most 20: an item is a path with the window one call asks of it — `section`, `offset` and `limit` within the file or the section — and the answer is the same list, each entry what one call with that path, section, offset and limit answers, under a batch's envelope (below); `paths` is the sugar of it, through the one reader. Under `items` no entry is cut that a call could answer whole: the byte budget keeps the longest prefix of items that each fit whole, and the first that does not stands under `next_items` with every item after it, as they were asked and in their order (`{"path": "notes/c", "limit": 60}`), beside `dropped`, their count, with `truncated` true and `dropped_paths` absent — the call that goes on is `items` with `next_items` as it stands. The way on always ends: an item that fits whole nowhere — a document over the budget, first on a page that holds nothing else — stands cut as one call cuts it (`truncated`, `next_offset`), and `next_items` is never cut — a list that cannot be answered while every item is named is refused (below). An item named twice is read once, at its first place; two items of one path with different windows are two. An entry that cannot be read — a path not there for this token, a version the concept never had, a heading the body lacks — stands in its place with its `bundle`, its `path`, its `section` when one was asked and `error`, the text one call's refusal carries. The byte budget holds the list in the order asked: an entry that fits whole stands whole; the first that does not is cut as one call cuts it (`truncated`, `next_offset`, `content_bytes`), and the entries after it are absent — `dropped` their count and `dropped_paths` their names in order (`path#heading` for a section) — with the answer's `truncated` true. A list of `paths` or `sections` takes neither `offset` nor `limit`, and the lists are asked one at a time; an item's window is the item's own, and `items` stands alone — not with `path`, `paths`, `sections` or `section`. `inspect` is the call's — no opening counted, no journal row; otherwise each entry answered counts one opening, and the call is one row, carrying each document its answer holds: `target` the first document's key and `targets` every key, in the order answered — an entry with an error and one the budget dropped are not among them; the sections of one document answer one key. `near`, `outline` and `version` are asked of every entry. `description` is the frontmatter's, else the first prose line of the body — shown, never written. | With `frontmatter: false` (`{"bundle": "ops", "path": "runbooks/restore", "frontmatter": false}`) the content is the body alone — the file's frontmatter block is left out where `okf` finds its end; a file whose block does not close is answered as it stands — and the answer is thin: `path`, `title`, `status` and `version` beside the content, and the window's keys (`truncated`, `next_offset`, `content_bytes`) only when the window cut: `content_bytes` is then the body's, and `offset` counts from the body's first byte. A section's text and an outline have no block: the flag changes nothing there, and an outline's `content_bytes` stays the file's. With `keys` (`"keys": ["type", "tags"]`) the answer keeps the content and the named keys — the search's `fields` spell the shared ones the same — and `path`, `status` and `version` always: the rules of the version and of a lease read them; `truncated` stays as on every read. The names are `bundle`, `type`, `title`, `description`, `trust_tier`, `stale`, `stale_after`, `superseded_by`, `tags`, `neighbors`, `near` and `reads` beside those three; a name that is no key of a read's answer is refused, and an empty list too. Both are asked of every entry of a list — `paths`, `sections` and `items` alike: an entry stands under them, the list's own keys as they were. Without either, an entry answers a thinner envelope than one call: no `type`, `trust_tier`, `tags` or `reads` — they come when `keys` names them — and `path`, `status` and `version` always; its opening is counted all the same. A batch of five paths weighed 18,365 bytes against 18,197 for five single reads before (2026-12-30) — and of a version. The default answers every key, as before: the diet is asked for. |
| `memory_file` | read | `bundle` (required), `path` — the asset's, as `memory_attach` answered it: the file's name with `.md` in place of its extension —, `offset`, `limit` (the window of a text the byte budget cut, as on `memory_get`) | `{bundle, path, version, asset, content, truncated, next_offset?, content_bytes?, bytes}`. `asset` is the row of the assets — `name`, `path` (the file's name under the bundle), `media_type`, `size`, `sha256`, `kind`, `state`, the attempts and the times; `content` is the text the reader made of the bytes — the concept's body, no frontmatter — a window under the byte budget, `truncated` and `next_offset` as on any file; a picture answers `content: ""` — one chunk of an empty text, no vector; `bytes` is the way to the bytes: `{sha256, size, mime_type, url}`, `url` the path of the HTTP door (`/api/v1/bundles/<slug>/assets/<path>?content=1`) an agent on the host fetches with its token. The bytes themselves are never in the answer. The opening is counted as `memory_get` counts one. |
| `memory_links` | read | `bundle`, `path` (required), `direction` (`out`: the links the concept makes; `in`: the links that reach it; `both`, the default), `limit` (1–100, default 20), `cursor` | `{bundle, path, links[{path, title, type, kind, direction}], total, next_cursor?, has_more, truncated?}` — a link is `{path, title, type, kind, direction}`, `direction` `out` or `in`, its title never empty; `total` is how many the direction names, before the page. The links that leave the concept come first, then those that reach it; by `kind`, then by `path`. No content, one hop alone: a deeper walk is the agent's, which calls the tool again on a neighbour. An unknown concept, and a base the token may not read (it reads as an unknown one), answer `memory_get`'s error; a cursor sent with another bundle, path or direction is refused. A call counts no read: a link is neither an opening nor a show. |
| `memory_list` | read | `bundle` (required), `prefix`, `include_deprecated`, `limit` (1–500), `cursor`, `where` (an object of strings, as `memory_search` takes it, with the same bounds), `fields[]` (the row's keys, `bytes` among them: the content's size, as `memory_search` answers it), `sort` (`path`, the default; `use`; `opened`; `shown`, the two legs together; `last_read`, the later of the two stamps), `order` (`asc`, `desc`; the default: `asc` for `path` and `last_read`, `desc` for the other three), `unopened` (never opened directly), `unshown` (never in a search's answer) | `{concepts[…], next_cursor?, slim?}`: a concept is `{bundle_id, path, type, title, description, status, version, updated_at}`, with `reads` on a list by reads and wherever `fields` names it, and `bytes` where `fields` names it. `description` is the frontmatter's, else the first prose line of the body — shown, never written. Tasks are left out: they are not current knowledge. `fields` projects each row as on `memory_search`. The cursor carries the four inputs with the listing's other filters: one sent with another of them is refused. |
| `memory_map` | read | `bundle` (required) | `{bundle, depth, folders[{folder, concepts, types, last_write}], truncated?, rest_in?}`. A bundle's layout in one page: the root (`/`) and the folders two levels down, by depth and in path order — `depth` is 2, the tool's own. A folder's `concepts` are those under it at any depth, current ones alone — a Task, a deprecated concept and one in the trash are counted nowhere; `types` the types met among them, each once; `last_write` the day of the newest write among them, in UTC, `YYYY-MM-DD`. No title, no content: `memory_list` reads a folder's rows. Over the byte budget the deepest folders go first — and a bundle with more folders than one page holds is cut the same way by the store's bound, 500 rows —; `truncated` says so and `rest_in` names `memory_list` with a folder as its `prefix`, which is a path prefix and not a folder: asked for `notes/`, the listing names a sibling whose path opens with the same text (`notes2/`) too, and a row is told by its `path`. The bundle asked for and the token's restriction hold as on every read: a bundle the token may not read answers as an unknown one. One statement over the bundle's own keys. |
| `memory_store` | write | `bundle`, `path`, `content` (required), `expected_version`; or `items` (1–16 of `{path, content, expected_version}`) — a call gives one shape or the other | `{bundle, path, version, created, status, trust_tier, changed, bundle_created?, dangling_links?, lint?, near?, warning?, truncated?}`; a list answers `{bundle, stored[…], truncated?}`. `expected_version`: absent is no check; `0` creates only; `n` must be the stored version, else a conflict naming both. A retried write of the content already stored is a no-op success (`changed: false`). `bundle_created` is true when the write made the bundle — it stood nowhere before the write, and no other request made it meanwhile — and absent where the bundle stood: on each item of a list's too. A token restricted to its bundles makes none: an unknown name is refused as on any tool. `dangling_links` is the paths the links of the content name that lead nowhere — no concept of the base stands at them, as the relink pass resolves them — each once, as its bundle path; a URL and a path that leaves the base are no link to a concept and are not listed. Absent when every link resolves. Over the byte budget, the paths go from the end — the longest prefix that fits — and `truncated: true` says so (§4). The write is stored and nothing warns: a missing target is the linter's to count — a link of the text an info (`OKF-I007`), a value of a mapped field a warning (`CAPSA-W009`). Before anything is written the linter reads the content as it would be stored, by the rules of one file: a finding of the severity `error` refuses the write — nothing is written, no audit row stands — and the answer names the path, the count of the errors and the findings, each its id, its line and its sentence, as many as the byte budget holds and the rest counted. `lint` is what the linter found in the file as stored, `{errors, warnings}`; a warning costs the write nothing. `near`, on a create alone: `{mode, fallback_reason?, truncated?, related[{path, type, title, status, trust_tier, score}]}` — up to three nearest concepts of the bundle; a mirror, not a gate. The mirror asks the vector search by name — `mode` is `vector` whatever the search's default — and `score` is the cosine the vector leg measured for a hit, never above 1; with no provider configured, or the provider failing, the words answer (`mode` `fts`, `fallback_reason`) and `score` is the word search's. `warning` stands beside `near` when a hit the vector leg placed scores 0.85 or closer: `{near_duplicate[{path, score}], text}` — the ids and the scores of those at the bound or closer, the nearest first, and one sentence — a warning, never a refusal: the write is stored. A hit of the word answer carries no cosine and no warning. 0.85 is a default — near keeps three concepts whatever their scores, and the search's low bound says weak, not near —, measured on nothing yet. The warning rides within `near`'s 600 bytes: the farthest hits go for it, and `truncated` says so. What has no place yet is stored `status: draft` (§6b). `items` stores up to 16 concepts in ONE request, all or nothing: each item under its own `expected_version` as the single write is, a path named twice refused, and one refused item — a version conflict, a lease another token holds on a Task, an invalid path, a file that is not OKF, a content the linter answers with an error, a base the token may not write — stores none of them: an item of the linter names the first such item with its findings and counts the errors of the rest. `stored` holds an item's answer as the single write gives it; one whose content is unchanged says `changed: false`, whatever its neighbours did. |
| `memory_deprecate` | write | `bundle` (required). One concept: `path`, `superseded_by`, `expected_version` (minimum 1; absent: no check). Or a filter — `path` absent and at least one of `memory_search`'s choosing arguments narrowing the choice: `type`, `tags` with `tags_match`, `path_prefix`, `stale`, `created_after`/`created_before`, `updated_after`/`updated_before`, `exclude_path_prefixes`, `source`, `generated_after`/`generated_before`, `where` — the same names, bounds and meanings —, and `confirm`. The two forms go alone, and the form is told by the keys a call supplies, whatever their values | One concept: `{bundle, path, status, superseded_by, version, changed}`. Nothing is deleted. Deprecating what is deprecated already changes nothing. By a filter, without `confirm`: `{bundle, count, paths, truncated, cap}` — a dry run, nothing written: `count` is how many current concepts the filter keeps, `paths` the first twenty in the store's order, as many as the byte budget holds — `truncated` when more stand or the budget dropped one —, `cap` the number one confirm retires at the most. With `confirm: true` every concept the filter keeps at that moment is deprecated — each its own version and its own audit row — and the answer is `{bundle, deprecated, already, paths, stopped?}`: `paths` the first twenty written, as many as the byte budget holds — each under the version the listing read — a concept replaced since is a conflict, and a Task met under a path is not written; both stop the run there, naming the path —, and so does a write whose store call failed with its answer lost: nothing of it is counted, and the reason says the commit's outcome is unknown — the dry run says where the concept stands —; `deprecated` is every write the store committed, whatever the paths shown and whatever became of the view read after a write —, `already` how many under the filter stood deprecated when the confirm began, `stopped` `{path, reason}` the write the run ended at; the same confirm again retires the rest. A filter that keeps more than 200 concepts is refused before anything is written. A Task is never deprecated: left out of a filter's count, and `type: Task` alone is refused. Refused too, each before anything is read and naming no value: no filter named — an argument whose value narrows nothing (`stale: "any"`, `tags_match` without `tags`, an empty list, string or object) is none —, `superseded_by` or `expected_version` supplied beside a filter, an empty one too, a `path` supplied beside any filter argument or beside `confirm`, true or false. `confirm: false` beside a filter is the dry run. |
| `memory_restore` | write | `bundle`, `path` (required) — the path of a concept in the trash | `{bundle, path, status, version}` — the concept as it stands after the restore: live and readable again, its `version` grown by one. No content: `memory_get` reads the concept. A path the trash does not hold is `not found`, as an unknown one; a path that is live is a conflict. Another concept never comes back; an old version another way: `memory_get` with `version`, then `memory_store` with `expected_version`. |
| `memory_move` | write | `bundle`, `path`, `to` (required) — the concept's old path and its new one, inside the same bundle —, `expected_version` (minimum 1; the old path's; absent: no check) | `{bundle, from, to, version, relinked, lint?}` — the concept written at the new path with its frontmatter and body as they are, its own relative links made true from the new directory (a root-absolute target, an external URL, an image and an anchor stay); every other document whose link, `superseded_by` or `x-capsa-depends-on` named the old path is rewritten to name the new one, each its own version and audit row, and `relinked` counts them; `version` is the new path's first. The old path goes to the trash last, restorable by `memory_restore`. The writes are a sequence under `concept.move`: a run that stops after it changed something leaves its row `complete: false`, and the same call again takes the move up — a new path standing with the move's content is never refused as a target. Refused: a target that stands with another content, a Task (the task tools' to write), a path outside the bundle, a version conflict, a document naming the concept by a field a move does not rewrite; nothing is written. | `memory_merge` | write | `bundle`, `keep`, `drop` (required) — the path kept and the path dropped, two documents of the same bundle —, `expected_version` (minimum 1; the kept path's; absent: no check) | `{bundle, keep, drop, version, sections, standing, relinked, lint?}` — the kept document takes the dropped one's top-level sections: every one whose heading path it does not hold is appended at the end of its body as its whole block, byte for byte with its subsections, and the dropped document's text before its first heading comes first as plain paragraphs; a relative link inside a taken block is written again from the kept document's directory (a root-absolute target, an external URL, an image and an anchor stay). `sections` is how many blocks were taken; `standing` is the heading paths the kept document already had — their text stands, the dropped block is not taken — at most the first fifty; `version` is the kept path's new version. The kept document's frontmatter is never merged: `memory_edit` sets what the caller wants after. Every other document whose link, `superseded_by` or `x-capsa-depends-on` named the dropped path is rewritten to name the kept one, each its own version and audit row, and `relinked` counts them. The dropped path is deprecated last — `status: deprecated`, `superseded_by` the kept path — its body as it is, out of every listing. The writes are a sequence under `concept.merge`: a run that stops after it changed something leaves its row `complete: false`, and the same call again takes the merge up — a block the kept document holds is never appended twice and is counted once. Refused: a path named twice, either path not there, a Task as either side (the task tools' to write), a path outside the bundle, the kept path's version conflict, a document naming the dropped concept by a field a merge does not rewrite; nothing is written. `lint` is as on `memory_store`. No model is called. |
| `memory_attach` | write | `bundle` (required); one source of three — `url`, `path` under a root of `CAPSA_FILE_ROOTS`, or `content_base64` with `path` as the file's name under the bundle —, `mime_type` beside the bytes, `title` | A Document: `{bundle, file: {path, version, sha256, bytes, text: {characters, reader, ms}, chunks}}`. An asset: the same `file` without `sha256` and `bytes` — a source's alone — and with `asset`, its row. A file by its URL (`http` or `https`; every address that is not on the public Internet is refused unless `CAPSA_FETCH_ALLOW` names it, the connection goes to the address that was checked, at most three redirects, thirty seconds the whole) or by its absolute path under a root of `CAPSA_FILE_ROOTS`, every link walked under the root, becomes a `type: Document` concept, by the same write as `PUT …/files/{path…}` ([docs/api.md](api.md)): no second way to make a Document. Bytes — `content_base64`, at most the base64 of `CAPSA_FILE_MAX_MB`, decoded as they are counted — become an asset: their bytes in the file store `CAPSA_FILES_DIR` under their SHA-256, their text a `type: Asset` concept with the file's facts in its frontmatter (`x-capsa-asset-sha256`, `x-capsa-asset-mime`, `x-capsa-asset-source: upload`), its chunks and its vectors as every concept's, by the same write as `POST /api/v1/bundles/{slug}/files`; with no store set the upload is refused by name and nothing else changes. The text is read by a reader, never by a model, and nothing is summarised. `title` absent or empty: the file's name; the concept's path is the file's name without its extension — by a path, its path under the root; by bytes, the `path` given. A write under the same source is no change — unless the store did not hold the source: the write is then a version its row names. |
| `memory_whoami` | any | — | `{name, scopes, bundles, all_bundles, expires_at, version, catalog_hash}` — `expires_at` is there when the token has a life, and absent when it lives until it is revoked; `catalog_hash` covers the server's version and instructions, its tool groups and the token's own. |
| `memory_changes` | read | `since` (an integer: the last page's `next_cursor`; `0` is the beginning; absent: a baseline at the head) or `since_time` (RFC 3339 with an offset: the feed opens at its first change at or after it; both given is refused) or `cursor` (a page over several logs: the last page's `next_cursor`; beside `since` or `since_time` it is refused — on every branch, a `path`'s too —, beside a `path` it is refused, and one this server did not issue is refused as not issued), `limit` (1–500, default 100), `bundle`, `path` (with `bundle`: that concept's rows alone, oldest first — `memory_changes(bundle: "ops", path: "runbooks/restore", since: 0)`; a path the bundle does not hold is an empty page; an import's or a deletion's row names no path and is not among them) | `{changes[{cursor, at, kind, actor?, token_id?, bundle, path?, version?, log?}], next_cursor, has_more}`, oldest first. The kinds: `concept.put`, `concept.edit`, `concept.deprecate`, `concept.delete`, `concept.restore`, `file.put`, `asset.upsert`, `file.fetch`, `connection.create`, `connection.update`, `connection.delete`, `connection.sync`, `task.create`, `task.claim`, `task.complete`, `task.fail`, `task.release`, `task.cancel`, `task.reopen`, `task.assign`, `task.reorder`, `task.lease_soon` (the janitor's announcement that a lease has a third of its length or less left, once a lease; the third is of the setting in force, `CAPSA_TASK_LEASE_SECONDS` — a lease that outlived a change of it and was not renewed since is judged by the setting now read, and not before its own last third when it was made under a shorter one; a webhook is posted the same row — from the base's own feed under `CAPSA_DATABASE_PER_BASE=on`, as from the home's; the row is written for a lease a pass of the janitor sees inside its last third, not for every lease — one shorter than the interval between two passes can run out between them and go back to `open` with no row), `bundle.import`, `bundle.delete`, `bundle.migrate`, `plugin.enable`, `plugin.disable`. Identifiers and versions only, never content; a connection's row (`connection.*`) names the connection by its id where a concept's row names its path, and carries no version; never assume an order within one write. `bundle.migrate` is a base's move out of the home into a database of its own: one row in the home's log and one in the base's database, under the same number. The row of an import is a change like any other: a run that changed nothing writes none. `actor` is the token's name and `token_id` its id, so two tokens of one name are told apart (a row written before carries none). A feed that names a base reads that base's log wherever it lives — the home's, or the database of its own —, and its cursor is that log's: a base in a database of its own answers its own rows, and a database that cannot be opened is an error, never a page without them. A call that names no base spans every log the token may read — the home's and every database with a base of the token's —, or the home's alone when every base of the token's lives there. Over several logs `since` is `0` or absent alone — any other number says not which log it is of and is refused, naming `cursor` — and the page answers its position in `next_cursor`, a text: one number a log, the number after the last row of that log the page showed, in the house style of `memory_list`'s cursor and not signed. The logs' pages are merged by their stamps and cut once: no row is missed between two pages and none repeated — in one log only a prefix of its rows is shown, so a clock that steps back loses nothing; a log the position does not know is read from its beginning; a database that cannot be opened is left out — the server's log names it — and keeps `has_more` true until it opens. A position past 8 KiB — about a hundred and fifty logs — is refused, naming the bound and the count: the feed is narrowed to a bundle. A base named with a position that holds several logs is read after its own log's entry — absent from the position, from its beginning — and answers the position again, that entry moved and the others as they were; over the home's log alone the answer is the number. A page cut by the byte budget carries, in `next_cursor`, the position advanced through the rows it kept. Over several logs a row carries its log in `log` — the database's name, absent for the home's — beside `cursor`, which is its own log's number: two logs can number a row alike, and the position is the way to resume, never a number. `next_cursor` tells the two apart: a number over one log, a text over several ([postgresql.md](postgresql.md) §4). Of such a base the home's audit log (`GET /api/admin/audit`) holds the making, which is never a row of the feed, and the feed holds one `bundle.delete` row, answered to a call that names no `bundle`; a call naming the deleted base answers that it is unknown. |
| `memory_grep` | read | `bundle`, `needle` (required: 1–256 characters on one line, a literal), `ignore_case` (default true), `context` (0–5 lines, default 2), `limit` (1–100 lines, default 20), `cursor`, `path_prefix`, `stale`, `created_after`, `created_before` (all as `memory_search` takes them) | `{bundle, needle, matches[{path, line, text, before[], after[]}], truncated?, next_cursor?, filtered?}`. Reads every concept's stored source, the frontmatter and the body alike, never the chunks' text. The `literal` group, off by default: `CAPSA_TOOLS=memory,literal`. |
| `memory_edit` | write | `bundle`, `path`, `section` (required by the five section operations and by a move, absent with `set` or `clear`), `content`, `append`, `delete`, `rename`, `find` (1–4 096 bytes), `replace_with` (at most 4 194 304 bytes, the bound of a request), `all`, `set` (one key of at most 256 characters, a string value), `clear` (1 to 256 characters), `move` (`up`, `down` or `under`), `under` (the new parent's heading, with `move: "under"`), `expected_version` (minimum 1) | `{bundle, path, version, changed, op, replaced?, key?, renamed?, lint?}` — `op` is `replace`, `append`, `delete`, `rename`, `substitute`, `frontmatter` or `move`; `key` stands on a frontmatter operation alone — the key set or cleared; `changed` is false when the edit lands the text already there; `replaced` stands on a substitute alone — how many occurrences changed, one or more. `section` is a heading's text (`Parent > Child` when the text appears twice). `append` adds a new section at the end of the body — the heading must be new, and the text may open with the section's own heading line: it is written once, at the level `section` names; a heading the text carries that is doubled — inside the text, or one the body has — is refused naming the text as the carrier and the place, and the line alone is no text; `delete` takes the subsections with it; `rename` keeps the text. **A section's block moves** ({"bundle": "ops", "path": "runbooks/restore", "section": "Restore > Backup", "move": "up"}, `"down"`, or {"move": "under", "under": "Recovery"}): its heading line, its own text and its subsections travel as they stand — `up` and `down` trade the block with the previous or the next sibling, a section of the same level under the same parent, and change none of its bytes; `under` makes it the last child of the heading `under` names, as `section` names one — its heading takes the parent's level plus one and each subsection's shifts by as many levels, the texts kept. The answer's `renamed` stands when a heading's path changed: `{from, to}` for each, the moved section first and its subsections after. No stored link names a heading, so nothing is rewritten in another document. **A move is relative:** `up` twice moves twice, and a call retried after a success moves again — with `expected_version` the retry is a conflict. The audit row `concept.edit` carries `{op: move, heading, renamed, changed, version}` — the position before the move, and a count. Refused, nothing written: `move` without `section`; `under` beside `up` or `down`, and `move: "under"` without `under`; a move beside the argument of another operation; a section with no sibling above or below it at its level; a section under itself or under its own subsection; a heading that would pass the sixth level; a path that would double a heading (the rename's own wording); and a Task. A substitute ({"bundle": "ops", "path": "runbooks/restore", "section": "Rollback", "find": "the old name", "replace_with": "the new name"}) replaces a literal text inside the section's own text — bytes, case-sensitive, across lines; never its heading line, the frontmatter or another section — and every other byte of the body stands. `find` must stand exactly once; `all: true` replaces every occurrence. **One key of the frontmatter is set or cleared as a line edit** ({"bundle": "ops", "path": "runbooks/restore", "set": {"stale_after": "2027-03-01"}}, or {"clear": "tags"} instead of `set`): an existing key's line is replaced where it stands — its indentation and its `key:` kept — a key the frontmatter lacks is added as its last line, and a clear takes the key's line and the indented lines of a block value under it — the items of an indentless sequence too. Every other line of the frontmatter and the whole body stand byte for byte; the value is written as the caller wrote it, one line, and nothing is re-marshalled. After the edit every other key of the frontmatter reads as it did and the key as the caller wrote it — an edit that would change another key, or whose value does not read as written, is refused, nothing written. `set` takes exactly one key; a retried set answers `changed: false`. A key is a plain name — letters, digits, underscore, hyphen and dot, its first a letter, a digit or an underscore, at most 256 characters — and its line is the whole key before its colon (`x:y` is another key); a key is found by the line the YAML parser gives its node, never by the shape of a line, so a line inside a quoted or a block scalar is no key's; a value is one line: none of the line breaks YAML reads is in it. An edit that changes a file carrying `verified` events is a new generation, as every write is: `generated.at` is stamped anew — the key is capsa's, refused to a caller — and the verifications from before it are no longer current until a person confirms the document again. Refused, naming the key or the reason and never a value: `set` or `clear` beside `section`, `content`, `append`, `delete`, `rename`, `find`, `replace_with` or `all`, the two together, a `set` with no key or two; a key of the model's — `type`, `status`, `trust_tier`, `superseded_by`, `verified` («verified is the administrator's: a person confirms a document»), `generated` («generated is the record of a document's making: memory_store stores it as the author wrote it, and capsa renews it under a badge»), `x-capsa-depends-on`, `x-capsa-rank` and the lease's seven («the task tools write a task's fields»); a clear of a key the frontmatter lacks; a key that is not a plain name or a value of more than one line; and a frontmatter that would not parse after the edit — nothing is written. The audit row `concept.edit` carries `{op: frontmatter, key, changed, version}`. Refused — nothing written, no audit row, and never a text of the body in the answer: an operation without its `content` or with another; `find` beside `content`, `append`, `delete` or `rename`, without `replace_with` (an empty string removes the text, an absent key is a misuse) or equal to it; a text that stands nowhere in the section (the section named) or more than once without `all` (the count named); and a `type: Task`. |

Two pages over several logs — no `bundle`, a base of the token's in a database of its own:

```json
{"since": 0, "limit": 3}
{"changes": ["… three rows …"], "has_more": true,
 "next_cursor": "eyJsIjoiZmVlZCIsInAiOltbIiIsMTJdLFsiYl9vcHNfOWYxYzJlMyIsN11dfQ"}
{"cursor": "eyJsIjoiZmVlZCIsInAiOltbIiIsMTJdLFsiYl9vcHNfOWYxYzJlMyIsN11dfQ"}
{"changes": ["… the rest …"], "has_more": false,
 "next_cursor": "eyJsIjoiZmVlZCIsInAiOltbIiIsMTVdLFsiYl9vcHNfOWYxYzJlMyIsOV1dfQ"}
```

The first position is `{"l":"feed","p":[["",12],["b_ops_9f1c2e3",7]]}`: the home's log after
its row 12, the base's own — named by its database — after its row 7. A client treats it as
opaque and sends it back as it came; the second page opens there and shows what stands after
in either log. The same page cut by the byte budget answers the position after the rows it kept.

**A concept's reads** are counts of use, for the agent that curates ([skills/capsa-curate/SKILL.md](../skills/capsa-curate/SKILL.md)):
`{shown_vector, shown_word, shown_w, opened, last_shown_at?, last_opened_at?, rank_weight, use}`. A **show** is a search's
answer with the concept in it: once a search for each concept of the answer, however many of its chunks are in it, by the leg
that placed the hit — `shown_vector` or `shown_word` — and `shown_w` sums each show as `1000 / log2(rank + 1)` for its place in
the answer from 1. An **opening** is a direct read: one `memory_get` call — a file, a version, a section alike — or a `GET` of one
concept on either HTTP door. **An inspected read counts nothing and leaves no row**: `memory_get` with `inspect: true` is a look, not a use — the concept is answered with its counts as they stand, no opening is counted and the journal keeps no row of the call; the GET of a concept on either HTTP door with `?inspect=true` is the same — and so are the routes under the reader's facts, a concept's chunks and its versions, which then leave no journal row — and a search with `?inspect=true` is neither logged nor a show. **The row of a read carries the key of each document the read answered** — `slug/path`, the store's own, read from the view the service answered and never from a text a client sent: `target` for a read of one document, and for a read of several (`memory_get` with `paths`, `sections` or `items`) `targets`, every key in the order answered, with `target` the first of them; an entry that stands with an error and one the byte budget dropped are not among them. One row a call, as before. The console's switch «Inspect» — on the reader and on the Search page — asks the same of its reads. It is the read of a curation, so that the four lists below are not skewed by the very cleanup that reads them. `rank_weight` is `shown_w / (1000 × (shown_vector + shown_word))`, to three decimals: one when the
concept was always first, a half at the third place. `use` is `opened + shown_w / 1000`, to three decimals: a direct read weighs
like one first place. **`use` is a key to sort by and never a verdict**: every input of it stands in the same object. Not counted:
an unlogged search (the server's own, an eval's), a refused request, and every read the server makes on its own — an edit's, an
import's, a relink pass's, a task's claim, an export, a listing, the lint. What the four lists find: `sort: use` the most asked
for, `unshown` what was never in an answer, `unopened` what was shown and never opened, `last_read` ascending the least read
lately. A hit of `memory_search` carries none of it and no search reads the counts: they change no order, and nothing is deleted,
deprecated or rewritten by a count.

**An unchanged re-read answers a marker, not the file.** A whole file a token read — `path` alone, the file as it stands — is remembered by the server under (token, bundle, path, version); the same token's read of the same version inside `CAPSA_MCP_UNCHANGED_MIN` (30 minutes by default; `0` turns it off) answers `{bundle, path, version, unchanged: true, read_at, content_bytes}` and nothing else: `read_at` is when the file was read, `content_bytes` what it weighed. That call counts no opening and leaves no new mark; `force: true` answers the file again and counts once. A changed version answers the file — its own re-read gets the marker at the new version — and another token's read is its own. **Outside the rule, neither marked nor answered by the marker:** a section, an outline, a window (`offset`, `limit`), a projection (`keys`, `frontmatter: false`), `near`, a named `version`, an inspected read, and every list (`paths`, `sections`, `items`, `prefix`). A part, a plan, a window and a projection are read for what they ask, not for the whole file; a look counts nothing to save; and a list is one call answered for its documents together, whose re-read is a new question about them. The ledger is the memory of one process: at most 4 096 reads, the oldest forgotten first; a restart empties it, and a replica knows nothing of what another answered — the read after either answers the file.

**A search over several bases.** When bases live in databases of their own (`CAPSA_DATABASE_PER_BASE`, [postgresql.md](postgresql.md) §4), a
`memory_search` that names no `bundle` asks every base the token may read, one database after another: the token's restriction holds in every
database asked, each is asked for the candidate width with the one filter, and the lists merge into one page, cut once — by the cosine in
`vector`, by the BM25 score in `fts`, by the fused score in `hybrid`, where each database answers its own fused list. `score` puts a hit of one
database beside a hit of another by the number its mode gives, and BM25's figure is each database's own: honest only where their statistics are
alike. A hit says its base by its slug, and `memory_get` of it names that base. The nearest words answer in a database whose legs found no
row, as in one database; they stand in the page while no database found a row, and the page keeps `fallback: "similar"` — a hit found
anywhere sends them back to nothing. The words as written stand so too, before them; neither changes the mode its
database answered in, so a hit another database found by its vectors stands, under `hybrid`. The databases are asked in batches: eight stores held at once, no more, a batch let go before the
next, and at the registry's bound a store no request holds is closed before the next database is opened. A base whose database still
cannot be opened is left out of the answer and named in the server's log. The query log takes one row for the search, in the home database. With the setting off every base is the home's,
and nothing changes.

**The trash.** A delete puts a concept in the trash and takes nothing: the HTTP doors' `DELETE /bundles/{slug}/concepts/{path}` and the import's `--prune` put it there, and nothing purges it ([api.md](api.md)). In the trash a concept answers as an unknown one. `memory_move` puts the old path of a rename there, last. `memory_restore` brings one back by its path: live and readable again, its `version` grown by one, and one row in the change feed, `concept.restore` — the tool writes no second. It answers the fact and no content — `memory_get` reads the concept — and nothing else comes back: not another concept, not an old version (§9). A path that is live — never deleted, or written again after the delete — answers a conflict. A token without `write` is refused with the scope; a base the token may not write answers as an unknown one.

### Lint

| Tool | Scope | Parameters | Result |
| --- | --- | --- | --- |
| `okf_lint` | read; write for `fix: apply` | `bundle` or `content` (required, never together; `content` needs `path`), `path`, `fix`: `none` \| `dry_run` \| `apply` | `{bundle?, okf_version?, source, errors, warnings, infos, files, findings[{rule, severity, path, line, message, fix?}], missing_targets?[{target, references, from[{path, line}]}], fixes?[{path, applied[], version}], truncated?, findings_total?}`. A draft runs one file's rules and cannot be fixed here ([lint.md](lint.md)). |
| `memory_health` | read | `bundle`, `review`, `detail`, `limit` (1–100), `cursor` | With `bundle`, `{hygiene{…}}`: the counts of the bundle's hygiene alone — the five heavy parts come with `detail: true` and are left out without it, never written empty: the missing targets most wanted (`most_wanted[{target, references, from[{path, line}]}]` — where each one's links stand), the keys most used, `by_folder`, `by_type`, `by_writer` — what the console's Hygiene page reads ([lint.md](lint.md)); a review's answer is slim the same way. With `review` beside it, `{review: {total, by_reason, candidates[{path, type, status, version, reasons[{rule, name, figures{age_days, findings?}}]}], next_cursor?}}` — a page of the bundle's review; `name` is the rule's name in the linter's registry (`broken-link`, `concept-island`: the word beside the id, which two rules share — `OKF-I015` and `CAPSA-I015` — absent for `source_changed`, which no rule makes) Without `bundle`, `{bundles[{bundle, concepts, current, errors, warnings, islands, giants, dangling_links, missing_targets, stale}]}`. In every shape `embeddings{configured, breaker, failures, since, last_error}`: the embeddings provider's state — without one configured, `configured: false` alone; with one, `breaker` is `open` or `closed`, and open answers the failures in a row, the time of the last one (`since`, UTC; sixty seconds are counted from it) and its class (`last_error`: a status with its code, a transport error or a timeout — never a key, never an address) — a search asks nothing of an open breaker, and answers by the words. Counts and identifiers only. |

**A review.** The hygiene counts; a review ranks. With `review` — one reason
below, or `all` — `memory_health` answers a page of the bundle's candidates:
concepts that carry a finding of one of these rules, ranked by the first
reason they carry and then by path — the rare and the grave first, the
numerous last.

| Place | Reason | The rule | A candidate by it is |
| --- | --- | --- | --- |
| 1 | `stale` | `OKF-I005` | a concept past its own `stale_after` |
| 2 | `shared_title` | `CAPSA-I017` | a concept whose title another has |
| 3 | `superseded_loop` | `OKF-W024` | a deprecated concept whose chain of supersession closes on itself |
| 4 | `links_to_deprecated` | `OKF-I015` | a live concept that links to a deprecated one |
| 5 | `island` | `CAPSA-I015` | a live concept no link touches |
| 6 | `dangling_link` | `OKF-I007` | a live concept with a link to a target outside the bundle |

`review` naming one reason keeps the candidates that carry it, in the order of
`all`; `total` is how many the review asked for and `by_reason` a count a
reason, of the bundle. The order's path is the path as the answer returns
it — the cursor compares it. A candidate's `version` and `age_days` are read
with the content that was linted: a concept written between the lint and
that read is left out of the page, and the next review, after the write,
answers it. A candidate is identifiers and figures alone — no
title, no description, no line of a body. `figures.age_days` is the days since
the concept's last write: a number to sort and compare by, with no period and
no threshold behind it. A review is a list and never a verdict
([design.md](design.md) §7). A Task that depends on a deprecated concept
(`CAPSA-W003`) is none of the reasons, and a deprecated concept is a candidate
by `superseded_loop` alone.

### Tasks

The model, the lease and the journal are in [tasks.md](tasks.md).

| Tool | Scope | Parameters | Result |
| --- | --- | --- | --- |
| `task_create` | write | `bundle`, `title` (required), `description` (the work goes to `body`), `path` (default `tasks/<slug of the title>`), `depends_on[]`, `body`, `assign` (the addressee: the login of an account of the installation that holds a grant on the bundle, an administrator on any; absent: whoever asks) | `{bundle, path, title, status, version, assign?}`. A login the installation has not, or that of an account holding no grant on the bundle, is refused, naming it and the bundle, and nothing is written. A login is given as the accounts are named, but for its case — `BOB` is `bob`: the schema's pattern refuses a space beside a login, and any character outside the grammar, before the handler, on `assign` and on `assignee` alike. `assign` on the answer is the addressee the task stands with — the value a row of `task_list` answers; absent when the task is addressed to nobody. Does not claim: `task_claim` does. With no task tool in its catalog an agent asks the operator and writes nothing to files. |
| `task_list` | read | `bundle`, or `assignee` — one of the two is required: `assignee` is a login — as the accounts are named, but for its case; the pattern refuses a space beside it — or `mine` for the account the token was made for (`user_login` of `memory_whoami`; from a token of the installation, made for no account, `mine` answers the empty page: nothing is addressed to an account the caller has none of), or `unassigned` for the tasks addressed to nobody — whoever asks may claim them; no account is consulted, so a token of the installation asks by it too; with `assignee` and no `bundle` the listing runs over every bundle the token reads, the bundles in the order of their slugs, each in path order —, `status` (default `open`; `in_progress` \| `done` \| `failed` \| `cancelled` \| `all`), `prefix`, `limit` (1–200), `cursor` (bound to the listing's addressee, status, prefix and scope — one named bundle, or every bundle; over every bundle it names the bundle the page stopped in) | `{tasks[{path, title, status, version, rank, depends_on[], blocked_by[], ready, notes, lease?{holder, expires_at}, assign?, bundle?}], next_cursor?}` — `rank` is the board's order, the lowest first; `notes` is the count of the journal; `assign` is the addressee's login, absent when the task is addressed to nobody; `bundle` is named by a listing over every bundle alone. |
| `task_claim` | write | `bundle` (required), `path` or `next: true` (the next ready task, the lowest `rank` first; a task addressed to another account is passed over) — one of the two, told apart by the tool: `next: false` and an empty `path` read as absent, and a call naming neither, or a path with `next: true`, is refused —, `prefix`, `holder`, `session`, `harness`, `machine`, `context` (default `false`) | `{task: {bundle, path, title, status, version, content, truncated, next_offset?, content_bytes?, holder, session, harness, machine, claimed_at, lease_expires_at, notes?[]} \| null, renewed?, context?, queue_left?}`. `path` of a task addressed to another account is refused, the addressee named. `task: null` when none is claimable — empty, blocked, addressed to another account or held; `task_list` shows them — not an error. `next: true` answers `queue_left`: how many tasks are ready under `prefix` after the one taken, by the board's order — the queue's own count, so a blocked, held or another account's task is not in it; `0` when the one taken was the last, absent when `task` is null and on a claim by `path`. An agent reads it instead of a `task_list` before the next claim. `notes` is the newest of the journal, within 1 500 bytes. `renewed: true` when `path` named a task this token already holds: a renewal is a second `task_claim`, with no version written. `context`, on a fresh claim that asked for it: `{mode, fallback_reason?, truncated?, related[{bundle, path, type, title, description?, status, trust_tier, score}], depends_on[…], blocked_by[…]}` — the five concepts nearest to the task's title. |
| `task_update` | write | `bundle`, `path`, `action`: `complete` \| `fail` \| `cancel` \| `assign` \| `seen` \| `declined` \| `release` \| `reopen`, `assign` (with `assign`: the addressee's login, an account of the installation given the bundle; an empty string clears the addressee — an open task is assigned by any writer, a claimed one by its holder alone; a login the installation has not, or that of an account holding no grant on the bundle, is refused, naming it), `reason` (with `fail`; with `declined`: required, 1–2 000 characters after trimming — the receipt is the addressee's alone, the account of the token equalling `assign`; another token is refused with `Error: task_update: forbidden: the receipt is the addressee's alone`, and the reason stands in the file under `x-capsa-receipt-reason`, never in an audit row), `handoff` (with `release` alone; 1–2 000 characters after trimming), `note` (with `complete` or `fail` alone; 1–2 000 characters after trimming — with another action: invalid, `Error: task_update: note goes with action complete or fail alone: a <action> writes no note`) | `{bundle, path, status, version, note?{id, at}, assign?, receipt?, receipt_reason?}` — a `receipt_reason` over the byte budget is cut to it, ending with ` …(+N bytes)`; the file keeps it whole. A claimed task is closed, cancelled or released by its holder alone; an open task is cancelled, and a closed one reopened, by any writer. The handoff is a note of the journal, written in the release's request. The closing note is a note of the journal written as `task_note` writes it — under the claim, a row of its own — and then the transition: one call where `task_note` and `task_update` were two, and `note` on the answer names it. After every action `assign` on the answer is the addressee the task stands with — the one an assign stored, or the one the action left as it was; absent when the task is addressed to nobody. |
| `task_note` | write | `bundle`, `path`, `text` (required; 1–2 000 characters after trimming) | `{bundle, path, note: {id, at}, lease_expires_at?}` — a note in the task's journal, under its lease rule. By the holder of a live lease the note renews the lease, to the length of `CAPSA_TASK_LEASE_SECONDS` from the server's clock, and `lease_expires_at` is its new end; by any other token, and under a lease that ran out, nothing is renewed and the key is absent. The audit row is `task.note`, identifiers only — `renewed` and `lease_until` when it renewed. |

### Errors over MCP

Every service error is an `isError` answer, `Error: <tool>: <cause>`, whose
cause ends with what to do next and carries a slug and a path, never content.
When the bundle holds a path near the one asked, a not-found answer names it
after the path and before the hint: `; nearest: <p1> (0.93), <p2> (0.71) — …`
— at most three with their similarity by pg_trgm, above a floor of 0.5, the
list within 512 bytes and never a path cut inside. No path near enough: the
text is as without them. A bundle the token may not read is never asked for
one, so no path of another bundle is named.

| The call | The text |
| --- | --- |
| `memory_get`, `memory_edit`, `memory_deprecate`, `memory_move` (its old path), `memory_merge` (the path that is not there), `okf_lint` with a path and the task tools by path (`task_update`, `task_claim`, `task_note`) on a path the bundle does not hold | `Error: memory_get: not found: <bundle>/<path>; memory_search or memory_list shows the paths of <bundle>`; a path of the bundle near it: `Error: memory_get: not found: <bundle>/<path>; nearest: <path> (0.93) — memory_search or memory_list shows the paths of <bundle>` (the task tools: `task_list shows the tasks of <bundle>`) |
| `memory_restore` on a path the trash does not hold | `Error: memory_restore: not found: <bundle>/<path>; the trash holds what a delete took; memory_search or memory_list shows the paths of <bundle>`; a path of the bundle near it, as above |
| `memory_restore` on a path that is live | `Error: memory_restore: <path> is live, at version <n>: nothing to bring back — memory_get reads it` |
| `memory_move` on a target that stands with another content | `Error: memory_move: the target <path> stands, at version <n>; memory_get reads it — name another path`. A target in the trash is refused too: `Error: memory_move: capsa: invalid move: the target <path> stands in the trash` |
| `memory_move` on a Task | `Error: memory_move: capsa: invalid move: <path> is a task; its path is the task tools' to write` |
| `memory_move` on a path that is not a concept's | `Error: memory_move: capsa: invalid concept path: escapes the bundle` — the same for the new path; a path named twice: `Error: memory_move: capsa: invalid move: <path> is named twice` |
| `memory_move` on a document naming the concept by a field a move does not rewrite | `Error: memory_move: capsa: invalid move: <path> names <path> by a <kind>, which a move does not rewrite; change its file`. Nothing is written |
| `memory_move` with an `expected_version` that is not the old path's | The write's form, of the old path: `Error: memory_move: <path> is at version <n>, not <m>; memory_get it, then write with expected_version <n>` |
| `memory_move` on a run that stopped after it changed something | The refusal that stopped it, naming the document: `Error: memory_move: relink <path>: <the reason its write gives>`; the new path stands and the old path answers — the same call again takes the move up |
| `memory_merge` on the same path twice | `Error: memory_merge: capsa: invalid merge: <path> is named twice` |
| `memory_merge` on a Task as either side | `Error: memory_merge: capsa: invalid merge: <path> is a task; its body is the task tools' to write` |
| `memory_merge` on a path that is not a concept's | `Error: memory_merge: capsa: invalid concept path: escapes the bundle` — the same for the dropped path |
| `memory_merge` on a document naming the dropped concept by a field a merge does not rewrite | `Error: memory_merge: capsa: invalid merge: <path> names <path> by a <kind>, which a merge does not rewrite; change its file` |
| `memory_merge` with an `expected_version` that is not the kept path's | The write's form, of the kept path: `Error: memory_merge: <path> is at version <n>, not <m>; memory_get it, then write with expected_version <n>` |
| `memory_merge` on a run that stopped after it changed something | The refusal that stopped it, naming the document: `Error: memory_merge: relink <path>: <the reason its write gives>`; the kept document stands with the blocks taken and the dropped path answers — the same call again takes the merge up |
| `memory_get` on a heading the file does not have | `Error: memory_get: no heading "Ghost" in <path>; its headings: <each heading, as many as the byte budget holds, the rest counted>` |
| `memory_get` on a heading that names two sections | `Error: memory_get: capsa: invalid section: "Notes" names 2 sections; name it as "Parent > Child"` |
| `memory_get` on a version the concept never had | `Error: memory_get: <bundle>/<path> has no version 9; its latest is 3` |
| `memory_get` with `outline` and `offset` or `limit` | `Error: memory_get: outline takes neither offset nor limit: the headings under one section are asked with section` |
| `memory_get` with `paths` and `section` | `Error: memory_get: section is asked with path alone: paths answer whole documents; sections of one document are asked with sections` |
| `memory_get` with `items` and `path`, `paths`, `sections` or `section`, `offset` or `limit` of the call, an item's window under `outline`, or a blank `section` in an item | `Error: memory_get: items stands for path and paths: ask the one or the other` — each by its words: `section is asked inside an item`, `offset and limit are the window of one item`, `outline takes neither offset nor limit`, `an item names a path, and a section that is not blank`; an empty list, an empty `path`, an item without one and a list over 20 are the schema's |
| `memory_get` with `items` that cannot be answered while every item is named — the first entry fits nowhere beside the items after it, or the items name more bytes than the budget holds | `Error: memory_get: the first item's answer and the 19 items after it do not fit one answer of 32768 bytes: ask fewer items in one call`; `next_items` is never cut, so nothing of a list is lost |
| `memory_get` naming no document — neither `path`, `paths` nor `items`, an empty `path` among them — or with `paths` and `path`, `sections` and `section`, the two lists together, `offset` or `limit` with either, `sections` without a path, or a path or a heading named twice over the bound | `Error: memory_get: paths stands for path: ask the one or the other` — each by its words; an entry that cannot be read is no refusal of the call: it stands with `error` |
| `memory_changes` with a path and no bundle | `Error: memory_changes: capsa: a path narrows the feed to one bundle; name the bundle` |
| `memory_changes` with a cursor that does not decode | `Error: memory_changes: capsa: the feed cannot be opened so: the cursor is not one this server issued` |
| `memory_changes` with a `path` and `cursor` | `Error: memory_changes: capsa: the feed cannot be opened so: a cursor is a position of the feed that names no base; a path's rows open after since` |
| `memory_changes` with `since` and `cursor` | `Error: memory_changes: capsa: the feed cannot be opened so: since and cursor are both given — one opens the feed` |
| `memory_changes` with `since: 5` over several logs | `Error: memory_changes: capsa: the feed cannot be opened so: over several logs since is 0 or absent — the page's own position leaves in cursor` |
| `task_update` on a task this token does not hold | `Error: task_update: <bundle>/<path> has no claim of this token (never claimed, released, or run out); task_claim <bundle>/<path>, then repeat the call with the same token` |
| `task_update` on a task another token's lease holds | `Error: task_update: <path> is held by another token (<holder>) — its holder renews or releases it; task_claim takes the task once the lease runs out` |
| `task_update` on a task that is not there | `Error: task_update: not found: <bundle>/<path>; task_list shows the tasks of <bundle>`; a path of the bundle near it: `Error: task_update: not found: <bundle>/<path>; nearest: <path> (0.93) — task_list shows the tasks of <bundle>` |
| any tool, an unknown bundle or one the token may not read — except a store into a bundle that does not exist by a token without a restriction, which makes the bundle and says so by `bundle_created` | `Error: <tool>: capsa: bundle not found: <bundle>; memory_whoami lists the bundles this token may read` |
| `memory_store` with `expected_version` of a path the bundle does not hold | `Error: memory_store: <path> does not exist; expected version 3 — put without expected_version, or 0, to create it`; a path of the bundle near it: `Error: memory_store: not found: <bundle>/<path>; nearest: <path> (0.93) — put without expected_version, or 0, to create it` |
| a version conflict | `Error: memory_store: <path> is at version 4, not 3; memory_get it, then write with expected_version 4` |
| `memory_store` with `items`, an item refused | `Error: memory_store: item 2 of 3 (<path>): <the reason the single write gives>`; a reason that begins with the path is not named twice: `Error: memory_store: item 2 of 3: <path> is at version 4, not 3; memory_get it, then write with expected_version 4`. Nothing of the list is stored. |
| `memory_store` with a content the linter answers with an error | `Error: memory_store: <path>: 2 errors of the linter, nothing stored: <RULE> line <n>: <the rule's sentence>; <RULE> line <n>: <the rule's sentence>`; over the byte budget the first findings stand and ` (and <n> more)` counts the rest. Nothing is written and no audit row stands |
| `memory_store` with `items`, an item the linter answers with an error | `Error: memory_store: item 2 of 3 (<path>): 1 error of the linter, nothing stored: <RULE> line <n>: <the rule's sentence>`; the errors of the items after the first are counted, not printed: `; <n> errors in <k> other items, not printed`. Nothing of the list is stored |
| `memory_attach` with `url` and `path`, with `url` and `content_base64`, with none of the three, or with `content_base64` and no `path` | `Error: memory_attach: url and path together: a file comes in by one of the three`; `Error: memory_attach: url and content_base64 together: a file comes in by one of the three`; `Error: memory_attach: neither url, path nor content_base64: a file comes in by one of the three`; `Error: memory_attach: content_base64 without path: the file's name under the bundle is required`. Nothing is fetched, no path is resolved |
| `memory_attach` with bytes that are not base64, or with no file store set | `Error: memory_attach: content_base64 is not base64: the bytes of a file, encoded in the standard alphabet`; `Error: memory_attach: capsa: no file store is set: CAPSA_FILES_DIR`. Nothing is stored |
| `memory_attach` on an address that is not on the public Internet | `Error: memory_attach: the file by its URL: <host> is <address>, which is <loopback, in a private range, link-local …> and refused; CAPSA_FETCH_ALLOW names the ranges and addresses the refusal lifts for` |
| `memory_attach` by a path with no root named, or outside every root | `Error: memory_attach: the file by its path: capsa: no root is named — CAPSA_FILE_ROOTS names the paths a file may be read from`; `Error: memory_attach: the file by its path: capsa: the path is not a file under a root: <path> — a traversal or a link out` |
| `memory_attach` on a file over the bound, or of a format no reader takes | `Error: memory_attach: the file by its URL: capsa: the file is over the bound: <size> bytes, and the bound is <max>; CAPSA_FILE_MAX_MB is the bound — a smaller file, or the administrator raises it`; `Error: memory_attach: capsa: no reader takes the file's format: no reader takes the format "<format>": taken are <the readers>`. Nothing is stored |
| `memory_file` on a path that is no asset — not there, in the trash, or a concept of another type | `Error: memory_file: not found: <bundle>/<path>`, the nearest path named as `memory_get` names one. Nothing is read |
| a token without the scope | `Error: this token (<name>) has no "<scope>" scope; memory_whoami shows its rights, the operator grants the scope` |
| any tool that writes, into a bundle whose manifest says `x-capsa-write: read_only` | `Error: <tool>: capsa: bundle <bundle> is read-only (x-capsa-write: read_only in its manifest): only capsa import writes it; change the bundle's files and import them`. Refused before any read: no row, no version, no lease. |

An argument outside its schema (`limit: 0`) is refused by the SDK before any
handler, in its own words (`validating "arguments": …`). A string argument
over its schema's `maxLength` is refused first by capsa, with the argument's
name, its length and the bound, never its text. `memory_search`'s `query`
carries no `maxLength`: its bound is the service's cut, not a refusal — a
query over 8,192 characters is searched as its first 8,192, and the answer's
`query_runes` names the length it had. A value of `where` — an
object of strings, each bounded in the schema — is refused the same way,
never by its key: `Error: memory_search: where: a value of 257 characters, at
most 256`.

## 6a. How a client learns about changes

| Way | What it is |
| --- | --- |
| The feed | `memory_changes` since a cursor (§6): identifiers and versions, so a client fetches the changed concepts by path and compares the version. `0` is the beginning; an absent `since` is a baseline at the head. The log of the base named, wherever it lives; with none named every log the token may read — the home's and the databases of its bases' own —, or the home's alone when every base of the token's lives there (§6). A base deleted is unknown to a call naming it; its `bundle.delete` row stands in the home's feed and answers a call naming no `bundle`, the base's database its own or not. |
| The Events extension | `events/poll` reads the same feed by page; `events/stream` has each change sent as a frame while the stream is open: below. |
| An automation | In OpenCode, a Code Mode script on an interval, with no model: it keeps `state` between runs and `send.prompt` steers the session only when something changed. In its code a tool's answer is an object already parsed and its `isError` is thrown. |
| Resources | Not built (§9): a resource would give less than `memory_get`. |

### The Events extension

capsa advertises `io.modelcontextprotocol/events` under `capabilities.extensions`,
with `listChanged: false`. No tool is added and no setting governs the three
methods: `events/poll` and `events/stream` ask the token's `read` scope. The
one event type is `memory.changed`: an occurrence is a row of the change feed,
in the shape `memory_changes` answers it — identifiers and versions, never
content.

| Method | Where | The call | The answer |
| --- | --- | --- | --- |
| `events/list` | `/mcp`, stdio | Nothing, or a page's `cursor` | `{resultType: "complete", events[{name, description, delivery: ["poll", "push"], inputSchema, payloadSchema}]}`, on one page. |
| `events/poll` | `/mcp`, stdio | `name`; `arguments.bundle` (a slug: that bundle alone); `cursor` (null or absent: a baseline at every head; over one log the log's number, `0` its beginning; over several logs the position the page answered, §6); `maxEvents` (1 to 1 000 rows; 100 without one) | `{resultType, events[{eventId, name, timestamp, data}], cursor, truncated, hasMore, nextPollMs}`, oldest first. The page is cut to the byte budget (§4) as any list is. `maxAgeMs` is accepted and not applied: the feed keeps every row, so `truncated` is false. |
| `events/stream` | `/mcp` alone | As the poll's, and `heartbeatMs` | The stream, below. |

An unknown event name is refused with `NotFound` (-32023), a token without the
`read` scope with `Forbidden` (-32024) and a cursor that is not the feed's with
`InvalidParams` (-32602). A bundle that is not there, or that the token may not
read, is `Forbidden`. Over HTTP a POST names its method in `Mcp-Method` and its
event in one `Mcp-Name` header; a header that does not match the body is HTTP
400 with `HeaderMismatch` (-32020). A stream refused before it opens is answered as its
`events/poll` call would be: the same error, the same HTTP status.

**Over several logs.** A call that names no `bundle` spans every log the token
may read, as `memory_changes` does (§6): the page merges them by their stamps,
and its `cursor` is the position the page answered, sent back as it came. Over
one log — a token whose every base lives in the home, or a `bundle` named — the
cursor is the log's number, as it always was. `eventId` over several logs is the
log's name, a colon and the row's number in it: `:13` for a row of the
home's, whose log has no name — as in `log` —, `b_ops_9f1c2e3:8` for a row of
a base's database. One number stands in several logs, and two rows under one
number are two events: the id is unique within a subscription, so a client
discards duplicates by it alone. Over one log it is the number alone, as it
always was. A stream's frames carry that position after each row and its
heartbeat the position the reader checked it up to. A stream that names a
`bundle` is that base's one log from its first frame on — in a database of
its own too: its frames, its heartbeats and its event ids carry the base's
own numbers, and a position sent with the bundle named is read at the
base's entry in it, once.

**The stream.** A POST to `/mcp` for `events/stream` — a request with an
`id` — is answered with `text/event-stream`. Every message is one frame,
`event: message` and `data: <JSON>`, written and flushed at once. The client
ends a stream by aborting the request; no final message follows.

| Message | When |
| --- | --- |
| `notifications/events/active` | First: `{cursor, truncated, heartbeatMs, _meta}`. The request's `id` is the subscription id, under `_meta` in every message of the stream. |
| `notifications/events/event` | One a row of the feed, in the feed's order: `{eventId, name, timestamp, data, cursor}` — `cursor` is the position after the event. |
| `notifications/events/heartbeat` | When the granted interval passed with no other message: `{cursor}`. Thirty seconds; a `heartbeatMs` from 1 000 to 60 000 is granted as sent. |
| `notifications/events/error` | The feed could not be read: `{error: {code: -32603, message: "InternalError"}}`. The stream stays. |
| `notifications/events/terminated` | The token can no longer read — revoked, inactive or without the scope: `{error: {code: -32024, message: "Forbidden", data: {reason: "Access revoked"}}}`. |
| The final message | After `terminated`, and it closes the stream: the answer to the request, `{result: {resultType: "complete", _meta}}`. |

| Rule | |
| --- | --- |
| Where it starts | A null cursor is the head: nothing is replayed. A cursor sent is replayed from — one page, under the byte budget. When more follows that page, the stream begins at the head and `active` says `truncated: true`: the rows past the page are `events/poll`'s, from the cursor the client kept. `active`'s `cursor` is the cursor the client sent, until the first event moves it. |
| After a break | A client that lost its stream — a restart, a closed connection — sends the cursor of the last message it took, and the rule above applies. Nothing is kept for it: the feed is the record. |
| A frame that cannot be written | A frame has ten seconds. A stream that cannot take it is closed, and the client returns with its cursor. The frames are written by a goroutine of the stream's own from a buffer of a page: a slow stream delays no other, and a consumer behind its buffer is closed the same way. |
| The token | Before every delivery and before every heartbeat the token is looked up again. A revoked one ends the stream with `terminated`; one whose bases changed is answered under the new restriction. A frame carries nothing of a bundle the token may not read. |
| Several streams | One reader of the feed serves every stream a process has open: the streams under one restriction by base share a read, whatever their count — from the least position of the group, each stream taking the rows past its own. |
| The wake | A write of the same process reaches its streams at once, in the home and in a base's own database alike: the signal is set on every store the process opens. |
| A second capsa process | A write on another process over the same database reaches the streams at their next heartbeat. |
| In front of capsa | A proxy holds a stream open longer than the heartbeat and buffers nothing of it. |
| OpenCode's watch | The client's: an automation made by a hook at each session's start, or a session kept for it. capsa takes neither as its own. |

One stream across two bases — one in the home, one in a database of its own.
The cursor sent is the position a page answered; every position below is
written as what it decodes to, in the order of §6:

```json
{"jsonrpc":"2.0","method":"notifications/events/active","params":{"cursor":"<the home after 12, b_ops_9f1c2e3 after 7>","truncated":false,"heartbeatMs":30000,"_meta":{…}}}
{"jsonrpc":"2.0","method":"notifications/events/event","params":{"eventId":":13","name":"memory.changed","timestamp":"…","data":{"cursor":13,"at":"…","kind":"concept.put","actor":"writer","bundle":"home-base","path":"notes/one","version":1},"cursor":"<the home after 13, b_ops_9f1c2e3 after 7>","_meta":{…}}}
{"jsonrpc":"2.0","method":"notifications/events/event","params":{"eventId":"b_ops_9f1c2e3:8","name":"memory.changed","timestamp":"…","data":{"cursor":8,"at":"…","kind":"concept.put","actor":"writer","bundle":"ops","path":"hosts/four","version":1,"log":"b_ops_9f1c2e3"},"cursor":"<the home after 13, b_ops_9f1c2e3 after 8>","_meta":{…}}}
{"jsonrpc":"2.0","method":"notifications/events/heartbeat","params":{"cursor":"<the home after 13, b_ops_9f1c2e3 after 8>","_meta":{…}}}
```

The rows are merged by their stamps: the home's 13 stands before the base's 8
when it was written first. The last frame's cursor is what a client sends after
a break, and the page after it shows what was written since — in either log.

## 6b. A draft: what has no place yet

An agent stores while the session lives: nothing waits for a later pass.
capsa is the store — a concept, a task and a task's note go into it through
its tools, never a file to import later. What has no place yet is a concept:
`memory_store` with `status: draft`, `expected_version: 0`, a `path` of its
own (the day and the subject) and a `type` the bundle already uses (`Note`
when it has none). A draft is found from its write — by its words at once,
by its vector after the worker's pass — and tidied later. What is work, and
not knowledge, is a task (`task_create`, of the `tasks` group). The
procedure is the skill `skills/capsa-checkpoint`; `skills/capsa-curate`
tidies a draft. A file the linter answers with an error is refused before
anything is written, the findings in the answer — a draft is conformant, only
unfinished, and a warning never refuses it.

| Rule | |
| --- | --- |
| A `human-reviewed` concept | Never edited: a contradiction with a verified concept is a new draft linked to the old one and a review task — never an edit, never a deprecation. |
| A new concept | `memory_store` with `status: draft` and `expected_version: 0`; a `type` the bundle already uses. One section a fact; never `memory_deprecate`. |
| No task tool | An agent whose catalog has none asks the operator and writes nothing to files. |
| `capsa import` | A way in once, for files that exist already; never where a session's memory goes. |

## 7. stdio: the bridge `capsa mcp`

`capsa mcp` is the bridge of a server: the stdio binding on its own streams
(newline-delimited JSON-RPC), carried to the `/mcp` of the server
`CAPSA_SERVER_URL` names, every call as the token in `CAPSA_TOKEN`. It is for
a client that runs a command; a client that reaches a URL needs nothing of
capsa on its machine. The server is named by the first source that has it: the process's
environment, else the env file. Without `CAPSA_SERVER_URL` anywhere it is a
usage error (exit 2): a database named alone or nothing at all alike. The
environment's server makes the bridge the environment's — its token beside it,
no file overriding the two — and a database that an env file names is then
no second door: a file is the server's own configuration on this machine.
With `CAPSA_DATABASE_URL` named by the environment too it refuses (exit 2), one
door at a time; so does a server that a file alone names with a database beside
it, in the same file or in the environment. A token that is not active
is a failure (exit 1) that does not echo it. The commands that open the
database (`capsa serve`, `doctor`, `token`, `import`, …) run where the
database is.

```json
{"mcp": {"servers": {"capsa": {"type": "local",
  "command": ["/usr/local/bin/capsa", "mcp"],
  "environment": {"CAPSA_SERVER_URL": "https://capsa.example.com", "CAPSA_TOKEN": "{env:CAPSA_TOKEN}", "CAPSA_DATABASE_URL": ""}}}}}
```

| Rule | |
| --- | --- |
| The entry | What `capsa init` writes for a client chosen — where none is chosen, the entry of the `agent` token for the first client found on the machine, to add by hand — and `capsa token create --client … --transport stdio` prints: the binary by its path, `CAPSA_SERVER_URL` the address of this machine's server, `CAPSA_TOKEN` the token, and `CAPSA_DATABASE_URL` empty — it stands over the home's env file, which names the database, and a database that any env file names is no second door: the client may run anywhere. No env file is named. The token is in neither the command line nor a client's file: set it in the client's environment, so every process the client spawns can read it. Claude Code alone, when `capsa init` applies its entry, is the exception: the token is in the `env` of that client's settings file, mode 0600, and nothing is left to set. |
| The streams | Only the protocol reaches stdout; diagnostics go to stderr. |
| Who is calling | The bridge sends who is working as a remote client's three headers: `CAPSA_SESSION`, `CAPSA_HARNESS` and `CAPSA_MACHINE` of its environment go as `X-Capsa-Session`, `X-Capsa-Harness` and `X-Capsa-Machine` on every request — the client's own word about itself, shown beside a lease and trusted for no right. A variable that is absent or blank sends no header; a value a header cannot carry is not sent, and stderr says so once. What the transport leaves empty, the parameters of `task_claim` fill ([docs/tasks.md](tasks.md)); unset means unknown. |
| What passes | Every request and notification of the client goes to the server as the revision in force says (§1) — the metadata headers are drawn from the body's `_meta`, `method` and `params` — and every response and notification of the server reaches stdout as it came: no tool is re-described and no answer is re-marshalled. The byte budget (§4), `structuredContent` and `isError` are the server's. A client that opens with the legacy `initialize` handshake is carried the same way. |
| Requests | Carried as they come, not one behind another; stdout has one writer. |
| Cancellation | `notifications/cancelled` for a call in flight closes that call's HTTP stream, and a response that comes for the cancelled id is not written. |
| The start | Before the first byte of stdin is read, one `ping` asks the server whether it is there and the token is active. A server not reached: a line on stderr naming `CAPSA_SERVER_URL`, exit 1. A token refused: a line naming `CAPSA_TOKEN` as inactive, exit 1 — never its value. |
| The address | `https` is verified and no flag skips it; a plain `http` is allowed (a loopback address, or behind the operator's proxy). The token is sent to the address named — the two belong together ([SECURITY.md](../SECURITY.md)). |
| The end | The end of stdin ends the bridge (exit 0): what is in flight is dropped. The bridge sets no timeout of its own — a search is long, and the client cancels. |

Several servers behind one door are `capsa hub`: a call names its server as `server`, and every rule of the table above that applies is kept ([docs/hub.md](hub.md)).

## 8. Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `CAPSA_INSTRUCTIONS_FILE` | *(empty)* | A file with the house's own rules, sent after the agreement (§1), one blank line between. Empty, or an empty file: the agreement alone. At most 16 KiB. |
| `CAPSA_MCP_MAX_RESULT_BYTES` | `32768` | The byte budget of an answer (§4). At least 1 024. |
| `CAPSA_MCP_UNCHANGED_MIN` | `30` | The window in which `memory_get` answers the same token's re-read of a whole file at the same version with the `unchanged` marker instead of the file (§6). `0` turns it off; at most 1 440. |
| `CAPSA_TOOLS` | *(empty: every group but `literal`)* | The tool groups exposed (§3). |
| `CAPSA_TOKEN` | — | Only for `capsa mcp`: the token every call is made with (§7). |
| `CAPSA_SERVER_URL` | *(empty)* | When set, this binary is a client of that server — `http://127.0.0.1:8116`, `https://capsa.example.com`: a scheme, a host and a port at most; no path, no query, no user information. `capsa mcp` needs it: it is the bridge (§7). `capsa import` and `capsa export` walk through the server's `/api/v1` when it is set, and open the database when it is not; with both named, the three commands refuse. |

## 9. What is not built

| Not built | Why |
| --- | --- |
| A notification outside a subscription | The SDK cannot send a server's own notification over a session; what a client asks for is the stream of the Events extension (§6a). |
| A paged lint report | A large bundle is cut to the byte budget and the cut is said. |
| A version restored | Not built, by choice: `memory_get` reads a version (`version`), and a restore is a write of what was read — the agent's act. `memory_restore` (§6) brings back a concept the trash holds, never an old version. |
| A queue of notes and its pass | Memory is stored while the session lives — a concept, a draft when its place is unsure, or a task (§6b); nothing waits for a later pass. |
| The built-in worker behind `CAPSA_LLM_BASE_URL` | A generative model on the content: its paragraph goes into design.md §5, SECURITY.md and AGENTS.md §0 before any of its code. |
| Resources | A second read path with less than `memory_get` gives. |

## 10. OpenCode

OpenCode V2 keeps its servers under `mcp.servers`; the remote form is:

```json
{"mcp": {"servers": {"capsa": {"type": "remote", "url": "http://127.0.0.1:8116/mcp",
  "oauth": false, "headers": {"Authorization": "Bearer {env:CAPSA_TOKEN}"}}}}}
```

`oauth: false` because capsa takes a static bearer; `{env:CAPSA_TOKEN}` because
OpenCode does not expand `$CAPSA_TOKEN`. With the default `protocol: auto` it
probes `server/discover` and falls back to `initialize`. The tools reach the
model in Code Mode as `tools.capsa.<tool>`, and a call returns the answer's
text (§2); `readOnlyHint` lets a host skip the permission prompt for the reads.
