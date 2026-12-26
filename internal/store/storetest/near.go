package storetest

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Near is the suite's near edges: a concept is created waiting for the pass, the pass makes its edges from the
// vectors the chunks carry, and a read answers them by the identity that made them.
func Near(t *testing.T, factory Factory) {
	t.Helper()
	t.Run("the pass makes the nearest edges", func(t *testing.T) { nearMakesTheNearestEdges(t, factory(t)) })
	t.Run("the pass walks the waiting after a cursor", func(t *testing.T) { nearWalksAfterACursor(t, factory(t)) })
	t.Run("the waiting are counted", func(t *testing.T) { nearCountsTheWaiting(t, factory(t)) })
	t.Run("a changed write drops the edges of both ends", func(t *testing.T) { nearChangedWriteDropsEdges(t, factory(t)) })
	t.Run("a model switch makes the edges again", func(t *testing.T) { nearModelSwitchMakesEdges(t, factory(t)) })
	for _, count := range []int{13, 40} {
		t.Run(fmt.Sprintf("a concept of %d chunks asks past its own", count), func(t *testing.T) {
			nearAsksPastItsOwnChunks(t, factory(t), count)
		})
	}
	t.Run("a delete takes the edges of both ends", func(t *testing.T) { nearDeleteTakesEdges(t, factory(t)) })
	t.Run("a mean of vectors that cancel is no key", func(t *testing.T) { nearCancelledMeanIsNoKey(t, factory(t)) })
	t.Run("a key of a component float4 cannot square is a key", func(t *testing.T) { nearTinyComponentIsAKey(t, factory(t)) })
	t.Run("the pairs of a base are folded, the heaviest first, by a cursor", func(t *testing.T) { nearPairsOfABase(t, factory(t)) })
	t.Run("a pair's paths are answered with their own version and status", func(t *testing.T) { nearPairsMetadataFollowsThePath(t, factory(t)) })
}

// nearPairsMetadataFollowsThePath: a pair answers its two paths in path order, and each with the version and the
// status of the document at that path — never those of the end the edge's ids put first. A pair whose paths order
// otherwise than its ids (the later path was written first) and whose two documents differ in version and in status
// pins it: before the fix the first path wore the other document's.
func nearPairsMetadataFollowsThePath(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	chunk := []store.ChunkInput{{Ord: 0, Heading: "line", Text: "line"}}
	// The path that orders last is written first: its id is the pair's lower one.
	later := seedConcept(t, r, b, &concept{path: "z-old", typ: typeNote, status: okf.StatusDraft, content: "z", chunks: chunk})
	earlier := seedConcept(t, r, b, &concept{path: "a-new", typ: typeNote, status: okf.StatusDraft, content: "a", chunks: chunk})
	require.Less(t, later.ID, earlier.ID)
	// The later path is written again: version 2, and stable — a deprecated document is no current one, and is at no
	// end of a pair.
	again := seedConcept(t, r, b, &concept{path: "z-old", typ: typeNote, status: okf.StatusStable, content: "z, written again", chunks: chunk})
	assert.Equal(t, 2, again.Version)
	seedVectorsOf(t, r, later.ID, again.Version, modelNear, axisVector(0))
	seedVectorsOf(t, r, earlier.ID, 1, modelNear, axisVector(0))
	made, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 2, made)

	page, err := r.NearPairs(ctx, store.NearPairsQuery{BundleID: b.ID, Model: modelNear})
	require.NoError(t, err)
	assert.EqualValues(t, 1, page.Total)
	require.Len(t, page.Pairs, 1)
	pair := page.Pairs[0]
	assert.Equal(t, "a-new", pair.A, "the paths in path order")
	assert.Equal(t, "z-old", pair.B)
	assert.Equal(t, 1, pair.VersionA, "the first path carries its own version — the higher id's, not the lower's")
	assert.Equal(t, okf.StatusDraft, pair.StatusA)
	assert.Equal(t, 2, pair.VersionB)
	assert.Equal(t, okf.StatusStable, pair.StatusB)
}

// nearPairsOfABase: the page of a base's duplicates folds the two directions of an edge into one row — the two paths in
// path order, the better of the two weights, whether the edge stands each way —, the heaviest first; nine rows of one
// score walk across three pages by the cursor, none skipped and none repeated; a concept in the trash is at neither end.
func nearPairsOfABase(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	page, err := r.NearPairs(ctx, store.NearPairsQuery{BundleID: b.ID, Model: modelNear})
	require.NoError(t, err)
	assert.EqualValues(t, 0, page.Total, "no edge until the pass makes it")
	assert.Empty(t, page.Pairs)
	assert.Nil(t, page.Next)

	// Five concepts of one vector: each keeps the three nearest by id, every weight 1.
	ids := make([]int64, 5)
	for i := range ids {
		// An import's mark, so that a prune may take one back.
		c := chunkedWrite(t, r, b, fmt.Sprintf("p%d", i+1), "p", &store.WriteOptions{Imported: true}, "line")
		ids[i] = c.ID
		seedVectorsOf(t, r, c.ID, c.Version, modelNear, axisVector(0))
	}
	made, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 5, made)
	other, err := r.NearPairs(ctx, store.NearPairsQuery{BundleID: "another-base", Model: modelNear})
	require.NoError(t, err)
	assert.Empty(t, other.Pairs, "the pairs are the base's")

	var walked []string
	var after *store.NearPairsCursor
	for range 6 {
		p, err := r.NearPairs(ctx, store.NearPairsQuery{BundleID: b.ID, Model: modelNear, After: after, Limit: 4})
		require.NoError(t, err)
		assert.EqualValues(t, 9, p.Total, "the figures stand on every page")
		assert.EqualValues(t, 6, p.Mutual, "p5 keeps no edge back to p1, p2 or p4")
		for _, pair := range p.Pairs {
			walked = append(walked, pair.A+"|"+pair.B)
			assert.InDelta(t, 1, pair.Score, 1e-6)
			assert.Equal(t, okf.StatusStable, pair.StatusA, "a concept as the write leaves it")
			assert.Equal(t, 1, pair.VersionA)
		}
		if len(p.Pairs) < 4 {
			assert.Nil(t, p.Next, "the last page carries no cursor")
			break
		}
		require.NotNil(t, p.Next)
		assert.Equal(t, p.Pairs[3].ScoreText, p.Next.Score, "the cursor carries the score as the server printed it")
		after = p.Next
	}
	assert.Equal(t, []string{"p1|p2", "p1|p3", "p1|p4", "p1|p5", "p2|p3", "p2|p4", "p2|p5", "p3|p4", "p3|p5"}, walked,
		"nine rows of one score across three pages: the paths order them")
	page, err = r.NearPairs(ctx, store.NearPairsQuery{BundleID: b.ID, Model: modelNear})
	require.NoError(t, err)
	require.Len(t, page.Pairs, 9)
	assert.False(t, page.Pairs[3].Both, "p5's edge to p1 stands one way")
	assert.True(t, page.Pairs[0].Both)

	// A concept in the trash is at neither end of a pair.
	gone, _, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"p1", "p2", "p3", "p4"}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	page, err = r.NearPairs(ctx, store.NearPairsQuery{BundleID: b.ID, Model: modelNear})
	require.NoError(t, err)
	assert.EqualValues(t, 6, page.Total)
	assert.EqualValues(t, 6, page.Mutual)
	assert.Len(t, page.Pairs, 6)
	for _, pair := range page.Pairs {
		assert.NotEqual(t, "p5", pair.A)
		assert.NotEqual(t, "p5", pair.B)
	}
}

// nearAsksPastItsOwnChunks: a concept's own chunks come first in its search, so the search asks for its own chunk
// count and thirteen more — at thirteen chunks and at forty the three concepts beside it still become its edges.
func nearAsksPastItsOwnChunks(t *testing.T, r store.Store, count int) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	seedNearThree(t, r, b)
	texts := make([]string, count)
	vecs := make([][]float32, count)
	for i := range texts {
		texts[i] = fmt.Sprintf("line %d", i)
		vecs[i] = axisVector(0)
	}
	big := chunkedWrite(t, r, b, "big", "big", &store.WriteOptions{}, texts...)
	seedVectorsOf(t, r, big.ID, big.Version, modelNear, vecs...)

	made, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 4, made)
	edges, pending, err := r.NearOf(ctx, big.ID, modelNear, 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 3, "a concept's own chunks are not its neighbours")
	// a shares the chunks' vector, m lies between it and d.
	assert.Equal(t, []string{"a", "m", "d"}, nearPaths(edges))
	assert.InDelta(t, 1, edges[0].Score, 1e-6)
	assert.InDelta(t, nearCos, edges[1].Score, 1e-6)
}

// nearDeleteTakesEdges: a concept in the trash is nobody's neighbour; the concept whose edge reached it is made
// still — one neighbour fewer, not edges to make.
func nearDeleteTakesEdges(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, _ := seedNearThreeAs(t, r, b, &store.WriteOptions{Imported: true})
	_, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)

	gone, _, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"a", "m"}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)

	edges, pending, err := r.NearOf(ctx, a, modelNear, 0)
	require.NoError(t, err)
	assert.False(t, pending, "a is made; it has one neighbour fewer, not edges to make")
	require.Len(t, edges, 1)
	assert.Equal(t, "m", edges[0].Path)
	edges, _, err = r.NearOf(ctx, m, modelNear, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, nearPaths(edges), "a to m and m to a")
}

// nearWalksAfterACursor: a page of two after a key takes the next two waiting, and names the last of a full page as
// the cursor; a short page ends the walk, and what has no vector stays waiting.
func nearWalksAfterACursor(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := seedNearThree(t, r, b)
	bare := seedChunked(t, r, b, "bare", "bare")
	ids := map[string]int64{"near/a": a, "near/bare": bare, "near/d": d, "near/m": m}

	made, next, err := r.NearPass(ctx, modelNear, "", 2)
	require.NoError(t, err)
	assert.Equal(t, 1, made, "a is made; bare stays waiting")
	assert.Equal(t, "near/bare", next)

	made, next, err = r.NearPass(ctx, modelNear, next, 2)
	require.NoError(t, err)
	assert.Equal(t, 2, made, "d and m")
	assert.Equal(t, "near/m", next)

	made, next, err = r.NearPass(ctx, modelNear, next, 2)
	require.NoError(t, err)
	assert.Equal(t, 0, made, "the page is empty: the next pass starts over")
	assert.Equal(t, "", next)
	assert.Equal(t, []string{"near/bare"}, nearWaiting(t, r, modelNear, ids))
}

// nearCountsTheWaiting: a concept is created waiting, the pass takes it off the count, and a changed write puts
// the concept and the concepts whose edges reached it back.
func nearCountsTheWaiting(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := seedNearThree(t, r, b)
	ids := map[string]int64{"near/a": a, "near/d": d, "near/m": m}
	n, err := r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n, "a concept is created waiting")

	_, _, err = r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	n, err = r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)

	seedChunkedAs(t, r, b, "d", "d, written again", "d again")
	n, err = r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n)
	assert.Len(t, nearWaiting(t, r, modelNear, ids), 3)
}

// nearChangedWriteDropsEdges: a concept written again loses its edges, and so does every concept whose edge
// reached it; the pass makes them again once the new chunk has its vector, and a write that changes nothing
// leaves the edges as they are.
func nearChangedWriteDropsEdges(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := seedNearThree(t, r, b)
	ids := map[string]int64{"near/a": a, "near/d": d, "near/m": m}
	_, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)

	// d is written again: its edges go, and so do the edges that reached it.
	rewritten := seedChunkedAs(t, r, b, "d", "d, written again", "d again")
	require.True(t, rewritten.Changed)
	assert.Equal(t, []string{"near/a", "near/d", "near/m"}, nearWaiting(t, r, modelNear, ids))

	edges, pending, err := r.NearOf(ctx, d, modelNear, 0)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.Empty(t, edges)
	// The edge to d is gone; the edge to m stands until the pass makes it again.
	edges, pending, err = r.NearOf(ctx, a, modelNear, 0)
	require.NoError(t, err)
	assert.True(t, pending, "a pointed to d: its edges are made again")
	require.Len(t, edges, 1)
	assert.Equal(t, "m", edges[0].Path)
	edges, pending, err = r.NearOf(ctx, m, modelNear, 0)
	require.NoError(t, err)
	assert.True(t, pending)
	require.Len(t, edges, 1)
	assert.Equal(t, "a", edges[0].Path)

	// d's new chunk gets its vector; the pass makes the three again.
	seedVectorsOf(t, r, d, rewritten.Version, modelNear, axisVector(1))
	made, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, made)
	assert.Empty(t, nearWaiting(t, r, modelNear, ids))
	edges, pending, err = r.NearOf(ctx, a, modelNear, 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)

	// A write that changes nothing leaves the edges as they are.
	same := seedChunkedAs(t, r, b, "d", "d, written again", "d again")
	require.NoError(t, err)
	assert.False(t, same.Changed)
	assert.Empty(t, nearWaiting(t, r, modelNear, ids))
}

// nearModelSwitchMakesEdges: the indexer's page that adopts a new model makes every concept wait again, an edge of
// the old identity is not answered, and the pass makes the edges under the new one.
func nearModelSwitchMakesEdges(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := seedNearThree(t, r, b)
	ids := map[string]int64{"near/a": a, "near/d": d, "near/m": m}
	_, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)

	// The indexer's page adopts the new model: every concept waits again.
	_, err = r.ListPendingChunks(ctx, 10, modelSwitched)
	require.NoError(t, err)
	assert.Equal(t, []string{"near/a", "near/d", "near/m"}, nearWaiting(t, r, modelSwitched, ids))
	edges, pending, err := r.NearOf(ctx, a, modelSwitched, 0)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.Empty(t, edges, "an edge of another model is not answered")

	for _, c := range []struct {
		id  int64
		vec []float32
	}{{a, axisVector(0)}, {m, nearMiddle()}, {d, axisVector(1)}} {
		seedVectorsOf(t, r, c.id, 1, modelSwitched, c.vec)
	}
	made, _, err := r.NearPass(ctx, modelSwitched, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, made)
	edges, pending, err = r.NearOf(ctx, a, modelSwitched, 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)
	assert.Equal(t, "m", edges[0].Path)

	// The edges of the old identity are not answered any more.
	edges, pending, err = r.NearOf(ctx, a, modelNear, 0)
	require.NoError(t, err)
	assert.True(t, pending)
	assert.Empty(t, edges)
}

// nearMakesTheNearestEdges: three concepts of one bundle between which the edges are known — a and d at right
// angles, m as near to either — a concept with no vector of the model, and one of another bundle. The pass makes
// what has its vectors and leaves the rest waiting; an edge never leaves its bundle.
func nearMakesTheNearestEdges(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	a, m, d := seedNearThree(t, r, b)
	// A concept with no vector of the model waits, and is made by no pass.
	bare := seedChunked(t, r, b, "bare", "bare")
	// A concept of another bundle, as near to a as m is: never a's neighbour.
	other := seedBundle(t, r, "elsewhere")
	x := seedChunked(t, r, other, "x", "x")
	seedVectorsOf(t, r, x, 1, modelNear, nearMiddle())
	ids := map[string]int64{"elsewhere/x": x, "near/a": a, "near/bare": bare, "near/d": d, "near/m": m}
	assert.Equal(t, []string{"elsewhere/x", "near/a", "near/bare", "near/d", "near/m"}, nearWaiting(t, r, modelNear, ids),
		"a concept is created waiting")

	made, next, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 4, made, "the bare concept is left for a later pass")
	assert.Equal(t, "", next, "a short page starts the next pass from the beginning")
	assert.Equal(t, []string{"near/bare"}, nearWaiting(t, r, modelNear, ids))

	edges, pending, err := r.NearOf(ctx, a, modelNear, 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)
	assert.Equal(t, store.NearEdge{Path: "m", Title: "m"}, store.NearEdge{Path: edges[0].Path, Title: edges[0].Title})
	assert.InDelta(t, nearCos, edges[0].Score, 1e-6)
	assert.Equal(t, store.NearEdge{Path: "d", Title: "d"}, store.NearEdge{Path: edges[1].Path, Title: edges[1].Title})
	assert.InDelta(t, 0, edges[1].Score, 1e-6)

	// m is as near to a as to d.
	edges, _, err = r.NearOf(ctx, m, modelNear, 0)
	require.NoError(t, err)
	require.Len(t, edges, 2)
	assert.ElementsMatch(t, []string{"a", "d"}, nearPaths(edges))
	for _, e := range edges {
		assert.InDelta(t, nearCos, e.Score, 1e-6)
	}

	edges, pending, err = r.NearOf(ctx, bare, modelNear, 0)
	require.NoError(t, err)
	assert.True(t, pending, "no vector yet: the edges are not made")
	assert.Empty(t, edges)

	edges, _, err = r.NearOf(ctx, x, modelNear, 0)
	require.NoError(t, err)
	assert.Empty(t, edges, "a bundle's edges stay in the bundle")

	edges, _, err = r.NearOf(ctx, a, modelNear, 1)
	require.NoError(t, err)
	assert.Len(t, edges, 1, "the limit cuts the nearest")

	_, _, err = r.NearPass(ctx, "", "", 0)
	require.ErrorContains(t, err, "needs the identity")
}

// nearCancelledMeanIsNoKey: a concept whose vectors cancel has no key — the pass makes it with no edge, and it does not
// wait. One whose mean is still a vector's direction gets its edges by it: the middle's own.
func nearCancelledMeanIsNoKey(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	m := seedChunked(t, r, b, "m", "m")
	cancel := seedChunked(t, r, b, "cancel", "first", "second")
	scaledConcept := seedChunked(t, r, b, "scaled", "first", "second")
	opposite := axisVector(0)
	opposite[0] = -1
	twice := func(i int) []float32 {
		v := axisVector(i)
		v[i] = 2
		return v
	}
	seedVectorsOf(t, r, m, 1, modelNear, nearMiddle())
	seedVectorsOf(t, r, cancel, 1, modelNear, axisVector(0), opposite)
	seedVectorsOf(t, r, scaledConcept, 1, modelNear, twice(0), twice(1))

	made, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, made, "a concept that is no key is made, with no edge")
	n, err := r.CountNearWaiting(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)

	edges, pending, err := r.NearOf(ctx, cancel, modelNear, 0)
	require.NoError(t, err)
	assert.False(t, pending, "opposite vectors cancel: made, and not waiting")
	assert.Empty(t, edges)

	edges, pending, err = r.NearOf(ctx, scaledConcept, modelNear, 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 2)
	assert.Equal(t, "m", edges[0].Path, "the mean of two vectors is the middle's direction")
	assert.InDelta(t, 1, edges[0].Score, 1e-5)
	// A concept whose mean cancels is made with no edge of its own, and is a neighbour by its best chunk.
	assert.Equal(t, "cancel", edges[1].Path)
	assert.InDelta(t, nearCos, edges[1].Score, 1e-5)
}

// nearTinyComponentIsAKey: a key is asked whether it is the zero vector by the sum of its squares, in double
// precision. In float4 the square of a component this small underflows, and the server refused the statement —
// SQLSTATE 22003 — so the pass stopped for every concept of the page. The key keeps its direction.
func nearTinyComponentIsAKey(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "near")
	seedNearThree(t, r, b)
	k := chunkedWrite(t, r, b, "k", "k", &store.WriteOptions{}, "k")
	key := axisVector(0)
	key[1] = 1e-25
	seedVectorsOf(t, r, k.ID, k.Version, modelNear, key)

	made, _, err := r.NearPass(ctx, modelNear, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 4, made)
	edges, pending, err := r.NearOf(ctx, k.ID, modelNear, 0)
	require.NoError(t, err)
	assert.False(t, pending)
	require.Len(t, edges, 3)
	assert.Equal(t, "a", edges[0].Path)
	assert.InDelta(t, 1, edges[0].Score, 1e-6)
}
