# 038. A token carries its own tool groups, and `core` is no default (2026-12-06)

## Context

The catalog is read on every turn: `tools/list` with every group is 15 687 B
for a `read` token, 26 923 B for `read,write` and 29 274 B with every scope
([docs/mcp.md](../mcp.md) §3a). `CAPSA_TOOLS` is the lever, and it is the
installation's: it narrows the catalog for every token at once, so an
installation where most agents only read and write memory and a few work the
tasks showed the tasks to all of them. The composition rule of 2026-12-05 had
already found that no cut of a tool's text reaches 3 % of the catalog — no
group leaves the default and no two tools merge (docs/mcp.md §3) — and the
five tools one agent needs (`memory_search`, `memory_get`, `memory_store`,
`memory_edit`, `memory_whoami`) measured 1 699 tokens against 5 989 for a
`read,write` token with every group: 72 % fewer.

The owner's question of 2026-12-05 (the usability test's report, MCP1i §3):
the tool groups per token and the `core` profile — or short descriptions with
a lazy reference? The recommendation was «yes: the groups per token»; his
word: build it **opt-in**, and whether a new token gets `core` by default
stays his.

## Decision

1. **A token carries tool groups of its own**, given at its creation
   (`token create --tools`, `tools` in `POST /api/admin/tokens`) and kept as
   `tool_groups` on its node. A token without the field — every token made
   before — sees the installation's groups: nothing changes for it. The
   catalog a token is shown is the installation's groups **met** with its own
   and its scopes: a group the installation leaves out is on no token's
   listing, and a scope still takes its tools away. The groups narrow a
   listing; they grant nothing.
2. **`core` is a name a group list holds** — written in docs/mcp.md §3 before
   any code: `memory_whoami`, the two readers and the two writers, and
   nothing else. It is within `memory`: a list holding both is `memory`, and
   `CAPSA_TOOLS=core` narrows memory to it — memory is not turned off. A
   stored list that names nothing the installation holds leaves the core
   tools: a token is never shown nothing.
3. **`core` is no default.** A new token gets the installation's groups until
   the owner says otherwise.

Rejected: a sixth group beside `memory` — it would turn the group off or
double it, where the profile is a part of it. Rejected: short descriptions
with a lazy reference — the descriptions are 4 818 B of the 29 274 (every
tool, every scope; docs/mcp.md §3), so the shortest of them cannot take
72 % away, and the schemas are the rest. Rejected: a tool the token's groups
leave out answered with the scope it needs — it is not this token's to call
at all, so it is an unknown tool (-32602), as a disabled group's is.

Defaults taken on the way (the report of step W2, 2026-12-06): `core` is
accepted in `CAPSA_TOOLS` too, as «a name a group list may hold»; a name that
is no group's is a usage error on the command line — exit 2, before a token
is minted — and 400 on the admin route; `memory_whoami` gained no `tools`
field — its schema is in every cell of the catalog, and `capsa config show`
and the tokens listing are where the groups are read; the two create answers
carry `tools`, and the listing `tool_groups`, only for a token that has
groups of its own.

## Consequence

One installation serves the agent that only reads and writes memory and the
one that works the tasks: `tools/list` is 4 089 B for a `read` token given
`core` and 7 212 B for `read,write`, where `memory` alone is 6 811 and
11 424. A token given a set on a server of every group is shown the
installation's own bytes for that set — equal on the wire, cell for cell —
so a group set costs the same whoever names it.

It commits us to: one SDK server per scope set **and per catalog** (32 at
most a scope set: the meets a token's groups make with the installation's);
`catalog_hash` covering the token's groups; the groups set at creation alone
— there is no update path, a token that needs another group is revoked and
created again, and its client's entry changes with it. The old console's
token form has the one control; the React token screen, when it is built,
takes the field and the list.

## Evidence

`TestParseGroupsHoldsCore`, `TestGroupsMet` and `TestTokenGroupsNarrowTheCatalog`
(`internal/mcp/token_groups_test.go`), `TestWhoamiTellsTheCatalog`, a case of
`TestToolGroups`. `TestCatalogKeptBytes` asks each cell of docs/mcp.md §3a
both ways — `CAPSA_TOOLS=<set>` and a token's `--tools <set>` on a server of
every group — and holds them equal; `TestCatalogBytesDocument` holds the
table to the kept file and `TestCatalogRatchet`'s ceilings hold `core`. The
store and the service: `TestCreateTokenAndLookItUp`,
`TestATokenCarriesItsToolGroups`. The command line and the admin route:
`TestTokenCommands`, `TestAdminTokenToolGroups`.
