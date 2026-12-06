# 037. The export follows the change feed: a cursor read before the files, and a delete takes a file away (2026-12-06)

## Context

The engine has no built-in backup, so the owner asked for `capsa mirror` —
a bundle's mirror in a folder, a copy without one. His word of 2026-12-05
let the first slice be built as a draft for his review: an export by the
change feed into a folder, with nothing changed for a user who passes no
new flag. A watcher of the folder and the way back are his next word.

## Decision

- **The feed is the source, not a date on a concept.** The change feed is
  the audit log, and a write that changes knowledge commits with its row
  (§0's fourth fact), so nothing that changed is missing from it; a cursor
  is the log's own number. `capsa export --since CURSOR` walks the feed of
  the bundle from the cursor to its head and writes each concept it named
  **as it is stored now** — the feed carries identifiers, never content,
  and an old version is not restored by an export.
- **The cursor is read before the files.** A whole export prints `cursor`
  before it lists the bundle, and an export with `--since` ends at the head
  of its last page, before it reads a concept. A change committed while the
  files are written is then in them and in the next window, where the same
  bytes are left alone — never in neither. The head read after the files
  was rejected: a write between the listing and the head would be in no
  window.
- **Idempotent by content.** A file already there with the same bytes is not
  rewritten: its time of modification stays, and a folder under git shows no
  difference. That is the whole point of the slice — not the seconds.
- **A delete takes the file away, and the directory it empties.** The
  folder is a mirror, not an archive: a deleted concept must not survive in
  the copy. The test of every path here is one sentence — *the folder ends
  as a whole export into an empty one writes it* — and a kept file, or an
  empty directory, breaks it.
- **A row that names no concept means every concept is compared.** An
  import's concepts are written as a sequence of requests and **none of them
  have a row of its own** (journal 035): the import's one row is its summary,
  and it names no concept. Without the whole pass an export with `--since`
  would miss every concept an import changed — `TestExportSinceCommand`
  caught exactly that in the first draft of this step, which trusted the
  per-concept rows. So `bundle.import` and `bundle.import_skills` make the
  pass whole: every concept is read, and only a differing file is written.
  The price is reads, never writes.
- **`index.md` is made from the listing, not from every file.** The index
  lists the whole bundle, so a new concept or a changed title changes it
  even when no other file is written; its rows are the listing's paths and
  the titles the concepts are stored under — the same text the whole export
  parses out of each file (`TestExportSinceIndexMatchesAWholeExport` pins
  it).
- **The directory rule does not move.** A non-empty directory needs `--yes`
  with `--since` as without it (rule 4): the mirror's recipe passes it on
  purpose. `--skills` is refused with `--since`: a skill is its files, and
  they have no feed of their own here.

## Consequence

`capsa export` prints one key more, `cursor`; nothing else of it changed.
`--since CURSOR` (`-c`) prints the new `cursor` with `changed`, `written`
and `removed`. A window past one page (1,000 rows) is walked to its head;
no test covers it — a thousand writes are too slow for one — and the loop
is five lines.

**Measured** (2026-12-06, the eval corpus — a real OKF bundle of 898
concepts, 6,979,249 B in 899 files — on a throwaway server in memory, the
write-ahead log flushed every millisecond, no embeddings endpoint; one run,
so the seconds are an order of magnitude, not a record). A whole export
took 0.99 s. Ten concepts were then changed through the product
(`memory_put`), and `capsa export --since` — into the folder of the first
export, from its cursor — wrote 10 files, 74,813 B (1.1 % of the bundle),
in 0.13 s; a whole export of the changed bundle took 0.95 s and wrote
6,979,559 B. The two folders were compared file by file: **byte for byte
the same**. The same command again, from the cursor it had just printed:
nothing written, no file's time of modification moved, 0.11 s — the price
of an empty window is one page of the feed and the listing the index is
made from. `index.md` was not written: no title had changed.

Not built, and not promised: the folder's watcher, the way
back, and a skill's files behind a cursor.
