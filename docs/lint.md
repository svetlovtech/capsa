# The OKF linter

`capsa lint` checks an OKF v0.3 bundle — a directory, or one stored in capsa —
and tells an agent what a consumer will make of it. The engine is the public
`okf` package (`okf.LintBundle`, `okf.LintContent`), the fixes are
`okf.ApplyFixes` and `okf.FixContent`, the service wraps them for stored
bundles, and the import reports what the linter found.

The spec is permissive on purpose, and so is the linter:

- **error** — the bundle is not conformant (§11.1), or a file cannot be read as OKF. A
  conformant bundle has **zero errors however ugly it is**.
- **warning** — a SHOULD of the spec is violated, or something an agent will trip on.
- **info** — worth knowing: trust, staleness, history, structure.

Nothing that the spec merely asks for is an error. Where this differs from the
first draft of the rule list, see [Decisions](#decisions).

## CLI

```bash
capsa lint --dir PATH                 # a bundle directory (no database needed)
capsa lint --slug SLUG                # a stored bundle, read through the service
capsa lint --dir PATH --format json   # text (default) | json | sarif
capsa lint --dir PATH --strict        # warnings fail too
capsa lint --dir PATH --fix           # dry run: what would change, exit 1 if anything would
capsa lint --dir PATH --fix --yes     # write the files (through the bundle root)
capsa lint --slug SLUG --fix --yes    # a new version of each fixed concept, actor cli:lint
capsa lint --dir PATH --exclude PATTERN  # left out of the lint and of its hygiene (repeatable; capsa import's patterns)
capsa lint --rules                    # id, severity, spec section, description
```

Exit status: **0** without errors; **1** with errors, with warnings under
`--strict`, or when a `--fix` dry run would change something (so a
script notices that nothing was written); **2** for a
usage error (no target, both targets, an unknown format, `--yes` without
`--fix`, `--fix` with `--format sarif`, `--exclude` without `--dir`).

The text format is `path:line: severity [rule] message`; the bundle itself is
`-`, and a finding about a file as a whole has no line. The last line is the
verdict: `7 files checked: 3 errors, 11 warnings, 5 info. The bundle is not
conformant.` A bundle whose links name targets that are not in it gets one line
after the verdict — the missing targets, ranked by the links that point at them,
the first five: `3 link targets nobody wrote; the most wanted: gone.md (4
references), pic.png (2 references), wants.md (1 reference)`.

The hygiene comes after that line — [where the mess
is](#the-hygiene-of-a-bundle), in one block, the same for a directory and for a
stored bundle; a directory's block ends with `Backlog: none — a directory has no
episode log.`, a stored bundle's with its waiting episodes. `--format json`
carries the same under a `hygiene` key beside the report's keys — no `backlog`
in a directory's — an additive key: what read the report before reads it still.
SARIF is as it was, and a `--fix` run prints the run alone.

A file whose frontmatter does not parse is a finding, not the end of the lint:
the scan runs leniently for the linter (`okf.ScanBundleWith` with
`ScanBundleOptions{Lenient: true}`), collects the file in `Bundle.FileErrors`
with its content, and the other files are still linted. `capsa import` keeps
the strict scan: a file it cannot read still stops the import.

`--format sarif` prints SARIF 2.1.0 for code scanning: one run, the whole
registry as the driver's rules, one result per finding with a `region` when the
finding has a file, relative URIs, and a `partialFingerprints` hash of the rule,
the path and the message (never the line number, so an alert survives a line
shift). `gh code-scanning upload lint.sarif` accepts it.

## Fixes

Only deterministic, lossless edits, each tied to a finding whose `Fix` says what
it is: a `title` from the first ATX heading (else the filename), a
`description` from the first prose line (the logic behind `WrapDocument`), and
`okf_version` quoted as written (so `0.10` becomes `"0.10"`, not `"0.1"`). The
fixer edits lines and never re-marshals the frontmatter (§4: a producer should
not re-serialize what it did not change): a new key goes right after `type:`
(a description after `title:`), an existing empty key is set in place, and every
other line, every unknown key, the body, the BOM and the line endings are kept
byte for byte. No fix ever removes a key or a line of prose. Every edit is
checked before it is kept — the result must parse and hold the intended value —
and fixing a fixed file changes nothing.

## Rules

| id | severity | spec | what it says | fix |
|---|---|---|---|---|
| `OKF-E001` | error | §4, §11.1 | The frontmatter block has no closing --- line, does not parse as YAML, or is not a mapping. |  |
| `OKF-E002` | error | §4 | The frontmatter repeats a key; capsa refuses the file. |  |
| `OKF-E003` | error | §4 | The file is not valid UTF-8. |  |
| `OKF-E004` | error | §8, §9 | log.md, or an index.md below the bundle root, carries frontmatter. |  |
| `OKF-E005` | error | §9 | A log.md date heading is not an ISO 8601 YYYY-MM-DD date. |  |
| `OKF-W001` | warning | §3.2 | A .md file has frontmatter but no type: it is not a concept, and capsa skips it. |  |
| `OKF-W002` | warning | §5 | A timestamp is not an RFC 3339 date-time with an offset, nor a full-date. |  |
| `OKF-W003` | warning | §5.5 | stale_after does not parse, so the concept is never fresh. |  |
| `OKF-W004` | warning | §5.1, §5.2, §10.2, §11.2 | A generated, verified, sources or parameters entry lacks its REQUIRED key; consumers ignore it. |  |
| `OKF-W005` | warning | §7 | generated.by, verified[].by or sources[].author is not in actor form. |  |
| `OKF-W006` | warning | §5.4 | status is not draft, stable or deprecated; capsa excludes the concept from current knowledge. |  |
| `OKF-W007` | warning | §5.4 | superseded_by on a concept whose status is not deprecated. |  |
| `OKF-W008` | warning | §5.4, §6.2, §10 | A path field names a concept or a file that is not in the bundle. |  |
| `OKF-W009` | warning | §6.1 | A [[wikilink]] is not a link in OKF and never becomes an edge. |  |
| `OKF-W010` | warning | §6 | A link target or a path field contains an unencoded space or a bad percent-escape. |  |
| `OKF-W011` | warning | §6 | Two paths differ only by case; paths are case-sensitive. |  |
| `OKF-W012` | warning | §5.1 | A footnote label has no sources entry with that id. |  |
| `OKF-W013` | warning | §4.2 | A code fence is never closed: everything after it is code, with no headings. |  |
| `OKF-W014` | warning | §4.2 | The concept has no body: nothing to read, chunk or embed. |  |
| `OKF-W015` | warning | §8 | An index entry points at a file that is not in the bundle. |  |
| `OKF-W016` | warning | §4.2, Appendix B | A Citations body section is the v0.1 form; claims are attributed with footnotes joined to sources[].id. |  |
| `OKF-W017` | warning | §10.2 | An Attested Computation has no runtime, so it is never attestable. |  |
| `OKF-W018` | warning | §12 | The declared okf_version is newer than the 0.3 capsa knows, or not of the form <major>.<minor>. |  |
| `OKF-W019` | warning | §6 | A link target or a path field resolves outside the bundle root: it is external, and capsa never resolves it. |  |
| `OKF-W020` | warning | §4, §8.1 | okf_version is a number or a boolean, not a quoted string: 0.10 would read as 0.1. | quote `okf_version` as written |
| `OKF-W021` | warning | §4.1, §11.2 | tags is a scalar, not a YAML list: it reads as one tag and is never split at commas. |  |
| `OKF-W022` | warning | §5.1 | Two sources entries share an id, so a footnote cannot tell them apart. |  |
| `OKF-W023` | warning | §10.3 | An Attested Computation has neither a computation path nor a fenced block in its Computation section. |  |
| `OKF-I001` | info | §4.1 | No title: capsa shows the filename. | `title` from the first heading, else the filename |
| `OKF-I002` | info | §4.1 | No description: search snippets and index entries have nothing to show. | `description` from the first prose line |
| `OKF-I003` | info | §5.2, §5.3 | No generated: the concept is unverified by construction. |  |
| `OKF-I004` | info | §5.3 | No verification is current: every verified event is older than generated.at. |  |
| `OKF-I005` | info | §5.5 | now is past stale_after: check the content again; stale does not mean false. |  |
| `OKF-I006` | info | §5.4 | A deprecated concept names no superseded_by, so a consumer cannot offer a replacement. |  |
| `OKF-I007` | info | §6.1 | A link target is not in the bundle: knowledge that nobody has written yet. |  |
| `OKF-I008` | info | §8 | A concept is not listed in the index.md of its directory. |  |
| `OKF-I009` | info | §8 | An index entry has no description. |  |
| `OKF-I010` | info | §4 | The file starts with a byte order mark or uses CRLF line endings. |  |
| `OKF-I011` | info | §4.2 | Heading levels skip a level; structure helps agents. |  |
| `OKF-I012` | info | §4.2 | The body has no heading. |  |
| `OKF-I013` | info | §12, §12.1 | The bundle declares no okf_version, or one before 0.3: capsa reads it with the v0.3 rules and applies no earlier-version fallback. |  |
| `OKF-I014` | info | §3.2 | A .md file has no frontmatter: it is not a concept; capsa skips it on import, and memory_put refuses it. |  |
| `CAPSA-W002` | warning | capsa: Task | A Task status is not one of open, in_progress, done, failed, cancelled. |  |
| `CAPSA-W003` | warning | capsa: Task | x-capsa-depends-on names a concept that is missing from the bundle, or one that is not a Task. |  |
| `CAPSA-W004` | warning | capsa: Task | A Task's x-capsa-rank is not an integer. |  |
| `CAPSA-W005` | warning | §4.1 | A top-level frontmatter key is neither in OKF v0.3's vocabulary nor x-prefixed: capsa keeps it as written and never reads it. |  |
| `CAPSA-W006` | warning | capsa: hygiene | The body is over 32 KiB: larger than one answer's budget, so a reader meets it in parts. |  |
| `CAPSA-W007` | warning | capsa: hygiene | A line looks like a secret (a private key, a token by its prefix, a JWT, a value assigned to a secret's name): capsa stores it as written and sends it to the embeddings provider; the import refuses it unless told. |  |
| `CAPSA-I015` | info | capsa: hygiene | A current concept has no link in and no link out: it is found by its own words alone. |  |
| `CAPSA-I016` | info | capsa: hygiene | The title is one word: not distinctive beside its likes in search and the console. |  |
| `CAPSA-I017` | info | capsa: hygiene | Two current concepts share a title once case and whitespace are normalised. |  |

51 rules: 5 errors, 29 warnings, 17 infos. `capsa lint --rules` prints the same
table from the registry (`okf.Rules()`); the ids never change and are never
reused. The `OKF-` rules cite the spec; the `CAPSA-` rules cite the Task model
of capsa or its hygiene (`capsa: hygiene`: what capsa knows of a bundle the
spec is silent about). The Task model is `type: Task` with
`x-capsa-depends-on: [ids]` (concept ids, bundle-relative, without `.md`) and
the statuses `open`, `in_progress`, `done`, `failed`, `cancelled`.

**Retired ids, never to be used again:** `CAPSA-E001` (`skill-name`) and
`CAPSA-W001` (`skill-description`) left the registry with the Skill feature
([#163](https://github.com/svetlovtech/capsa/issues/163)). A file of a type
capsa gives no meaning — a stored `type: Skill` concept among them — is an
ordinary concept: the spec's rules alone apply to it.

A finding may quote a heading, a key, a link target, an actor string or a
vocabulary value of the file it names — never body prose — and it goes back to
the caller and never into a log line. The service logs the slug and the counts.

### The hygiene rules

The six `capsa: hygiene` rules — and `CAPSA-W005`, which cites §4.1 — see what
the spec leaves open and an agent trips on. None is an error.

- **`CAPSA-W005`, an unknown key.** The vocabulary is the top-level keys of OKF
  v0.3: `type`, `title`, `description`, `resource`, `tags` (§4.1), the families
  of §5 (`sources`, `generated`, `verified`, `status`, `superseded_by`,
  `stale_after`), the contract fields of §10.2 (`runtime`, `parameters`,
  `computation`, `executor`, `attester`), `usage_window` (§5.1) and the legacy
  `timestamp` of v0.1 (Appendix B). Anything else that does not start with `x-`
  is one finding a key, at the key's line. §4.1 says: "Producers SHOULD name
  their own keys `x-<producer>-<name>`" — a SHOULD, so a warning. What capsa
  makes of such a key: it stays in the file as written and is neither read nor
  ranked; an extension takes `x-`. (Read on 2026-12-07 in the upstream v0.3
  `SPEC.md`; the spec's own example of §10.2 carries `usage_window` beside
  `sources`, which is why that key is in the vocabulary.)
- **`CAPSA-W006`, a giant body.** Over 32,768 bytes after the frontmatter —
  the default byte budget of one answer (`CAPSA_MCP_MAX_RESULT_BYTES`), so
  `memory_get` pages it and a reader meets it in parts. Two ways out: split
  the concept, or give it headings so that its chunks follow its structure.
- **`CAPSA-W007`, what looks like a secret.** Over every Markdown file the
  linter reads, a line at a time — the frontmatter values and the body alike,
  a fenced block as any line, since a key pasted into an example is a key all
  the same. Four kinds: a private key's block (`-----BEGIN … PRIVATE KEY-----`),
  a JWT (three base64url parts, the first two a JSON object), an API key by its
  vendor's prefix — OpenAI, Anthropic, GitHub, Slack, AWS, Google, GitLab,
  Hugging Face, OpenRouter; the patterns are the vendors' own, read on
  2026-12-08 and named beside each in `okf/lint_secret.go` — and a long value
  that looks like nothing a person writes, assigned to a secret's name
  (`api_key:`, `password=`, `"client_secret":`). Precision over recall: a
  placeholder is not a finding (`<…>`, `YOUR_…`, `xxxx…`, one character
  repeated), and the message names the line and the kind, never the value. It
  is a warning among the others in `capsa lint`; `capsa import` refuses a
  directory in which the rule finds something, before anything is written
  (README, "OKF in 15 lines"). A file whose frontmatter block never closes is
  scanned all the same, and a file the import wraps is asked again of the
  very bytes it stores: nothing is stored that was not scanned.
- **`CAPSA-I015`, an island.** A current concept (draft or stable; a Task is
  never one) with no link in and no link out. The edges are the body links that
  resolve to a concept of the bundle — what capsa makes on its graph; a path
  field makes none, a link to a file that is not a concept makes none, and a
  link to itself is no neighbour. An index entry is not an edge either. Found by
  its own words alone: link it to what it belongs with, or deprecate it.
- **`CAPSA-I016`, a title of one word.** One field after trimming — the way the
  engine's word search tokenises too, where a run of Han or kana characters is
  one term. Not distinctive beside its likes in search and the console. No
  title at all is `OKF-I001`.
- **`CAPSA-I017`, a title shared.** Two current concepts whose titles are equal
  once case and whitespace are normalised; the finding is on each of them, at
  its `title:` line, and names the others.

**The missing targets.** `LintReport.MissingTargets` is what `OKF-I007` reports
one finding at a time, counted: each link target that is not in the bundle, by
the bundle path the links resolve to, with how many links point at it — the
most wanted first, a tie in target order. It is demand made visible: the
knowledge the bundle itself asks for. An absent list means every link resolved;
the JSON carries the whole list, the text format names the first five.

A bundle of stored concepts sees the same rules with the caveats above: a link
to an asset or a plain `.md` file leaves a concept an island and counts as a
missing target, because capsa does not store what it points at.

### Directory or stored bundle

A stored bundle keeps concepts only: `index.md` and `log.md` are not stored
(the export regenerates the index), assets and the plain `.md` files are not
stored either. A report over a stored bundle therefore has the neighbors and the
ids, but:

- `OKF-E004`, `OKF-E005`, `OKF-W015`, `OKF-I008`, `OKF-I009` (the reserved
  files) and `OKF-I014` (a plain `.md` file) do not run; `OKF-W011` sees the
  concepts only.
- `OKF-W020` cannot fire (there is no root `index.md`); the version the store
  recorded stands in for it (`OKF-W018`, `OKF-I013`).
- A link to an asset, to a plain `.md` file, to a directory, or to `index.md`
  / `log.md` reads as broken (`OKF-I007`): capsa cannot know it exists.
- `OKF-I010` never fires for a byte order mark: `ParseConcept` strips it before
  the content is stored.

The report says which it is: `"source": "directory"` or `"source": "stored"`.

### The hygiene of a bundle

A lint says what is wrong a line at a time; a bundle the linter calls clean can
still be a mess ([Decisions](#decisions)). Both doors answer where: `capsa lint
--dir DIR` over the scanned files and `capsa lint --slug SLUG` over the stored
bundle read once — the report and a summary built over the report and the
concepts' facts (a path, a type, a writer) — and the text format prints the
block after its verdict:

```
Hygiene of kb: 4 concepts (4 current); islands 2, unknown_keys 3, giants 0, one_word_titles 2, shared_titles 0, no_description 2, unverified 2, stale 0, dangling_links 1, missing_targets 1.
unknown keys most used: owner (2 concepts), priority (1 concept)
1 link target nobody wrote; the most wanted: run/gone.md (1 reference)
by folder (concepts, islands, unknown_keys, giants, one_word_titles, no_description):
  run                 2    2    1    0    1    2
  services            2    0    2    0    1    0
by type (concepts, islands, unknown_keys, giants, one_word_titles, no_description):
  How-to              2    2    1    0    1    2
  Service             2    0    2    0    1    0
by writer (concepts, islands, unknown_keys, giants, one_word_titles, no_description):
  (none)              2    2    1    0    1    2
  agent:a             2    0    2    0    1    0
Backlog: nothing waiting.
```

One count a signal: the findings of `CAPSA-I015` (islands), `CAPSA-W005`
(unknown keys — a concept with two counts two; the keys most used name each with
the concepts carrying it, ten at a time), `CAPSA-W006` (giants), `CAPSA-I016`
(one-word titles), `CAPSA-I017` (shared titles), `OKF-I002` (no description),
`OKF-I003` (unverified), `OKF-I005` (stale) and `OKF-I007` (dangling links);
the most wanted are the missing targets' first five. The same counts come by
folder (the first segment of the path; `.` is the bundle's root), by type (the
frontmatter's `type`; `(none)`) and by writer (`generated.by`; `(none)` when a
concept has no `generated`), the rows by their concepts, the most first, ten at
a time — and **the share is the row's to read**: a row carries its concepts, so
a reader sees which folder's concepts are mostly islands, and whose template
forgets links. The backlog is a stored bundle's alone: the consolidation queue —
the waiting episodes and the oldest of them — read without a page of notes. The
summary is asked for, never run by the worker: one lint reads every concept's
content, as the lint route does.

Counts and identifiers alone leave the service — a folder, a type, a key's name
and a writer, as the change feed's are — never a body, a title or a description.
`Service.Hygiene(ctx, tok, slug)` answers it, `LintHygieneAs` gives the report
and the summary in one read to the CLI, and `GET /bundles/{slug}/hygiene`
carries it to both doors ([the admin routes](#the-mcp-tool-and-the-admin-routes)).
A directory gets the same block — from `okf.HygieneOf`, the one grouping, a
pure function of a report and the concepts' facts (`okf.ConceptFacts`), which
the service calls for a stored bundle and the command line for the files it
scanned — and its last line says there is no backlog: `Backlog: none — a
directory has no episode log.`; its JSON carries the summary with no `backlog`
key.

### One file, no bundle

`okf.LintContent(id, dir, content, opts)` is the check before a `memory_put`.
The rules of the file run — the hygiene of one file too: an unknown key, a
giant body, a title of one word; a write's `lint` counts the first as a
warning — and the rules that need the neighbors do not: a broken link, a path
field that names a missing concept, Task dependencies, the index, the version,
an island, a shared title, the missing targets.

## Service

```go
// A report over a stored bundle; a bundle the token may not read answers
// ErrNoBundle, exactly like an unknown one.
func (s *Service) LintBundle(ctx context.Context, tok *store.Token, slug string, opts okf.LintOptions) (*LintReport, error)

// The same without a calling token (the CLI).
func (s *Service) LintBundleAs(ctx context.Context, slug string, opts okf.LintOptions) (*LintReport, error)

// The safe fixes: a dry run says what would change and writes nothing; apply
// stores a new version of each fixed concept through PutConcept, under the
// calling token (the write scope), and audits bundle.lint_fix. The report is
// the one after the run.
func (s *Service) FixBundle(ctx context.Context, tok *store.Token, slug string, apply bool) (*LintReport, []FixedConcept, error)

// The same with an actor instead of a token (the CLI writes as cli:lint).
func (s *Service) FixBundleAs(ctx context.Context, actor, slug string, apply bool) (*LintReport, []FixedConcept, error)

// The inline check before a memory_put.
func (s *Service) LintContent(conceptPath, content string, opts okf.LintOptions) []okf.Finding
```

```go
type LintReport struct {
	Bundle     string `json:"bundle"`
	OKFVersion string `json:"okf_version,omitempty"`
	Source     string `json:"source"` // "directory" | "stored"
	okf.LintReport          // findings, errors, warnings, infos, files, missing_targets
}

type FixedConcept struct {
	Path    string   `json:"path"`    // the concept id
	Applied []string `json:"applied"` // the fixes, as their descriptions
	Version int      `json:"version"` // after the write; 0 in a dry run
}

// Hygiene(ctx, tok, slug) (*Hygiene, error): where the mess of a stored bundle is —
// the counts of the whole bundle, the same by folder, by type and by writer, the
// unknown keys most used, the most wanted targets and the backlog.
// LintHygieneAs(ctx, slug) (*LintReport, *Hygiene, error): both in one read, for the CLI.
```

The content is read through the store (`ListConceptContents`) and written
through `PutConcept`, so the one door for content holds — and the lease rule with
them: a fix that touches a task another holder has claimed is refused until
the task is free — `okf_lint` with `fix: apply`, the admin route and the CLI's
`FixBundleAs` alike ("the task is held by another token") — because a claimed
task is its holder's to write: a writer with no token of its own holds no lease,
so any live lease refuses it (2026-12-03; the CLI used to land).
`ImportStats.Lint` carries `ImportLint` — `Errors`, `Warnings` and `top_rules`, the five rules with the most findings: the lint never blocks an import. A write answers `LintCounts` alone (the two counts), and its tool's schema does not move.

## The MCP tool and the admin routes

**`okf_lint`** is registered on `main` (`internal/mcp/lint.go`): the linter
never refuses a concept and changes nothing unless `fix` is `apply`. It is
not marked read-only on purpose — a host that auto-approved reads would
store fixes without asking.

| parameter | | |
|---|---|---|
| `bundle` | string | a stored bundle: lint it |
| `path` | string | with `bundle`: lint that concept only. With `content`: the draft's concept id |
| `content` | string | a draft OKF file: the inline check, the rules of one file, without the bundle (cannot be fixed here; write the fixed text with `memory_put`) |
| `fix` | `"none"` (default) \| `"dry_run"` \| `"apply"` | `dry_run` says what apply would change; `apply` stores the safe fixes as new versions — the `write` scope, a whole bundle, with no `path` |

Output: one JSON object — the `LintReport` (`source` `"stored"` or
`"content"`, `errors`, `warnings`, `infos`, `files`, `findings[{rule,
severity, path, line, message, fix}]`), plus `fixes[{path, applied,
version}]` with a fix, and `truncated`, `findings_total` when the byte budget
cut the findings. A finding may quote a heading, a key or a link target, never
body prose; the report goes back to the caller and never into a log line.

The admin routes (`internal/api/lint.go`): `GET
/api/admin/bundles/{slug}/lint` answers the report of a stored bundle, and
`POST /api/admin/bundles/{slug}/lint/fix` answers `{report, fixes}` — a dry
run unless the body says `{"apply": true}`, which stores the fixes. Both are
behind the admin scope and answer 404 for a bundle the token may not read;
the fix is refused with 403 for a bundle outside a restricted token's list.
`GET /api/admin/bundles/{slug}/hygiene` — `/api/v1` has it behind `read` —
answers [the hygiene of a stored bundle](#the-hygiene-of-a-bundle) as
one JSON object: counts and identifiers only, 404 for a bundle the token may
not read.

## Decisions

The severities follow the spec and the official validator
(`validate.py` in the OKF repository) rather than the first draft of the rule
list:

- **`runtime` missing on an Attested Computation** (`OKF-W017`) and **an
  unknown `okf_version`** (`OKF-W018`) are warnings, not errors. Both are
  conformant: §10.2 tells consumers not to show a value as attested, §12 says
  a consumer *should not refuse* a bundle whose version it does not know. The
  official validator reports `W111` and `okf-version-supported` the same way.
- **A path that escapes the bundle** (`OKF-W019`) is a warning: §6 defines such
  a value as external, and a bundle that lives in a subdirectory of a larger
  repository may legitimately link outside itself. capsa never resolves it.
- **A broken link** (`OKF-I007`) is an info, below the official `W115`: §6.1
  calls it "knowledge that nobody has written yet", and `--strict` must not
  fail a bundle for planning ahead.
- **`okf_version` unquoted** (`OKF-W020`) is a warning, above the draft's info:
  §4 says producers SHOULD quote what looks like a number, and `0.10` really
  reads as `0.1` in every YAML reader.
- **A `.md` file without frontmatter** (`OKF-I014`) is an info; the draft asked
  for a warning only when a file has frontmatter but no `type` (`OKF-W001`),
  and a README is what §3.2 explicitly allows.

`tags` as a scalar (`OKF-W021`) and a duplicate `sources[].id` (`OKF-W022`) are
in because an agent writes them and a consumer silently reads them wrong: one
tag named `deploy, ansible`, a footnote that cannot tell two sources apart.

The hygiene rules are warnings and infos, never errors: an unknown key is
conformant (§11.2: consumers must not reject keys they do not know), and a
giant body, an island and a poor title are nothing the spec speaks about. The
unknown key is a warning and not an info because §4.1 has a SHOULD for it;
the other four have no word in the spec, and are infos but the giant body — a
reader meets a giant in parts, which is something an agent trips on. A real
bundle was measured before the rules were written (2026-12-07, 898 concepts):
the linter called it clean while most of its concepts carried keys capsa never
reads, half were islands, and 268 links asked for 80 concepts nobody wrote.

## Go API

```go
type Finding struct {
	Rule     string   `json:"rule"`     // OKF-W006
	Severity Severity `json:"severity"` // error | warning | info
	Path     string   `json:"path"`     // bundle-relative; "" is the bundle
	Line     int      `json:"line"`     // 1-based; 0 for a file or the bundle
	Message  string   `json:"message"`  // one sentence
	Fix      string   `json:"fix,omitempty"`
}

func LintBundle(b *Bundle, opts LintOptions) (*LintReport, error)
func LintContent(id, dir string, content []byte, opts LintOptions) []Finding
func ApplyFixes(fixable []Finding, files map[string][]byte) (changed map[string][]byte, applied []string, err error)
func FixContent(id, dir string, content []byte, opts LintOptions) (fixed []byte, applied []string, err error)
func Rules() []Rule
func RuleByID(id string) (Rule, bool)

type MissingTarget struct {
    Target     string `json:"target"`     // the bundle path the links resolve to
    References int    `json:"references"` // how many links point at it
}
```

`LintReport.MissingTargets` (`json:"missing_targets,omitempty"`) is ranked —
references first, then target — and absent when there is none.

`LintOptions{Now, OKFVersion}`: `Now` is the clock of the staleness rule (the
zero value is now); `OKFVersion` overrides the declared version. The report is
ordered by path, line and rule, and equal from one run to the next.
`ScanBundleWith(root, ScanBundleOptions{Lenient: true})` is the lenient scan;
`ScanBundle` is unchanged for its callers.
