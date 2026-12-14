# Obsidian: a vault imports, a bundle is a folder of a vault

Obsidian opens a folder of Markdown with YAML frontmatter as a vault and follows a Markdown link.
Capsa meets it at both doors with no format of its own and no plugin: a vault imports once as a
bundle, and a bundle exports as a folder the same vault opens. This page is the one place both
directions are written.

## A vault imports

`capsa import --dir ~/notes/vault --slug notes --from obsidian` reads the vault once, converts it in
memory and stores an OKF bundle — the same kind of bundle any directory imports. What the vault has:

| The vault has | Capsa stores |
|---|---|
| A `[[wikilink]]` to a note | A link to that note's path. The name is resolved over the whole vault; an ambiguous name goes to the shortest path and is counted; a name no note has stays as written and makes no edge |
| An embed, `![[note]]` | The same link |
| A `#tag` in the body | An entry of the frontmatter's `tags` |
| A note without a `type` | `type: Document` |
| A file without frontmatter | Wrapped, as `--wrap` wraps a plain file |
| `.obsidian/`, attachments, a canvas | Nothing: capsa takes Markdown alone; a link to an attachment keeps its path, and the file is not stored |
| A frontmatter key OKF refuses | Dropped, and counted |

The import's document counts each kind under `obsidian`, identifiers alone. The same vault imported
again changes nothing, and so does what an export wrote. A note renamed in Obsidian imports as a
delete and a create. Without the flag the same directory is stored as it is read, and the document
names the flag.

## A bundle is a folder of a vault

`capsa export --slug notes --dir ~/notes/vault/capsa` writes the bundle into a sub-folder of the
vault. Every file is a note: a concept at its path, and `index.md` beside them — the bundle's
manifest in its frontmatter, one link per concept. The links are Markdown links, and Obsidian
follows them. An export refuses a directory that is not empty, until `--yes`: the vault's own notes
are never overwritten by a command, and that `--yes` is a person's decision. With
`--since CURSOR` — the `cursor` an earlier export printed — only what changed since is written.

## After edits: `capsa watch` is the sync, both ways

Import again after edits, or let `capsa watch --dir ~/notes/vault --slug notes` do it: a client where the
folder is, over `CAPSA_SERVER_URL` as `capsa import` is. At the start, and after each quiet spell of the
folder's events, it sends the folder's Markdown as one archive through the import's door, and the door
stores what differs — so a note saved in Obsidian reaches the store with no import to run. `--once` is one
pass, the way of a cron; `--dry-run` says what would go; a note removed in the vault deprecates nothing
without `--prune`. The bundle stands before the watch: the door makes none, and a slug the store does not
hold is refused until it is made — the line says how. The watch takes a vault as the import does: with
`--from obsidian` a wikilink becomes a
link and a tag of the body goes into the frontmatter — converted where the folder is, as the import converts
it where the database is — and without it a note with a `type` is a concept and a wikilink stays as written.
The store comes back in the same pass: the change feed is read first, since the cursor the state keeps, and
when it names the bundle one export since the cursor is unpacked a file at a time. A concept the vault
lacks — stored by an agent — is written; a file the watch itself wrote is written over when the store
changes it. **A note that stands is never written over**, because no note comes back from the store as it
was written: the adapter gives a plain one its frontmatter and rewrites its links. A note the store changed
is left and counted; one changed on both sides is a conflict — the store's version in `name.conflict.md`
beside, and the folder's version to the store converted. A PDF or a picture dropped in the vault is a
Document's source: it goes to the store by the file's door, and an OCR's text under that path becomes the
concept's. A Document the store holds comes to the vault as its text beside its source under the same
name, `X.md` and `X.<ext>` — a file of yours is never written over ([docs/files.md](files.md)). A concept deleted in the store keeps its note,
and with `--prune` takes it to `.trash/`. The state and the cursor stand in capsa's home, never in the
vault.

**The store → the folder is built into `capsa watch`, which writes what an export carries into the
folder; without a watch it is an export alone.** An edit made by an agent is seen in Obsidian at the
next export — never, when the folder is not exported again ([docs/design.md](design.md#7-decisions)).

## What stays in the vault alone

Attachments, canvas files and Dataview queries stay what they are: capsa stores Markdown alone and
interprets none of the rest.

The vault folder is the person's own; the copy in the database is protected as
[docs/hardening.md](hardening.md) says.
