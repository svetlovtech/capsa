package storetest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Audit is the suite of the audit log and the change feed, through the store.
func Audit(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("an audit row on its own is one transaction", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		before := time.Now()
		require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", "", pathAMD, nil))

		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(1), head)

		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, int64(1), entries[0].ID, "the row's id is its seq")
		assert.Equal(t, actorImport, entries[0].Actor)
		assert.Equal(t, "bundle.import", entries[0].Action)
		assert.Equal(t, pathAMD, entries[0].Path)
		assert.JSONEq(t, `{}`, string(entries[0].Detail))
		assert.WithinDuration(t, before, entries[0].CreatedAt, time.Second, "the server's clock")

		// A second row: the page below begins after it.
		b := seedBundle(t, r, "kb")
		require.NoError(t, r.Audit(ctx, "tok-1", actorAnn, actionConceptPut, b.ID, pathNotesA, json.RawMessage(`{"changed":true,"version":2}`)))

		// A bundle that is gone names itself in the detail.
		require.NoError(t, r.Audit(ctx, "", store.ScopeAdmin, "bundle.delete", "00000000-0000-0000-0000-00000000dead", "", json.RawMessage(`{"slug":"old"}`)))
		changes, _, err := r.Changes(ctx, 2, 10, nil)
		require.NoError(t, err)
		require.Len(t, changes, 1)
		assert.Equal(t, store.Change{Cursor: 3, At: changes[0].At, Kind: "bundle.delete", Actor: store.ScopeAdmin, Bundle: slugOld}, changes[0])
	})
	t.Run("the audit sequence survives eight writers", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		const writers, each = 8, 25
		rowsFromEightWriters(t, r)

		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(writers*each), head)
		entries, err := r.AuditAfter(ctx, 0, writers*each)
		require.NoError(t, err)
		require.Len(t, entries, writers*each)
		for i, entry := range entries {
			require.Equal(t, int64(i+1), entry.ID, "distinct, and not one missing")
		}
	})
	t.Run("the change feed shows what changed the knowledge", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		alpha := seedBundle(t, r, "alpha")
		beta := seedBundle(t, r, "beta")

		// seq 1: a token's row is not a change.
		require.NoError(t, r.Audit(ctx, tokenTok, actorAnn, "token.create", "", "agent", nil))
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
		assert.Equal(t, []int64{3, 4, 5}, cursors(changes))
		assert.Equal(t, []string{tokenTok, "", tokenTok}, []string{changes[0].TokenID, changes[1].TokenID, changes[2].TokenID},
			"a row names its token by the id beside the actor; a row that carries none answers none")
		assert.Equal(t, int64(8), at, "the head is read with the page, in one snapshot")
		changes, _, err = r.Changes(ctx, 5, 10, nil)
		require.NoError(t, err)
		assert.Equal(t, []int64{7, 8}, cursors(changes))
		changes, _, err = r.Changes(ctx, 0, 1000, nil)
		require.NoError(t, err)
		require.Len(t, changes, 5)
		assert.Equal(t, []string{actionConceptPut, "bundle.import", actionConceptPut, actionConceptDelete, actionConceptPut}, kinds(changes))

		by := map[int64]store.Change{}
		for _, c := range changes { //nolint:gocritic // rangeValCopy: a page's rows read by value, 136 bytes a row; the loop writes through none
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

		// The token's restriction: by the bundle's id, and a row of no bundle or
		// of another bundle never appears.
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
			assert.Equal(t, tc.want, cursors(changes), "restricted to %v", tc.bundles)
		}

		// The newest changes first — the console's first page: read backwards
		// under the filter itself, so beta's newest is shown although two rows
		// of alpha came after them in the log, and the head is still the whole
		// log's, where a poll resumes.
		recent, at, err := r.RecentChanges(ctx, 3, nil)
		require.NoError(t, err)
		assert.Equal(t, []int64{8, 7, 5}, cursors(recent), "newest first, cut to the limit on the engine")
		assert.Equal(t, int64(8), at, "the head is read with the page, in one snapshot")
		recent, at, err = r.RecentChanges(ctx, 3, []string{beta.ID})
		require.NoError(t, err)
		assert.Equal(t, []int64{5, 4}, cursors(recent), "the bundle's own newest, whatever came after them in the log")
		assert.Equal(t, int64(8), at, "and the head is the whole log's")
		recent, _, err = r.RecentChanges(ctx, 1, []string{alpha.ID})
		require.NoError(t, err)
		assert.Equal(t, []int64{8}, cursors(recent))
		recent, _, err = r.RecentChanges(ctx, 0, nil)
		require.NoError(t, err)
		assert.Empty(t, recent, "no limit asked: no rows")
		recent, _, err = r.RecentChanges(ctx, 3, []string{"00000000-0000-0000-0000-000000000000"})
		require.NoError(t, err)
		assert.Empty(t, recent)

		// The newest rows first, for the admin log.
		entries, err := r.RecentAudit(ctx, 2)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		assert.Equal(t, int64(8), entries[0].ID)
		assert.Equal(t, int64(7), entries[1].ID)
	})
}

// cursors are the pages' numbers of a list of changes, in its order.
func cursors(changes []store.Change) []int64 {
	out := make([]int64, len(changes))
	for i, c := range changes { //nolint:gocritic // rangeValCopy: a page's rows read by value, 136 bytes a row; the loop writes through none
		out[i] = c.Cursor
	}
	return out
}

// kinds are the actions of a list of changes, in its order.
func kinds(changes []store.Change) []string {
	out := make([]string, len(changes))
	for i, c := range changes { //nolint:gocritic // rangeValCopy: a page's rows read by value, 136 bytes a row; the loop writes through none
		out[i] = c.Kind
	}
	return out
}
