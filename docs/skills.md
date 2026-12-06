# A skill is a folder

A skill in the Agent Skills format is a directory: `SKILL.md` — `name` and
`description` in a YAML frontmatter, the instruction in the body — and
whatever the instruction needs next to it: scripts, references, templates.
Without those files the instruction is a promise the agent cannot keep, so
capsa loads a skill whole: the `SKILL.md` as the Skill concept, the other
files as the skill's files, stored with it.

The format is the Agent Skills specification,
<https://agentskills.io/specification>, read on 2026-12-03. This page is what
capsa does with it. The Task and Skill model it extends is in
[tasks-skills.md](tasks-skills.md); the contract of the tools is in
[mcp.md](mcp.md).

## 1. The model

- **The `SKILL.md` is the Skill concept** (`type: Skill`), stored under
  `skills/<name>`. The name is the frontmatter's, else the folder's. When the
  frontmatter declares no `type`, capsa adds one line, `type: Skill`, right
  after the opening `---`; every other byte stays as it is. A file that
  already declares the type is stored byte for byte.
- **The other files of the folder are skill files** of that concept: a path
  relative to the folder, a media type, a size, a SHA-256 and the content.
  A directory is implied by a file's path and is stored as nothing. Files
  are not chunked, embedded or searched: an agent finds a skill through its
  `SKILL.md` and reads a file by its path.
- **Files are current only and are replaced as a set** with every write of
  the skill. The concept's versions keep each `SKILL.md`; nobody keeps an
  old file. A write with no files removes them all; `skill_put` without the
  `files` argument leaves them alone.
- **`skill_put` without `files`, `memory_store` of a Skill and
  `skill_deprecate` never touch the files.** A deprecated skill keeps them
  and stays readable. A deleted skill takes its files with it: the delete's
  own request drops them with the concept.

The limits, as constants in `okf/skill_folder.go` and in the schema of
`skill_put`:

| limit | value |
| --- | --- |
| a file | 64 KiB (`okf.MaxSkillFileSize`, 65 536 bytes) |
| a skill | 64 files, `SKILL.md` not counted (`okf.MaxSkillFiles`) |
| a path | 500 bytes (`okf.MaxSkillFilePath`) |

## 2. What is refused, and how

A refused file refuses the whole write: nothing of the skill is stored, and
the error names the file by path — never its content.

- **Not text.** A file must be UTF-8 (a byte order mark is tolerated) with no
  NUL byte. A binary file — an image, a PDF, an executable — is refused by
  path. Binary assets wait for the blobs of the roadmap (design.md, §8 item
  4): they need content-addressed storage, compression and text extraction,
  which a skill file is not.
- **Too long, or too many.** Over 64 KiB; the sixty-fifth file is the one
  named.
- **A path not in its normal form.** Paths are relative to the skill's
  folder and slash-separated: no `..`, no absolute path, no backslash, no
  empty or `.` segment, no drive letter, no control character.
- **Two files that differ only by case** (`README.md` and `readme.md`): they
  would be one file on a case-insensitive disk, and the export writes real
  folders. A file spelled like `SKILL.md` under another case is refused too:
  it is the skill's own file.
- **A symbolic link** is refused by path and never followed — in a skill's
  folder, and where a skill folder should be. Every read goes through an
  `os.Root`, so a link swapped in under the walk cannot lead outside either.
- **A `SKILL.md` without a frontmatter or without a description.** The
  format requires both. A `type` that is set to something else than `Skill`
  is refused (`ErrNotASkill`): the file claims to be another kind of
  concept. A `type` that is set but empty is refused as well: capsa would
  otherwise leave two `type` keys in the file.

What capsa does **not** enforce of the format: that `name` matches the
folder (capsa takes the frontmatter's name, whatever the folder is called),
and the bounds the format puts on a field (`description` 1 024 characters,
`compatibility` 500). Those are the linter's to say. A dot-path inside a
skill folder (`.env.example`, `.gitignore`) is a file like any other; a
dot-directory of a skills root is not looked into.

## 3. Stored in plaintext

A file's content is a content property of a `SkillFile` node, behind a
`HAS_FILE` edge from its skill: content, stored in plaintext, as written,
read and written only in `internal/store`, never logged — capsa seals
nothing and no key exists
([journal 020](journal/020-2026-12-03-encryption-is-removed.md)). The skill
files came after capsa 0.1.0, so no released version ever sealed one, and
nothing here reads the form that release sealed.

Everything that holds for content holds for a file:

- `sha256` is a fingerprint of the content, like a concept's `content_hash`:
  it confirms a guess. So are `path`, `media_type` and `size`.
- The embedding provider never sees a file (files are not embedded); a
  reader's token does, as it does the concept.

## 4. The write, and what "atomic" means

`PutSkillWithFiles` (and `skill_put` with `files`) goes in this order:

1. **Every file is checked** — pure validation, before anything is read or
   written. A bad file answers here, and the concept does not change:
   `TestPutSkillWithFilesRefusesABadFile` writes a changed body with a bad
   file and asserts the version, the content and the files are as they were.
2. **One request** — the store's files lane of the ordinary concept write.
   The checks that needed a read happen ahead of it (the name, the scope on
   the type a write replaces); the write's own conditions — the expected
   version, the lease rule — sit in the lane's predicate, and a conflicting
   write is sent again whole. The concept, its chunks and the bundle's
   edges go through the same `writeConcept` every concept write uses, and
   the files ride inside it, each a `SkillFile` node behind a `HAS_FILE`
   edge, the old ones dropped through the lane's own relationships; the
   request body is measured before it is sent — a skill never splits
   across requests. The audit rows follow: the files' `skill.replace_files`
   — its detail the fingerprints, each file's path and content hash in
   path order, and the paths that were removed — then the skill's
   `skill.put` as the write's last entry — two rows, the files' the lower
   id, so a reader of the change feed takes a page and never assumes an
   order within one write. An unchanged set — the same paths, each with
   the sha256 of the new content — writes nothing: not rewritten, not
   audited.

They were two commits — the concept, then the files — and a failure
between them left the new `SKILL.md` with the previous files, asking for the
same call again. One request now: a refused file or a failed write leaves
the skill exactly as it was.

A directory import (`ImportSkills`) reads **every** folder and checks every
name before anything is written: one bad file in the last folder refuses the
import, and not even an empty bundle is left behind. The concepts are then
written one request a skill — the SKILL.md, its chunks, its links and its
files inside it — as `capsa import` writes a bundle's: a sequence of
requests, not atomic. A run that fails leaves what it stored, its row says
`complete: false`, and the same command finishes the work; the prune runs
only after every write succeeded.

## 5. The service API

Every method takes `ctx` and the calling `*store.Token`; the bundle
restriction holds on each path (a foreign bundle reads as `ErrNoBundle`, a
write into one is `ErrForbidden`). Writing needs the `skills` scope, reading
the `read` scope (the transports check `read`; the service does not).

| Method | What |
| --- | --- |
| `PutSkillWithFiles(ctx, tok, slug, name, description, body string, files []SkillFileInput, expectedVersion int, opts ...WriteOption) (*ConceptView, bool, error)` | `PutSkill` with the skill's files: `files` is the whole set after the write (an empty slice removes them all), and the concept and the files are **one request** (§4). `expectedVersion` is `PutSkill`'s: absent is no check, `MustNotExist()` creates only, another value must match. The view is the concept's; the bool is `created`. |
| `ListSkillFiles(ctx, tok, slug, name string) ([]SkillFileInfo, error)` | The skill's files without their content, in path order; by name or by path. An empty list for a skill without files. |
| `GetSkillFile(ctx, tok, slug, name, file string) (*SkillFile, error)` | One file with its content. A path that cannot be a file's is `ErrInvalidSkillFile`; a file the skill does not hold is `store.ErrNotFound`. |
| `ImportSkills(ctx, actor, dir, slug string, prune bool) (*SkillImportStats, error)` | The CLI's: every subdirectory with a `SKILL.md` becomes a skill. No token — the actor is the command's. |
| `ExportSkills(ctx, slug, dir string, overwrite bool) (skills, files int, err error)` | The CLI's: every skill of the bundle as a folder under `dir`. |

**Shapes.** `SkillFileInput` is `{path, content}`. `SkillFileInfo` is
`{path, media_type, size, sha256, created_at}`; `SkillFile` is that with
`content`. `sha256` is a fingerprint of the file's plaintext, stored beside
the stored `content` — what `skill_get` answers in `files[]` and as `file`
with `file`: it lets a client verify a download byte for byte, and it
confirms a guess to anyone who holds the graph, like `content_hash`
(SECURITY.md, "The fingerprints"). `SkillImportStats` is `{skills, created, updated, unchanged,
removed, files, pending_chunks}`. The media type is capsa's own table, from
the extension (`text/markdown`, `text/x-sh`, `application/json`, …), and
`text/plain` for an extension it does not know.

**Errors and their status.** `ErrInvalidSkillFile` (a refused file, the path
in the message), `ErrInvalidSkill`, `ErrNotASkill` → 400;
`store.ErrNotFound`, `ErrNoBundle` → 404; `ErrForbidden` → 403;
`ErrVersionConflict`, `ErrExists` → 409. `ErrDirNotEmpty` is an export's
refusal: the CLI answers exit 1 and names `--yes`.

**Audit.** `skill.put` for the concept (PutSkill's row), `skill.replace_files`
for the files when they changed, `bundle.import_skills` for an import — each
with identifiers and counts, never a file's content.

## 6. The CLI

```bash
capsa import --dir ~/skills --slug kb --skills [--prune] [--index=false]
capsa export --slug kb --dir /tmp/skills --skills [--yes]
```

- **`capsa import --skills`** (`-k`): the directory is one of Agent Skills.
  Every subdirectory directly under it that holds a `SKILL.md` becomes a
  skill; the folder's files come along. A README or a lock file next
  to the folders is ignored. `--prune` keeps its meaning and nothing more: a
  Skill concept of the bundle whose path the directory no longer holds is
  removed, with its files — other concepts stay. `--wrap` is refused with
  `--skills` (a usage error). A re-import is cheap: an unchanged `SKILL.md`
  writes no version, an unchanged set of files writes nothing. An existing
  bundle keeps its title and its description.
- **`capsa export --skills`** (`-k`): writes each skill back as a folder,
  `<name>/SKILL.md` exactly as stored and its files byte for byte — files
  `0600`, plaintext: treat the directory as you treat the key. It writes into
  a directory that does not exist yet or is empty, and **refuses a
  non-empty one unless `--yes`** (`-y`): nothing on disk is overwritten
  silently, and with `--yes` only the files of the skills written are
  replaced. A skill whose name is not a skill name, or two skills of one
  name, refuse the export before anything is written.
- **`capsa import` prints one JSON document**, whatever it did: the stats of
  the import with its indexing step inside (`embedded`: how many pending
  chunks were embedded; `pending_chunks`: how many still wait). Why nothing
  was embedded goes to stderr. A script reads stdout as one answer.

**The round trip is the proof.** `testdata/skills/` holds three skills — one
whose `SKILL.md` already has `type: Skill`, nested folders, a script, a
reference, a dot-file — and `TestSkillsRoundTrip` imports it, exports it,
and compares every file: byte for byte, except that a `SKILL.md` without a
`type` comes back with one line more.

## 7. Not in this release

- **Binary assets** (images, PDFs, executables): refused by path. They wait
  for the blobs of the roadmap — content-addressed, compressed, with
  text extraction — which a skill file is not (design.md, §8 item 4).
- **Files in search.** A file is not chunked or embedded; `memory_search`
  finds a skill by its `SKILL.md`. An agent reads a file by its path, from
  the listing.
- **The folder as a unit in other OKF consumers.** A plain `capsa export`
  writes the `SKILL.md` as a concept file (`skills/<name>.md`) and no file:
  the folder exists only in capsa's model and comes out with `--skills`.
