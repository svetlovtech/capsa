package postgres

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// A base in a database of its own, as capsa makes one: the database from a template, the registry's row in the home
// naming it, the base's own row in it and n concepts. The store is the base's; the name is its database's. The database is dropped whatever the test ends with.
func ownBase(t *testing.T, p *testdb.PG, home *Store, template, slug string, n int) (own *Store, database string) {
	t.Helper()
	ctx := t.Context()
	b := store.DraftBundle(slug, slug, "", "1", nil)
	b.Database = store.DatabaseName(b.ID, b.Slug)
	require.NoError(t, home.CreateDatabase(ctx, b.Database, template))
	t.Cleanup(func() { _ = home.DropDatabase(context.Background(), b.Database) })
	db, err := Open(mustInDatabase(t, p.URL, b.Database))
	require.NoError(t, err)
	own, err = NewDim(ctx, db, uint(about.Width))
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })
	row, err := home.StoreBundle(ctx, b, nil)
	require.NoError(t, err)
	inOwn := *row
	inOwn.Database = ""
	stored, err := own.StoreBundle(ctx, &inOwn, nil)
	require.NoError(t, err)
	for i := range n {
		withChunk(t, own, stored, fmt.Sprintf("%s/note-%02d.md", slug, i),
			fmt.Sprintf("## Note %d\n\nThe text of the base %s, number %d.", i, slug, i), fmt.Sprintf("hash-%s-%02d", slug, i))
	}
	return own, b.Database
}

// templateOf leaves a template as an administrator does: from template0, with the two extensions. It is dropped
// whatever the test ends with.
func templateOf(t *testing.T, p *testdb.PG, db *sql.DB, name string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `CREATE DATABASE "`+name+`" TEMPLATE template0`)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`) })
	require.NoError(t, CreateExtensions(t.Context(), mustInDatabase(t, p.URL, name)))
}

// newArchive is the file a backup is written to.
func newArchive(t *testing.T) *os.File {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(t.TempDir(), "capsa.bak"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	return file
}

// sizeOf is the bytes a file holds.
func sizeOf(t *testing.T, file *os.File) int64 {
	t.Helper()
	fi, err := file.Stat()
	require.NoError(t, err)
	return fi.Size()
}

// manifestBody is the manifest's own bytes in an archive: what a reader reads first.
func manifestBody(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	head := len(archiveMagic) + lenBytes
	n := binary.BigEndian.Uint64(b[len(archiveMagic):head])
	return b[head : head+int(n)]
}

// rowsOfATable is the rows the manifest gives a table of a database.
func rowsOfATable(t *testing.T, d *DatabaseBackup, table string) int64 {
	t.Helper()
	i := slices.IndexFunc(d.Tables, func(tb TableCount) bool { return tb.Name == table })
	require.GreaterOrEqual(t, i, 0, "the manifest of %s names %s", d.Name, table)
	return d.Tables[i].Rows
}

// The registry decides what stands outside the configuration: two bases in databases of their own and one in the
// home. The archive names three databases — the two marked `base`, after the home, in the registry's order — and its
// rows are the sum of every table's. The archive reads back whole.
func TestABackupHoldsEveryBaseInADatabaseOfItsOwn(t *testing.T) {
	p, _, s, _ := seeded(t)
	const template = "capsa_tpl_backup_bases"
	templateOf(t, p, p.DB(t), template)
	_, alpha := ownBase(t, p, s, template, "alpha", 3)
	_, beta := ownBase(t, p, s, template, "beta", 2)

	file := newArchive(t)
	m, err := Backup(t.Context(), file, about, []Source{home(p)})
	require.NoError(t, err)
	require.NoError(t, file.Close())

	require.Len(t, m.Databases, 3)
	assert.Equal(t, []string{HomeName, alpha, beta}, namesOf(m.Databases), "the home first, then the bases in the registry's order")
	assert.Equal(t, []bool{false, true, true}, []bool{m.Databases[0].Base, m.Databases[1].Base, m.Databases[2].Base})
	assert.Equal(t, int64(3), rowsOfATable(t, &m.Databases[0], "bundles"), "the registry names the three bases in the home")
	assert.Equal(t, int64(1), rowsOfATable(t, &m.Databases[1], "bundles"), "a base's own row stands in its database alone")
	assert.Equal(t, int64(3), rowsOfATable(t, &m.Databases[1], "concepts"))
	assert.Equal(t, int64(2), rowsOfATable(t, &m.Databases[2], "concepts"))
	var sum int64
	for _, d := range m.Databases {
		for _, tb := range d.Tables {
			sum += tb.Rows
		}
	}
	assert.Equal(t, sum, m.Rows)
	assert.Contains(t, string(manifestBody(t, file.Name())), `"name":"`+alpha+`","postgresql":`)

	read, err := os.Open(file.Name())
	require.NoError(t, err)
	a, err := ReadArchive(read)
	require.NoError(t, err)
	assert.Equal(t, m, a.Manifest)
}

// An installation with no base outside the home gives the archive it gave before the key `base` stood: the
// manifest's bytes carry no such key, and they are the manifest as this capsa writes it.
func TestABackupOfAHomeAloneCarriesNoKeyBase(t *testing.T) {
	p, _, _, _ := seeded(t)
	file := newArchive(t)
	m, err := Backup(t.Context(), file, about, []Source{home(p)})
	require.NoError(t, err)
	require.NoError(t, file.Close())

	require.Len(t, m.Databases, 1)
	body := manifestBody(t, file.Name())
	assert.NotContains(t, string(body), `"base":`)
	written, err := json.Marshal(m)
	require.NoError(t, err)
	assert.Equal(t, written, body)
}

// A base whose row names a database the server does not have, and one whose database has the name the configuration
// gives another database: the backup ends naming the base — never the address — and the file is left empty.
func TestABackupRefusesABaseItCannotHold(t *testing.T) {
	const template = "capsa_tpl_backup_refuses"
	t.Run("a database gone under its row", func(t *testing.T) {
		p, _, s, _ := seeded(t)
		templateOf(t, p, p.DB(t), template)
		own, alpha := ownBase(t, p, s, template, "alpha", 1)
		require.NoError(t, own.Close())
		require.NoError(t, s.DropDatabase(t.Context(), alpha))

		file := newArchive(t)
		_, err := Backup(t.Context(), file, about, []Source{home(p)})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "the base alpha")
		assert.Contains(t, err.Error(), alpha)
		assert.NotContains(t, err.Error(), p.URL, "no address is in the error")
		assert.Zero(t, sizeOf(t, file), "nothing is written")
	})
	t.Run("a name the configuration gives a base's database", func(t *testing.T) {
		p, _, s, _ := seeded(t)
		templateOf(t, p, p.DB(t), template)
		_, alpha := ownBase(t, p, s, template, "alpha", 1)

		file := newArchive(t)
		_, err := Backup(t.Context(), file, about, []Source{home(p), {Name: alpha, URL: p.URL}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "the base alpha")
		assert.Zero(t, sizeOf(t, file), "nothing is written")
	})
}

// The key of a manifest's entry stands last, and only a base's entry carries it. A reader made before the key — the
// same entry without the field — ignores it: the decoder refuses no key it is not given. The column the registry is
// read through is the migration the backup asks the ledger for.
func TestTheKeyBaseOfAManifestEntry(t *testing.T) {
	own, err := json.Marshal(DatabaseBackup{Name: "b_x", Base: true})
	require.NoError(t, err)
	assert.Equal(t, `{"name":"b_x","postgresql":"","extensions":null,"ledger":null,"tables":null,"base":true}`, string(own))
	none, err := json.Marshal(DatabaseBackup{Name: HomeName})
	require.NoError(t, err)
	assert.Equal(t, `{"name":"home","postgresql":"","extensions":null,"ledger":null,"tables":null}`, string(none))

	var older struct {
		Databases []struct {
			Name string `json:"name"`
		} `json:"databases"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"format":1,"databases":[{"name":"b_x","base":true,"sequences":[]}],"rows":0}`), &older))
	require.Len(t, older.Databases, 1)
	assert.Equal(t, "b_x", older.Databases[0].Name)

	known, err := Load(mustSchema(t))
	require.NoError(t, err)
	i := slices.IndexFunc(known, func(m Migration) bool { return m.Version == baseDatabaseVersion })
	require.GreaterOrEqual(t, i, 0)
	assert.Equal(t, "base_database", known[i].Name)
	assert.False(t, hasBaseColumn(nil))
	assert.False(t, hasBaseColumn([]LedgerRow{{Version: baseDatabaseVersion - 1}}))
	assert.True(t, hasBaseColumn(ledgerOf(appliedOf(known, len(known)))))
}
