package postgres_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// What the suite cannot see of an adoption: the marker, the place a flagged chunk takes in the page, and every
// concept waiting for the near pass again. They are read by statements.
func TestAnAdoptionFlagsStaleVectorsAndQueuesEveryConceptForNear(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	unit := func(i int) []float32 {
		v := make([]float32, store.VectorDim)
		v[i] = 1
		return v
	}
	put := func(path string, texts ...string) store.UpsertConceptResult {
		in := make([]store.ChunkInput, len(texts))
		for i, text := range texts {
			in[i] = store.ChunkInput{Ord: i, Heading: path, Text: text}
		}
		res, err := s.UpsertConceptIn(ctx, &store.Concept{
			BundleID: b.ID, Path: path, Type: "Note", Title: path, Status: "stable", Content: path, ContentHash: path,
		}, b, "editor", store.WriteOptions{Chunks: in})
		require.NoError(t, err)
		return res
	}
	a := put("a", "x", "y")
	put("b", "z")
	markers := func() map[string]string {
		out := map[string]string{}
		rows, err := db.QueryContext(ctx, `SELECT name, value FROM meta`)
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var name, value string
			require.NoError(t, rows.Scan(&name, &value))
			out[name] = value
		}
		require.NoError(t, rows.Err())
		return out
	}
	// The markers of the last adoption: the model, the one it replaced, and the width it judged the vectors at —
	// the store's.
	withWidth := func(model, replaced string) map[string]string {
		return map[string]string{
			"embedding-model": model, "embedding-model-replaced": replaced, "embedding-width": strconv.Itoa(store.VectorDim),
		}
	}
	waiting := func() (n int) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM concepts WHERE near_queued IS NOT NULL`).Scan(&n))
		return n
	}

	// No page has named a model yet: nothing was adopted. A created concept waits for the near pass from its write.
	assert.Empty(t, markers())
	assert.Equal(t, 2, waiting())

	n, err := s.SetChunkEmbeddings(ctx, a.ID, 1, "old", []int{0}, [][]float32{unit(1)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	list, err := s.ListPendingChunks(ctx, 10, "new")
	require.NoError(t, err)
	assert.Len(t, list, 3, "the whole corpus again")

	// The marker names the model, and beside it the one the adoption replaced: none, the first time.
	assert.Equal(t, withWidth("new", ""), markers())
	// Every concept waits for the near pass again, each under its own key.
	assert.Equal(t, 2, waiting())
	// A vector another model made is flagged with its place in the page, and the vector is kept.
	var model string
	var flagged bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT embedding_model, pending FROM chunks WHERE concept_id = $1 AND ord = 0`, a.ID).
		Scan(&model, &flagged))
	assert.Equal(t, "old", model, "a flagged chunk keeps its vector")
	assert.True(t, flagged)
	places := func() (out []string) {
		rows, err := db.QueryContext(ctx, `SELECT queued FROM chunks WHERE concept_id = $1 ORDER BY ord`, a.ID)
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var place string
			require.NoError(t, rows.Scan(&place))
			out = append(out, place)
		}
		require.NoError(t, rows.Err())
		return out
	}()
	assert.Equal(t, []string{"kb/a 000000", "kb/a 000001"}, places, "the concept's key, a space, the ordinal in six digits")

	// A page that names the adopted model again adopts nothing.
	_, err = db.ExecContext(ctx, `UPDATE concepts SET near_queued = NULL`)
	require.NoError(t, err)
	_, err = s.ListPendingChunks(ctx, 10, "new")
	require.NoError(t, err)
	assert.Zero(t, waiting())
	assert.Equal(t, withWidth("new", ""), markers())

	// A second switch: the marker names the model it replaced.
	_, err = s.ListPendingChunks(ctx, 10, "third")
	require.NoError(t, err)
	assert.Equal(t, 2, waiting())
	assert.Equal(t, withWidth("third", "new"), markers())

	// With no model named nothing is adopted.
	_, err = db.ExecContext(ctx, `UPDATE concepts SET near_queued = NULL`)
	require.NoError(t, err)
	list, err = s.ListPendingChunks(ctx, 10, "")
	require.NoError(t, err)
	assert.Len(t, list, 3, "a flagged chunk counts as pending with no model named")
	assert.Zero(t, waiting())
	assert.Equal(t, withWidth("third", "new"), markers())
}

// A flagged chunk keeps the place the write gave it at any width of the ordinal: two chunks with one place would
// make the page skip one of them. The chunks carry vectors of a model of their own first, since an adoption
// rewrites the place of a chunk that has a vector and of no other.
func TestAFlaggedChunkKeepsItsPlaceAtSevenDigits(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	made, err := s.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Note", Title: "a", Status: "stable", Content: "x", ContentHash: "x",
	}, b, "editor", store.WriteOptions{Chunks: []store.ChunkInput{
		{Ord: 999_999, Heading: "a", Text: "x"}, {Ord: 1_000_000, Heading: "a", Text: "y"}, {Ord: 1_000_001, Heading: "a", Text: "z"},
	}})
	require.NoError(t, err)
	places := func() (out []string) {
		rows, err := db.QueryContext(ctx, `SELECT queued FROM chunks WHERE concept_id = $1 ORDER BY queued`, made.ID)
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var place string
			require.NoError(t, rows.Scan(&place))
			out = append(out, place)
		}
		require.NoError(t, rows.Err())
		return out
	}
	written := places()
	require.Equal(t, []string{"kb/a 1000000", "kb/a 1000001", "kb/a 999999"}, written, "the places the write gave, as texts")

	// A page adopts a model, and the three chunks get its vectors: none is pending now.
	_, err = s.ListPendingChunks(ctx, 1, "old")
	require.NoError(t, err)
	unit := func(i int) []float32 {
		v := make([]float32, store.VectorDim)
		v[i] = 1
		return v
	}
	n, err := s.SetChunkEmbeddings(ctx, made.ID, 1, "old", []int{999_999, 1_000_000, 1_000_001},
		[][]float32{unit(0), unit(1), unit(2)})
	require.NoError(t, err)
	require.Equal(t, 3, n)

	// The page is walked one chunk at a time to its end, under another model: the adoption flags the three vectors
	// and gives each chunk its place again. The places are texts, so past six digits the walk is not in the order
	// of the ordinals — but it is the same order for the cursor, and nothing is skipped.
	var walked []int
	var after store.ChunkKey
	for {
		page, err := s.ListPendingChunksAfter(ctx, 1, "new", after)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		walked = append(walked, page[0].Ord)
		after = store.ChunkKey{ConceptID: made.ID, Ord: page[0].Ord}
	}
	assert.Equal(t, []int{1_000_000, 1_000_001, 999_999}, walked, "each chunk on a place of its own")
	assert.Equal(t, written, places(), "a flagged chunk keeps the place the write gave it")
}
