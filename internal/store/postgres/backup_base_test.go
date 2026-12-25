package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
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

// manifestBody is the manifest's own bytes in an archive: what a reader reads first — the head's region without
// the spaces that end it. A JSON document never ends in a space.
func manifestBody(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	head := len(archiveMagic) + lenBytes
	n := binary.BigEndian.Uint64(b[len(archiveMagic):head])
	return bytes.TrimRight(b[head:head+int(n)], " ")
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

// archiveWithBases is an archive of an installation with two bases in databases of their own, and nothing of them
// left on the server: the template and the two databases are dropped once the archive stands, so a restore finds
// the names free. It answers the archive's path, its manifest and the two names.
func archiveWithBases(t *testing.T) (path string, m Manifest, names []string) {
	t.Helper()
	p, _, s, _ := seeded(t)
	const template = "capsa_tpl_backup_archived"
	templateOf(t, p, p.DB(t), template)
	alpha, alphaDB := ownBase(t, p, s, template, "alpha", 3)
	beta, betaDB := ownBase(t, p, s, template, "beta", 2)
	file := newArchive(t)
	m, err := Backup(t.Context(), file, about, []Source{home(p)})
	require.NoError(t, err)
	require.NoError(t, file.Close())
	for _, pair := range [][2]any{{alpha, alphaDB}, {beta, betaDB}} {
		require.NoError(t, pair[0].(*Store).Close())
		require.NoError(t, s.DropDatabase(t.Context(), pair[1].(string)))
	}
	require.NoError(t, s.DropDatabase(t.Context(), template))
	return file.Name(), m, []string{alphaDB, betaDB}
}

// emptyAround makes, on the live home's server under the names given, a database that stands as a restore finds a
// fresh installation's: empty, with the two extensions. They are dropped whatever the test ends with.
func emptyAround(t *testing.T, live Source, names ...string) {
	t.Helper()
	db, err := Open(live.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, name := range names {
		_, err := db.ExecContext(t.Context(), `CREATE DATABASE "`+name+`" TEMPLATE template0`)
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`) })
		require.NoError(t, CreateExtensions(t.Context(), mustInDatabase(t, live.URL, name)))
	}
}

// everyTableWhereTheArchiveHadIt reads each database of a restored archive — the home, and each base's on the
// home's server — and holds its tables, its one audit row of the restore and the registry against the manifest.
func everyTableWhereTheArchiveHadIt(t *testing.T, live Source, m *Manifest) {
	t.Helper()
	for i, d := range m.Databases {
		src := Source{Name: d.Name, URL: live.URL}
		if d.Base {
			src.URL = mustInDatabase(t, live.URL, d.Name)
		}
		db, err := Open(src.URL)
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		want := make(map[string]int64, len(d.Tables))
		for _, tb := range d.Tables {
			want[tb.Name] = tb.Rows
		}
		got := countsOf(t, db, &m.Databases[i])
		delete(want, "audit_log")
		delete(got, "audit_log")
		assert.Equal(t, want, got, "%s: every table where the archive had it", d.Name)
		var rows int64
		require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_log WHERE action = 'backup.restore'`).Scan(&rows))
		assert.Equal(t, int64(1), rows, "%s: one audit row of the restore", d.Name)
		if !d.Base {
			require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM bundles WHERE database IS not NULL`).Scan(&rows))
			assert.Equal(t, int64(2), rows, "the registry of the home names the two bases")
		}
	}
}

// A base's database that stands — on the home's server, under the archive's name, empty with the two extensions —
// is a target as the home is: the home is loaded first and each base after it, and every table stands where the
// archive had it.
func TestARestoreBringsEveryBaseBackWhereTheArchiveHadIt(t *testing.T) {
	path, m, names := archiveWithBases(t)
	live := home(emptyWithExtensions(t))
	emptyAround(t, live, names...)

	restored, err := restoreOfOpt(t, path, RestoreOptions{PerBase: true}, live)
	require.NoError(t, err)
	assert.Equal(t, m, restored)
	everyTableWhereTheArchiveHadIt(t, live, &m)
}

// A fresh installation — an empty home with the two extensions and no base's database — and a template at the head:
// the restore makes each base's database from it, empty with the two extensions, before anything is loaded, and
// leaves the template as it stood.
func TestARestoreMakesABaseDatabaseTheServerLacks(t *testing.T) {
	path, m, names := archiveWithBases(t)
	livePG := emptyWithExtensions(t)
	live := home(livePG)
	templateAtHead(t, livePG, live, store.TemplateDatabase)
	for _, name := range names {
		t.Cleanup(func() {
			_, _ = livePG.DB(t).ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		})
	}

	restored, err := restoreOfOpt(t, path, RestoreOptions{PerBase: true}, live)
	require.NoError(t, err)
	assert.Equal(t, m, restored)
	everyTableWhereTheArchiveHadIt(t, live, &m)
	for _, name := range names {
		stands, err := hasDatabase(t.Context(), livePG.DB(t), name)
		require.NoError(t, err)
		assert.True(t, stands, "%s was made", name)
	}
}

// templateAtHead leaves a template as a start does: made from template0 with the two extensions, and brought to
// the head of the migrations by one open. It is dropped whatever the test ends with.
func templateAtHead(t *testing.T, p *testdb.PG, home Source, name string) {
	t.Helper()
	templateOf(t, p, p.DB(t), name)
	db, err := Open(mustInDatabase(t, home.URL, name))
	require.NoError(t, err)
	st, err := NewDim(t.Context(), db, uint(about.Width))
	require.NoError(t, err)
	require.NoError(t, st.Close())
}

// A role that may not make a database: the restore is refused with what is missing and the statement an
// administrator runs, before anything is written — no database is made, and the home holds no table.
func TestARestoreRefusesToMakeWhatTheRoleMayNot(t *testing.T) {
	const role = "pgdb_restore_limited"
	path, _, names := archiveWithBases(t)
	livePG := emptyWithExtensions(t)
	live := home(livePG)
	templateAtHead(t, livePG, live, store.TemplateDatabase)
	db := livePG.DB(t)
	_, err := db.ExecContext(t.Context(), `CREATE ROLE "`+role+`" LOGIN NOSUPERUSER NOCREATEDB`)
	require.NoError(t, err)
	t.Cleanup(func() { dropRole(t, db, role) })

	_, err = restoreOfOpt(t, path, RestoreOptions{PerBase: true}, Source{Name: HomeName, URL: asRole(t, live.URL, role)})
	require.ErrorIs(t, err, ErrNoCreatedB)
	assert.Contains(t, err.Error(), "ALTER ROLE "+role+" CREATEDB")
	stands, err := hasDatabase(t.Context(), db, names[0])
	require.NoError(t, err)
	assert.False(t, stands, "nothing was made")
	untouched(t, live)
}

// A fresh installation with no template, and the role a superuser's: the restore stands the template as a start
// does — from template0, the two extensions, brought to the head by one open — before it makes a base's database
// of it. The template is left at the head with both extensions, so a base made after the restore stands.
func TestARestoreStandsAMissingTemplate(t *testing.T) {
	path, m, names := archiveWithBases(t)
	livePG := emptyWithExtensions(t)
	live := home(livePG)
	t.Cleanup(func() {
		_, _ = livePG.DB(t).ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.TemplateDatabase+`" WITH (FORCE)`)
	})

	restored, err := restoreOfOpt(t, path, RestoreOptions{PerBase: true, Width: uint(about.Width)}, live)
	require.NoError(t, err)
	assert.Equal(t, m, restored)
	everyTableWhereTheArchiveHadIt(t, live, &m)

	template, err := Open(mustInDatabase(t, live.URL, store.TemplateDatabase))
	require.NoError(t, err)
	require.NoError(t, Require(t.Context(), template), "both extensions")
	var rows int
	require.NoError(t, template.QueryRowContext(t.Context(), `SELECT count(*) FROM schema_migrations`).Scan(&rows))
	assert.Equal(t, len(m.Databases[0].Ledger), rows, "the template is at the head, as the home it was restored with")
	// No session holds the template when a copy is made of it: the server refuses one.
	require.NoError(t, template.Close())

	// A base made after the restore, as capsa makes one: a copy of the template, opened as every base is.
	const after = "capsa_after_restore"
	require.NoError(t, createDatabase(t.Context(), livePG.DB(t), after, store.TemplateDatabase))
	t.Cleanup(func() { _ = dropDatabase(context.Background(), livePG.DB(t), after) })
	made, err := NewDim(t.Context(), mustOpenDB(t, mustInDatabase(t, live.URL, after)), uint(about.Width))
	require.NoError(t, err)
	t.Cleanup(func() { _ = made.Close() })
	_, err = made.StoreBundle(t.Context(), store.DraftBundle("after", "after", "", "1", nil), nil)
	require.NoError(t, err)
	assert.NotContains(t, names, after)
}

// A role with CREATEDB and no superuser's right, as capsa serves as where an administrator handed the template
// over — it is the role's, and the role brought it to the head —: the restore stands as the superuser's does, the
// home's schema made by the role in a home the administrator granted it. With no template the role may not stand
// one — the two extensions are a superuser's — and the archive is refused with the statements, nothing made.
func TestARestoreAsARoleWithCreatedbStandsOnAHandedTemplate(t *testing.T) {
	const role = "pgdb_restore_maker"
	t.Run("the template handed over", func(t *testing.T) {
		path, m, names := archiveWithBases(t)
		livePG := emptyWithExtensions(t)
		live := home(livePG)
		db := livePG.DB(t)
		_, err := db.ExecContext(t.Context(), `CREATE ROLE "`+role+`" LOGIN NOSUPERUSER CREATEDB NOCREATEROLE`)
		require.NoError(t, err)
		// What the role needs in a home it does not own: the schema, and the database itself — the ledger makes a
		// trusted extension (pg_trgm), and a trusted one is made by a role with CREATE on the database.
		var homeName string
		require.NoError(t, db.QueryRowContext(t.Context(), `SELECT current_database()`).Scan(&homeName))
		for _, grant := range []string{
			`GRANT USAGE ON SCHEMA public TO "` + role + `"`,
			`GRANT CREATE ON SCHEMA public TO "` + role + `"`,
			`GRANT CREATE ON DATABASE "` + homeName + `" TO "` + role + `"`,
		} {
			_, err = db.ExecContext(t.Context(), grant)
			require.NoError(t, err)
		}
		// The role is dropped after what it owns and was granted: the bases' databases and the template, then its
		// grants in the home — and the schema it made there —, then the role.
		t.Cleanup(func() {
			ctx := context.Background()
			for _, name := range append(slices.Clone(names), store.TemplateDatabase) {
				_, _ = db.ExecContext(ctx, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			}
			dropRole(t, db, role)
		})
		own := asRole(t, live.URL, role)
		handed(t, livePG, own, store.TemplateDatabase)
		untouched(t, live)

		restored, err := restoreOfOpt(t, path, RestoreOptions{PerBase: true, Width: uint(about.Width)}, Source{Name: HomeName, URL: own})
		require.NoError(t, err)
		assert.Equal(t, m, restored)
		everyTableWhereTheArchiveHadIt(t, live, &m)
	})
	t.Run("no template", func(t *testing.T) {
		path, _, names := archiveWithBases(t)
		livePG := emptyWithExtensions(t)
		live := home(livePG)
		db := livePG.DB(t)
		_, err := db.ExecContext(t.Context(), `CREATE ROLE "`+role+`" LOGIN NOSUPERUSER CREATEDB NOCREATEROLE`)
		require.NoError(t, err)
		t.Cleanup(func() { dropRole(t, db, role) })
		own := asRole(t, live.URL, role)

		_, err = restoreOfOpt(t, path, RestoreOptions{PerBase: true}, Source{Name: HomeName, URL: own})
		require.ErrorIs(t, err, ErrNoTemplate)
		assert.Contains(t, err.Error(), store.TemplateStatements)
		assert.NotContains(t, err.Error(), live.URL, "no address is in the error")
		for _, name := range append(slices.Clone(names), store.TemplateDatabase) {
			stands, err := hasDatabase(t.Context(), db, name)
			require.NoError(t, err)
			assert.False(t, stands, "%s: nothing stands", name)
		}
		untouched(t, live)
	})
}

// asRole is the server's address as the role given.
func asRole(t *testing.T, dsn, role string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.User = url.User(role)
	return u.String()
}

// handed is a template an administrator made — from template0, with the two extensions — and handed over to the
// role: the role owns it, and brings it to the head itself, so the tables of a base's copy are its own to drop.
func handed(t *testing.T, p *testdb.PG, own, name string) {
	t.Helper()
	db := p.DB(t)
	_, err := db.ExecContext(t.Context(), `CREATE DATABASE "`+name+`" TEMPLATE template0`)
	require.NoError(t, err)
	require.NoError(t, CreateExtensions(t.Context(), mustInDatabase(t, p.URL, name)))
	u, err := url.Parse(own)
	require.NoError(t, err)
	role := u.User.Username()
	_, err = db.ExecContext(t.Context(), `ALTER DATABASE "`+name+`" OWNER TO "`+role+`"`)
	require.NoError(t, err)
	template, err := Open(mustInDatabase(t, own, name))
	require.NoError(t, err)
	st, err := NewDim(t.Context(), template, uint(about.Width))
	require.NoError(t, err)
	require.NoError(t, st.Close())
	require.NoError(t, template.Close())
}

// mustOpenDB opens a pool on the address, and closes it at the test's end.
func mustOpenDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := Open(dsn)
	require.NoError(t, err)
	return db
}

// restoreOfOpt is restoreOf under the options given.
func restoreOfOpt(t *testing.T, path string, opt RestoreOptions, targets ...Source) (Manifest, error) {
	t.Helper()
	return Restore(t.Context(), mustOpen(t, path), targets, opt)
}

// The refusals of a restore that holds a base, each with nothing written: the setting off, and a base's database
// that stands and is not empty.
func TestARestoreRefusesABaseItCannotHold(t *testing.T) {
	t.Run("the setting off", func(t *testing.T) {
		path, _, names := archiveWithBases(t)
		live := home(emptyWithExtensions(t))
		_, err := restoreOfOpt(t, path, RestoreOptions{}, live)
		require.Error(t, err)
		assert.Contains(t, err.Error(), names[0])
		assert.Contains(t, err.Error(), "CAPSA_DATABASE_PER_BASE")
		untouched(t, live)
	})
	t.Run("a base's database that stands and is not empty", func(t *testing.T) {
		path, _, names := archiveWithBases(t)
		live := home(emptyWithExtensions(t))
		emptyAround(t, live, names[0])
		db, err := Open(mustInDatabase(t, live.URL, names[0]))
		require.NoError(t, err)
		_, err = db.ExecContext(t.Context(), `CREATE TABLE by_hand (i integer)`)
		require.NoError(t, err)
		require.NoError(t, db.Close())

		_, err = restoreOfOpt(t, path, RestoreOptions{PerBase: true}, live)
		require.ErrorIs(t, err, ErrNotEmpty)
		assert.Contains(t, err.Error(), names[0])
		untouched(t, live)
	})
}
