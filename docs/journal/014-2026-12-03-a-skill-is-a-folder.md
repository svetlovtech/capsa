# 014. A skill is a folder, and its files are sealed content (2026-12-03)

## Context

The owner's two sentences: "Skills should load completely, even the skill
files and so on" and "the skill files must be encrypted too". A skill in
the Agent Skills format (agentskills.io/specification, read 2026-12-03) is a
directory — `SKILL.md` plus scripts, references, templates — and capsa
stored the `SKILL.md` alone: an instruction without the means to keep it.
The roadmap had files under "Files and assets" (design.md, §8 item 4):
content-addressed blobs, compression, text extraction. That is a project; a
skill's files are a smaller thing that could not wait for it.

## Decision

1. **A skill file is a row, sealed for its natural key.** `memory_skill_files`
   holds one row per file of a skill: `(concept_id, path)` unique, the media
   type, the size, a SHA-256 and the content. The content is sealed through
   the box like every content column, with the associated data
   `memory:skill_file:<concept-id>:<path>:content` — known before the insert,
   so a value is sealed for the row it will have, and a ciphertext moved to
   another file or another skill does not open. Rejected: a blob store
   (content-addressed, zstd) — it is item 4's, and a 4 KiB reference does
   not need it; a file per *version* of a concept — nobody needs an old
   script, and the versions keep each `SKILL.md`.
2. **Text only, 64 KiB a file, 64 files a skill.** UTF-8, a byte order mark
   tolerated, no NUL byte; a binary file is refused by path and nothing of
   the write is stored. The bounds are small on purpose: a skill loads
   whole, so the whole is bounded. Binary assets wait for item 4.
3. **The set is replaced with every write; files are current only.**
   `skill_put` with `files` writes the whole set (an empty one removes them
   all); `skill_put` without `files`, `memory_put` and `skill_deprecate`
   never touch them. An unchanged set writes nothing — not re-sealed.
4. **Validate everything, then the concept, then the files.** Every file is
   checked before anything is read from the database, so a bad file refuses
   the whole write and the concept does not change. The concept then goes
   through `PutSkill`, and the files follow in their own transaction. That
   is two commits: `PutSkill` → `PutConcept` → `UpsertConcept` opens its own,
   and the brief forbade editing those files. A failure between the two
   leaves the new `SKILL.md` with the previous files; the error names the
   version, and the same call completes the write without a second one. One
   transaction needs `UpsertConcept` to take a transaction; the step is
   ready for it (`skillFilesInTx`). Rejected: a second copy of the concept's
   SQL inside the files write — two upserts would drift, and journal 013 is
   about what drift does.
5. **The files take the skill's row lock first**, `FOR KEY SHARE` — the
   mode the foreign key of the insert takes anyway. The mass rewrite locks
   concepts before skill files; a write that takes them in the same order
   waits for the rewrite instead of deadlocking with it.
6. **The audit row of the files write is in the write's transaction**, as
   the working manual asks of a new write path; an empty set is a write too.
7. **The import reads every folder before the bundle exists**; the export
   writes into an empty directory or refuses it (rule 4).
8. **The export's `index.md` links by title again.** The source had
   `[Harbor Lighthouse](…)`, the export wrote the path. Titles are back; byte
   for byte is not reached, because the file is a reserved one that capsa
   does not store, and a hand-ordered list comes back in path order. Storing
   it is a decision about the data model, left to the orchestrator.

## Consequence

A skill in capsa is the folder, whole: an agent reads the instruction and
every file it names, and a dump of the database shows ciphertext for both.
The limits say what a skill may be: a script and a reference, not an image.
The write is atomic against every refusal a caller can make and against
every check the domain has; it is not atomic against a database that fails
between two commits — that is on record, with the way to close it. Files are
not searched: an agent finds a skill by its `SKILL.md` and a file by its
path.

## Case

**An emptied skill left no trace.** Symptoms: a service test counted two
audit rows for three writes of a skill's files, and the newest said
`files: 1` where the last write had emptied the set. Root cause: the set
replace returned early for an empty set — nothing to insert — before the
audit insert, so removing every file was a write the change feed never
mentioned. Fix: the audit row is written after the delete, whatever follows
it. Evidence: `TestSkillFilesAuditCommitsWithTheFiles` (the empty set has
its row, `{"files": 0}`) and `TestPutSkillWithFilesWritesListsReads`.

**The fourth folder refused after three were stored.** Symptoms: a skills
directory with two folders of one skill name imported the other three
skills and created the bundle before it refused the fourth. Root cause: the
name checks ran inside the write loop, per folder, after the upsert of the
previous one; only the file checks ran ahead, in `okf.LoadSkillFolder`.
Fix: every name check — a reserved one, two folders of one name, a skill
of that name already in the bundle — runs before the bundle is resolved,
and nothing is stored before all of them pass. Evidence:
`TestImportSkillsRefuses`: no bundle exists after a refused import.

## Evidence

Commits `633f332` (the store and the sealing), `f2e322b` (the parser),
`26ef459` (the audit row), `af5107c` (the service), `deec6b0` (the CLI),
`5fb50e7` (the export's index). The spine: `TestContentCoverageCanary` writes
a marker through the new path and finds it in no text or jsonb column;
`TestSkillFilesAreSealed`, `TestSkillFileBoundToItsRow`,
`TestEncryptAllAndDecryptAllSkillFiles`, `TestEncryptAllKeepsAConcurrentSkillFileWrite`.
The proof: `TestSkillsRoundTrip` over `testdata/skills/` — every file byte
for byte, a `SKILL.md` without a `type` by one line. The contract:
`docs/skills.md`.
