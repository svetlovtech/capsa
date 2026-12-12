package capsa

import (
	"context"
	"database/sql"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// dropDatabases drops every database whose name matches a LIKE pattern: what a test of bases in a database of their
// own made outside its own database, which the test's server takes back itself.
func dropDatabases(t *testing.T, p *testdb.PG, pattern string) {
	t.Helper()
	rows, err := p.DB(t).Query(`SELECT datname FROM pg_database WHERE datname LIKE '` + pattern + `'`)
	require.NoError(t, err)
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		names = append(names, name)
	}
	require.NoError(t, rows.Err())
	for _, name := range names {
		_, err := p.DB(t).Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`)
		require.NoError(t, err)
	}
}

// ownBase is the wiring the server runs with the setting on: the home's store, the template at the head, and the
// service Config.NewService makes. The template and every database a base was made in are dropped when the test ends.
type ownBase struct {
	svc  *service.Service
	home store.Store
	p    *testdb.PG
}

func ownBaseOf(t *testing.T) *ownBase {
	t.Helper()
	p := doorDatabase(t)
	dropDatabases(t, p, `capsa_template`)
	t.Cleanup(func() {
		dropDatabases(t, p, `b\_%`)
		dropDatabases(t, p, `capsa_template`)
	})
	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	home, _, _, err := on.NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	on.EnsureTemplate(t.Context(), home, slog.Default())
	svc, err := on.NewService(home, nil, slog.Default())
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	return &ownBase{svc: svc, home: home, p: p}
}

// rowsOf is one count a database answers.
func rowsOf(ctx context.Context, t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(ctx, query, args...).Scan(&n))
	return n
}

// exportedFiles is a directory as an export leaves it: every file's path and bytes.
func exportedFiles(t *testing.T, svc *service.Service, slug string) map[string]string {
	t.Helper()
	dir := t.TempDir() + "/" + slug
	n, err := svc.ExportBundle(t.Context(), slug, dir, false)
	require.NoError(t, err)
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out[rel] = string(raw)
		return nil
	}))
	require.Len(t, out, n+1, "every concept and index.md")
	return out
}

// With the setting on, through the wiring the server runs: an import makes its base in a database of its own — at the
// head of the ledger, with both extensions — and its concepts stand there, not in the home; a read, a write and a
// search of the base answer from it; a base made in the home answers as it did; the exports of the two give the same
// bytes; a base deleted has neither its row nor its database.
func TestWithTheSettingOnABaseLivesInADatabaseOfItsOwn(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	st, err := svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "own", service.ImportOptions{})
	require.NoError(t, err)
	require.Equal(t, 3, st.Created)
	b, err := home.GetBundle(ctx, "own")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database, "the registry's row names the database of the base")
	assert.Equal(t, store.DatabaseName(b.ID, b.Slug), b.Database)
	dsn, err := postgres.InDatabase(p.URL, b.Database)
	require.NoError(t, err)
	own, err := postgres.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })
	const deploys = "concepts/deploys"

	t.Run("the database is at the head of the ledger, with both extensions", func(t *testing.T) {
		facts, state, err := InspectDatabase(ctx, dsn)
		require.NoError(t, err)
		assert.Equal(t, versions(t), state.Applied)
		assert.Empty(t, state.Pending)
		assert.Len(t, facts.Extensions, 2)
	})

	t.Run("the concepts and the base's row stand in its database, and not in the home", func(t *testing.T) {
		assert.Equal(t, 3, rowsOf(ctx, t, own, `SELECT count(*) FROM concepts`))
		assert.Equal(t, 1, rowsOf(ctx, t, own, `SELECT count(*) FROM bundles WHERE slug = 'own' AND id = $1`, b.ID))
		assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE bundle_id = $1`, b.ID))
		var named string
		require.NoError(t, p.DB(t).QueryRowContext(ctx, `SELECT database FROM bundles WHERE slug = 'own'`).Scan(&named))
		assert.Equal(t, b.Database, named)
	})

	t.Run("a read, a write and a search of the base answer from its database", func(t *testing.T) {
		v, err := svc.GetConcept(ctx, tok, "own", deploys)
		require.NoError(t, err)
		_, _, err = svc.PutConcept(ctx, tok, "own", "copies/deploys", v.Content)
		require.NoError(t, err)
		assert.Equal(t, 4, rowsOf(ctx, t, own, `SELECT count(*) FROM concepts`))
		assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE bundle_id = $1`, b.ID))
		res, err := svc.Search(ctx, tok, &service.Query{Text: "canary", Bundle: "own", Mode: "word"})
		require.NoError(t, err)
		assert.Len(t, res.Hits, 2, "the word search walks the index of the base's database")
	})

	t.Run("a base made in the home answers as it did", func(t *testing.T) {
		plain, err := doorConfig(p.URL).NewService(home, nil, slog.Default())
		require.NoError(t, err)
		_, err = plain.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "inhome", service.ImportOptions{})
		require.NoError(t, err)
		h, err := home.GetBundle(ctx, "inhome")
		require.NoError(t, err)
		assert.Empty(t, h.Database, "no database: the base is the home's")
		v, err := svc.GetConcept(ctx, tok, "inhome", deploys)
		require.NoError(t, err)
		_, _, err = svc.PutConcept(ctx, tok, "inhome", "copies/deploys", v.Content)
		require.NoError(t, err)
		assert.Equal(t, 4, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE bundle_id = $1`, h.ID))
		assert.Equal(t, 4, rowsOf(ctx, t, own, `SELECT count(*) FROM concepts`), "nothing of it reached the other base")
	})

	t.Run("the export gives the bytes the home gives", func(t *testing.T) {
		require.Equal(t, exportedFiles(t, svc, "inhome"), exportedFiles(t, svc, "own"))
	})

	t.Run("a base deleted has neither its row nor its database", func(t *testing.T) {
		require.NoError(t, svc.DeleteBundle(ctx, "cli:import", "own"))
		_, err := home.GetBundle(ctx, "own")
		assert.ErrorIs(t, err, store.ErrNotFound)
		stands, err := home.HasDatabase(ctx, b.Database)
		require.NoError(t, err)
		assert.False(t, stands)
		_, err = svc.GetConcept(ctx, tok, "own", deploys)
		assert.ErrorIs(t, err, service.ErrNoBundle)
	})
}

// A draft a first write makes with the setting on is a base in a database of its own, made before the concept's
// request: the concept stands in that database and the home's registry names it.
func TestWithTheSettingOnAFirstWriteMakesABaseInItsOwnDatabase(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	content, err := os.ReadFile("testdata/smoke/concepts/deploys.md")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, tok, "draft-notes", "a/first", string(content))
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "draft-notes")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database)
	dsn, err := postgres.InDatabase(p.URL, b.Database)
	require.NoError(t, err)
	draft, err := postgres.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = draft.Close() })
	assert.Equal(t, 1, rowsOf(ctx, t, draft, `SELECT count(*) FROM concepts`))
	assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE bundle_id = $1`, b.ID))
}

// With the setting on, a base whose database was dropped by hand — the server drops it here, as a hand would —
// answers ErrBaseDatabase naming the base on every path that names it, a read, a write, a search, a lint, an export
// and an import: nothing is written into it, and its row stands in the registry.
func TestWithTheSettingOnADroppedDatabaseIsNamedOnEveryPath(t *testing.T) {
	s := ownBaseOf(t)
	svc, home := s.svc, s.home
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	_, err := svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "own", service.ImportOptions{})
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "own")
	require.NoError(t, err)
	require.NoError(t, home.DropDatabase(ctx, b.Database))
	content, err := os.ReadFile("testdata/smoke/concepts/deploys.md")
	require.NoError(t, err)
	dir := t.TempDir() + "/own"

	_, err = svc.GetConcept(ctx, tok, "own", "concepts/deploys")
	assert.ErrorIs(t, err, service.ErrBaseDatabase)
	assert.ErrorContains(t, err, "own")
	_, _, err = svc.PutConcept(ctx, tok, "own", "a/second", string(content))
	assert.ErrorIs(t, err, service.ErrBaseDatabase)
	_, err = svc.Search(ctx, tok, &service.Query{Text: "canary", Bundle: "own", Mode: "word"})
	assert.ErrorIs(t, err, service.ErrBaseDatabase)
	_, err = svc.LintBundle(ctx, tok, "own", okf.LintOptions{})
	assert.ErrorIs(t, err, service.ErrBaseDatabase)
	_, err = svc.ExportBundle(ctx, "own", dir, false)
	assert.ErrorIs(t, err, service.ErrBaseDatabase)
	_, err = svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "own", service.ImportOptions{})
	assert.ErrorIs(t, err, service.ErrBaseDatabase)
	assert.NoDirExists(t, dir, "nothing was written")

	row, err := home.GetBundle(ctx, "own")
	require.NoError(t, err)
	assert.Equal(t, b.Database, row.Database, "the registry's row stands")
}

// With the setting off, through the same wiring: a base an import makes and one a first write makes are the home's —
// no row of the registry names a database, and their concepts stand in the home.
func TestWithTheSettingOffNoBaseHasADatabase(t *testing.T) {
	p := doorDatabase(t)
	home, _, _, err := doorConfig(p.URL).NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	svc, err := doorConfig(p.URL).NewService(home, nil, slog.Default())
	require.NoError(t, err)
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err = svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "imported", service.ImportOptions{})
	require.NoError(t, err)
	content, err := os.ReadFile("testdata/smoke/concepts/deploys.md")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, tok, "written", "a/first", string(content))
	require.NoError(t, err)

	assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM bundles WHERE database IS NOT NULL`))
	assert.Equal(t, 4, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts`))
	assert.Zero(t, svc.CloseBaseStores())
}
