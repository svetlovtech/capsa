package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Recent is the suite of the recent documents, through the store: the live concepts first written since a time —
// their count by bundle and the newest of them, the newest first, cut by the limit —, the bundles' restriction as
// the statement's filter, and that a Task is not a document.
func Recent(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	before := time.Now().Add(-time.Hour)
	ops := seedBundle(t, r, "ops")
	beta := seedBundle(t, r, "beta")
	seedFull(t, r, ops, &conceptSpec{path: "notes/a", typ: typeNote, title: "Alpha"})
	seedFull(t, r, ops, &conceptSpec{path: "notes/b", typ: typeNote, title: "Beta"})
	seedFull(t, r, beta, &conceptSpec{path: "notes/c", typ: typeNote, title: "Gamma"})
	seedTask(t, r, ops, "tasks/x")

	t.Run("every live document since the time: the count by bundle and the newest first", func(t *testing.T) {
		got, err := r.RecentConcepts(ctx, before, nil, store.RecentLimit)
		require.NoError(t, err)
		require.Len(t, got.ByBundle, 2)
		assert.Equal(t, store.RecentCount{Bundle: "beta", Concepts: 1}, got.ByBundle[0], "a row a bundle, by the slug")
		assert.Equal(t, store.RecentCount{Bundle: "ops", Concepts: 2}, got.ByBundle[1])
		require.Len(t, got.Newest, 3, "a Task is not a document")
		assert.Equal(t, []string{"notes/c", "notes/b", "notes/a"}, []string{got.Newest[0].Path, got.Newest[1].Path, got.Newest[2].Path}, "the newest first")
		assert.Equal(t, store.RecentConcept{Bundle: "beta", Path: "notes/c", Title: "Gamma", CreatedAt: got.Newest[0].CreatedAt}, got.Newest[0])
		assert.False(t, got.Newest[0].CreatedAt.Before(before))
	})

	t.Run("the limit cuts the newest, and the window's start cuts the rest", func(t *testing.T) {
		got, err := r.RecentConcepts(ctx, before, nil, 2)
		require.NoError(t, err)
		require.Len(t, got.Newest, 2)
		assert.Equal(t, "notes/c", got.Newest[0].Path, "the count is the window's whole; the limit cuts the list alone")
		assert.Len(t, got.ByBundle, 2)
		none, err := r.RecentConcepts(ctx, time.Now().Add(time.Hour), nil, store.RecentLimit)
		require.NoError(t, err)
		assert.Empty(t, none.ByBundle)
		assert.Empty(t, none.Newest)
	})

	t.Run("the bundles given are the statement's filter, on the count and the list alike", func(t *testing.T) {
		got, err := r.RecentConcepts(ctx, before, []string{beta.ID}, store.RecentLimit)
		require.NoError(t, err)
		assert.Equal(t, []store.RecentCount{{Bundle: "beta", Concepts: 1}}, got.ByBundle)
		require.Len(t, got.Newest, 1)
		assert.Equal(t, "notes/c", got.Newest[0].Path)
	})
}
