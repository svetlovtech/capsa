# 012. A contract written before its code (2026-12-03)

## Context

Five branches were merged into `main` on 2026-12-02 and 2026-12-03: an audit,
tasks and skills, the OKF linter, the README with the landing page and the
admin console, and the distribution chain. Each had updated the documents it
knew about; nobody had made them agree with each other. The owner asked for
the next pass: every human-facing text agrees with the code, and the
repository itself is tidy. Three more branches were being written while it
ran — the MCP server on the official SDK, fixes in the core, the landing
page — so part of what the documents must say was not yet code that could be
read.

## Decision

1. **A document states what is on `main`, or what a written contract fixes
   for a branch in flight — and nothing else.** The contract of the MCP
   server was written by the orchestrator before its code existed: eighteen
   tools (seventeen in its first version, `memory_changes` added the same
   day at the owner's request), the scope of each, its key parameters,
   revision 2026-07-28 over Streamable HTTP and stdio. The README and the setup skill take their tool
   rows from it, one tool per line, so a correction at the merge is a
   one-line edit; the report of the pass names every claim that waits on the
   merge. What no contract fixes is not written as done: the admin routes
   for tasks, skills and the linter stay "planned" in their own documents
   and appear in no table of routes.
2. **A number without a report is removed, not lowered.** `.env.example` and
   the setup skill claimed "+8 points of R@1" for the reranker; `docs/eval/`
   holds three benchmark reports and no reranker measurement, and the README
   of the same first commit already said the stage's numbers were "not
   published yet". Nothing replaced the figure. The same for "the measured
   optimum" of twenty candidates.
3. **Where a document and the code disagree, the document is rewritten from
   the code** (`internal/api/admin.go`, `internal/bearer`), not the other
   way round, and the test that pins the code is named next to the text.
4. **The repository's metadata is changed through the API, read back, and
   recorded before and after** in the report of the pass: the description,
   the homepage and the topics. Each is one call to undo.

## Consequence

Until the MCP branch merges, the README lists eighteen tools where
`tools/list` returns seven. That is the price of writing from a contract,
and it is paid on purpose: the alternative was a README that was true for a
day. The orchestrator reconciles the rows at the merge, from the list the
report gives.

The journal index carries a row for every number taken, with a placeholder
where a branch in flight has not delivered its file; the next free number
is read off the index, not off the directory.

## Case

**Two sentences, opposite meanings, from the first commit.** Symptoms:
SECURITY.md said of a bundle-restricted admin token that it "still sees
every bundle's slug, title and description, and the audit and query logs",
and two sentences later that statistics, the logs, token management and
bundle creation "answer 403 to it". Root cause: both sentences, and the
code that matches the second — `wholeInstallation` refusing the routes of
the whole installation, `listBundles` filtering to the token's bundles —
arrived together in `5ae587a`, the public import: the document described a
behaviour the code it came with did not have. Whether an earlier version of
the service leaked the listing, the public history cannot show; what it does
show is that the first sentence was never read against the code again. Fix:
one bullet, written from the handlers: its bundles against the whole
installation, 404 on a read of a foreign bundle and 403 on a write.
Evidence: `TestAdminTokenBundleRestriction` in `internal/api/admin_test.go`
runs every route of both groups; commit `6c69b58`.

The lesson is the one a merge cannot teach: a grep for the old behaviour
over every document finds the second sentence; reading the first match does
not.

## Evidence

- Commits on `docs/truth`: `8e32357` (the reranker figure), `6c69b58`
  (SECURITY.md), and the commits that follow for the README, the setup
  skill, AGENTS.md and design.md.
- `git log -S'+8 points of R@1'`: added in `5ae587a`, removed in `8e32357`.
- `docs/eval/`: `models_strict.md`, `models_strict_lenient.md`,
  `models_pplx_v2.md` — no reranker among them.
- The code the SECURITY.md bullet was written from: `internal/api/admin.go`
  (`wholeInstallation`, `allowed`, `existingBundle`, `listBundles`),
  `internal/service/service.go` (`visible`, `allowed`),
  `internal/bearer/bearer.go` (`Wrap`).
