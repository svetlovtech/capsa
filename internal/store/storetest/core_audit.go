package storetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// CoreAudit is the core's suite as far as it reads the audit log: RecentAudit and AuditHead are the core's own, so
// a lifted test of any family asserts through them on either store.
func CoreAudit(t *testing.T, newStore Factory) {
	t.Helper()

	auditDetail := func(t *testing.T, entry *store.AuditEntry) map[string]any {
		t.Helper()
		var detail map[string]any
		require.NoError(t, json.Unmarshal(entry.Detail, &detail), "the detail of %s %s", entry.Action, entry.Path)
		return detail
	}

	// A creation stores the bundle and its row; a taken slug writes no second row.
	t.Run("a bundle's creation carries its row", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b, err := r.CreateBundle(ctx, "kb", "Knowledge", "d", "0.3", nil,
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"slug": "kb"}})
		require.NoError(t, err)
		assert.Len(t, b.ID, 36)
		rows, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, actionBundleCreate, rows[0].Action)
		assert.Equal(t, "kb", rows[0].Path)
		assert.Equal(t, "kb", auditDetail(t, &rows[0])["slug"])

		// A taken slug is refused by the contract and nothing is written: no node, no row.
		_, err = r.CreateBundle(ctx, "kb", "Again", "", "0.3", nil, &store.AuditRow{Actor: store.ScopeAdmin, Action: actionBundleCreate})
		require.ErrorIs(t, err, store.ErrExists)
		assert.EqualError(t, err, "create bundle: slug kb is taken")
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

	// The greatest number of one bundle's rows moves with a write of that bundle alone: a write of another bundle,
	// and a row of none (a token's), leave it where it was. It is the key a bundle's lint is answered under.
	t.Run("a bundle's head moves with its own rows alone", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb, err := r.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
		require.NoError(t, err)
		other, err := r.UpsertBundle(ctx, "other", "Other", "", "0.3", nil)
		require.NoError(t, err)
		head, err := r.BundleAuditHead(ctx, kb.ID)
		require.NoError(t, err)
		assert.Zero(t, head, "before the bundle's first row")
		for _, path := range []string{textOne, textTwo} {
			_, err = r.UpsertConceptIn(ctx, coreConcept(kb.ID, path, path), kb, actorEditor, store.WriteOptions{
				Audit: &store.AuditRow{TokenID: "mem_suite", Actor: actorEditor, Action: "concept.put"}})
			require.NoError(t, err)
		}
		head, err = r.BundleAuditHead(ctx, kb.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(2), head, "the greatest number of its two rows")
		require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", "", pathAMD, nil))
		_, err = r.UpsertConceptIn(ctx, coreConcept(other.ID, textOne, textOne), other, actorEditor, store.WriteOptions{
			Audit: &store.AuditRow{TokenID: "mem_suite", Actor: actorEditor, Action: "concept.put"}})
		require.NoError(t, err)
		again, err := r.BundleAuditHead(ctx, kb.ID)
		require.NoError(t, err)
		assert.Equal(t, head, again, "a row of another bundle, and one of none, move it not")
	})

	// The newest rows are read backwards from the head, each with its actor, its action and its detail; the head
	// is the newest number. A limit of zero is no rows.
	t.Run("the newest rows are read backwards from the head", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Zero(t, head, "before the first row")
		rows, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		assert.Empty(t, rows)

		kb, err := r.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
		require.NoError(t, err)
		for _, path := range []string{textOne, textTwo, textThree} {
			_, err := r.UpsertConceptIn(ctx, coreConcept(kb.ID, path, path), kb, actorEditor, store.WriteOptions{
				Audit: &store.AuditRow{TokenID: "mem_suite", Actor: actorEditor, Action: "concept.put"}})
			require.NoError(t, err)
		}
		head, err = r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(3), head, "the newest number")
		rows, err = r.RecentAudit(ctx, 2)
		require.NoError(t, err)
		require.Len(t, rows, 2, "at most the limit")
		assert.Equal(t, []int64{3, 2}, []int64{rows[0].ID, rows[1].ID}, "the newest first")
		assert.Equal(t, []string{textThree, textTwo}, []string{rows[0].Path, rows[1].Path})
		assert.Equal(t, "concept.put", rows[0].Action)
		assert.Equal(t, actorEditor, rows[0].Actor)
		detail := auditDetail(t, &rows[0])
		assert.Equal(t, true, detail["created"])
		assert.Equal(t, float64(1), detail["version"])

		// A write that changes nothing writes its row alone, and the log shows it like any other.
		_, err = r.UpsertConceptIn(ctx, coreConcept(kb.ID, textThree, textThree), kb, actorEditor, store.WriteOptions{
			Audit: &store.AuditRow{TokenID: "mem_suite", Actor: actorEditor, Action: "concept.put"}})
		require.NoError(t, err)
		rows, err = r.RecentAudit(ctx, 1)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, int64(4), rows[0].ID)
		detail = auditDetail(t, &rows[0])
		assert.Equal(t, false, detail["created"])
		assert.Equal(t, false, detail["changed"])

		rows, err = r.RecentAudit(ctx, 0)
		require.NoError(t, err)
		assert.Empty(t, rows, "a limit of zero is no rows")
	})

	// A row written without an actor is read with an empty one: the import makes a bundle without naming who.
	t.Run("a row written without an actor is read with an empty one", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		_, err := r.CreateBundle(ctx, "kb", "Knowledge", "", "0.3", nil, &store.AuditRow{Action: actionBundleCreate})
		require.NoError(t, err)
		rows, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, actionBundleCreate, rows[0].Action)
		assert.Equal(t, "", rows[0].Actor)
	})
}
