package postgres

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pgvector/pgvector-go"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// manyChunks stores n concepts of one chunk whose texts are words drawn apart by their index, so no two vectors
// are near-identical, every chunk with one vector of the fake's, and answers the query's vector.
func manyChunks(t *testing.T, s *Store, n int) (query []float32, bundle string) {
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
		slices.Sort(times)
		t.Logf("limit %d: 300 asks p50 %v p95 %v", limit, times[150], times[285])
	}
}

// The filters of a short answer by the filter over the chunks of filteredChunks: the bundle alone, which selects
// nothing, and a type, a tag and a where that keep one of every fifty.
func shortAnswerFilters(bundle string) map[string]*store.Filter {
	return map[string]*store.Filter{
		"bundle": {EmbeddingModel: "fake", BundleID: bundle},
		"type":   {EmbeddingModel: "fake", BundleID: bundle, Type: "Rare"},
		"tag":    {EmbeddingModel: "fake", BundleID: bundle, Tags: []string{"few"}},
		"where":  {EmbeddingModel: "fake", BundleID: bundle, Where: map[string]string{"tier": "x"}},
	}
}

// directChunks stores n concepts of one chunk, with the fake's vectors, by a direct insert in batches — behind no
// vector index, which the insert would build row by row — as a store's write never would: for the measure of a
// large base alone. Of every fifty, one is of the type Rare and one carries the frontmatter key tier = x. It
// answers the query's vector and the bundle's id.
func directChunks(tb testing.TB, s *Store, db *sql.DB, n, batch int) (query []float32, bundle string) {
	tb.Helper()
	ctx := tb.Context()
	kb, err := s.UpsertBundle(ctx, "big", "big", "", "0.3", json.RawMessage(`{}`))
	require.NoError(tb, err)
	_, err = db.ExecContext(ctx, `DROP INDEX IF EXISTS `+vectorIndex)
	require.NoError(tb, err)
	fake := embedtest.NewFake(s.dim)
	for start := 0; start < n; start += batch {
		m := min(batch, n-start)
		texts := make([]string, m)
		for i := range texts {
			g := start + i
			texts[i] = fmt.Sprintf("note %06d %04d %04d %04d %04d %04d", g, (g*7+1)%1009, (g*7+2)%1009, (g*7+3)%1009, (g*7+4)%1009, (g*7+5)%1009)
		}
		vecs, err := fake.Embed(ctx, texts, embed.Document)
		require.NoError(tb, err)
		ids := directConcepts(tb, db, kb.ID, start, m)
		var text strings.Builder
		args := make([]any, 0, 3*m)
		text.WriteString(`INSERT INTO chunks (concept_id, ord, text, embedding, embedding_model, pending, data) VALUES `)
		for i, id := range ids {
			if i > 0 {
				text.WriteByte(',')
			}
			fmt.Fprintf(&text, `($%d, 0, $%d, $%d::vector, 'fake', false, '{}')`, len(args)+1, len(args)+2, len(args)+3)
			args = append(args, id, texts[i], pgvector.NewVector(vecs[i]).String())
		}
		_, err = db.ExecContext(ctx, text.String(), args...)
		require.NoError(tb, err)
	}
	qv, err := fake.Embed(ctx, []string{"note 000000 0001 0002 0003"}, embed.Query)
	require.NoError(tb, err)
	return qv[0], kb.ID
}

// directConcepts inserts m concepts of the large base, the first numbered start, and answers their ids in order.
func directConcepts(tb testing.TB, db *sql.DB, bundle string, start, m int) []int64 {
	tb.Helper()
	rows, err := db.QueryContext(tb.Context(), `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data,
			created_at, updated_at)
			SELECT $1, 'notes/'||g, 'big/notes/'||g, CASE WHEN g % 50 = 0 THEN 'Rare' ELSE 'Note' END, 'stable', 1, 'h',
			CASE WHEN g % 50 = 2 THEN '{"type":"Note","frontmatter":"{\"type\":\"Note\",\"tier\":\"x\"}"}' ELSE '{"type":"Note"}' END::jsonb,
			now(), now() FROM generate_series($2::bigint, $3::bigint) g RETURNING id`, bundle, start, start+m-1)
	require.NoError(tb, err)
	defer func() { _ = rows.Close() }()
	ids := make([]int64, 0, m)
	for rows.Next() {
		var id int64
		require.NoError(tb, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(tb, rows.Err())
	return ids
}
