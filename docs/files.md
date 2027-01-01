# Files: a Document and its source

A file goes in by its own door and becomes a concept `type: Document`: its
text — read by a reader of its format, never by a model — is the concept's
body, and the file itself is the source, kept in the store under its SHA-256.
The frontmatter names the hash in `x-capsa-source-sha256` and the reader in
`x-capsa-source-reader`. The door is in [docs/api.md](api.md); this page is
about the source: where it travels, and how a person opens it. Its second half
is the design of a bundle's files beyond that door — assets, their stores,
ingestion and the doors — read by the steps that build it.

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

## The design of a bundle's files

An asset is a file of a bundle: its facts, its text's chunks and their vectors
in capsa, its bytes in a file store. The requirement is the owner's word of
2026-12-20: «это же удобно когда агент может знать про документы и картинки …
Важно что интеграция должна отслеживать изменения в файлах сама … Подключить
интеграцию можно к конкретному бандлу/корпусу … Я думаю лучше всего ссылку
хранить и размер и т.д. когда агент запрашивает файл — то capsa скачивает». A
connection follows a folder of a provider, a pass of the worker reads its
changes by a cursor, and a file is fetched when an agent asks, never on a
write's path. This half answers eight questions; each answer names the file and
the line of the tree it stands on, read on 2026-12-20, and a claim about a
provider, a model or a library carries the day of its lookup or says «not
looked up». The code is a sketch, and what stands of it is named here (read on
2026-12-20): **§8's first half is built.** The three tables
(`0028_assets.sql`, `connections`, `connection_secrets` and `assets`, the last
alone written); the `Store` of a directory under `CAPSA_FILES_DIR`
(`internal/filestore`), content-addressed by the SHA-256 through an `os.Root`,
a `Put` of a hash it holds writing nothing; the type `Asset` beside
`DocumentType` in `okf`; an upload by both doors — `memory_attach` with
`content_base64`, `path` the file's name under the bundle and `mime_type`
beside it, and `POST /api/v1/bundles/{slug}/files` as multipart — and the
ingestion of §5's text: the reader's text is the concept's body,
`okf.ChunkBody` the chunker, the worker the vectors. An asset's row rides its
concept's own write (`store.WriteOptions.Asset`, before the audit row and under
the concept's guards), so a refused write leaves no half an asset; the audit
row is `file.put`. **An asset is current knowledge:** written `status: stable`,
found by `memory_search` and listed by `memory_list` as a concept of its type
is, and `memory_get` reads it as any concept's. Its state is `read` at an
upload, whatever the format: a picture is one chunk of an empty text, sent to
no text model — its chunk pending, its vector a multimodal model's (§8's last
row) — and a format no reader takes is stored with its facts alone and no
chunk. The console's page stands (§8). The S3 store stands (§2). **Built since
that reading (read on 2026-12-25):** `memory_file` (`internal/mcp/files.go`);
the read door `GET /api/v1/bundles/{slug}/assets/{path…}` with `?content=1`,
by the concept's path (`internal/api/assets.go`); `capsa stats`'
`assets_unread` and `image_unembedded` (`internal/service/stats.go`); the
sources and their connections (`internal/source`,
`internal/service/connections.go`); a picture's vector
(`internal/service/index_images.go`).

### 1. The asset

**What capsa keeps of a file.** A row of `assets`: the source's kind (`upload`
or `connection`), the connection's id, the external id as the source knows it,
the name and the path as the source knows them, the mime type, the size, the
hash as the source gives it (`source_hash`) and the SHA-256 capsa computes
(`sha256`), the modified time, the link (the page a person opens at the
provider), the state — `pending`, `read`, `embedded`, `failed`, `gone` — and
the stamps (`created_at`, `updated_at`, `fetched_at`, `read_at`, `embedded_at`).

**What it keeps of the file.** The extracted text's chunks and their vectors,
and never the bytes: those are in a file store (answer 2), and they leave it
when no row of any base cites them.

**An asset's chunks are a concept's chunks: the asset is a concept**, of the
type `Asset` — a type is a constant of `okf` to-day (`DocumentType`,
`okf/okf.go:350`), and the type's table is the architecture chain's third seam —
in the bundle its connection is bound to. The reason is the tree's:
a chunk is keyed to its concept — `PRIMARY KEY (concept_id, ord)`, the concept's
row deleted with its chunks (`internal/store/postgres/migrations/0001_store_tables.sql:56-66`), and the two
searches, the token's restriction by base (`store.Filter.BundleIDs`), the page
of the pending chunks and the pass that normalises their words all read that one
table (`internal/store/postgres/search.go`, `server.go:747-760`). A table of an
asset's own would be a second vector index and a second BM25 index to keep in
step, a second page of the pending and a union on every search. The frontmatter
carries the facts a reader wants beside the path (`x-capsa-asset-sha256`,
`x-capsa-asset-mime`, `x-capsa-asset-source` — the Document's keys
`x-capsa-source-sha256` and `x-capsa-source-reader` are the model); the columns
of `assets` are the facts the worker asks by: the connection, the state, the
next attempt.

**The tables and the migration.** `internal/store/postgres/migrations/0028_assets.sql`:

```sql
CREATE TABLE connections (
    id           bigserial PRIMARY KEY,
    bundle_id    text COLLATE "C" NOT NULL REFERENCES bundles (id) ON DELETE CASCADE,
    provider     text    NOT NULL,           -- gdrive | dropbox | yandex | s3
    title        text    NOT NULL,
    root         text    NOT NULL,           -- the folder as the provider names it
    mime_types   text[]  NOT NULL,           -- empty: every type a reader takes
    max_mb       integer NOT NULL,           -- the connection's bound, under CAPSA_FILE_MAX_MB
    cursor       text    NOT NULL DEFAULT '',-- where the last pass stopped
    next_pass_at timestamptz NOT NULL,
    backoff      integer NOT NULL DEFAULT 0, -- the failures in a row
    state        text    NOT NULL,           -- active | paused | refused
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL,
    UNIQUE (bundle_id, title)
);
CREATE TABLE connection_secrets (            -- answer 4
    connection_id bigint PRIMARY KEY REFERENCES connections (id) ON DELETE CASCADE,
    secret        jsonb NOT NULL
);
CREATE TABLE assets (
    id             bigserial PRIMARY KEY,
    concept_id     bigint NOT NULL REFERENCES concepts (id) ON DELETE CASCADE, -- the asset's concept
    connection_id  bigint REFERENCES connections (id) ON DELETE SET NULL, -- an upload has none
    external_id    text   NOT NULL,          -- the connection's id of the file; an upload's path
    kind           text   NOT NULL,          -- upload | connection
    name           text   NOT NULL,
    path           text   NOT NULL,
    media_type     text   NOT NULL,
    size           bigint  NOT NULL,
    source_hash    text,
    sha256         text,                     -- NULL until the bytes are in the store
    modified_at    timestamptz,
    link           text,
    state          text   NOT NULL,          -- pending | read | embedded | failed | gone
    attempts       integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    fetched_at     timestamptz,
    read_at        timestamptz,
    embedded_at    timestamptz,
    UNIQUE (connection_id, external_id)
);
```

A connection and a token of the home's own are the two writers of `assets`; the
row of the concept is written as every concept's, through `upsertConceptIf`
under `WriteOptions`, its audit row last (`auditRow`). The pending page of the
assets is indexed as the chunks' is: a partial index on `state` where the state
waits, one bound, a keyset cursor.

### 2. The file store

**A blob's bytes stand in one of two places.** Where a file store is set
(`CAPSA_FILES_DIR` or `CAPSA_S3_BUCKET`), they go there first, by their hash,
and the row holds NULL in `content` (`internal/store/postgres/migrations/0037_blobs_file_store.sql`);
the worker's pass and `capsa index` move a row that still carries them. Where
none is set, and until a row is moved, they are the database's `bytea`
(`internal/store/postgres/migrations/0019_blobs.sql:7-12`), read as a stream
over the driver's binary COPY. A read answers the same bytes from either place,
and both are bounded by `CAPSA_FILE_MAX_MB` (50 by default, 1 to 1024 —
`config.go`). An asset's bytes go to the same store: the database keeps a text
and a vector well, and a base of many files would make its dump and its WAL
theirs.

**ONE interface, two implementations:**

```go
// internal/filestore
type Store interface {
    Put(ctx context.Context, sha256 string, size int64, r io.Reader) error
    Open(ctx context.Context, sha256 string) (io.ReadCloser, error)
    Stat(ctx context.Context, sha256 string) (int64, error)
    ModTime(ctx context.Context, sha256 string) (time.Time, error)
    List(ctx context.Context, visit func(Blob) error) error
    // Delete takes a blob nothing cites: the service asks, never the store.
    Delete(ctx context.Context, sha256 string) error
}
```

The local directory, content-addressed by the SHA-256 under `CAPSA_FILES_DIR`:
`<dir>/<aa>/<bb>/<sha256>` — two hex bytes, two directories, the file —
written to a temporary name in the same directory and renamed, so a reader
meets whole bytes or none; the name is the hash and nothing of a request
reaches a path. S3: one bucket (`CAPSA_S3_BUCKET`, the endpoint
`CAPSA_S3_ENDPOINT` for a stand-in or another host — empty, the service's own
—, the region `CAPSA_S3_REGION`), the key `aa/bb/<sha256>`: the same two hex
directories, so one hash is one key everywhere. The credentials are two
variables, `CAPSA_S3_ACCESS_KEY_ID` and `CAPSA_S3_SECRET_ACCESS_KEY`, masked
wherever capsa quotes them — the way of `CAPSA_EMBEDDINGS_API_KEY`, never a
value in a listing — and capsa asks no chain of the SDK's: no profile, no
role, no metadata service. One store serves an installation: the bucket where
one is named, else the directory; both named is refused at the load, and
neither is no store. The AWS SDK for Go v2's `service/s3` module alone (its
`LICENSE.txt` is the Apache License 2.0, read on 2026-12-20 at v1.119.2;
`scripts/thirdparty.sh` is green with its two NOTICE files reproduced).

**The bounds.** `CAPSA_FILE_MAX_MB` is the one bound, and a stream is counted
as it flows — the rule of `internal/fetch`: a `Content-Length` over the bound
is refused before a byte (`fetch.go:154`), and a body that lies is cut by a
`boundedBody` (`fetch.go:165`); a stream that ends before its size, or whose
bytes are not what their hash names, is refused whole (`store.ErrBlobHash`,
`internal/store/blobs.go`). `Stat` answers the size the store knows, and a
`Put` of a hash the store holds writes nothing. **A store's protection is the
host's** — a directory on an encrypted volume with capsa alone behind its
permissions, a bucket under the account's own policy — and the checklist is
[docs/hardening.md](hardening.md); the hash in a name proves the bytes, never
who may read them.

**A blob goes when nothing cites it.** A row cites a blob of the file store —
an asset's (`assets.sha256`) or a Document's source moved there (`blobs.sha256`
with no bytes in the column) — and a blob is taken only when no row of any
database of the installation cites it: the home's and every base's own are
asked, one statement each, before `Delete`, and a database that cannot be
opened ends the question with nothing taken. The three doors that end a
citation — a file replaced under its asset, a concept purged from the trash, a
base deleted — name the hashes they free (the first two in the request that
takes the row, a base's before its door), and the service takes the bytes
after it: the two stores cannot move together.
A blob put within the hour is never taken — a write stands between its `Put`
and its row, and a `Put` of a hash the store holds moves the blob's time — and
what a door so leaves, or could not take (one line by the hash), is the
worker's `sweep-files` pass's, hourly: it lists the store and takes what no
row cites, the bytes of a write that failed after its `Put` among them
(`internal/service/files_release.go`).

### 3. The sources

**ONE interface for an integration that follows a folder:**

```go
// internal/source
type Change struct {
    ExternalID string
    Name, Path string
    MediaType  string
    Size       int64
    Hash       string    // as the source gives it; empty where it gives none
    ModifiedAt time.Time
    Deleted    bool
    Link       string
}
type Source interface {
    // Changes answers at most n changes after the cursor and the cursor to keep.
    Changes(ctx context.Context, cursor string, n int) ([]Change, string, error)
    // Fetch answers the bytes and the facts; the stream is counted by the caller.
    Fetch(ctx context.Context, ref Ref) (io.ReadCloser, facts, error)
}
```

Per provider, from its own documentation:

- **Google Drive** — the `changes` collection: `changes.getStartPageToken`
  gives the token of the account's current state, kept for the first
  `changes.list`; the entries come in the oldest first, `includeRemoved` and
  `restrictToMyDrive` say what a page holds; a page carries `nextPageToken`,
  and the last one `newStartPageToken`, to keep for the next pass
  ([Retrieve changes](https://developers.google.com/workspace/drive/api/guides/manage-changes),
  read on 2026-12-20). `changes.watch` subscribes to the change log and
  «notifications don't contain details about the changes» — a wake-up alone
  (the same page). **Push through Pub/Sub is not in v1:** it needs a public
  push endpoint a personal installation behind a loopback has not — the pass
  follows by its cursor and `next_pass_at`, and «sync now» is the person's
  wake-up. **What stands** (`internal/source/gdrive`, its fake
  `gdrivetest`): the first pass lists the folder behind the start token
  (`files.list`, `q='<root>' in parents and trashed = false`), then keeps the
  start token and walks `changes.list`; a file's path is its name alone —
  `parents` are ids, never names; a file is fetched by `files/{id}?alt=media`;
  the credential is a refresh token with the application's id and secret
  (`{"client_id","client_secret","refresh_token"}` in `connection_secrets`),
  exchanged at `https://oauth2.googleapis.com/token` and kept in memory for its
  `expires_in` ([the OAuth page for web servers](https://developers.google.com/identity/protocols/oauth2/web-server),
  read 2026-12-20). A file is filtered before it is a row — the provider's own
  formats, a type the connection takes not, a size over the bound.
- **Dropbox** — `list_folder` and its cursor: the page tells to call
  `list_folder/continue` «to get the latest changes for each user», keeping the
  latest cursor per account; the webhook is a `POST` whose body names the
  accounts alone, signed with `X-Dropbox-Signature`, an HMAC-SHA256 of the body
  under the app secret; its verification is a `GET` with a `challenge` to echo
  as `text/plain` with `X-Content-Type-Options: nosniff`; ten seconds to answer;
  a failing webhook is retried «over the course of about ten minutes» and
  disabled above 35 errors in ten minutes at a 4.5 % failure rate; a scoped app
  needs `files.metadata.read` for the notifications
  ([Webhooks](https://www.dropbox.com/developers/reference/webhooks), read on
  2026-12-20). A wake-up alone.
- **Yandex Disk** — the reference lives under the provider's Yandex 360
  section and was read there 2026-12-21
  (`https://yandex.ru/dev/yandex-360/disk/rest/ru/reference/`, every page as
  markdown with `.md` beside it): a folder's meta-information is
  `GET /v1/disk/resources?path=&limit=&offset=&sort=`, answered by a
  `Resource` whose `_embedded.items` are the folder's resources — folders
  before files whatever the sort — each with `path` (`disk:/foo/photo.png`),
  `type`, `mime_type`, `size`, `md5` and `modified` (ISO 8601), and no resource
  id on a personal Disk; a file is downloaded through
  `GET /v1/disk/resources/download?path=`, which answers a `Link{href}` whose
  lifetime «is limited» — 200 with the body, or 302 to `*.storage.yandex.net`;
  every request of the API carries `Authorization: OAuth <token>`. **The
  reference names no events feed and no webhook**: the source polls. **What
  stands** (`internal/source/yandex`, its fake `yandextest`): the id is the
  path and the hash `md5:<hex>`. The listing is asked `sort=modified` and
  walked ascending from `offset` 0 on every pass, at most 100 pages of `n` —
  a page that does not say the `offset` it was asked at, and a folder over the
  cap, are refusals (the connection's backoff; nothing of such a folder is
  answered, for a part walked from its oldest page would never reach its
  newest); a folder of T entries costs ⌈T/n⌉ requests a pass. A file modified
  not before the cursor is a change, the oldest first, at most `n` — and never
  a part of a second: at the cut the pass walks on through the n-th change's
  second. The cursor is the newest `modified` the pass answered or walked
  past, as it came — and, once that second is over by two minutes on the
  pass's clock (read before the listing is asked), the second after it; a pass
  that walked no file of the cursor's instant hands it back unchanged. So the
  resolution is a second and no file is missed: the cursor's second is asked
  again until it is over, harmless by the hash. 401 is `ErrCredential`; the
  listing's 404 is a refusal (a folder renamed or mistyped at the make: the
  backoff, and the pass reads its next connection), a download's the unknown
  file. **A fetch** asks the file's meta-information first — the size and the
  filters before a byte flows —, then the download link: its `href` is
  `https` alone (an `http` address would carry the token in clear), followed
  one hop to the storage host, which needs no token (the `Authorization` is
  dropped on the hop), and no further; never kept, never written; a body whose
  length is not the declared size is refused whole. **The client** of the
  three sources is `source.NewClient()`: the default transport cloned, waiting
  thirty seconds for the headers and with no `Client.Timeout` — that one
  covered the reading of the body too, and cut a file that needed over thirty
  seconds at the read door; a stream is bounded by its context and the
  connection's byte bound. **A first pass is a listing** (2026-12-22): a
  page answered to an empty cursor is the listing's first — its cursor in the
  envelope, `WrapListing(inner, true, last)` — and a page answered to a cursor
  that came in the envelope continues it, the envelope unwrapped to its time
  before the parse; `last` stands where the walk ended at the folder's end and
  nowhere else, never at the cut, so a first pass over more than `n` files is
  a listing of pages, one a turn, and every page costs the walk again. So a
  first pass's pages mark their files, a number is taken, and a changed root's
  listing sends the old root's assets `gone` after its last page; nothing is
  taken for absent on a partial page. The inner is never empty: where the
  pass walked past no file — an empty folder, folders alone — it is the zero
  time, and the next pass behind it is a change page that lists the folder
  whole. **What it does not buy:** the listing is begun on an empty cursor
  alone — the provider takes a time as its cursor always, so no relist is ever
  begun — and a file deleted after the first listing is not seen until the
  root changes or the connection is made again: there is no change log, and a
  relist by time is not built. A listing sees no deletion — the pass's
  reconciliation takes the absent away by the listing's marks alone. The
  credential is `{"access_token"}` — a
  long-lived OAuth token, `ErrCredential` when the provider refuses it — or
  `{"client_id","client_secret","refresh_token"}` through the shared
  `RefreshGrant` at `https://oauth.yandex.com/token` ([Update a
  token](https://yandex.ru/dev/id/doc/en/tokens/refresh-client), read
  2026-12-21: the answer carries a new refresh token, which the grant does not
  keep).
- **S3 as a source** — not in v1: the bucket a store writes to is capsa's own,
  and a source that reads the same bucket would read back what capsa wrote. A
  second bucket as a source is to be weighed after the store is built.

**The sync.** A pass of the worker per connection, the pattern of the webhook's
delivery pass (#1071 — not on this tree on 2026-12-20: `git ls-files | grep -i
webhook` names no file; the pattern as its ruling words it): the cursor
is kept in the database (`connections.cursor`), a pass reads at most N changes
(`CAPSA_CONNECTION_PAGE`, 100), each change upserts its row of `assets` — a new
hash is `pending`, the same hash again changes nothing, a deletion is `gone`
and its concept goes to the trash — and the cursor is written with the last
change of the page, the audit row last. A new hash makes the row new where it
is the alone thing that moved: a change whose name, size and time are the
stored concept's writes the concept nothing, and that write sets the row anew
by its facts — `pending`, the new hash, fetched again — while the same hash
again moves neither the row nor the audit log; a row ready with the write's
hash is the write's, by its state alone nothing is set anew. A write that
brings a concept back from the trash writes its file's row the same way: a row
`gone` comes back `pending`. A write of the connection's kind that changes the
concept nothing writes its audit row only where the file's row moved — a new
hash, a mark above the row's, a row claimed. A provider that refuses (a 429, a 5xx,
a timeout) ends the pass with nothing written past the last change that stood:
the connection's `backoff` grows and its `next_pass_at` moves by the doubled
delay, a minute to an hour; a token that ran out marks the connection `refused`
and its state is on the console's page. Two replicas never run one
connection's pass at once: the cursor is written under the cursor the pass
read — one guarded request, as a task's claim is (`ClaimTaskRowBy`) — so a
second replica's write of the same page is refused and its pass ends. A
webhook only sets `next_pass_at` to now — it says that something changed and
never what (the rule of `internal/feedsignal`).

**A cursor the provider no longer knows, and the files a listing no longer
names.** A listing — the pages that name every file of the folder, a first
pass's or the one an invalidated cursor starts again — answers its cursor in
the envelope of `internal/source` (`WrapListing`, `UnwrapListing`), kept by the
pass until the last page. Dropbox answers a continuation whose cursor it
invalidated with `reset` of `error_summary`, and the source starts the listing
again inside the same call: the connection is never `refused`, its backoff
does not grow, and one line of the log says «relisted» with the connection's
id and the provider's name alone (2026-12-21). The envelope says of its page
that it begins a listing — `WrapListing(inner, first, last)` — so the pass
hands the page to the store as a first one: the listing left behind stands for
nothing, its number is replaced, and the files it had marked are absent under
the new one once that listing's last page lands — never kept for good. A listing takes a number above every
number the connection's listings took, an empty one's too (`connections.listing_max`): a listing that named
no file leaves no mark, and the listing another root begins under a pass of it takes another number — the
stale pass's gone-writes are refused, as under any listing begun again. Google Drive's page tokens do
not expire — `changes.list`, read on 2026-12-21: «The page token doesn't
expire», of `nextPageToken` and `newStartPageToken` — and its pages name no
answer for one it no longer knows: a refused page is the backoff, as before.
A listing spans passes, so its memory is the database's: each page marks the
files it names with the listing's number (`connections.listing`,
`assets.listed` — bookkeeping, as the cursor's write is), and once the last
page's cursor landed, the assets the listing did not name are `gone` the way a
page's deletion goes — never after a partial page, never by a replica that
kept not the page. More absent than a page (`CAPSA_CONNECTION_PAGE` bounds
that page too, at most 100 — the store's ceiling, whatever the setting names
above it): a turn takes one page of them away and the connection is due at
once until none is. A turn of a listing in progress reconciles nothing: a
page's files are not all named until the last, and under the number the pass
saw: a listing another pass began again in the meantime is left alone — the
turn ends as skipped, nothing reconciled, no row written, for the files the
new listing has not named yet are not absent. A root changed while the page
is read — between the listing and its landing — keeps the page not the same
way: it was listed over the old root, and the pass that follows is the new
root's first. The gone-write is under that
number too: it lands only while the connection stands at it — the request
holds the connection's row to it — and where a rival moved the number between
the selection and the write, the store refuses it (`ErrListingMoved`): the
concept is neither written nor trashed, and the turn ends the same way. A
live change that names the file under the number between the two marks the
row in its own write, and the gone-write finds the mark (`ErrAssetNamed`):
nothing lands, the file is not absent, and the turn goes on. The mark is read
once more under the concept's row, so one that lands after the first read is
found too. A live write that changes nothing takes the concept's row first —
at the version it read, as a write that changes does — and marks the file
after: a gone-write holding that row since the read makes the write read the
concept again and take the changed lane, which brings the file back, and the
trash of the gone-write conflicts. **The order of the locks is one, and no
request takes it otherwise:** the bundle's row, then the connection's, then
the concept's, then the asset's, and the audit's advisory lock last. A
listing's page takes the connection's row and then the assets' — no concept
between; nothing that holds an asset's row waits for a connection's or for a
concept's, so no two requests stand in a cycle. Two replicas on one deletion or
on one selection: the second's gone-write finds the concept in the trash with
the gone body already, and answers as a write that changes nothing — the
concept is never brought back only to be put away again; a trash that finds
the concept gone already is the other replica's. The pass goes on past it,
uncounted, and the turn is not its end. A connection dropped leaves its
files' rows with no connection; one made again under the same title lists the
same files, and its write — the concept's text its own, nothing changed —
takes the row for the connection, with the write's mark alone: found by its
id from then on, marked by the page that lands after, never asked as absent.
An upload's row is never taken so. A number is never taken twice on a connection, and a row keeps the
greater mark: a pass that read the connection under an old listing and writes
after a newer one marked the file leaves the newer mark — the file stays named
by the listing that stands. A mark is a number of one connection: a write
that moves a row to another connection — one path under two connections of a
bundle — takes its own number, never the old connection's. A
refused absent holds back no
one: the turn asks the page again from the id that follows it, and the next
pass asks from where the turn stopped (`connections.reconcile_after`) — never
the same refused ones again; a turn that asks at most sixteen pages and ends
by that bound keeps the id of the last asset it looked at, and one that
reaches the end hands the head back, the refused asked again on that round. A file the change log makes
while the number stands is marked with it, as a listing's page marks its
files. The pass that begins a relist writes its row with `relisted: true`,
changed or not; the one that ends it does so too where the relist is one
page. An absent asset whose gone-write a write's rule refuses
— a Task another token claims, a version met — is left as it stands and asked
again once a turn reaches the end of the absent: counted in one line a turn,
never named. On a change of the log the two part ways. A rule's refusal skips
the change: the pass goes on and keeps the cursor with the page. A lease
another token holds ends the turn: the cursor stands and the page is read
again, for the cursor passes a change once. A turn whose head
took absent away writes their count on the head's row alone; the page's row
carries the page's counts. A changed
root is a first pass again — the listing left behind stands for nothing — and
the old root's assets, absent from the new root's listing, go the same way.
A deletion is two writes — the row gone through its concept's, then the
concept to the trash — and a failure between them leaves the row gone and the
concept live: such an asset is absent still, and the next listing that does
not name it finishes the deletion under the version the pass reads then — and
under the listing's number, as its gone-write was: a page that named the file
under the number since marks the row without a write, so the version did not
move, and the trash finds the mark (`ErrAssetNamed`) and trashes nothing —
the pass writes the file back in the turn, as a page's change does: the live
body, the row `pending` with the row's hash, the mark kept, and the trash is
not asked again for it, at the reread and after its own gone-write alike; a
gone asset whose concept is in the trash is taken already, and is not asked.
A trash that won stands: a mark that lands after the trash committed is on
the row of a concept in the trash, and the file stays there until the change
log or the next listing names it again. A write-back that does not land — a
rule refuses it — leaves the file as the refused trash did: the row `gone`,
the concept live, the mark the listing's. Such an asset is absent still
whatever its mark: the listing's number stands on the connection, and the
pass asks again until the file is written back or trashed. The write-back
lands only where the row is still gone with the hash the pass read
(`AssetInput.BringBack`): a write that set the row since — a change of the
file, another replica's write-back — answers `ErrAssetMoved`, nothing lands,
and the file is that write's. The guard stands in every lane the write can
take: over a body a rival's write brought back already the write changes
nothing but the row, and the row is not written over that write's hash; over
a concept in the trash that holds the live body the concept is not revived
over it.
Google Drive answers the envelope to a cursor that came in one or to none: a
bare listing cursor of a first pass in progress is followed as it was. Yandex
Disk answers the envelope to a cursor that came in one or to none alike, and
to a bare cursor a bare page (2026-12-22): its first pass is cut at `n` as
every page is, so the listing's pages are turns, and a continuation unwraps
the envelope to its time.

**A fetch on demand.** When an agent asks (`memory_file`, answer 6), the bytes
are fetched from the source by the asset's ref, counted as they flow, stored by
their hash, and the asset's `sha256` is written under the row as the ask read it
— no hash, pending, the same source hash, size and modified time: a file that
moved on under the ask is refused, and the next ask reads the row — to another
hash, or, where the source gives none, to another size or modified time; a row
a relist set gone under the ask, its hash unmoved, is refused alike. Another
ask that fetched the file first is not a move: the ask opens the stored bytes.
Never on a write's path, never in the pass.

### 4. A connection

Bound to ONE bundle (`connections.bundle_id`). Its settings are its row: the
provider, the root, the mime types and the size bound. **Its credentials live
in the database, in `connection_secrets`** — as a token's name and a webhook's
secret do, with the same protection: the database's, which is the host's
([docs/hardening.md](hardening.md)) — and never in a listing, a log line or an
answer:
`GET …/connections` answers the row without the `secret`, and the service reads
the secret in the one method that calls the provider. The reason against a file
a setting names, as the hub does (`CAPSA_SERVERS_FILE`): the hub is one door to
servers a person wrote down once, while a connection is made from the console
and its token is refreshed by the worker — a file would need a write's path of
its own and a reload. `capsa backup` carries the secrets with
the base, as it carries the tokens.

**How they are made.** v1 the simplest that is safe: **a token an administrator
pastes** — for Dropbox an application's key and secret with a generated access
token, for Yandex Disk an OAuth token, for S3 the keys — into the console's page
or the admin API, over the console's origin check. An OAuth flow for Google and
Dropbox — the console's route and the redirect — is named for after v1: it
needs a public redirect URI, which a personal installation behind a loopback
has not. The steps of Google Drive and of Dropbox read the provider's own page the day they build it.

**The routes** — the admin API's alone (`adminOnly`, behind `admin`; a
restricted token gets the 404 of a foreign bundle through
`existingBundle`):

| Method and path | What |
|---|---|
| `GET /api/admin/bundles/{slug}/connections` | the connections of the bundle, their state and cursor's age — no secret — and `providers`, the registry's names |
| `GET /api/admin/bundles/{slug}/assets` | the bundle's assets listed: a page, the newest row first, each beside its concept's path — the rows alone, no byte |
| `POST /api/admin/bundles/{slug}/connections` | make one: the provider, the root, the filters, the secret |
| `PATCH /api/admin/bundles/{slug}/connections/{id}` | change: the root, the filters, the title, the state (`active`, `paused`), the secret |
| `DELETE /api/admin/bundles/{slug}/connections/{id}` | drop it: the assets stay (their `connection_id` becomes NULL), their bytes stay |
| `POST /api/admin/bundles/{slug}/connections/{id}/sync` | sync now: `next_pass_at` to now, the pass run in line and its counts answered |

**A webhook's own routes** (built 2026-12-21) — `GET /api/v1/hooks/dropbox` and
`POST /api/v1/hooks/dropbox`, the table's open class: outside the bearer, not
loopback-only, the one routes of the API a caller without a token reaches. The
`GET` echoes the `challenge` of its query as `text/plain` with
`X-Content-Type-Options: nosniff`, a challenge of at most 512 bytes; the `POST`
reads the body under 4 KiB — over it, 413 — and hands it, with
`X-Dropbox-Signature`, to `Service.WakeConnections`: in every database the
provider's active connections are the candidates, each one's secret verifies the
signature before the body is read for the accounts it names, and the connections
whose account is named have `next_pass_at` set to now by one statement — no
cursor written, no audit row, no log line of the body; the pass follows by its
cursor at its tick. The account a notification names is the one the connection's
secret names (`account_id`, pasted once at the make: the refresh grant's answer
carries none, so no column was added); a connection whose secret names none is
never woken. Nothing verified — a wrong signature, a body out of the provider's
shape, a body naming no connection's account — is 403, and nothing changed. A
base in a database of its own whose database cannot be opened ends the wake
where it stood — 503, after the wakes that stood: a pass skips such a base and
goes on, a door does not say yes to a wake that did not stand, and the
provider's next notification asks again. Google Drive's pass needs no webhook.

### 5. Ingestion

A fetched file → the store (the bytes, by their hash) → the text → the chunks
→ the vectors → found as a concept's chunks are.

**The text.** `internal/filetext` reads to-day: a PDF by the command
`CAPSA_TEXT_PDF_COMMAND` names (`pdftotext`), DOCX and XLSX from their XML,
HTML, a plain text and Markdown, and a picture's type from its bytes — a
picture gives no text (`internal/filetext/README.md`, `pdf.go`, `docx.go`,
`html.go`, `format.go`, `text_image.go`). v1 adds no reader: every format the
package takes is taken, and a file of another type is stored with its facts
alone and its state `read` with no chunk — named in `capsa stats` as
`assets_unread`. No library is added by the design.

**The chunks.** The chunker as a concept's: `okf.ChunkBody` (`okf/chunk.go:37-43`)
cuts a Markdown along its ATX headings into chunks of `Min..Max` bytes, and a
section over `Max` — or the text before the first heading — into pieces: the
rule a Document's source meets to-day. A body over `GiantBodyBytes` (32 KiB,
`okf/lint.go:248`) is the linter's warning and never a refusal.

**The vectors.** The embedder as it stands: `embed.Provider.Embed(ctx, texts,
kind)` (`internal/embed/embed.go:17`), the chunks of an asset in the page of
the pending as every chunk's (`server.go:760`), the per-chunk model rule
unchanged.

**An image.** No text: its chunk is one, of an empty text, and a vector only if
the model takes an image. `embed.Kind` says which side of a search a text is on
(`embed.go:6-7`), not what a model takes; the capability is declared by the
provider, and `Provider` itself is not grown — a provider built before the
capability takes text alone, and the service asks through `embed.ImageEmbedderOf`:

```go
// internal/embed
type Modality uint8
const (ModalityText Modality = 1 << iota; ModalityImage; modalityDocument)
type Image struct{ MediaType string; Data []byte }
// ImageEmbedder is a Provider that embeds pictures too.
Modalities() Modality
EmbedImage(ctx context.Context, images []Image) ([][]float32, error)
```

The OpenAI-compatible client (`internal/embed/image.go`) declares pictures by the
model's name, sends each as a base64 data URI under `input_type: document`, in
batches under the model's count and byte bounds, and names no encoding: OpenRouter
— where the default model is served — takes `float` and `base64` alone by name
(its Create embeddings page, looked up on 2026-12-21), and the answer is read by
its shape — an array of numbers, or base64 of one signed byte a dimension. The wrappers
carry it: `Cached` keeps a picture's vector by the model's name and the bytes'
hash — never the bytes; `Failover` asks a mirror only when it takes pictures too.
**pplx-embed-v2, looked up on 2026-12-21** ([Create Embeddings](https://docs.perplexity.ai/api-reference/embeddings-post)):
the models `pplx-embed-v2-context-0.6b` and `pplx-embed-v2-context-9b` take
«a string, an array of strings, pre-chunked documents … or image objects»; an
image is a base64 data URI (`data:image/png;base64,…`) — JPEG, PNG and WebP,
not an animated one; at most 96 images and 20 MB of base64 image data a request;
`input_type` is required for v2 (`query` or `document`), and an image requires
`document`; `dimensions` — 1024 for the 0.6b (not MRL-trained), 1024 or 2048
for the 9b; `encoding_format` — `base64_int8` (the default) or
`base64_binary`: at the native endpoint the vector comes back packed, not as
floats. **The request names no encoding:** OpenRouter takes `float` and
`base64` alone (its Create embeddings page, looked up on 2026-12-21), so each
endpoint answers in its own default and the client reads a vector by its shape
— an array of numbers, or base64 of one signed byte a dimension; anything else
is refused, and the message echoes nothing of the answer. No figure of the
model is claimed: none was measured (docs/benchmark.md names none).

What stands (`internal/service/index_images.go`, the pictures' step of the
indexing pass, after the texts' on every database): the chunks of an empty text
pending for the configured identity are listed by the rule of the chunks — never
by the asset's state, so a model switched to one that takes pictures, run by
`capsa index`, lists what a model without the capability left —, each is read
from the file store under its hash within `CAPSA_FILE_MAX_MB`, and its vector is
stored as a text's is, under the concept's version and with the model that made
it. A model without the capability embeds nothing: in one statement every
picture pending for it stands at `embedded` with the reason `no_capability`
(`assets.unembedded`, the migration `0033`), and the ticks that follow write
nothing. A picture refused by name — a type the model does not take (`type`),
over the bound (`large`), bytes the store holds not (`no_bytes`), a refusal
alone (`refused`) — stands at embedded with its reason and no vector, judged by
the model that asked (`assets.unembedded_model`): refused, of a type the model
takes not or without bytes, it is in no page and no count of that model again —
its bytes go to the provider once — and in every other's; a failure
that names none ends the step and the pictures wait for the next pass. The type
and the size are judged before a byte is read: a type the model does not take,
a size over the bound or over the request's. A picture of a connection whose
bytes were never fetched — no hash yet — is in no page: it waits for the
connection's fetch, not for the pass.
`capsa stats` answers `image_unembedded` with its detail, `image_unembedded_by`
— a figure a reason, and `waiting` for a picture the pass has not judged — and
`capsa index` names the count on stderr. A path and a reason reach a log line;
never a byte.

### 6. The doors

**An upload.** `memory_attach` grown to take bytes: its `path` or `url` to-day
(a file under `CAPSA_FILE_ROOTS`, or a public address) stands, and a new
`content_base64` with the mime type goes in by the same path — a file of a
bundle whose source's kind is `upload`. A new `memory_file_put` is refused: two
tools for one act. The HTTP API: `POST /api/v1/bundles/{slug}/files` multipart
under `write` — beside the door of a Document (`PUT /bundles/{slug}/files/{path...}`,
`internal/api/v1.go:233`), whose bytes stay in the database.

**A read.** `memory_file(path)`: the facts, the text within the byte budget,
and the way to the bytes — `sha256`, the size, the mime and the link; and
`memory_get` of the asset's concept as any concept's. The HTTP door: `GET
/api/v1/bundles/{slug}/assets/{path}` under `read` answers the facts; with
`?content=1` the bytes — fetched on demand when the store holds them not — the
content type from the mime, a CSP as strict as the console's and
`X-Content-Type-Options: nosniff`; the `Content-Disposition` is the door of a
Document's own: inline for the console's list alone — a PDF, a PNG, a JPEG, a
GIF, a WebP and a plain text — an attachment for every other type, HTML and
SVG always. **The path is the concept's, not an id:** `/bundles/{slug}/files/{id}`
is the shape the Document's door already holds (`files/{sha256}`), so the
asset's door is `assets/{path}`, and one lookup — the row by the concept's path
— serves the tool and the door. **The listing:** `GET /api/admin/bundles/{slug}/assets`
— the admin API's alone — answers a page of the bundle's assets, the newest
row first by its id, each beside its concept's path (`concept_path`, the way
to the document), by `limit` (a hundred at most), `state` (one of the five)
and `connection` (a row's id), with `next_cursor` where a page stands after
it — opaque, and refused with another bundle's. A read of rows alone: no byte
of a file, no audit row; a concept in the trash keeps its row out — a `gone`
row's concept is in the trash, so `?state=gone` answers empty until one is
restored.
**What stands:** the tool, the door, the listing and the two counters of `capsa stats`
(`assets_unread`, `image_unembedded`); the fetch on demand waits for a
connection's store. **The bytes over MCP as
a resource: not in v1** — a resource is a third shape of an answer beside text
and a structured output, and the HTTP door serves an agent that runs on the
host; the design names it for after the asset and the local store are built.

**The restriction and the scopes.** Every route and tool of a bundle goes
through `visible`/`existingBundle`: a foreign bundle answers as an unknown one,
a read and a write alike. `read` for a read, `write` for an upload and a fetch
that stores, `admin` for a connection. `mayWrite` stands before every write:
a bundle `read_only` takes an upload by its import alone, as it takes a
Document's source.

**The audit rows.** `file.put` (an upload: the path and the hash),
`file.fetch` (a fetch on demand: the asset's id and the hash),
`asset.upsert` (a change from a connection: the asset's id and its state),
`connection.create`, `connection.update`, `connection.delete`,
`connection.sync` (the connection's id and the counts) — identifiers only,
never a name of a file, a title or a body. The change feed's `kind` grows by
them (`internal/mcp/events.go:59`), enumerated where `git grep -n
'task\.claim'` names them (AGENTS.md §4, «Add a plugin», 3).

### 7. The documents before the code

The rule of the webhook's delivery pass — SECURITY.md and design.md say it first. **SECURITY.md:**
(1) *SSRF* — a fetch follows the provider's API hosts alone: a `Source` is
built from the connection's provider, never from a URL a file carries, and a
`link` is answered as text, never followed; the store's S3 client talks to the
endpoint the setting names, and the local store opens a path under
`CAPSA_FILES_DIR` through an `os.Root` — a hash that is not 64 lower-case hex
is refused before a path is made (`store.ErrBlobInvalid`). (2) *A served file* —
the content type is the asset's mime as the reader of its bytes named it
(`filetext`), never a client's; an attachment under a name the route makes;
HTML and SVG never inline. (3) *The credentials' home* — `connection_secrets`,
in the database whose protection is the host's; read by the one method that
calls the provider; in no listing, log or answer. **design.md:** a
paragraph under "Decisions" — the bytes out of the database, the asset a
concept, a connection's cursor in the database and a webhook a wake-up alone.
The paragraphs stand in [SECURITY.md](../SECURITY.md) and in
[design.md](design.md) since this design (2026-12-20); the step that builds a
piece re-reads them the day it starts, and binds its code to them.

### 8. The steps

| Step | What it builds | What it needs of the arch chain |
|---|---|---|
| The asset and the local store | the three tables, the store of the directory, an upload, the text, the vectors, `memory_file`, the two HTTP doors — two steps if the first grows past one | nothing that blocks: to-day a family is a file of `internal/store/` and its implementation on PostgreSQL, in the same pull request; the day the composed store lands, the family becomes a store of its own |
| S3 as a store | a second `filestore.Store` | none — outside `store.Store`, behind the interface of answer 2 |
| Google Drive as a source — done | `source.Source` over the `changes` feed, the five routes of a connection, the pass `sync-connections`, the fetch on demand at the read door | the worker's list: a pass registered with its cadence, not one more case in `RunWorker` (`server.go:457`) |
| Dropbox as a source — done | `source.Source` over `list_folder` and `list_folder/continue`, the pass `sync-connections`, the fetch on demand, the webhook's two open routes and the wake | the worker's list; the open class of the table of routes |
| An invalidated cursor relists, the absent are gone — done | the envelope of a listing's cursor in `internal/source`; the listing's number and the marks (`0034`); the reconciliation after the last page and at the head of a turn (`connection_relist.go`) | none — the pass's own |
| Yandex Disk as a source — done | `source.Source` over the folder's listing by the modified time — a first pass's pages in the envelope of a listing, `last` at the folder's end alone — the pass `sync-connections`, the fetch on demand | the worker's list |
| The console's page — done | the connections, their state, the assets of a bundle | none — Memory's eighth screen in the console's rail (`/files`, [DESIGN.md](../internal/adminui/DESIGN.md), «Files») |
| An image by a multimodal model | `embed.ImageEmbedder` (`Modalities`, `EmbedImage`) beside `Provider`, asked for through `ImageEmbedderOf`; the wrappers carry it; the pictures' step of the indexing pass; `assets.unembedded` (the migration `0033`) | done — the provider is the leaf (`internal/embed`); no figure of the model is claimed |

Each is a plugin's group in `internal/plugin` or a part of the core, as the
step that builds it decides on the tree of its day; a plugin off is a feature
gone and its data stays.
