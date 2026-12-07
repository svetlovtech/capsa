package store

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// The listing of the bundles counts in one request (step H1l). It was 1 + N:
// a page of every bundle, then a page of the ids of each bundle's concepts —
// every concept's id over the wire, to learn a number — and the service a
// count of pending chunks a bundle more: 1 + 2N. Now both counts are the
// engine's groupCount inside the request that lists, and nothing more is
// sent. The pending count is CountPendingChunks' rule, in both of its
// states: a model named, and none.
func TestListBundlesCountsInOneRequest(t *testing.T) {
	ctx := t.Context()
	r, wire := wiredRepo(t, testdb.New(t))
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, slugOther)
	seedBundle(t, r, "empty")
	for i, b := range []*Bundle{kb, kb, other} {
		// A concept as a write hangs it: under the bundle's edge — the listing
		// walks the edges, as the searches and the deletion do.
		res, err := r.UpsertConceptIf(ctx, concept(b.ID, fmt.Sprintf("notes/%d", i), "seeded"), "seeder", WriteOptions{})
		require.NoError(t, err)
		id := res.ID
		seedChunk(t, r, id, &chunkSpec{ord: 0, heading: "h", text: "no vector"})
		seedChunk(t, r, id, &chunkSpec{ord: 1, heading: "h", text: textModels, vec: unit(0), model: "m"})
		seedChunk(t, r, id, &chunkSpec{ord: 2, heading: "h", text: "another model's", vec: unit(1), model: slugOther})
	}
	// CountChunks is the strip's pair over every bundle (step U1g): one
	// request, and the totals the listing's rows add up to.
	for _, tc := range []struct {
		model       string
		kb, pending int64 // the chunks of kb and of other pending for model; empty has none
	}{
		{"m", 4, 2}, // no vector, or one another model made
		{"", 2, 1},  // no model named: only a missing vector
	} {
		wire.take()
		list, err := r.ListBundles(ctx, tc.model)
		require.NoError(t, err)
		seen := wire.take()
		assert.Len(t, seen, 1, "one request, whatever the bundles: %v", wireNames(seen))
		if len(seen) == 1 {
			assert.Equal(t, "list_bundles", seen[0].name)
		}
		require.Len(t, list, 3)
		assert.Equal(t, []string{"empty", "kb", slugOther}, wireSlugs(list), "by slug")
		assert.Equal(t, []int64{0, 2, 1}, wireConcepts(list))
		assert.Equal(t, []int64{0, tc.kb, tc.pending}, wirePendings(list))
		// Chunks and indexed — the pair of the strip, a row a bundle.
		assert.Equal(t, []int64{0, 6, 3}, wireOf(list, func(b BundleWithCount) int64 { return b.Chunks }))
		wantIndexed := []int64{0, 2, 1} // the model's own
		if tc.model == "" {
			wantIndexed = []int64{0, 4, 2} // any vector
		}
		assert.Equal(t, wantIndexed, wireOf(list, func(b BundleWithCount) int64 { return b.Indexed }))
		for i := range list {
			assert.Equal(t, list[i].Chunks-list[i].Pending, list[i].Indexed, "%s: indexed is what is not pending", list[i].Slug)
		}
		// The rule is the one count of a bundle's status.
		for i := range list {
			if list[i].Concepts == 0 {
				continue
			}
			n, err := r.CountPendingChunks(ctx, list[i].ID, tc.model)
			require.NoError(t, err)
			assert.Equal(t, int64(n), list[i].Pending, "%s: the listing's pending count is the one of a bundle's status", list[i].Slug)
		}
	}
}

// An empty graph lists nothing, in one request.
func TestListBundlesOfNothing(t *testing.T) {
	r, wire := wiredRepo(t, testdb.New(t))
	list, err := r.ListBundles(t.Context(), "m")
	require.NoError(t, err)
	assert.Empty(t, list)
	assert.Len(t, wire.take(), 1)
}

func wireNames(seen []wireReq) []string {
	out := make([]string, len(seen))
	for i := range seen {
		out[i] = seen[i].name
	}
	return out
}

func wireSlugs(list []BundleWithCount) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].Slug
	}
	return out
}

func wireConcepts(list []BundleWithCount) []int64 {
	out := make([]int64, len(list))
	for i := range list {
		out[i] = list[i].Concepts
	}
	return out
}

// wireOf is one count of every bundle, by the listing's order.
func wireOf(list []BundleWithCount, of func(BundleWithCount) int64) []int64 {
	out := make([]int64, len(list))
	for i := range list {
		out[i] = of(list[i])
	}
	return out
}

func wirePendings(list []BundleWithCount) []int64 {
	out := make([]int64, len(list))
	for i := range list {
		out[i] = list[i].Pending
	}
	return out
}
