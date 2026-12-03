# 003. The MCP server on the official SDK, revision 2026-07-28 (2026-12-03)

## Context

capsa 0.1.0 spoke MCP through `github.com/mark3labs/mcp-go` v1.7.0 with seven
tools and text-only answers. The owner's requirement for 0.2.0: "MCP must
follow the latest specification and work normally in OpenCode Code Mode; make
our tool more effective." Tasks, skills and the OKF linter existed in the
service layer with no transport reaching them. A previous agent assigned the
migration spent thirteen hours on look-ups and wrote almost nothing.

The facts, looked up on 2026-12-03: the revision in force is 2026-07-28 (the
versioning page names it as current; the date 2026-11-18 on that page is its
own `dateModified`, not a revision); the official Go SDK's latest release is
v1.9.0; OpenCode V2's client probes `server/discover` for the revision by
default, auto-opens a `subscriptions/listen` for list changes, and — the fact
that decides the shape of every answer — hands the model's code the text
content of a result, using `structuredContent` only when there is no text.

## Decision

- **The official SDK, not mcp-go.** Stateless Streamable HTTP, `server/discover`,
  the `_meta` triple and the header checks, output schemas derived from the
  handler's output type and validated on the way out, both protocol eras over
  one handler and over stdio: all in the SDK. mcp-go v1.7.0 had none of the
  revision. Staying on it was rejected: it would mean implementing the
  revision by hand beside a library built for the one before.
- **One object, two serializations.** Every tool answers with its data in
  `structuredContent` and the same object as the text. The brief asked for
  "structuredContent carries the data, a short text carries the summary"; in
  Code Mode the text is all the model's code receives, so a summary there
  would lose the data. The wire carries the bytes twice; what reaches the
  model once is complete.
- **A catalog per scope set.** One SDK server per combination of a token's
  read, write and skills scopes, built once and cached; its `tools/list`
  holds only what the token may call, in a fixed order restored by a
  middleware (the SDK sorts by name). A tool the scopes leave out answers,
  when called, with the scope it lacks rather than "unknown tool".
- **The configuration decides what an agent sees** (`CAPSA_TOOLS`): a memory
  server that is only a memory server must not carry the task, skill and lint
  tools into the catalog a model reads on every turn. A disabled group's tool
  is an unknown tool on that server.
- **A byte budget in the MCP layer**, 32 KiB by default — about fourteen times
  the largest default answer measured over `testdata/smoke` — with windows
  (`offset`, `next_offset`) for a long content, a marker on shortened search
  chunks, and pages with opaque cursors.
- **`Origin` is validated** with the standard library's cross-origin
  protection (the SDK applies none), and the transport's Host check is off:
  it refused a same-host reverse proxy that keeps the public Host, and capsa
  has no ambient credentials for a rebinding attack to ride.
- **Push and resources: evaluated, not built; an automation is the pattern.**
  The catalog does not change while the process runs, so
  `notifications/tools/list_changed` — the one core notification OpenCode acts
  on — has nothing to announce. OpenCode's events are the MCP Events
  extension, whose automations subscribe with push (`events/stream`); the
  official Go SDK v1.9.0 lets a server send only its six typed notifications,
  so push waits for the SDK. What works today costs no push: an OpenCode
  automation polls the feed (`memory_changes`) every few minutes with a Code
  Mode script and no model, keeps its cursor in `state`, and steers the
  session only when something changed — verified end to end in an isolated
  OpenCode. The TTL and a `catalog_hash` in `memory_whoami` cover the catalog.
  Resources were rejected: a second read path with less than `memory_get`
  gives, and no subscription OpenCode's client drives.

## Consequence

A model's code can `JSON.parse` every answer and trust its shape; a host can
auto-approve the reads and cache the catalog for a minute; a token's catalog
is exactly what it may call. The catalog costs more than before (25 375 bytes
for every tool against 4 583 for seven): output schemas and longer
descriptions, and ten tools a token could not call before — which is what
`CAPSA_TOOLS` is for. The service's types are the wire's: a nil slice is `[]`
where the tools normalize it, and the store's JSON names are the store's to
tag. What waits for the service: `memory_edit`, `expected_version`, skill
files and the feed — their schemas are written and tested, and nothing is
advertised that a handler does not honour.

## Evidence

`internal/mcp/` (the server, the tools, the budget, the cursors and their
tests over HTTP with the revision's headers and `_meta`), `cmd/capsa/mcp.go`
and its end-to-end stdio test, `internal/api/admin.go` (the lint, task and
skill routes), `config.go` (`CAPSA_INSTRUCTIONS_FILE`,
`CAPSA_MCP_MAX_RESULT_BYTES`, `CAPSA_TOOLS`), `scripts/smoke.sh` (the wire
format), `docs/mcp.md` (the contract and the measurements).
