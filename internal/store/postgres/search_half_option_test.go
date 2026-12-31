package postgres

import (
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// halfOptionDim is a width the index takes over `vector` as over `halfvec`: the option's, not the width's, choice.
const halfOptionDim = 1024

// halfUnit is the unit vector of axis i at the option's width.
func halfUnit(i int) []float32 {
	v := make([]float32, halfOptionDim)
	v[i] = 1
	return v
}

// halfRound rounds a component as half precision would: eleven significant bits — the spacing is 2^-11 in [0.5, 1)
// and 2^-10 in [1, 2).
func halfRound(v float64) float64 {
	step := math.Ldexp(1, -11)
	if v >= 1 {
		step = math.Ldexp(1, -10)
	}
	return math.Round(v/step) * step
}

// cosine64 is the cosine of two vectors at full precision.
func cosine64(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// halfDatabase is a database of the test's with both extensions.
func halfDatabase(t *testing.T) *sql.DB {
	t.Helper()
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	return db
}

// openedHalf is a store on that database at the option's width, its index built in the form the option names —
// a store is opened as a start opens it, so the option is read again at each call.
func openedHalf(t *testing.T, db *sql.DB, half bool) *Store {
	t.Helper()
	s, err := NewDimWith(t.Context(), db, halfOptionDim, Options{VectorHalf: half})
	require.NoError(t, err)
	return s
}

// vectorIndexesOfChunks counts the indexes of the chunks table over a vector operator class.
func vectorIndexesOfChunks(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_indexes
		WHERE tablename = 'chunks' AND (indexdef LIKE '%vector_cosine_ops%' OR indexdef LIKE '%halfvec_cosine_ops%')`).Scan(&n))
	return n
}

// The option builds the index over halfvec at any width: the definition is the unit vector cast to halfvec, read
// as the index's at its width alone — the vector form at the same width is another one.
func TestTheVectorIndexTakesTheHalfFormAtAnyWidth(t *testing.T) {
	for _, dim := range []int{8, halfOptionDim, 2000, 2048} {
		t.Run(strconv.Itoa(dim), func(t *testing.T) {
			def := vectorIndexDefinition(dim, true)
			assert.Contains(t, def, fmt.Sprintf("USING hnsw ((l2_normalize(embedding)::halfvec(%d)) halfvec_cosine_ops)", dim))
			assert.Contains(t, def, "vector_dims(embedding) = "+strconv.Itoa(dim))
		})
	}
	assert.True(t, indexIsAtWidth(vectorIndexDefinition(halfOptionDim, true), halfOptionDim, vectorKind(halfOptionDim, true)))
	assert.False(t, indexIsAtWidth(vectorIndexDefinition(halfOptionDim, false), halfOptionDim, vectorKind(halfOptionDim, true)), "the vector form at the width is another form")
	assert.False(t, indexIsAtWidth(vectorIndexDefinition(halfOptionDim, true), halfOptionDim, vectorKind(halfOptionDim, false)), "and the half form is another to the vector form")
}

// With the option on at a width `vector` takes, the index is halfvec's, the search's statement reads it and orders
// the page again by the full vectors — the score answered is the full vectors' cosine, a half-precision one
// standing a tenth of a thousandth off — and the near pass answers. The option turns both ways: at each open the
// index of the other form is built again, one index standing, and the store of the other form reads it as not its own.
func TestTheHalfOptionAtAThousandAndItsTurn(t *testing.T) {
	db := halfDatabase(t)
	ctx := t.Context()
	opened := openedHalf(t, db, false)
	full0, err := opened.IndexDefinition(ctx)
	require.NoError(t, err)
	assert.Contains(t, full0, "vector(1024)) vector_cosine_ops", "off: the index is the vector form's")
	off := opened
	// The turn: the option is read at the open, and the index is one under one name.
	on := openedHalf(t, db, true)
	half, err := on.IndexDefinition(ctx)
	require.NoError(t, err)
	assert.Contains(t, half, "((l2_normalize(embedding))::halfvec(1024)) halfvec_cosine_ops", "as the catalogue prints the cast")
	require.Equal(t, 1, vectorIndexesOfChunks(t, db), "one index of the vector search stands")

	offIndex, err := off.indexedAt(ctx)
	require.NoError(t, err)
	assert.False(t, offIndex, "the store of the other form does not read the index as its own")
	onIndex, err := on.indexedAt(ctx)
	require.NoError(t, err)
	assert.True(t, onIndex)

	b, err := on.UpsertBundle(ctx, "half", "half", "", "0.3", []byte(`{}`))
	require.NoError(t, err)
	a := halfSeed(t, on, b, "a", halfUnit(0))
	// The tilted vector is chosen so that half precision's cosine stands the furthest off the full one: the search
	// must answer the full one.
	best, bestDiff := 1.0, 0.0
	for i := range 4000 {
		x := 1 + float64(i)*0.00025
		n := 1 / math.Sqrt(1+x*x)
		diff := math.Abs(n - cosine64([]float64{1, 0}, []float64{halfRound(n), halfRound(x * n)}))
		if diff > bestDiff {
			best, bestDiff = x, diff
		}
	}
	tilted := halfUnit(0)
	tilted[1] = float32(best)
	halfSeed(t, on, b, "b", tilted)
	for i := range 12 {
		halfSeed(t, on, b, fmt.Sprintf("p%02d", i), halfUnit(2+i))
	}

	// The statement reads the index inside its window of candidates and orders the page again by the column.
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, setVectorSettings(ctx, tx))
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_bitmapscan = off`)
	require.NoError(t, err)
	plan, err := explain(ctx, tx, on.vectorStatement(halfUnit(0), &store.Filter{EmbeddingModel: nearModel}, nil, 10))
	require.NoError(t, err)
	require.Contains(t, plan, "Index Scan using "+vectorIndex+" on chunks k", "the index serves the order inside the window")
	require.Contains(t, plan, "::halfvec(1024)))")
	// The plan prints the window's statement under its CTE first, then the outer one: the index's scan is the CTE's,
	// ordered by halfvec's expression, and the outer sort's key is the column as it stands.
	cteAt, scanAt, sortAt := -1, -1, -1
	for i, line := range strings.Split(plan, "\n") {
		switch {
		case strings.HasPrefix(strings.TrimSpace(line), "CTE candidates"):
			cteAt = i
		case strings.Contains(line, "Index Scan using "+vectorIndex+" on chunks k"):
			scanAt = i
		case strings.HasPrefix(strings.TrimSpace(line), "Sort Key: ((k.embedding <=> "):
			sortAt = i
		case scanAt >= 0 && sortAt < 0 && strings.Contains(line, "Sort Key:") && strings.Contains(line, "::halfvec(1024) <=>"):
			require.Less(t, cteAt, i, "the window's order is the index's expression")
		}
	}
	require.GreaterOrEqual(t, scanAt, 0, "the index serves the order inside the window:\n%s", plan)
	require.GreaterOrEqual(t, sortAt, 0, "the page is ordered again by the full vectors:\n%s", plan)
	assert.Less(t, cteAt, scanAt, "the index's scan is the window's")
	assert.Greater(t, sortAt, scanAt, "and the sort by the column as it stands is outside the window")
	require.NoError(t, tx.Rollback())

	// The score is the full vectors' cosine: the half-precision one stands further off than the answer's tolerance.
	hits, err := on.SearchVector(ctx, halfUnit(0), &store.Filter{EmbeddingModel: nearModel}, 10)
	require.NoError(t, err)
	require.Len(t, hits, 10)
	require.Equal(t, "a", hits[0].Text)
	require.Equal(t, "b", hits[1].Text)
	query, full := make([]float64, halfOptionDim), make([]float64, halfOptionDim)
	query[0], full[0], full[1] = 1, 1, float64(float32(best))
	norm := 1 / math.Sqrt(1+full[1]*full[1])
	unit := []float64{halfRound(norm), halfRound(full[1] * norm)}
	fullCos, halfCos := cosine64(query, full), cosine64(query[:2], unit)
	assert.GreaterOrEqual(t, bestDiff, 1e-4, "half precision's cosine stands a tenth of a thousandth off")
	assert.InDelta(t, fullCos, hits[1].Score, 1e-5, "the page is ordered again by the full vectors")
	assert.Greater(t, math.Abs(halfCos-float64(hits[1].Score)), bestDiff/2, "and not by half precision's")
	assert.InDelta(t, 1, hits[0].Score, 1e-5)

	// The near pass answers over the index's form.
	made, _, err := on.NearPass(ctx, nearModel, "", 0)
	require.NoError(t, err)
	require.Equal(t, 14, made)
	edges, pending, err := on.NearOf(ctx, a, nearModel, 3)
	require.NoError(t, err)
	require.False(t, pending)
	require.Len(t, edges, 3)
	assert.Equal(t, "b", edges[0].Path)
	assert.InDelta(t, fullCos, edges[0].Score, 2e-3, "half precision's cosine, near the full one")

	// The turn back: the option off builds the vector form again, one index standing.
	off = openedHalf(t, db, false)
	full1, err := off.IndexDefinition(ctx)
	require.NoError(t, err)
	assert.Contains(t, full1, "vector(1024)) vector_cosine_ops")
	require.Equal(t, 1, vectorIndexesOfChunks(t, db))
	turned, err := on.indexedAt(ctx)
	require.NoError(t, err)
	assert.False(t, turned, "the half form's store reads the index as not its own")
}
