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
func Changes(t *testing.T, newStore Factory) {
	t.Helper()

	// The kinds the feed shows are one list — eighteen, each once — and a whole bundle's actions are changes
	// too, with no path. Two documents state the number in words (docs/mcp.md §6 and §6a).
	t.Run("the feed's kinds are one list", func(t *testing.T) {
		kinds := store.ChangeKinds()
		require.Len(t, kinds, 18)
		seen := make(map[string]bool, len(kinds))
		for _, kind := range kinds {
			assert.False(t, seen[kind], "%s is listed once", kind)
			seen[kind] = true
		}
		for _, kind := range []string{"bundle.import", "bundle.delete", "bundle.migrate"} {
			assert.True(t, seen[kind], "a whole bundle's action is a change too")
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
