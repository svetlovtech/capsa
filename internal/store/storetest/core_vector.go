package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The sidecar's write: a concept's vectors are stored under its version, on a chunk pending for the identity
// alone — never over the identity's own — and nothing is stored for a concept that moved on. One unusable
// vector, or a count that does not match, refuses the page before anything is written.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func vectorsAreStoredUnderTheVersionOfTheirConcept(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b, res := putChunks(t, r)
	moved, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "moved", "rewritten"), b, actorEditor, store.WriteOptions{
		Chunks: []store.ChunkInput{{Ord: 0, Heading: "moved", Text: "cut again"}}})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "moved", "rewritten again"), b, actorEditor, store.WriteOptions{
		ExpectedVersion: 1, Chunks: []store.ChunkInput{{Ord: 0, Heading: "moved", Text: "cut again"}}})
	require.NoError(t, err)

	_, err = r.StoreChunkVectors(ctx, "m", []store.ConceptVectorsIn{
		{ID: res.ID, Version: 1, Ords: []int{0}, Vectors: [][]float32{unitVector(0)}},
		{ID: moved.ID, Version: 2, Ords: []int{0}, Vectors: [][]float32{make([]float32, store.VectorDim)}}}, false)
	require.ErrorContains(t, err, "unusable vector")
	_, err = r.StoreChunkVectors(ctx, "m", []store.ConceptVectorsIn{
		{ID: res.ID, Version: 1, Ords: []int{0, 2}, Vectors: [][]float32{unitVector(0)}}}, false)
	require.ErrorContains(t, err, "2 ords for 1 vectors")
	_, err = r.StoreChunkVectors(ctx, "", []store.ConceptVectorsIn{{ID: res.ID}}, false)
	require.ErrorContains(t, err, "no identity")
	pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
	require.NoError(t, err)
	assert.Len(t, pending, 2, "nothing was written by a refused page")

	set, err := r.StoreChunkVectors(ctx, "m", []store.ConceptVectorsIn{
		{ID: res.ID, Version: 1, Ords: []int{0, 1, 2}, Vectors: [][]float32{unitVector(0), unitVector(2), unitVector(3)}},
		{ID: moved.ID, Version: 1, Ords: []int{0}, Vectors: [][]float32{unitVector(4)}}}, true)
	require.NoError(t, err)
	assert.Equal(t, 2, set, "two chunks of a — the one that is the identity's own is left alone — and none of the concept that moved on")
	page, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Equal(t, []store.ChunkVector{
		{Ord: 0, Heading: "a", Text: "first", Vector: unitVector(0)},
		{Ord: 1, Heading: "a", Text: "second", Vector: unitVector(1)},
		{Ord: 2, Heading: "a", Text: "third", Vector: unitVector(3)}}, page[0].Chunks)
	assert.Empty(t, page[1].Chunks)
}

// The indexer's write: every vector is checked before anything is sent — a zero vector, a count that does not
// match, a wrong width — and a refused call stores nothing. A vector lands on a pending chunk alone: never over
// the model's own, and a late answer for a version that is not the concept's any more stores nothing.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func theIndexersWriteStoresAVectorOnAPendingChunkAlone(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res := putChunked(t, r, b, "a", "first", "second", "third")

	_, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(1), make([]float32, store.VectorDim)})
	require.ErrorContains(t, err, "store embeddings: chunk 1 has an unusable vector")
	_, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(1)})
	require.ErrorContains(t, err, "store embeddings: 2 ords for 1 vectors")
	_, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0}, [][]float32{{1}})
	require.ErrorContains(t, err, "chunk 0 has an unusable vector")
	n, err := r.CountPendingChunks(ctx, "", "m")
	require.NoError(t, err)
	assert.Equal(t, 3, n, "nothing was stored")

	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(1), unitVector(2)})
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	page, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, []store.ChunkVector{
		{Ord: 0, Heading: "a", Text: "first", Vector: unitVector(1)},
		{Ord: 1, Heading: "a", Text: "second", Vector: unitVector(2)}}, page[0].Chunks, "a vector lands as it was sent, at the stored width")
	page, _, _, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb"})
	require.NoError(t, err)
	assert.Equal(t, "m", page[0].Chunks[0].Model)
	assert.Equal(t, "m", page[0].Chunks[1].Model)
	assert.Equal(t, "", page[0].Chunks[2].Model, "a chunk nobody stored a vector for has none")

	// Never over the model's own vector; a late answer for a version that is not the concept's any more
	// stores nothing.
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(3), unitVector(4)})
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 7, "m", []int{2}, [][]float32{unitVector(5)})
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	// What a write of the concept embeds at once: its pending chunks, in order, with the concept's id, path
	// and version.
	pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, store.PendingChunk{ConceptID: res.ID, Ord: 2, Path: "a", Heading: "a", Text: "third", Version: 1, Title: "a"}, pending[0])
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{2}, [][]float32{unitVector(3)})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	pending, err = r.ListPendingChunksOf(ctx, res.ID, "m")
	require.NoError(t, err)
	assert.Empty(t, pending)
	pending, err = r.ListPendingChunksOf(ctx, goneID, "m")
	require.NoError(t, err)
	assert.Empty(t, pending, "a concept that is not there has none")
}

// A model switch: the old vectors stay, are counted stale and pending by the exact rule — a status read writes
// nothing — and are flagged by the page that adopts the model, the vector kept. The pass heals; the cursor
// tells what was made again from what still waits.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aModelSwitchFlagsTheOldVectorsAndKeepsThem(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, "other")
	res := putChunked(t, r, kb, "a", "x", "y", "z")
	putChunked(t, r, other, "b", "w")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, modelOld, []int{0, 1, 2}, [][]float32{unitVector(1), unitVector(2), unitVector(3)})
	require.NoError(t, err)
	require.Equal(t, 3, n)

	// The exact rule, installation-wide and per bundle: a's three vectors are the new model's to make again;
	// b's chunk, with no vector, is pending for every model and stale for none.
	counts := func(bundleID, model string) (pending, stale int) {
		t.Helper()
		pending, err := r.CountPendingChunks(ctx, bundleID, model)
		require.NoError(t, err)
		stale, err = r.CountStaleEmbeddings(ctx, bundleID, model)
		require.NoError(t, err)
		return pending, stale
	}
	pending, stale := counts("", modelNew)
	assert.Equal(t, 4, pending, "pending for the new model")
	assert.Equal(t, 3, stale, "stale for the new model")
	pending, stale = counts(kb.ID, modelNew)
	assert.Equal(t, 3, pending)
	assert.Equal(t, 3, stale)
	// The vectors that stand, by the identity recorded on them: the whole table's and a bundle's — the recipe of
	// every chunk is answerable beside the configured one.
	byIdentity, err := r.CountVectorIdentities(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{modelOld: 3}, byIdentity)
	byIdentity, err = r.CountVectorIdentities(ctx, kb.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{modelOld: 3}, byIdentity)
	byIdentity, err = r.CountVectorIdentities(ctx, other.ID)
	require.NoError(t, err)
	assert.Empty(t, byIdentity, "b's chunk carries no vector")
	pending, stale = counts(other.ID, modelNew)
	assert.Equal(t, 1, pending)
	assert.Equal(t, 0, stale)
	pending, stale = counts("", modelOld)
	assert.Equal(t, 1, pending, "for the model that made them")
	assert.Equal(t, 0, stale)
	// With no model named only a missing vector counts: b's chunk.
	pending, stale = counts("", "")
	assert.Equal(t, 1, pending)
	assert.Equal(t, 0, stale)

	list, err := r.ListPendingChunks(ctx, 10, modelNew)
	require.NoError(t, err)
	assert.Len(t, list, 4, "the whole corpus again, b's vectorless chunk among it")
	page, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: modelOld})
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Len(t, page[0].Chunks, 3)
	assert.Equal(t, [][]float32{unitVector(1), unitVector(2), unitVector(3)},
		[][]float32{page[0].Chunks[0].Vector, page[0].Chunks[1].Vector, page[0].Chunks[2].Vector}, "a flagged chunk keeps its vector")
	pending, _ = counts(kb.ID, modelNew)
	assert.Equal(t, 3, pending, "flagged is still pending by the exact rule")

	// The pass heals.
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, modelNew, []int{0, 1, 2}, [][]float32{unitVector(4), unitVector(5), unitVector(6)})
	require.NoError(t, err)
	assert.Equal(t, 3, n, "a flagged chunk is written over: made again by the configured model")
	// The cursor is a's first chunk: what stands after it in the page is b's vectorless chunk.
	list, err = r.ListPendingChunksAfter(ctx, 10, modelNew, store.ChunkKey{ConceptID: res.ID, Ord: 0})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "b", list[0].Path)
	left, err := r.ListPendingChunksOf(ctx, res.ID, modelNew)
	require.NoError(t, err)
	assert.Empty(t, left)
	_, stale = counts("", modelNew)
	assert.Equal(t, 0, stale)
}

// A rewrite keeps what the page made of a chunk that waits for a vector: the vector of another model, the model
// that made it, the flag and the place on the page. The pass then heals it under the rewrite's version.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aKeptChunkKeepsItsPlaceWhilePending(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	res := putChunked(t, r, kb, "a", "x", "y")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0}, [][]float32{unitVector(1)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, pathOld, []int{1}, [][]float32{unitVector(2)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	// For the model m, y's vector is another model's: the page adopts it and flags it.
	page, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, page, 1, "y alone")
	assert.Equal(t, 1, page[0].Ord)

	// The same chunks under a changed body: both are kept, with what each was.
	rewritten, err := r.UpsertConceptIn(ctx, coreConcept(kb.ID, "a", "a, written again"), kb, actorEditor, store.WriteOptions{
		Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "x"}, {Ord: 1, Heading: "a", Text: "y"}}})
	require.NoError(t, err)
	require.True(t, rewritten.Changed)
	require.Equal(t, 2, rewritten.Version)
	chunks, err := r.ListChunksOf(ctx, res.ID, -1, 0, "m")
	require.NoError(t, err)
	require.Len(t, chunks, 2, "the old chunks are replaced, not added to")
	assert.Equal(t, []bool{false, true}, []bool{chunks[0].Pending, chunks[1].Pending},
		"x keeps a vector of the model's; y keeps one to be made again")
	assert.Equal(t, []string{"m", pathOld}, []string{chunks[0].EmbeddingModel, chunks[1].EmbeddingModel})
	sidecar, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: pathOld})
	require.NoError(t, err)
	require.Len(t, sidecar, 1)
	assert.Equal(t, []store.ChunkVector{{Ord: 1, Heading: "a", Text: "y", Vector: unitVector(2)}}, sidecar[0].Chunks,
		"y keeps the vector the other model made; x, of the model's own, is not the identity's")
	page, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, page, 1, "y again, after the rewrite")
	assert.Equal(t, store.ChunkKey{ConceptID: res.ID, Ord: 1}, store.ChunkKey{ConceptID: page[0].ConceptID, Ord: page[0].Ord})
	assert.Equal(t, 2, page[0].Version, "cut from the rewrite")

	// The pass heals it, under the rewrite's version.
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 2, "m", []int{1}, [][]float32{unitVector(3)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	page, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	assert.Empty(t, page)
}
