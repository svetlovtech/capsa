package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The fixtures of the near edges: concepts with vectors, and what asks which of them waits for the pass. A test
// seeds through the interface alone: the write gives a concept its chunks, the indexer's write gives them vectors.

const (
	// modelNear is the identity that made the vectors the near edges are made from.
	modelNear = "m"
	// modelSwitched is the identity a model switch makes the edges again under.
	modelSwitched = "m2"
	// nearCos is the cosine between a unit vector and the middle of it and the axis beside it.
	nearCos = 1 / math.Sqrt2
)

// axisVector is the unit vector of axis i, as wide as a stored vector.
func axisVector(i int) []float32 {
	v := make([]float32, store.VectorDim)
	v[i] = 1
	return v
}

// nearMiddle is the middle of the first two axes, made a unit vector: as far from either as the other.
func nearMiddle() []float32 {
	v := axisVector(0)
	v[0], v[1] = float32(nearCos), float32(nearCos)
	return v
}

// seedChunked stores a concept with one chunk per text through the write, as a test seeds one for the vectors,
// and gives its id. Its file is its path.
func seedChunked(t *testing.T, r store.Store, b *store.Bundle, path string, texts ...string) int64 {
	t.Helper()
	return seedChunkedAs(t, r, b, path, path, texts...).ID
}

// seedChunkedAs is seedChunked with the file given: a write of the same path and another file is a changed write,
// and the answer says whether it changed anything.
func seedChunkedAs(t *testing.T, r store.Store, b *store.Bundle, path, file string, texts ...string) store.UpsertConceptResult {
	t.Helper()
	return chunkedWrite(t, r, b, path, file, &store.WriteOptions{}, texts...)
}

// chunkedWrite is seedChunkedAs under the options of the write — an import's mark, for a prune.
func chunkedWrite(t *testing.T, r store.Store, b *store.Bundle, path, file string, o *store.WriteOptions, texts ...string) store.UpsertConceptResult {
	t.Helper()
	in := make([]store.ChunkInput, len(texts))
	for i, text := range texts {
		in[i] = store.ChunkInput{Ord: i, Heading: path, Text: text}
	}
	sum := sha256.Sum256([]byte(file))
	c := &store.Concept{BundleID: b.ID, Path: path, Type: typeNote, Status: okf.StatusStable, Title: path,
		Body: file, Content: file, ContentHash: hex.EncodeToString(sum[:])}
	o.Chunks = in
	res, err := r.UpsertConceptIn(t.Context(), c, b, "seeder", *o)
	require.NoError(t, err)
	return res
}

// seedVectors gives a concept's chunks the vectors the model made, one a chunk in their order. A concept changed
// since the version given takes none.
func seedVectorsOf(t *testing.T, r store.Store, id int64, version int, model string, vecs ...[]float32) {
	t.Helper()
	ords := make([]int, len(vecs))
	for i := range ords {
		ords[i] = i
	}
	n, err := r.SetChunkEmbeddings(t.Context(), id, version, model, ords, vecs)
	require.NoError(t, err)
	require.Equal(t, len(vecs), n)
}

// seedNearThree stores three concepts of one chunk — a and d at right angles, m between them — with the vectors
// the model made. The ids are a, m and d.
func seedNearThree(t *testing.T, r store.Store, b *store.Bundle) (a, m, d int64) {
	t.Helper()
	a, m, d = seedNearThreeAs(t, r, b, &store.WriteOptions{})
	return a, m, d
}

// seedNearThreeAs is seedNearThree under the options of the write — an import's mark, for a prune.
func seedNearThreeAs(t *testing.T, r store.Store, b *store.Bundle, o *store.WriteOptions) (a, m, d int64) {
	t.Helper()
	a = chunkedWrite(t, r, b, "a", "a", o, "a").ID
	m = chunkedWrite(t, r, b, "m", "m", o, "m").ID
	d = chunkedWrite(t, r, b, "d", "d", o, "d").ID
	for _, c := range []struct {
		id  int64
		vec []float32
	}{{a, axisVector(0)}, {m, nearMiddle()}, {d, axisVector(1)}} {
		seedVectorsOf(t, r, c.id, 1, modelNear, c.vec)
	}
	return a, m, d
}

// nearWaiting lists, in path order, the paths of the concepts — each by its path and its id — that wait for the
// pass under the model: their edges are not the model's made ones. The paths are a test's own names of them.
func nearWaiting(t *testing.T, r store.Store, model string, ids map[string]int64) []string {
	t.Helper()
	var waiting []string
	for path, id := range ids {
		_, pending, err := r.NearOf(t.Context(), id, model, 0)
		require.NoError(t, err)
		if pending {
			waiting = append(waiting, path)
		}
	}
	slices.Sort(waiting)
	return waiting
}

// nearPaths is the paths of the edges, in their order.
func nearPaths(edges []store.NearEdge) []string {
	paths := make([]string, 0, len(edges))
	for _, e := range edges {
		paths = append(paths, e.Path)
	}
	return paths
}
