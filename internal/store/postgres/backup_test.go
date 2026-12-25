package postgres

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// about is the capsa the tests' backups are made by.
var about = About{Build: Build{Version: "test", Commit: "0000000"}, Model: "model", Width: 3}

// backupOf writes the archive of one database to a new file and answers the path and the manifest.
func backupOf(t *testing.T, src Source) (string, Manifest) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "capsa.bak")
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	m, err := Backup(t.Context(), file, about, []Source{src})
	require.NoError(t, err)
	return path, m
}

// restoreOf loads the archive at path into the targets.
func restoreOf(t *testing.T, path string, targets ...Source) (Manifest, error) {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	m, err := Restore(t.Context(), file, targets, RestoreOptions{})
	if err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// countsOf is the rows of the tables the manifest names, by name.
func countsOf(t *testing.T, db *sql.DB, d *DatabaseBackup) map[string]int64 {
	t.Helper()
	out := make(map[string]int64, len(d.Tables))
	for _, tb := range d.Tables {
		var n int64
		require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM `+tb.Name).Scan(&n))
		out[tb.Name] = n
	}
	return out
}

// sequenceStates is `last_value/is_called` of every sequence the manifest names, by name.
func sequenceStates(t *testing.T, db *sql.DB, d *DatabaseBackup) map[string]string {
	t.Helper()
	out := make(map[string]string, len(d.Sequences))
	for _, name := range d.Sequences {
		var last int64
		var called bool
		require.NoError(t, db.QueryRowContext(t.Context(), `SELECT last_value, is_called FROM `+name).Scan(&last, &called))
		out[name] = fmt.Sprintf("%d/%t", last, called)
	}
	return out
}

// wordHits is the first n hits of the word search: where each stands and its score.
func wordHits(t *testing.T, s *Store, bundleID, text string, n int) []store.Hit {
	t.Helper()
	in := &store.Filter{BundleID: bundleID}
	hits, err := s.SearchFTS(t.Context(), text, in, n)
	require.NoError(t, err)
	return hits
}

// tableBytesOf reads a table's bytes of an archive as the copy wrote them: through the compression its entry names.
func tableBytesOf(t *testing.T, path string, a *Archive, database, table int) []byte {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	b := a.Bytes[database][table]
	r, _, err := tableReader(file, a.Manifest.Databases[database].Tables[table], b)
	require.NoError(t, err)
	out, err := io.ReadAll(r)
	require.NoError(t, err)
	return out
}

// A copy in the binary form ends with its trailer; what stands before it is the tuples, row after row.
const copyTrailer = "\xff\xff"

// seeded is a database at the schema with something in most of its tables: a bundle, concepts with chunks, vectors
// and words, a token and its audit row. It answers the pool, the store and the bundle.
func seeded(t *testing.T) (*testdb.PG, *sql.DB, *Store, *store.Bundle) {
	t.Helper()
	p := testdb.NewPG(t)
	db := p.DB(t)
	withExtensions(t, db)
	s, err := NewDim(t.Context(), db, uint(about.Width))
	require.NoError(t, err)
	b, err := s.UpsertBundle(t.Context(), "notes", "Notes", "", "1", nil)
	require.NoError(t, err)
	for i := range 12 {
		r := withChunk(t, s, b, fmt.Sprintf("notes/server-%02d.md", i),
			fmt.Sprintf("## Сервер %d\n\nРезервное копирование сервера: ошибка %d.", i, i), fmt.Sprintf("hash-%02d", i))
		if i%3 == 0 {
			// A vector of three numbers, made by the model the manifest names.
			n, err := s.SetChunkEmbeddings(t.Context(), r.ID, r.Version, about.Model, []int{0}, [][]float32{{1, float32(i), 0.5}})
			require.NoError(t, err)
			require.Equal(t, 1, n)
		}
	}
	_, err = s.CreateToken(t.Context(), "reader", "hash-of-reader", "mem_reade", []string{"read"}, nil,
		&store.AuditRow{Actor: "cli:token", Action: "token.create"})
	require.NoError(t, err)
	return p, db, s, b
}

// withChunk stores a concept of one chunk — its heading and text are what the word search reads — and answers it.
func withChunk(t *testing.T, s *Store, b *store.Bundle, path, content, hash string) store.UpsertConceptResult {
	t.Helper()
	c, err := s.UpsertConceptIn(t.Context(), &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable",
		Content: content, ContentHash: hash}, b, "editor", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "Сервер", Text: content}}})
	require.NoError(t, err)
	return c
}

// emptyWithExtensions is a database of the test's own made from nothing, with the two extensions made in it and
// nothing else — no ledger's table, which the stand's template carries: what a restore is pointed at.
func emptyWithExtensions(t *testing.T) *testdb.PG {
	t.Helper()
	p := testdb.BarePG(t)
	withExtensions(t, p.DB(t))
	return p
}

// home is the database as the configuration's home one.
func home(p *testdb.PG) Source { return Source{Name: HomeName, URL: p.URL} }

// withExtensions makes, in the test's database, the two the schema needs: a database of testdb carries neither.
func withExtensions(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, extension := range []string{VectorExt, TextSearchExt} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			t.Fatalf("the extension %s: %v", extension, err)
		}
	}
}

// The round trip. A backup holds every row of every table — vectors and words among them, as the bytes of a second
// copy show — and a restore puts them into an empty database: the counts equal, the sequences stand where they
// stood, the word search answers the same, the next open finds a database of this capsa, and one audit row says so.
func TestBackupRestoresIntoAnEmptyDatabase(t *testing.T) {
	from, db, s, b := seeded(t)
	path, m := backupOf(t, Source{Name: HomeName, URL: from.URL})
	d := m.Databases[0]
	require.Len(t, m.Databases, 1)
	assert.Equal(t, Build{Version: "test", Commit: "0000000"}, m.Capsa)
	assert.Equal(t, about.Model, m.EmbeddingsModel)
	assert.Equal(t, 3, m.EmbeddingsWidth)
	assert.Contains(t, d.Extensions, VectorExt)
	assert.Contains(t, d.Extensions, TextSearchExt)
	assert.NotEmpty(t, d.Sequences, "the identity counters are carried")
	assert.Equal(t, HomeName, d.Name)
	var total int64
	for _, tb := range d.Tables {
		total += tb.Rows
	}
	assert.Equal(t, total, m.Rows)
	assert.Regexp(t, `^[0-9a-f]{64}$`, m.SHA256)

	to := emptyWithExtensions(t)
	target := to.DB(t)
	got, err := restoreOf(t, path, home(to))
	require.NoError(t, err)
	assert.Equal(t, m, got, "the manifest answers, as the archive's")

	// Every table as many rows, save the audit log: the restore's own row is the one after.
	for name, n := range countsOf(t, db, &d) {
		want := n
		if name == "audit_log" {
			want++
		}
		assert.Equal(t, want, countsOf(t, target, &d)[name], name)
	}
	assert.Equal(t, sequenceStates(t, db, &d), sequenceStates(t, target, &d), "the counters stand where they stood")
	assert.Equal(t, ledger(t, db), ledger(t, target), "the ledger is as it was")

	// The words find the same, in the same order. The score is not compared: BM25's is made over the index's own
	// statistics, which a rebuilt index — a restore's, a REINDEX's — makes anew.
	restored, err := New(t.Context(), target)
	require.NoError(t, err)
	before, after := wordHits(t, s, b.ID, "сервер", 5), wordHits(t, restored, b.ID, "сервер", 5)
	require.Len(t, before, 5)
	require.Len(t, after, 5)
	for i := range before {
		assert.Equal(t, before[i].Path, after[i].Path)
		assert.Equal(t, before[i].Text, after[i].Text)
		assert.Positive(t, after[i].Score)
	}

	// The bytes of every table of the restored database are those of the first: vectors, hashes and logs with them.
	second, _ := backupOf(t, Source{Name: HomeName, URL: to.URL})
	a, err := ReadArchive(mustOpen(t, path))
	require.NoError(t, err)
	again, err := ReadArchive(mustOpen(t, second))
	require.NoError(t, err)
	for i, tb := range d.Tables {
		was, now := tableBytesOf(t, path, a, 0, i), tableBytesOf(t, second, again, 0, i)
		if tb.Name == "audit_log" {
			assert.Equal(t, bytes.TrimSuffix(was, []byte(copyTrailer)), bytes.TrimSuffix(now, []byte(copyTrailer))[:len(was)-2],
				"the audit log, with one row after")
			assert.Greater(t, len(now), len(was))
			continue
		}
		assert.Equal(t, was, now, tb.Name)
	}

	// The row the restore left: its action, the command as its actor, the digest and the counts — and no text.
	var action, actor, data string
	require.NoError(t, target.QueryRowContext(t.Context(),
		`SELECT action, data->>'actor', data->>'detail' FROM audit_log ORDER BY seq DESC LIMIT 1`).Scan(&action, &actor, &data))
	assert.Equal(t, restoreAction, action)
	assert.Equal(t, restoreActor, actor)
	assert.JSONEq(t, fmt.Sprintf(`{"sha256":%q,"rows":%d,"tables":%d}`, m.SHA256, total, len(d.Tables)), data)

	// A write after the restore continues the counters: the restored database's next id is the source's next id.
	one := storedWithLinks(t, restored, b, "notes/after.md", "## После\n\nСервер восстановлен.", "hash-after")
	two := storedWithLinks(t, s, b, "notes/before.md", "## До\n\nСервер как был.", "hash-before")
	assert.Equal(t, two.ID, one.ID)
	assert.Greater(t, one.ID, int64(12), "and neither starts over")
}

func mustOpen(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	return file
}

// A database that is not empty is refused with nothing written; so is a file that is not the archive it says it is.
// Each case has a database of its own: the first fills its own with the schema.
func TestRestoreRefuses(t *testing.T) {
	from, _, _, _ := seeded(t)
	path, m := backupOf(t, Source{Name: HomeName, URL: from.URL})

	t.Run("a database that holds a table", func(t *testing.T) {
		live := home(emptyWithExtensions(t))
		db, err := Open(live.URL)
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		_, err = New(t.Context(), db)
		require.NoError(t, err)
		was := countsOf(t, db, &m.Databases[0])
		_, err = restoreOf(t, path, live)
		require.ErrorIs(t, err, ErrNotEmpty)
		assert.Contains(t, err.Error(), HomeName)
		assert.Equal(t, was, countsOf(t, db, &m.Databases[0]), "nothing changed")
	})

	t.Run("a byte changed", func(t *testing.T) {
		live := home(emptyWithExtensions(t))
		damaged := rewrite(t, path, func(b []byte) []byte { b[len(b)-1] ^= 0xff; return b })
		_, err := restoreOf(t, damaged, live)
		require.ErrorIs(t, err, ErrDamaged)
		assert.Contains(t, err.Error(), "digest")
		untouched(t, live)
	})

	t.Run("cut short", func(t *testing.T) {
		live := home(emptyWithExtensions(t))
		cut := rewrite(t, path, func(b []byte) []byte { return b[:len(b)/3] })
		_, err := restoreOf(t, cut, live)
		require.ErrorIs(t, err, ErrDamaged)
		assert.Contains(t, err.Error(), "cut short")
		untouched(t, live)
	})

	t.Run("cut in the manifest", func(t *testing.T) {
		live := home(emptyWithExtensions(t))
		cut := rewrite(t, path, func(b []byte) []byte { return b[:40] })
		_, err := restoreOf(t, cut, live)
		require.ErrorIs(t, err, ErrDamaged)
		assert.Contains(t, err.Error(), "manifest")
		untouched(t, live)
	})

	t.Run("another file", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "notes.bak")
		require.NoError(t, os.WriteFile(other, []byte("PGDMP, not a backup of capsa"), 0o600))
		_, err := restoreOf(t, other, home(emptyWithExtensions(t)))
		require.ErrorIs(t, err, ErrNotArchive)
	})

	t.Run("a database the configuration does not name", func(t *testing.T) {
		live := home(emptyWithExtensions(t))
		_, err := restoreOf(t, path, Source{Name: "notes", URL: live.URL})
		require.Error(t, err)
		assert.Contains(t, err.Error(), HomeName)
		untouched(t, live)
	})
}

// untouched: the database holds no table of the schema.
func untouched(t *testing.T, target Source) {
	t.Helper()
	db, err := Open(target.URL)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	assert.False(t, hasTable(t, db, ledgerTable))
}

// rewrite copies the archive to another file with its bytes as change answers them: changed, or fewer.
func rewrite(t *testing.T, path string, change func([]byte) []byte) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	out := filepath.Join(t.TempDir(), "capsa.bak")
	require.NoError(t, os.WriteFile(out, change(b), 0o600))
	return out
}

// What makes the schema of an archive's database: the files its ledger holds, ascending. A newer capsa's ledger, a
// changed file and a file this capsa does not carry are refused by name.
func TestHeldMigrations(t *testing.T) {
	known, err := Load(mustSchema(t))
	require.NoError(t, err)
	last := known[len(known)-1].Version
	row := func(i int) LedgerRow {
		return LedgerRow{Version: known[i].Version, Name: known[i].Name, Checksum: known[i].Checksum}
	}
	rows := func(n int) []LedgerRow {
		out := make([]LedgerRow, 0, n)
		for i := range n {
			out = append(out, row(i))
		}
		return out
	}

	held, err := heldMigrations(&DatabaseBackup{Ledger: rows(len(known))}, known)
	require.NoError(t, err)
	assert.Equal(t, known, held, "the whole ledger: every file, ascending")

	held, err = heldMigrations(&DatabaseBackup{Ledger: rows(len(known) - 2)}, known)
	require.NoError(t, err)
	assert.Equal(t, known[:len(known)-2], held, "an older ledger: its files alone, and the next start moves it forward")

	ahead := &LedgerAheadError{}
	_, err = heldMigrations(&DatabaseBackup{Ledger: append(rows(len(known)), LedgerRow{Version: last + 1, Name: "new", Checksum: "c"})}, known)
	require.ErrorAs(t, err, &ahead)
	assert.Equal(t, last+1, ahead.Applied)
	assert.Equal(t, last, ahead.Known)

	changed := &MigrationChangedError{}
	_, err = heldMigrations(&DatabaseBackup{Ledger: []LedgerRow{{Version: known[0].Version, Name: known[0].Name, Checksum: "another"}}}, known)
	require.ErrorAs(t, err, &changed)
	assert.Equal(t, known[0].Version, changed.Version)

	// A number this capsa skips: no file of its own, below its last.
	gap := versionGap(known)
	foreign := append([]LedgerRow{}, rows(3)...)
	foreign = append(foreign, LedgerRow{Version: gap, Name: "another_family", Checksum: "c"})
	_, err = heldMigrations(&DatabaseBackup{Ledger: foreign}, known)
	require.Error(t, err)
	assert.Contains(t, err.Error(), fmt.Sprintf("version %d (", gap), "named by its version")
}

// A backup of an older capsa — its ledger stops before this capsa's last files — restores as it stood: the schema
// is made from the files its ledger holds, and the next open applies the rest.
func TestRestoreOfAnOlderLedger(t *testing.T) {
	fsys := mustSchema(t)
	all, err := Load(fsys)
	require.NoError(t, err)
	// The older capsa stops before the last file that makes a table: the open then applies one that makes a table,
	// however many files after it add a column alone.
	cut := len(all) - 1
	for cut > 0 && len(tableNames(createTable, all[cut].sql)) == 0 {
		cut--
	}
	older := fstest.MapFS{}
	kept := make([]Migration, 0, cut)
	for _, m := range all[:cut] {
		f, err := fsys.Open(fmt.Sprintf("%04d_%s.sql", m.Version, m.Name))
		require.NoError(t, err)
		body, err := io.ReadAll(f)
		require.NoError(t, err)
		require.NoError(t, f.Close())
		older[fmt.Sprintf("%04d_%s.sql", m.Version, m.Name)] = &fstest.MapFile{Data: body}
		kept = append(kept, m)
	}
	lastKept := kept[len(kept)-1]

	// A database as that capsa left it: its ledger alone — none of today's files — with a bundle and a concept,
	// written as the older schema takes them: a write of today names what a later file adds to a bundle and to a
	// chunk. No store is opened on it: New would bring the ledger to today's.
	old := testdb.BarePG(t)
	oldDB := old.DB(t)
	withExtensions(t, oldDB)
	require.NoError(t, Apply(t.Context(), oldDB, older))
	b := store.DraftBundle("notes", "Notes", "", "1", nil)
	raw, err := dataOf(b).raw()
	require.NoError(t, err)
	_, err = oldDB.ExecContext(t.Context(), `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		VALUES ($1, $2, $3::jsonb, now(), now())`, b.ID, b.Slug, raw)
	require.NoError(t, err)
	var concept int64
	require.NoError(t, oldDB.QueryRowContext(t.Context(), `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		VALUES ($1, 'notes/one.md', 'notes/notes/one.md', 'Note', 'stable', 1, 'hash-one', '{}', now(), now()) RETURNING id`, b.ID).Scan(&concept))
	_, err = oldDB.ExecContext(t.Context(), `INSERT INTO chunks (concept_id, ord, text, pending, queued, data) VALUES ($1, 0, $2, true, '', '{}')`,
		concept, "## Один\n\nСервер.")
	require.NoError(t, err)

	path, m := backupOf(t, Source{Name: HomeName, URL: old.URL})
	d := m.Databases[0]
	assert.Len(t, d.Ledger, len(kept))
	assert.Equal(t, lastKept.Version, d.Ledger[len(d.Ledger)-1].Version)

	to := emptyWithExtensions(t)
	target := to.DB(t)
	_, err = restoreOf(t, path, home(to))
	require.NoError(t, err)
	var carried int
	require.NoError(t, target.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind = 'r'`).Scan(&carried))
	assert.Equal(t, len(d.Tables), carried, "the schema is as the older ledger made it: its tables, and no more")
	for name, n := range countsOf(t, oldDB, &d) {
		want := n
		if name == "audit_log" {
			want++
		}
		assert.Equal(t, want, countsOf(t, target, &d)[name], name)
	}

	// The next open moves the ledger forward, as it does for any database.
	_, err = New(t.Context(), target)
	require.NoError(t, err)
	got := ledger(t, target)
	versions := make([]int, 0, len(got))
	for _, row := range got {
		versions = append(versions, row.version)
	}
	want := make([]int, 0, len(all))
	for _, m := range all {
		want = append(want, m.Version)
	}
	assert.Equal(t, want, versions)
	// The tables the open made: those of the last file IT APPLIED that makes one — never «the last file»: a later
	// migration may add a column alone.
	var made []string
	for i := len(all) - 1; i >= 0 && len(made) == 0; i-- {
		if all[i].Version > lastKept.Version {
			made = tableNames(createTable, all[i].sql)
		}
	}
	require.NotEmpty(t, made, "a file the open applied makes a table, and the open made it")
	assert.True(t, hasTable(t, target, made[0]))
	var concepts int64
	i := slices.IndexFunc(d.Tables, func(tb TableCount) bool { return tb.Name == "concepts" })
	require.NoError(t, target.QueryRowContext(t.Context(), `SELECT count(*) FROM concepts`).Scan(&concepts))
	assert.Equal(t, d.Tables[i].Rows, concepts, "the data stayed")
}

// versionGap is a number below the last migration this capsa carries that no file has: a row of it in a ledger
// is another's, and no schema can be made from it.
func versionGap(known []Migration) int {
	gap := known[0].Version
	for _, m := range known {
		if m.Version > gap {
			break
		}
		gap = m.Version + 1
	}
	return gap
}

// appliedOf is a ledger of the first n files this capsa carries, as the table of the ledger holds their rows.
func appliedOf(known []Migration, n int) []appliedRow {
	out := make([]appliedRow, 0, n)
	for _, m := range known[:n] {
		out = append(out, appliedRow{version: m.Version, name: m.Name, checksum: m.Checksum})
	}
	return out
}

// ledgerOf is what a backup writes of a ledger into its manifest.
func ledgerOf(applied []appliedRow) []LedgerRow {
	out := make([]LedgerRow, 0, len(applied))
	for _, row := range applied {
		out = append(out, LedgerRow{Version: row.version, Name: row.name, Checksum: row.checksum})
	}
	return out
}

// ledgerHolds, the catalog against the ledger: every table the ledger's files make is carried, and nothing else is —
// schema_migrations aside. A ledger a restore could not replay is refused as a restore refuses it: both read it by
// the one function.
func TestLedgerHolds(t *testing.T) {
	known, err := Load(mustSchema(t))
	require.NoError(t, err)
	made := []string{ledgerTable}
	for _, m := range known {
		for _, name := range tableNames(createTable, m.sql) {
			require.NotContains(t, made, name, "a table is made by one file")
			made = append(made, name)
		}
	}
	older := len(known) - 2
	theirTables := make([]string, 1, len(made))
	theirTables[0] = ledgerTable
	for _, m := range known[:older] {
		theirTables = append(theirTables, tableNames(createTable, m.sql)...)
	}

	assert.NoError(t, ledgerHolds(appliedOf(known, len(known)), known, made))
	assert.NoError(t, ledgerHolds(appliedOf(known, older), known, theirTables), "an older ledger, its tables alone")

	missing := slices.Delete(slices.Clone(made), 1, 2)
	err = ledgerHolds(appliedOf(known, len(known)), known, missing)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the schema's table "+made[1]+" is not in the database")

	err = ledgerHolds(appliedOf(known, len(known)), known, append(slices.Clone(made), "scratch"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the table scratch, which no migration of its ledger makes")

	last := known[len(known)-1]
	ahead, changed, gap := &LedgerAheadError{}, &MigrationChangedError{}, versionGap(known)
	variants := []struct {
		name    string
		ledger  []appliedRow
		refused string
	}{
		{"a newer capsa's", append(appliedOf(known, len(known)), appliedRow{version: last.Version + 1, name: "new", checksum: "c"}),
			fmt.Sprintf("version %d where this capsa carries version %d", last.Version+1, last.Version)},
		{"a changed file", []appliedRow{{version: known[0].Version, name: known[0].Name, checksum: "another"}},
			fmt.Sprintf("%04d_%s is not the file this capsa carries", known[0].Version, known[0].Name)},
		{"a row in a version gap", append(appliedOf(known, 3), appliedRow{version: gap, name: "another_family", checksum: "c"}),
			fmt.Sprintf("version %d (another_family)", gap)},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			err := ledgerHolds(v.ledger, known, made)
			require.Error(t, err)
			assert.Contains(t, err.Error(), v.refused)
			_, err = heldMigrations(&DatabaseBackup{Ledger: ledgerOf(v.ledger)}, known)
			require.Error(t, err, "a restore refuses the same ledger")
			assert.Contains(t, err.Error(), v.refused)
		})
	}
	assert.ErrorAs(t, ledgerHolds(variants[0].ledger, known, made), &ahead)
	assert.ErrorAs(t, ledgerHolds(variants[1].ledger, known, made), &changed)
}

// A backup publishes only what a restore takes. A ledger a restore could not replay, and a table of the schema no
// migration of the ledger makes, end the backup before anything is written, naming the migration or the table.
// Each case has a database of its own, which backs up as it stood.
func TestBackupRefusesWhatARestoreWould(t *testing.T) {
	known, err := Load(mustSchema(t))
	require.NoError(t, err)
	first, last, gap := known[0], known[len(known)-1], versionGap(known)
	row := func(version int, name string) string {
		return fmt.Sprintf(`INSERT INTO schema_migrations (version, name, checksum) VALUES (%d, '%s', 'c')`, version, name)
	}
	cases := []struct{ name, change, refused string }{
		{"a row in a version gap", row(gap, "another_family"), fmt.Sprintf("version %d (another_family)", gap)},
		{"a changed checksum", fmt.Sprintf(`UPDATE schema_migrations SET checksum = 'another' WHERE version = %d`, first.Version),
			fmt.Sprintf("%04d_%s is not the file this capsa carries", first.Version, first.Name)},
		{"a newer capsa's ledger", row(last.Version+1, "new"),
			fmt.Sprintf("version %d where this capsa carries version %d", last.Version+1, last.Version)},
		{"a table of another hand", `CREATE TABLE scratch (id integer)`, "the table scratch, which no migration of its ledger makes"},
		{"a table a migration makes, missing", `DROP TABLE meta`, "the schema's table meta is not in the database"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := testdb.NewPG(t)
			db := p.DB(t)
			withExtensions(t, db)
			_, err := NewDim(t.Context(), db, uint(about.Width))
			require.NoError(t, err)
			backupOf(t, home(p))

			_, err = db.ExecContext(t.Context(), tc.change)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "capsa.bak")
			file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
			require.NoError(t, err)
			defer func() { _ = file.Close() }()
			_, err = Backup(t.Context(), file, about, []Source{home(p)})
			require.Error(t, err)
			assert.Contains(t, err.Error(), HomeName)
			assert.Contains(t, err.Error(), tc.refused)
			info, err := file.Stat()
			require.NoError(t, err)
			assert.Zero(t, info.Size(), "nothing was written")
		})
	}
}

func mustSchema(t *testing.T) fs.FS {
	t.Helper()
	fsys, err := Schema()
	require.NoError(t, err)
	return fsys
}
