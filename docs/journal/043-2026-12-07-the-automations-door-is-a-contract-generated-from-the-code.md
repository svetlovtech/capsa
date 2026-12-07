# 043. The automation's door is a versioned contract, generated from the code and held by a test (2026-12-07)

## Context

The owner's word of 2026-12-06, 21:50 UTC: «Еще в capsa нужно добавить api http.
Чтобы можно было делать автоматизации если надо» — an HTTP API, so that
automations can be made when they are needed. The issue is
[#162](https://github.com/svetlovtech/capsa/issues/162).

What capsa had was two doors. `/mcp` is the agent's: seventeen tools over the
service. `/api/admin` is the console's and the installation's: forty-six routes
behind `admin` — and the login's three outside the bearer — with a session's
cookie admitted beside the bearer, and answers shaped for the console's
screens: the search's playground row, the task board, the funnel. An
automation — a script, a CI job, a cron — that wanted to store one concept
needed a token with `admin`, and learned the routes from a table in the
README that nothing kept true.

Three ways were on the table:

1. **A new set of handlers for automations.** Every route twice, and two things
   to keep in step: the shape of a write is subtle — `expected_version`, the
   lease's rule, the audit actor — and a second handler of a put is a second
   place for one of them to be forgotten.
2. **The scopes of `/api/admin` split route by route.** The least change, and
   the wrong door: the console's tests move, a contract takes the shape of the
   console's views, and a token with `read` would reach routes that answer the
   whole installation.
3. **The admin API's handlers mounted a second time** under a versioned prefix,
   behind the least scope that fits each, on one table of routes, with a
   document generated from the code.

## Decision

The third. `/api/v1` is the automation's door.

- **One table.** `routes()` (`internal/api/v1.go`) is the one list a route of
  either door is a line of: a method, a pattern, a scope, a handler, the doors
  that mount it, and what the document says of it. `Register` walks it: the
  admin door mounts its lines route for route as before, and `/api/v1` mounts
  the lines of `v1`. The console's tests run unchanged — that is the proof
  that nothing of the admin API moved. A fourth kind of line, `planned`, is in
  the table and in the document and on no server.
- **The least scope.** `read` for every read, `write` for every write; never
  `admin`. `TestRouteTable` pins it — a `GET` is never `write`, another method
  never `read` — so a line cannot grow a scope nobody decided on. The gate is
  the bearer's alone (`bearer.Wrap`): the door reads no cookie, because a
  session is the console's — `admin` and no restriction — and has no place on
  a door a script calls.
- **The token's restriction holds on every route**, drawn as everywhere
  (AGENTS.md §5, rule 3): 404 on a read of a foreign bundle, 403 on a write.
  It costs nothing here because the handlers are the admin API's, which already
  draw it.
- **The contract is generated, not written.** `docs/api/openapi.yaml` is
  OpenAPI 3.1.0, built by `internal/api/openapi.go` from the table and from the
  Go types the handlers decode and write — `github.com/google/jsonschema-go`
  derives each body's and answer's schema from the type. `TestOpenAPIDocument`
  builds it again and fails on one byte. Nobody edits the file: `go test
  ./internal/api/ -run TestOpenAPIDocument -update-openapi` rewrites it, and
  the diff is read in the pull request. The cost is that a body or an answer
  is a named type to be in the document at all: the types both doors share are
  named once in `v1.go`, and the admin door writes the same bytes as before.
- **A shape that is the console's is not v1's.** Where an admin handler answers
  a view of a screen, v1 has a handler and a type of its own, as `statusView`
  is. The search is the one today: the admin API answers the playground's row,
  v1 answers `service.Result` itself — what `memory_search` shapes before the
  tool's byte budget — through `searchV1`, with no new service method.
- **The index.** `GET /api/v1` answers every active token: the version, and
  the routes its scopes allow — a method, a path and a scope each. An
  automation finds its way without the document. The document itself is in the
  repository; no route serves it, and the index does not pretend one does.
- **The actor says the door.** A write is audited as `api:<token name>`, as the
  admin API's is `admin:<token name>`; a claim through this door is held from
  `http-api`. The audit log can tell a script's write from a person's click.
- **Left out, and the document says so:** CORS (a bearer token has no place in
  a browser), rate limits beyond the login's, webhooks (nothing is pushed —
  [`docs/mcp.md`](../mcp.md) §6a), the installation's routes — tokens, the
  login, status, stats, the logs, the pulse, the graph, the board and its move,
  the reorder, the creating and deleting of a bundle — and the lease route,
  whose answer is the task's own through a claim.
- **Three operations are planned and not built:** `memory_remember` (an episode
  appended), `memory_edit` (a section's edit) and `memory_deprecate`, which MCP
  has and no HTTP route has. Their lines are in the table, marked `x-planned`
  in the document and `planned` in the index; on a server they answer 404. They
  are the next step, and building none of them here kept this step to a door
  over handlers that already existed.

## Consequence

- An automation is given a token with `read` and `write`, never the admin one,
  and reaches nothing of `/api/admin` (SECURITY.md, "Tokens").
- A route is added to the table once; the document, the index and the mounts
  follow, and a test fails on a document the code left behind. What the test
  cannot see: that a handler reads every query parameter its line declares —
  the declaration is by hand, beside the route, and a parameter the handler
  reads and the line does not name is caught in review.
- The document declares 3.1.0 though the latest published revision was 3.2.1
  on 2026-12-07 (looked up at <https://spec.openapis.org/>): the design named
  3.1.0, every tool reads it, and a revision is not moved without a reason.
- `required` and `additionalProperties` are not derived: the document describes
  what an answer holds, not what a client must send — the MCP server's rule for
  its own schemas. A `json.RawMessage` is any JSON.

## Evidence

- `TestRouteTable` — the least scope on every line of `/api/v1`, a planned line
  on no server; `TestOpenAPIDocument` — the file and the code, byte for byte.
- `TestV1Routes` walks every route with a token that has its scope and validates
  each answer against the generated schema. On its first run it found two real
  drifts: `expected_version`'s 201 was documented as 200, and a `json.RawMessage`
  was derived as an array.
- `TestV1BundleRestriction` — a token restricted to another bundle: 404 on every
  read, 403 on every write; `TestV1Index` — the index for four tokens, among
  them one with a restriction and one with `read` alone; `TestV1Actor` — the
  audit row names `api:<token name>` and the lease `http-api`;
  `TestV1SearchIsTheAgentsAnswer` — the v1 search is `service.Result`, with
  none of the console's fields.
- The admin API's tests are unchanged, and green on the merged tree.
- The README's three calls were run by hand on a scratch server — a container
  of the pinned image, a binary of this branch, `testdata/smoke` imported, no
  embeddings endpoint — and pasted as they answered (2026-12-07).
