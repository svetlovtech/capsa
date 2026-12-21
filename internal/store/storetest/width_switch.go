package storetest

// The suite of a change of the width under one model: what the store answers on a database whose vectors were made
// at one width when its store opens at another, the model the same.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Doors opens the stores of one database, each at a width of dims and in their order. A call again answers the same
// database: a door at another width is the width changed on it.
type Doors func(dims ...uint) []store.Store

// ADatabase answers the doors of one empty database.
type ADatabase func(tb testing.TB) Doors

// beside is a unit vector halfway between the first two axes: its cosine with either of them is the square root of
// a half.
func beside(dim int) []float32 {
	v := make([]float32, dim)
	v[0], v[1] = 0.5, 0.5
	return v
}

// WidthSwitch runs the suite of a change of the width under one model. A vector's identity carries the width at every
// width but the first, so the change reads like a model switch: every chunk is pending for the model and counted
// stale, the pass makes every vector again at the new width, and a vector of the old one is ranked by no store.
func WidthSwitch(t *testing.T, database ADatabase) {
	t.Helper()
	doors := database(t)
	wide := doors(256, 128)
	first, then := wide[0], wide[1]
	ctx := t.Context()
	const (
		at256 = "m@256" // the identity of the model m at 256
		at128 = "m@128" // the identity of the model m at 128
	)
	kb := seedBundle(t, first, "kb")
	a := seedConcept(t, first, kb, &concept{path: "a", chunks: []store.ChunkInput{{Text: "near"}, {Ord: 1, Text: "far"}}})
	b := seedConcept(t, first, kb, &concept{path: "b", chunks: []store.ChunkInput{{Text: "beside"}}})
	near, far := unitAs(256, 0), unitAs(256, 1)
	n, err := first.SetChunkEmbeddings(ctx, a.ID, a.Version, at256, []int{0, 1}, [][]float32{near, far})
	require.NoError(t, err)
	require.Equal(t, 2, n)
	n, err = first.SetChunkEmbeddings(ctx, b.ID, b.Version, at256, []int{0}, [][]float32{beside(256)})
	require.NoError(t, err)
	require.Equal(t, 1, n)

	// At the width they were made at, the vectors stand: none is pending, none is stale, and the search ranks them.
	pending, err := first.CountPendingChunks(ctx, "", at256)
	require.NoError(t, err)
	assert.Equal(t, 0, pending)
	stale, err := first.CountStaleEmbeddings(ctx, "", at256)
	require.NoError(t, err)
	assert.Equal(t, 0, stale)
	hits, err := first.SearchVector(ctx, near, &store.Filter{EmbeddingModel: at256}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"near", "beside", "far"}, texts(hits))

	// The width changes under one model: every chunk is pending for it and counted stale, and no vector of the old
	// width is ranked at the new one.
	pending, err = then.CountPendingChunks(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 3, pending, "every chunk is pending at the new width")
	stale, err = then.CountStaleEmbeddings(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 3, stale, "every vector is stale for the model at the new width")
	hits, err = then.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: at256}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "a vector of the old width is ranked by no store at the new one")

	// The pass lists every chunk and makes its vector again at the new width, under the new identity.
	page, err := then.ListPendingChunks(ctx, 0, at128)
	require.NoError(t, err)
	require.Len(t, page, 3)
	for _, c := range page {
		assert.True(t, c.OtherWidth, "chunk %d: the page says its vector stands at the old width", c.Ord)
	}
	byConcept := map[int64][]store.PendingChunk{}
	for _, c := range page {
		byConcept[c.ConceptID] = append(byConcept[c.ConceptID], c)
	}
	require.Len(t, byConcept, 2)
	made := 0
	for _, chunks := range byConcept {
		ords, vecs := make([]int, 0, len(chunks)), make([][]float32, 0, len(chunks))
		for _, c := range chunks {
			ords = append(ords, c.Ord)
			v := beside(128)
			if c.Path == "a" {
				v = unitAs(128, c.Ord)
			}
			vecs = append(vecs, v)
		}
		n, err := then.SetChunkEmbeddings(ctx, chunks[0].ConceptID, chunks[0].Version, at128, ords, vecs)
		require.NoError(t, err)
		made += n
	}
	require.Equal(t, 3, made, "every chunk takes its vector again")

	// After the pass nothing is pending or stale, the search ranks the new vectors alone, and no store at the old
	// width finds one: the old width is gone.
	pending, err = then.CountPendingChunks(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 0, pending)
	stale, err = then.CountStaleEmbeddings(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 0, stale)
	hits, err = then.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: at128}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"near", "beside", "far"}, texts(hits))
	require.NotEmpty(t, hits)
	assert.InDelta(t, float32(1), hits[0].Score, 1e-6)
	old := doors(256)[0]
	hits, err = old.SearchVector(ctx, near, &store.Filter{EmbeddingModel: at128}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "no vector stands at the old width")
}

// WidthUnderTheBareName runs the suite of a change of the width under the bare name of a model — the identity a
// vector took before the width was a setting. The rule by identity alone leaves such a vector out; the store's one
// rule makes it pending whatever its recorded identity, the counts read the adoption's flag beside the rule, and
// the pass makes it again at the store's width. The page says of each row whether its vector stands at another
// width — never of a chunk that has no vector.
func WidthUnderTheBareName(t *testing.T, database ADatabase) {
	t.Helper()
	doors := database(t)
	wide := doors(256, 128, 64)
	first, then, last := wide[0], wide[1], wide[2]
	ctx := t.Context()
	const bare = "m" // the model's name alone: a vector made before the width was a setting
	kb := seedBundle(t, first, "kb")
	a := seedConcept(t, first, kb, &concept{path: "a", chunks: []store.ChunkInput{{Text: "near"}, {Ord: 1, Text: "far"}, {Ord: 2, Text: "unmade"}}})
	// The third chunk never takes a vector: it waits as a chunk with no vector does, at every width.
	n, err := first.SetChunkEmbeddings(ctx, a.ID, a.Version, bare, []int{0, 1}, [][]float32{unitAs(256, 0), unitAs(256, 1)})
	require.NoError(t, err)
	require.Equal(t, 2, n)

	// The width changes under the bare name. The page adopts the model at the new width: a vector of the store's
	// own identity at another width waits for the model too, and from its flag on it is counted.
	page, err := then.ListPendingChunks(ctx, 0, bare)
	require.NoError(t, err)
	require.Len(t, page, 3, "a vector of the store's own identity at another width waits for the model, as a chunk with no vector does")
	for _, c := range page {
		assert.Equal(t, c.Ord < 2, c.OtherWidth, "chunk %d: the flag names a vector of another width, never a missing one", c.Ord)
	}
	stale, err := then.CountStaleEmbeddings(ctx, "", bare)
	require.NoError(t, err)
	assert.Equal(t, 2, stale, "counted stale by the adoption's flag")
	pending, err := then.CountPendingChunks(ctx, "", bare)
	require.NoError(t, err)
	assert.Equal(t, 3, pending)
	hits, err := then.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: bare}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "a vector of the old width is ranked by no store at the new one")

	// The pass makes every one again at the store's width: nothing is pending or stale, and the new vectors are ranked.
	n, err = then.SetChunkEmbeddings(ctx, a.ID, a.Version, bare, []int{0, 1, 2}, [][]float32{unitAs(128, 0), unitAs(128, 1), unitAs(128, 2)})
	require.NoError(t, err)
	require.Equal(t, 3, n, "a chunk flagged at another width takes its vector under the identity it carries")
	pending, err = then.CountPendingChunks(ctx, "", bare)
	require.NoError(t, err)
	assert.Equal(t, 0, pending)
	stale, err = then.CountStaleEmbeddings(ctx, "", bare)
	require.NoError(t, err)
	assert.Equal(t, 0, stale)
	hits, err = then.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: bare}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"near", "far", "unmade"}, texts(hits))

	// The width changes again and the marker already names the model: the adoption flags the vectors of another
	// width, and the pass makes them again — none stands at the width the store left.
	page, err = last.ListPendingChunks(ctx, 0, bare)
	require.NoError(t, err)
	require.Len(t, page, 3, "the marker naming the model leaves no vector of another width out")
	for _, c := range page {
		assert.True(t, c.OtherWidth, "chunk %d: every vector stands at the width the store left", c.Ord)
	}
	n, err = last.SetChunkEmbeddings(ctx, a.ID, a.Version, bare, []int{0, 1, 2}, [][]float32{unitAs(64, 0), unitAs(64, 1), unitAs(64, 2)})
	require.NoError(t, err)
	require.Equal(t, 3, n)
	stale, err = last.CountStaleEmbeddings(ctx, "", bare)
	require.NoError(t, err)
	assert.Equal(t, 0, stale)
	old := doors(128)[0]
	hits, err = old.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: bare}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "no vector stands at the width the store left")
}

// APictureUnderTheBareName runs the suite of a change of the width under the bare name of a model for a picture. The
// pictures' page adopts the model as the text's page does and reads the adoption's flag beside the rule by identity:
// a picture's vector at another width under the model's own identity waits for the model — the rule by identity
// alone would leave it out for good — a model that takes no pictures judges it by the same rule, it is made again
// at the store's width, and it waits again at a store that opens at the width it was made at first.
func APictureUnderTheBareName(t *testing.T, database ADatabase) {
	t.Helper()
	doors := database(t)
	wide := doors(256, 128)
	first, then := wide[0], wide[1]
	ctx := t.Context()
	const bare = "m" // the model's name alone: a vector made before the width was a setting
	kb := seedBundle(t, first, "kb")
	shot, err := first.UpsertConceptIn(ctx, assetConcept(kb.ID, "shots/one", ""), kb, "tok",
		store.WriteOptions{Chunks: []store.ChunkInput{{Text: ""}}, Asset: upload("shots/one", assetSum(1), 12, store.AssetRead)})
	require.NoError(t, err)
	n, err := first.SetChunkEmbeddings(ctx, shot.ID, shot.Version, bare, []int{0}, [][]float32{unitAs(256, 0)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	page, err := first.ListPendingImagesAfter(ctx, 0, bare, store.ChunkKey{})
	require.NoError(t, err)
	assert.Empty(t, page, "at the width it was made at, a picture with its vector waits for nothing")

	// The width changes under the bare name, and no text's page is read: the pictures' page adopts the model itself.
	page, err = then.ListPendingImagesAfter(ctx, 0, bare, store.ChunkKey{})
	require.NoError(t, err)
	require.Len(t, page, 1, "a picture's vector at another width under the model's own identity waits for the model")
	assert.Equal(t, shot.ID, page[0].ConceptID)
	pending, err := then.CountPendingChunks(ctx, "", bare)
	require.NoError(t, err)
	assert.Equal(t, 1, pending, "counted as a text's is")
	changed, err := then.MarkImagesUnembedded(ctx, bare, store.AssetUnembeddedNoCapability)
	require.NoError(t, err)
	assert.Equal(t, int64(1), changed, "a model that takes no pictures judges it by the same rule")

	// A model that takes pictures makes the vector again at the store's width: nothing waits, the reason is cleared.
	n, err = then.SetChunkEmbeddings(ctx, shot.ID, shot.Version, bare, []int{0}, [][]float32{unitAs(128, 0)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	stamped, err := then.SetAssetEmbedded(ctx, shot.ID)
	require.NoError(t, err)
	assert.True(t, stamped)
	page, err = then.ListPendingImagesAfter(ctx, 0, bare, store.ChunkKey{})
	require.NoError(t, err)
	assert.Empty(t, page, "nothing waits at the width the store opened at")
	pending, err = then.CountPendingChunks(ctx, "", bare)
	require.NoError(t, err)
	assert.Zero(t, pending)

	// A store that opens at the width the vector was made at first adopts that width again: the picture waits there.
	page, err = doors(256)[0].ListPendingImagesAfter(ctx, 0, bare, store.ChunkKey{})
	require.NoError(t, err)
	assert.Len(t, page, 1, "the width changed on it: it is listed again at the width it was made at first")
}

// WidthLeftAtTheOldWidth runs the suite of a store that kept the old width while another made every vector at the
// new one — a server that was not restarted. A store judges by the width it opened at: its pass adopts the old width
// again, lists every chunk and makes its vector at the old width, and no vector of the new one is left to rank. So
// every running server is restarted at the new width before the pass.
func WidthLeftAtTheOldWidth(t *testing.T, database ADatabase) {
	t.Helper()
	doors := database(t)
	wide := doors(256, 128, 256)
	first, then, left := wide[0], wide[1], wide[2]
	ctx := t.Context()
	const (
		at256 = "m@256" // the identity of the model m at 256
		at128 = "m@128" // the identity of the model m at 128
	)
	kb := seedBundle(t, first, "kb")
	c := seedConcept(t, first, kb, &concept{path: "a", chunks: []store.ChunkInput{{Text: "near"}, {Ord: 1, Text: "far"}, {Ord: 2, Text: "beside"}}})
	// made is the pass of one store at a width: every chunk takes a vector there, under the model's identity at it.
	made := func(s store.Store, identity string, dim int) {
		t.Helper()
		vecs := [][]float32{unitAs(dim, 0), unitAs(dim, 1), beside(dim)}
		n, err := s.SetChunkEmbeddings(ctx, c.ID, c.Version, identity, []int{0, 1, 2}, vecs)
		require.NoError(t, err)
		require.Equal(t, 3, n, "every chunk takes its vector at %d", dim)
	}
	made(first, at256, 256)

	// At the new width the pass makes every vector again: nothing waits there.
	page, err := then.ListPendingChunks(ctx, 0, at128)
	require.NoError(t, err)
	require.Len(t, page, 3)
	made(then, at128, 128)
	pending, err := then.CountPendingChunks(ctx, "", at128)
	require.NoError(t, err)
	require.Zero(t, pending, "at the new width nothing waits")

	// The store at the old width lists the pending chunks for its own pass: it adopts the old width again — every
	// chunk is pending there, each under a vector of the new width — and its pass makes them at the old width.
	page, err = left.ListPendingChunks(ctx, 0, at256)
	require.NoError(t, err)
	require.Len(t, page, 3, "a store at the old width adopts it again: every chunk waits at it")
	for _, p := range page {
		assert.True(t, p.OtherWidth, "chunk %d: its vector stands at the new width", p.Ord)
	}
	stale, err := left.CountStaleEmbeddings(ctx, "", at256)
	require.NoError(t, err)
	assert.Equal(t, 3, stale, "every vector is stale for the model at the old width")
	made(left, at256, 256)

	// The change is undone while the old store runs: the old width is ranked again and the new one finds nothing.
	hits, err := left.SearchVector(ctx, unitAs(256, 0), &store.Filter{EmbeddingModel: at256}, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"near", "beside", "far"}, texts(hits), "the vectors stand at the old width again")
	hits, err = then.SearchVector(ctx, unitAs(128, 0), &store.Filter{EmbeddingModel: at128}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "no vector of the new width is left")
	pending, err = then.CountPendingChunks(ctx, "", at128)
	require.NoError(t, err)
	assert.Equal(t, 3, pending, "at the new width every chunk waits again")
}
