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
	mustSend(t, r, w)
}

func auditDetail(t *testing.T, entry *AuditEntry) map[string]any {
	t.Helper()
	var detail map[string]any
	require.NoError(t, json.Unmarshal(entry.Detail, &detail), "the detail of %s %s", entry.Action, entry.Path)
	return detail
}

// A bundle's creation, refresh and read back are the suite's (storetest.Core);
// what stands here needs the graph: a concept seeded natively and counted by label.
func TestBundlesAreListedWithTheirCountsAndDeleted(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()

	kb, err := r.UpsertBundle(ctx, "kb", "Knowledge", "what we know", "0.3", nil)
	require.NoError(t, err)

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
	for _, label := range []string{helixdb.LabelConcept, helixdb.LabelChunk, helixdb.LabelVersion} {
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
