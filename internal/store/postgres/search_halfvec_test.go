package postgres

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The index of the vector search takes up to 2,000 dimensions over `vector` and up to 4,000 over `halfvec`
// (pgvector's README at v0.8.7, read 2026-12-30): the definition and the expression every order names take the
// form of the width given, and the catalogue's definition is read as the index's at the width of its own form
// alone — one of another form is built again, as one of another width was.
func TestTheVectorIndexTakesTheFormOfItsWidth(t *testing.T) {
	for _, tc := range []struct {
		dim  int
		want string
	}{
		{8, "(embedding::vector(8)) vector_cosine_ops"},
		{2000, "(embedding::vector(2000)) vector_cosine_ops"},
		{2001, "(embedding::halfvec(2001)) halfvec_cosine_ops"},
		{2048, "(embedding::halfvec(2048)) halfvec_cosine_ops"},
		{4000, "(embedding::halfvec(4000)) halfvec_cosine_ops"},
	} {
		t.Run(strconv.Itoa(tc.dim), func(t *testing.T) {
			assert.Contains(t, vectorIndexDefinition(tc.dim), "USING hnsw ("+tc.want+")")
			assert.Contains(t, vectorIndexDefinition(tc.dim), "WHERE embedding IS NOT NULL AND vector_dims(embedding) = "+strconv.Itoa(tc.dim),
				"the predicate is the same at every width")
		})
	}
	// A definition is the index's at the width of its own form alone.
	theirs := fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops) WHERE embedding IS NOT NULL`, vectorIndex)
	for _, tc := range []struct {
		name       string
		definition string
		dim        int
		want       bool
	}{
		{"the vector form at its width", vectorIndexDefinition(2000), 2000, true},
		{"the vector form at another width", vectorIndexDefinition(2000), 1024, false},
		{"the vector form read as the halfvec width", vectorIndexDefinition(2000), 2048, false},
		{"the halfvec form at its width", vectorIndexDefinition(2048), 2048, true},
		{"the halfvec form at the width beside it", vectorIndexDefinition(2048), 2001, false},
		{"the halfvec form read as a vector width", theirs, 1024, false},
		{"the halfvec form at 2000 is not the vector form there", fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw ((embedding::halfvec(2000)) halfvec_cosine_ops) WHERE embedding IS NOT NULL`, vectorIndex), 2000, false},
		{"the catalogue's spelling of the halfvec form", fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw (((embedding)::halfvec(2048)) halfvec_cosine_ops) WHERE ((embedding IS NOT NULL) AND (vector_dims(embedding) = 2048))`, vectorIndex), 2048, true},
		{"the catalogue's spelling of the vector form", fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw (((embedding)::vector(2000)) vector_cosine_ops) WHERE ((embedding IS NOT NULL) AND (vector_dims(embedding) = 2000))`, vectorIndex), 2000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, indexIsAtWidth(tc.definition, tc.dim))
		})
	}
}

// halfWideDim is a width above the full vectors' 2,000: nemotron-3.5-embed-1b's own.
const halfWideDim = 2048

// halfAxis is the unit vector of axis i, as wide as the wide vectors of these tests.
func halfAxis(i int) []float32 {
	v := make([]float32, halfWideDim)
	v[i] = 1
	return v
}

// halfMiddle is the middle of the first two axes, made a unit vector.
func halfMiddle() []float32 {
	v := halfAxis(0)
	v[0], v[1] = float32(1/math.Sqrt2), float32(1/math.Sqrt2)
	return v
}

// halfSeed stores a concept of one chunk through the write and gives the chunk the vector the model made; it
// answers the concept's id.
func halfSeed(t *testing.T, s *Store, b *store.Bundle, path string, vec []float32) int64 {
	t.Helper()
	c := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: okf.StatusStable, Title: path, Body: path, Content: path,
		ContentHash: "h-" + path}
	res, err := s.UpsertConceptIn(t.Context(), c, b, "seeder", store.WriteOptions{Chunks: []store.ChunkInput{{Text: path}}})
	require.NoError(t, err)
	n, err := s.SetChunkEmbeddings(t.Context(), res.ID, res.Version, nearModel, []int{0}, [][]float32{vec})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	return res.ID
}

// openedWide is a store at the wide width on a database of the test's, with both extensions and the schema.
func openedWide(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	s, err := NewDim(t.Context(), db, halfWideDim)
	require.NoError(t, err)
	return s, db
}

// Above 2,000 dimensions the index is built over `halfvec` at the width, the statement of the vector search and
// the near pass's order by the expression the index holds — the query cast to the same type — so the index serves
// the order, and both answer.
func TestAboveTwoThousandTheIndexIsHalfvecsAndTheSearchAndTheNearPassAnswer(t *testing.T) {
	s, db := openedWide(t)
	ctx := t.Context()

	var def string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, vectorIndex).Scan(&def))
	require.Contains(t, def, "((embedding)::halfvec(2048)) halfvec_cosine_ops", "as the catalogue prints the cast")
	require.Contains(t, def, "vector_dims(embedding) = 2048")
	built, err := s.indexedAt(ctx)
	require.NoError(t, err)
	require.True(t, built, "the index stands at the width's own form")

	b, err := s.UpsertBundle(ctx, "wide", "wide", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	halfSeed(t, s, b, "a", halfAxis(0))
	m := halfSeed(t, s, b, "m", halfMiddle())
	halfSeed(t, s, b, "d", halfAxis(1))
	for i := range 12 {
		halfSeed(t, s, b, fmt.Sprintf("p%02d", i), halfAxis(2+i))
	}

	// The search: the query is the first axis, and its own chunk is the nearest — the score is 1.
	hits, err := s.SearchVector(ctx, halfAxis(0), &store.Filter{EmbeddingModel: nearModel}, 10)
	require.NoError(t, err)
	require.NotEmpty(t, hits)
	assert.Equal(t, "a", hits[0].Text)
	assert.InDelta(t, 1, hits[0].Score, 1e-3)

	// The order names the index's expression: with a sequential scan refused, the index serves it.
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, setVectorSettings(ctx, tx))
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`)
	require.NoError(t, err)
	// The model's own index — a bitmap scan — is refused as well: on so few rows the planner weighs it cheaper.
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_bitmapscan = off`)
	require.NoError(t, err)
	plan, err := explain(ctx, tx, s.vectorStatement(halfAxis(0), &store.Filter{EmbeddingModel: nearModel}, nil, 10))
	require.NoError(t, err)
	require.Contains(t, plan, "Index Scan using "+vectorIndex+" on chunks k")
	require.Contains(t, plan, "Presorted Key: (((k.embedding)::halfvec(2048) <=> '[1,0,0,",
		"the order's first key is the index's own expression")
	require.Contains(t, plan, "::halfvec(2048)))")
	require.NoError(t, tx.Rollback())

	// The near pass: every concept is made, and the first axis' neighbours are ordered by their distance to it.
	made, _, err := s.NearPass(ctx, nearModel, "", 0)
	require.NoError(t, err)
	require.Equal(t, 15, made)
	edges, pending, err := s.NearOf(ctx, m, nearModel, 3)
	require.NoError(t, err)
	require.False(t, pending)
	require.Len(t, edges, 3)
	assert.Equal(t, "a", edges[0].Path, "as far from the middle as the axis beside it: the path orders equals")
	assert.Equal(t, "d", edges[1].Path)
	assert.InDelta(t, float32(1/math.Sqrt2), edges[0].Score, 2e-3, "half precision's cosine, near the full one")
}
