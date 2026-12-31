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
// form of the width given — above 2,000 a unit vector before the cast — and the catalogue's definition is read as
// the index's at the width of its own form alone — one of another form is built again, as one of another width was.
func TestTheVectorIndexTakesTheFormOfItsWidth(t *testing.T) {
	for _, tc := range []struct {
		dim  int
		want string
	}{
		{8, "(embedding::vector(8)) vector_cosine_ops"},
		{2000, "(embedding::vector(2000)) vector_cosine_ops"},
		{2001, "(l2_normalize(embedding)::halfvec(2001)) halfvec_cosine_ops"},
		{2048, "(l2_normalize(embedding)::halfvec(2048)) halfvec_cosine_ops"},
		{4000, "(l2_normalize(embedding)::halfvec(4000)) halfvec_cosine_ops"},
	} {
		t.Run(strconv.Itoa(tc.dim), func(t *testing.T) {
			assert.Contains(t, vectorIndexDefinition(tc.dim, false), "USING hnsw ("+tc.want+")")
			assert.Contains(t, vectorIndexDefinition(tc.dim, false), "WHERE embedding IS NOT NULL AND vector_dims(embedding) = "+strconv.Itoa(tc.dim),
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
		{"the vector form at its width", vectorIndexDefinition(2000, false), 2000, true},
		{"the vector form at another width", vectorIndexDefinition(2000, false), 1024, false},
		{"the vector form read as the halfvec width", vectorIndexDefinition(2000, false), 2048, false},
		{"the halfvec form at its width", vectorIndexDefinition(2048, false), 2048, true},
		{"the halfvec form at the width beside it", vectorIndexDefinition(2048, false), 2001, false},
		{"the halfvec form read as a vector width", theirs, 1024, false},
		{"the halfvec form at 2000 is not the vector form there", fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw ((embedding::halfvec(2000)) halfvec_cosine_ops) WHERE embedding IS NOT NULL`, vectorIndex), 2000, false},
		{"the halfvec form of the vector as it stands is another form", fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw (((embedding)::halfvec(2048)) halfvec_cosine_ops) WHERE ((embedding IS NOT NULL) AND (vector_dims(embedding) = 2048))`, vectorIndex), 2048, false},
		{"the catalogue's spelling of the halfvec form", fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw (((l2_normalize(embedding))::halfvec(2048)) halfvec_cosine_ops) WHERE ((embedding IS NOT NULL) AND (vector_dims(embedding) = 2048))`, vectorIndex), 2048, true},
		{"the catalogue's spelling of the vector form", fmt.Sprintf(`CREATE INDEX %s ON public.chunks USING hnsw (((embedding)::vector(2000)) vector_cosine_ops) WHERE ((embedding IS NOT NULL) AND (vector_dims(embedding) = 2000))`, vectorIndex), 2000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, indexIsAtWidth(tc.definition, tc.dim, vectorKind(tc.dim, false)))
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

// Above 2,000 dimensions the index is built over `halfvec` at the width — the column made a unit vector before its
// cast — the statement of the vector search and the near pass's order by the expression the index holds, the query
// cast the same way, so the index serves the order inside its window of candidates, and both answer.
func TestAboveTwoThousandTheIndexIsHalfvecsAndTheSearchAndTheNearPassAnswer(t *testing.T) {
	s, db := openedWide(t)
	ctx := t.Context()

	var def string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, vectorIndex).Scan(&def))
	require.Contains(t, def, "((l2_normalize(embedding))::halfvec(2048)) halfvec_cosine_ops", "as the catalogue prints the cast")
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
	// The statement reads its candidates under `k` inside the window, and the page's re-rank reads the chunks under `k`
	// again outside it: the planner prints the window's table with a suffix (`k_1`), and there the order's first key is
	// the index's own expression.
	require.Regexp(t, "Index Scan using "+vectorIndex+" on chunks k(_\\d+)? ", plan)
	require.Regexp(t, `Presorted Key: \(\(\(l2_normalize\(k(_\d+)?\.embedding\)\)::halfvec\(2048\) <=> '\[1,0,0,`, plan,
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

// halfLarge is the first axis with a component above what half precision takes — 70,000 against 65,504: finite and
// not zero, so the store takes it as the model's own.
func halfLarge() []float32 {
	v := halfAxis(0)
	v[0], v[1] = 70000, 1
	return v
}

// Above 2,000 dimensions the index and the two orders read a unit vector, so a vector with a component above what
// half precision takes is written through the index, ranked by the search at its unit vector's score — as a query
// too — and made by the near pass. The cast of the vector as it stands refuses the write and the build over such a
// row (pgvector 0.8.7, 2026-12-31: `"70000" is out of range for type halfvec`), and the indexing pass would stop at
// that batch for good. The stored vector is as it came.
func TestAboveTwoThousandAVectorWithAComponentAboveHalfPrecisionIsStoredRankedAndMadeNear(t *testing.T) {
	s, db := openedWide(t)
	ctx := t.Context()
	asItStands := fmt.Sprintf(`CREATE INDEX %s ON chunks USING hnsw ((embedding::halfvec(%d)) halfvec_cosine_ops)
		WHERE embedding IS NOT NULL AND vector_dims(embedding) = %d`, vectorIndex, halfWideDim, halfWideDim)

	// An index of the vector as it stands is another form: the open builds the index again.
	_, err := db.ExecContext(ctx, `DROP INDEX `+vectorIndex)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, asItStands)
	require.NoError(t, err)
	built, err := s.indexedAt(ctx)
	require.NoError(t, err)
	require.False(t, built, "the form of the vector as it stands is not the one asked for")
	require.NoError(t, s.ensureVectorIndex(ctx))

	b, err := s.UpsertBundle(ctx, "wide", "wide", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	big := halfSeed(t, s, b, "big", halfLarge())
	halfSeed(t, s, b, "a", halfAxis(0))
	halfSeed(t, s, b, "m", halfMiddle())
	for i := range 12 {
		halfSeed(t, s, b, fmt.Sprintf("p%02d", i), halfAxis(2+i))
	}
	var stored string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT embedding::text FROM chunks WHERE concept_id = $1`, big).Scan(&stored))
	assert.Contains(t, stored, "70000", "the vector is stored as it came")

	// The search: the first axis' unit vector and its large sibling are both at cosine 1 to the query, first.
	for name, query := range map[string][]float32{"the unit vector": halfAxis(0), "the large vector": halfLarge()} {
		hits, err := s.SearchVector(ctx, query, &store.Filter{EmbeddingModel: nearModel}, 20)
		require.NoError(t, err, name)
		require.Len(t, hits, 15, name)
		assert.Equal(t, []string{"a", "big"}, []string{hits[0].Text, hits[1].Text}, name)
		assert.InDelta(t, 1, hits[0].Score, 1e-3, name)
		assert.InDelta(t, 1, hits[1].Score, 1e-3, name)
	}

	// The near pass: every concept is made, and the large one's nearest is the first axis.
	made, _, err := s.NearPass(ctx, nearModel, "", 0)
	require.NoError(t, err)
	require.Equal(t, 15, made)
	edges, pending, err := s.NearOf(ctx, big, nearModel, 3)
	require.NoError(t, err)
	require.False(t, pending)
	require.Len(t, edges, 3)
	assert.Equal(t, "a", edges[0].Path)
	assert.InDelta(t, 1, edges[0].Score, 2e-3)

	// The build of the open is the same over the row: a store that finds no index builds it.
	_, err = db.ExecContext(ctx, `DROP INDEX `+vectorIndex)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, asItStands)
	require.Error(t, err, "the form of the vector as it stands cannot be built over the row")
	require.NoError(t, s.ensureVectorIndex(ctx))
	built, err = s.indexedAt(ctx)
	require.NoError(t, err)
	assert.True(t, built, "the index is the unit vector's")
}
