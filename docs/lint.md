# The OKF linter

`capsa lint` checks an OKF v0.3 bundle — a directory, or one stored in capsa —
and tells an agent what a consumer will make of it. The engine is the public
`okf` package (`okf.LintBundle`, `okf.LintContent`, `okf.ApplyFixes`); the
service wraps it for stored bundles, and the import reports what the linter
found.

| Severity | When |
| --- | --- |
| error | The bundle is not conformant (§11.1), or a file cannot be read as OKF. A conformant bundle has zero errors however ugly it is. |
| warning | A SHOULD of the spec is violated, or something an agent will trip on. |
| info | Worth knowing: trust, staleness, history, structure. |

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
capsa lint --dir PATH --check-urls      # ask the external URLs whether they answer (CAPSA-W010); the linter's one network call
capsa lint --rules                    # id, severity, spec section, description
```

| Exit | When |
| --- | --- |
| 0 | no errors |
| 1 | errors; warnings under `--strict`; a `--fix` dry run that would change something, so a script notices that nothing was written |
| 2 | a usage error: no target, both targets, an unknown format, `--yes` without `--fix`, `--fix` with `--format sarif`, `--exclude` without `--dir` |

The text format is `path:line: severity [rule] message`, and its last line
is the verdict: `7 files checked: 3 errors, 11 warnings, 5 info. The bundle is
not conformant.` A file whose frontmatter does not parse is a finding, not
the end of the lint: the other files are still linted (`capsa import` keeps
the strict scan). `--format sarif` prints SARIF 2.1.0 for code scanning, with
a `partialFingerprints` hash of the rule, the path and the message.

## Fixes

Only deterministic, lossless line edits, each tied to a finding whose `Fix`
says what it is: a `title` from the first ATX heading (else the filename), a
`description` from the first prose line, `okf_version` quoted as written. The
frontmatter is never re-marshalled: a new key goes right after `type:`, an
empty key is set in place, and every other line, the body, the BOM and the
line endings are kept byte for byte. No fix removes a key or a line of prose;
each edit is kept only when the result parses and holds the intended value.

## Rules

| id | severity | spec | what it says | fix |
|---|---|---|---|---|
| `OKF-E001` | error | §4, §11.1 | The frontmatter block has no closing --- line, does not parse as YAML — the finding says why, in the parser's words: a value holding a colon-space (`: `) or a space-hash (` #`) is quoted — or is not a mapping. |  |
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
| `OKF-W024` | warning | §5.4 | `superseded_by` names the concept itself, or a chain of `superseded_by` that closes on itself: a consumer that follows it finds no replacement. The finding is on each deprecated concept whose chain reaches a loop — a concept that only leads into the loop, and is no member of it, among them — and names the chain from there. A chain that ends in a current concept is no finding. |  |
| `OKF-W025` | warning | §5.1, §5.2 | `generated.at`, a `verified` event's `at` or a `sources` entry's `last_modified` is later than now (`LintOptions.Now`): a clock ahead, a year mistyped, or a record that was not made. The finding is on the date's line — on the line of the alias when the date, its event or its list is reached through a YAML alias — and names the key, the date and now's day. A full-date is a day: it is later only when now is a whole day before it. `stale_after` is a bound and is never reported; a timestamp of another form is `OKF-W002`'s alone. |  |
| `OKF-W026` | warning | §4.2 | Two headings of one body have the same text once case and whitespace are normalised: a link's anchor and `memory_get`'s `section` cannot tell them apart. The finding is on the second and on every one after, and names the heading and the line of the first; a line inside a code fence is not a heading. A heading that looks like a secret — the patterns of `CAPSA-W007` — is never quoted: the finding names the two lines and the heading's length. |  |
| `OKF-I001` | info | §4.1 | No title: capsa shows the filename. | `title` from the first heading, else the filename |
| `OKF-I002` | info | §4.1 | No description: search snippets and index entries have nothing to show. | `description` from the first prose line |
| `OKF-I003` | info | §5.2, §5.3 | No generated: the concept is unverified by construction. |  |
| `OKF-I004` | info | §5.3 | No verification is current: every verified event is older than generated.at. |  |
| `OKF-I005` | info | §5.5 | now is past stale_after: check the content again; stale does not mean false. |  |
| `OKF-I006` | info | §5.4 | A deprecated concept names no superseded_by, so a consumer cannot offer a replacement. |  |
| `OKF-I007` | info | §6.1 | A link target is not in the bundle: knowledge that nobody has written yet. The finding of a concept in a folder says where the link resolves from and to — the path `missing_targets` names; one whose link, read from the bundle's root, names a file of the bundle, says so and gives the link from the root to write: a link is read from the concept's own folder, and one that starts with `/` from the root. |  |
| `OKF-I008` | info | §8 | A concept is not listed in the index.md of its directory. |  |
| `OKF-I009` | info | §8 | An index entry has no description. |  |
| `OKF-I010` | info | §4 | The file starts with a byte order mark or uses CRLF line endings. |  |
| `OKF-I011` | info | §4.2 | Heading levels skip a level; structure helps agents. |  |
| `OKF-I012` | info | §4.2 | The body has no heading. |  |
| `OKF-I013` | info | §12, §12.1 | The bundle declares no okf_version, or one before 0.3: capsa reads it with the v0.3 rules and applies no earlier-version fallback. |  |
| `OKF-I014` | info | §3.2 | A .md file has no frontmatter: it is not a concept; capsa skips it on import, and memory_store refuses it. |  |
| `OKF-I015` | info | §5.4, §6.4 | A current concept's body link or mapped field points at a deprecated concept: the edge stands, and a reader is sent to what was replaced. The finding is on the current concept and names the target's path; a deprecated concept's own links are no findings. |  |
| `CAPSA-W002` | warning | capsa: Task | A Task status is not one of open, in_progress, done, failed, cancelled. |  |
| `CAPSA-W003` | warning | capsa: Task | `x-capsa-depends-on` names a concept that is missing from the bundle, one that is not a Task, or a Task that is deprecated. A deprecated Task is never `done`, so its dependent stays out of the queue while the dependency stands; a dependency the bundle does not hold makes no edge, and the queue does not wait for it. |  |
| `CAPSA-W004` | warning | capsa: Task | A Task's x-capsa-rank is not an integer. |  |
| `CAPSA-W005` | warning | §4.1 | A top-level frontmatter key is neither in OKF v0.3's vocabulary nor x-prefixed: capsa keeps it as written and never reads it. |  |
| `CAPSA-W006` | warning | capsa: hygiene | The body is over 32 KiB: larger than one answer's budget, so a reader meets it in parts. |  |
| `CAPSA-W007` | warning | capsa: hygiene | A line looks like a secret (a private key, a token by its prefix, a JWT, a value assigned to a secret's name): capsa stores it as written and sends it to the embeddings provider; the import refuses it unless told. |  |
| `CAPSA-W008` | warning | capsa: hygiene | A value of the bundle's manifest (x-capsa-links, x-capsa-write, x-capsa-required in the root index.md) has the wrong shape: the import stores no manifest and the bundle keeps what it had. |  |
| `CAPSA-W009` | warning | capsa: hygiene | A field the manifest maps (x-capsa-links) names a value that is not a concept of the bundle: no edge is made. |  |
| `CAPSA-I015` | info | capsa: hygiene | A current concept has no link in and no link out: it is found by its own words alone. |  |
| `CAPSA-I016` | info | capsa: hygiene | The title is one word: not distinctive beside its likes in search and the console. |  |
| `CAPSA-I017` | info | capsa: hygiene | Two current concepts share a title once case and whitespace are normalised. |  |
| `CAPSA-I018` | info | capsa: hygiene | A key under x-capsa- in the bundle root's index.md is not one capsa knows: it is not kept at an import. |  |
| `CAPSA-W010` | warning | capsa: hygiene | An external URL of a concept — a `resource`, a source's `resource`, a link of the body — does not answer in ten seconds or answers 404, 410 or a 5xx. It runs by the flag alone (`capsa lint --dir --check-urls`): without it the linter asks nothing. A finding prints the URL without its query and without its fragment, and nothing of the answer. |  |
| `CAPSA-W011` | warning | capsa: hygiene | A line, or a value of the frontmatter, looks like personal data: an email address, a phone number, a bank card number, a passport-like number. capsa stores it as written and sends it to the embeddings provider. An email address under a key the spec gives to an actor — `sources[].author` (§5.1), `generated.by` and a `verified` event's `by` (§5.2) — is the bundle's own record and no finding. The message names the kind and the place — the key, or the line — and never the value; `--fix` offers nothing. |  |
| `CAPSA-W012` | warning | capsa: hygiene | The bundle's manifest names, for the concept's type (x-capsa-required in the root index.md), a frontmatter field the concept does not carry. memory_store does not check it. |  |
| `CAPSA-W013` | warning | capsa: Task | A Task's x-capsa-assign is not one login as the accounts of an installation are named — lower-case letters, digits, '.', '_', '@' and '-', at most 64 bytes: a list, a second line, an upper-case letter, a space or another form. A write refuses the file. |  |
| `CAPSA-W014` | warning | capsa: Task | A Task's x-capsa-receipt is neither seen nor declined, a declined receipt carries no x-capsa-receipt-reason, or the reason stands beside a seen receipt or with no receipt. A reader takes any other receipt for no receipt, and a reason beside no decline is shown by nobody; `--fix` offers nothing. |  |
| `CAPSA-I019` | info | capsa: hygiene | The body is over 400 words: the 90th percentile of the words of a document's body on the public corpus, rounded to the next hundred. Split it in concepts that each hold one thing, linked. |  |

64 rules: 5 errors, 39 warnings, 20 infos. `capsa lint --rules` prints the same
table from the registry (`okf.Rules()`); the ids never change and are never
reused. The `OKF-` rules cite the spec; the `CAPSA-` rules cite the Task model
of capsa or its hygiene (`capsa: hygiene`: what capsa knows of a bundle the
spec is silent about). The Task model is `type: Task` with
`x-capsa-depends-on: [ids]` (concept ids, bundle-relative, without `.md`),
`x-capsa-assign: <login>` (one addressee, an account of the installation; absent
is nobody) and the statuses `open`, `in_progress`, `done`, `failed`,
`cancelled`.

A finding may quote a heading, a key, a link target, an actor string or a
vocabulary value of the file it names — never body prose — and it goes back
to the caller and never into a log line. A heading that looks like a secret is
never quoted. The service logs the slug and the counts.

`--check-urls` turns on `CAPSA-W010` for a directory alone: every external URL
of a concept — `http` and `https`, a `resource`, a source's `resource` and the
links of its body — is asked once, eight at a time, by `HEAD` and on 405 or 501
by `GET`, ten seconds an ask. A 401, a 403, a 429 and a redirect that ends well
are answers; a 404, a 410, a 5xx and a URL that does not answer are findings, on
every line the URL is written on, with the URL's query and fragment left out. The
URLs are asked from the machine the command runs on, through the door
`memory_attach` fetches by: an address that is not on the public Internet — a
loopback, a private range, link-local, a name that resolves to one — is refused
before a connection is made and is a finding, a URL that cannot be reached; a
redirect is asked by the same rule, three at the most; and `CAPSA_FETCH_ALLOW`
lifts the refusal, read as every door reads it — the env files in their order,
then the environment — and on its own: no other setting is read for a
directory's lint, so one that does not load does not hide it; a
`CAPSA_FETCH_ALLOW` that does not load is the command's error, not a URL that
cannot be reached.
Without the flag the linter makes no network call, and a stored bundle is never
asked for: the service has no such door.

`CAPSA-W011` is four patterns, read by shape alone — no model, no network —
over every line of every Markdown file, a fenced block as any line, in a
directory and in a stored bundle alike:

- **email** — `local@domain.tld`. Not a finding under a key the spec gives to
  an actor: `sources[].author`, `generated.by`, a `verified` event's `by`.
- **phone** — ten to eleven digits with separators and a leading `+`, or a
  leading `8` and ten more (`+7 999 123-45-67`, `8 (999) 123-45-67`,
  `+1 415 555 0132`). A bare run of digits is no phone by itself.
- **card** — thirteen to nineteen digits, spaces and dashes allowed, whose
  Luhn check holds; one that fails it is no finding.
- **passport-like** — the shaped numbers of documents: a Russian passport
  (four digits, a space, six), an INN (ten or twelve, its check digit), a
  SNILS (eleven, `XXX-XXX-XXX YY` or bare, its check), a foreign passport
  (nine digits beside the word). The digits alone are not enough: the shape
  holds or the word stands beside, so a date, a version, a unix time, an id of
  digits and an ordinal are no finding.

Of two patterns that match one run the more specific names it: a card, then a
passport-like number, then a phone. On the public corpus (5 186 Markdown files,
2026-12-17) the rule found nine lines — eight with an address, one with a phone
number — and none of a card or a document; each was read on its own, an address
of an institution in an author's line and a phone with a fax, and none was
false. The lint of the corpus by `LintContent` stood at 1.79–2.17 s before the
rule and at 1.82–1.89 s after it (the best of three, three times, interleaved):
the rule is within the machine's spread, 2.5 % of the lint's CPU by a profile.

`CAPSA-W012` reads the manifest's third key, `x-capsa-required`: a mapping of a
type's name to the list of the frontmatter fields a concept of that type carries —
`x-capsa-required: { Run: [owner, service] }` in the root `index.md`. A type's
name and a field's name are letters, digits, `-` and `_`. A null and an empty
mapping are an absent key; a type that names no field is not named. The key is
kept by an import and written by an export as the two others are, and a manifest
stored without it is the default — nothing is required, nothing is backfilled.
A wrong shape is `CAPSA-W008` as the other keys' are: the key not a mapping, a
type not a name, a value not a list, a field not a name — the import stores no
manifest and the bundle keeps what it had.

For each concept whose type the manifest names, a required field absent from its
frontmatter is one finding on the concept, on the line of `type`, naming the type
and the field. The rule reads presence alone, as the frontmatter decodes: a field
present with an empty value is present, and so is one a YAML merge key (`<<:`)
brings; no value reaches a finding. A type the manifest names whose concepts the
bundle has none of is no finding. The rule runs on both doors of the
linter — a directory through the root `index.md`, a stored bundle through the
manifest its settings keep — and by `LintBundle` alone: `memory_store` does not
check the required fields, and `--fix` offers nothing. On the public corpus
(5 186 Markdown files, 2026-12-18) the report is the same before the rule and
after it — no concept there is of a type the manifest names — and the time of
`capsa lint --dir` stood at 1.845 s before and 1.832 s after (the best of three,
three times, interleaved).

| Hygiene rule | What counts |
| --- | --- |
| `CAPSA-W005` | A top-level key outside the vocabulary: `type`, `title`, `description`, `resource`, `tags`, the families of §5 (`sources`, `generated`, `verified`, `status`, `superseded_by`, `stale_after`), the contract fields of §10.2 (`runtime`, `parameters`, `computation`, `executor`, `attester`), `usage_window` and `timestamp` — unless it starts with `x-` or the manifest maps it (`x-capsa-links`). One finding a key. |
| `CAPSA-W009` | A value of a mapped field that is not a concept of the bundle. It counts with `OKF-I007` under `dangling_links`, and its target under `missing_targets`. |
| `CAPSA-W006` | Over 32,768 bytes of body: the default byte budget of one answer (`CAPSA_MCP_MAX_RESULT_BYTES`). |
| `CAPSA-W007` | A private key's block, a JWT, an API key by its vendor's prefix (the patterns are named beside each in `okf/lint_secret.go`), a long value assigned to a secret's name — over every line of every Markdown file, a fenced block as any line. A placeholder is not a finding; the message names the line and the kind, never the value. `capsa import` refuses a directory in which the rule finds something, before anything is written. |
| `CAPSA-W008` | In the bundle root's index.md: `x-capsa-links` not a mapping of a frontmatter field to an edge kind, or `x-capsa-write` not `read_only` or `writable`, or `x-capsa-required` not a mapping of a type's name to a list of field names. A field, a kind, a type's name and a required field are a non-empty name of letters, digits, `-` and `_`. |
| `CAPSA-I015` | A current concept with no link in and no link out. An edge is a body link that resolves to a concept of the bundle; a path field, an index entry or a link to itself makes none. |
| `CAPSA-I016` | A title of one field after trimming. No title at all is `OKF-I001`. |
| `CAPSA-I017` | Two current concepts with the same title once case and whitespace are normalised; the finding is on each, and a group is named once — by the finding on its first concept in path order, every other finding of the group saying how many other concepts carry the title. |
| `CAPSA-I018` | A key under `x-capsa-` in the bundle root's index.md that is none of `x-capsa-links`, `x-capsa-write` and `x-capsa-required`. |
| `OKF-W024` | A deprecated concept whose `superseded_by` reaches no current concept — itself, or a chain that closes on itself. It counts under `supersession_loops`: one finding on each deprecated concept whose chain reaches a loop, a concept that only leads into the loop among them — one concept leading into a loop of two counts three. |
| `OKF-I015` | A current concept's link or mapped field that resolves to a deprecated one. It counts under `links_to_deprecated`, one finding on the current concept. |

`LintReport.MissingTargets` counts each link target that is not in the bundle,
with how many links point at it, the most wanted first. An absent list means
every link resolved; the text format names the first five. Each target names
where its links stand: `from` carries the concept's id and the line of the
first `okf.MostLinkPlaces` of them, in path and line order, and `references`
counts them all — a broken link is found without walking the graph.

### Directory or stored bundle

A stored bundle keeps concepts alone: `index.md`, `log.md`, assets and plain
`.md` files are not stored. A file is in the store only as the source of a
`type: Document` concept, put there by the door of files and read back by its
hash — never by an import ([docs/files.md](files.md)). The report says which
it is: `"source": "directory"` or `"stored"`.

| Over a stored bundle | |
| --- | --- |
| Do not run | `OKF-E004`, `OKF-E005`, `OKF-W015`, `OKF-I008`, `OKF-I009` (the reserved files), `CAPSA-W008` and `CAPSA-I018` (the manifest, in the root `index.md`), `CAPSA-W010` (the network's, by the flag alone) and `OKF-I014` (a plain `.md` file); `OKF-W011` sees the concepts only. |
| Cannot fire | `OKF-W020` (no root `index.md`; the recorded version stands in for `OKF-W018`, `OKF-I013`); `OKF-I010` for a byte order mark. |
| Read as broken (`OKF-I007`) | A link to an asset, a plain `.md` file, a directory, `index.md` or `log.md`. |

### The hygiene of a bundle

A bundle the linter calls clean can still be a mess. Both doors answer where,
in one block printed after the verdict:

```
Hygiene of kb: 4 concepts (4 current); islands 2, unknown_keys 3, giants 0, one_word_titles 2, shared_titles 0, no_description 2, unverified 2, stale 0, supersession_loops 0, links_to_deprecated 0, dangling_links 1, missing_targets 1.
unknown keys most used: owner (2 concepts), priority (1 concept)
1 link target nobody wrote; the most wanted: run/gone.md (1 reference, from run/deploy.md:8)
by folder (concepts, islands, unknown_keys, giants, one_word_titles, no_description):
  run                 2    2    1    0    1    2
  services            2    0    2    0    1    0
by type (concepts, islands, unknown_keys, giants, one_word_titles, no_description):
  How-to              2    2    1    0    1    2
  Service             2    0    2    0    1    0
by writer (concepts, islands, unknown_keys, giants, one_word_titles, no_description):
  (none)              2    2    1    0    1    2
  agent:a             2    0    2    0    1    0
```

One count a signal: the findings of `CAPSA-I015` (islands), `CAPSA-W005`
(unknown keys — the keys most used, ten at a time), `CAPSA-W006` (giants),
`CAPSA-I016` (one-word titles), `CAPSA-I017` (shared titles), `OKF-I002` (no
description), `OKF-I003` (unverified), `OKF-I005` (stale), `OKF-W024`
(supersession loops), `OKF-I015` (links to a deprecated concept), `OKF-I007`
and `CAPSA-W009` (dangling links). Of these, islands, unknown keys, giants,
one-word titles and no description come by folder (the first segment of the
path), by type and by writer (`generated.by`), ten rows at a time, the most
first; a row carries its concepts, so a reader sees which folder's concepts
are mostly islands. The other counts — shared titles, unverified, stale,
`supersession_loops`, `links_to_deprecated` and dangling links — are the
summary's alone: a grouped row has no field for them.

Counts and identifiers alone leave the service — a folder, a type, a key's
name and a writer, never a body, a title or a description:
`Service.Hygiene(ctx, tok, slug)`, `LintHygieneAs` for the CLI, and `GET
/bundles/{slug}/hygiene` on both doors. A directory gets the same block from
`okf.HygieneOf`.

### One file, no bundle

`okf.LintContent` is the check before a `memory_store`. The rules of the file
run, and the rules that need the neighbours do not: a broken link, a path
field that names a missing concept, Task dependencies, the index, the version,
an island, a shared title, a supersession loop, a link to a deprecated concept,
the missing targets.

## Service

The content is read through the store and written through `PutConcept`, under
the lease rule of [tasks.md](tasks.md): a fix that touches a claimed task is
refused until the task is free — `okf_lint` with `fix: apply`, the admin
route and the CLI alike. Each fix is written under the version the run read
its concept at, so a write that landed on the concept since the run listed
the bundle is not written over: the store refuses that fix, the run stops
there naming the concept, the fixes before it stand, and the next run fixes
the concept as it stands. The lint never blocks an import: `ImportStats.Lint`
carries `Errors`, `Warnings` and `top_rules`, the five rules with the most
findings.

## The MCP tool and the admin routes

`okf_lint` (`internal/mcp/lint.go`) never refuses a concept and changes
nothing unless `fix` is `apply`. It is not marked read-only: a host that
auto-approved reads would store fixes without asking.

`memory_store` is the write that refuses: before anything is written it
lints the content as it would be stored, by the rules of one file, and an
error — `OKF-E…`, non-conformance alone — stores nothing and leaves no audit
row; the answer names the path, the count and the findings, each its id, its
line and its sentence ([docs/mcp.md](mcp.md) §6). A warning and an info are
counted in the answer's `lint` and cost the write nothing. `memory_edit`, the
tasks' writes, the admin routes and `capsa import` answer as they did.

| parameter | | |
|---|---|---|
| `bundle` | string | a stored bundle: lint it |
| `path` | string | with `bundle`: lint that concept only. With `content`: the draft's concept id |
| `content` | string | a draft OKF file: the inline check, the rules of one file, without the bundle (cannot be fixed here; write the fixed text with `memory_store`) |
| `fix` | `"none"` (default) \| `"dry_run"` \| `"apply"` | `dry_run` says what apply would change; `apply` stores the safe fixes as new versions — the `write` scope, a whole bundle, with no `path` |

Output: the `LintReport` — `source` `"stored"` or `"content"`, `errors`,
`warnings`, `infos`, `files`, `findings[{rule, severity, path, line, message,
fix}]` — plus `fixes[{path, applied, version}]` with a fix, and
`truncated`, `findings_total` when the byte budget cut the findings
([mcp.md](mcp.md)).

| Route | Answers |
| --- | --- |
| `GET /api/admin/bundles/{slug}/lint` | the report of a stored bundle |
| `POST /api/admin/bundles/{slug}/lint/fix` | `{report, fixes}`: a dry run unless the body says `{"apply": true}` |
| `GET /api/admin/bundles/{slug}/hygiene` (`/api/v1` too, behind `read`) | the hygiene of a stored bundle |

All are behind the admin scope, and a bundle outside a restricted token's
list answers 404 on each, like an unknown one.

## Decisions

The severities follow the spec and the official validator (`validate.py` in
the OKF repository).

| Rule | Why this severity |
| --- | --- |
| `OKF-W017`, `OKF-W018` | Warnings, not errors: §10.2 tells consumers not to show a value as attested, and §12 says a consumer should not refuse a bundle whose version it does not know. |
| `OKF-W019` | A warning: §6 defines a path that escapes the bundle as external. capsa never resolves it. |
| `OKF-I007` | An info: §6.1 calls a broken link "knowledge that nobody has written yet", and `--strict` must not fail a bundle for planning ahead. |
| `OKF-W020` | A warning: §4 says producers SHOULD quote what looks like a number, and `0.10` reads as `0.1` in every YAML reader. |
| `OKF-I014` | An info: a `.md` file without frontmatter is what §3.2 allows; `OKF-W001` is for a file with frontmatter and no `type`. |
| `OKF-W024` | A warning: §5.4 says a consumer SHOULD follow `superseded_by` and give the replacement concept, and a loop gives none. The bundle stays conformant, so it is no error. |
| `OKF-I015` | An info: a deprecated concept is kept for links and history (§5.4) and the edge stands (§6.4); nothing is violated. |
| `CAPSA-W003`, a deprecated dependency | A warning: the claim takes a task whose dependencies are all done, and a deprecated one never is, so the dependent waits until the dependency is done or rewritten ([tasks.md](tasks.md) §1). |
| `OKF-W021`, `OKF-W022` | In because a consumer silently reads them wrong: one tag named `deploy, ansible`, a footnote that cannot tell two sources apart. |
| The hygiene rules | Warnings and infos, never errors: an unknown key is conformant (§11.2), and the spec is silent on the rest. `CAPSA-W005` is a warning because §4.1 has a SHOULD; `CAPSA-W006` because a reader meets a giant in parts; `CAPSA-W009` because the edge a bundle's manifest promises is not made. |

## Go API

`LintOptions{Now, OKFVersion}`: `Now` is the clock of the staleness rule
(the zero value is now); `OKFVersion` overrides the declared version. The
report is ordered by path, line and rule, and equal from one run to the next.
`ScanBundleWith(root, ScanBundleOptions{Lenient: true})` is the lenient
scan.

## The public corpus

`TestLintPublicCorpusConformant` (`okf/lint_test.go`) lints a public corpus
— SciFact as an OKF bundle, [`svetlovtech/capsa-eval`](https://github.com/svetlovtech/capsa-eval)
— with every rule on and holds it to zero errors. The test reads the bundle's
directory from `OKF_EVAL_CORPUS` and skips without it. CI checks the corpus
out at a pinned commit — the `test` job of `.github/workflows/ci.yml`, the
comment beside the commit carrying the day it was looked up — and names the
variable for the test's step alone; a skip there is red. By hand the corpus
clones outside the checkout — the root's tests walk the tree they run in and
would read the corpus's text — into a temporary directory of its own:

```bash
corpus="$(mktemp -d)/capsa-eval"; git clone https://github.com/svetlovtech/capsa-eval.git "$corpus"; git -C "$corpus" checkout <the commit ci.yml pins>
OKF_EVAL_CORPUS="$corpus/scifact/corpus" go test -count=1 -timeout 5m -run '^TestLintPublicCorpusConformant$' ./okf/
```

A finding of the linter's own on the corpus — a rule a conformant bundle trips,
a bound a percentile moved — is fixed in the linter; a file of the corpus out
of conformance is the corpus's to fix, never an allow's.
