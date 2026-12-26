package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
)

// countedStore stands for a database of a base in the tests of the registry: it counts its closes, and nothing else
// is asked of it.
type countedStore struct {
	listingStore
	closeCount int
}

func (c *countedStore) Close() error {
	c.closeCount++
	return nil
}

// registry is the registry of stores over a counting opener: every open answers a new store, and the first one of a
// database is kept by its name — the store a close is counted on.
type registry struct {
	p     *baseStores
	home  *countedStore
	made  map[string]*countedStore
	opens int
	err   error // what the opener answers instead of a store
}

func newRegistry() *registry {
	r := &registry{home: &countedStore{}, made: map[string]*countedStore{}}
	r.p = newBaseStores()
	return r
}

func (r *registry) open(_ context.Context, database string) (store.Store, error) {
	r.opens++
	if r.err != nil {
		return nil, r.err
	}
	c := &countedStore{}
	if _, made := r.made[database]; !made {
		r.made[database] = c // the first store of the database: the one a close is counted on
	}
	return c, nil
}

// baseIn is a base's row in the home, living in the database named.
func baseIn(slug, database string) *store.Bundle {
	return &store.Bundle{Slug: slug, Database: database}
}

// The registry answers a base's store by its database's name — opened once and kept — and the least recently used
// is closed before a seventeenth is opened; one asked for again is not the one closed.
func TestTheRegistryKeepsSixteenStoresAndClosesTheLeastRecentlyUsed(t *testing.T) {
	r := newRegistry()
	ctx := t.Context()
	var first store.Store
	for i := range maxOpenBaseStores {
		b := baseIn("base", "b_"+string(rune('a'+i))+"_da1b528")
		st, err := r.p.get(ctx, b, r.open)
		require.NoError(t, err)
		if i == 0 {
			first = st
		}
	}
	// The first is asked for again: it is now the most recently used.
	st, err := r.p.get(ctx, baseIn("base", "b_a_da1b528"), r.open)
	require.NoError(t, err)
	assert.Same(t, first, st)
	assert.Equal(t, maxOpenBaseStores, r.opens)

	// The seventeenth: the second made — the least recently used now — is closed, and the first stays.
	_, err = r.p.get(ctx, baseIn("base", "b_seventeenth_da1b528"), r.open)
	require.NoError(t, err)
	assert.Equal(t, maxOpenBaseStores+1, r.opens)
	assert.Equal(t, 1, r.made["b_b_da1b528"].closeCount)
	assert.Zero(t, r.made["b_a_da1b528"].closeCount)
	assert.Len(t, r.p.order, maxOpenBaseStores)

	// A base whose database was closed is opened again: a new store, and the opener ran once more.
	again, err := r.p.get(ctx, baseIn("base", "b_b_da1b528"), r.open)
	require.NoError(t, err)
	assert.Equal(t, maxOpenBaseStores+2, r.opens)
	assert.NotSame(t, r.made["b_b_da1b528"], again)
}

// baseStore stands for a database in the tests of a read over several databases: a search in it answers one hit of
// its bundle, an ask after its close fails, and what was asked of it is counted — the counts of a show, the feed's
// walk with the bundles it was narrowed to, the closes. The home's answers the registry — by its databases and as
// the listing —, takes the query log and says of a database that it stands.
type baseStore struct {
	listingStore
	bundle    string
	rows      []store.BundleWithCount
	ticks     []store.ChangeTick
	closed    atomic.Bool
	closes    atomic.Int64
	asksAfter atomic.Int64
	grown     atomic.Int64
	walks     atomic.Int64
	reads     atomic.Int64 // the registry read by its databases
	listings  atomic.Int64 // the registry read as the listing, with a count of every base
	narrowed  []string     // the bundles the feed's walk was last narrowed to
	// onAsk and onCount run where the store is asked and where the counts of a show grow in it: a test reads the
	// registry there. onClose runs where the store is closed.
	onAsk, onCount func()
	onWalk         func()
	onClose        func()
}

func (b *baseStore) SearchVector(context.Context, []float32, *store.Filter, int) ([]store.Hit, error) {
	return b.leg(0.5)
}

func (b *baseStore) SearchFTS(context.Context, string, *store.Filter, int) ([]store.Hit, error) {
	return b.leg(1)
}

func (b *baseStore) leg(score float32) ([]store.Hit, error) {
	if b.closed.Load() {
		b.asksAfter.Add(1)
		return nil, errors.New("the store is closed")
	}
	if b.onAsk != nil {
		b.onAsk()
	}
	return []store.Hit{{BundleID: b.bundle, ConceptID: 1, Path: "one", Score: score}}, nil
}

func (b *baseStore) GrowReads(context.Context, []store.ReadDelta, time.Time, ...store.SendOption) error {
	b.grown.Add(1)
	if b.onCount != nil {
		b.onCount()
	}
	return nil
}

func (b *baseStore) GetBundle(_ context.Context, slug string) (*store.Bundle, error) {
	for i := range b.rows {
		if b.rows[i].Slug == slug {
			row := b.rows[i].Bundle
			return &row, nil
		}
	}
	return nil, store.ErrNotFound
}

func (b *baseStore) ChangeTicks(_ context.Context, _ time.Time, bundleIDs []string, _ int) ([]store.ChangeTick, bool, error) {
	b.walks.Add(1)
	b.narrowed = bundleIDs
	if b.onWalk != nil {
		b.onWalk()
	}
	return b.ticks, false, nil
}

func (b *baseStore) Close() error {
	b.closed.Store(true)
	b.closes.Add(1)
	if b.onClose != nil {
		b.onClose()
	}
	return nil
}

// ListBundles is the registry's listing, with a count of every base: bounded in the store's, and read by no
// discovery.
func (b *baseStore) ListBundles(context.Context, string) ([]store.BundleWithCount, error) {
	b.listings.Add(1)
	return b.rows, nil
}

// fakeDatabasesPage is how many rows the fake's BundleDatabases answers, however wide a page is asked for: a read
// follows one cursor by another where the store's own page would answer every row at once.
const fakeDatabasesPage = 3

// BundleDatabases is the registry read by its databases as the store answers it: a row a database with the first of
// the caller's bases by slug, by name from the cursor, and the name the page that follows begins at.
func (b *baseStore) BundleDatabases(_ context.Context, ids []string, after string, _ int) ([]store.BundleDatabase, string, error) {
	b.reads.Add(1)
	first := map[string]store.Bundle{}
	for i := range b.rows {
		row := &b.rows[i]
		if len(ids) > 0 && !slices.Contains(ids, row.ID) {
			continue
		}
		if seen, is := first[row.Database]; !is || row.Slug < seen.Slug {
			first[row.Database] = row.Bundle
		}
	}
	names := slices.Sorted(maps.Keys(first))
	from, _ := slices.BinarySearch(names, after)
	to := min(from+fakeDatabasesPage, len(names))
	out := make([]store.BundleDatabase, 0, to-from)
	for _, name := range names[from:to] {
		out = append(out, store.BundleDatabase{Database: name, Bundle: first[name]})
	}
	if to == len(names) {
		return out, "", nil
	}
	return out, names[to], nil
}

func (b *baseStore) HasDatabase(context.Context, string) (bool, error) { return true, nil }

func (b *baseStore) QueryLog(context.Context, string, string, string, string, string, time.Duration, int, *float32, []string, *store.QueryLogMarks, ...store.SendOption) error {
	return nil
}

// BestScores: a test's base has no history of its words, so no search through it names a doubt.
func (b *baseStore) BestScores(context.Context, time.Time, string) (map[string][]float32, error) {
	return map[string][]float32{}, nil
}

func (b *baseStore) QueryMisses(context.Context, time.Time, time.Time, []string, *store.QueryMissCursor, int) (*store.QueryMisses, error) {
	return &store.QueryMisses{Rows: []store.QueryMiss{}}, nil
}

func (b *baseStore) BundleSlugs(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

// connectionSlots are the connections PostgreSQL has, as a test of the registry counts them: a store made takes one
// and gives it back at its close, and an open that finds none left fails, as the server's does when every connection
// is held by the pools that stand open.
type connectionSlots struct {
	mu   sync.Mutex
	free int
}

// take takes a slot for a store being opened, and says whether one was left.
func (c *connectionSlots) take() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.free == 0 {
		return false
	}
	c.free--
	return true
}

// give gives a slot back: a store was closed.
func (c *connectionSlots) give() {
	c.mu.Lock()
	c.free++
	c.mu.Unlock()
}

// everyBaseFixture is a service with the setting on over a home that lists the bases given. The opener answers
// new(database) — a bare store unless the test says — and nothing for a database in broken; every store made is
// kept in all, and by its database's name in made — the last one made for it.
type everyBaseFixture struct {
	svc    *Service
	home   *baseStore
	made   map[string]*baseStore
	all    []*baseStore
	new    func(database string) *baseStore
	broken map[string]bool
	// slots, when set, is how many stores stand open at once: the opener takes one for a store it makes, the store
	// gives it back at its close, and an open that finds none left fails. refused counts those.
	slots   *connectionSlots
	refused atomic.Int64
}

func everyBaseOf(t *testing.T, rows ...store.Bundle) *everyBaseFixture {
	t.Helper()
	f := &everyBaseFixture{home: &baseStore{}, made: map[string]*baseStore{}, broken: map[string]bool{}}
	for i := range rows {
		f.home.rows = append(f.home.rows, store.BundleWithCount{Bundle: rows[i]})
	}
	open := func(_ context.Context, database string) (store.Store, error) {
		if f.broken[database] {
			return nil, errors.New("the database is gone")
		}
		if f.slots != nil && !f.slots.take() {
			f.refused.Add(1)
			return nil, errors.New("the server has no connection left")
		}
		b := &baseStore{bundle: "base-of-" + database}
		if f.new != nil {
			b = f.new(database)
		}
		if f.slots != nil {
			b.onClose = f.slots.give
		}
		f.made[database] = b
		f.all = append(f.all, b)
		return b, nil
	}
	f.svc = New(f.home, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), Config{DatabasePerBase: true, OpenDatabase: open})
	t.Cleanup(func() { _ = f.svc.CloseBaseStores() })
	return f
}

// held says whether a request holds the store of a database now: the registry closes no held store.
func (f *everyBaseFixture) held(database string) bool {
	p := f.svc.baseStores
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open[database] != nil && p.open[database].held > 0
}

// heldNow is how many stores of the whole registry a request holds now.
func (f *everyBaseFixture) heldNow() int {
	p := f.svc.baseStores
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, o := range p.open {
		n += o.held
	}
	return n
}

// flakyProvider is an embeddings provider that counts its calls and fails its first: what a search over several
// databases must read as one outcome, never as one database's vectors and another's words.
type flakyProvider struct {
	*embedtest.Fake
	calls atomic.Int64
}

func (p *flakyProvider) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	if p.calls.Add(1) == 1 {
		return nil, errors.New("the provider is down")
	}
	return p.Fake.Embed(ctx, texts, kind)
}

// A search asks the provider for the query's vector once, whatever the number of databases — two here, each asked
// by both legs: every store is asked by the one vector, and the provider's one failure is every store's, the word
// search answering in each with the reason named, as one database's does. Asked for the vectors by name, a search
// that gave one database the words and another the vectors was an error.
func TestASearchMakesTheQueryVectorOnceForEveryDatabase(t *testing.T) {
	rows := []store.Bundle{{ID: "id-a", Slug: "base-a", Database: "b_a_da1b528"}, {ID: "id-b", Slug: "base-b", Database: "b_b_da1b528"}}
	tok := &store.Token{ID: "tok", Name: "root", Scopes: []string{store.ScopeRead}}
	for _, tc := range []struct {
		name       string
		mode       string
		failsFirst bool
		wantMode   string
		wantFall   string
	}{
		{name: "hybrid, the provider answers", mode: ModeHybrid, wantMode: ModeHybrid},
		{name: "vectors, the provider answers", mode: ModeVector, wantMode: ModeVector},
		{name: "hybrid, the provider fails once", mode: ModeHybrid, failsFirst: true, wantMode: modeFTS, wantFall: "embedding provider failed"},
		{name: "vectors, the provider fails once", mode: ModeVector, failsFirst: true, wantMode: modeFTS, wantFall: "embedding provider failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := everyBaseOf(t, rows...)
			p := &flakyProvider{Fake: embedtest.NewFake(store.VectorDim)}
			if !tc.failsFirst {
				_, _ = p.Embed(t.Context(), nil, embed.Query) // the failed call is spent before the search
			}
			f.svc.embed = p
			before := p.calls.Load()

			res, err := f.svc.Search(t.Context(), tok, &Query{Text: "one", Mode: tc.mode, Limit: 10})
			require.NoError(t, err)
			assert.EqualValues(t, 1, p.calls.Load()-before, "one call of the provider for the search")
			assert.Equal(t, tc.wantMode, res.Mode)
			assert.Len(t, res.Hits, 2, "a hit of each database")
			assert.Contains(t, res.Fallback, tc.wantFall)
			for name, b := range f.made {
				assert.Zero(t, b.asksAfter.Load(), "%s: no ask reached a closed store", name)
			}
		})
	}
}

// A search that names a base in a database of its own holds its store while it asks it and while the counts of its
// show grow: another request's stores are opened under the search, and a hold is what keeps the registry from closing
// this one for them.
func TestASearchThatNamesABaseHoldsItsStoreThroughItsShownCount(t *testing.T) {
	const database = "b_a_da1b528"
	f := everyBaseOf(t, store.Bundle{ID: "id-a", Slug: "base-a", Database: database})
	var asks, asksHeld, counts, countsHeld atomic.Int64
	f.new = func(string) *baseStore {
		b := &baseStore{bundle: "id-a"}
		b.onAsk = func() {
			asks.Add(1)
			if f.held(database) {
				asksHeld.Add(1)
			}
		}
		b.onCount = func() {
			counts.Add(1)
			if f.held(database) {
				countsHeld.Add(1)
			}
		}
		return b
	}
	tok := &store.Token{ID: "tok", Name: "root", Scopes: []string{store.ScopeRead}}

	res, err := f.svc.Search(t.Context(), tok, &Query{Text: "one", Bundle: "base-a", Limit: 5})
	require.NoError(t, err)
	assert.Len(t, res.Hits, 1)
	assert.Positive(t, asks.Load(), "the base's store was asked")
	assert.Equal(t, asks.Load(), asksHeld.Load(), "every ask ran under a hold")
	assert.EqualValues(t, 1, counts.Load())
	assert.Equal(t, counts.Load(), countsHeld.Load(), "the counts of the show grew under a hold")
	assert.False(t, f.held(database), "the hold is let go when the search is over")
}

// A read that names no base holds at most eight stores at once. Over seventeen databases — one more than the registry
// keeps open, so a store is closed for a later one — the search and the pulse ask them in batches of eight, a batch's
// holds let go before the next is taken, and the counts of a show hold them again, a batch at a time: no ask and no
// count runs outside a hold, no ask reaches a closed store, every database is asked, and its counts grow once in it.
// No hold stands when the reads are over.
func TestAReadOverEveryBaseHoldsEightStoresAtOnce(t *testing.T) {
	n := maxOpenBaseStores + 1
	rows := make([]store.Bundle, n)
	for i := range rows {
		rows[i] = store.Bundle{ID: fmt.Sprintf("id-%d", i), Slug: fmt.Sprintf("base-%d", i), Database: fmt.Sprintf("b_%02d_da1b528", i)}
	}
	f := everyBaseOf(t, rows...)
	var most, unheld atomic.Int64 // the most stores held at once, and the asks and the counts that ran without one
	under := func() {
		held := int64(f.heldNow())
		for old := most.Load(); held > old; old = most.Load() {
			most.CompareAndSwap(old, held)
		}
		if held == 0 {
			unheld.Add(1)
		}
	}
	f.new = func(database string) *baseStore {
		b := &baseStore{bundle: "base-of-" + database}
		b.onAsk, b.onWalk, b.onCount = under, under, under
		return b
	}
	tok := &store.Token{ID: "tok", Name: "root", Scopes: []string{store.ScopeRead}}

	res, err := f.svc.Search(t.Context(), tok, &Query{Text: "one", Limit: 50})
	require.NoError(t, err)
	assert.Len(t, res.Hits, n, "a hit of every database")
	_, err = f.svc.ChangesByDay(t.Context(), tok, 1, time.Now())
	require.NoError(t, err)
	assert.LessOrEqual(t, most.Load(), int64(maxHeldStores), "at most eight stores held at once")
	assert.EqualValues(t, maxHeldStores, most.Load(), "and a full batch is: eight")
	assert.Zero(t, unheld.Load(), "no ask and no count ran outside a hold")
	assert.Zero(t, f.heldNow(), "no hold stands when the reads are over")
	var grown, walked int64
	for _, b := range f.all {
		assert.Zero(t, b.asksAfter.Load(), "no ask reached a store closed for a later database")
		grown += b.grown.Load()
		walked += b.walks.Load()
	}
	assert.EqualValues(t, n, grown, "the counts of a show grew once in each database, over every store made for it")
	assert.EqualValues(t, n, walked, "and its feed was walked once")
}

// A read that names no base lets a store go before it opens the next. The registry keeps sixteen and a read may ask
// more; with PostgreSQL's connections all taken by the stores that stand open — sixteen here, one to a store —, a
// seventeenth opened before the least recently used is closed finds none and fails, and its database is left out of
// the search and of the pulse. Closed first, the open takes what the closing gave back: over seventeen databases
// every one is asked, no open is refused, no ask reaches a closed store, and no hold stands at the end.
func TestAReadOverEveryBaseLetsAStoreGoBeforeTheNextIsOpened(t *testing.T) {
	n := maxOpenBaseStores + 1
	rows := make([]store.Bundle, n)
	for i := range rows {
		rows[i] = store.Bundle{ID: fmt.Sprintf("id-%d", i), Slug: fmt.Sprintf("base-%d", i), Database: fmt.Sprintf("b_%02d_da1b528", i)}
	}
	f := everyBaseOf(t, rows...)
	f.slots = &connectionSlots{free: maxOpenBaseStores}
	tok := &store.Token{ID: "tok", Name: "root", Scopes: []string{store.ScopeRead}}

	res, err := f.svc.Search(t.Context(), tok, &Query{Text: "one", Limit: 50})
	require.NoError(t, err)
	assert.Len(t, res.Hits, n, "a hit of every database: none is left out")
	_, err = f.svc.ChangesByDay(t.Context(), tok, 1, time.Now())
	require.NoError(t, err)
	assert.Zero(t, f.refused.Load(), "no open found every slot taken")
	var walked int64
	for _, b := range f.all {
		assert.Zero(t, b.asksAfter.Load(), "no ask reached a closed store")
		walked += b.walks.Load()
	}
	assert.EqualValues(t, n, walked, "the feed of every database was walked: none is left out")
	assert.Zero(t, f.heldNow(), "no hold stands when the reads are over")
}

// A read that names no base discovers its databases through the registry's own read, a page at a time behind a
// cursor — never through the listing, which computes a count of every base and refuses past its bound. More
// databases than a page answers are each asked once, two bases in one database ask it once, and the search and the
// pulse read so alike: the listing is not read at all. A token restricted to some bases has its bases alone name the
// databases, and no other is opened.
func TestDiscoveryReadsTheRegistryByItsDatabasesNeverTheListing(t *testing.T) {
	const database = "b_shared_da1b528"
	rows := []store.Bundle{
		{ID: "id-00", Slug: "base-00", Database: "b_00_da1b528"},
		{ID: "id-01", Slug: "base-01", Database: "b_01_da1b528"},
		{ID: "id-02", Slug: "base-02", Database: "b_02_da1b528"},
		{ID: "id-03", Slug: "base-03", Database: "b_03_da1b528"},
		{ID: "id-04", Slug: "base-04", Database: "b_04_da1b528"},
		{ID: "id-b", Slug: "base-b", Database: database},
		{ID: "id-a", Slug: "base-a", Database: database},
		{ID: "id-home", Slug: "in-home"},
	}
	const pages = 3 // the home's row and six databases: three rows, three, one
	everyone := &store.Token{ID: "tok", Name: "root", Scopes: []string{store.ScopeRead}}
	f := everyBaseOf(t, rows...)

	res, err := f.svc.Search(t.Context(), everyone, &Query{Text: "one", Limit: 20})
	require.NoError(t, err)
	assert.Len(t, res.Hits, 7, "a hit of each of the six databases and of the home")
	assert.EqualValues(t, pages, f.home.reads.Load(), "the registry read page by page, to the end of its cursors")
	require.Len(t, f.made, 6, "each database opened once: the two bases of one ask it once")
	assert.Zero(t, f.home.listings.Load(), "the listing is not read")

	_, err = f.svc.ChangesByDay(t.Context(), everyone, 1, time.Now())
	require.NoError(t, err)
	assert.EqualValues(t, 2*pages, f.home.reads.Load(), "the pulse discovers its databases by the same read")
	assert.Zero(t, f.home.listings.Load())

	narrow := &store.Token{ID: "tok-narrow", Name: "narrow", Scopes: []string{store.ScopeRead}, BundleIDs: []string{"id-b", "id-04"}}
	n := everyBaseOf(t, rows...)
	_, err = n.svc.Search(t.Context(), narrow, &Query{Text: "one", Limit: 20})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n.home.reads.Load(), "the caller's bases are two rows: one page")
	require.Len(t, n.made, 2, "the two databases the caller's bases live in, and no other")
	assert.Contains(t, n.made, database)
	assert.Contains(t, n.made, "b_04_da1b528")
	assert.Zero(t, n.home.listings.Load())
}

// The pulse asks the home once beside the databases of the caller's bases: the home's feed holds the installation's
// own rows — a base deleted — wherever its bases live. A base of the caller's in the home makes the home no second
// ask, a token's restriction is every walk's, and a database that cannot be opened leaves the home's ticks.
func TestThePulseAsksTheHomeOnceBesideTheDatabasesOfTheBases(t *testing.T) {
	now := time.Now()
	tick := func(kind string) store.ChangeTick { return store.ChangeTick{At: now, Kind: kind, Actor: "root"} }
	own := store.Bundle{ID: "id-own", Slug: "own", Database: "b_own_da1b528"}
	other := store.Bundle{ID: "id-other", Slug: "other", Database: "b_other_da1b528"}
	inHome := store.Bundle{ID: "id-home", Slug: "inhome"}
	everyone := &store.Token{ID: "tok", Name: "root", Scopes: []string{store.ScopeRead}}
	total := func(svc *Service, tok *store.Token) int {
		t.Helper()
		days, err := svc.ChangesByDay(t.Context(), tok, 1, now)
		require.NoError(t, err)
		require.Len(t, days.Days, 1)
		return days.Days[0].Total
	}

	// No base of the caller's lives in the home: it is asked once beside the two databases.
	f := everyBaseOf(t, own, other)
	f.new = func(database string) *baseStore {
		b := &baseStore{bundle: database}
		if database == own.Database {
			b.ticks = []store.ChangeTick{tick("concept.put")}
		}
		return b
	}
	f.home.ticks = []store.ChangeTick{tick("bundle.delete")}
	assert.Equal(t, 2, total(f.svc, everyone), "the deletion the home recorded and the write in a base's database")
	assert.EqualValues(t, 1, f.home.walks.Load(), "the home's walk, once")
	assert.EqualValues(t, 1, f.made[own.Database].walks.Load())
	assert.EqualValues(t, 1, f.made[other.Database].walks.Load())

	// A token restricted to one base: its restriction is every walk's, and the other base's database is not asked.
	narrow := &store.Token{ID: "tok-narrow", Name: "narrow", Scopes: []string{store.ScopeRead}, BundleIDs: []string{own.ID}}
	assert.Equal(t, 2, total(f.svc, narrow))
	assert.Equal(t, []string{own.ID}, f.home.narrowed, "the home's walk is narrowed to the token's base")
	assert.Equal(t, []string{own.ID}, f.made[own.Database].narrowed)
	assert.EqualValues(t, 1, f.made[other.Database].walks.Load(), "a base outside the token's list asks for none")

	// A base of the caller's in the home: the home is among the databases already, and is not asked twice.
	f = everyBaseOf(t, inHome, own)
	f.new = func(database string) *baseStore {
		return &baseStore{bundle: database, ticks: []store.ChangeTick{tick("concept.put")}}
	}
	f.home.ticks = []store.ChangeTick{tick("concept.put"), tick("bundle.delete")}
	assert.Equal(t, 3, total(f.svc, everyone))
	assert.EqualValues(t, 1, f.home.walks.Load(), "the home's walk, once")

	// A database that cannot be opened is left out, and the home's ticks stand.
	f = everyBaseOf(t, own, other)
	f.broken[own.Database] = true
	f.new = func(database string) *baseStore {
		return &baseStore{bundle: database, ticks: []store.ChangeTick{tick("concept.put")}}
	}
	f.home.ticks = []store.ChangeTick{tick("bundle.delete")}
	assert.Equal(t, 2, total(f.svc, everyone), "the deletion in the home and the write in the database that opens")
}

// A store no request asked for in ten minutes is closed by the idle pass, and the others stay; the end closeCount all.
func TestTheIdlePassClosesAStoreNoRequestAskedFor(t *testing.T) {
	r := newRegistry()
	svc := &Service{baseStores: r.p, cfg: Config{OpenDatabase: r.open}}
	ctx := t.Context()
	_, err := svc.storeOf(ctx, baseIn("old", "b_old_da1b528"))
	require.NoError(t, err)
	// Its last use is made eleven minutes ago: the clock of the test, not a sleep.
	svc.baseStores.mu.Lock()
	svc.baseStores.open["b_old_da1b528"].used = time.Now().Add(-baseStoreIdle - time.Minute)
	svc.baseStores.mu.Unlock()
	_, err = svc.storeOf(ctx, baseIn("new", "b_new_da1b528"))
	require.NoError(t, err)

	assert.Equal(t, 1, svc.CloseIdleBaseStoresAt(time.Now()))
	assert.Equal(t, 1, r.made["b_old_da1b528"].closeCount)
	assert.Zero(t, r.made["b_new_da1b528"].closeCount)
	assert.Equal(t, 0, svc.CloseIdleBaseStoresAt(time.Now()), "once: nothing else is idle")

	require.NoError(t, svc.CloseBaseStores())
	assert.Equal(t, 1, r.made["b_new_da1b528"].closeCount)
	assert.Empty(t, svc.baseStores.open)
}

// A request that holds a store — an import, an export that streams — keeps it through the idle pass and through the
// seventeenth store; released, it is closed as any other. When every store open is held, one more opens beyond the
// bound: a store a request holds is not closed under it.
func TestAHeldStoreStaysThroughTheIdlePassAndTheSeventeenth(t *testing.T) {
	r := newRegistry()
	svc := &Service{baseStores: r.p, cfg: Config{OpenDatabase: r.open}}
	ctx := t.Context()
	_, done, err := svc.holdStore(ctx, baseIn("held", "b_held_da1b528"))
	require.NoError(t, err)
	// Its last use is eleven minutes ago: the clock of the test, not a sleep.
	svc.baseStores.mu.Lock()
	svc.baseStores.open["b_held_da1b528"].used = time.Now().Add(-baseStoreIdle - time.Minute)
	svc.baseStores.mu.Unlock()
	assert.Equal(t, 0, svc.CloseIdleBaseStoresAt(time.Now()))
	assert.Zero(t, r.made["b_held_da1b528"].closeCount)

	// Fifteen more are asked for: sixteen are open.
	for i := range maxOpenBaseStores - 1 {
		_, err := r.p.get(ctx, baseIn("base", "b_"+string(rune('a'+i))+"_da1b528"), r.open)
		require.NoError(t, err)
	}
	assert.Len(t, r.p.order, maxOpenBaseStores)

	// The seventeenth: the held one is the least recently used, and is not the one closed.
	_, err = r.p.get(ctx, baseIn("base", "b_z_da1b528"), r.open)
	require.NoError(t, err)
	assert.Len(t, r.p.order, maxOpenBaseStores)
	assert.Equal(t, 1, r.made["b_a_da1b528"].closeCount)
	assert.Zero(t, r.made["b_held_da1b528"].closeCount)

	// Every one open is held: the next opens beyond the bound, and nothing is closed.
	release := make([]func(), 0, len(r.p.order)-1)
	for _, name := range append([]string(nil), r.p.order...)[1:] {
		_, unheld, err := svc.holdStore(ctx, baseIn("base", name))
		require.NoError(t, err)
		release = append(release, unheld)
	}
	_, err = r.p.get(ctx, baseIn("base", "b_last_da1b528"), r.open)
	require.NoError(t, err)
	assert.Len(t, r.p.order, maxOpenBaseStores+1)
	assert.Equal(t, 1, r.made["b_a_da1b528"].closeCount, "the one closed before, and no other")

	// Released: eleven minutes later the pass closes them all.
	done()
	for _, unheld := range release {
		unheld()
	}
	after := time.Now().Add(baseStoreIdle + time.Minute)
	assert.Equal(t, maxOpenBaseStores+1, svc.CloseIdleBaseStoresAt(after))
	assert.Equal(t, 1, r.made["b_held_da1b528"].closeCount)
	assert.Equal(t, 1, r.made["b_last_da1b528"].closeCount)
	assert.Empty(t, svc.baseStores.open)
}

// A hold is taken where the store is answered. While a request stands between its read of the registry and its answer
// — the home is asked of the store it read — another request opens the seventeenth store, and the least recently used
// gives way: the store the request read. The hold answers the store opened again, and that one is held. While a
// request opens a database, another request may open the same one: the store kept is the other request's, and the
// hold is on it. A release takes back the hold of the store it was taken on, and no other's.
func TestAHoldIsTakenOnTheStoreItAnswers(t *testing.T) {
	r := newRegistry()
	svc := &Service{baseStores: r.p, cfg: Config{OpenDatabase: r.open}}
	ctx := t.Context()
	const read = "b_read_da1b528"
	for i := range maxOpenBaseStores {
		name := fmt.Sprintf("b_%02d_da1b528", i)
		if i == 0 {
			name = read // the first opened: the least recently used once sixteen are open
		}
		_, err := r.p.get(ctx, baseIn("base", name), r.open)
		require.NoError(t, err)
	}
	r.p.stands = func(context.Context, string) (bool, error) {
		// Another request, while the first stands between its read of the registry and its answer.
		_, err := r.p.get(ctx, baseIn("base", "b_seventeenth_da1b528"), r.open)
		require.NoError(t, err)
		return true, nil
	}

	held, release, err := svc.holdStore(ctx, baseIn("base", read))
	require.NoError(t, err)
	assert.Equal(t, 1, r.made[read].closeCount, "the store the request read gave way to the seventeenth")
	assert.NotSame(t, r.made[read], held, "the hold answers the store opened again")
	r.p.mu.Lock()
	opened := r.p.open[read].st
	holds := r.p.open[read].held
	// Its last use is eleven minutes ago: the clock of the test, not a sleep.
	r.p.open[read].used = time.Now().Add(-baseStoreIdle - time.Minute)
	r.p.mu.Unlock()
	assert.Same(t, held, opened, "the one open under the name")
	assert.Equal(t, 1, holds, "and it is held")
	after := time.Now().Add(baseStoreIdle + time.Minute)
	assert.Equal(t, maxOpenBaseStores-1, svc.CloseIdleBaseStoresAt(after), "the others: the held one stays")
	assert.Zero(t, opened.(*countedStore).closeCount)
	release()
	assert.Equal(t, 1, svc.CloseIdleBaseStoresAt(after), "released, the next pass closes it")
	assert.Equal(t, 1, opened.(*countedStore).closeCount)

	// While a request opens a database, another request opens the same one: that store is the one kept.
	r = newRegistry()
	var own, other store.Store
	opener := func(ctx context.Context, database string) (store.Store, error) {
		st, err := r.open(ctx, database)
		if err != nil {
			return nil, err
		}
		own = st
		other, err = r.p.get(ctx, baseIn("base", database), r.open)
		return st, err
	}
	held, first, err := r.p.hold(ctx, baseIn("base", "b_twice_da1b528"), opener)
	require.NoError(t, err)
	assert.Same(t, other, held, "the other request's store is the one kept")
	assert.Equal(t, 1, own.(*countedStore).closeCount, "the request's own store is closed")
	r.p.mu.Lock()
	holds = r.p.open["b_twice_da1b528"].held
	r.p.mu.Unlock()
	assert.Equal(t, 1, holds, "and it is held")

	// The database is closed under the first request — its base's was dropped — and opened again by a second: the
	// first request's release leaves the second request's hold.
	r.p.closeNamed("b_twice_da1b528")
	_, second, err := r.p.hold(ctx, baseIn("base", "b_twice_da1b528"), r.open)
	require.NoError(t, err)
	first()
	r.p.mu.Lock()
	holds = r.p.open["b_twice_da1b528"].held
	r.p.mu.Unlock()
	assert.Equal(t, 1, holds, "the second request's hold stands")
	second()
	r.p.mu.Lock()
	holds = r.p.open["b_twice_da1b528"].held
	r.p.mu.Unlock()
	assert.Zero(t, holds)
}

// The store of a database the home no longer has is taken out of the registry and closed, and the base's request
// answers as one whose database cannot be opened; one whose database stands is answered as it was; a home that
// cannot say leaves the store alone.
func TestAStoreWhoseDatabaseWasDroppedIsTakenOut(t *testing.T) {
	r := newRegistry()
	svc := &Service{baseStores: r.p, cfg: Config{OpenDatabase: r.open}}
	ctx := t.Context()
	b := baseIn("base", "b_gone_da1b528")
	first, err := svc.storeOf(ctx, b)
	require.NoError(t, err)
	there := true
	var home error
	svc.baseStores.stands = func(context.Context, string) (bool, error) { return there, home }

	again, err := svc.storeOf(ctx, b)
	require.NoError(t, err)
	assert.Same(t, first, again, "its database stands")
	home = errors.New("the home does not answer")
	_, err = svc.storeOf(ctx, b)
	require.NoError(t, err, "a home that cannot say: the store is left as it is")

	there, home = false, nil
	r.err = errors.New("the database is gone")
	_, err = svc.storeOf(ctx, b)
	assert.ErrorIs(t, err, ErrBaseDatabase)
	assert.ErrorContains(t, err, "base")
	assert.Equal(t, 1, r.made["b_gone_da1b528"].closeCount)
	assert.Empty(t, svc.baseStores.open)
}

// A database that cannot be opened answers ErrBaseDatabase naming the base, with the opener's cause; nothing of the
// attempt is kept, and the base's next request asks again.
func TestABaseWhoseDatabaseCannotBeOpenedAnswers503NamingIt(t *testing.T) {
	r := newRegistry()
	svc := &Service{repo: &countedStore{}, baseStores: newBaseStores(), cfg: Config{DatabasePerBase: true, OpenDatabase: r.open}}
	r.err = errors.New("postgres: the server answered SQLSTATE 3D000")
	b := baseIn("runet", "b_runet_da1b528")

	st, err := svc.storeOf(t.Context(), b)
	assert.Nil(t, st)
	require.ErrorIs(t, err, ErrBaseDatabase)
	assert.ErrorContains(t, err, "runet: postgres: the server answered SQLSTATE 3D000")
	assert.Equal(t, 1, r.opens)
	assert.Empty(t, svc.baseStores.open, "nothing is kept of the attempt")

	r.err = nil
	_, err = svc.storeOf(t.Context(), b)
	require.NoError(t, err)
	assert.Equal(t, 2, r.opens)
}

// With the setting off no path changes: every store the service answers is the home's, a base with a database named
// in its row as well as one without; a draft, and a base in the home, are the home's with the setting on.
func TestWithTheSettingOffEveryStoreIsTheHome(t *testing.T) {
	ctx := t.Context()
	home := &countedStore{}
	off := New(home, nil, nil, Config{})
	for _, b := range []*store.Bundle{baseIn("own", "b_own_da1b528"), baseIn("home", "")} {
		st, err := off.storeOf(ctx, b)
		require.NoError(t, err)
		assert.Same(t, home, st)
	}
	assert.Nil(t, off.baseStores)
	assert.Zero(t, off.CloseIdleBaseStores())
	require.NoError(t, off.CloseBaseStores())

	// On, with no way to open a database: the home's still — the configuration wires both together.
	noDoor := New(home, nil, nil, Config{DatabasePerBase: true})
	st, err := noDoor.storeOf(ctx, baseIn("own", "b_own_da1b528"))
	require.NoError(t, err)
	assert.Same(t, home, st)

	on := &Service{repo: home, baseStores: newBaseStores(), cfg: Config{DatabasePerBase: true, OpenDatabase: newRegistry().open}}
	for _, b := range []*store.Bundle{baseIn("home", "")} {
		st, err := on.storeOf(ctx, b)
		require.NoError(t, err)
		assert.Same(t, home, st)
	}
}

// wokenStore stands for a database of a base in the tests of the wake: it keeps the signal it was given, and
// nothing else is asked of it.
type wokenStore struct {
	listingStore
	wake *feedsignal.Signal
}

func (w *wokenStore) SetWake(sig *feedsignal.Signal) { w.wake = sig }

// Every store the registry opens carries the change feed's signal: one set while a store stands open reaches it, and
// one set before a store is opened is on it from its open — before any request writes through it.
func TestEveryStoreTheRegistryOpensCarriesTheWake(t *testing.T) {
	r := newRegistry()
	var opened []*wokenStore
	open := func(context.Context, string) (store.Store, error) {
		w := &wokenStore{}
		opened = append(opened, w)
		return w, nil
	}
	ctx := t.Context()
	_, err := r.p.get(ctx, baseIn("a", "db_a"), open)
	require.NoError(t, err)
	require.Len(t, opened, 1)
	assert.Nil(t, opened[0].wake, "no signal was set: the store has none")

	sig := feedsignal.New()
	r.p.setWake(sig)
	assert.Same(t, sig, opened[0].wake, "a store open when the signal is set takes it")

	_, err = r.p.get(ctx, baseIn("b", "db_b"), open)
	require.NoError(t, err)
	require.Len(t, opened, 2)
	assert.Same(t, sig, opened[1].wake, "a store opened after carries it from its open")
}

// Service.SetWake gives the signal to the home's store, with the setting off as with it on, and to the registry:
// a store opened from then on carries it.
func TestTheServiceSetsTheWakeOnTheHomeAndTheRegistry(t *testing.T) {
	sig := feedsignal.New()
	home := &wokenStore{}
	(&Service{repo: home}).SetWake(sig)
	assert.Same(t, sig, home.wake, "the setting off: the home's store alone")

	r := newRegistry()
	svc := &Service{repo: home, baseStores: r.p, cfg: Config{DatabasePerBase: true}}
	var opened *wokenStore
	svc.cfg.OpenDatabase = func(context.Context, string) (store.Store, error) {
		opened = &wokenStore{}
		return opened, nil
	}
	next := feedsignal.New()
	svc.SetWake(next)
	assert.Same(t, next, home.wake)
	_, err := svc.storeOf(t.Context(), baseIn("own", "b_own_7f3a9c2e"))
	require.NoError(t, err)
	require.NotNil(t, opened)
	assert.Same(t, next, opened.wake, "the store of a base's database carries the signal set on the service")
}
