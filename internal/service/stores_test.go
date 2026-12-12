package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// countedStore stands for a database of a base in the tests of the registry: it counts its closes, and nothing else
// is asked of it.
type countedStore struct {
	store.Store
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
// is closed when a seventeenth is needed; one asked for again is not the one closed.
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
