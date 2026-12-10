package storetest

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// An edit carries the vector of a chunk whose text did not change, and a new
// chunk waits for one: what the store read by a request is read here through
// the interface — the page of a concept's chunks, and the pending of one concept.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func anEditCarriesTheStoredVectors(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", "a"), b, actorAgent, store.WriteOptions{
		Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "same"}, {Ord: 1, Heading: "a", Text: "gone"}}})
	require.NoError(t, err)
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unitVector(1), unitVector(2)})
	require.NoError(t, err)
	require.Equal(t, 2, n)

	edited, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", "a-edited"), b, actorAgent, store.WriteOptions{
		ExpectedVersion: 1, Chunks: []store.ChunkInput{{Ord: 0, Heading: "a", Text: "same"}, {Ord: 1, Heading: "a", Text: "new"}}})
	require.NoError(t, err)
	assert.Equal(t, 2, edited.Version)
	page, _, _, err := r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb"})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, []store.ChunkVector{{Ord: 0, Heading: "a", Text: "same", Model: "m"}, {Ord: 1, Heading: "a", Text: "new"}},
		page[0].Chunks, "the model of the first, and none for the second")
	page, _, _, err = r.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, []store.ChunkVector{{Ord: 0, Heading: "a", Text: "same", Vector: unitVector(1)}}, page[0].Chunks,
		"the stored vector stays on the chunk whose text did not change")
	pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, 1, pending[0].Ord)
	assert.Equal(t, 2, pending[0].Version, "the chunk was cut from version 2")
}

// A write of 1,000 chunk rows, and 1,000 vectors stored after it: read back
// through the interface. That it is one request stays with the store it was
// measured on.
//
//nolint:thelper // a test lifted as it was, run as the body of its own subtest
func aWriteCarriesAThousandChunks(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	in := make([]store.ChunkInput, 1000)
	for i := range in {
		in[i] = store.ChunkInput{Ord: i, Heading: "big", Text: fmt.Sprintf("big-%d", i)}
	}
	res, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "big", "big"), b, actorAgent, store.WriteOptions{Chunks: in})
	require.NoError(t, err)
	chunks, err := r.ListChunksOf(ctx, res.ID, -1, 0, "m")
	require.NoError(t, err)
	assert.Len(t, chunks, 1000)
	ords := make([]int, 1000)
	vecs := make([][]float32, 1000)
	for i := range ords {
		ords[i] = i
		vecs[i] = unitVector(i % store.VectorDim)
	}
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", ords, vecs)
	require.NoError(t, err)
	assert.Equal(t, 1000, n)
}
