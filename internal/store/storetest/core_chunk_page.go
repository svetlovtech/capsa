package storetest

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The chunks of one concept: in ordinal order, after a bound, each with the size and the hash of its text and
// the state of its vector — pending by the exact rule — and never the text nor the vector.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func theChunksOfOneConceptAreListedWithTheStateOfTheirVectors(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	_, res := putChunks(t, r)

	chunks, err := r.ListChunksOf(ctx, res.ID, -1, 0, "m")
	require.NoError(t, err)
	assert.Equal(t, []store.ChunkSummary{
		{Ord: 0, Heading: "a", Size: 5, Hash: fingerprint("a", "first"), Pending: true},
		{Ord: 1, Heading: "a", Size: 6, Hash: fingerprint("a", "second"), EmbeddingModel: "m"},
		{Ord: 2, Heading: "a", Size: 5, Hash: fingerprint("a", "third"), Pending: true},
	}, chunks)

	// With no model named every vector is as good as any other's: only a missing one is pending.
	chunks, err = r.ListChunksOf(ctx, res.ID, -1, 0, "")
	require.NoError(t, err)
	assert.Equal(t, []bool{true, false, true}, []bool{chunks[0].Pending, chunks[1].Pending, chunks[2].Pending})

	// A bound and a limit cut the page; the pending rule holds inside it.
	chunks, err = r.ListChunksOf(ctx, res.ID, 0, 1, "m")
	require.NoError(t, err)
	assert.Equal(t, []int{1}, []int{chunks[0].Ord})
	assert.False(t, chunks[0].Pending)
	chunks, err = r.ListChunksOf(ctx, res.ID, 0, 0, "m")
	require.NoError(t, err)
	assert.Equal(t, []int{1, 2}, []int{chunks[0].Ord, chunks[1].Ord})

	chunks, err = r.ListChunksOf(ctx, goneID, -1, 0, "m")
	require.NoError(t, err)
	assert.Empty(t, chunks, "a concept that is not there has none")
}

// The chunks of one concept that are pending for a model, in ordinal order, each with its concept's path,
// version and title: what a write of that concept embeds. Another model's vector is pending too, and the read
// writes nothing.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func thePendingChunksOfOneConceptAreListedForItsWrite(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	_, res := putChunks(t, r)

	pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
	require.NoError(t, err)
	require.Len(t, pending, 2)
	assert.Equal(t, []int{0, 2}, []int{pending[0].Ord, pending[1].Ord})
	assert.Equal(t, store.PendingChunk{ConceptID: res.ID, Ord: 0, Path: "a", Heading: "a", Text: "first", Version: 1, Title: "a"}, pending[0])

	pending, err = r.ListPendingChunksOf(ctx, res.ID, "other")
	require.NoError(t, err)
	assert.Len(t, pending, 3, "a vector another model made is pending for this one")
	pending, err = r.ListPendingChunksOf(ctx, res.ID, "")
	require.NoError(t, err)
	assert.Len(t, pending, 2, "with no model named only a missing one is")
	pending, err = r.ListPendingChunksOf(ctx, goneID, "m")
	require.NoError(t, err)
	assert.Empty(t, pending, "a concept that is not there has none")
}

// The sidecar's read: a page of a bundle's concepts with their chunks — the import's, with the model of each
// vector and no vector; the export's, the vectors one identity made — and the files by their keys.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aPageOfConceptsComesWithItsChunksAndTheFilesByTheirKeys(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b, res := putChunks(t, r)
	other, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "b", "no chunks"), b, actorEditor, store.WriteOptions{})
	require.NoError(t, err)

	page, last, more, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb"})
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Equal(t, res.ID, page[0].ID)
	assert.Equal(t, "a", page[0].Path)
	assert.Equal(t, 1, page[0].Version)
	assert.Equal(t, "a", page[0].Title)
	assert.Equal(t, coreConcept(b.ID, "a", "three chunks").ContentHash, page[0].Hash)
	assert.Nil(t, page[0].Rank)
	require.Len(t, page[0].Chunks, 3)
	assert.Equal(t, store.ChunkVector{Ord: 0, Heading: "a", Text: "first"}, page[0].Chunks[0], "no model made this one")
	assert.Equal(t, store.ChunkVector{Ord: 1, Heading: "a", Text: "second", Model: "m"}, page[0].Chunks[1])
	assert.Empty(t, page[1].Chunks, "a concept without chunks is in the page")
	assert.Equal(t, "b", last)
	assert.False(t, more)

	page, _, _, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Equal(t, []store.ChunkVector{{Ord: 1, Heading: "a", Text: "second", Vector: unitVector(1)}}, page[0].Chunks,
		"the identity's chunks, without the name of a model")
	assert.Empty(t, page[1].Chunks)

	// A limit of one: the first concept, and more follow; the next page is the last.
	page, last, more, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Limit: 1})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "a", last)
	assert.True(t, more)
	page, last, more, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", After: "a", Limit: 1})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "b", last)
	assert.False(t, more)

	// By keys: the concepts named, a key that is not there left out, and no more.
	page, _, more, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/b", "kb/a", "kb/none"}})
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.ElementsMatch(t, []int64{res.ID, other.ID}, []int64{page[0].ID, page[1].ID})
	assert.False(t, more)

	files, err := r.ConceptFilesByKeys(ctx, []string{"kb/b", "kb/a", "kb/none"})
	require.NoError(t, err)
	assert.Equal(t, []store.ConceptContent{
		{ID: res.ID, Path: "a", Content: coreConcept(b.ID, "a", "three chunks").Content},
		{ID: other.ID, Path: "b", Content: coreConcept(b.ID, "b", "no chunks").Content}}, files)
	files, err = r.ConceptFilesByKeys(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, files)
}

// The page of the pending chunks over the whole installation: the concepts in the order of their keys, each
// chunk once in a walk, the concept behind each its own; a cursor whose concept is gone is the beginning.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func thePendingChunksAreWalkedInTheOrderOfTheKeys(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "other")
	putChunked(t, r, kb, "a", "a-0", "a-1", "a-2")
	putChunked(t, r, other, "b", "b-0", "b-1")

	page, err := r.ListPendingChunks(ctx, 3, "m")
	require.NoError(t, err)
	require.Len(t, page, 3)

	all := make([]store.PendingChunk, 0, 2*4)
	seen := map[store.ChunkKey]bool{}
	key := store.ChunkKey{}
	for range 4 {
		page, err = r.ListPendingChunksAfter(ctx, 2, "m", key)
		require.NoError(t, err)
		for _, c := range page {
			assert.False(t, seen[store.ChunkKey{ConceptID: c.ConceptID, Ord: c.Ord}], "a chunk is listed once in a walk")
			seen[store.ChunkKey{ConceptID: c.ConceptID, Ord: c.Ord}] = true
			// The pairing: a listed chunk's concept is its own — the heading is the concept's path.
			assert.Equal(t, c.Path, c.Heading)
			assert.Equal(t, fmt.Sprintf("%s-%d", c.Path, c.Ord), c.Text)
			assert.Equal(t, 1, c.Version)
			key = store.ChunkKey{ConceptID: c.ConceptID, Ord: c.Ord}
			all = append(all, c)
		}
	}
	assert.Len(t, all, 5, "three chunks of a, two of b, across two bundles")
	// The order is the keys': kb/a's three chunks, then other/b's two.
	assert.Equal(t, []string{"a", "a", "a", "b", "b"}, pendingPaths(all))

	// A cursor whose concept is gone is the beginning of the page.
	page, err = r.ListPendingChunksAfter(ctx, 10, "m", store.ChunkKey{ConceptID: goneID, Ord: 1})
	require.NoError(t, err)
	assert.Len(t, page, 5)
}

// The bundles are listed with the counts of their chunks: a row a bundle, by slug. What is pending depends on
// the model named and what is indexed is what is not; each row's pending is the count the bundle's status answers.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func theBundlesAreListedWithTheCountsOfTheirChunks(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "other")
	seedBundle(t, r, "empty")
	for i, b := range []*store.Bundle{kb, kb, other} {
		res := putChunked(t, r, b, fmt.Sprintf("notes/%d", i), "no vector", "the model's own", "another model's")
		n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{1}, [][]float32{unitVector(0)})
		require.NoError(t, err)
		require.Equal(t, 1, n)
		n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "other", []int{2}, [][]float32{unitVector(1)})
		require.NoError(t, err)
		require.Equal(t, 1, n)
	}
	for _, tc := range []struct {
		model     string
		kb, other int64 // the chunks of each pending for the model
		indexed   []int64
	}{
		{"m", 4, 2, []int64{0, 2, 1}}, // no vector, or one another model made
		{"", 2, 1, []int64{0, 4, 2}},  // no model named: only a missing vector, and any vector is indexed
	} {
		list, err := r.ListBundles(ctx, tc.model)
		require.NoError(t, err)
		require.Len(t, list, 3)
		assert.Equal(t, []string{"empty", "kb", "other"}, bundleSlugs(list), "by slug")
		assert.Equal(t, []int64{0, 2, 1}, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Concepts }), tc.model)
		assert.Equal(t, []int64{0, tc.kb, tc.other}, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Pending }), tc.model)
		assert.Equal(t, []int64{0, 6, 3}, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Chunks }), tc.model)
		assert.Equal(t, tc.indexed, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Indexed }), tc.model)
		for i := range list {
			if list[i].Concepts == 0 {
				continue
			}
			n, err := r.CountPendingChunks(ctx, list[i].ID, tc.model)
			require.NoError(t, err)
			assert.Equal(t, list[i].Pending, int64(n), "%s, model %q: the listing's pending count is the one of the bundle's status", list[i].Slug, tc.model)
		}
	}
}

// bundleCounts is what pick reads of each row of a listing, and bundleSlugs their slugs, in the listing's order.
func bundleCounts(list []store.BundleWithCount, pick func(store.BundleWithCount) int64) []int64 {
	out := make([]int64, len(list))
	for i := range list {
		out[i] = pick(list[i])
	}
	return out
}

func bundleSlugs(list []store.BundleWithCount) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].Slug
	}
	return out
}

// pendingPaths is the path of the concept behind each chunk of a page, in the page's order.
func pendingPaths(list []store.PendingChunk) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].Path
	}
	return out
}
