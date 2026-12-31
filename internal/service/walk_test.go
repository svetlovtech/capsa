package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// walkStore stands for a database in the tests of the walk: the registry's rows when it is the home, a page at a time
// behind a cursor, and the one count a pass asks of a store.
type walkStore struct {
	countedStore
	rows    []store.BundleDatabase
	pending int
	fail    error // what the count answers instead
	reads   int
}

func (w *walkStore) BundleDatabases(_ context.Context, _ []string, after string, limit int) ([]store.BundleDatabase, string, error) {
	w.reads++
	names := []string{}
	for i := range w.rows {
		if !slices.Contains(names, w.rows[i].Database) {
			names = append(names, w.rows[i].Database)
		}
	}
	slices.Sort(names)
	from, _ := slices.BinarySearch(names, after)
	to := min(from+limit, len(names))
	out := []store.BundleDatabase{}
	for _, name := range names[from:to] {
		for i := range w.rows {
			if w.rows[i].Database == name {
				out = append(out, w.rows[i])
				break
			}
		}
	}
	if to == len(names) {
		return out, "", nil
	}
	return out, names[to], nil
}

func (w *walkStore) CountPendingChunks(context.Context, string, string) (int, error) {
	if w.fail != nil {
		return 0, w.fail
	}
	return w.pending, nil
}

// walkOf is a service with the setting on: home answers the registry, and the opener answers made[database] — or
// nothing for a database in broken. The logger writes to the buffer answered, for the lines a walk leaves.
func walkOf(home store.Store, made map[string]store.Store, broken map[string]bool) (*Service, *bytes.Buffer) {
	logs := &bytes.Buffer{}
	open := func(_ context.Context, database string) (store.Store, error) {
		if broken[database] || made[database] == nil {
			return nil, errors.New("the database is gone")
		}
		return made[database], nil
	}
	svc := &Service{repo: home, baseStores: newBaseStores(), cfg: Config{DatabasePerBase: true, OpenDatabase: open},
		logger: slog.New(slog.NewTextHandler(logs, nil))}
	return svc, logs
}

// held is whether the registry holds the store of a database now.
func heldOf(svc *Service, database string) bool {
	p := svc.baseStores
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open[database] != nil && p.open[database].held > 0
}

// heldNowOf is how many stores of the whole registry are held now.
func heldNowOf(svc *Service) int {
	p := svc.baseStores
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, o := range p.open {
		n += o.held
	}
	return n
}

var walkRows = []store.BundleDatabase{
	{Bundle: store.Bundle{Slug: "home", ID: "1"}},
	{Database: "b_a_da1b528", Bundle: store.Bundle{Slug: "a", ID: "2", Database: "b_a_da1b528"}},
	{Database: "b_b_da1b528", Bundle: store.Bundle{Slug: "b", ID: "3", Database: "b_b_da1b528"}},
	{Database: "b_c_da1b528", Bundle: store.Bundle{Slug: "c", ID: "4", Database: "b_c_da1b528"}},
	{Database: "b_d_da1b528", Bundle: store.Bundle{Slug: "d", ID: "5", Database: "b_d_da1b528"}},
}

// A pass over every database runs on the home's store first and then on the store of every base that has a database,
// in the registry's order and one at a time: each is held while the pass runs on it and let go after — never two at
// once —, a database that cannot be opened is left out and named in the log, and the registry is read once, page by
// page behind a cursor, never through the listing.
func TestAWalkRunsOnTheHomeFirstAndThenOnEveryBaseOneAfterAnother(t *testing.T) {
	home := &walkStore{rows: walkRows}
	made := map[string]store.Store{
		"b_a_da1b528": &walkStore{}, "b_b_da1b528": &walkStore{}, "b_d_da1b528": &walkStore{},
	}
	svc, logs := walkOf(home, made, map[string]bool{"b_c_da1b528": true})
	t.Cleanup(func() { require.NoError(t, svc.CloseBaseStores()) })

	var walked []string
	var on []store.Store
	err := svc.walkDatabases(t.Context(), "walk", func(_ context.Context, repo store.Store, database string) error {
		walked = append(walked, database)
		on = append(on, repo)
		if database != "" {
			// Held while the pass runs on it, and the one before let go: one store at a time.
			assert.True(t, heldOf(svc, database), database)
			assert.Equal(t, 1, heldNowOf(svc), database)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"", "b_a_da1b528", "b_b_da1b528", "b_d_da1b528"}, walked, "the home first; the database that cannot be opened left out")
	assert.Same(t, home, on[0])
	for i, database := range walked[1:] {
		assert.Same(t, made[database], on[i+1], "the pass runs on the store of the base's database")
		assert.False(t, heldOf(svc, database), "let go after the pass ran on it")
	}
	assert.Zero(t, heldNowOf(svc))
	assert.Equal(t, 1, home.reads, "the registry once")
	assert.Contains(t, logs.String(), "base=c")
	assert.Contains(t, logs.String(), "pass=walk")
	assert.NotContains(t, logs.String(), "base=a")
}

// A read that walks the stores the search would ask stands on the home's store when every database is left out — as
// the search falls back to the home's — and on the databases that open alone otherwise: the home's is not added beside
// them. No base of the caller's lives in the home here, or the home's store would be among the databases asked.
func TestAWalkOfTheSearchStoresFallsBackToTheHomeWhenEveryDatabaseIsLeftOut(t *testing.T) {
	home := &walkStore{rows: walkRows[1:]}
	svc, logs := walkOf(home, nil, nil)
	t.Cleanup(func() { require.NoError(t, svc.CloseBaseStores()) })
	var on []store.Store
	err := svc.WalkSearchStores(t.Context(), &store.Token{}, "eval", func(repo store.Store) error {
		on = append(on, repo)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, on, 1, "run is asked once, of the home's store")
	assert.Same(t, home, on[0], "the home's store answers, as the search's does")
	assert.Contains(t, logs.String(), "read=eval", "each database left out is named for the read")

	svc, _ = walkOf(home, map[string]store.Store{"b_c_da1b528": &walkStore{}}, nil)
	t.Cleanup(func() { require.NoError(t, svc.CloseBaseStores()) })
	on = nil
	err = svc.WalkSearchStores(t.Context(), &store.Token{}, "eval", func(repo store.Store) error {
		on = append(on, repo)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, on, 1, "the one database that opens alone")
	assert.NotSame(t, home, on[0], "the home's store is not added beside a database that answered")
}

// With the setting off a pass asks the home's store alone, and the registry is never read: no path changes.
func TestWithTheSettingOffAWalkAsksTheHomeAloneAndReadsNoRegistry(t *testing.T) {
	home := &walkStore{rows: walkRows}
	off := New(home, nil, nil, Config{})
	var walked []string
	err := off.walkDatabases(t.Context(), "walk", func(_ context.Context, repo store.Store, database string) error {
		assert.Same(t, home, repo)
		walked = append(walked, database)
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{""}, walked)
	assert.Zero(t, home.reads, "the registry is not read")
}

// A count of what waits is read once in every database and summed — the home's first —, and a database that cannot be
// opened adds nothing; the count of a database that fails ends the read with what was counted before it.
func TestACountSumsEveryDatabaseAndAFailureEndsItWithWhatWasCounted(t *testing.T) {
	ctx := t.Context()
	home := &walkStore{rows: walkRows, pending: 2}
	made := map[string]store.Store{
		"b_a_da1b528": &walkStore{pending: 3}, "b_b_da1b528": &walkStore{pending: 5}, "b_d_da1b528": &walkStore{pending: 7},
	}
	svc, _ := walkOf(home, made, map[string]bool{"b_c_da1b528": true})
	t.Cleanup(func() { require.NoError(t, svc.CloseBaseStores()) })
	n, err := svc.PendingChunks(ctx)
	require.NoError(t, err)
	assert.Equal(t, 17, n, "2 + 3 + 5 + 7; the database that cannot be opened adds nothing")

	made["b_d_da1b528"].(*walkStore).fail = errors.New("the statement failed")
	n, err = svc.PendingChunks(ctx)
	require.Error(t, err)
	assert.Equal(t, 10, n, "the home's and the two bases' before the failure")
	assert.ErrorContains(t, err, "pending chunks")
	assert.False(t, heldOf(svc, "b_d_da1b528"), "a store is let go when the pass on it fails")
}

// A registry that cannot be read ends the walk before the home's store is asked.
func TestARegistryThatCannotBeReadEndsTheWalkBeforeTheHome(t *testing.T) {
	svc, _ := walkOf(&walkRefuser{}, map[string]store.Store{}, nil)
	asked := false
	err := svc.walkDatabases(t.Context(), "walk", func(context.Context, store.Store, string) error {
		asked = true
		return nil
	})
	require.Error(t, err)
	assert.False(t, asked)
	assert.ErrorContains(t, err, "the registry by its databases")
}

// chunkCountStore stands for a database the indexing totals ask: it counts its chunks, and the pending ones
// answer as walkStore's do.
type chunkCountStore struct {
	walkStore
	chunks int64
}

func (c *chunkCountStore) CountChunks(context.Context) (int64, error) { return c.chunks, nil }

// The totals of the indexing are summed over the walk, and a count that fails in a database ends the read
// with the word of the totals once, around the count's own.
func TestTheIndexingTotalsAreSummedOverTheWalkAndNameAFailure(t *testing.T) {
	home := &chunkCountStore{chunks: 10}
	home.rows, home.pending = walkRows, 2
	base := &chunkCountStore{chunks: 4}
	base.pending = 1
	made := map[string]store.Store{"b_a_da1b528": base}
	svc, _ := walkOf(home, made, nil)
	t.Cleanup(func() { require.NoError(t, svc.CloseBaseStores()) })
	indexed, total, err := svc.IndexingTotals(t.Context())
	require.NoError(t, err)
	assert.Equal(t, int64(14), total, "10 + 4")
	assert.Equal(t, int64(11), indexed, "less the two pending in the home and the one in the base")

	home.fail = errors.New("the statement failed")
	_, _, err = svc.IndexingTotals(t.Context())
	require.EqualError(t, err, "indexing totals: count the pending chunks: the statement failed")
}

// walkRefuser is a home whose registry cannot be read.
type walkRefuser struct{ countedStore }

func (w *walkRefuser) BundleDatabases(context.Context, []string, string, int) ([]store.BundleDatabase, string, error) {
	return nil, "", errors.New("the home is away")
}
