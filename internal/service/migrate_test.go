package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// A base named is resolved from the registry by its slug — one read each — and the named answer in the registry's
// order, by slug; a repeat once; an unknown slug is refused, the first as given.
func TestBasesNamedResolvesEachByItsSlug(t *testing.T) {
	bySlug := map[string]store.Bundle{"alpha": {ID: "b1", Slug: "alpha"}, "beta": {ID: "b2", Slug: "beta"}, "gamma": {ID: "b3", Slug: "gamma"}}
	var reads []string
	resolve := func(_ context.Context, slug string) (*store.Bundle, error) {
		reads = append(reads, slug)
		b, ok := bySlug[slug]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
		}
		return &b, nil
	}
	slugs := func(bases []store.Bundle) []string {
		out := make([]string, 0, len(bases))
		for _, b := range bases {
			out = append(out, b.Slug)
		}
		return out
	}

	got, err := basesNamed(t.Context(), []string{"gamma", "alpha"}, resolve)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "gamma"}, slugs(got), "the named, in the registry's order")
	got, err = basesNamed(t.Context(), []string{"beta", "beta"}, resolve)
	require.NoError(t, err)
	assert.Equal(t, []string{"beta"}, slugs(got), "a repeat is asked for once")
	assert.Equal(t, []string{"gamma", "alpha", "beta"}, reads, "a base is read from the registry once, by its slug")

	_, err = basesNamed(t.Context(), []string{"nowhere", "alpha", "nothing"}, resolve)
	require.ErrorIs(t, err, ErrNoBundle)
	assert.Contains(t, err.Error(), "nowhere", "the first unknown, as given")
}

// registryPastTheListing is a store whose listing refuses, as the listing of a registry of more than ten thousand
// bases does, with no server under it: a run that goes through the listing fails, and a method it does not name was
// never asked. The registry is read by slug and by pages, as the store reads it; every read is named in its order.
type registryPastTheListing struct {
	store.Store
	bases []store.Bundle
	reads []string
}

func (r *registryPastTheListing) ListBundles(context.Context, string) ([]store.BundleWithCount, error) {
	r.reads = append(r.reads, "listing")
	return nil, fmt.Errorf("list bundles: %w", store.ErrListingBounded)
}

func (r *registryPastTheListing) GetBundle(_ context.Context, slug string) (*store.Bundle, error) {
	r.reads = append(r.reads, "slug "+slug)
	for i := range r.bases {
		if r.bases[i].Slug == slug {
			return &r.bases[i], nil
		}
	}
	return nil, store.ErrNotFound
}

func (r *registryPastTheListing) BundlesAfter(_ context.Context, after string, limit int) ([]store.Bundle, string, error) {
	r.reads = append(r.reads, "page "+after)
	var page []store.Bundle
	for i := range r.bases {
		if r.bases[i].Slug > after {
			page = append(page, r.bases[i])
		}
	}
	if len(page) > limit {
		return page[:limit], page[limit-1].Slug, nil
	}
	return page, "", nil
}

// A run of the move never goes through the listing, which counts every base of the home and refuses past ten
// thousand: a registry that large has bases to move, a named one included. A base named is read from the registry
// by its slug; none named, the registry is read a page at a time, every row once and in its order.
func TestTheMovesBasesAreReadWithoutTheListing(t *testing.T) {
	bases := make([]store.Bundle, 0, 1201)
	for i := range 1201 {
		bases = append(bases, store.Bundle{ID: "id-" + strconv.Itoa(i), Slug: fmt.Sprintf("b%04d", i)})
	}
	registry := &registryPastTheListing{bases: bases}
	svc := &Service{repo: registry}
	ctx := t.Context()

	named, err := svc.basesOfHome(ctx, []string{"b0002", "b0000", "b0000"})
	require.NoError(t, err)
	require.Len(t, named, 2)
	assert.Equal(t, []string{"b0000", "b0002"}, []string{named[0].Slug, named[1].Slug}, "the named, in the registry's order")
	assert.Equal(t, []string{"slug b0002", "slug b0000"}, registry.reads, "each named base is read by its slug; the listing is never asked")

	registry.reads = nil
	every, err := svc.basesOfHome(ctx, nil)
	require.NoError(t, err)
	require.Len(t, every, 1201, "every row once")
	assert.Equal(t, []string{"b0000", "b1200"}, []string{every[0].Slug, every[1200].Slug})
	assert.Equal(t, []string{"page ", "page b0499", "page b0999"}, registry.reads, "three pages, each begun after the last row of the one before")

	registry.reads = nil
	_, err = svc.basesOfHome(ctx, []string{"nowhere"})
	assert.ErrorIs(t, err, ErrNoBundle, "an unknown slug answers as an unknown bundle, with no listing asked")
	assert.Equal(t, []string{"slug nowhere"}, registry.reads)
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
	teststore.StandTemplate(t, db, dsn)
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
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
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
	audit := mustAudit(t, home, store.ActionBundleMigrate, slugs[1])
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
	svc := New(theirs, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: asRole.String()})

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
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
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
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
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
			_, err := svc.RenewTask(ctx, worker, slug, "tasks/one")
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
				_, err = svc.RenewTask(ctx, worker, tc.slug, "tasks/one")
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

// moveAfterRead is the home's store of a renewal whose base moves between the task's read and the renewal: with the
// seam armed, the first concept it reads is answered from the home, and the move is committed before the caller
// gets that answer. It names, for the test, what the home's store answered the renewal.
type moveAfterRead struct {
	store.Store
	armed    atomic.Bool
	moved    func() error
	answered error
}

func (m *moveAfterRead) GetConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	c, err := m.Store.GetConceptOf(ctx, b, path)
	if err == nil && m.armed.CompareAndSwap(true, false) {
		err = m.moved()
	}
	return c, err
}

func (m *moveAfterRead) RenewTaskLease(ctx context.Context, baseID string, conceptID int64, tokenID string, lease time.Duration) (store.TaskLease, bool, error) {
	got, ok, err := m.Store.RenewTaskLease(ctx, baseID, conceptID, tokenID, lease)
	m.answered = err
	return got, ok, err
}

// A renewal whose base moved between the task's read and the renewal itself: the move commits after the service read
// the task from the home, and nothing of the concept is left there for the store to find the base by. The home's
// store answers ErrMoved at the registry's row — the base's, read by its id —, and the renewal is made in the base's
// database: the lease there is longer than it was. Before, the store read the task as gone and the renewal answered
// ErrTaskNotClaimed: a lease lost in the window of a move.
func TestARenewalWhoseBaseMovedAfterTheTasksReadIsMadeInTheBasesDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	const slug = "older-window"
	b, err := older.CreateBundle(t.Context(), "agent", slug, "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	seam := &moveAfterRead{Store: home}
	svc := New(seam, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	worker := token(t, svc, store.ScopeWrite)
	ctx := t.Context()
	_, err = svc.TaskCreate(ctx, worker, slug, TaskInput{Path: "tasks/one", Title: "one", Body: "do one"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(ctx, worker, slug, "tasks/one", "")
	require.NoError(t, err)
	leases, err := home.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, leases, 1)
	claimed := leases[0]

	// The seam: the move is committed between the task's read and the renewal.
	seam.armed.Store(true)
	seam.moved = func() error {
		_, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{slug}, true)
		return err
	}
	_, err = svc.RenewTask(ctx, worker, slug, "tasks/one")
	require.NoError(t, err, "the renewal is made again in the base's database, never answered as a lease lost")
	require.ErrorIs(t, seam.answered, store.ErrMoved, "the home's store named the move, with no concept of the base left to find it by")
	assert.Zero(t, homeConcepts(t, home, slug))

	// The lease stands in the base's database, and it is the longer one the renewal wrote there.
	current, err := svc.bundle(ctx, slug)
	require.NoError(t, err)
	repo, err := svc.storeOf(ctx, current)
	require.NoError(t, err)
	leases, err = repo.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, leases, 1, "the lease stands in the base's database")
	assert.Equal(t, worker.ID, leases[0].TokenID, "the same holder's")
	assert.True(t, leases[0].LeaseUntil.After(claimed.LeaseUntil), "renewed there")
}

// storeOfMoved is the base's row as the registry stands now, and the store of the database it names.
func storeOfMoved(ctx context.Context, svc *Service, slug string) (*store.Bundle, store.Store, error) {
	current, err := svc.bundle(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	repo, err := svc.storeOf(ctx, current)
	return current, repo, err
}

// moveAfterLease is the home's store of a transition that ends in a lease's release — a release of its own, a
// completion, a failure —, with the seam armed on the task's lease: the service reads the task and its lease from
// the home, and the move is committed before the caller gets the lease's answer. It names, for the test, what the
// home's store answered the release.
type moveAfterLease struct {
	store.Store
	armed    atomic.Bool
	moved    func() error
	answered error
}

func (m *moveAfterLease) GetTaskLease(ctx context.Context, conceptID int64) (store.TaskLease, bool, error) {
	lease, has, err := m.Store.GetTaskLease(ctx, conceptID)
	if err == nil && m.armed.CompareAndSwap(true, false) {
		err = m.moved()
	}
	return lease, has, err
}

func (m *moveAfterLease) ReleaseTaskLease(ctx context.Context, baseID string, conceptID int64, tokenID string) (bool, error) {
	gone, err := m.Store.ReleaseTaskLease(ctx, baseID, conceptID, tokenID)
	m.answered = err
	return gone, err
}

// A lease's release after its base moved between the task's read and the release — a release of its own, a
// completion and a failure alike. The move commits after the service read the task and its lease from the home; the
// status is written in the base's database, and the home's store answers ErrMoved at the registry's row — the
// base's, read by its id, with no concept left to find it by —, so the lease is released there too. Before, the
// store read the task as gone and answered "nothing released": the lease stood live in the base's database until
// it ran out, and the task — open again — could not be claimed meanwhile.
func TestALeaseIsReleasedInTheBasesDatabaseWhenItsBaseMovedAfterTheTasksRead(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	seam := &moveAfterLease{Store: home}
	svc := New(seam, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	worker := token(t, svc, store.ScopeWrite)
	cases := []struct {
		name       string
		slug       string
		status     string // what the transition writes
		transition func(ctx context.Context, slug string) error
	}{
		{name: "a release", slug: "window-release", status: okf.TaskOpen, transition: func(ctx context.Context, slug string) error {
			_, err := svc.ReleaseTask(ctx, worker, slug, "tasks/one")
			return err
		}},
		{name: "a completion", slug: "window-complete", status: okf.TaskDone, transition: func(ctx context.Context, slug string) error {
			_, err := svc.CompleteTask(ctx, worker, slug, "tasks/one")
			return err
		}},
		{name: "a failure", slug: "window-fail", status: okf.TaskFailed, transition: func(ctx context.Context, slug string) error {
			_, err := svc.FailTask(ctx, worker, slug, "tasks/one", "it did not work")
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			b, err := older.CreateBundle(ctx, "agent", tc.slug, "", "")
			require.NoError(t, err)
			teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
			_, err = svc.TaskCreate(ctx, worker, tc.slug, TaskInput{Path: "tasks/one", Title: "one", Body: "do one"})
			require.NoError(t, err)
			_, err = svc.ClaimTask(ctx, worker, tc.slug, "tasks/one", "")
			require.NoError(t, err)

			// The seam: the move is committed between the lease's read and the write.
			seam.armed.Store(true)
			seam.moved = func() error {
				_, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{tc.slug}, true)
				return err
			}
			require.NoError(t, tc.transition(ctx, tc.slug))
			require.ErrorIs(t, seam.answered, store.ErrMoved, "the home's store named the move, with no concept of the base left to find it by")
			assert.Zero(t, homeConcepts(t, home, tc.slug))

			// The status is the transition's and the lease is gone, in the base's database.
			_, repo, err := storeOfMoved(ctx, svc, tc.slug)
			require.NoError(t, err)
			leases, err := repo.ListTaskLeases(ctx, b.ID)
			require.NoError(t, err)
			assert.Empty(t, leases, "the lease is gone from the base's database")
			c, err := repo.GetConcept(ctx, b.ID, "tasks/one")
			require.NoError(t, err)
			assert.Equal(t, tc.status, c.Status, "written in the base's database")
			if tc.status == okf.TaskOpen {
				// Open and free: the next claim lands, and the one refused before the fix is not met.
				_, err = svc.ClaimTask(ctx, worker, tc.slug, "tasks/one", "")
				require.NoError(t, err)
			}
		})
	}
}

// moveAfterClaim is the home's store of a claim whose base moves between the lease's taking and the status write:
// with the seam armed, the claim is answered from the home, and the move is committed before the caller gets that
// answer. It names, for the test, what the home's store answered the release of the lease.
type moveAfterClaim struct {
	store.Store
	armed    atomic.Bool
	moved    func() error
	answered error
}

func (m *moveAfterClaim) ClaimTaskRowBy(ctx context.Context, conceptID int64, tokenID string, who store.Claimant, lease time.Duration, opts ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	got, ok, err := m.Store.ClaimTaskRowBy(ctx, conceptID, tokenID, who, lease, opts...)
	if ok && err == nil && m.armed.CompareAndSwap(true, false) {
		err = m.moved()
	}
	return got, ok, err
}

func (m *moveAfterClaim) ReleaseTaskLease(ctx context.Context, baseID string, conceptID int64, tokenID string) (bool, error) {
	gone, err := m.Store.ReleaseTaskLease(ctx, baseID, conceptID, tokenID)
	m.answered = err
	return gone, err
}

// A claim whose base moved between the lease's taking and the status write: the lease is taken in the home and
// copied to the base's database with it, the task is gone from the home when the claim reads it again, and the
// claim is undone — the lease is released in the base's database, the home's store having named the move at the
// registry's row. The status is not written and the answer is the task's absence, once. Before, the release of the
// undo found nothing in the home: the lease stood live in the base's database and the task, open there, was refused
// as claimed until it ran out.
func TestAClaimUndoneAfterItsBaseMovedLeavesNoLeaseInTheBasesDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	const slug = "window-claim"
	b, err := older.CreateBundle(t.Context(), "agent", slug, "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	seam := &moveAfterClaim{Store: home}
	svc := New(seam, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	worker := token(t, svc, store.ScopeWrite)
	ctx := t.Context()
	_, err = svc.TaskCreate(ctx, worker, slug, TaskInput{Path: "tasks/one", Title: "one", Body: "do one"})
	require.NoError(t, err)

	// The seam: the move is committed between the lease's taking and the status write.
	seam.armed.Store(true)
	seam.moved = func() error {
		_, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{slug}, true)
		return err
	}
	_, err = svc.ClaimTask(ctx, worker, slug, "tasks/one", "")
	require.Error(t, err, "the status was not written: the task is gone from the home")
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorIs(t, seam.answered, store.ErrMoved, "the home's store named the move, with no concept of the base left to find it by")
	assert.Zero(t, homeConcepts(t, home, slug))

	// The task stands open in the base's database, and no lease holds it.
	_, repo, err := storeOfMoved(ctx, svc, slug)
	require.NoError(t, err)
	leases, err := repo.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	assert.Empty(t, leases, "the lease of the undone claim is gone from the base's database")
	c, err := repo.GetConcept(ctx, b.ID, "tasks/one")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, c.Status)
	claimed, err := svc.ClaimTask(ctx, worker, slug, "tasks/one", "")
	require.NoError(t, err, "open and free: the next claim lands in the base's database")
	assert.Equal(t, okf.TaskInProgress, claimed.Status)
}

// moveBeforeQueue is the home's store of the queue's claim, with the seam armed on it: the move is committed before
// the statement is sent to the home. It names, for the test, what the home's store answered.
type moveBeforeQueue struct {
	store.Store
	armed    atomic.Bool
	moved    func() error
	answered error
}

func (m *moveBeforeQueue) ClaimNextReadyTaskIn(ctx context.Context, b *store.Bundle, prefix, tokenID string, who store.Claimant, lease time.Duration, opts ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	if m.armed.CompareAndSwap(true, false) {
		m.moved()
	}
	got, ok, err := m.Store.ClaimNextReadyTaskIn(ctx, b, prefix, tokenID, who, lease, opts...)
	m.answered = err
	return got, ok, err
}

// A transition of a task in the window of a move — the move commits after the service chose the home's store and
// before the store's own statement — and what each leaves. A claim by its path finds no row to take in the home and
// is refused as claimed; a completion reads no lease in the home and is refused as not claimed: each answer is wrong
// for the one request and nothing is written, and the next request is served from the base's database. The queue's
// claim holds the base's row, which names a database then: the store answers ErrMoved and the claim is made again
// there at once. None leaves a lease live or a status unwritten past the caller's retry.
func TestATaskTransitionInTheWindowOfABaseMoveLeavesNothing(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	afterRead := &moveAfterRead{Store: home}
	beforeQueue := &moveBeforeQueue{Store: afterRead}
	svc := New(beforeQueue, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	worker := token(t, svc, store.ScopeWrite)
	cases := []struct {
		name       string
		slug       string
		claimed    bool                     // the task is claimed before the move
		move       func(moved func() error) // arms the seam
		transition func(ctx context.Context, slug string) error
		want       error // the answer of the request in the window; nil when it lands
		named      bool  // the home's store named the move
		after      func(t *testing.T, ctx context.Context, slug string)
	}{
		{name: "a claim by its path", slug: "window-by-path",
			move: func(moved func() error) { afterRead.armed.Store(true); afterRead.moved = moved },
			transition: func(ctx context.Context, slug string) error {
				_, err := svc.ClaimTask(ctx, worker, slug, "tasks/one", "")
				return err
			},
			want: ErrTaskClaimed,
			after: func(t *testing.T, ctx context.Context, slug string) {
				t.Helper()
				// No lease was taken; the next claim lands in the base's database.
				b, repo, err := storeOfMoved(ctx, svc, slug)
				require.NoError(t, err)
				leases, err := repo.ListTaskLeases(ctx, b.ID)
				require.NoError(t, err)
				assert.Empty(t, leases, "nothing is held")
				claimed, err := svc.ClaimTask(ctx, worker, slug, "tasks/one", "")
				require.NoError(t, err)
				assert.Equal(t, okf.TaskInProgress, claimed.Status)
			}},
		{name: "the queue's claim", slug: "window-queue", named: true,
			move: func(moved func() error) { beforeQueue.armed.Store(true); beforeQueue.moved = moved },
			transition: func(ctx context.Context, slug string) error {
				claimed, err := svc.ClaimNextTask(ctx, worker, slug, "", "")
				if err == nil {
					assert.Equal(t, "tasks/one", claimed.Path, "claimed in the base's database at once")
				}
				return err
			},
			after: func(t *testing.T, ctx context.Context, slug string) {
				t.Helper()
				// The task is held there: the queue answers nothing ready.
				claimed, err := svc.ClaimNextTask(ctx, worker, slug, "", "")
				require.NoError(t, err)
				assert.Nil(t, claimed, "nothing else is ready")
			}},
		{name: "a completion", slug: "window-close", claimed: true,
			move: func(moved func() error) { afterRead.armed.Store(true); afterRead.moved = moved },
			transition: func(ctx context.Context, slug string) error {
				_, err := svc.CompleteTask(ctx, worker, slug, "tasks/one")
				return err
			},
			want: ErrTaskNotClaimed,
			after: func(t *testing.T, ctx context.Context, slug string) {
				t.Helper()
				// Nothing was written in the window: the task is in progress still, under the lease the move took.
				b, repo, err := storeOfMoved(ctx, svc, slug)
				require.NoError(t, err)
				c, err := repo.GetConcept(ctx, b.ID, "tasks/one")
				require.NoError(t, err)
				assert.Equal(t, okf.TaskInProgress, c.Status)
				leases, err := repo.ListTaskLeases(ctx, b.ID)
				require.NoError(t, err)
				assert.Len(t, leases, 1, "the lease is where the move took it")
				_, err = svc.CompleteTask(ctx, worker, slug, "tasks/one")
				require.NoError(t, err, "the next request completes in the base's database")
				leases, err = repo.ListTaskLeases(ctx, b.ID)
				require.NoError(t, err)
				assert.Empty(t, leases, "and the lease is gone there")
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			b, err := older.CreateBundle(ctx, "agent", tc.slug, "", "")
			require.NoError(t, err)
			teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
			_, err = svc.TaskCreate(ctx, worker, tc.slug, TaskInput{Path: "tasks/one", Title: "one", Body: "do one"})
			require.NoError(t, err)
			if tc.claimed {
				_, err = svc.ClaimTask(ctx, worker, tc.slug, "tasks/one", "")
				require.NoError(t, err)
			}

			// The seam: the move is committed in the window.
			tc.move(func() error {
				_, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{tc.slug}, true)
				return err
			})
			err = tc.transition(ctx, tc.slug)
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want, "the answer in the window, once")
			}
			if tc.named {
				require.ErrorIs(t, beforeQueue.answered, store.ErrMoved, "the home's store named the move at the registry's row")
			}
			assert.Zero(t, homeConcepts(t, home, tc.slug), "the move stands: nothing of the base is left in the home")
			tc.after(t, ctx, tc.slug)
		})
	}
}

// moveAfterExpire is the home's store of the janitor's pass, with the seam armed on its step: the leases are
// expired in the home as they stand, and the move is committed before the janitor gets the tasks it read.
type moveAfterExpire struct {
	store.Store
	armed atomic.Bool
	moved func() error
}

func (m *moveAfterExpire) ExpireTaskLeases(ctx context.Context, limit int) ([]store.StaleTask, error) {
	stale, err := m.Store.ExpireTaskLeases(ctx, limit)
	if err == nil && m.armed.CompareAndSwap(true, false) {
		err = m.moved()
	}
	return stale, err
}

// The janitor's pass in the window of a move: a lease ran out, the janitor cleared it in the home, and the base
// moved before it wrote the task back. The task is gone from the home and nothing is written: the base's database
// holds it in progress and free — claimable —, and the next pass, which walks that database, writes it back to open.
// No lease stays live and no status stays unwritten past the janitor's own next pass.
func TestTheJanitorsPassAfterABaseMovedWritesTheTaskBackOnItsNextPass(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	const slug = "window-janitor"
	b, err := older.CreateBundle(t.Context(), "agent", slug, "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	seam := &moveAfterExpire{Store: home}
	svc := New(seam, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	worker := token(t, svc, store.ScopeWrite)
	ctx := t.Context()
	_, err = svc.TaskCreate(ctx, worker, slug, TaskInput{Path: "tasks/one", Title: "one", Body: "do one"})
	require.NoError(t, err)
	_, err = svc.ClaimTask(ctx, worker, slug, "tasks/one", "")
	require.NoError(t, err)
	// The lease ran out: its end is an hour back on the server's own clock.
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_until = now() - interval '1 hour' WHERE key = $1`, slug+"/tasks/one")
	require.NoError(t, err)

	// The seam: the move is committed between the janitor's clear and its write.
	seam.armed.Store(true)
	seam.moved = func() error {
		_, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{slug}, true)
		return err
	}
	released, err := svc.ReleaseExpiredTasks(ctx)
	require.NoError(t, err)
	assert.Zero(t, released, "the task was gone from the home before the janitor wrote it back")

	// In the base's database the task is in progress and free.
	_, repo, err := storeOfMoved(ctx, svc, slug)
	require.NoError(t, err)
	c, err := repo.GetConcept(ctx, b.ID, "tasks/one")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskInProgress, c.Status)
	leases, err := repo.ListTaskLeases(ctx, b.ID)
	require.NoError(t, err)
	assert.Empty(t, leases, "the janitor's clear of the home is in the copy")

	// The next pass walks the base's database and writes the task back.
	released, err = svc.ReleaseExpiredTasks(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, released)
	c, err = repo.GetConcept(ctx, b.ID, "tasks/one")
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, c.Status)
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

// moveAnswer is one run's answer as a goroutine of the test hands it back.
type moveAnswer struct {
	out *BasesMigration
	err error
}

// waiterOnLock blocks until one session of the database named waits on a lock of the kind named — an advisory lock in
// the home is a run waiting for the lock of the moves, a table's in a base's database a copy waiting at it —, told
// by the server's locks and never by a sleep. It fails the test when none waits in time, or when ended carries the
// run's answer first: the run went past where it had to wait.
func waiterOnLock(t *testing.T, db *sql.DB, database, kind string, ended <-chan moveAnswer) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var waiting int
		require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(DISTINCT l.pid) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND l.locktype = $1::text AND a.datname = $2::text`, kind, database).Scan(&waiting))
		if waiting == 1 {
			return
		}
		select {
		case a := <-ended:
			t.Fatalf("the run ended while a waiter was looked for: %+v, %v", a.out, a.err)
		default:
		}
		require.True(t, time.Now().Before(deadline), "no session waited on a "+kind+" lock in "+database)
		time.Sleep(20 * time.Millisecond)
	}
}

// One run of the move stands in an installation at a time: two runs — two stores of one home, as two processes are
// — start together. The first is held inside its copy by a transaction of the test's own, which holds a table of the
// database the copy writes; the second waits for the lock of the moves, told by the server's locks and never by a
// sleep, and drops nothing meanwhile — the first's database stands under its hands. When the first has ended the
// second reads the registry as it was left: the base has a database, it moves nothing. Without the lock the second
// would take the first's database as one that no base is registered in and drop it.
func TestOneRunOfTheBasesMoveStandsInAnInstallationAtATime(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	second := teststore.StoreOnDSN(t, dsn)
	ctx := t.Context()
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	const slug = "older-a"
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	_, err := older.CreateBundle(ctx, "agent", slug, "Older", "d")
	require.NoError(t, err)
	_, _, err = older.PutConcept(ctx, writer, slug, "notes/one", noteOf(slug, "notes/one"))
	require.NoError(t, err)
	before := exportOf(t, older, slug)
	b, err := home.GetBundle(ctx, slug)
	require.NoError(t, err)
	database := store.DatabaseName(b.ID, b.Slug)
	var homeDatabase string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&homeDatabase))
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+database+`" WITH (FORCE)`)
	})

	// The opener of both runs. The first to open the base's database has that database held from under it: before
	// the store is answered a transaction of the test's own takes a table the copy writes, and the copy waits there.
	let := make(chan *sql.Tx, 1)
	var opens atomic.Int32
	open := teststore.BaseOpener(t, dsn)
	opening := func(ctx context.Context, name string) (store.Store, error) {
		if opens.Add(1) == 1 {
			own, err := sql.Open("pgx", mustInDatabase(t, dsn, name))
			if err != nil {
				return nil, err
			}
			t.Cleanup(func() { _ = own.Close() })
			tx, err := own.BeginTx(ctx, nil)
			if err != nil {
				return nil, err
			}
			t.Cleanup(func() { _ = tx.Rollback() })
			if _, err := tx.ExecContext(ctx, `LOCK TABLE chunks IN ACCESS EXCLUSIVE MODE`); err != nil {
				return nil, err
			}
			let <- tx
		}
		return open(ctx, name)
	}
	cfg := Config{DatabasePerBase: true, OpenDatabase: opening, HomeURL: dsn}
	first, another := New(home, nil, logger, cfg), New(second, nil, logger, cfg)
	t.Cleanup(func() {
		_ = first.CloseBaseStores()
		_ = another.CloseBaseStores()
	})

	one := make(chan moveAnswer, 1)
	two := make(chan moveAnswer, 1)
	go func() {
		out, err := first.MigrateBases(ctx, "cli:migrate-bases", nil, true)
		one <- moveAnswer{out, err}
	}()
	// The first run is inside its copy: it waits at the table of the base's database that the test holds.
	held := <-let
	waiterOnLock(t, db, database, "relation", nil)
	var oid int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT oid FROM pg_database WHERE datname = $1`, database).Scan(&oid))
	go func() {
		out, err := another.MigrateBases(ctx, "cli:migrate-bases", nil, true)
		two <- moveAnswer{out, err}
	}()
	waiterOnLock(t, db, homeDatabase, "advisory", two)
	var stands int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pg_database WHERE datname = $1`, database).Scan(&stands))
	assert.EqualValues(t, 1, stands, "the first run's database stands while the second waits")
	// The first run ends its copy and its move; the second takes the lock and reads the registry.
	require.NoError(t, held.Rollback())
	moved := <-one
	require.NoError(t, moved.err)
	assert.True(t, moved.out.Complete)
	assert.Equal(t, 1, moved.out.Moved)
	assert.Empty(t, moved.out.Stopped)
	require.Len(t, moved.out.Bases, 1)
	assert.Equal(t, BaseMove{Bundle: slug, State: MoveDone, Database: database, Rows: moved.out.Bases[0].Rows, Head: moved.out.Bases[0].Head}, moved.out.Bases[0])
	waited := <-two
	require.NoError(t, waited.err)
	assert.Equal(t, &BasesMigration{Apply: true, Bases: []BaseMove{{Bundle: slug, State: MoveHas, Database: database}}, Moved: 0, Complete: true}, waited.out)
	// The base stands in the database the first run made — the same database, never dropped and made again — and in
	// no other place.
	var again int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT oid FROM pg_database WHERE datname = $1`, database).Scan(&again))
	assert.Equal(t, oid, again, "no database was dropped")
	assert.Equal(t, before, exportOf(t, first, slug))
	assert.Zero(t, homeConcepts(t, home, slug))
}

// rereadFails is a home whose store answers ErrMoved to a move and does not answer the registry's reread.
type rereadFails struct {
	store.Store
}

func (r *rereadFails) MigrateBase(context.Context, *store.Bundle, string, store.OpenDatabase, store.AuditRow) (*store.BaseMigration, error) {
	return nil, fmt.Errorf("%w: it names the database elsewhere", store.ErrMoved)
}

func (r *rereadFails) GetBundle(context.Context, string) (*store.Bundle, error) {
	return nil, errors.New("the registry did not answer")
}

// A run whose move answered ErrMoved — another run moved the base — names the base as one that has a database only
// after the registry's reread gave the database's name. A reread that fails stops the run there, with the error: it
// never answers a base in a database whose name it does not know.
func TestAMovedBaseWhoseRereadFailedStopsTheRun(t *testing.T) {
	home, _, _ := teststore.StoreOnDB(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	const slug = "older-a"
	older := New(home, nil, logger, Config{})
	_, err := older.CreateBundle(t.Context(), "agent", slug, "Older", "d")
	require.NoError(t, err)
	none := func(context.Context, string) (store.Store, error) { return nil, errors.New("no database is opened") }
	svc := New(&rereadFails{home}, nil, logger, Config{DatabasePerBase: true, OpenDatabase: none})

	out, err := svc.MigrateBases(t.Context(), "cli:migrate-bases", nil, true)
	require.Error(t, err)
	assert.ErrorContains(t, err, "the registry did not answer")
	assert.Empty(t, out.Bases, "the base is not named as one that has a database")
	assert.Equal(t, slug, out.Stopped)
	assert.True(t, out.Complete, "nothing stands half-way")
	assert.Zero(t, out.Moved)
}

// An export by --since of a base that moved after its cursor goes on: the base's own log holds what changed before
// the move, under the number it had, so the file the feed changed is written — the directory's export and the archive
// the HTTP API streams alike. The head an export of the base answers is its own log's: the next one starts there.
func TestAnExportSinceOfAMovedBaseWritesWhatChangedBeforeTheMove(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	b, err := older.CreateBundle(t.Context(), "agent", "older", "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	_, _, err = older.PutConcept(t.Context(), writer, "older", "notes/one", noteOf("older", "one"))
	require.NoError(t, err)
	// The cursor of a whole export, and a change after it — the file the next export by --since writes.
	head, err := older.FeedHead(t.Context(), "older")
	require.NoError(t, err)
	_, _, err = older.PutConcept(t.Context(), writer, "older", "notes/one", noteOf("older", "one")+"\nChanged before the move.\n")
	require.NoError(t, err)
	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	moved, err := svc.MigrateBases(t.Context(), "cli:migrate-bases", []string{"older"}, true)
	require.NoError(t, err)
	move := moved.Bases[0].Head
	require.Greater(t, move, head, "the move's row stands above the cursor")

	dir := t.TempDir()
	delta, err := svc.ExportBundleSince(t.Context(), "older", dir, head, false)
	require.NoError(t, err)
	assert.Equal(t, head, delta.Since)
	assert.Equal(t, 1, delta.Changed, "the concept changed before the move is among the changed")
	assert.Equal(t, move, delta.Cursor, "the cursor is the head of the base's own log")
	file, err := os.ReadFile(filepath.Join(dir, "notes", "one.md"))
	require.NoError(t, err)
	assert.Contains(t, string(file), "Changed before the move.", "the file is written as it is stored")

	// The archive's path — the HTTP API's export — walks the same log and is begun.
	stream := &begunSink{}
	err = svc.ExportBundleTo(t.Context(), "older", &head, stream)
	require.NoError(t, err)
	assert.True(t, stream.begun, "the archive is begun")

	own, err := svc.FeedHead(t.Context(), "older")
	require.NoError(t, err)
	assert.Equal(t, move, own, "a whole export of the base answers the head of its own log")
	page, err := svc.Changes(t.Context(), systemToken("cli:x"), &head, "older", 0)
	require.NoError(t, err)
	assert.Len(t, page.Changes, 2, "the change before the move under its number, and the move's row")
	assert.Equal(t, move, page.Next)
}

// begunSink is an export's sink that says whether an archive was begun.
type begunSink struct {
	begun bool
}

func (b *begunSink) Begin(ExportHead) error {
	b.begun = true
	return nil
}

func (b *begunSink) Put(string, []byte) error { return nil }

func (b *begunSink) PutFile(string, int64, io.Reader) error { return nil }

// A registry past the listing's bound — ten thousand and one bases beside the one to move — has a base to move,
// and the move does not go through the listing, which refuses there. The base named by its slug moves, and with
// nothing named every row is read, a page at a time. Before the fix the run ended at the listing's refusal.
func TestMigrateBasesMovesABasePastTheListingBound(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := New(home, nil, logger, Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const named = "older-named"
	_, err := older.CreateBundle(ctx, "agent", named, "Older named", "d")
	require.NoError(t, err)
	_, _, err = older.PutConcept(ctx, writer, named, "notes/one", noteOf(named, "notes/one"))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		SELECT 'seeded-' || g, 'seeded-' || g, '{}'::jsonb, to_timestamp(0), to_timestamp(0) FROM generate_series(1, 10001) AS g`)
	require.NoError(t, err)
	_, err = home.ListBundles(ctx, "")
	require.ErrorIs(t, err, store.ErrListingBounded, "the registry is past the listing's bound")

	svc := New(home, nil, logger, Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() {
		_ = svc.CloseBaseStores()
		b, err := home.GetBundle(context.Background(), named)
		if err == nil && b.Database != "" {
			_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+b.Database+`" WITH (FORCE)`)
		}
	})
	moved, err := svc.MigrateBases(ctx, "cli:migrate-bases", []string{named}, true)
	require.NoError(t, err)
	assert.Equal(t, 1, moved.Moved, "the base named moves although the listing refuses")
	require.Len(t, moved.Bases, 1)
	assert.Equal(t, MoveDone, moved.Bases[0].State)

	every, err := svc.basesOfHome(ctx, nil)
	require.NoError(t, err)
	assert.Len(t, every, 10002, "with nothing named every row of the registry is read, a page at a time")
}
