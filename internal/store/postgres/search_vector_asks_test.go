package postgres

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// manyChunks stores n concepts of one chunk whose texts are words drawn apart by their index, so no two vectors
// are near-identical, every chunk with one vector of the fake's, and answers the query's vector.
func manyChunks(t *testing.T, s *Store, n int) ([]float32, string) {
	t.Helper()
	ctx := t.Context()
	kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	fake := embedtest.NewFake(s.dim)
	texts := make([]string, n)
	for i := range texts {
		texts[i] = fmt.Sprintf("note %03d %03d %03d %03d %03d %03d %03d %03d %03d %03d %03d %03d", i,
			(i*7+1)%311, (i*7+2)%311, (i*7+3)%311, (i*7+4)%311, (i*7+5)%311, (i*7+6)%311, (i*7+7)%311, (i*7+8)%311,
			(i*7+9)%311, (i*7+10)%311, (i*7+11)%311)
	}
	vecs, err := fake.Embed(ctx, texts, embed.Document)
	require.NoError(t, err)
	for i, text := range texts {
		c, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: kb.ID, Path: fmt.Sprintf("notes/%04d", i), Type: "Note",
			Status: okf.StatusStable, Frontmatter: json.RawMessage(`{"type":"Note"}`), Content: "---\ntype: Note\n---\nbody\n",
			ContentHash: hex.EncodeToString(func() []byte { sum := sha256.Sum256([]byte(text)); return sum[:] }())}, kb, "ann",
			store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Text: text}}})
		require.NoError(t, err)
		m, err := s.SetChunkEmbeddings(ctx, c.ID, c.Version, "fake", []int{0}, [][]float32{vecs[i]})
		require.NoError(t, err)
		require.Equal(t, 1, m)
	}
	qv, err := fake.Embed(ctx, []string{"note 003 017"}, embed.Query)
	require.NoError(t, err)
	return qv[0], kb.ID
}

// The common case — the index answers the limit — over two thousand chunks: three hundred asks answer their limit
// every time. The test server is its own, and the figures it logs (p50 and p95 of an ask) are read by a person:
// no timing is asserted, since a slow machine can break one.
func TestVectorSearchAsksOverTwoThousandChunks(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	qv, bundle := manyChunks(t, s, 2000)
	_, err := db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles`)
	require.NoError(t, err)
	f := &store.Filter{EmbeddingModel: "fake", BundleID: bundle}
	for _, limit := range []int{20, 100} {
		times := make([]time.Duration, 0, 300)
		for range 300 {
			start := time.Now()
			hits, err := s.SearchVector(ctx, qv, f, limit)
			require.NoError(t, err)
			times = append(times, time.Since(start))
			require.Len(t, hits, limit, "limit %d: the index answers it in full", limit)
		}
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		t.Logf("limit %d: 300 asks p50 %v p95 %v", limit, times[150], times[285])
	}
}
