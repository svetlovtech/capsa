# 042. Skills leave capsa: built before anyone asked, removed whole (2026-12-07)

## Context

The Skill feature was four days old. [Journal 004](004-2026-12-02-tasks-and-skills.md)
made `type: Skill` a concept with a scope of its own; [journal 014](014-2026-12-03-a-skill-is-a-folder.md)
made it a folder, its files stored in the concept's own request. By 2026-12-06 it
was four MCP tools (`skill_list`, `skill_get`, `skill_put`, `skill_deprecate`) and
their group, the `skills` scope, two lint rules, four admin routes, the
`--skills` flags of `capsa import` and `capsa export`, a document, a row on the
landing and a checkbox in the console.

Nobody had asked for it. It came from the roadmap's own list — «Skills over MCP
(`io.modelcontextprotocol/skills`)» was an item of v0.3 — and was built ahead of
the extension it imitated. Nothing of it was measured: no benchmark asked a
question of a skill, and the reports under `docs/eval/` hold no line of it. The
catalog paid for it on every turn — the two tools that carried files were
1.0 KB of every listing that named them ([`docs/mcp.md`](../mcp.md) §3) — and
every write path carried a rule for a type no agent of the owner's
had written.

The owner's word of 2026-12-06, 21:58–22:02 UTC: «Skills думаю пока можно удалить
… совсем из capsa» — and, once understood: «Ну я имею в виду что инструмент skill
удален должен быть». «Пока»: the item may come back, as the standard extension.
The issue is [#163](https://github.com/svetlovtech/capsa/issues/163).

## Decision

**The Skills feature leaves capsa whole.** No switch that turns it off, no alias,
no deprecated tool: the house rule is no dual support.

- **What went** ([the first step](https://github.com/svetlovtech/capsa/pull/168)):
  the four tools, their schemas and their group; the `skills` scope and its bit;
  `type: Skill` in the domain layer — the vocabulary of `okf` (`SkillType`,
  `SkillName`, `ValidSkillName`), the folder parser, the two lint rules
  `CAPSA-E001` and `CAPSA-W001`, whose ids are retired and never reused; the skill
  files — the `SkillFile` label, the `HAS_FILE` edge, the files lane of the
  concept's write; the four admin routes; the `--skills` flags; the smoke test's
  skills step.
- **What went in this step:** the console's checkbox — a scope the form offers and
  the server refuses is a bug — with the kind groups of the logs and the pulse and
  a skill's name in a concept's view; the present tense of the README, AGENTS.md,
  SECURITY.md, CONTRIBUTING.md, the setup skill, the landing and the release
  notes; `docs/skills.md`; the skills half of `docs/tasks-skills.md`, which is
  `docs/tasks.md` now.
- **What stays.** *A stored `type: Skill` concept is an ordinary concept*: read,
  searched, listed, exported and edited like any other — nothing drops stored
  data. *The files stored beside it stay where they are*, served by nothing and
  dropped by nothing, in a graph written before 2026-12-06: a label or an edge
  that leaves the schema is never dropped at a start. *No token is locked out*: a
  token whose stored scopes carry `skills` authenticates and keeps its other
  scopes — the gate ignores a scope that no longer exists — and a new token cannot
  be given it: `capsa token create --scopes …,skills` and `CAPSA_TOOLS=…,skills`
  are refused by name, and the message says the scope or the group was removed.
  *The three audit kinds* `skill.put`, `skill.replace_files` and
  `bundle.import_skills` stay as names the change feed reads: a row of a past
  build renders as an unknown kind, never as an error.
- **Where it may return:** the v0.3 item, as the standard MCP extension
  (`io.modelcontextprotocol/skills`), if anyone asks for it — and nothing of this
  implementation is kept for that.

**Rejected.** *A switch that turns the feature off* — a code path nobody runs is
a code path nobody tests, and the catalog would keep its two read tools. *Keeping
the type and the scope without the tools* — a rule on every write path for a
concept nobody writes. *Keeping the files, as the first piece of «Files and
assets»* — a door with one caller, closed; the lesson stays (a file's content is
content, and the request body is measured before it is sent) for the day the
item is asked for.

## Consequence

The catalog is seventeen tools in four groups; a `read` token lists 8, `write`
17 ([`docs/mcp.md`](../mcp.md) §3a). The linter has 45 rules. Tasks are untouched —
the lease, the task tools and the Task rules are what the two shared, and only
the Skill half went. AGENTS.md, SECURITY.md and three comments under
`internal/` cite `docs/tasks.md §3` for the lease: the section numbers of that
page did not move when its second section emptied, so a cite of the past still
lands. An upgrade needs one thing of a person who has
skills with files: 0.2.0's `capsa export --skills` before it — the files stay in
the graph, but nothing serves them.

## Evidence

The first step: [#168](https://github.com/svetlovtech/capsa/pull/168) — the
scope and the group refused by name (`TestTokenScopesAndBundles`,
`TestWrapIgnoresAScopeThatNoLongerExists`), a stored Skill put by `write`
(`TestEditConceptScopeAndBundle`), the rows of a past build read in the feed
(`TestChangesReadsTheRowsOfAPastBuild`), a `type: Skill` file linted by the
spec's rules alone (`okf/lint_test.go`). This step: `internal/adminui` — its tests
pass on the rebuilt bundle; `scripts/doc-links.py` answers 0 broken;
`scripts/readme_figures.py` exits 0.
