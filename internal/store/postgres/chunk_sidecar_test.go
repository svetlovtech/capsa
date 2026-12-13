package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// sidecarSeed stores a bundle of two concepts — a, of three chunks, the middle one with a vector of the model m,
// and b, with none — and gives both: the seed of the reads of a page of chunks.
func sidecarSeed(t *testing.T, s *postgres.Store) (a, b store.UpsertConceptResult) {
	t.Helper()
	ctx := t.Context()
	bundle, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	a, err = s.UpsertConceptIn(ctx, &store.Concept{BundleID: bundle.ID, Path: "a", Type: "Note", Title: "a", Status: "stable", Content: "x", ContentHash: "x"},
		bundle, "editor", store.WriteOptions{Chunks: []store.ChunkInput{
			{Ord: 0, Heading: "a", Text: "first"}, {Ord: 1, Heading: "a", Text: "second"}, {Ord: 2, Heading: "a", Text: "third"}}})
	require.NoError(t, err)
	b, err = s.UpsertConceptIn(ctx, &store.Concept{BundleID: bundle.ID, Path: "b", Type: "Note", Title: "b", Status: "stable", Content: "x", ContentHash: "x"},
		bundle, "editor", store.WriteOptions{})
	require.NoError(t, err)
	n, err := s.SetChunkEmbeddings(ctx, a.ID, 1, "m", []int{1}, [][]float32{sidecarUnit(1)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	return a, b
}

// sidecarUnit is a vector of the stored width: 1 at i, 0 elsewhere.
func sidecarUnit(i int) []float32 {
	v := make([]float32, store.VectorDim)
	v[i] = 1
	return v
}

// A page read by its keys — the import's, from a sidecar's paths — with and without an identity: the concepts named,
// in the byte order of their keys whatever the order they were given in, a key that is not there left out, and
// no more. With an identity the chunks are the ones it made, with their vectors; with none, every chunk is, with
// the model that made its vector.
func TestListConceptChunksByKeys(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	a, b := sidecarSeed(t, s)

	page, last, more, err := s.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/b", "kb/a", "kb/none"}, Identity: "m"})
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Equal(t, []int64{a.ID, b.ID}, []int64{page[0].ID, page[1].ID}, "the concepts named, in the byte order of their keys")
	assert.Equal(t, []store.ChunkVector{{Ord: 1, Heading: "a", Text: "second", Vector: sidecarUnit(1)}}, page[0].Chunks,
		"the identity's chunk alone, with its vector and without the name of a model")
	assert.Empty(t, page[1].Chunks)
	assert.Equal(t, "b", last, "the path of the page's last concept")
	assert.False(t, more)

	page, _, more, err = s.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/a"}})
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, []store.ChunkVector{
		{Ord: 0, Heading: "a", Text: "first"}, {Ord: 1, Heading: "a", Text: "second", Model: "m"}, {Ord: 2, Heading: "a", Text: "third"}},
		page[0].Chunks, "every chunk, with the model of its vector and without the vector")
	assert.False(t, more)
}

// A page that reads nothing answers an empty page, no last concept and no more; a page cut by its limit keeps every
// chunk of the concepts it holds.
func TestListConceptChunksEmptyPageAndLimit(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	_, _ = sidecarSeed(t, s)

	for _, p := range []*store.ChunkPage{
		{Slug: "kb", Keys: []string{"kb/none"}},
		{Slug: "kb", After: "z", Identity: "m"},
	} {
		page, last, more, err := s.ListConceptChunks(ctx, p)
		require.NoError(t, err)
		assert.NotNil(t, page)
		assert.Empty(t, page)
		assert.Equal(t, "", last)
		assert.False(t, more)
	}

	page, last, more, err := s.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Limit: 1, Identity: "m"})
	require.NoError(t, err)
	require.Len(t, page, 1, "the row past the limit is not the page's")
	assert.Equal(t, []store.ChunkVector{{Ord: 1, Heading: "a", Text: "second", Vector: sidecarUnit(1)}}, page[0].Chunks)
	assert.Equal(t, "a", last)
	assert.True(t, more)
}

// Every path out of the page carries the same word before its error: a query that does not run, a vector the column
// cannot parse, and a row the scan cannot take.
func TestListConceptChunksNamesItsErrors(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	a, _ := sidecarSeed(t, s)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, _, err := s.ListConceptChunks(cancelled, &store.ChunkPage{Slug: "kb"})
	require.ErrorContains(t, err, "list concept chunks: ")

	// The column is made a text, and what it holds is no vector: a stored row no write of the store makes. The
	// index of the vector search reads the column's width; it goes first, in this database alone.
	_, err = db.ExecContext(ctx, `DROP INDEX chunks_by_vector`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ALTER TABLE chunks ALTER COLUMN embedding TYPE text USING (embedding::text)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE chunks SET embedding = 'not a vector' WHERE concept_id = $1 AND ord = 1`, a.ID)
	require.NoError(t, err)
	_, _, _, err = s.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Identity: "m"})
	require.ErrorContains(t, err, "list concept chunks: a stored vector: ")

	// A row the scan cannot take: a rank that is not a number, in a column made a text the same way.
	_, err = db.ExecContext(ctx, `ALTER TABLE concepts ALTER COLUMN rank TYPE text USING (rank::text)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE concepts SET rank = 'not a rank' WHERE path = 'b'`)
	require.NoError(t, err)
	_, _, _, err = s.ListConceptChunks(ctx, &store.ChunkPage{Slug: "kb", Keys: []string{"kb/b"}})
	require.ErrorContains(t, err, "list concept chunks: ")
}
