package store

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The window between a concept's search and its page's write. A target
// rewritten in between gets the edge with the score the search saw, and its
// own write — which makes the concepts pointing to it wait again — ran before
// the edge existed. The read after the page's write sees it: the source waits
// again, and the next pass makes its edges from what stands.

// nearBeside is a unit vector beside the first axis, tilted by tilt in the
// dimension of i: nearer to the first axis than to the middle, and in no
// dimension the middle or the second axis is in.
func nearBeside(i int, tilt float64) []float32 {
	v := make([]float32, VectorDim)
	v[0], v[i+2] = 1, float32(tilt)
	n := float32(math.Sqrt(1 + tilt*tilt))
	v[0], v[i+2] = v[0]/n, v[i+2]/n
	return v
}

// nearPageOf is the page of the waiting concepts, as the pass reads it.
func nearPageOf(t *testing.T, r *Repo) []Row {
	t.Helper()
	rows, err := r.Rows(t.Context(), NewPage(helixdb.LabelConcept).After(propNearQueued, "").Asc(propNearQueued).Limit(50).
		Props(propID, propKey, propVersion, "bundle_id"))
	require.NoError(t, err)
	return rows
}

// nearPaths is the paths of the edges, in their order.
func nearPaths(edges []NearEdge) []string {
	paths := make([]string, 0, len(edges))
	for _, e := range edges {
		paths = append(paths, e.Path)
	}
	return paths
}

func TestATargetRewrittenBeforeThePagesWriteMakesItsSourceWaitAgain(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := nearThree(t, r, b)
	// Three concepts beside a, each nearer to a than to m. Only m's edges
	// reach d; a's and theirs do not.
	p := make([]int64, 3)
	for i := range p {
		c := putConcept(t, r, b, fmt.Sprintf("p%d", i+1), "p")
		n, err := r.SetChunkEmbeddings(ctx, c.ID, 1, "m", []int{0}, [][]float32{nearBeside(i, 0.1*float64(i+1))})
		require.NoError(t, err)
		require.Equal(t, 1, n)
		p[i] = c.ID
	}
	made, _, err := r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)
	require.Equal(t, 6, made)

	// A second pass, its searches made: every concept waits again, and each
	// one's edges are made from what stands.
	require.NoError(t, r.queueNear(ctx, []int64{a, m, d, p[0], p[1], p[2]}))
	rows := nearPageOf(t, r)
	require.Len(t, rows, 6)
	page := make([]nearWrite, 0, len(rows))
	for i := range rows {
		c, ready, err := r.nearMake(ctx, &rows[i], "m")
		require.NoError(t, err)
		require.True(t, ready)
		page = append(page, c)
	}

	// d is written again before the page's write: its edges go, and m, which
	// pointed to it, waits again — while the page still holds m's old edges.
	rewritten, err := r.UpsertConceptIf(ctx, concept(b.ID, "d", "d, written again"), "seeder",
		WriteOptions{Chunks: []ChunkInput{{Ord: 0, Heading: "d", Text: "d again"}}})
	require.NoError(t, err)
	require.True(t, rewritten.Changed)
	require.NoError(t, r.writeNear(ctx, "m", page, true))

	// The read after the write: m's target moved, so m waits again. a's
	// targets and the p's did not: they are made.
	assert.Equal(t, []string{"near/d", "near/m"}, nearWaiting(t, r), "d by its own write, m by the read")
	waiting, err := r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 2, waiting)
	edges, pending, err := r.NearOf(ctx, a, "m", 0)
	require.NoError(t, err)
	assert.False(t, pending, "a's targets did not move: a is not made to wait again")
	assert.Equal(t, []string{"p1", "p2", "p3"}, nearPaths(edges))
	_, pending, err = r.NearOf(ctx, m, "m", 0)
	require.NoError(t, err)
	assert.True(t, pending, "m's edge to d was scored on vectors d no longer has")

	// d's new chunk gets a vector far from m: the next pass makes m's edges
	// from what stands, and d's from its new vector.
	_, err = r.SetChunkEmbeddings(ctx, d, rewritten.Version, "m", []int{0}, [][]float32{unit(5)})
	require.NoError(t, err)
	made, _, err = r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)
	assert.Equal(t, 2, made)
	assert.Empty(t, nearWaiting(t, r))
	edges, pending, err = r.NearOf(ctx, m, "m", 0)
	require.NoError(t, err)
	assert.False(t, pending)
	assert.Equal(t, []string{"a", "p1", "p2"}, nearPaths(edges), "the edge to d is gone: p2 stands in its place")
}
