package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// unit is a stored-width unit vector: 1 at i, 0 elsewhere.
func unit(i int) []float32 {
	v := make([]float32, VectorDim)
	v[i] = 1
	return v
}

// putConcept stores a concept with one chunk per text through the write,
// its chunks' heading the concept's path — so a test can tell whose a
// listed chunk is — and gives the write's answer.
func putConcept(t *testing.T, r *Repo, b *Bundle, path string, texts ...string) UpsertConceptResult {
	t.Helper()
	in := make([]ChunkInput, len(texts))
	for i, text := range texts {
		in[i] = ChunkInput{Ord: i, Heading: path, Text: text}
	}
	res, err := r.UpsertConceptIf(t.Context(), concept(b.ID, path, path), "seeder", WriteOptions{Chunks: in})
	require.NoError(t, err)
	return res
}

// putImported stores a concept with its chunks as an import does: the mark on its version is what lets the
// prune take the concept back.
func putImported(t *testing.T, r *Repo, b *Bundle, path string, texts ...string) UpsertConceptResult {
	t.Helper()
	in := make([]ChunkInput, len(texts))
	for i, text := range texts {
		in[i] = ChunkInput{Ord: i, Heading: path, Text: text}
	}
	res, err := r.UpsertConceptIf(t.Context(), concept(b.ID, path, path), "cli", WriteOptions{Chunks: in, Imported: true})
	require.NoError(t, err)
	return res
}

func TestSetChunkEmbeddingsStoresOnlyPendingChunks(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res := putConcept(t, r, b, "a", "first", "second", "third")

	// Validated before anything is sent: a zero vector, a mismatch, a wrong
	// width — and nothing is stored.
	_, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unit(1), make([]float32, VectorDim)})
	require.ErrorContains(t, err, "store embeddings: chunk 1 has an unusable vector")
	_, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unit(1)})
	require.ErrorContains(t, err, "store embeddings: 2 ords for 1 vectors")
	_, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0}, [][]float32{{1}})
	require.ErrorContains(t, err, "chunk 0 has an unusable vector")
	n, err := r.CountPendingChunks(ctx, "", "m")
	require.NoError(t, err)
	assert.Equal(t, 3, n, "nothing was stored")

	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unit(1), unit(2)})
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	rd, err := r.readConcept(ctx, "kb/a")
	require.NoError(t, err)
	require.Len(t, rd.chunks, 3)
	assert.Equal(t, unit(1), rd.chunks[0].vector, "a vector lands as it was sent, at the stored width")
	assert.Equal(t, "m", rd.chunks[0].model)
	assert.False(t, rd.chunks[0].pending)
	assert.Nil(t, rd.chunks[2].vector, "a chunk nobody stored a vector for has none")
	assert.True(t, rd.chunks[2].pending)

	// Never over the model's own vector; a late answer for a version that is
	// not the concept's any more stores nothing.
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unit(3), unit(4)})
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	rd, err = r.readConcept(ctx, "kb/a")
	require.NoError(t, err)
	assert.Equal(t, unit(1), rd.chunks[0].vector)
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 7, "m", []int{2}, [][]float32{unit(5)})
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	// What a write of the concept embeds at once: its pending chunks, in
	// order, with the concept's id, path and version.
	pending, err := r.ListPendingChunksOf(ctx, res.ID, "m")
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, PendingChunk{ConceptID: res.ID, Ord: 2, Path: "a", Heading: "a", Text: "third", Version: 1, Title: "a"}, pending[0])
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{2}, [][]float32{unit(3)})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	pending, err = r.ListPendingChunksOf(ctx, res.ID, "m")
	require.NoError(t, err)
	assert.Empty(t, pending)
	pending, err = r.ListPendingChunksOf(ctx, goneID, "m")
	require.NoError(t, err)
	assert.Empty(t, pending, "a concept that is not there has none")
}

// mustPendingOf is the concept's pending chunks, or the test fails.
func (r *Repo) mustPendingOf(t *testing.T, conceptID int64, model string) []PendingChunk {
	t.Helper()
	list, err := r.ListPendingChunksOf(t.Context(), conceptID, model)
	require.NoError(t, err)
	return list
}

// The indexer's page: a keyset on `queued` — the concept's key and the
// ordinal — its cursor translated from (concept, ord) by one lookup, and the
// concepts in the order of their keys; the concept behind each listed chunk
// is that chunk's.
func TestPendingChunksWalkTheInstallationInKeyOrder(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, slugOther)
	putConcept(t, r, kb, "a", "a-0", "a-1", "a-2")
	putConcept(t, r, other, "b", "b-0", "b-1")

	page, err := r.ListPendingChunks(ctx, 3, "m")
	require.NoError(t, err)
	require.Len(t, page, 3)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelMeta), "the installation's first listing adopts the model: the marker")

	all := make([]PendingChunk, 0, 2*4)
	seen := map[ChunkKey]bool{}
	key := ChunkKey{}
	for range 4 {
		page, err = r.ListPendingChunksAfter(ctx, 2, "m", key)
		require.NoError(t, err)
		for _, c := range page {
			assert.False(t, seen[ChunkKey{c.ConceptID, c.Ord}], "a chunk is listed once in a walk")
			seen[ChunkKey{c.ConceptID, c.Ord}] = true
			// The pairing: a listed chunk's concept is its own — the heading
			// is the concept's path.
			assert.Equal(t, c.Path, c.Heading)
			assert.Equal(t, fmt.Sprintf("%s-%d", c.Path, c.Ord), c.Text)
			assert.Equal(t, 1, c.Version)
			key = ChunkKey{c.ConceptID, c.Ord}
			all = append(all, c)
		}
	}
	assert.Len(t, all, 5, "three chunks of a, two of b, across two bundles")
	for i, c := range all {
		t.Logf("listed %d: %s ord %d (concept %d)", i, c.Path, c.Ord, c.ConceptID)
	}
	// The order is the keys': kb/a's three chunks, then other/b's two.
	assert.Equal(t, []string{"a", "a", "a", "b", "b"}, pendingPaths(all))

	// A cursor whose concept is gone — its chunks were replaced — is the
	// beginning of the listing.
	page, err = r.ListPendingChunksAfter(ctx, 10, "m", ChunkKey{ConceptID: goneID, Ord: 1})
	require.NoError(t, err)
	assert.Len(t, page, 5)
}

// A model switch: the old vectors stay, are counted stale and pending by the
// exact rule (a status read writes nothing), and are flagged by the listing
// that adopts the model — the vector kept. The pass heals; the next page is
// empty.
func TestAModelSwitchFlagsTheOldVectors(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	other := seedBundle(t, r, slugOther)
	res := putConcept(t, r, kb, "a", "x", "y", "z")
	putConcept(t, r, other, "b", "w")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, pathOld, []int{0, 1, 2}, [][]float32{unit(1), unit(2), unit(3)})
	require.NoError(t, err)
	require.Equal(t, 3, n)

	// The exact rule, installation-wide and per bundle: a's three vectors
	// are the new model's to make again; b's chunk, with no vector, is
	// pending for every model and stale for none.
	for name, count := range map[string]func(context.Context, string, string) (int, error){
		chunkPendingProp: r.CountPendingChunks, chunkStaleProp: r.CountStaleEmbeddings,
	} {
		n, err = count(ctx, "", modelNew)
		require.NoError(t, err, name)
		assert.Equal(t, map[string]int{chunkPendingProp: 4, chunkStaleProp: 3}[name], n, "%s for the new model", name)
		n, err = count(ctx, kb.ID, modelNew)
		require.NoError(t, err, name)
		assert.Equal(t, 3, n, "%s in the bundle", name)
		n, err = count(ctx, other.ID, modelNew)
		require.NoError(t, err, name)
		assert.Equal(t, map[string]int{chunkPendingProp: 1, chunkStaleProp: 0}[name], n, "%s in the other bundle", name)
		n, err = count(ctx, "", pathOld)
		require.NoError(t, err, name)
		assert.Equal(t, map[string]int{chunkPendingProp: 1, chunkStaleProp: 0}[name], n, "%s for the model that made them", name)
	}
	// With no model named only a missing vector counts: b's chunk.
	n, err = r.CountPendingChunks(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = r.CountStaleEmbeddings(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.Equal(t, int64(0), countNodes(ctx, t, r, helixdb.LabelMeta), "a status read writes nothing")

	pending, err := r.ListPendingChunks(ctx, 10, modelNew)
	require.NoError(t, err)
	assert.Len(t, pending, 4, "the whole corpus again, b's vectorless chunk among it")
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelMeta))
	rd, err := r.readConcept(ctx, "kb/a")
	require.NoError(t, err)
	for _, c := range rd.chunks {
		assert.NotNil(t, c.vector, "a flagged chunk keeps its vector")
		assert.Equal(t, pathOld, c.model)
		assert.True(t, c.pending)
	}
	n, err = r.CountPendingChunks(ctx, kb.ID, modelNew)
	require.NoError(t, err)
	assert.Equal(t, 3, n, "flagged is still pending by the exact rule")

	// The pass heals.
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 1, modelNew, []int{0, 1, 2}, [][]float32{unit(4), unit(5), unit(6)})
	require.NoError(t, err)
	assert.Equal(t, 3, n, "a flagged chunk is written over: made again by the configured model")
	// The cursor is a's first chunk: what stands after it in the listing is
	// b's vectorless chunk, and a's made chunks are past.
	pending, err = r.ListPendingChunksAfter(ctx, 10, modelNew, ChunkKey{res.ID, 0})
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, "b", pending[0].Path)
	assert.Empty(t, r.mustPendingOf(t, res.ID, modelNew))
	n, err = r.CountStaleEmbeddings(ctx, "", modelNew)
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

// An edit carries what did not change: a chunk whose text is stored takes
// that chunk's vector, its model and its flag; a new one is pending, with
// no vector.
func TestAnEditCarriesTheStoredVectors(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res := putConcept(t, r, b, "a", textSame, "gone")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unit(1), unit(2)})
	require.NoError(t, err)
	require.Equal(t, 2, n)

	edited, err := r.UpsertConceptIf(ctx, concept(b.ID, "a", "a-edited"), actorAgent, WriteOptions{
		ExpectedVersion: 1, Chunks: []ChunkInput{{Ord: 0, Heading: "a", Text: textSame}, {Ord: 1, Heading: "a", Text: "new"}}})
	require.NoError(t, err)
	assert.Equal(t, 2, edited.Version)
	rd, err := r.readConcept(ctx, "kb/a")
	require.NoError(t, err)
	require.Len(t, rd.chunks, 2)
	byText := map[string]storedChunk{}
	for _, c := range rd.chunks {
		byText[c.text] = c
	}
	assert.Equal(t, unit(1), byText[textSame].vector)
	assert.Equal(t, "m", byText[textSame].model)
	assert.False(t, byText[textSame].pending)
	assert.Nil(t, byText[modelNew].vector)
	assert.True(t, byText[modelNew].pending)
	pending := r.mustPendingOf(t, res.ID, "m")
	require.Len(t, pending, 1)
	assert.Equal(t, 1, pending[0].Ord)
	assert.Equal(t, 2, pending[0].Version, "the chunk was cut from version 2")
}

// A write of 1,000 chunk rows against the planner's budget: one request.
func TestAWriteCarriesAThousandChunks(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	in := make([]ChunkInput, 1000)
	for i := range in {
		in[i] = ChunkInput{Ord: i, Heading: "big", Text: fmt.Sprintf("big-%d", i)}
	}
	started := time.Now()
	_, err := r.UpsertConceptIf(ctx, concept(b.ID, "big", "big"), "writer", WriteOptions{Chunks: in})
	require.NoError(t, err)
	t.Logf("1,000 chunk rows in one request: %v", time.Since(started))
	assert.Equal(t, int64(1000), countNodes(ctx, t, r, helixdb.LabelChunk))
	n, err := r.SetChunkEmbeddings(ctx, mustID(ctx, t, r, "kb/big"), 1, "m", ordsOf(1000), unitsOf(1000))
	require.NoError(t, err)
	assert.Equal(t, 1000, n, "five requests of 200")
}

func mustID(ctx context.Context, t *testing.T, r *Repo, key string) int64 {
	t.Helper()
	return nodeRow(ctx, r, key).ID()
}

func ordsOf(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func unitsOf(n int) [][]float32 {
	out := make([][]float32, n)
	for i := range out {
		out[i] = unit(i % VectorDim)
	}
	return out
}

// The wire shape of a native Count, pinned.
func TestCountAnswersANumber(t *testing.T) {
	r := newRepo(t)
	seedBundle(t, r, "kb")
	seedBundle(t, r, slugOther)
	q := helix.ReadQuery("count")
	q.VarAs("n", helix.G().NWithLabel(helixdb.LabelBundle).Count())
	var out map[string]json.RawMessage
	require.NoError(t, r.read(t.Context(), q.Returning("n"), &out))
	assert.Regexp(t, `^-?[0-9]+(\.[0-9]+)?$|^\[-?[0-9]+(\.[0-9]+)?\]$`, string(out["n"]), "a count is a number on the wire, bare or alone in a list")
	n, err := countOf(out["n"])
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)
}

// fingerprint is a chunk's hash as the listing makes it: the heading, a NUL,
// the text.
func fingerprint(heading, text string) string {
	sum := sha256.Sum256([]byte(heading + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

// The chunks of one concept: in ordinal order, after a bound, each with the
// size and the hash of its text and the state of its vector — pending by the
// exact rule — and never the text nor the vector.
func TestListChunksOf(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res := putConcept(t, r, b, "a", "first", "second", "third")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{1}, [][]float32{unit(1)})
	require.NoError(t, err)
	require.Equal(t, 1, n)

	chunks, err := r.ListChunksOf(ctx, res.ID, -1, 0, "m")
	require.NoError(t, err)
	assert.Equal(t, []ChunkSummary{
		{Ord: 0, Heading: "a", Size: 5, Hash: fingerprint("a", "first"), Pending: true},
		{Ord: 1, Heading: "a", Size: 6, Hash: fingerprint("a", "second"), EmbeddingModel: "m"},
		{Ord: 2, Heading: "a", Size: 5, Hash: fingerprint("a", "third"), Pending: true},
	}, chunks)

	// With no model named every vector is as good as any other's: only a
	// missing one is pending.
	chunks, err = r.ListChunksOf(ctx, res.ID, -1, 0, "")
	require.NoError(t, err)
	assert.Equal(t, []bool{true, false, true}, []bool{chunks[0].Pending, chunks[1].Pending, chunks[2].Pending})

	// A bound and a limit cut the page; the pending rule holds inside it.
	chunks, err = r.ListChunksOf(ctx, res.ID, 0, 1, "m")
	require.NoError(t, err)
	assert.Equal(t, []int{1}, []int{chunks[0].Ord})
	assert.False(t, chunks[0].Pending)
	chunks, err = r.ListChunksOf(ctx, res.ID, 0, 0, "m")
	require.NoError(t, err)
	assert.Equal(t, []int{1, 2}, []int{chunks[0].Ord, chunks[1].Ord})

	chunks, err = r.ListChunksOf(ctx, goneID, -1, 0, "m")
	require.NoError(t, err)
	assert.Empty(t, chunks, "a concept that is not there has none")
}

// pendingPaths is the concept's path of each listed chunk, in the listing's order.
func pendingPaths(list []PendingChunk) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].Path
	}
	return out
}
