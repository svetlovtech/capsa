package store

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// seedConceptIn stores a bare Concept node of the bundle — its `bundle_id` is
// what a listing counts — behind a HAS_CONCEPT edge, with a chunk and a
// version under it: what a deletion has to take away.
func seedConceptIn(t *testing.T, r *Repo, b *Bundle, path string) {
	t.Helper()
	w := newWrite("seed_concept_in")
	w.Lookup("b", helixdb.LabelBundle, "slug", w.Str("slug", b.Slug))
	w.Bind("c", helix.G().N(helix.NodeVar("b")).AddN(helixdb.LabelConcept, helix.Props{
		helix.Prop(conceptKeyProp, w.Str(conceptKeyProp, b.Slug+"/"+path)), helix.Prop("bundle", w.Str("bundle", b.Slug)),
		helix.Prop("bundle_id", w.Str("bundle_id", b.ID)), helix.Prop("path", w.Str("path", path)),
		helix.Prop(extraVersion, helix.ExprVal(int64(1))),
	}))
	w.Bind("e", helix.G().N(helix.NodeVar("b")).AddE(helixdb.EdgeHasConcept, helix.NodeVar("c"), nil))
	w.Bind("k", helix.G().N(helix.NodeVar("c")).AddN(helixdb.LabelChunk, helix.Props{helix.Prop(chunkOrdProp, helix.ExprVal(int64(0)))}))
	w.Bind("ke", helix.G().N(helix.NodeVar("c")).AddE(helixdb.EdgeHasChunk, helix.NodeVar("k"), nil))
	w.Bind("v", helix.G().N(helix.NodeVar("c")).AddN(helixdb.LabelVersion, helix.Props{helix.Prop(extraVersion, helix.ExprVal(int64(1)))}))
	w.Bind("ve", helix.G().N(helix.NodeVar("c")).AddE(helixdb.EdgeHasVersion, helix.NodeVar("v"), nil))
	w.Bind("ep", helix.G().N(helix.NodeVar("b")).AddN(helixdb.LabelEpisode, helix.Props{helix.Prop(auditSeqProp, helix.ExprVal(float64(1)))}))
	w.Bind("ee", helix.G().N(helix.NodeVar("b")).AddE(helixdb.EdgeHasEpisode, helix.NodeVar("ep"), nil))
	mustSend(t, r, w)
}

func auditDetail(t *testing.T, entry *AuditEntry) map[string]any {
	t.Helper()
	var detail map[string]any
	require.NoError(t, json.Unmarshal(entry.Detail, &detail), "the detail of %s %s", entry.Action, entry.Path)
	return detail
}

func TestBundlesAreCreatedRefreshedListedAndDeleted(t *testing.T) {
	r := newRepo(t)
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
	require.ErrorIs(t, err, ErrNotFound)

	ops, err := r.UpsertBundle(ctx, slugOps, "Operations", "", "", nil)
	require.NoError(t, err)
	assert.Equal(t, "0.3", ops.OKFVersion, "an empty version is the one the service wrote")
	seedConceptIn(t, r, kb, pathNotesA)
	list, err := r.ListBundles(ctx, "m")
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "kb", list[0].Slug, "by slug")
	assert.Equal(t, int64(1), list[0].Concepts)
	assert.Equal(t, slugOps, list[1].Slug)
	assert.Zero(t, list[1].Concepts, "ops has no concepts yet")

	// The deletion takes everything that hung under the bundle, with its row.
	require.NoError(t, r.DeleteBundle(ctx, "kb", &AuditRow{Actor: ScopeAdmin, Action: "bundle.delete", Extra: map[string]any{"slug": "kb"}}))
	for _, label := range []string{helixdb.LabelConcept, helixdb.LabelChunk, helixdb.LabelVersion, helixdb.LabelEpisode} {
		assert.Zero(t, countNodes(ctx, t, r, label), "%s went with the bundle", label)
	}
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelBundle), "ops stands, alone")
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "bundle.delete", rows[0].Action)
	assert.Equal(t, "kb", rows[0].Path, "a bundle's row names the slug where a concept's names the path")
	assert.Equal(t, "kb", auditDetail(t, &rows[0])["slug"])
	require.ErrorIs(t, r.DeleteBundle(ctx, "kb", nil), ErrNotFound, "once")
	_, err = r.GetBundle(ctx, "kb")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestCreateBundleIsCreateOnlyWithItsRow(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b, err := r.CreateBundle(ctx, "kb", "Knowledge", "d", "0.3", nil,
		&AuditRow{Actor: ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{"slug": "kb"}})
	require.NoError(t, err)
	assert.Len(t, b.ID, 36)
	rows, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, actionBundleCreate, rows[0].Action)
	assert.Equal(t, "kb", rows[0].Path)
	assert.Equal(t, "kb", auditDetail(t, &rows[0])["slug"])

	// A taken slug is refused — not typed, as the unique violation was —
	// and nothing is written: no node, no row.
	_, err = r.CreateBundle(ctx, "kb", "Again", "", "0.3", nil, &AuditRow{Actor: ScopeAdmin, Action: actionBundleCreate})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is taken")
	stored, err := r.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.Equal(t, "Knowledge", stored.Title, "nothing was written over it")
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "and no second row")

	// A row that cannot be written takes the creation back.
	_, err = r.CreateBundle(ctx, "fresh", "", "", "0.3", nil, &AuditRow{Actor: ScopeAdmin, Action: actionBundleCreate, Extra: map[string]any{extraBad: make(chan int)}})
	require.Error(t, err)
	_, err = r.GetBundle(ctx, "fresh")
	require.ErrorIs(t, err, ErrNotFound, "nothing is left behind by a refused row")

	// Without an audit there is no row: the import's way of a bare bundle.
	_, err = r.CreateBundle(ctx, "bare", "", "", "0.3", nil, nil)
	require.NoError(t, err)
	rows, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, rows, 1)
}

// A bundle created on one slug by two requests at once: one node, one uuid.
func TestTwoWritersOfOneNewBundleMakeOneNode(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	type made struct {
		b   *Bundle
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
	assert.Equal(t, int64(1), countNodes(t.Context(), t, r, helixdb.LabelBundle))
	stored, err := r.GetBundle(ctx, "kb")
	require.NoError(t, err)
	assert.True(t, ids[stored.ID])
	assert.False(t, stored.CreatedAt.IsZero())
}
