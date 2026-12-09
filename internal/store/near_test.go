package store

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The near edges through the store's own writes: a concept is created waiting
// for the pass, the pass makes its edges from the vectors the chunks already
// carry, and a changed write, a model switch and a delete act on them.

// nearCos is the cosine between e0 and the middle of e0 and e1.
const nearCos = 1 / math.Sqrt2

// nearMiddle is the middle of e0 and e1, made a unit vector: as far from
// either as the other.
func nearMiddle() []float32 {
	v := make([]float32, VectorDim)
	half := float32(nearCos)
	v[0], v[1] = half, half
	return v
}

// nearSeed stores three concepts of one chunk — a and d at right angles, m
// between them — with the vectors the model m made. The ids are a, m and d.
func nearThree(t *testing.T, r *Repo, b *Bundle) (a, m, d int64) {
	t.Helper()
	ctx := t.Context()
	// An import's write: the prune takes back only what an import gave.
	a = putImported(t, r, b, "a", "a").ID
	m = putImported(t, r, b, "m", "m").ID
	d = putImported(t, r, b, "d", "d").ID
	for _, c := range []struct {
		id  int64
		vec []float32
	}{{a, unit(0)}, {m, nearMiddle()}, {d, unit(1)}} {
		n, err := r.SetChunkEmbeddings(ctx, c.id, 1, "m", []int{0}, [][]float32{c.vec})
		require.NoError(t, err)
		require.Equal(t, 1, n)
	}
	return a, m, d
}

// nearWaiting lists the paths of the concepts that wait for the near pass.
func nearWaiting(t *testing.T, r *Repo) []string {
	t.Helper()
	page, err := r.Rows(t.Context(), NewPage(helixdb.LabelConcept).After(propNearQueued, "").Asc(propNearQueued).Limit(50).Props(propKey))
	require.NoError(t, err)
	paths := make([]string, 0, len(page))
	for i := range page {
		paths = append(paths, page[i].Str(propKey))
	}
	return paths
}

func TestNearPassMakesTheNearestEdges(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, _ := nearThree(t, r, b)
	// A concept with no vector of the model waits, and is made by no pass.
	bare := putConcept(t, r, b, "bare", "bare").ID
	// A concept of another bundle, as near to a as m is: never a's neighbour.
	other := seedBundle(t, r, "elsewhere")
	x := putConcept(t, r, other, "x", "x").ID
	_, err := r.SetChunkEmbeddings(ctx, x, 1, "m", []int{0}, [][]float32{nearMiddle()})
	require.NoError(t, err)
	require.Equal(t, []string{"elsewhere/x", "near/a", "near/bare", "near/d", "near/m"}, nearWaiting(t, r), "a concept is created waiting")

	made, next, err := r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)
	assert.Equal(t, 4, made, "the bare concept is left for a later pass")
	assert.Equal(t, "", next, "a short page starts the next pass from the beginning")
	assert.Equal(t, []string{"near/bare"}, nearWaiting(t, r))

	edges, pending, err := r.NearOf(ctx, a, "m", 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)
	assert.Equal(t, NearEdge{Path: "m", Title: "m"}, NearEdge{Path: edges[0].Path, Title: edges[0].Title})
	assert.InDelta(t, nearCos, edges[0].Score, 1e-6)
	assert.Equal(t, NearEdge{Path: "d", Title: "d"}, NearEdge{Path: edges[1].Path, Title: edges[1].Title})
	assert.InDelta(t, 0, edges[1].Score, 1e-6)

	// m is as near to a as to d.
	edges, _, err = r.NearOf(ctx, m, "m", 0)
	require.NoError(t, err)
	require.Len(t, edges, 2)
	assert.ElementsMatch(t, []string{"a", "d"}, []string{edges[0].Path, edges[1].Path})
	for _, e := range edges {
		assert.InDelta(t, nearCos, e.Score, 1e-6)
	}

	edges, pending, err = r.NearOf(ctx, bare, "m", 0)
	require.NoError(t, err)
	assert.True(t, pending, "no vector yet: the edges are not made")
	assert.Empty(t, edges)

	edges, _, err = r.NearOf(ctx, x, "m", 0)
	require.NoError(t, err)
	assert.Empty(t, edges, "a bundle's edges stay in the bundle")

	edges, _, err = r.NearOf(ctx, a, "m", 1)
	require.NoError(t, err)
	assert.Len(t, edges, 1, "the limit cuts the nearest")

	_, _, err = r.NearPass(ctx, "", "", 0)
	require.ErrorContains(t, err, "needs the identity")
}

func TestNearPassWalksTheWaitingAfterACursor(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	_, _, _ = nearThree(t, r, b)
	_ = putConcept(t, r, b, "bare", "bare")

	made, next, err := r.NearPass(ctx, "m", "", 2)
	require.NoError(t, err)
	assert.Equal(t, 1, made, "a is made; bare stays waiting")
	assert.Equal(t, "near/bare", next)

	made, next, err = r.NearPass(ctx, "m", next, 2)
	require.NoError(t, err)
	assert.Equal(t, 2, made, "d and m")
	assert.Equal(t, "near/m", next)

	made, next, err = r.NearPass(ctx, "m", next, 2)
	require.NoError(t, err)
	assert.Equal(t, 0, made, "the page is empty: the next pass starts over")
	assert.Equal(t, "", next)
	assert.Equal(t, []string{"near/bare"}, nearWaiting(t, r))
}

func TestChangedWriteDropsTheNearEdgesOfBothEnds(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := nearThree(t, r, b)
	_, _, err := r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)

	// d is written again: its edges go, and so do the edges that reached it.
	rewritten, err := r.UpsertConceptIf(ctx, concept(b.ID, "d", "d, written again"), "seeder",
		WriteOptions{Chunks: []ChunkInput{{Ord: 0, Heading: "d", Text: "d again"}}})
	require.NoError(t, err)
	require.True(t, rewritten.Changed)
	assert.Equal(t, []string{"near/a", "near/d", "near/m"}, nearWaiting(t, r))

	edges, pending, err := r.NearOf(ctx, d, "m", 0)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.Empty(t, edges)
	// The edge to d is gone; the edge to m stands until the pass makes it again.
	edges, pending, err = r.NearOf(ctx, a, "m", 0)
	require.NoError(t, err)
	assert.True(t, pending, "a pointed to d: its edges are made again")
	require.Len(t, edges, 1)
	assert.Equal(t, "m", edges[0].Path)
	edges, pending, err = r.NearOf(ctx, m, "m", 0)
	require.NoError(t, err)
	assert.True(t, pending)
	require.Len(t, edges, 1)
	assert.Equal(t, "a", edges[0].Path)

	// d's new chunk gets its vector; the pass makes the three again.
	n, err := r.SetChunkEmbeddings(ctx, d, rewritten.Version, "m", []int{0}, [][]float32{unit(1)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	made, _, err := r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, made)
	assert.Empty(t, nearWaiting(t, r))
	edges, pending, err = r.NearOf(ctx, a, "m", 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)

	// A write that changes nothing leaves the edges as they are.
	same, err := r.UpsertConceptIf(ctx, concept(b.ID, "d", "d, written again"), "seeder",
		WriteOptions{Chunks: []ChunkInput{{Ord: 0, Heading: "d", Text: "d again"}}})
	require.NoError(t, err)
	assert.False(t, same.Changed)
	assert.Empty(t, nearWaiting(t, r))
}

func TestModelSwitchMakesTheEdgesAgain(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := nearThree(t, r, b)
	_, _, err := r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)

	// The indexer's page adopts the new model: every concept waits again.
	_, err = r.ListPendingChunks(ctx, 10, "m2")
	require.NoError(t, err)
	assert.Equal(t, []string{"near/a", "near/d", "near/m"}, nearWaiting(t, r))
	edges, pending, err := r.NearOf(ctx, a, "m2", 0)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.Empty(t, edges, "an edge of another model is not answered")

	for _, id := range []int64{a, m, d} {
		vec := unit(0)
		if id == d {
			vec = unit(1)
		}
		_, err = r.SetChunkEmbeddings(ctx, id, 1, "m2", []int{0}, [][]float32{vec})
		require.NoError(t, err)
	}
	made, _, err := r.NearPass(ctx, "m2", "", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, made)
	edges, pending, err = r.NearOf(ctx, a, "m2", 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)
	assert.Equal(t, "m", edges[0].Path)

	// The edges of m were replaced: m's identity is not answered any more.
	edges, pending, err = r.NearOf(ctx, a, "m", 0)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.Empty(t, edges)
}

func TestDeleteTakesTheEdgesOfBothEnds(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, _, _ := nearThree(t, r, b)
	_, _, err := r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)

	gone, _, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"a", "m"}, nil)
	require.NoError(t, err)
	require.Equal(t, int64(1), gone)

	edges, pending, err := r.NearOf(ctx, a, "m", 0)
	require.NoError(t, err)
	assert.False(t, pending, "a is made; it has one neighbour fewer, not edges to make")
	require.Len(t, edges, 1)
	assert.Equal(t, "m", edges[0].Path)
	res, err := r.client.Cypher(ctx, "count_near", "MATCH ()-[e:"+helixdb.EdgeNear+"]->() RETURN count(e) AS n", nil)
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	n, ok := res.Rows[0][0].(json.Number)
	require.True(t, ok, "%T came back, not a number", res.Rows[0][0])
	assert.Equal(t, "2", n.String(), "a to m and m to a")
}

func TestCountNearWaitingCountsTheWaiting(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	_, _, _ = nearThree(t, r, b)
	n, err := r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n, "a concept is created waiting")

	_, _, err = r.NearPass(ctx, "m", "", 0)
	require.NoError(t, err)
	n, err = r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)

	// A changed write makes the concept wait again, with the concepts that
	// pointed to it.
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "d", "d, written again"), "seeder",
		WriteOptions{Chunks: []ChunkInput{{Ord: 0, Heading: "d", Text: "d again"}}})
	require.NoError(t, err)
	n, err = r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n)
	assert.Len(t, nearWaiting(t, r), 3)
}

// Vectors that cancel have no mean direction: a concept built of them gets no search.
func TestNearMeanOfVectorsThatCancelIsNoKey(t *testing.T) {
	assert.Nil(t, nearMean([][]float32{{1, 0}, {-1, 0}, {0, 0}}), "opposite vectors cancel")
	key := nearMean([][]float32{{2, 0}, {0, 2}})
	assert.InDeltaSlice(t, []float32{nearCos, nearCos}, key, 1e-6, "otherwise the mean is a unit vector")
}

// A concept's own chunks come first in its search, so the bound is its chunk
// count plus nearAsk: at thirteen chunks and at forty, the three concepts
// beside it stand behind them and become its edges.
func TestNearPassAsksPastAConceptsOwnChunks(t *testing.T) {
	for _, count := range []int{13, 40} {
		t.Run(strconv.Itoa(count)+" chunks", func(t *testing.T) {
			r := newRepo(t)
			ctx := t.Context()
			b := seedBundle(t, r, "near")
			_, _, _ = nearThree(t, r, b)
			texts := make([]string, count)
			ords := make([]int, count)
			vecs := make([][]float32, count)
			for i := range ords {
				texts[i], ords[i], vecs[i] = fmt.Sprintf("line %d", i), i, unit(0)
			}
			big := putConcept(t, r, b, "big", texts...)
			n, err := r.SetChunkEmbeddings(ctx, big.ID, big.Version, "m", ords, vecs)
			require.NoError(t, err)
			require.Equal(t, count, n)

			made, _, err := r.NearPass(ctx, "m", "", 0)
			require.NoError(t, err)
			assert.Equal(t, 4, made)
			edges, pending, err := r.NearOf(ctx, big.ID, "m", 0)
			require.NoError(t, err)
			assert.False(t, pending)
			require.Len(t, edges, nearKeep, "a concept's own chunks are not its neighbours")
			// a shares the chunks' vector, m lies between it and d.
			assert.Equal(t, []string{"a", "m", "d"}, []string{edges[0].Path, edges[1].Path, edges[2].Path})
			assert.InDelta(t, 1, edges[0].Score, 1e-6)
			assert.InDelta(t, nearCos, edges[1].Score, 1e-6)
		})
	}
}
