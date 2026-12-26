package capsa

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// ownBaseOf wires ownBase; set changes the configuration before anything is opened (a hand-built Config has every
// other setting at its zero value — the normalised words off, for one).
func ownBaseOf(t *testing.T, set ...func(*Config)) *ownBase {
	t.Helper()
	p := doorDatabase(t)
	dropDatabases(t, p, `capsa_template`)
	t.Cleanup(func() {
		dropDatabases(t, p, `b\_%`)
		dropDatabases(t, p, `capsa_template`)
	})
	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	for _, f := range set {
		f(on)
	}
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

// With the setting on, the nearest words are asked of the base's own database: a word one letter off finds, through
// the fallback and by name, a concept of a base that lives outside the home — and the answer names the fallback.
func TestWithTheSettingOnTheNearestWordsAreAskedOfTheBaseDatabase(t *testing.T) {
	s := ownBaseOf(t, func(c *Config) { c.FTSNorm = true })
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, _, err := svc.PutConcept(ctx, tok, "draft-notes", "backup", "---\ntype: Playbook\n---\nnightly backup of the vault\n")
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "draft-notes")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database)
	assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE bundle_id = $1`, b.ID), "the concept is not in the home")

	res, err := svc.Search(ctx, tok, &service.Query{Text: "backp", Bundle: "draft-notes", Mode: "word"})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "the nearest words answer from the base's database")
	assert.Equal(t, "draft-notes", res.Hits[0].Bundle)
	assert.Equal(t, service.FallbackSimilar, res.Similar, "and the answer names the fallback")
}

// With the setting on, the nearest paths are asked of the base's own database: a path a letter short is answered by
// the path of a concept that lives outside the home.
func TestWithTheSettingOnTheNearestPathsAreAskedOfTheBaseDatabase(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, _, err := svc.PutConcept(ctx, tok, "draft-notes", "nightly-backup", "---\ntype: Playbook\n---\nbackup of the vault at night\n")
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "draft-notes")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database)
	assert.Zero(t, rowsOf(ctx, t, p.DB(t), `SELECT count(*) FROM concepts WHERE bundle_id = $1`, b.ID), "the concept is not in the home")

	near, err := svc.NearestPaths(ctx, tok, "draft-notes", "nightly-backu", 3)
	require.NoError(t, err)
	require.Len(t, near, 1, "the nearest path is asked of the base's database")
	assert.Equal(t, "nightly-backup", near[0].Path)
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

// With the setting on, a record an import refreshes stands in both rows: the home's, which every read of the
// service names — the export's index.md among them —, and the base's own in its database, which nothing reads yet:
// kept in step so the two never disagree. Two imports of one base — the second with another title in index.md —
// export from a database of its own the bytes the home exports.
func TestWithTheSettingOnARefreshedRecordStandsInBothRows(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	const title, renamed = `title: "Harbor: a starter project"`, `title: "Harbor: a starter project, renamed"`
	changed := t.TempDir() + "/smoke"
	require.NoError(t, os.CopyFS(changed, os.DirFS("testdata/smoke")))
	index, err := os.ReadFile(changed + "/index.md")
	require.NoError(t, err)
	require.Contains(t, string(index), title)
	require.NoError(t, os.WriteFile(changed+"/index.md", []byte(strings.Replace(string(index), title, renamed, 1)), 0o600))
	plain, err := doorConfig(p.URL).NewService(home, nil, slog.Default())
	require.NoError(t, err)
	// The same two imports into a base of its own database and into one of the home's.
	for _, target := range []struct {
		svc  *service.Service
		slug string
	}{{svc, "own"}, {plain, "inhome"}} {
		_, err := target.svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", target.slug, service.ImportOptions{})
		require.NoError(t, err)
		_, err = target.svc.ImportBundleWith(ctx, "cli:import", changed, target.slug, service.ImportOptions{})
		require.NoError(t, err)
	}

	own, inhome := exportedFiles(t, svc, "own"), exportedFiles(t, svc, "inhome")
	assert.Equal(t, inhome, own)
	assert.Contains(t, own["index.md"], renamed)
	b, err := home.GetBundle(ctx, "own")
	require.NoError(t, err)
	assert.Equal(t, "Harbor: a starter project, renamed", b.Title, "the home's row")
	dsn, err := postgres.InDatabase(p.URL, b.Database)
	require.NoError(t, err)
	database, err := postgres.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	// The row as each database stores it: its id and its data.
	rowOf := func(db *sql.DB) (id, data string) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT id, data::text FROM bundles WHERE slug = 'own'`).Scan(&id, &data))
		return id, data
	}
	homeID, homeData := rowOf(p.DB(t))
	ownID, ownData := rowOf(database)
	assert.Equal(t, homeID, ownID, "and the base's own row in its database: the same id")
	assert.JSONEq(t, homeData, ownData, "and the same data")
	assert.Zero(t, rowsOf(ctx, t, database, `SELECT count(*) FROM bundles WHERE slug = 'own' AND database IS NOT NULL`))
}

// With the setting on, the registry's bound and its idle pass hold over real databases: at most sixteen stores are
// open — a seventeenth base closes the least recently used —, the idle pass closes one and the base's next request
// opens its database again. A base deleted leaves neither its database nor the grant a console user holds of it.
func TestWithTheSettingOnSixteenStoresAreOpenAtMostAndTheIdlePassCloses(t *testing.T) {
	s := ownBaseOf(t)
	svc, home := s.svc, s.home
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	_, err := svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "own", service.ImportOptions{})
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "own")
	require.NoError(t, err)
	u, err := svc.Console().AddUserAs(ctx, "root", "reader", "reader's own password", service.RoleUser, []string{"own"})
	require.NoError(t, err)
	later := time.Now().Add(12 * time.Minute)

	t.Run("the idle pass closes a store, and the next request opens the database again", func(t *testing.T) {
		assert.Equal(t, 1, svc.CloseIdleBaseStoresAt(later))
		v, err := svc.GetConcept(ctx, tok, "own", "concepts/deploys")
		require.NoError(t, err)
		assert.NotEmpty(t, v.Content)
		assert.Zero(t, svc.CloseIdleBaseStoresAt(time.Now()), "just asked for")
		assert.Equal(t, 1, svc.CloseIdleBaseStoresAt(later))
	})

	t.Run("a seventeenth base closes a store: sixteen are open at most", func(t *testing.T) {
		for i := range 16 {
			_, err := svc.CreateBundle(ctx, "root", fmt.Sprintf("more-%02d", i), "A base", "made for the count")
			require.NoError(t, err)
		}
		assert.Equal(t, 16, svc.CloseIdleBaseStoresAt(later), "seventeen made, sixteen open")
	})

	t.Run("a base deleted has neither its database nor a console user's grant", func(t *testing.T) {
		require.NoError(t, svc.DeleteBundle(ctx, "root", "own"))
		stands, err := home.HasDatabase(ctx, b.Database)
		require.NoError(t, err)
		assert.False(t, stands)
		user, err := home.GetUser(ctx, u.ID)
		require.NoError(t, err)
		assert.Empty(t, user.Bundles)
	})
}

// With the setting on, a plan — `capsa import --dry-run` — makes no base: over a slug no base answers it says what
// the import would create and leaves no row and no database. Over a base in a database of its own it is answered
// from that database — the home holds nothing of the base — and writes nothing in either.
func TestWithTheSettingOnAPlanMakesNoBaseAndReadsABaseFromItsDatabase(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	const bases = `SELECT count(*) FROM pg_database WHERE datname LIKE 'b\_%'`

	plan, err := svc.PlanImport(ctx, "testdata/smoke", "own", service.ImportOptions{})
	require.NoError(t, err)
	assert.Equal(t, 3, plan.Created)
	assert.Zero(t, plan.Unchanged)
	_, err = home.GetBundle(ctx, "own")
	require.ErrorIs(t, err, store.ErrNotFound, "a plan makes no base")
	assert.Zero(t, rowsOf(ctx, t, p.DB(t), bases), "and no database")
	const audits = `SELECT count(*) FROM audit_log`
	assert.Zero(t, rowsOf(ctx, t, p.DB(t), audits), "and no audit row")

	_, err = svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", "own", service.ImportOptions{})
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "own")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database)
	dsn, err := postgres.InDatabase(p.URL, b.Database)
	require.NoError(t, err)
	own, err := postgres.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })
	before, ownBefore := rowsOf(ctx, t, p.DB(t), audits), rowsOf(ctx, t, own, audits)

	plan, err = svc.PlanImport(ctx, "testdata/smoke", "own", service.ImportOptions{})
	require.NoError(t, err)
	assert.Zero(t, plan.Created)
	assert.Equal(t, 3, plan.Unchanged, "answered from the base's database: the home holds none of its concepts")
	assert.False(t, plan.Record)
	assert.Equal(t, before, rowsOf(ctx, t, p.DB(t), audits), "no audit row in the home")
	assert.Equal(t, ownBefore, rowsOf(ctx, t, own, audits), "and none in the base's database")
	assert.Equal(t, 1, rowsOf(ctx, t, p.DB(t), bases), "the base's database alone stands")
}

// registrySpy is the home's store with a count of the reads of the registry: the listing (ListBundles) and the read
// by its databases (BundleDatabases), which a read that names no base discovers by.
type registrySpy struct {
	store.Store
	lists int
}

// ListBundles is the registry's read, counted.
func (r *registrySpy) ListBundles(ctx context.Context, model string) ([]store.BundleWithCount, error) {
	r.lists++
	return r.Store.ListBundles(ctx, model)
}

// BundleDatabases is the registry's read by its databases, counted as a read of the registry.
func (r *registrySpy) BundleDatabases(ctx context.Context, bundleIDs []string, after string, limit int) ([]store.BundleDatabase, string, error) {
	r.lists++
	return r.Store.BundleDatabases(ctx, bundleIDs, after, limit)
}

// With the setting on, a search that names no base asks the home and the database of every base the caller may
// read. Two bases, each its database's first concept — id 1 in both —, answer one query: both are in the answer, a
// hit says its base, a read of each names it, each concept's show grows in the store it was read from, and the
// query log takes one row in the home whose keys name each base. The registry is read once a search.
func TestWithTheSettingOnASearchThatNamesNoBaseAsksEveryBaseTheTokenMayRead(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	// A base in a database of its own — a first write makes it — and one in the home, made with the setting off.
	plain, err := doorConfig(p.URL).NewService(home, nil, slog.Default())
	require.NoError(t, err)
	_, _, err = plain.PutConcept(ctx, tok, "inhome", "a/first", "---\ntype: Note\n---\nThe canary is kept here.\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, tok, "own", "a/first", "---\ntype: Note\n---\nThe canary is kept there.\n")
	require.NoError(t, err)
	b, err := home.GetBundle(ctx, "own")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database)
	dsn, err := postgres.InDatabase(p.URL, b.Database)
	require.NoError(t, err)
	own, err := postgres.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = own.Close() })
	var ownID, homeID int64
	require.NoError(t, own.QueryRowContext(ctx, `SELECT id FROM concepts`).Scan(&ownID))
	require.NoError(t, p.DB(t).QueryRowContext(ctx, `SELECT id FROM concepts`).Scan(&homeID))
	require.Equal(t, homeID, ownID, "each is the first concept of its database")

	spy := &registrySpy{Store: home}
	on := doorConfig(p.URL)
	on.DatabasePerBase = true
	svc, err = on.NewService(spy, nil, slog.Default())
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })

	res, err := svc.Search(ctx, tok, &service.Query{Text: "canary", Mode: service.ModeWord})
	require.NoError(t, err)
	require.Len(t, res.Hits, 2, "a query both answer: both are in the answer")
	named := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		named = append(named, h.Bundle)
		v, err := svc.GetConcept(ctx, tok, h.Bundle, h.Path)
		require.NoError(t, err, "a hit's base and path name its concept")
		assert.Equal(t, "a/first", v.Path)
	}
	assert.ElementsMatch(t, []string{"own", "inhome"}, named, "a hit says its base by its slug")
	assert.Equal(t, 1, spy.lists, "the registry is read once a search")

	// The counts are written unawaited: each store is asked until its row stands.
	ownStore, err := postgres.New(ctx, own)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ownStore.Close() })
	shownIn := func(repo store.Store, id int64) int64 {
		rows, err := repo.ConceptReads(ctx, []int64{id})
		require.NoError(t, err)
		return rows[id].ShownWord
	}
	require.Eventually(t, func() bool { return shownIn(ownStore, ownID) == 1 }, 10*time.Second, 20*time.Millisecond,
		"the base's concept is counted in its own database")
	require.Eventually(t, func() bool { return shownIn(home, homeID) == 1 }, 10*time.Second, 20*time.Millisecond,
		"the home's concept is counted in the home")

	queries, err := svc.RecentQueries(ctx, 5)
	require.NoError(t, err)
	require.NotEmpty(t, queries)
	assert.Empty(t, queries[0].Bundle, "a search that named no base names none in its row")
	keys := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		keys = append(keys, h.Bundle+"/"+h.Path)
	}
	assert.Equal(t, keys, queries[0].Hits, "the row's hit keys name each base")
	one, err := svc.QueryByID(ctx, queries[0].ID)
	require.NoError(t, err)
	assert.Equal(t, keys, one.Hits)
	assert.Empty(t, one.Bundle)
}

// With the setting on, the token's restriction is the filter's in every database asked: a base outside it is in no
// answer, whatever database it lives in — neither a base of its own left out, nor one of the home's —, and a search
// over every base reads nothing of a database no base of the token's lives in.
func TestWithTheSettingOnTheRestrictionHoldsInEveryDatabaseAsked(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	writer := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	plain, err := doorConfig(p.URL).NewService(home, nil, slog.Default())
	require.NoError(t, err)
	_, _, err = plain.PutConcept(ctx, writer, "inhome", "a/first", "---\ntype: Note\n---\nThe canary is kept here.\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "own", "a/first", "---\ntype: Note\n---\nThe canary is kept there.\n")
	require.NoError(t, err)
	ids := map[string]string{}
	for slug := range map[string]bool{"own": true, "inhome": true} {
		b, err := home.GetBundle(ctx, slug)
		require.NoError(t, err)
		ids[slug] = b.ID
	}
	bundles := func(res *service.Result) []string {
		out := make([]string, 0, len(res.Hits))
		for _, h := range res.Hits {
			out = append(out, h.Bundle)
		}
		return out
	}
	for _, c := range []struct{ name, allowed, seen string }{
		{"a base of the home's alone: the base in its own database is not in the answer", "inhome", "inhome"},
		{"a base in its own database alone: the home's base is not in the answer", "own", "own"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tok := &store.Token{ID: "tok-restricted", Name: "narrow", Scopes: []string{store.ScopeRead}, BundleIDs: []string{ids[c.allowed]}}
			for _, mode := range []string{"", service.ModeWord} {
				res, err := svc.Search(ctx, tok, &service.Query{Text: "canary", Mode: mode})
				require.NoError(t, err, mode)
				require.Len(t, res.Hits, 1, mode)
				assert.Equal(t, []string{c.seen}, bundles(res), mode)
			}
			other := "own"
			if c.allowed == "own" {
				other = "inhome"
			}
			_, err = svc.Search(ctx, tok, &service.Query{Text: "canary", Bundle: other})
			assert.ErrorIs(t, err, service.ErrNoBundle, "a foreign base reads as not found, wherever it lives")
		})
	}
}

// With the setting on, a search that names no base and meets a base whose database was dropped by hand asks the
// others: the answer stands without that base, and the log names the base.
func TestWithTheSettingOnASearchOverEveryBaseStandsWithoutADroppedDatabase(t *testing.T) {
	s := ownBaseOf(t)
	var logs bytes.Buffer
	on := doorConfig(s.p.URL)
	on.DatabasePerBase = true
	svc, err := on.NewService(s.home, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, _, err = svc.PutConcept(ctx, tok, "dropped", "a/first", "---\ntype: Note\n---\nThe canary is kept there.\n")
	require.NoError(t, err)
	plain, err := doorConfig(s.p.URL).NewService(s.home, nil, slog.Default())
	require.NoError(t, err)
	_, _, err = plain.PutConcept(ctx, tok, "inhome", "a/first", "---\ntype: Note\n---\nThe canary is kept here.\n")
	require.NoError(t, err)
	b, err := s.home.GetBundle(ctx, "dropped")
	require.NoError(t, err)
	require.NoError(t, s.home.DropDatabase(ctx, b.Database))

	res, err := svc.Search(ctx, tok, &service.Query{Text: "canary", Mode: service.ModeWord})
	require.NoError(t, err, "the read asks the others")
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "inhome", res.Hits[0].Bundle)
	assert.Contains(t, logs.String(), "cannot be opened")
	assert.Contains(t, logs.String(), "base=dropped", "the log names the base")
	assert.NotContains(t, logs.String(), "canary", "and never the query")
}

// With the setting on, a search that names no base asks the nearest words of every database whose legs found no
// row, and the union keeps their mark while no database found a row: a word one letter off is answered from the
// home and from a base's own database at once, and the answer says the fallback. A row the words found in one
// database sends the nearest words of another back to nothing, as in one database, where they are not asked then.
func TestWithTheSettingOnTheNearestWordsAnswerOverEveryBaseTheTokenMayRead(t *testing.T) {
	s := ownBaseOf(t, func(c *Config) { c.FTSNorm = true })
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	// Two concepts of the home, their words normalised, and one of a base in a database of its own.
	off := doorConfig(p.URL)
	off.FTSNorm = true
	plain, err := off.NewService(home, nil, slog.Default())
	require.NoError(t, err)
	_, _, err = plain.PutConcept(ctx, tok, "inhome", "a/first", "---\ntype: Note\n---\nThe canary vault is kept here.\n")
	require.NoError(t, err)
	_, _, err = plain.PutConcept(ctx, tok, "inhome", "a/second", "---\ntype: Note\n---\nThe word backp is the canary here.\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, tok, "own", "a/first", "---\ntype: Note\n---\nnightly backup of the vault\n")
	require.NoError(t, err)
	spy := &registrySpy{Store: home}
	on := doorConfig(p.URL)
	on.DatabasePerBase, on.FTSNorm = true, true
	svc, err = on.NewService(spy, nil, slog.Default())
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })

	res, err := svc.Search(ctx, tok, &service.Query{Text: "vauult", Mode: service.ModeWord})
	require.NoError(t, err)
	require.Len(t, res.Hits, 2, "no database found the word: the nearest words answer in each")
	named := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		named = append(named, h.Bundle)
	}
	assert.ElementsMatch(t, []string{"own", "inhome"}, named, "and each hit says its base")
	assert.Equal(t, service.FallbackSimilar, res.Similar, "the union keeps the mark")

	res, err = svc.Search(ctx, tok, &service.Query{Text: "backp", Mode: service.ModeWord})
	require.NoError(t, err)
	require.Len(t, res.Hits, 1, "a row the words found stands alone: the nearest words of another database are not added")
	assert.Equal(t, "inhome", res.Hits[0].Bundle)
	assert.Equal(t, "a/second", res.Hits[0].Path)
	assert.Empty(t, res.Similar, "and the answer names no fallback")
	assert.Equal(t, 2, spy.lists, "the registry is read once a search")
}

// With the setting off, through the same wiring, no path changes: a search that names no base reads the home's
// store alone — the registry is not read for it — and answers as it always did.
func TestWithTheSettingOffASearchThatNamesNoBaseReadsTheHomeAlone(t *testing.T) {
	p := doorDatabase(t)
	home, _, _, err := doorConfig(p.URL).NewStore(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = home.Close() })
	spy := &registrySpy{Store: home}
	svc, err := doorConfig(p.URL).NewService(spy, nil, slog.Default())
	require.NoError(t, err)
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for slug, text := range map[string]string{"one": "The canary is kept here.", "two": "The canary is kept there."} {
		_, _, err = svc.PutConcept(ctx, tok, slug, "a/first", "---\ntype: Note\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	res, err := svc.Search(ctx, tok, &service.Query{Text: "canary", Mode: service.ModeWord})
	require.NoError(t, err)
	require.Len(t, res.Hits, 2, "every base of the home answers")
	assert.Zero(t, spy.lists, "the registry is not read: the home's store alone is asked")
	assert.Equal(t, "fts", res.Mode)
}

// With the setting on, the figures of a base in a database of its own are read in that database: the listing and the
// stats count its concepts and its chunks there — the home's row of it counts nothing —, a database that cannot be
// opened leaves the home's zeros, and the log names the base. With the setting off the listing is the home's one
// request, as it always was. A link written to the base is an edge in the row read in its own database, as in the
// home's row of a base of the home.
func TestWithTheSettingOnTheFiguresOfABaseAreReadInItsDatabase(t *testing.T) {
	s := ownBaseOf(t)
	var logs bytes.Buffer
	on := doorConfig(s.p.URL)
	on.DatabasePerBase = true
	spy := &registrySpy{Store: s.home}
	svc, err := on.NewService(spy, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	plain, err := doorConfig(s.p.URL).NewService(s.home, nil, slog.Default())
	require.NoError(t, err)
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const content = "---\ntype: Note\n---\nThe canary is kept.\n"
	// A second concept links to the first: a link written to the base is an edge of its own.
	const linked = "---\ntype: Note\n---\n# Second\n\nSee [the first](first.md).\n"
	for slug, writer := range map[string]*service.Service{"inhome": plain, "own": svc} {
		_, _, err := writer.PutConcept(ctx, tok, slug, "a/first", content)
		require.NoError(t, err)
		_, _, err = writer.PutConcept(ctx, tok, slug, "a/second", linked)
		require.NoError(t, err)
	}
	figures := func(svc *service.Service) map[string]service.BundleInfo {
		rows, err := svc.ListBundles(ctx)
		require.NoError(t, err)
		out := map[string]service.BundleInfo{}
		for _, r := range rows {
			out[r.Slug] = r
		}
		return out
	}
	before := spy.lists
	figured := figures(svc)
	own, inhome := figured["own"], figured["inhome"]
	assert.Equal(t, before+1, spy.lists, "the home's listing once; the base's database is asked by its own store")
	assert.Equal(t, int64(2), own.Concepts, "the base's concepts are counted in its database")
	assert.Positive(t, own.Chunks)
	assert.Equal(t, inhome.Concepts, own.Concepts, "the same text: the same figures as the home's base")
	assert.Equal(t, inhome.Chunks, own.Chunks)
	assert.Equal(t, int64(1), own.Links, "the base's edges are counted in its database")
	assert.Equal(t, inhome.Links, own.Links, "the same link: the same figure as the home's base")
	stats, err := svc.Stats(ctx)
	require.NoError(t, err)
	require.Len(t, stats.Bundles, 2)
	for _, row := range stats.Bundles {
		assert.Equal(t, int64(2), row.Concepts, row.Slug)
		assert.Equal(t, int64(1), row.Links, row.Slug)
	}

	b, err := s.home.GetBundle(ctx, "own")
	require.NoError(t, err)
	require.NoError(t, s.home.DropDatabase(ctx, b.Database))
	own = figures(svc)["own"]
	assert.Zero(t, own.Concepts, "a database that cannot be opened leaves the home's zeros")
	assert.Zero(t, own.Links)
	assert.Contains(t, logs.String(), "base=own", "the log names the base")
	assert.Equal(t, "own", own.Slug, "the base's row stands in the registry")

	// With the setting off the listing is the home's one request, whatever a row of the registry names.
	offSpy := &registrySpy{Store: s.home}
	off, err := doorConfig(s.p.URL).NewService(offSpy, nil, slog.Default())
	require.NoError(t, err)
	rows, err := off.ListBundles(ctx)
	require.NoError(t, err)
	assert.Len(t, rows, 2)
	assert.Equal(t, 1, offSpy.lists, "one request: the home's listing")
}

// With the setting on, the pulse of the change feed asks every database a base of the caller's lives in: a write in
// the home and one in a base's own database the same day — the day's total is their sum —, the registry is read once,
// a token's restriction holds in every database asked, and a database that cannot be opened leaves the others' ticks
// and is named in the log. With the setting off the home's store alone is asked: the registry is not read.
func TestWithTheSettingOnThePulseCountsEveryBaseTheTokenMayRead(t *testing.T) {
	s := ownBaseOf(t)
	var logs bytes.Buffer
	on := doorConfig(s.p.URL)
	on.DatabasePerBase = true
	spy := &registrySpy{Store: s.home}
	svc, err := on.NewService(spy, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	plain, err := doorConfig(s.p.URL).NewService(s.home, nil, slog.Default())
	require.NoError(t, err)
	ctx := t.Context()
	tok := &store.Token{ID: "tok-own", Name: "root", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const content = "---\ntype: Note\n---\nThe canary is kept.\n"
	_, _, err = plain.PutConcept(ctx, tok, "inhome", "a/first", content)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, tok, "own", "a/first", content)
	require.NoError(t, err)
	own, err := s.home.GetBundle(ctx, "own")
	require.NoError(t, err)

	today := func(svc *service.Service, tok *store.Token) int {
		t.Helper()
		days, err := svc.ChangesByDay(ctx, tok, 1, time.Now())
		require.NoError(t, err)
		require.Len(t, days.Days, 1)
		return days.Days[0].Total
	}
	assert.Equal(t, 2, today(svc, tok), "a write in each database: the day's total is their sum")
	assert.Equal(t, 1, spy.lists, "the registry is read once a read")
	narrow := &store.Token{ID: "tok-narrow", Name: "narrow", Scopes: []string{store.ScopeRead}, BundleIDs: []string{own.ID}}
	assert.Equal(t, 1, today(svc, narrow), "the restriction holds in every database asked")

	require.NoError(t, s.home.DropDatabase(ctx, own.Database))
	assert.Equal(t, 1, today(svc, tok), "a database that cannot be opened: the others answer")
	assert.Contains(t, logs.String(), "cannot be opened")
	assert.Contains(t, logs.String(), "base=own", "the log names the base")

	off, err := doorConfig(s.p.URL).NewService(spy, nil, slog.Default())
	require.NoError(t, err)
	before := spy.lists
	assert.Equal(t, 1, today(off, tok), "the home's feed alone")
	assert.Equal(t, before, spy.lists, "the registry is not read with the setting off")
}
