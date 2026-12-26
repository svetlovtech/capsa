package storetest

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A list of concepts is one transaction: everything lands, each under the options of its own write and
// with a row of the audit log of its own, or nothing does.

// listWrite is one write of a list: the concept, its own audit row, and the version it expects when it
// names one (0: none).
func listWrite(c *store.Concept, expected int) store.ConceptWrite {
	return store.ConceptWrite{Concept: c, Options: store.WriteOptions{ExpectedVersion: expected, Audit: &store.AuditRow{Actor: actorEditor, Action: actionConceptPut}}}
}

// WriteList is the family of a list of concepts stored in one transaction.
func WriteList(t *testing.T, newStore Factory) {
	t.Helper()
	t.Run("a list lands whole, a row of the audit log each", func(t *testing.T) { aListLandsWhole(t, newStore) })
	t.Run("one item refused refuses the list", func(t *testing.T) { aRefusedItemRefusesTheList(t, newStore) })
	t.Run("a list makes its base once, and a refused one leaves none", func(t *testing.T) { aListMakesItsBaseOnce(t, newStore) })
	t.Run("an unchanged item among changed ones", func(t *testing.T) { anUnchangedItemAmongChangedOnes(t, newStore) })
	t.Run("a task under another token's lease refuses the list", func(t *testing.T) { aLeasedTaskRefusesTheList(t, newStore) })
}

//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func aListLandsWhole(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "list")
	ws := []store.ConceptWrite{listWrite(coreConcept(b.ID, "a", textOne), 0), listWrite(coreConcept(b.ID, "b", textTwo), 0), listWrite(coreConcept(b.ID, "c", textThree), 0)}
	res, _, err := r.UpsertConceptsIn(ctx, ws, b, actorEditor)
	require.NoError(t, err)
	require.Len(t, res, len(ws))
	for i, path := range []string{"a", "b", "c"} {
		assert.True(t, res[i].Created, path)
		assert.Equal(t, 1, res[i].Version, path)
		got, err := r.GetConcept(ctx, b.ID, path)
		require.NoError(t, err)
		assert.Equal(t, 1, got.Version, path)
	}
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	paths := map[string]bool{}
	for _, row := range rows {
		if row.Action == actionConceptPut {
			paths[row.Path] = true
		}
	}
	assert.Equal(t, map[string]bool{"a": true, "b": true, "c": true}, paths, "a row of the audit log each")
}

//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func aRefusedItemRefusesTheList(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "refused")
	kept := coreConcept(b.ID, "kept", textOne)
	_, err := r.UpsertConceptIn(ctx, kept, b, actorEditor, store.WriteOptions{})
	require.NoError(t, err)
	before, err := r.RecentAudit(ctx, 100)
	require.NoError(t, err)

	// The second item expects a version the stored concept is not at: the first, which would have
	// created a path, is not stored either.
	ws := []store.ConceptWrite{listWrite(coreConcept(b.ID, "new", textOne), 0), listWrite(coreConcept(b.ID, "kept", textTwo), 7)}
	_, at, err := r.UpsertConceptsIn(ctx, ws, b, actorEditor)
	require.ErrorIs(t, err, store.ErrVersionConflict)
	conflict, ok := errors.AsType[*store.VersionConflictError](err)
	require.True(t, ok)
	assert.Equal(t, "kept", conflict.Path, "the answer names the item refused")
	assert.Equal(t, 1, at, "and its place in the list")
	_, err = r.GetConcept(ctx, b.ID, "new")
	assert.ErrorIs(t, err, store.ErrNotFound, "the concept the first item would have created is absent")
	got, err := r.GetConcept(ctx, b.ID, "kept")
	require.NoError(t, err)
	assert.Equal(t, 1, got.Version, "the concept the list would have changed stands as it was")
	assert.Equal(t, kept.ContentHash, got.ContentHash)
	after, err := r.RecentAudit(ctx, 100)
	require.NoError(t, err)
	assert.Len(t, after, len(before), "a refused list writes no row")
}

//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func aListMakesItsBaseOnce(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	draft := store.DraftBundle("fresh-list", "Fresh", "", "0.3", nil)
	ws := []store.ConceptWrite{listWrite(coreConcept(draft.ID, "a", textOne), 0), listWrite(coreConcept(draft.ID, "b", textTwo), 0)}
	made, _, err := r.UpsertConceptsIn(ctx, ws, draft, actorEditor)
	require.NoError(t, err)
	require.Len(t, made, 2)
	for i := range made {
		assert.True(t, made[i].BundleCreated, "item %d: one request made the bundle", i)
	}
	// A list under a draft whose row stands: written into the standing one, and no item says it made the bundle.
	standing := store.DraftBundle("fresh-list", "", "", "0.3", nil)
	ws = []store.ConceptWrite{listWrite(coreConcept(standing.ID, "c", textOne), 0), listWrite(coreConcept(standing.ID, "d", textTwo), 0)}
	adopted, _, err := r.UpsertConceptsIn(ctx, ws, standing, actorEditor)
	require.NoError(t, err)
	require.Len(t, adopted, 2)
	for i := range adopted {
		assert.False(t, adopted[i].BundleCreated, "item %d: the bundle stood", i)
	}
	stored, err := r.GetBundle(ctx, "fresh-list")
	require.NoError(t, err)
	assert.Equal(t, draft.ID, stored.ID, "the draft's uuid")
	for _, path := range []string{"a", "b"} {
		got, err := r.GetConcept(ctx, draft.ID, path)
		require.NoError(t, err, path)
		assert.Equal(t, draft.ID, got.BundleID, path)
	}

	// A refused list into a draft leaves no empty bundle behind.
	never := store.DraftBundle("never-list", "", "", "0.3", nil)
	ws = []store.ConceptWrite{listWrite(coreConcept(never.ID, "a", textOne), 0), listWrite(coreConcept(never.ID, "b", textOne), 3)}
	_, at, err := r.UpsertConceptsIn(ctx, ws, never, actorEditor)
	require.ErrorIs(t, err, store.ErrVersionConflict)
	assert.Equal(t, 1, at, "the place of the item refused")
	_, err = r.GetBundle(ctx, "never-list")
	assert.ErrorIs(t, err, store.ErrNotFound, "no empty bundle is left behind by a refused list")
}

//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func anUnchangedItemAmongChangedOnes(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "unchanged")
	for _, path := range []string{"same", "moves"} {
		_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, path, textOne), b, actorEditor, store.WriteOptions{})
		require.NoError(t, err)
	}
	ws := []store.ConceptWrite{listWrite(coreConcept(b.ID, "same", textOne), 1), listWrite(coreConcept(b.ID, "moves", textTwo), 1)}
	res, _, err := r.UpsertConceptsIn(ctx, ws, b, actorEditor)
	require.NoError(t, err)
	require.Len(t, res, 2)
	assert.False(t, res[0].Changed, "the unchanged item stores nothing")
	assert.Equal(t, 1, res[0].Version)
	assert.True(t, res[1].Changed)
	assert.Equal(t, 2, res[1].Version)
}

//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func aLeasedTaskRefusesTheList(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "list-lease")
	const path = "tasks/a"
	id := seedTask(t, r, b, path)
	leaseHeldBy(t, r, id, tokenID(1), "holder", testLease)
	ws := []store.ConceptWrite{
		listWrite(coreConcept(b.ID, "fresh", textOne), 0),
		{Concept: openTask(b, path), Options: store.WriteOptions{ExceptLeaseOf: tokenID(2), Audit: &store.AuditRow{Actor: actorEditor, Action: actionConceptPut}}},
	}
	_, at, err := r.UpsertConceptsIn(ctx, ws, b, actorEditor)
	require.ErrorIs(t, err, store.ErrLeaseHeld)
	assert.Equal(t, 1, at, "the place of the item refused")
	_, err = r.GetConcept(ctx, b.ID, "fresh")
	assert.ErrorIs(t, err, store.ErrNotFound, "the item before the refused one is not stored")
	assert.Equal(t, int64(1), versionOf(t, r, b, path), "a refused list leaves the version")
	assert.Equal(t, 1, at, "the place of the item refused")
}
