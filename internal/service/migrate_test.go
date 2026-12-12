package service

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// The plan picks from the registry's listing, in its order: every base when nothing is named; the named ones in the
// registry's order, a repeat once; an unknown slug is refused, the first as given.
func TestBasesNamedPicksInTheRegistryOrder(t *testing.T) {
	rows := []store.BundleWithCount{
		{ID: "b1", Slug: "alpha"},
		{ID: "b2", Slug: "beta"},
		{ID: "b3", Slug: "gamma"},
	}
	cases := []struct {
		name    string
		slugs   []string
		want    []string
		unknown string
	}{
		{name: "every base, in the registry's order", want: []string{"alpha", "beta", "gamma"}},
		{name: "the named, in the registry's order", slugs: []string{"gamma", "alpha"}, want: []string{"alpha", "gamma"}},
		{name: "a repeat is asked for once", slugs: []string{"beta", "beta"}, want: []string{"beta"}},
		{name: "an unknown slug, the first as given", slugs: []string{"nowhere", "alpha", "nothing"}, unknown: "nowhere"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := basesNamed(rows, tc.slugs)
			if tc.unknown != "" {
				require.ErrorIs(t, err, ErrNoBundle)
				assert.Contains(t, err.Error(), tc.unknown)
				return
			}
			require.NoError(t, err)
			slugs := make([]string, 0, len(got))
			for _, b := range got {
				slugs = append(slugs, b.Slug)
			}
			assert.Equal(t, tc.want, slugs)
		})
	}
}

// With the setting off the move is refused before anything is read — the service has no store, so a read would not
// answer — and the refusal names the setting. With the setting on and no opener of a base's database, nothing is
// read either.
func TestMigrateBasesIsRefusedWhileTheSettingIsOff(t *testing.T) {
	svc := &Service{cfg: Config{}}
	_, err := svc.MigrateBases(t.Context(), "cli:migrate-bases", nil, false)
	require.ErrorIs(t, err, ErrPerBaseOff)
	assert.Contains(t, err.Error(), "CAPSA_DATABASE_PER_BASE")

	svc = &Service{cfg: Config{DatabasePerBase: true}}
	_, err = svc.MigrateBases(t.Context(), "cli:migrate-bases", nil, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no opener")
}

// noteOf is a concept of a base of an older installation.
func noteOf(slug, path string) string {
	return "---\ntype: Note\n---\n# " + slug + " " + path + "\n\nA note of the home.\n"
}

// exportOf is the OKF export of a base: every file's bytes by its relative name.
func exportOf(t *testing.T, svc *Service, slug string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	_, err := svc.ExportBundle(t.Context(), slug, dir, false)
	require.NoError(t, err)
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		out[rel] = string(raw)
		return nil
	}))
	require.NotEmpty(t, out)
	return out
}

// homeConcepts is how many concepts of a base the home holds.
func homeConcepts(t *testing.T, home store.Store, slug string) int {
	t.Helper()
	contents, err := home.ListConceptContents(t.Context(), slug)
	require.NoError(t, err)
	return len(contents)
}

// An older installation holds its bases in the home. The dry run answers the plan — a base, its rows by table, the
// database it would take — and writes nothing; the applied run moves each base into a database of its own, and the
// OKF export is the same bytes before and after. A base named by its slug moves alone; one that has a database is
// named and left, and a second run moves nothing. A write after the move lands in the base's database.
func TestMigrateBasesMovesTheHomesBasesIntoADatabaseEach(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	standTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	slugs := []string{"older-a", "older-b"}
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, slug := range slugs {
		_, err := older.CreateBundle(ctx, "agent", slug, "Older "+slug, "d")
		require.NoError(t, err)
		for _, path := range []string{"notes/one", "notes/two"} {
			_, _, err := older.PutConcept(ctx, writer, slug, path, noteOf(slug, path))
			require.NoError(t, err)
		}
	}
	before := map[string]map[string]string{}
	for _, slug := range slugs {
		before[slug] = exportOf(t, older, slug)
	}
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() {
		_ = svc.CloseBaseStores()
		for _, slug := range slugs {
			b, err := home.GetBundle(context.Background(), slug)
			if err == nil && b.Database != "" {
				_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+b.Database+`" WITH (FORCE)`)
			}
		}
	})
	const actor = "cli:migrate-bases"

	// The dry run: the plan of both bases, in the registry's order, and nothing written.
	plan, err := svc.MigrateBases(ctx, actor, nil, false)
	require.NoError(t, err)
	assert.False(t, plan.Apply)
	assert.True(t, plan.Complete)
	assert.Zero(t, plan.Moved)
	require.Len(t, plan.Bases, len(slugs))
	for i, slug := range slugs {
		b := &plan.Bases[i]
		assert.Equal(t, slug, b.Bundle)
		assert.Equal(t, MovePlanned, b.State)
		assert.Equal(t, int64(2), b.Rows["concepts"], "the rows by table are the home's")
		assert.Positive(t, b.Rows["chunks"])
		assert.Positive(t, b.Rows["audit_log"])
		assert.Zero(t, b.Head, "a plan has no number yet")
		stands, err := home.HasDatabase(ctx, b.Database)
		require.NoError(t, err)
		assert.False(t, stands, "a dry run makes no database")
	}
	// An unknown slug moves nothing, and no database stands after it.
	_, err = svc.MigrateBases(ctx, actor, []string{slugs[0], "nowhere"}, true)
	require.ErrorIs(t, err, ErrNoBundle)
	assert.Equal(t, 2, homeConcepts(t, home, slugs[0]), "the base named before the unknown slug is not moved")

	// One base by name.
	named, err := svc.MigrateBases(ctx, actor, slugs[1:], true)
	require.NoError(t, err)
	require.True(t, named.Complete)
	assert.Equal(t, 1, named.Moved)
	require.Len(t, named.Bases, 1)
	assert.Equal(t, MoveDone, named.Bases[0].State)
	assert.Equal(t, int64(2), named.Bases[0].Rows["concepts"])
	assert.Positive(t, named.Bases[0].Head, "the move's row has a number above the home's rows")
	assert.Equal(t, before[slugs[1]], exportOf(t, svc, slugs[1]), "the export is the same bytes after the move")
	assert.Zero(t, homeConcepts(t, home, slugs[1]), "the home forgot the base")
	audit := mustAudit(t, home, baseMigrateAction, slugs[1])
	assert.Equal(t, actor, audit.Actor)
	assert.Contains(t, string(audit.Detail), `"database": `+strconv.Quote(named.Bases[0].Database))

	// The dry run names the base that has a database and plans the other; the applied run moves one and leaves one.
	plan, err = svc.MigrateBases(ctx, actor, nil, false)
	require.NoError(t, err)
	require.Len(t, plan.Bases, 2)
	assert.Equal(t, MovePlanned, plan.Bases[0].State)
	assert.Equal(t, MoveHas, plan.Bases[1].State)
	assert.Equal(t, named.Bases[0].Database, plan.Bases[1].Database, "a base that has a database is named by it")
	rest, err := svc.MigrateBases(ctx, actor, nil, true)
	require.NoError(t, err)
	assert.Equal(t, 1, rest.Moved)
	assert.Equal(t, MoveDone, rest.Bases[0].State)
	assert.Equal(t, MoveHas, rest.Bases[1].State)

	// A second run over everything moves nothing.
	again, err := svc.MigrateBases(ctx, actor, nil, true)
	require.NoError(t, err)
	assert.True(t, again.Complete)
	assert.Zero(t, again.Moved)
	for _, b := range again.Bases {
		assert.Equal(t, MoveHas, b.State)
		assert.NotEmpty(t, b.Database)
	}
	for _, slug := range slugs {
		assert.Equal(t, before[slug], exportOf(t, svc, slug), "the export is the same bytes after the move")
		assert.Zero(t, homeConcepts(t, home, slug), "the home holds none of its concepts")
	}

	// A write after the move lands in the base's database, and a read answers from it.
	view, _, err := svc.PutConcept(ctx, writer, slugs[0], "notes/after", noteOf(slugs[0], "after"))
	require.NoError(t, err)
	require.NotNil(t, view)
	assert.Zero(t, homeConcepts(t, home, slugs[0]))
	read, err := svc.GetConcept(ctx, &store.Token{Scopes: []string{store.ScopeRead}}, slugs[0], "notes/after")
	require.NoError(t, err, "the concept written after the move is answered from the base's database")
	assert.Equal(t, view.Version, read.Version)
}

// A role without CREATEDB moves nothing: refused before the first move, naming the grant an administrator runs. The
// dry run answers its plan all the same, for it asks no right.
func TestMigrateBasesIsRefusedByARoleWithoutCREATEDB(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err := older.CreateBundle(ctx, "agent", "older", "", "")
	require.NoError(t, err)
	_, _, err = older.PutConcept(ctx, writer, "older", "notes/one", noteOf("older", "one"))
	require.NoError(t, err)

	// The role logs in with no password: the server of the tests trusts every local role.
	const limited = "capsa_migrate_limited"
	_, err = db.ExecContext(ctx, `CREATE ROLE "capsa_migrate_limited" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`)
	require.NoError(t, err)
	for _, grant := range []string{
		`GRANT ALL ON ALL TABLES IN SCHEMA public TO "capsa_migrate_limited"`,
		`GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO "capsa_migrate_limited"`,
		`GRANT USAGE ON SCHEMA public TO "capsa_migrate_limited"`,
	} {
		_, err = db.ExecContext(ctx, grant)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP OWNED BY "capsa_migrate_limited"`)
		_, _ = db.ExecContext(context.Background(), `DROP ROLE "capsa_migrate_limited"`)
	})
	asRole, err := url.Parse(dsn)
	require.NoError(t, err)
	asRole.User = url.User(limited)
	theirs := teststore.StoreOnDSN(t, asRole.String())
	svc := New(theirs, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: asRole.String()})

	plan, err := svc.MigrateBases(ctx, "cli:migrate-bases", nil, false)
	require.NoError(t, err, "the dry run asks no right")
	require.Len(t, plan.Bases, 1)

	moved, err := svc.MigrateBases(ctx, "cli:migrate-bases", nil, true)
	require.ErrorIs(t, err, ErrNoCreatedB)
	assert.Contains(t, err.Error(), "ALTER ROLE "+limited+" CREATEDB")
	require.NotNil(t, moved, "the document of the stopped run answers how far it went")
	assert.True(t, moved.Complete, "nothing moved: nothing stands half-way")
	assert.Zero(t, moved.Moved)
	assert.Empty(t, moved.Bases)
	b, err := home.GetBundle(ctx, "older")
	require.NoError(t, err)
	assert.Empty(t, b.Database, "the registry names no database")
	assert.Equal(t, 1, homeConcepts(t, home, "older"))
}

// waitForWaiters blocks until at least n sessions of this database wait on a lock: the statements the test sent have
// reached the row it holds. It fails the test when they do not in time. Who waits is read from pg_locks — never from
// a sleep.
func waitForWaiters(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var waiting int
		err := db.QueryRowContext(t.Context(), `SELECT count(DISTINCT l.pid) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND a.datname = current_database()`).Scan(&waiting)
		require.NoError(t, err)
		if waiting >= n {
			return
		}
		require.True(t, time.Now().Before(deadline), "no session waited on the row")
		time.Sleep(20 * time.Millisecond)
	}
}

// A write that comes while its base is moved waits for the move and lands in the base's database — a single
// concept's and a list's: the move's transaction holds the registry's row, the write waits at that row behind it,
// and when the move has committed the write is read and decided again in the database the registry names. Nothing
// lands in the home. The order is made by locks alone — a transaction of the test's own holds the row first, the
// move queues at it, the write behind the move.
func TestAWriteThatWaitsForABaseMoveLandsInTheBasesDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	cases := []struct {
		name  string
		slug  string
		write func(ctx context.Context, slug string) error
	}{
		{name: "a single write", slug: "older-single", write: func(ctx context.Context, slug string) error {
			_, _, err := svc.PutConcept(ctx, writer, slug, "notes/after", noteOf(slug, "after"))
			return err
		}},
		{name: "a list", slug: "older-list", write: func(ctx context.Context, slug string) error {
			_, err := svc.PutConcepts(ctx, writer, slug, []ConceptWrite{{Path: "notes/after", Content: noteOf(slug, "after")}})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			b, err := older.CreateBundle(ctx, "agent", tc.slug, "", "")
			require.NoError(t, err)
			_, _, err = older.PutConcept(ctx, writer, tc.slug, "notes/one", noteOf(tc.slug, "one"))
			require.NoError(t, err)
			t.Cleanup(func() {
				_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.DatabaseName(b.ID, b.Slug)+`" WITH (FORCE)`)
			})

			// The registry's row is held by a transaction of the test's own.
			held, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = held.Rollback() })
			var id string
			require.NoError(t, held.QueryRowContext(ctx, `SELECT id FROM bundles WHERE id = $1 FOR UPDATE`, b.ID).Scan(&id))

			moved := make(chan error, 1)
			go func() {
				_, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{tc.slug}, true)
				moved <- err
			}()
			waitForWaiters(t, db, 1)

			written := make(chan error, 1)
			go func() { written <- tc.write(ctx, tc.slug) }()
			waitForWaiters(t, db, 2)
			assert.Equal(t, 1, homeConcepts(t, home, tc.slug), "nothing moved and nothing landed while the row is held")

			require.NoError(t, held.Commit())
			require.NoError(t, <-moved)
			require.NoError(t, <-written)

			assert.Zero(t, homeConcepts(t, home, tc.slug), "nothing of the base is left in the home")
			repo, err := svc.storeOfSlug(ctx, tc.slug)
			require.NoError(t, err)
			contents, err := repo.ListConceptContents(ctx, tc.slug)
			require.NoError(t, err)
			assert.Len(t, contents, 2, "the concept that moved and the one written behind the move stand in the base's database")
		})
	}
}

// A task's claim — one named and the queue's — and a lease's renewal that come while their base is moved wait for
// the move and land in the base's database: the store answers ErrMoved at the registry's row, and the service makes
// the write again where the registry names. The order is made by locks alone, as the write's above.
func TestATasksClaimAndRenewalThatWaitForABaseMoveLandInTheBasesDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	worker := token(t, svc, store.ScopeWrite)
	cases := []struct {
		name    string
		slug    string
		claimed bool
		rank    int64 // the rank a reorder gives; a task not reordered keeps the rank its creation gave it
		wait    func(ctx context.Context, slug string) error
	}{
		{name: "a claim", slug: "older-claim", wait: func(ctx context.Context, slug string) error {
			_, err := svc.ClaimTask(ctx, worker, slug, "tasks/one", "")
			return err
		}},
		{name: "the queue's claim", slug: "older-next", wait: func(ctx context.Context, slug string) error {
			_, err := svc.ClaimNextTask(ctx, worker, slug, "", "")
			return err
		}},
		{name: "a renewal", slug: "older-renew", claimed: true, wait: func(ctx context.Context, slug string) error {
			_, err := svc.RenewTask(ctx, worker, slug, "tasks/one", "")
			return err
		}},
		{name: "a reorder", slug: "older-reorder", rank: 50_000, wait: func(ctx context.Context, slug string) error {
			rank := int64(50_000)
			_, err := svc.ReorderTask(ctx, worker, slug, "tasks/one", ReorderInput{Rank: &rank})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			b, err := older.CreateBundle(ctx, "agent", tc.slug, "", "")
			require.NoError(t, err)
			_, err = svc.TaskCreate(ctx, worker, tc.slug, TaskInput{Path: "tasks/one", Title: "one", Body: "do one"})
			require.NoError(t, err)
			if tc.claimed {
				_, err = svc.ClaimTask(ctx, worker, tc.slug, "tasks/one", "")
				require.NoError(t, err)
			}
			t.Cleanup(func() {
				_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.DatabaseName(b.ID, b.Slug)+`" WITH (FORCE)`)
			})

			// The registry's row is held by a transaction of the test's own; the move queues at it, the write behind.
			held, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = held.Rollback() })
			var id string
			require.NoError(t, held.QueryRowContext(ctx, `SELECT id FROM bundles WHERE id = $1 FOR UPDATE`, b.ID).Scan(&id))

			moved := make(chan error, 1)
			go func() {
				_, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{tc.slug}, true)
				moved <- err
			}()
			waitForWaiters(t, db, 1)

			waited := make(chan error, 1)
			go func() { waited <- tc.wait(ctx, tc.slug) }()
			waitForWaiters(t, db, 2)
			assert.Equal(t, 1, homeConcepts(t, home, tc.slug), "nothing landed while the row is held")

			require.NoError(t, held.Commit())
			require.NoError(t, <-moved)
			require.NoError(t, <-waited)

			// Nothing of the base is left in the home.
			assert.Zero(t, homeConcepts(t, home, tc.slug), "nothing of the base is left in the home")
			if tc.rank == 0 {
				// The lease is held in the base's database: another claim of the task is refused there, and the
				// holder's renewal is granted.
				_, err = svc.ClaimTask(ctx, worker, tc.slug, "tasks/one", "")
				assert.ErrorIs(t, err, ErrTaskClaimed, "the lease stands in the base's database")
				_, err = svc.RenewTask(ctx, worker, tc.slug, "tasks/one", "")
				assert.NoError(t, err, "the holder renews it in the base's database")
				return
			}
			// The rank stands in the base's database, and the task is still open there.
			current, err := svc.bundle(ctx, tc.slug)
			require.NoError(t, err)
			repo, err := svc.storeOf(ctx, current)
			require.NoError(t, err)
			rows, err := repo.ListConceptsByType(ctx, tc.slug, okf.TaskType, store.TypedQuery{})
			require.NoError(t, err)
			require.Len(t, rows, 1, "the task stands in the base's database")
			require.NotNil(t, rows[0].Rank)
			assert.Equal(t, tc.rank, *rows[0].Rank, "the rank the move waited for")
		})
	}
}

// movedDuringPass is a store of the registry's two bases for the relink pass, with no server under it: a method it
// does not name was never asked. The first was moved into a database of its own before the pass reached it, so the
// home's store answers ErrMoved for it; it names the bundles the pass asked, in its order.
type movedDuringPass struct {
	store.Store
	linked []string
}

func (m *movedDuringPass) ListBundles(context.Context, string) ([]store.BundleWithCount, error) {
	return []store.BundleWithCount{
		{ID: "moved", Slug: "moved", CreatedAt: time.Now()},
		{ID: "kept", Slug: "kept", CreatedAt: time.Now()},
	}, nil
}

func (m *movedDuringPass) RelinkBundle(_ context.Context, slug, _ string, _ func(store.RelinkSource) ([]store.LinkInput, error), _ ...store.SendOption) (int, error) {
	m.linked = append(m.linked, slug)
	if slug == "moved" {
		return 0, fmt.Errorf("relink bundle: %w", store.ErrMoved)
	}
	return 2, nil
}

// The relink pass goes past a base that was moved while it ran: the home's store answers ErrMoved for it, the pass
// skips it — the next start links it again in its database — and ends without an error, counting what it linked.
func TestTheRelinkPassGoesPastABaseMovedMeanwhile(t *testing.T) {
	pass := &movedDuringPass{}
	svc := New(pass, nil, slog.Default(), Config{})
	bundles, edges, err := svc.RelinkAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"moved", "kept"}, pass.linked)
	assert.Equal(t, 1, bundles, "the base that moved is not counted as linked")
	assert.Equal(t, 2, edges)
}
