package storetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Changes is the suite of what the change feed is made of: the kinds it shows, and the rows of the log it leaves
// out. What a page answers is Audit's.
func Changes(t *testing.T, newStore factory) {
	t.Helper()

	// The kinds the feed shows are one list — thirty-four, each once, an upload's file.put, a connection's rows, a
	// task's assign and receipt and the janitor's task.lease_soon among them — and a whole bundle's actions are changes
	// too, with no path. SECURITY.md states the number in words; the store's own test holds the page to this list.
	t.Run("the feed's kinds are one list", func(t *testing.T) {
		kinds := store.ChangeKinds()
		require.Len(t, kinds, 34)
		seen := make(map[string]bool, len(kinds))
		for _, kind := range kinds {
			assert.False(t, seen[kind], "%s is listed once", kind)
			seen[kind] = true
		}
		assert.True(t, seen["asset.upsert"], "a connection's pass writing an asset's concept is a change, as a file put is")
		for _, kind := range []string{"file.fetch", "connection.create", "connection.update", "connection.delete", "connection.sync"} {
			assert.True(t, seen[kind], "a file fetched and a connection's own writes are changes of the feed")
		}
		for _, kind := range []string{"bundle.import", "bundle.delete", "bundle.migrate"} {
			assert.True(t, seen[kind], "a whole bundle's action is a change too")
		}
		for _, kind := range []string{"task.create", "task.claim", "task.complete", "task.fail", "task.release", "task.cancel", "task.reopen", "task.assign", "task.receipt", "task.reorder", "task.lease_soon"} {
			assert.True(t, seen[kind], "a task's transitions, its assign, its receipt, its reorder and the janitor's announcement are changes of the feed")
		}
	})

	// The log holds every row, oldest first: the feed's five and the three it hides — a token's, a write that
	// changed nothing and a lint run's.
	t.Run("the log holds the rows the feed hides", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		alpha := seedBundle(t, r, "alpha")
		beta := seedBundle(t, r, "beta")
		// seq 1: a token's row. seq 2: a write that changed nothing. seq 3.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionTokenCreate, "", "agent", nil))
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, pathNotesA, json.RawMessage(`{"changed":false,"version":1}`)))
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, pathNotesA, json.RawMessage(`{"changed":true,"version":2}`)))
		// seq 4: a whole bundle's row. seq 5: no `changed` at all. seq 6: a lint run's summary.
		require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", beta.ID, "/dir", json.RawMessage(`{"concepts":3}`)))
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, beta.ID, "notes/b", json.RawMessage(`{"version":1}`)))
		require.NoError(t, r.Audit(ctx, "", harnessCLI, "bundle.lint_fix", alpha.ID, "", json.RawMessage(`{"fixed":1}`)))
		// seq 7. seq 8.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptDelete, alpha.ID, "notes/old", json.RawMessage(`{"deleted":true,"version":4,"changed":true}`)))
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, "notes/new", json.RawMessage(`{"changed":true,"version":1}`)))

		entries, err := r.AuditAfter(ctx, 0, 100)
		require.NoError(t, err)
		require.Len(t, entries, 8, "eight rows in all, the feed's five and the three it hides")
		for i, entry := range entries {
			assert.Equal(t, int64(i+1), entry.ID, "oldest first, every number once")
		}
		assert.Equal(t, []string{actionTokenCreate, actionConceptPut, actionConceptPut, "bundle.import", actionConceptPut, "bundle.lint_fix", actionConceptDelete, actionConceptPut},
			entryKinds(entries))

		changes, _, err := r.Changes(ctx, 0, 100, nil)
		require.NoError(t, err)
		assert.Equal(t, []int64{3, 4, 5, 7, 8}, changeCursors(changes), "five are changes")
		assert.Equal(t, []string{actionConceptPut, "bundle.import", actionConceptPut, actionConceptDelete, actionConceptPut}, changeKinds(changes))
	})

	// A row of a bundle as a whole is no concept's row, whatever path it names: a move stores the slug of the base
	// it moved in its row's path, and a concept may stand under that same path. The row is left out before the page
	// is cut, so it takes no place of the concept's. Without a path asked, the feed shows it still, with no path.
	t.Run("a path's page holds no row of a bundle as a whole", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		older := seedBundle(t, r, "older")
		// seq 1: the move's row, its path the slug. seq 2: a concept whose path is the slug too.
		require.NoError(t, r.Audit(ctx, "", harnessCLI, "bundle.migrate", older.ID, "older", json.RawMessage(`{"database":"capsa_base"}`)))
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, older.ID, "older", json.RawMessage(`{"changed":true,"version":1}`)))

		changes, _, err := r.ChangesOf(ctx, 0, 1, nil, "older")
		require.NoError(t, err)
		assert.Equal(t, []int64{2}, changeCursors(changes), "the concept's row: the move's row takes no place of it")
		assert.Equal(t, []string{actionConceptPut}, changeKinds(changes))

		changes, _, err = r.Changes(ctx, 0, 10, nil)
		require.NoError(t, err)
		assert.Equal(t, []int64{1, 2}, changeCursors(changes))
		assert.Equal(t, []string{"bundle.migrate", actionConceptPut}, changeKinds(changes))
		assert.Empty(t, changes[0].Path, "a whole bundle's row shows with no path")
	})
}

// entryKinds are the actions of a list of the log's rows, in their order.
func entryKinds(entries []store.AuditEntry) []string {
	out := make([]string, len(entries))
	for i := range entries {
		out[i] = entries[i].Action
	}
	return out
}

// changeCursors is the cursors of the changes, in their order.
func changeCursors(changes []store.Change) []int64 {
	out := make([]int64, len(changes))
	for i := range changes {
		out[i] = changes[i].Cursor
	}
	return out
}

// changeKinds is the kinds of the changes, in their order.
func changeKinds(changes []store.Change) []string {
	out := make([]string, len(changes))
	for i := range changes {
		out[i] = changes[i].Kind
	}
	return out
}
