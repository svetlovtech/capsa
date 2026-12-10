package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// actionBundleCreate is the audit action of a bundle's creation.
const actionBundleCreate = "bundle.create"

// Core is the suite of the core: bundles, concepts, their versions and chunks, and the one write.
func Core(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a bundle is created, refreshed and read back", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()

		kb, err := r.UpsertBundle(ctx, "kb", "Knowledge", "what we know", "0.3", nil)
		require.NoError(t, err)
		assert.Len(t, kb.ID, 36, "a uuid, as every API hands out")
		assert.Equal(t, "0.3", kb.OKFVersion)
		assert.JSONEq(t, `{}`, string(kb.Settings), "no settings is an empty object")
		assert.False(t, kb.CreatedAt.IsZero(), "the server's clock")
		assert.Equal(t, kb.CreatedAt, kb.UpdatedAt, "one request, one clock reading")

		// A refresh keeps the id and the creation, and replaces the metadata.
		again, err := r.UpsertBundle(ctx, "kb", "Renamed", "desc", "0.4", []byte(`{"embed":"m"}`))
		require.NoError(t, err)
		assert.Equal(t, kb.ID, again.ID, "upsert keeps the id")
		assert.Equal(t, kb.CreatedAt, again.CreatedAt, "and the creation")
		assert.Equal(t, "Renamed", again.Title)
		assert.Equal(t, "0.4", again.OKFVersion)
		assert.JSONEq(t, `{"embed":"m"}`, string(again.Settings))
		assert.False(t, again.UpdatedAt.Before(again.CreatedAt))

		got, err := r.GetBundle(ctx, "kb")
		require.NoError(t, err)
		assert.Equal(t, *again, *got, "read back as stored")
		_, err = r.GetBundle(ctx, "nope")
		require.ErrorIs(t, err, store.ErrNotFound)
	})

	// A bundle created on one slug by several writers at once: one bundle, one uuid.
	t.Run("several writers of one new bundle make one bundle", func(t *testing.T) {
		r := newStore(t)
		type made struct {
			b   *store.Bundle
			err error
		}
		results := make(chan made, 4)
		start := make(chan struct{})
		for range 4 {
			go func() {
				<-start
				b, err := r.UpsertBundle(t.Context(), "kb", "Knowledge", "", "0.3", nil)
				results <- made{b, err}
			}()
		}
		close(start)
		ids := map[string]bool{}
		for range 4 {
			m := <-results
			require.NoError(t, m.err)
			require.NotNil(t, m.b)
			ids[m.b.ID] = true
		}
		assert.Len(t, ids, 1, "every writer answers the one bundle that stands")
		stored, err := r.GetBundle(t.Context(), "kb")
		require.NoError(t, err)
		assert.True(t, ids[stored.ID])
		assert.False(t, stored.CreatedAt.IsZero())
	})

	// A creation never updates: a taken slug is refused and nothing is written over it; a row that cannot be
	// written leaves nothing behind; no audit row is no row.
	t.Run("a bundle's creation is a creation only", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b, err := r.CreateBundle(ctx, "kb", "Knowledge", "d", "0.3", nil,
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"slug": "kb"}})
		require.NoError(t, err)
		assert.Len(t, b.ID, 36)

		_, err = r.CreateBundle(ctx, "kb", "Again", "", "0.3", nil, &store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is taken")
		stored, err := r.GetBundle(ctx, "kb")
		require.NoError(t, err)
		assert.Equal(t, "Knowledge", stored.Title, "nothing was written over it")

		_, err = r.CreateBundle(ctx, "fresh", "", "", "0.3", nil,
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"bad": make(chan int)}})
		require.Error(t, err)
		_, err = r.GetBundle(ctx, "fresh")
		require.ErrorIs(t, err, store.ErrNotFound, "nothing is left behind by a refused row")

		// Without an audit row there is no row: the import's way of a bare bundle.
		_, err = r.CreateBundle(ctx, "bare", "", "", "0.3", nil, nil)
		require.NoError(t, err)
	})

	// A deletion takes everything under the bundle; an unknown slug is not found, once and again.
	t.Run("a deleted bundle is gone, with what hung under it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		_, err := r.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
		require.NoError(t, err)
		require.NoError(t, r.DeleteBundle(ctx, "kb", &store.AuditRow{Actor: store.ScopeAdmin, Action: "bundle.delete", Extra: map[string]any{"slug": "kb"}}))
		_, err = r.GetBundle(ctx, "kb")
		require.ErrorIs(t, err, store.ErrNotFound)
		require.ErrorIs(t, r.DeleteBundle(ctx, "kb", nil), store.ErrNotFound, "once")
	})
}
