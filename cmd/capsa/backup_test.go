package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// `capsa backup` and `capsa restore`: the manifest on stdout and nothing of the address in it, the file and its
// mode, a file that stands kept without --yes, a failed backup that leaves nothing, and a restore that gives back
// what was backed up — a bundle exported from the source and from the restored database is the same, byte for byte.
func TestBackupAndRestoreCommands(t *testing.T) {
	clearSettings(t)
	// The home alone: with the setting off every base lives in it, and the archive names one database. A base in a
	// database of its own is the next test's.
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	from := extendedDatabase(t)
	t.Setenv(envDatabaseURL, from.URL)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)

	dir := t.TempDir()
	archive := filepath.Join(dir, "capsa.bak")
	code, out = runArgs(t, "backup", "--out", archive)
	require.Equal(t, exitOK, code, out.stderr)
	m := mustJSON(t, out)
	assert.Equal(t, float64(2), m["format"])
	assert.Equal(t, fileDigestOf(t, archive), m["sha256"], "the field is the digest of the file as the operator holds it")
	assert.Regexp(t, `^[0-9a-f]{64}$`, m["sha256"])
	assert.Greater(t, m["rows"], float64(0))
	assert.NotEmpty(t, m["capsa"].(map[string]any)["version"], "the capsa that made it")
	databases, ok := m["databases"].([]any)
	require.True(t, ok, "databases: %v", m["databases"])
	require.Len(t, databases, 1)
	home, ok := databases[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "home", home["name"])
	assert.Contains(t, home, "ledger")
	assert.Contains(t, home, "tables")
	assert.NotContains(t, out.stdout, "postgres://", "no address is in the manifest")
	info, err := os.Stat(archive)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), "whoever reads the file reads the store")
	assert.Equal(t, []string{"capsa.bak"}, entryNames(t, dir), "nothing is left beside the archive")

	// Without --yes a file that stands is kept as it is.
	was, err := os.ReadFile(archive)
	require.NoError(t, err)
	code, out = runArgs(t, "backup", "--out", archive)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "--yes")
	assert.Empty(t, out.stdout)
	same, err := os.ReadFile(archive)
	require.NoError(t, err)
	assert.Equal(t, was, same)
	assert.Equal(t, []string{"capsa.bak"}, entryNames(t, dir))

	// With --yes the file is written over: a damaged one is the archive again — the same, for the same database.
	require.NoError(t, os.WriteFile(archive, []byte("damaged"), 0o600))
	code, out = runArgs(t, "backup", "--out", archive, "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, m["sha256"], mustJSON(t, out)["sha256"])
	same, err = os.ReadFile(archive)
	require.NoError(t, err)
	assert.Equal(t, was, same)

	// The default name: under the working directory, with the UTC stamp.
	code, out = runArgs(t, "backup")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Regexp(t, `^capsa-\d{8}T\d{6}Z\.bak$`, entryNames(t, ".")[0])

	// A backup that fails leaves nothing: neither the file nor a part of it, and no password in the error.
	t.Setenv(envDatabaseURL, "postgres://nobody:"+dsnPassword+"@"+closedPort(t)+"/capsa")
	code, out = runArgs(t, "backup", "--out", filepath.Join(dir, "none.bak"))
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.NotContains(t, out.stderr, dsnPassword)
	assert.Equal(t, []string{"capsa.bak"}, entryNames(t, dir))

	// Restore: into an empty database, and the archive's manifest is the answer — with the digest the archive
	// carries inside, not the file's own that backup answered. No digest was given, and the answer says so once.
	to := extendedDatabase(t)
	t.Setenv(envDatabaseURL, to.URL)
	code, out = runArgs(t, "restore", archive)
	require.Equal(t, exitOK, code, out.stderr)
	inside := mustJSON(t, out)
	asCarried := maps.Clone(m)
	asCarried["sha256"] = inside["sha256"]
	assert.Equal(t, asCarried, inside)
	assert.NotEqual(t, m["sha256"], inside["sha256"], "the two digests are different kinds")
	assert.Equal(t, 1, strings.Count(out.stderr, "no digest"))

	// Again: the database is not empty, and nothing is written.
	code, out = runArgs(t, "restore", archive)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "not empty")
	assert.Empty(t, out.stdout)

	// A file that is not a backup, and a file that is not there.
	code, _ = runArgs(t, "restore", smoke)
	assert.Equal(t, exitFail, code)
	assert.NotContains(t, out.stderr, dsnPassword)
	code, _ = runArgs(t, "restore", filepath.Join(dir, "missing.bak"))
	assert.Equal(t, exitFail, code)

	// What it holds is what the source holds: an export of each is the same, byte for byte.
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	t.Setenv(envDatabaseURL, from.URL)
	code, out = runArgs(t, "export", "--dir", a, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)
	t.Setenv(envDatabaseURL, to.URL)
	code, out = runArgs(t, "export", "--dir", b, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, treeOf(t, a), treeOf(t, b))
}

// `capsa backup` and `capsa restore` with a base in a database of its own, the setting on: the archive names the
// home and the base's database, the base's entry marked; a restore into an empty home makes the base's database
// from the template; and the export of the base is the same bytes from the source and from what was restored.
func TestBackupAndRestoreCommandsWithABaseInItsOwnDatabase(t *testing.T) {
	clearSettings(t)
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	from := extendedDatabase(t)
	t.Setenv("CAPSA_DATABASE_PER_BASE", "on")
	t.Setenv(envDatabaseURL, from.URL)
	admin := from.DB(t)
	// The template as a start stands it: made with the two extensions, and brought to the head by one open. Whatever
	// an earlier test left of it is dropped first, so the run meets a server without one whatever tests were chosen.
	dropTemplate(t, admin)
	_, err = admin.ExecContext(t.Context(), `CREATE DATABASE capsa_template TEMPLATE template0`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP DATABASE IF EXISTS capsa_template WITH (FORCE)`)
	})
	require.NoError(t, postgres.CreateExtensions(t.Context(), databaseOf(t, from.URL, "capsa_template")))
	template, err := postgres.Open(databaseOf(t, from.URL, "capsa_template"))
	require.NoError(t, err)
	st, err := postgres.New(t.Context(), template)
	require.NoError(t, err)
	require.NoError(t, st.Close())
	require.NoError(t, template.Close())

	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)
	archive := filepath.Join(t.TempDir(), "capsa.bak")
	code, out = runArgs(t, "backup", "--out", archive)
	require.Equal(t, exitOK, code, out.stderr)
	m := mustJSON(t, out)
	databases, ok := m["databases"].([]any)
	require.True(t, ok, "databases: %v", m["databases"])
	require.Len(t, databases, 2, "the home and the base's database")
	home, ok := databases[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "home", home["name"])
	assert.NotContains(t, home, "base")
	base, ok := databases[1].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, base["base"])
	name, ok := base["name"].(string)
	require.True(t, ok)
	assert.NotEqual(t, "home", name)
	assert.NotContains(t, out.stdout, "postgres://", "no address is in the manifest")

	// What the source holds, read before its base's database gives its name back to the server.
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	code, out = runArgs(t, "export", "--dir", a, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)
	_, err = admin.ExecContext(t.Context(), `DROP DATABASE "`+name+`" WITH (FORCE)`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
	})

	// A fresh installation: an empty home; the base's database is made from the template before anything is loaded.
	to := extendedDatabase(t)
	t.Setenv(envDatabaseURL, to.URL)
	code, out = runArgs(t, "restore", archive)
	require.Equal(t, exitOK, code, out.stderr)
	inside := mustJSON(t, out)
	asCarried := maps.Clone(m)
	asCarried["sha256"] = inside["sha256"]
	assert.Equal(t, asCarried, inside)
	code, out = runArgs(t, "export", "--dir", b, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, treeOf(t, a), treeOf(t, b))
}

// `capsa restore --sha256` sums the archive's bytes before anything is read: the digest backup answered loads,
// one that names another archive is refused with nothing written, so is a file a byte of which changed, and a
// value that is not 64 lower-case hex characters is a usage error. A refused restore writes nothing: the target's
// tables are counted before and after.
func TestRestoreTakesTheDigestOfTheArchive(t *testing.T) {
	clearSettings(t)
	t.Setenv("CAPSA_DATABASE_PER_BASE", "off")
	smoke, err := filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	from := extendedDatabase(t)
	t.Setenv(envDatabaseURL, from.URL)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke")
	require.Equal(t, exitOK, code, out.stderr)

	dir := t.TempDir()
	archive := filepath.Join(dir, "capsa.bak")
	code, out = runArgs(t, "backup", "--out", archive)
	require.Equal(t, exitOK, code, out.stderr)
	given := mustJSON(t, out)["sha256"].(string)
	assert.Equal(t, fileDigestOf(t, archive), given)

	// Another archive: the store grew, so its digest differs.
	code, out = runArgs(t, "import", "--dir", smoke, "--slug", "smoke-two")
	require.Equal(t, exitOK, code, out.stderr)
	other := filepath.Join(dir, "other.bak")
	code, out = runArgs(t, "backup", "--out", other)
	require.Equal(t, exitOK, code, out.stderr)
	otherDigest := mustJSON(t, out)["sha256"].(string)
	assert.NotEqual(t, given, otherDigest)

	// The digest of the other archive: refused with one line, nothing read, nothing written.
	to := extendedDatabase(t)
	t.Setenv(envDatabaseURL, to.URL)
	assert.Equal(t, 0, tablesOf(t, to), "the target stands empty")
	code, out = runArgs(t, "restore", archive, "--sha256", otherDigest)
	assert.Equal(t, exitFail, code)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "--sha256")
	assert.Contains(t, out.stderr, otherDigest[:8], "the first eight characters name the digest")
	assert.NotContains(t, out.stderr, otherDigest[8:], "no digest beyond its first eight characters")
	assert.NotContains(t, out.stderr, given[8:])
	assert.Equal(t, 0, tablesOf(t, to), "nothing is written")

	// One byte of the archive changed: refused on the digest that was right.
	was, err := os.ReadFile(archive)
	require.NoError(t, err)
	was[len(was)-1] ^= 0xff
	tampered := filepath.Join(dir, "tampered.bak")
	require.NoError(t, os.WriteFile(tampered, was, 0o600))
	code, out = runArgs(t, "restore", tampered, "--sha256", given)
	assert.Equal(t, exitFail, code)
	assert.NotContains(t, out.stderr, fileDigestOf(t, tampered)[8:])
	assert.Equal(t, 0, tablesOf(t, to), "nothing is written")

	// A value that is not the pattern, an empty one supplied as it stands: a usage error.
	code, out = runArgs(t, "restore", archive, "--sha256", "ABCDEF01")
	assert.Equal(t, exitUsage, code)
	assert.Empty(t, out.stdout)
	code, out = runArgs(t, "restore", archive, "--sha256", "")
	assert.Equal(t, exitUsage, code, "an empty value given is not the flag omitted")
	assert.Empty(t, out.stdout)

	// The digest backup answered loads.
	code, out = runArgs(t, "restore", archive, "--sha256", given)
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, out.stderr, "no digest")
}

// fileDigestOf is the SHA-256 of a file's bytes, as the operator holds the file.
func fileDigestOf(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// tablesOf is the count of the tables a database of the tests holds: zero is an empty one, and a refused restore
// leaves it.
func tablesOf(t *testing.T, pg *testdb.PG) int {
	t.Helper()
	var n int
	require.NoError(t, pg.DB(t).QueryRowContext(t.Context(),
		`SELECT count(*) FROM information_schema.tables
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema', 'pg_toast')`).Scan(&n))
	return n
}

// databaseOf is the address of another database on the server of the address given.
func databaseOf(t *testing.T, dsn, database string) string {
	t.Helper()
	other, err := postgres.InDatabase(dsn, database)
	require.NoError(t, err)
	return other
}

// entryNames is the names of a directory's entries, in order.
func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

// treeOf is every file of a directory tree by its path from the root, with its bytes.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		out[rel] = string(b)
		return nil
	}))
	return out
}
