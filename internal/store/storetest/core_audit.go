package storetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// CoreAudit is the core's suite as far as it reads the change feed. It runs on a store whose audit reads are
// built: the feed's own family ports them.
func CoreAudit(t *testing.T, newStore Factory) {
	t.Helper()

	auditDetail := func(entry *store.AuditEntry) map[string]any {
		var detail map[string]any
		require.NoError(t, json.Unmarshal(entry.Detail, &detail), "the detail of %s %s", entry.Action, entry.Path)
		return detail
	}

	// A creation stores the bundle and its row; a taken slug writes no second row.
	t.Run("a bundle's creation carries its row", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		_, err := r.CreateBundle(ctx, "kb", "Knowledge", "d", "0.3", nil,
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"slug": "kb"}})
		require.NoError(t, err)
		rows, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, actionBundleCreate, rows[0].Action)
		assert.Equal(t, "kb", rows[0].Path)
		assert.Equal(t, "kb", auditDetail(&rows[0])["slug"])

		// A taken slug is refused and nothing is written: no node, no row.
		_, err = r.CreateBundle(ctx, "kb", "Again", "", "0.3", nil, &store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is taken")
		stored, err := r.GetBundle(ctx, "kb")
		require.NoError(t, err)
		assert.Equal(t, "Knowledge", stored.Title, "nothing was written over it")
		rows, err = r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, rows, 1, "and no second row")

		// A row that cannot be written takes the creation back.
		_, err = r.CreateBundle(ctx, "fresh", "", "", "0.3", nil,
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"bad": make(chan int)}})
		require.Error(t, err)
		_, err = r.GetBundle(ctx, "fresh")
		require.ErrorIs(t, err, store.ErrNotFound, "nothing is left behind by a refused row")

		// Without an audit there is no row: the import's way of a bare bundle.
		_, err = r.CreateBundle(ctx, "bare", "", "", "0.3", nil, nil)
		require.NoError(t, err)
		rows, err = r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, rows, 1)
	})
}
