# Files: a Document and its source

A file goes in by its own door and becomes a concept `type: Document`: its
text — read by a reader of its format, never by a model — is the concept's
body, and the file itself is the source, kept in the store under its SHA-256.
The frontmatter names the hash in `x-capsa-source-sha256` and the reader in
`x-capsa-source-reader`. The door is in [docs/api.md](api.md); this page is
about the source: where it travels, and how a person opens it.

## The source of a Document

**In an export.** An export of a bundle carries the source of every Document
under `files/<sha256>` — once a hash, however many concepts name it — beside
the concept's own file. A directory's export, the archive of the HTTP API and
a delta's (`--since`) alike; a delta carries the source of every Document
whose row is in the window. A Document whose source the store does not hold
exports as its text alone, and nothing is written under `files/` for it.

**A collision.** A concept may stand under `files/<sha256>/` — the path is a
valid one — while a Document's source of that hash goes to `files/<sha256>`:
one path cannot be a file and a directory. An export omits neither: it refuses
the bundle whole and names the path. A directory's export refuses at the
write; the archive of the HTTP API refuses before its first byte — 409, whole
and with `--since`. A window that carries the concept without the Document's
source is answered, and a concept under another 64-hex name, one no source of
the bundle has, is no collision.

**On an import.** The import takes a source back by the hash: a blob the store
holds is not written again, and one the directory holds is stored. The store
refuses bytes that are not what their hash names, whole. The type a source
came with at its door is not in the archive: the import names it from the
bytes' first 512 bytes. A Document whose source is in neither the archive nor
the store is stored as its text, and the import's document counts it under
`sources_missing`, beside `sources_stored`; a line on stderr names at most
twenty of the paths. `--dry-run` counts both and writes nothing, and a source
it would store is a change: exit 1.

**A bundle without a Document** exports and imports as it always did. Nothing
is written under `files/`, and the files are byte for byte what they were.

**The price.** An archive is as large as its files: an export of a bundle with
many Documents carries every source. Over the HTTP API the import keeps the
route's bound — 256 MiB as it came and 256 MiB unpacked — so a bundle whose
sources are larger goes in by a directory. In an archive a client reads, one
source is at most 1 GiB.

**In the console.** The reader of a Document opens with «Open the original»:
the source by its hash at the door of files — in a new tab where a browser
shows the type (a PDF, a PNG, a JPEG, a GIF, a WebP, a plain text), saved
where it does not. HTML and SVG are always saved: opened, they would run under
the console's origin. The rule is the route's, not the page's: the door itself
answers a source `inline` for a PDF, a PNG, a JPEG, a GIF, a WebP and a plain
text alone, and every other type as an attachment under the hash's name — an
HTML, an SVG, any type whose subtype ends in `+xml`, and a picture of a type
the list does not name (a BMP, an AVIF, a TIFF) —, with
`X-Content-Type-Options: nosniff`.
Beside
it stand the facts the door answers: the name, the bytes, the type, the hash
and the reader. The hash and the reader come in the concept's own answer —
its `source`, as the server parsed the frontmatter — and the console reads no
key of a file. The original's name is kept nowhere — a saved source is called
by the concept's path and the type's extension, and `.bin` where the console
knows none for the type. A picture, or a scan no reader
took text from, says that no text was read and names the operator's OCR. A
Document whose source the store does not hold says so in one sentence, and a
concept that is not a Document reads as before.

**In a watch.** `capsa watch` writes what an export carries into the folder, and
a Document's source comes under the Document's own name: `X.md` is the
concept's file, as every concept's, and the source is written beside it as
`X.<ext>` — the extension by the bytes (`pdf`, `png`, `jpg`, `gif`, `webp`,
`docx`, `xlsx`, `html`, `txt`; `bin` for a format no name covers) — so a
Document is two files in the folder, and the first sync brings every Document
as its text beside its source. A file of the folder that already holds the
source's bytes is the source, whatever its name, and nothing is written; a
file of other bytes under that name is yours — left, counted, and sent to the
server by the file's door — and a source you let go is not brought back. A
`files/<sha256>` in the folder — one that came from an export — is a source
like another: it stays as it is named and goes back to the server with the
folder's next archive (`--from obsidian` packs the vault alone), and the door
does not write it again; it is no concept's file. A file under a source's
name whose bytes are not the name's is left out. Under `--prune` a removed
concept's `X.md` goes to `.trash/` and its source stays: it is named by its
bytes, not by a concept, and it is your file.

The source is the database's data, with the concept's text: its protection is
the host's ([docs/hardening.md](hardening.md)).
