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
read. Midway, the MCP branch landed, and its rows were written again from
the code.

## Decision

1. **A document states what is on `main`, or what a written contract fixes
   for a branch in flight — and nothing else.** The contract of the MCP
   server was written by the orchestrator before its code existed: the
   tools, the scope of each, its key parameters, revision 2026-07-28 over
   Streamable HTTP and stdio. The README and the setup skill took their tool
   rows from it, one tool per line, so a correction is a one-line edit, and
   the report of the pass named every claim that waited on the merge. When
   the branch landed, the rows were written again from `internal/mcp` — and
   four of the contract's sentences had not survived the code: tool results
   carry no cache hint (only `server/discover` and `tools/list` do), no
   notification is pushed, `expected_version` was not yet on `memory_put`,
   and `task_claim` with a path renews the lease where the contract had no
   renewal at all. What no contract fixes is not written as done.
2. **A number without a report is removed, not lowered.** `.env.example` and
   the setup skill claimed "+8 points of R@1" for the reranker; `docs/eval/`
   holds three benchmark reports and no reranker measurement, and the README
   of the same first commit already said the stage's numbers were "not
   published yet". Nothing replaced the figure. The same for "the measured
   optimum" of twenty candidates, and for a local model said to be eight
   points weaker than another that no report had measured either.
3. **Where a document and the code disagree, the document is rewritten from
   the code** (`internal/api/admin.go`, `internal/bearer`), not the other
   way round, and the test that pins the code is named next to the text.
4. **A command a document gives is run before it is kept.** The setup skill
   was followed step by step against a scratch database: its Docker Compose
   path could not work (the compose file builds from a checkout, and the
   path downloaded the file alone), `--bundles` needs bundles that exist
   before the step that imports them, and `capsa import` prints two JSON
   documents when it embeds.
5. **The licences of what the binaries bundle are inventoried by a script
   that fails closed** — on a licence it does not recognise, and on a
   `NOTICE` file that is not carried byte for byte — over the modules of the
   six release targets, not the module graph, which names hundreds of
   modules capsa never compiles. One `NOTICE` was found, in a direct
   dependency, and is carried; every release now holds a generated
   `THIRD-PARTY.md`.

## Consequence

A reader of the merged tree gets a README whose tool table is the code's,
with the two tools that are written and not registered named as such. The
journey of the count — seventeen in the contract, eighteen at the owner's
request, seventeen registered and two in flight on `main` — is the reason
the rule is "from the code": a contract is a plan, and the plan moved four
times in a day.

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
  (SECURITY.md), `ca138da` and `da72d4c` (the licences and the release that
  carries them), `1deedeb` (the README with its diagrams), `b1bd2b6` (the
  skill, run end to end), `71eb481` (the console), `1b0944e` (the README's
  MCP rows from the code).
- `git log -S'+8 points of R@1'`: added in `5ae587a`, removed in `8e32357`.
- `docs/eval/`: `models_strict.md`, `models_strict_lenient.md`,
  `models_pplx_v2.md` — no reranker among them.
- The code the SECURITY.md bullet was written from: `internal/api/admin.go`
  (`wholeInstallation`, `allowed`, `existingBundle`, `listBundles`),
  `internal/service/service.go` (`visible`, `allowed`),
  `internal/bearer/bearer.go` (`Wrap`).
- The tool counts in the README, measured over `/mcp` on 2026-12-03: with
  every group on, 8 tools for a read token, 14 for `read,write`, 16 for
  every scope; with `CAPSA_TOOLS=memory`, 4 and 7.
- The console: 72 checks at four widths with and without JavaScript, and
  the 36-check drive of 2026-12-03 run again unchanged
  (`internal/adminui/DESIGN.md`).
- `scripts/thirdparty.sh`: 20 modules on the tree before the MCP merge, 22
  after it, every licence known and one `NOTICE` — `go.yaml.in/yaml/v3`,
  MIT for the files ported from libyaml and Apache-2.0 for the rest.
