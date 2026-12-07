package store

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The indexer's cursor, `queued` (the queue's step H1e): what a chunk
// carries while it is pending, and what it loses with its vector. The page
// is a seek on the range at every depth; nothing ranges over `Chunk.$id`.

// chunkFlags reads, of every chunk in the graph, what the page stands on:
// its ordinal, the flag and its place in the order.
func chunkFlags(t *testing.T, r *Repo) []Row {
	t.Helper()
	rows, err := r.Rows(t.Context(), NewPage(helixdb.LabelChunk).Limit(0).Props("$id", chunkOrdProp, chunkPendingProp, "queued", "embedding_model"))
	require.NoError(t, err)
	slices.SortFunc(rows, func(a, b Row) int { return a.Int(chunkOrdProp) - b.Int(chunkOrdProp) })
	for i := range rows {
		require.NoError(t, rows[i].Err())
	}
	return rows
}

// A chunk is listed after its write — flagged, with its place — and not
// after its vector: the flag goes false and the place is gone. A chunk
// without a place — written before the property was kept — is not listed:
// there is no backfill (AGENTS.md §4), and its concept's next write gives
// it one.
func TestAPendingChunkCarriesItsPlaceAndLosesItWithItsVector(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	res := putConcept(t, r, kb, "a", "x", "y")
	page, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, page, 2, "listed after its write")
	for i, row := range chunkFlags(t, r) {
		assert.True(t, row.Bool(chunkPendingProp))
		assert.Equal(t, queuedOf("kb/a", i), row.Str("queued"), "chunk %d", i)
	}

	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unit(1), unit(2)})
	require.NoError(t, err)
	require.Equal(t, 2, n)
	page, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	assert.Empty(t, page, "not after its vector")
	for i, row := range chunkFlags(t, r) {
		assert.False(t, row.Bool(chunkPendingProp), "chunk %d", i)
		assert.False(t, row.Has("queued"), "chunk %d: the place goes with the flag", i)
	}

	// A chunk of a graph written before the property: pending, with no place
	// — written as such a graph holds it, by hand.
	w := newWrite("seed_a_chunk_without_a_place")
	w.Bind("cn", ByID(w.I64s("ids", []int64{res.ID})))
	w.Bind("k", helix.G().N(helix.NodeVar("cn")).AddN(helixdb.LabelChunk, helix.Props{
		helix.Prop(chunkOrdProp, helix.ExprVal(int64(5))), helix.Prop(chunkHeadingProp, helix.ExprVal("h")),
		helix.Prop(chunkTextProp, helix.ExprVal("t")), helix.Prop(chunkPendingProp, helix.ExprVal(true)),
	}))
	w.Bind("e", helix.G().N(helix.NodeVar("cn")).AddE(helixdb.EdgeHasChunk, helix.NodeVar("k"), nil))
	mustSend(t, r, w)
	page, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	assert.Empty(t, page, "not listed without `queued`")
	stale, err := r.CountPendingChunks(ctx, kb.ID, "m")
	require.NoError(t, err)
	assert.Equal(t, 1, stale, "and the exact rule still counts it: the flag is the truth")
}

// The kept chunks of a rewrite come in two row lists, and a write carries
// both: a chunk that keeps a vector the model made is not pending and has
// no place; one whose stored vector is still to be made again — flagged at
// a model switch — stays pending, keeps that vector and its place, and the
// page lists it after the rewrite.
func TestAKeptChunkKeepsItsPlaceWhilePending(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	res := putConcept(t, r, kb, "a", "x", "y")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0}, [][]float32{unit(1)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, pathOld, []int{1}, [][]float32{unit(2)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	// For the model m, y's vector is another model's: the listing adopts and
	// flags it.
	page, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, page, 1, "y alone")
	assert.Equal(t, 1, page[0].Ord)

	// The same chunks under a changed body: both are kept.
	in := []ChunkInput{{Ord: 0, Heading: "a", Text: "x"}, {Ord: 1, Heading: "a", Text: "y"}}
	c := concept(kb.ID, "a", "a, written again")
	rewritten, err := r.UpsertConceptIf(ctx, c, "seeder", WriteOptions{Chunks: in})
	require.NoError(t, err)
	require.True(t, rewritten.Changed)
	require.Equal(t, 2, rewritten.Version)
	rows := chunkFlags(t, r)
	require.Len(t, rows, 2, "the old chunks are replaced")
	assert.False(t, rows[0].Bool(chunkPendingProp), "x keeps a vector of the model's: not pending")
	assert.False(t, rows[0].Has("queued"), "and has no place")
	assert.Equal(t, "m", rows[0].Str("embedding_model"))
	assert.True(t, rows[1].Bool(chunkPendingProp), "y keeps a vector to be made again: pending")
	assert.Equal(t, "kb/a 000001", rows[1].Str("queued"), "with its place")
	assert.Equal(t, pathOld, rows[1].Str("embedding_model"), "and the vector is kept")
	page, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, page, 1, "y again, after the rewrite")
	assert.Equal(t, ChunkKey{ConceptID: res.ID, Ord: 1}, ChunkKey{page[0].ConceptID, page[0].Ord})
	assert.Equal(t, 2, page[0].Version)

	// The pass heals it, under the rewrite's version.
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 2, "m", []int{1}, [][]float32{unit(3)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	page, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	assert.Empty(t, page)
}

// The adopt pass at a model switch flags more chunks than one request holds:
// adoptFlags a request, the rest in the next — each chunk with its place —
// and a page of the listing finds them all, in the order of the keys.
func TestTheAdoptPassFlagsMoreChunksThanOneRequestHolds(t *testing.T) {
	const concepts, each = 3, 200 // 600 stale: one request of 500 and one of 100
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	ids := make([]int64, concepts)
	for i := range concepts {
		res, err := h1WriteChunks(ctx, r, kb.ID, fmt.Sprintf("h1-adopt/%02d", i), each, 0)
		require.NoError(t, err)
		ids[i] = res.ID
		n, err := r.SetChunkEmbeddings(ctx, res.ID, res.Version, pathOld, ordsOf(each), unitsOf(each))
		require.NoError(t, err)
		require.Equal(t, each, n)
	}
	page, err := r.ListPendingChunks(ctx, 1, modelNew)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "h1-adopt/00", page[0].Path, "the first key")

	rows, err := r.Rows(ctx, NewPage(helixdb.LabelChunk).Eq(chunkPendingProp, true).Limit(0).Props("queued"))
	require.NoError(t, err)
	require.Len(t, rows, concepts*each)
	for i := range rows {
		require.NoError(t, rows[i].Err())
		assert.True(t, strings.HasPrefix(rows[i].Str("queued"), "kb/h1-adopt/"), "every flagged chunk has its place")
	}
	seen, after, total := map[string]bool{}, ChunkKey{}, 0
	for {
		page, err = r.ListPendingChunksAfter(ctx, 64, modelNew, after)
		require.NoError(t, err)
		for _, c := range page {
			assert.False(t, seen[queuedOf("kb/"+c.Path, c.Ord)], "a chunk is listed once")
			seen[queuedOf("kb/"+c.Path, c.Ord)] = true
			after = ChunkKey{c.ConceptID, c.Ord}
		}
		total += len(page)
		if len(page) < 64 {
			break
		}
	}
	assert.Equal(t, concepts*each, total, "the whole corpus is listed again for the new model")
	// And nothing is left to flag: a second adoption of the same model is
	// the marker's one read, and the chunks keep what the first one wrote.
	n, err := r.CountStaleEmbeddings(ctx, "", pathOld)
	require.NoError(t, err)
	assert.Equal(t, 0, n, "nothing is stale for the model that made the vectors")
}

// The live bound of the queue's step H1e: over 2,000 pending chunks, a page
// in the middle of the listing costs less than three pages at its start —
// before the re-key every page walked the whole `pending` index from its
// first row. The samples are the minimum of fifteen a depth: the quietest
// of them says what the page costs, and whatever else runs on the host only
// adds to the others. And the server's diagnostics name no `Chunk.$id`:
// no query of the store ranges over it (what else they name — a warn of
// their own, a lookup of another label — is not this page's).
func TestThePendingPageIsASeekAtDepth(t *testing.T) {
	const p = 2000
	r := newRepo(t)
	ctx := t.Context()
	bun, err := r.UpsertBundle(ctx, "h1-depth", "h1-depth", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	for i := range (p + h1Concept - 1) / h1Concept {
		if _, err := h1WriteChunks(ctx, r, bun.ID, fmt.Sprintf("h1-depth/%05d", i), min(h1Concept, p-i*h1Concept), 0); err != nil {
			t.Fatal(err)
		}
	}
	// The first listing adopts the model; its marker is written before
	// anything is timed.
	first, err := r.ListPendingChunks(ctx, 1, "m")
	require.NoError(t, err)
	require.Len(t, first, 1)
	mid := first[0]
	seen := 1
	for seen < p/2 {
		page, err := r.ListPendingChunksAfter(ctx, p/2-seen, "m", ChunkKey{mid.ConceptID, mid.Ord})
		require.NoError(t, err)
		require.NotEmpty(t, page)
		mid = page[len(page)-1]
		seen += len(page)
	}

	const samples = 15
	start, middle := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range samples {
		for _, at := range []struct {
			after ChunkKey
			took  *time.Duration
		}{{ChunkKey{}, &start}, {ChunkKey{mid.ConceptID, mid.Ord}, &middle}} {
			t0 := time.Now()
			page, err := r.ListPendingChunksAfter(ctx, h1Page, "m", at.after)
			require.NoError(t, err)
			require.Len(t, page, h1Page)
			if d := time.Since(t0); d < *at.took {
				*at.took = d
			}
		}
	}
	t.Logf("2,000 pending chunks, a page of %d: depth 0 in %s, depth %d in %s (the minimum of %d samples each)", h1Page, start, seen, middle, samples)
	assert.Less(t, middle, 3*start, "a page in the middle of the listing costs less than three at its start")

	checks, err := r.client.Diagnostics(ctx)
	require.NoError(t, err)
	for _, check := range checks {
		if check.Category == categoryQueries {
			t.Logf("diagnostics %s [%s]: %s", check.ID, check.Status, check.Detail)
			assert.NotContains(t, check.Detail, "Chunk.$id", "%s: no query of the store ranges over the chunk nodes' ids", check.ID)
		}
	}
}
