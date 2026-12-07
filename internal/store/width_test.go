package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// unitAt is a unit vector of the width dim: 1 at i, 0 elsewhere.
func unitAt(dim, i int) []float32 {
	v := make([]float32, dim)
	v[i] = 1
	return v
}

// The width of the vectors is the store's (NewDim), never a constant. On an
// index of 256 a corpus of 256-wide vectors is searched by meaning, and
// nothing of another identity is ranked beside it: a chunk whose vector was
// 1024 wide (the first width, whose record carries no width) is pending
// there, and a vector of another width is refused before anything is sent
// — by the store, and by the engine.
func TestAVectorOfAnotherWidthIsPendingOnANarrowIndex(t *testing.T) {
	ctx := t.Context()
	c := testdb.NewDim(t, 256)
	r := NewDim(c, 256)
	const narrow = "m@256" // the identity of the model m at 256
	kb := seedBundle(t, r, "kb")
	a := seedFull(t, r, kb, &conceptSpec{path: "a"})
	wide := seedFull(t, r, kb, &conceptSpec{path: "wide"})
	unrecorded := seedFull(t, r, kb, &conceptSpec{path: unrecordedName})
	res, err := r.UpsertConceptIf(ctx, concept(kb.ID, "narrow", "narrow body"), "seeder", WriteOptions{Chunks: []ChunkInput{{Ord: 0, Heading: "narrow", Text: "narrow chunk"}}})
	require.NoError(t, err)
	seedChunk(t, r, a, &chunkSpec{text: "a narrow"})                                   // waits for its vector
	seedChunk(t, r, a, &chunkSpec{ord: 1, text: textWideOnce, model: "m"})             // its 1024-wide vector is gone: the record of another width stays
	seedChunk(t, r, wide, &chunkSpec{text: "wide once too", model: "m"})               // the same, on a concept of its own
	seedChunk(t, r, unrecorded, &chunkSpec{text: unrecordedName, vec: unitAt(256, 0)}) // of no recorded identity: ranked at 1024 alone
	n, err := r.SetChunkEmbeddings(ctx, res.ID, res.Version, narrow, []int{0}, [][]float32{unitAt(256, 0)})
	require.NoError(t, err)
	assert.Equal(t, 1, n, "a vector of the store's width is stored")
	n, err = r.SetChunkEmbeddings(ctx, a, 1, narrow, []int{0}, [][]float32{unitAt(256, 1)})
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	// The 256-wide corpus is searched on the 256-wide index, and nothing of
	// another identity is ranked beside it.
	hits, err := r.SearchVector(ctx, unitAt(256, 0), &Filter{EmbeddingModel: narrow}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"narrow chunk", "a narrow"}, texts(hits), "the identity's two, nearest first; the unrecorded vector is never ranked beside them at another width than 1024")
	assert.Equal(t, "narrow", hits[0].Path)
	assert.InDelta(t, float32(1), hits[0].Score, 1e-6, "the cosine on a 256-wide index")
	hits, err = r.SearchVector(ctx, unitAt(256, 1), &Filter{EmbeddingModel: narrow}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "narrow"}, hitPaths(hits), "the nearest first")

	// Pending for the identity of 256: the chunks of another width's record
	// and the unrecorded one alike — `capsa index` makes them again.
	pending, err := r.ListPendingChunksAfter(ctx, 10, narrow, ChunkKey{})
	require.NoError(t, err)
	waiting := make([]string, len(pending))
	for i := range pending {
		waiting[i] = pending[i].Text
	}
	assert.ElementsMatch(t, []string{textWideOnce, "wide once too", unrecordedName}, waiting)
	stale, err := r.CountStaleEmbeddings(ctx, "", narrow)
	require.NoError(t, err)
	assert.Equal(t, 1, stale, "the unrecorded vector is stale; the other width's records carry no vector")

	// A vector of another width is refused before anything is sent, a query
	// of another width asks nothing, and the engine refuses the vector too.
	_, err = r.SetChunkEmbeddings(ctx, wide, 1, narrow, []int{0}, [][]float32{unitAt(FirstVectorDim, 0)})
	require.ErrorContains(t, err, "unusable vector")
	require.ErrorContains(t, err, "the width is 256")
	_, err = r.SearchVector(ctx, unitAt(FirstVectorDim, 0), &Filter{EmbeddingModel: narrow}, 10)
	require.ErrorContains(t, err, "dimensions, want 256")
	_, err = c.Cypher(ctx, "wide_through_narrow", "MATCH (k:Chunk {text: $text}) SET k.embedding = $vec", map[string]any{chunkTextProp: textWideOnce, "vec": unitAt(FirstVectorDim, 0)})
	require.ErrorContains(t, err, "Invalid vector dimension", "measured on the engine, 2026-12-05: a graph with a 256-wide index holds no 1024-wide vector")
	_, err = r.SetChunkEmbeddings(ctx, wide, 1, narrow, []int{0}, [][]float32{unitAt(256, 2)})
	require.NoError(t, err, "made again by capsa index, at the store's width")

	// A store without a width — no provider — takes no vector and searches
	// none.
	none := NewDim(c, 0)
	_, err = none.SearchVector(ctx, unitAt(256, 0), &Filter{EmbeddingModel: narrow}, 10)
	require.ErrorContains(t, err, "needs the width")
	_, err = none.SetChunkEmbeddings(ctx, wide, 1, narrow, []int{0}, [][]float32{unitAt(256, 0)})
	require.ErrorContains(t, err, "unusable vector")
}

// What a change of width meets on the engine (v0.0.21, measured
// 2026-12-05): an index is not built over stored vectors of another width —
// the build is blocked — and the blocked build outlives the vectors: clearing
// them does not unblock it, and the index cannot be dropped. So the vectors of
// the old width must be gone BEFORE the index of the new width is built; no
// path of capsa clears them yet. The server is the test's own (Another): its
// blocked index ends with it. The vectors are the first width's (1024) and
// the index 512's: what a stored graph meets when the shipped width is
// narrower than the one it was made at.
func TestAnIndexIsNotBuiltOverVectorsOfAnotherWidth(t *testing.T) {
	ctx := t.Context()
	c := testdb.Another(t)
	for _, ix := range helixdb.VectorIndexes(testdb.DefaultDim) {
		require.NoError(t, c.Drop(ctx, ix))
	}
	wide := NewDim(c, FirstVectorDim)
	kb := seedBundle(t, wide, "kb")
	a := seedFull(t, wide, kb, &conceptSpec{path: "a"})
	seedChunk(t, wide, a, &chunkSpec{text: "wide", vec: unitAt(FirstVectorDim, 0), model: "m"})
	_, err := c.Ensure(ctx, 512)
	var build *helixdb.IndexBuildError
	require.ErrorAs(t, err, &build)
	assert.Equal(t, helixdb.IdxChunkVector, build.Index)
	assert.Equal(t, "invalid_source_data", build.Blocker, err)

	// Clearing the vectors afterwards does not unblock the build, and the
	// blocked index cannot be dropped: the order matters.
	_, err = c.Cypher(ctx, "clear_wide", "MATCH (k:Chunk) WHERE k.embedding IS NOT NULL REMOVE k.embedding, k.embedding_model SET k.pending = true", nil)
	require.NoError(t, err)
	_, err = c.Ensure(ctx, 512)
	require.ErrorAs(t, err, &build)
	assert.Equal(t, "invalid_source_data", build.Blocker, "still blocked with no vector stored")
	err = c.Drop(ctx, helixdb.VectorIndexes(512)[0])
	require.Error(t, err, "the drop of a blocked build fails")
	assert.Contains(t, err.Error(), "aborted")
}

// An unrecorded vector is ranked at the first width alone (1024) and only
// there — no identity was recorded while it was the only width there was, so
// an unrecorded vector is that wide; at any other, the shipped one included,
// it is never ranked beside the configured one.
func TestAnUnrecordedVectorIsRankedAtTheFirstWidthAlone(t *testing.T) {
	seed := func(r *Repo, dim int) {
		kb := seedBundle(t, r, "kb")
		a := seedFull(t, r, kb, &conceptSpec{path: "a"})
		seedChunk(t, r, a, &chunkSpec{text: textModels, vec: unitAt(dim, 0), model: "m"})
		seedChunk(t, r, a, &chunkSpec{ord: 1, text: unrecordedName, vec: unitAt(dim, 0)})
	}
	first := NewDim(testdb.NewDim(t, FirstVectorDim), FirstVectorDim)
	seed(first, FirstVectorDim)
	hits, err := first.SearchVector(t.Context(), unitAt(FirstVectorDim, 0), &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{textModels, unrecordedName}, texts(hits), "ranked as before, at the first width")

	shipped := NewDim(testdb.NewDim(t, 512), 512)
	seed(shipped, 512)
	hits, err = shipped.SearchVector(t.Context(), unitAt(512, 0), &Filter{EmbeddingModel: "m"}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{textModels}, texts(hits), "never ranked at 512 — another width, or the shipped one: not the first")
}

// The test server is built at the shipped width: every fixture's provider is
// asked for it, and a repository over New finds the indexes at its own.
func TestTheTestServerIsBuiltAtTheShippedWidth(t *testing.T) {
	assert.Equal(t, VectorDim, int(testdb.DefaultDim))
	r := newRepo(t)
	assert.Equal(t, VectorDim, r.dim)
}
