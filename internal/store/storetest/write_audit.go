package storetest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// writeAuditer is a store that writes a concept's row on its own. No package outside the store calls it, so it is
// in no interface: both stores have it.
type writeAuditer interface {
	WriteAudit(ctx context.Context, a store.AuditRow, c *store.Concept, res store.UpsertConceptResult) error
}

// WriteAudit is the suite of a concept write's row on its own: the detail carries what the concept write adds —
// created, changed, the version after the write and the content hash — beside the caller's own.
func WriteAudit(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a concept write's row carries its detail", func(t *testing.T) {
		s := newStore(t)
		r, ok := s.(writeAuditer)
		require.True(t, ok, "the store writes a concept's row on its own")
		ctx := t.Context()
		b := seedBundle(t, s, "kb")
		c := &store.Concept{ID: 7, BundleID: b.ID, Path: pathNotesA, ContentHash: "h1"}
		res := store.UpsertConceptResult{ID: 7, Changed: true, Created: true, Version: 1}
		require.NoError(t, r.WriteAudit(ctx, store.AuditRow{TokenID: tokenTok, Actor: actorAnn, Action: actionConceptPut, Extra: map[string]any{"heading": "N"}}, c, res))

		entries, err := s.RecentAudit(ctx, 1)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.JSONEq(t, `{"created":true,"changed":true,"version":1,"hash":"h1","heading":"N"}`, string(entries[0].Detail))
		changes, _, err := s.Changes(ctx, 0, 10, nil)
		require.NoError(t, err)
		require.Len(t, changes, 1)
		assert.Equal(t, store.Change{Cursor: 1, At: changes[0].At, Kind: actionConceptPut, Actor: actorAnn, TokenID: tokenTok,
			Bundle: "kb", Path: pathNotesA, Version: 1}, changes[0])
	})
}
