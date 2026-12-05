# 034. A long default page is slim (2026-12-05)

## Context

`memory_list` answered a page of 100 whole rows, and on real data that was
the dearest default answer of the catalog: 19.3 KB and 6 715 tokens
(`o200k_base`, a proxy) for 120 short notes, where `bundle_id` — one value on
every row, for a caller that named the bundle — was 38 B of a 193 B row,
`updated_at` 26 more, and up to the whole byte budget with described rows
(docs/mcp.md §6). The usability test with real agents (OpenCode and Claude
Code, 2026-12-05) said how the page is read: of 30 `memory_list` calls in the
40 run logs of its three stands, in 17 runs, 11 were the default page — in 10
runs — and the six default pages of the 120-note bundle were each the first
list of that bundle in their run; three runs (Claude Code, «list `pages`»)
took the second page by cursor, two (OpenCode) narrowed with `fields`. Of the
seven projections the agents asked for, four named `updated_at`, three
`description`, none `bundle_id`.

## Decision

The page keeps its 100 rows and its default **projection** slims: called with
neither `limit` nor `fields`, a page of more than 50 rows carries `path`,
`type`, `title`, `status` and `version` a row and says so (`slim: true`). The
whole row is `limit` away, a key the page leaves out is `fields` away, and a
page of 50 rows or fewer — the last page of a listing — is what it was.
Measured on the same 120 notes: 8.3 KB and 2 374 tokens.

Rejected: halving the default to 50 rows. The rule set before the test asked
for it only if the agents read 50 rows or fewer, or asked for a second page
in fewer than one run of six. They read the first page whole (7.2–7.7k tokens,
the first list of that bundle in five runs of five) and one agent took the
second page in three runs of three: a page of 50 would have put rows 51–100
behind one more call in every run that read the page whole. Rejected too:
leaving the default as it was — the default is what the agents pay (11 calls
of 30 were the default page).

## Consequence

A long default page costs 57 % fewer bytes and 65 % fewer tokens; a short
listing is unchanged byte for byte. A caller that wants `description` or
`updated_at` off a long page asks for them — the answer's `slim: true` and
the tool's description say which keys are there. Not measured: the agents on
the slim page — that no run used a key of a default page it did not name in a
projection of its own is read off the logs, and a run of the test's «list»
scenario on this binary is the proof still owed.

## Evidence

`internal/mcp/tools.go` (`listOutput.Slim`, `slimAbove`, `slimKeys`, `list`);
`internal/mcp/server_test.go`: `TestListFields`, `TestListSlimFollowsTheRowCount`
(50 rows whole, 100 slim; `limit` and `fields` never slim),
`TestListPagesThroughTheService` (each page against its row count). The
measurement: `out/mcp1c/measure.out` in the research tree (MCP1a's
`measure.py` on this binary, the label `list.page100`); the agents' calls:
`out/mcp1b/*/calls/`.
