package postgres

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/svetlovtech/capsa/internal/store"
)

// The archive of `capsa backup`: every table of every database the configuration names and of every base's database
// the registry of the home names, each database read in one snapshot through the driver's own COPY in its binary
// form, each table's in gzip; restore.go loads it back.
//
// An archive, in order: the signature; in eight bytes the length of the head's region; the region — the manifest, a
// JSON document, and spaces to the region's end —; then the data, a database after the other as the manifest names
// them — a table's bytes under their length in eight bytes, a sequence's state in nine. The manifest carries the
// digest of the bytes of every table and every sequence after it (the length words aside: the walk checks each
// against the file's size). The region is as wide as the manifest can be — every table's length at its widest —,
// because the manifest is written after the data: it names each table's bytes as they stand in the archive, and
// the copy alone knows them. When blobs keep their bytes in the file store, a part stands after the last database
// — their bytes, one file after the other —, named by the manifest. An archive of format 2 holds a table's bytes
// in gzip: the length word and the manifest's entry count them as they stand there, and the digest is over them as
// the copy wrote them.

const (
	// archiveMagic opens an archive: a file that does not start with it is not a backup of capsa.
	archiveMagic = "capsa-backup\x00\x01"
	// archiveFormat is the manifest's `format`: the layout's number. 2: a table's bytes stand in gzip and its entry
	// names it (tableGzip) with their length as they stand there; 1, an archive made before, holds them as the copy
	// wrote them and is read as it always was.
	archiveFormat = 2
	// archiveFormatBefore is the format before the compression: its archives are read as they always were.
	archiveFormatBefore = 1
	// tableGzip is what a table's entry says of its bytes: compressed in gzip, of the standard library.
	tableGzip = "gzip"
	// HomeName is what the database CAPSA_DATABASE_URL names in an archive: CAPSA_DATABASES gives every other one
	// its own name.
	HomeName = "home"
	// digestZero fills the manifest's digest while the data is written; the digest takes its place at the end.
	digestZero = "0000000000000000000000000000000000000000000000000000000000000000"
	// lenBytes is the width of a length before a table's bytes.
	lenBytes = 8
	// seqBytes is the width of a sequence's state: its last value and whether it was called.
	seqBytes = 9
	// ledgerTable is the table the ledger is read from: the one a start makes first.
	ledgerTable = "schema_migrations"
	// baseDatabaseVersion is the migration that gave the registry its column naming a base's database of its own
	// (0015_base_database.sql): a home whose ledger stops before it has no base outside it.
	baseDatabaseVersion = 15
	// blobsFileVersion is the migration that let a blob's column be empty — the bytes in the file store
	// (0037_blobs_file_store.sql): a ledger that stops before it has no row without its bytes.
	blobsFileVersion = 37
)

var (
	// ErrNotArchive: the file does not start with an archive's signature, so it is not a backup of capsa.
	ErrNotArchive = errors.New("is not a backup of capsa: the file does not start with an archive's signature")
	// ErrDamaged: an archive whose bytes are not what its manifest says — a byte changed in the field, or a file cut
	// short before its last table's end.
	ErrDamaged = errors.New("the archive is damaged")
	// createTable and dropTable read a migration's file for the tables it makes and takes: never from a comment.
	createTable = regexp.MustCompile(`(?i)\bcreate\s+(?:unlogged\s+)?table\s+(?:if\s+not\s+exists\s+)?([a-z_][a-z0-9_$]*|"[^"\n]+")`)
	dropTable   = regexp.MustCompile(`(?i)\bdrop\s+table\s+(?:if\s+exists\s+)?([a-z_][a-z0-9_$]*|"[^"\n]+")`)
	sqlComment  = regexp.MustCompile(`--[^\n]*`)
	// systemSchemas hold what the server and its extensions make: none of them is the store's.
	systemSchemas = []string{"pg_catalog", "information_schema", "pg_toast"}
)

// Build is the capsa that made a backup.
type Build struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

// About is what the configuration says of the installation a backup is made of: the binary, and the embeddings
// model its vectors are made for, with their width.
type About struct {
	Build Build
	// Model is CAPSA_EMBEDDINGS_MODEL; Width is the width of its vectors (CAPSA_EMBEDDINGS_DIM).
	Model string
	Width int
}

// Source is one database of the configuration, under the name an archive gives it.
type Source struct {
	Name string
	// URL is its connection string, in the URL form.
	URL string
}

// LedgerRow is one row of the ledger, schema_migrations, as a backup read it.
type LedgerRow struct {
	Version  int    `json:"version"`
	Name     string `json:"name"`
	Checksum string `json:"checksum"`
}

// TableCount is a table of a database and its rows at the snapshot.
type TableCount struct {
	Name string `json:"name"`
	Rows int64  `json:"rows"`
	// Compression is how the table's bytes stand in the archive — tableGzip — and Bytes their length as they stand
	// there: the word before them in the file. The digest is over the bytes as the copy wrote them either way. An
	// archive of the format before carries neither key: its bytes stand as they were copied.
	Compression string `json:"compression,omitempty"`
	Bytes       int64  `json:"bytes,omitempty"`
}

// DatabaseBackup is one database of an archive: what its manifest says of it.
type DatabaseBackup struct {
	Name string `json:"name"`
	// PostgreSQL is the server's version; Extensions are the two the schema needs, with theirs.
	PostgreSQL string            `json:"postgresql"`
	Extensions map[string]string `json:"extensions"`
	// Ledger is the ledger as it stood: what made the schema, and what a restore makes it from.
	Ledger []LedgerRow `json:"ledger"`
	// Tables are in name order, with their rows; Sequences are their names, in name order.
	Tables    []TableCount `json:"tables"`
	Sequences []string     `json:"sequences,omitempty"`
	// Base says the database is a base's own: the registry of the home names it, where the configuration names every
	// other one. It stands last, and only such an entry carries the key: an installation with no base outside the
	// home gives the archive it gave before the key stood. A reader made before the key ignores it.
	Base bool `json:"base,omitempty"`
}

// BlobFile is one file of an archive's part: the bytes of a blob that a database keeps in the file store, under
// their sum. The file store knows a file by its sum alone, so one file is carried once, however many rows name it.
type BlobFile struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// BlobsPart names the part of an archive where the bytes of the blobs the file store holds stand: after the last
// database's sequences, one file after the other as they are named, each of its Size. An archive with no such
// blob carries no part and its manifest has no key: a reader made before the part reads such an archive as it
// always did, and one that meets a part stands against it as damaged — never a base restored without its files.
type BlobsPart struct {
	Files []BlobFile `json:"files"`
}

// Manifest is at the head of an archive: the capsa that made it, what it read of each database — the server's
// version, the two extensions, the ledger, the count of every table — and the digest of the data. It names no
// address and no text of the store.
type Manifest struct {
	Format          int              `json:"format"`
	Capsa           Build            `json:"capsa"`
	EmbeddingsModel string           `json:"embeddings_model,omitempty"`
	EmbeddingsWidth int              `json:"embeddings_width,omitempty"`
	Databases       []DatabaseBackup `json:"databases"`
	// Blobs names the part of the blobs the file store holds; nil when no blob of the archive stands in one.
	Blobs *BlobsPart `json:"blobs,omitempty"`
	// Rows is the sum of every table's.
	Rows int64 `json:"rows"`
	// SHA256 is over the manifest with this place held by zeros, and all the data after it.
	SHA256 string `json:"sha256"`
}

// sequence is the state of one sequence of the schema: what the next value will be.
type sequence struct {
	Name   string
	Last   int64
	Called bool
}

// tableBytes is where a table's bytes stand in an archive.
type tableBytes struct {
	Off int64
	Len int64
}

// Archive is an archive read and found whole.
type Archive struct {
	Manifest Manifest
	// Bytes is where each database's tables stand, in the manifest's order; Sequences is each one's, as read.
	Bytes     [][]tableBytes
	Sequences [][]sequence
	// Blobs is where the part of the blobs stands: zero where the manifest names none.
	Blobs tableBytes
}

// relation is what the catalog says of one table-like thing the database holds.
type relation struct {
	schema    string
	name      string
	kind      string
	partition bool
	extension bool
}

// snapshot is one database held for a backup: its transaction keeps one snapshot from the catalog's reading to the
// last byte copied.
type snapshot struct {
	src  Source
	db   *sql.DB
	conn *sql.Conn
	tx   *sql.Tx
	info DatabaseBackup
	// copies is the statement that reads a table, in the manifest's order; seqs the sequences' states.
	copies []string
	seqs   []sequence
	// blobs are the rows whose bytes stand in the file store, by their sum: what the archive's part carries.
	blobs []BlobFile
}

// baseRow is a row of the registry that names a database of its own: the base, and whether the server has it.
type baseRow struct {
	id       string
	slug     string
	database string
	there    bool
}

// archiveOut writes an archive in order: the signature and the length of the head's region, the data, then the
// manifest in the region and the digest of it all.
type archiveOut struct {
	file *os.File
	// n is where the next byte is written.
	n int64
	// room is the size of the head's region.
	room int
}

func (o *archiveOut) Write(p []byte) (int, error) {
	n, err := o.file.Write(p)
	o.n += int64(n)
	if err != nil {
		return n, fmt.Errorf("writing the archive: %w", err)
	}
	return n, nil
}

// openHead writes the signature and the length of the head's region and moves past the region, which closeHead
// writes: the manifest is written after the data, for it names each table's bytes as they stand in the archive.
func (o *archiveOut) openHead(m *Manifest) error {
	room, err := headRoom(m)
	if err != nil {
		return err
	}
	o.room = room
	var word [lenBytes]byte
	binary.BigEndian.PutUint64(word[:], uint64(room)) //nolint:gosec // G115: a length of the file, never negative
	for _, part := range [][]byte{[]byte(archiveMagic), word[:]} {
		if _, err := o.Write(part); err != nil {
			return err
		}
	}
	if _, err := o.file.Seek(int64(room), io.SeekCurrent); err != nil {
		return fmt.Errorf("writing the archive: %w", err)
	}
	o.n += int64(room)
	return nil
}

// closeHead writes the manifest into the head's region — the digest's place held by zeros, spaces to the region's
// end —, takes the digest of the archive from the file as a restore reads it, and writes the digest into its place.
func (o *archiveOut) closeHead(m *Manifest) error {
	m.SHA256 = digestZero
	body, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("the manifest: %w", err)
	}
	if len(body) > o.room {
		return fmt.Errorf("the manifest: %d bytes in a region of %d", len(body), o.room)
	}
	at := bytes.LastIndex(body, []byte(digestZero))
	if at < 0 {
		return errors.New("the manifest: no place for the digest")
	}
	from := int64(len(archiveMagic) + lenBytes + o.room)
	region := bytes.Repeat([]byte(" "), o.room)
	copy(region, body)
	if _, err := o.file.WriteAt(region, from-int64(o.room)); err != nil {
		return fmt.Errorf("writing the archive: %w", err)
	}
	a := &Archive{Manifest: *m}
	if err := a.walk(o.file, o.n, from); err != nil {
		return err
	}
	digest, err := a.digestOf(o.file, region, from, o.n)
	if err != nil {
		return err
	}
	m.SHA256 = hex.EncodeToString(digest)
	if _, err := o.file.WriteAt([]byte(m.SHA256), from-int64(o.room)+int64(at)); err != nil {
		return fmt.Errorf("writing the archive's digest: %w", err)
	}
	return nil
}

// headRoom is the size of the head's region: the manifest as it stands once every table's bytes are counted at
// their widest. The copy alone knows a table's length, and the manifest is written after the data.
func headRoom(m *Manifest) (int, error) {
	widest := *m
	widest.Databases = slices.Clone(m.Databases)
	for i := range widest.Databases {
		widest.Databases[i].Tables = slices.Clone(widest.Databases[i].Tables)
		for j := range widest.Databases[i].Tables {
			widest.Databases[i].Tables[j].Bytes = math.MaxInt64
		}
	}
	widest.SHA256 = digestZero
	body, err := json.Marshal(widest)
	if err != nil {
		return 0, fmt.Errorf("the manifest: %w", err)
	}
	return len(body), nil
}

// BackupWith writes the archive of every source to file — a new, empty file made by the caller, opened for reading
// and writing — with the installation's file store, where the bytes of the blobs a pass moved stand, and answers its
// manifest. The part of those blobs is read from it: a file the store lacks stops the backup before a byte is
// written, and so does a moved blob where no store is set — an archive without their bytes would restore a base
// without its files. Each database is read in one transaction at the REPEATABLE READ level, read only: one snapshot,
// and nothing blocked for the reader. The tables are the schema's, read from the catalog and held against the ledger:
// a table the archive does not carry ends the backup with an error naming it. Nothing is written before every
// database is read; on an error what stands is the caller's to remove.
//
// The first source is the home. Its own snapshot names the bases outside it — every row of the registry that names a
// database, in the registry's order — and a source follows for each, after those the configuration names: the bases
// the archive holds are those that one reading names. The setting CAPSA_DATABASE_PER_BASE decides nothing here. A
// base whose row names a database the server does not have, or one whose name the configuration gives to another
// database, ends the backup naming the base.
func BackupWith(ctx context.Context, file *os.File, about About, sources []Source, files store.BlobFileStore) (Manifest, error) {
	m := Manifest{Format: archiveFormat, Capsa: about.Build, EmbeddingsModel: about.Model, EmbeddingsWidth: about.Width}
	if len(sources) == 0 {
		return Manifest{}, errors.New("no database is named to back up")
	}
	var snaps []*snapshot
	defer func() {
		for _, s := range snaps {
			s.close()
		}
	}()
	taken := make(map[string]bool, len(sources))
	for _, src := range sources {
		taken[src.Name] = true
	}
	for i, src := range sources {
		s, err := openSnapshot(ctx, src)
		if err != nil {
			return Manifest{}, err
		}
		snaps = append(snaps, s)
		m.Databases = append(m.Databases, s.info)
		for _, t := range s.info.Tables {
			m.Rows += t.Rows
		}
		if i > 0 {
			continue
		}
		bases, err := s.bases(ctx)
		if err != nil {
			return Manifest{}, err
		}
		for _, b := range bases {
			switch {
			case taken[b.database]:
				return Manifest{}, fmt.Errorf("the base %s (%s) names the database %s, and the archive gives that name to another database",
					b.slug, b.id, b.database)
			case !b.there:
				return Manifest{}, fmt.Errorf("the base %s (%s) names the database %s, and the server does not have it", b.slug, b.id,
					b.database)
			}
			own, err := InDatabase(src.URL, b.database)
			if err != nil {
				return Manifest{}, fmt.Errorf("the base %s: %w", b.slug, err)
			}
			s, err := openSnapshot(ctx, Source{Name: b.database, URL: own})
			if err != nil {
				return Manifest{}, fmt.Errorf("the base %s: %w", b.slug, err)
			}
			snaps = append(snaps, s)
			s.info.Base = true
			taken[b.database] = true
			m.Databases = append(m.Databases, s.info)
			for _, t := range s.info.Tables {
				m.Rows += t.Rows
			}
		}
	}
	part, err := blobsPartOf(snaps)
	if err != nil {
		return Manifest{}, err
	}
	if len(part) > 0 {
		if files == nil {
			return Manifest{}, fmt.Errorf("%d blobs keep their bytes in a file store, and none is set: the archive would restore without their files",
				len(part))
		}
		for _, f := range part {
			size, err := files.Stat(ctx, f.SHA256)
			if err != nil {
				return Manifest{}, fmt.Errorf("the blob %s: the file store does not answer its bytes: %w", f.SHA256, err)
			}
			if size != f.Size {
				return Manifest{}, fmt.Errorf("the blob %s: its row says %d bytes and the file store holds %d", f.SHA256, f.Size, size)
			}
		}
		m.Blobs = &BlobsPart{Files: part}
	}
	out := &archiveOut{file: file}
	if err := out.openHead(&m); err != nil {
		return Manifest{}, err
	}
	for _, s := range snaps {
		if err := s.copyTo(ctx, out); err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", s.src.Name, err)
		}
	}
	for _, f := range part {
		if err := writeBlob(ctx, out, files, f); err != nil {
			return Manifest{}, err
		}
	}
	if err := out.closeHead(&m); err != nil {
		return Manifest{}, err
	}
	if err := file.Sync(); err != nil {
		return Manifest{}, fmt.Errorf("writing the archive: %w", err)
	}
	return m, nil
}

// Backup is BackupWith with no file store: an archive of an installation where no blob stands in one. The tests
// are its door — this package's suites and a test of the root package; production goes by BackupWith.
func Backup(ctx context.Context, file *os.File, about About, sources []Source) (Manifest, error) {
	return BackupWith(ctx, file, about, sources, nil)
}

// blobsPartOf is the part of the archive: every blob a database read at its snapshot keeps in the file store, one
// file by its sum — a second row naming the same bytes adds nothing, and one naming another size for them is
// refused.
func blobsPartOf(snaps []*snapshot) ([]BlobFile, error) {
	var part []BlobFile
	at := make(map[string]int)
	for _, s := range snaps {
		for _, b := range s.blobs {
			if i, ok := at[b.SHA256]; ok {
				if part[i].Size != b.Size {
					return nil, fmt.Errorf("the blob %s: one row says %d bytes and another %d", b.SHA256, part[i].Size, b.Size)
				}
				continue
			}
			at[b.SHA256] = len(part)
			part = append(part, b)
		}
	}
	return part, nil
}

// writeBlob copies a blob's bytes from the file store into the archive, under the digest of it all, and checks
// them on the way — the length and the sum its row names: a file that is not what its row says ends the backup.
func writeBlob(ctx context.Context, out *archiveOut, files store.BlobFileStore, f BlobFile) error {
	r, err := files.Open(ctx, f.SHA256)
	if err != nil {
		return fmt.Errorf("the blob %s: %w", f.SHA256, err)
	}
	defer func() { _ = r.Close() }()
	h := sha256.New()
	n, err := io.Copy(out, io.TeeReader(r, h))
	if err != nil {
		return fmt.Errorf("the blob %s: %w", f.SHA256, err)
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("the blob %s: %w", f.SHA256, store.ErrBlobHash)
	}
	return nil
}

// openSnapshot opens a database and begins its transaction: everything read after stands at one instant.
func openSnapshot(ctx context.Context, src Source) (*snapshot, error) {
	db, err := Open(src.URL)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", src.Name, err)
	}
	s := &snapshot{src: src, db: db}
	if err := s.begin(ctx); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// begin takes the connection and the transaction the snapshot reads through, and reads the catalog into the
// manifest's entry for the database. What it opened is closed by the caller when it answers an error.
func (s *snapshot) begin(ctx context.Context) error {
	name := s.src.Name
	facts, err := Inspect(ctx, s.db)
	if err != nil {
		return fmt.Errorf("%s: %w", name, mapErr(err))
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", name, mapErr(err))
	}
	s.conn = conn
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return fmt.Errorf("%s: the snapshot's transaction: %w", name, mapErr(err))
	}
	s.tx = tx
	s.info = DatabaseBackup{Name: name, PostgreSQL: facts.Version, Extensions: facts.Extensions}
	if err := s.readCatalog(ctx); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// close ends the transaction and the connections of a database read for a backup.
func (s *snapshot) close() {
	if s.tx != nil {
		_ = s.tx.Rollback()
		s.tx = nil
	}
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	_ = s.db.Close()
}

// readCatalog reads, at the snapshot, the ledger, the tables with their rows and the sequences: the manifest's
// entry for the database, and what is copied after.
func (s *snapshot) readCatalog(ctx context.Context) error {
	applied, err := appliedRows(ctx, s.conn)
	if err != nil {
		return err
	}
	for _, row := range applied {
		s.info.Ledger = append(s.info.Ledger, LedgerRow{Version: row.version, Name: row.name, Checksum: row.checksum})
	}
	schema, err := schemaOf(ctx, s.tx)
	if err != nil {
		return err
	}
	rels, err := relations(ctx, s.tx)
	if err != nil {
		return err
	}
	carried, err := carriedTables(rels, schema)
	if err != nil {
		return err
	}
	fsys, err := Schema()
	if err != nil {
		return err
	}
	known, err := Load(fsys)
	if err != nil {
		return err
	}
	if err := ledgerHolds(applied, known, carried); err != nil {
		return err
	}
	s.copies = make([]string, 0, len(carried))
	for _, name := range carried {
		q := pgx.Identifier{schema, name}.Sanitize()
		var rows int64
		if err := s.tx.QueryRowContext(ctx, `SELECT count(*) FROM `+q).Scan(&rows); err != nil {
			return fmt.Errorf("counting %s: %w", name, mapErr(err))
		}
		s.info.Tables = append(s.info.Tables, TableCount{Name: name, Rows: rows, Compression: tableGzip})
		s.copies = append(s.copies, `COPY `+q+` TO STDOUT (FORMAT BINARY)`)
	}
	if err := s.readSequences(ctx, schema); err != nil {
		return err
	}
	return s.readMovedBlobs(ctx)
}

// readMovedBlobs reads, at the snapshot, the rows of the blobs whose bytes stand in the file store — their column
// is NULL — for the part of the archive, by their sum. A ledger that stops before the migration that let the
// column be empty has none: the column was NOT NULL.
func (s *snapshot) readMovedBlobs(ctx context.Context) error {
	if !hasMigration(s.info.Ledger, blobsFileVersion) {
		return nil
	}
	rows, err := s.tx.QueryContext(ctx, `SELECT sha256, size FROM blobs WHERE content IS NULL ORDER BY sha256`)
	if err != nil {
		return fmt.Errorf("the table blobs: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b BlobFile
		if err := rows.Scan(&b.SHA256, &b.Size); err != nil {
			return fmt.Errorf("the table blobs: %w", mapErr(err))
		}
		s.blobs = append(s.blobs, b)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("the table blobs: %w", mapErr(err))
	}
	return nil
}

// bases reads, in the home's own snapshot, every base whose row names a database of its own — in the registry's
// order, by slug — and whether the server has each one. What is read here is what the archive holds: no second
// reading, of the home or of the server, stands between. A home whose ledger stops before the column's migration
// has no base outside it.
func (s *snapshot) bases(ctx context.Context) ([]baseRow, error) {
	if !hasBaseColumn(s.info.Ledger) {
		return nil, nil
	}
	rows, err := s.tx.QueryContext(ctx, `SELECT b.id, b.slug, b.database, EXISTS (SELECT 1 FROM pg_database d WHERE d.datname = b.database)
		FROM bundles b WHERE b.database IS NOT NULL ORDER BY b.slug`)
	if err != nil {
		return nil, fmt.Errorf("the registry: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []baseRow
	for rows.Next() {
		var b baseRow
		if err := rows.Scan(&b.id, &b.slug, &b.database, &b.there); err != nil {
			return nil, fmt.Errorf("the registry: %w", mapErr(err))
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the registry: %w", mapErr(err))
	}
	return out, nil
}

// hasBaseColumn says whether a ledger holds the migration that gave the registry its column naming a base's
// database: a home whose ledger stops before it has no base outside it.
func hasBaseColumn(ledger []LedgerRow) bool {
	return hasMigration(ledger, baseDatabaseVersion)
}

// hasMigration says whether a ledger holds a migration by its number.
func hasMigration(ledger []LedgerRow, version int) bool {
	return slices.ContainsFunc(ledger, func(r LedgerRow) bool { return r.Version == version })
}

// readSequences reads the state of every sequence of the schema: the identity columns' counters, which a copy of a
// table does not carry and a restore sets again.
func (s *snapshot) readSequences(ctx context.Context, schema string) error {
	names, err := sequenceNames(ctx, s.tx, schema)
	if err != nil {
		return err
	}
	for _, name := range names {
		q := pgx.Identifier{schema, name}.Sanitize()
		seq := sequence{Name: name}
		if err := s.tx.QueryRowContext(ctx, `SELECT last_value, is_called FROM `+q).Scan(&seq.Last, &seq.Called); err != nil {
			return fmt.Errorf("the sequence %s: %w", name, mapErr(err))
		}
		s.seqs = append(s.seqs, seq)
		s.info.Sequences = append(s.info.Sequences, name)
	}
	return nil
}

// copyTo writes the database's data to the archive: a table's bytes under their length, then the sequences.
func (s *snapshot) copyTo(ctx context.Context, out *archiveOut) error {
	for i, stmt := range s.copies {
		rows, stored, err := s.copy(ctx, out, stmt)
		if err != nil {
			return fmt.Errorf("the table %s: %w", s.info.Tables[i].Name, err)
		}
		s.info.Tables[i].Bytes = stored
		if rows != s.info.Tables[i].Rows {
			return fmt.Errorf("the table %s: the snapshot counted %d rows and the copy read %d", s.info.Tables[i].Name,
				s.info.Tables[i].Rows, rows)
		}
	}
	for _, seq := range s.seqs {
		var b [seqBytes]byte
		binary.BigEndian.PutUint64(b[:lenBytes], uint64(seq.Last)) //nolint:gosec // G115: the eight bytes of a value as they stand, negative too; read back as int64
		if seq.Called {
			b[lenBytes] = 1
		}
		if _, err := out.Write(b[:]); err != nil {
			return fmt.Errorf("writing the archive: %w", err)
		}
	}
	return nil
}

// schemaOf is the schema the ledger's table stands in: the one the migrations made the store's tables in.
func schemaOf(ctx context.Context, q querier) (string, error) {
	var schema string
	err := q.QueryRowContext(ctx, `SELECT n.nspname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.oid = to_regclass('`+ledgerTable+`')`).Scan(&schema)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("no table %s: capsa never opened this database", ledgerTable)
	}
	if err != nil {
		return "", fmt.Errorf("the schema of %s: %w", ledgerTable, mapErr(err))
	}
	return schema, nil
}

// relations is what the catalog says the database holds as a table: every kind, in every schema.
func relations(ctx context.Context, q querier) ([]relation, error) {
	rows, err := q.QueryContext(ctx, `SELECT n.nspname, c.relname, c.relkind::text, c.relispartition,
		EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = c.oid AND d.deptype = 'e')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'f')
		ORDER BY n.nspname, c.relname`)
	if err != nil {
		return nil, fmt.Errorf("the catalog: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make([]relation, 0, 32)
	for rows.Next() {
		var r relation
		if err := rows.Scan(&r.schema, &r.name, &r.kind, &r.partition, &r.extension); err != nil {
			return nil, fmt.Errorf("the catalog: %w", mapErr(err))
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("the catalog: %w", mapErr(err))
	}
	return out, nil
}

// carriedTables names the tables the archive carries: the ordinary tables of the schema, in name order. Anything
// else the database holds as a table is refused by name: the archive would be silent about it.
func carriedTables(rels []relation, schema string) ([]string, error) {
	out := make([]string, 0, len(rels))
	for _, r := range rels {
		switch {
		case r.schema == schema && r.kind == "r" && !r.partition:
			out = append(out, r.name)
		case r.extension || slices.Contains(systemSchemas, r.schema):
			// The server's or an extension's own.
		case r.kind == "p" || r.partition:
			return nil, fmt.Errorf("the backup does not carry %s.%s: a partitioned table", r.schema, r.name)
		case r.kind == "f":
			return nil, fmt.Errorf("the backup does not carry %s.%s: a foreign table", r.schema, r.name)
		default:
			return nil, fmt.Errorf("the backup does not carry %s.%s: a table outside the schema %s", r.schema, r.name, schema)
		}
	}
	return out, nil
}

// ledgerHolds sets the ledger against the catalog, both ways, before anything is written: a backup publishes only
// what a restore takes. The ledger is read as a restore reads it (replayable). Then every table a migration the
// ledger holds makes is in the database, and every table of the schema is one they made — schema_migrations
// aside, which a start makes: a table of another hand would go into a schema no restore makes. No migration renames
// a table, so a name is read from its CREATE TABLE alone.
func ledgerHolds(applied []appliedRow, known []Migration, carried []string) error {
	held, err := replayable(applied, known)
	if err != nil {
		return err
	}
	created := make([]string, 0, len(held))
	dropped := make([]string, 0, len(held))
	for _, m := range known {
		if held[m.Version] {
			created = append(created, tableNames(createTable, m.sql)...)
			dropped = append(dropped, tableNames(dropTable, m.sql)...)
		}
	}
	still := func(name string) bool { return slices.Contains(created, name) && !slices.Contains(dropped, name) }
	for _, name := range created {
		if still(name) && !slices.Contains(carried, name) {
			return fmt.Errorf("the schema's table %s is not in the database", name)
		}
	}
	for _, name := range carried {
		if name != ledgerTable && !still(name) {
			return fmt.Errorf("the database holds the table %s, which no migration of its ledger makes: the backup would carry it into a schema no restore makes",
				name)
		}
	}
	return nil
}

// tableNames reads a migration's text for the tables a statement names, without its comments: a name is unquoted
// and taken without its schema.
func tableNames(re *regexp.Regexp, text string) []string {
	found := re.FindAllStringSubmatch(sqlComment.ReplaceAllString(text, ""), -1)
	out := make([]string, 0, len(found))
	for _, m := range found {
		name := m[1]
		if quoted, ok := strings.CutPrefix(name, `"`); ok {
			name = strings.TrimSuffix(quoted, `"`)
		} else {
			name, _, _ = strings.Cut(name, ".")
		}
		out = append(out, name)
	}
	return out
}

// copy streams one table from the transaction into the archive in gzip, under a length patched in when the copy
// is done, and answers how many rows it read and how many bytes the table takes in the archive. The copy runs on
// the connection the transaction is open on: its bytes are the snapshot's.
func (s *snapshot) copy(ctx context.Context, out *archiveOut, stmt string) (rows, stored int64, err error) {
	var zero [lenBytes]byte
	if _, err := out.Write(zero[:]); err != nil {
		return 0, 0, fmt.Errorf("writing the archive: %w", err)
	}
	place := out.n - lenBytes
	before := out.n
	z := gzip.NewWriter(out)
	err = s.conn.Raw(func(dc any) error {
		conn, ok := dc.(*stdlib.Conn)
		if !ok {
			return errors.New("the driver's connection is not pgx's")
		}
		tag, err := conn.Conn().PgConn().CopyTo(ctx, z, stmt)
		if err != nil {
			return mapErr(err)
		}
		rows = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, 0, fmt.Errorf("the copy: %w", err)
	}
	if err := z.Close(); err != nil {
		return 0, 0, fmt.Errorf("writing the archive: %w", err)
	}
	stored = out.n - before
	var length [lenBytes]byte
	binary.BigEndian.PutUint64(length[:], uint64(stored)) //nolint:gosec // G115: a length of the file, never negative
	if _, err := out.file.WriteAt(length[:], place); err != nil {
		return 0, 0, fmt.Errorf("writing the archive: %w", err)
	}
	return rows, stored, nil
}

// ReadArchive reads the manifest of the archive in file and checks the file against it: the length of every table
// inside the file's own, and the digest over it all. A file that is not an archive is ErrNotArchive; one a byte of
// which was changed, or which was cut short, is ErrDamaged. Nothing is written.
func readArchive(file *os.File) (*Archive, error) {
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("reading the archive: %w", err)
	}
	const headLen = int64(len(archiveMagic) + lenBytes)
	if size < int64(len(archiveMagic)) {
		return nil, ErrNotArchive
	}
	head := make([]byte, min(headLen, size))
	if _, err := file.ReadAt(head, 0); err != nil {
		return nil, fmt.Errorf("reading the archive: %w", err)
	}
	if string(head[:len(archiveMagic)]) != archiveMagic {
		return nil, ErrNotArchive
	}
	if size < headLen {
		return nil, fmt.Errorf("%w: cut short in its head", ErrDamaged)
	}
	n := int64(binary.BigEndian.Uint64(head[len(archiveMagic):])) //nolint:gosec // G115: a length or an offset of the file, never negative
	const start = headLen
	if n <= 0 || start+n > size {
		return nil, fmt.Errorf("%w: cut short in its manifest", ErrDamaged)
	}
	body := make([]byte, n)
	if _, err := file.ReadAt(body, start); err != nil {
		return nil, fmt.Errorf("%w: cut short in its manifest", ErrDamaged)
	}
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("%w: its manifest is not read", ErrDamaged)
	}
	if m.Format != archiveFormat && m.Format != archiveFormatBefore {
		return nil, fmt.Errorf("the archive is of format %d, and this capsa reads %d", m.Format, archiveFormat)
	}
	digest, err := hex.DecodeString(m.SHA256)
	if err != nil {
		return nil, fmt.Errorf("%w: its manifest names no digest", ErrDamaged)
	}
	if len(digest) != sha256.Size {
		return nil, fmt.Errorf("%w: its manifest names no digest", ErrDamaged)
	}
	a := &Archive{Manifest: m}
	if err := a.walk(file, size, start+n); err != nil {
		return nil, err
	}
	if err := a.digest(file, body, start+n, size, digest); err != nil {
		return nil, err
	}
	return a, nil
}

// walk goes through the data by the manifest's word: every table's length is inside the file, every sequence's
// state is there, and nothing stands after the last. It reads lengths alone, not the bytes.
func (a *Archive) walk(file *os.File, size, off int64) error {
	var b [seqBytes]byte
	a.Bytes = make([][]tableBytes, 0, len(a.Manifest.Databases))
	a.Sequences = make([][]sequence, 0, len(a.Manifest.Databases))
	for _, d := range a.Manifest.Databases {
		tables := make([]tableBytes, 0, len(d.Tables))
		for _, t := range d.Tables {
			if off+lenBytes > size {
				return fmt.Errorf("%w: cut short before the table %s", ErrDamaged, t.Name)
			}
			if _, err := file.ReadAt(b[:lenBytes], off); err != nil {
				return fmt.Errorf("reading the archive: %w", err)
			}
			length := binary.BigEndian.Uint64(b[:lenBytes])
			off += lenBytes
			if length > uint64(size-off) { //nolint:gosec // G115: a length or an offset of the file, never negative
				return fmt.Errorf("%w: cut short inside the table %s", ErrDamaged, t.Name)
			}
			tables = append(tables, tableBytes{Off: off, Len: int64(length)}) //nolint:gosec // G115: a length or an offset of the file, never negative
			off += int64(length)                                              //nolint:gosec // G115: set against the bytes that are left on the line before
		}
		seqs := make([]sequence, 0, len(d.Sequences))
		for _, name := range d.Sequences {
			if off+seqBytes > size {
				return fmt.Errorf("%w: cut short before the sequence %s", ErrDamaged, name)
			}
			if _, err := file.ReadAt(b[:seqBytes], off); err != nil {
				return fmt.Errorf("reading the archive: %w", err)
			}
			seqs = append(seqs, sequence{Name: name, Last: int64(binary.BigEndian.Uint64(b[:lenBytes])), Called: b[lenBytes] == 1}) //nolint:gosec // G115: the eight bytes of a value as they stand, negative too; read back as int64
			off += seqBytes
		}
		a.Bytes = append(a.Bytes, tables)
		a.Sequences = append(a.Sequences, seqs)
	}
	if p := a.Manifest.Blobs; p != nil {
		start := off
		for _, f := range p.Files {
			if f.Size < 0 || f.Size > size-off {
				return fmt.Errorf("%w: cut short inside the part of the blobs", ErrDamaged)
			}
			off += f.Size
		}
		a.Blobs = tableBytes{Off: start, Len: off - start}
	}
	if off < size {
		return fmt.Errorf("%w: %d bytes stand after its last table", ErrDamaged, size-off)
	}
	return nil
}

// digest sets the manifest's against the digest of the archive as the file stands.
func (a *Archive) digest(file *os.File, body []byte, from, size int64, want []byte) error {
	got, err := a.digestOf(file, body, from, size)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("%w: its bytes differ from the digest of its manifest", ErrDamaged)
	}
	return nil
}

// digestOf sums the manifest's region with the digest's place held by zeros and the bytes of every table and every
// sequence after it — a table's as the copy wrote them, through its compression —, and answers the sum; the backup
// takes it from the file it wrote, and the restore sets the manifest's against it. The length words before the
// tables are not summed: walk has checked each against the file's size.
func (a *Archive) digestOf(file *os.File, body []byte, from, size int64) ([]byte, error) {
	// The digest stands in the manifest as the text of its field, where head held the zeros: found by its last
	// occurrence, as it was placed.
	at := bytes.LastIndex(body, []byte(a.Manifest.SHA256))
	if at < 0 {
		return nil, fmt.Errorf("%w: its manifest names no digest", ErrDamaged)
	}
	h := sha256.New()
	patched := bytes.Clone(body)
	copy(patched[at:], digestZero)
	if _, err := h.Write(patched); err != nil {
		return nil, fmt.Errorf("reading the archive: %w", err)
	}
	off := from
	for i := range a.Manifest.Databases {
		for j, t := range a.Bytes[i] {
			if err := sumTable(file, h, a.Manifest.Databases[i].Tables[j], t); err != nil {
				return nil, err
			}
			off = t.Off + t.Len
		}
		// The database's sequences stand after its last table, nine bytes each.
		n := int64(seqBytes * len(a.Sequences[i]))
		if _, err := io.Copy(h, io.NewSectionReader(file, off, n)); err != nil {
			return nil, fmt.Errorf("reading the archive: %w", err)
		}
		off += n
	}
	// The part of the blobs stands after the last database's sequences, where the manifest names it.
	if a.Manifest.Blobs != nil {
		if _, err := io.Copy(h, io.NewSectionReader(file, a.Blobs.Off, a.Blobs.Len)); err != nil {
			return nil, fmt.Errorf("reading the archive: %w", err)
		}
		off = a.Blobs.Off + a.Blobs.Len
	}
	if off != size {
		return nil, fmt.Errorf("%w: %d bytes stand after its last table", ErrDamaged, size-off)
	}
	return h.Sum(nil), nil
}

// countingReader counts what was read of its reader.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err //nolint:wrapcheck // a reader's error as it is: io.EOF must reach the one that reads
}

// tableReader reads a table's bytes as the copy wrote them from where they stand in the archive: the section
// itself where the manifest names no compression, the section through gzip where it names it. The second answer
// is called when the bytes were read to their end: it refuses a stream that ends before the length the manifest
// names, with bytes of the file after it. A compression this capsa does not read is refused by name.
func tableReader(file *os.File, t TableCount, b tableBytes) (io.Reader, func() error, error) {
	section := io.NewSectionReader(file, b.Off, b.Len)
	if t.Compression == "" {
		return section, func() error { return nil }, nil
	}
	if t.Compression != tableGzip {
		return nil, nil, fmt.Errorf("the archive holds the table %s compressed as %q, and this capsa reads %q alone", t.Name,
			t.Compression, tableGzip)
	}
	c := &countingReader{r: section}
	br := bufio.NewReader(c)
	z, err := gzip.NewReader(br)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the table %s: %w", ErrDamaged, t.Name, err)
	}
	return z, func() error {
		// gzip reads ahead of a stream's end: what the buffer holds beyond it is not the stream's.
		if c.n-int64(br.Buffered()) != b.Len {
			return fmt.Errorf("%w: the table %s: its compressed bytes end before the length the manifest names", ErrDamaged, t.Name)
		}
		return nil
	}, nil
}

// sumTable sums a table's bytes into the digest as the copy wrote them, and answers ErrDamaged for a stream that is
// not read: cut short, corrupted, or ending before the length the manifest names.
func sumTable(file *os.File, h hash.Hash, t TableCount, b tableBytes) error {
	r, end, err := tableReader(file, t, b)
	if err != nil {
		return err
	}
	if _, err := io.Copy(h, r); err != nil {
		return fmt.Errorf("%w: the table %s: %w", ErrDamaged, t.Name, err)
	}
	return end()
}
