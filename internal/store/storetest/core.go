package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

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
}
