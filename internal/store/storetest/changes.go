package storetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Changes is the suite of the change feed: what it shows, oldest first, after an exclusive cursor, with its head
// read in the same snapshot, under a token's bundles, and newest first for the console.
func Changes(t *testing.T, newStore Factory) {
	t.Helper()

	// The kinds the feed shows are one list — seventeen, each once — and a whole bundle's actions are changes
	// too, with no path. Two documents state the number in words (docs/mcp.md §6 and §6a).
	t.Run("the feed's kinds are one list", func(t *testing.T) {
		kinds := store.ChangeKinds()
		require.Len(t, kinds, 17)
		seen := make(map[string]bool, len(kinds))
		for _, kind := range kinds {
			assert.False(t, seen[kind], "%s is listed once", kind)
			seen[kind] = true
		}
		for _, kind := range []string{"bundle.import", "bundle.delete"} {
			assert.True(t, seen[kind], "a whole bundle's action is a change too")
		}
	})

	// The change feed shows what changed the knowledge, oldest first, after an exclusive cursor; its head is
	// the log's; a baseline at the head is empty; a row of a write that changed nothing is not a change, nor is
	// a token's or a lint run's; a whole bundle's row has no path; the version comes from the detail; a token's
	// restriction is a restriction.
	t.Run("the feed shows what changed the knowledge", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		alpha := seedBundle(t, r, "alpha")
		beta := seedBundle(t, r, "beta")

		// seq 1: a token's row is not a change.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionTokenCreate, "", "agent", nil))
		// seq 2: a write that changed nothing is hidden.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, pathNotesA, json.RawMessage(`{"changed":false,"version":1}`)))
		// seq 3.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, pathNotesA, json.RawMessage(`{"changed":true,"version":2}`)))
		// seq 4: a whole bundle's row, its path a directory.
		require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", beta.ID, "/dir", json.RawMessage(`{"concepts":3}`)))
		// seq 5: no `changed` at all — shown.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, beta.ID, "notes/b", json.RawMessage(`{"version":1}`)))
		// seq 6: a lint run's summary is not a change.
		require.NoError(t, r.Audit(ctx, "", harnessCLI, "bundle.lint_fix", alpha.ID, "", json.RawMessage(`{"fixed":1}`)))
		// seq 7.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptDelete, alpha.ID, "notes/old", json.RawMessage(`{"deleted":true,"version":4,"changed":true}`)))

		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(7), head)

		// The baseline at the head: nothing, and the head again.
		changes, at, err := r.Changes(ctx, head, 10, nil)
		require.NoError(t, err)
		assert.Empty(t, changes)
		assert.Equal(t, int64(7), at)
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, actionConceptPut, alpha.ID, "notes/new", json.RawMessage(`{"changed":true,"version":1}`))) // seq 8: after the baseline
		changes, at, err = r.Changes(ctx, head, 10, nil)
		require.NoError(t, err)
		require.Len(t, changes, 1)
		assert.Equal(t, int64(8), changes[0].Cursor, "only what came after the baseline")
		assert.Equal(t, int64(8), at)

		// Pages, oldest first, with an exclusive cursor; limit+1 is the caller's.
		changes, at, err = r.Changes(ctx, 0, 3, nil)
		require.NoError(t, err)
		require.Len(t, changes, 3)
		assert.Equal(t, []int64{3, 4, 5}, changeCursors(changes))
		assert.Equal(t, []string{tokenTok, "", tokenTok}, []string{changes[0].TokenID, changes[1].TokenID, changes[2].TokenID},
			"a row names its token by the id beside the actor; a row that carries none answers none")
		assert.Equal(t, int64(8), at, "the head is read with the page, in one snapshot")
		changes, _, err = r.Changes(ctx, 5, 10, nil)
		require.NoError(t, err)
		assert.Equal(t, []int64{7, 8}, changeCursors(changes))
		changes, _, err = r.Changes(ctx, 0, 1000, nil)
		require.NoError(t, err)
		require.Len(t, changes, 5)
		assert.Equal(t, []string{actionConceptPut, "bundle.import", actionConceptPut, actionConceptDelete, actionConceptPut}, changeKinds(changes))

		by := map[int64]store.Change{}
		for _, c := range changes {
			by[c.Cursor] = c
		}
		assert.Equal(t, pathNotesA, by[3].Path)
		assert.Equal(t, 2, by[3].Version, "the version after the change, from the detail")
		assert.Equal(t, "alpha", by[3].Bundle)
		assert.Equal(t, actorAnn, by[3].Actor)
		assert.Empty(t, by[4].Path, "a whole bundle's row shows no path")
		assert.Equal(t, "beta", by[4].Bundle)
		assert.Zero(t, by[4].Version, "a bundle-wide change has no version")
		assert.Equal(t, 1, by[5].Version, "a row without `changed` is a change, with its version")
		assert.Equal(t, 4, by[7].Version, "a delete's row carries the version it had")
		assert.Equal(t, actorImport, by[4].Actor)

		// The token's restriction: by the bundle's id, and a row of no bundle or of another bundle never appears.
		for _, tc := range []struct {
			bundles []string
			want    []int64
		}{
			{[]string{alpha.ID}, []int64{3, 7, 8}},
			{[]string{beta.ID}, []int64{4, 5}},
			{[]string{alpha.ID, beta.ID}, []int64{3, 4, 5, 7, 8}},
			{[]string{"00000000-0000-0000-0000-000000000000"}, []int64{}},
		} {
			changes, _, err = r.Changes(ctx, 0, 1000, tc.bundles)
			require.NoError(t, err)
			require.Len(t, changes, len(tc.want), "restricted to %v", tc.bundles)
			assert.Equal(t, tc.want, changeCursors(changes), "restricted to %v", tc.bundles)
		}

		// The newest changes first — the console's first page: read backwards under the filter itself, so beta's
		// newest is shown although two rows of alpha came after them in the log, and the head is still the whole
		// log's, where a poll resumes.
		recent, at, err := r.RecentChanges(ctx, 3, nil)
		require.NoError(t, err)
		assert.Equal(t, []int64{8, 7, 5}, changeCursors(recent), "newest first, cut to the limit on the engine")
		assert.Equal(t, int64(8), at, "the head is read with the page, in one snapshot")
		recent, at, err = r.RecentChanges(ctx, 3, []string{beta.ID})
		require.NoError(t, err)
		assert.Equal(t, []int64{5, 4}, changeCursors(recent), "the bundle's own newest, whatever came after them in the log")
		assert.Equal(t, int64(8), at, "and the head is the whole log's")
		recent, _, err = r.RecentChanges(ctx, 1, []string{alpha.ID})
		require.NoError(t, err)
		assert.Equal(t, []int64{8}, changeCursors(recent))
		recent, _, err = r.RecentChanges(ctx, 0, nil)
		require.NoError(t, err)
		assert.Empty(t, recent, "no limit asked: no rows")
		recent, _, err = r.RecentChanges(ctx, 3, []string{"00000000-0000-0000-0000-000000000000"})
		require.NoError(t, err)
		assert.Empty(t, recent)

		// The newest rows first, for the admin log; and eight rows in all, the feed's five and the three it hides.
		entries, err := r.RecentAudit(ctx, 2)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		assert.Equal(t, int64(8), entries[0].ID)
		assert.Equal(t, int64(7), entries[1].ID)
		entries, err = r.AuditAfter(ctx, 0, 100)
		require.NoError(t, err)
		assert.Len(t, entries, 8)
	})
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
