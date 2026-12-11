package postgres

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// What the pass does between its statements and the read after them, on a server the test has to itself. The seeds
// go through the write and the indexer's door; what is made to happen behind them is the test's own statement.

const (
	// nearModel is the identity that made the vectors of these tests.
	nearModel = "m"
	// nearUnitMiddle is the cosine between a unit vector and the middle of it and the axis beside it.
	nearUnitMiddle = 1 / math.Sqrt2
)

// nearAxis is the unit vector of axis i, as wide as a stored vector.
func nearAxis(i int) []float32 {
	v := make([]float32, store.VectorDim)
	v[i] = 1
	return v
}

// nearOfAxes is the middle of the first two axes, made a unit vector: as far from either as the other.
func nearOfAxes() []float32 {
	v := nearAxis(0)
	v[0], v[1] = float32(nearUnitMiddle), float32(nearUnitMiddle)
	return v
}

// nearBeside is a unit vector beside the first axis, tilted by tilt in another dimension: nearer to the first axis
// than to the middle is, and in none of the dimensions the middle is in beside the first.
func nearBeside(i int, tilt float64) []float32 {
	v := make([]float32, store.VectorDim)
	v[0], v[i+2] = 1, float32(tilt)
	n := float32(math.Sqrt(1 + tilt*tilt))
	v[0], v[i+2] = v[0]/n, v[i+2]/n
	return v
}

// nearSeed stores a concept of one chunk a vector through the write, and gives each chunk the vector the model
// made. It answers the concept's id.
func nearSeed(t *testing.T, s *Store, b *store.Bundle, path string, vecs ...[]float32) int64 {
	t.Helper()
	in := make([]store.ChunkInput, len(vecs))
	for i := range in {
		in[i] = store.ChunkInput{Ord: i, Heading: path, Text: fmt.Sprintf("%s %d", path, i)}
	}
	c := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Title: path, Body: path, Content: path, ContentHash: "h-" + path}
	res, err := s.UpsertConceptIn(t.Context(), c, b, "seeder", store.WriteOptions{Chunks: in})
	require.NoError(t, err)
	n, err := s.SetChunkEmbeddings(t.Context(), res.ID, res.Version, nearModel, make([]int, len(vecs)), vecs)
	require.NoError(t, err)
	require.Equal(t, len(vecs), n)
	return res.ID
}

// nearWaitingPaths lists, in path order, the paths of the concepts that wait for the pass under the identity.
func nearWaitingPaths(t *testing.T, s *Store, ids map[string]int64) []string {
	t.Helper()
	var waiting []string
	for path, id := range ids {
		_, pending, err := s.NearOf(t.Context(), id, nearModel, 0)
		require.NoError(t, err)
		if pending {
			waiting = append(waiting, path)
		}
	}
	slices.Sort(waiting)
	return waiting
}

// A target rewritten between a source's statement and the read after the page gets the source to wait again: the
// edge was scored on vectors the target no longer has, and what rewrote the target did not see the edge. The other
// sources of the page are made. The next pass makes the waiting from what stands.
func TestATargetRewrittenBeforeThePagesWriteMakesItsSourceWaitAgain(t *testing.T) {
	s, db := storeOnItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "near", "near", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	a := nearSeed(t, s, b, "a", nearAxis(0))
	m := nearSeed(t, s, b, "m", nearOfAxes())
	d := nearSeed(t, s, b, "d", nearAxis(1))
	// Three concepts beside a, each nearer to a than to m. Only m's edges reach d; a's and theirs do not.
	ids := map[string]int64{"near/a": a, "near/d": d, "near/m": m}
	for i := range 3 {
		ids[fmt.Sprintf("near/p%d", i+1)] = nearSeed(t, s, b, fmt.Sprintf("p%d", i+1), nearBeside(i, 0.1*float64(i+1)))
	}
	made, _, err := s.NearPass(ctx, nearModel, "", 0)
	require.NoError(t, err)
	require.Equal(t, 6, made)

	// Every concept waits again: the page is read and each concept's statement runs. Here each statement writes its
	// own edges as it runs, so nobody waits once they have all run.
	_, err = db.ExecContext(ctx, `UPDATE concepts SET near_queued = key`)
	require.NoError(t, err)
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.version, c.key FROM concepts c
		WHERE c.near_queued IS NOT NULL AND c.key > $1 ORDER BY c.key LIMIT $2`, "", store.NearPage)
	require.NoError(t, err)
	waiting, err := nearPageOf(rows)
	require.NoError(t, err)
	require.Len(t, waiting, 6)
	var page []nearTarget
	for _, c := range waiting {
		targets, ok, err := s.nearMake(ctx, c, nearModel)
		require.NoError(t, err)
		require.True(t, ok)
		page = append(page, targets...)
	}
	n, err := s.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)

	// d is rewritten behind the one write — its version moves, and nothing drops the edge that reaches it. The
	// read after the page sees it: m, which pointed to d, waits again.
	_, err = db.ExecContext(ctx, `UPDATE concepts SET version = version + 1 WHERE id = $1`, d)
	require.NoError(t, err)
	require.NoError(t, s.nearSettle(ctx, page))
	assert.Equal(t, []string{"near/m"}, nearWaitingPaths(t, s, ids), "m by the read: its target moved")
	n, err = s.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	// The write of d in the store's own hand queues d too, and m again: two wait.
	rewritten := store.ChunkInput{Ord: 0, Heading: "d", Text: "d again"}
	c := &store.Concept{BundleID: b.ID, Path: "d", Type: "Note", Status: "stable", Title: "d", Body: "d again", Content: "d again", ContentHash: "h-d-again"}
	res, err := s.UpsertConceptIn(ctx, c, b, "seeder", store.WriteOptions{Chunks: []store.ChunkInput{rewritten}})
	require.NoError(t, err)
	assert.True(t, res.Changed)
	assert.Equal(t, []string{"near/d", "near/m"}, nearWaitingPaths(t, s, ids), "d by its own write, m by the read")
	n, err = s.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	edges, pending, err := s.NearOf(ctx, a, nearModel, 0)
	require.NoError(t, err)
	assert.False(t, pending, "a's targets did not move: a is not made to wait again")
	paths := make([]string, 0, len(edges))
	for _, e := range edges {
		paths = append(paths, e.Path)
	}
	assert.Equal(t, []string{"p1", "p2", "p3"}, paths)
	_, pending, err = s.NearOf(ctx, m, nearModel, 0)
	require.NoError(t, err)
	assert.True(t, pending, "m's edge to d was scored on vectors d no longer has")

	// d's new chunk gets a vector far from m: the next pass makes m's edges from what stands, and d's from its new
	// vector.
	k, err := s.SetChunkEmbeddings(ctx, d, res.Version, nearModel, []int{0}, [][]float32{nearAxis(5)})
	require.NoError(t, err)
	require.Equal(t, 1, k)
	made, _, err = s.NearPass(ctx, nearModel, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 2, made)
	assert.Empty(t, nearWaitingPaths(t, s, ids))
}
