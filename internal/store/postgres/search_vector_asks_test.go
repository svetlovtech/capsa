package postgres

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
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

// A short answer by the filter, timed over two thousand chunks: the index statement, the count and the exact
// statement, each alone in the search's transaction, under four filters — the bundle alone, which selects nothing,
// and a type, a tag and a where that keep forty each — and the whole search through the store. The figures are
// logged and asserted by none: a slow machine can break a timing. The ones read stand in the comment of
// searchVectors and in docs/postgresql.md, with their day.
func TestAShortAnswerByTheFilterTimed(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	qv, bundle := filteredChunks(t, s, 2000)
	_, err := db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles, tags, concept_tags`)
	require.NoError(t, err)
	filters := shortAnswerFilters(bundle)
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, setVectorSettings(ctx, tx))
	for _, name := range slices.Sorted(maps.Keys(filters)) {
		f := filters[name]
		kept, err := s.vectorCountStatement(f, nil).count(ctx, tx)
		require.NoError(t, err)
		answered := map[string]int{}
		i50, i95 := timed(t, 200, func() {
			hits, err := s.vectorStatement(qv, f, nil, 100).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["index"] = len(hits)
		})
		c50, c95 := timed(t, 200, func() {
			_, err := s.vectorCountStatement(f, nil).count(ctx, tx)
			require.NoError(t, err)
		})
		e50, e95 := timed(t, 200, func() {
			hits, err := s.vectorExactStatement(qv, f, nil, 100).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["exact"] = len(hits)
		})
		t.Logf("%s: the filter keeps %d; the index answers %d, p50 %v p95 %v; the count p50 %v p95 %v; the exact answers %d, p50 %v p95 %v",
			name, kept, answered["index"], i50, i95, c50, c95, answered["exact"], e50, e95)
		for _, statement := range []struct {
			name string
			q    *stmt
		}{
			{"count", s.vectorCountStatement(f, nil)},
			{"exact", s.vectorExactStatement(qv, f, nil, 100)},
		} {
			plan, err := explain(ctx, tx, statement.q)
			require.NoError(t, err)
			t.Logf("the %s statement's plan, %s:\n%s", statement.name, name, plan)
		}
	}
	require.NoError(t, tx.Rollback())
	for _, name := range slices.Sorted(maps.Keys(filters)) {
		answered := 0
		s50, s95 := timed(t, 300, func() {
			hits, err := s.SearchVector(ctx, qv, filters[name], 100)
			require.NoError(t, err)
			answered = len(hits)
		})
		t.Logf("%s: through the store %d hits, p50 %v p95 %v", name, answered, s50, s95)
	}
}

// directChunks stores n concepts of one chunk, with the fake's vectors, by a direct insert in batches — behind no
// vector index, which the insert would build row by row — as a store's write never would: for the measure of a
// large base alone. Of every fifty, one is of the type Rare and one carries the frontmatter key tier = x. It
// answers the query's vector and the bundle's id.
func directChunks(t *testing.T, s *Store, db *sql.DB, n, batch int) (query []float32, bundle string) {
	t.Helper()
	ctx := t.Context()
	kb, err := s.UpsertBundle(ctx, "big", "big", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DROP INDEX IF EXISTS `+vectorIndex)
	require.NoError(t, err)
	fake := embedtest.NewFake(s.dim)
	for start := 0; start < n; start += batch {
		m := min(batch, n-start)
		texts := make([]string, m)
		for i := range texts {
			g := start + i
			texts[i] = fmt.Sprintf("note %06d %04d %04d %04d %04d %04d", g, (g*7+1)%1009, (g*7+2)%1009, (g*7+3)%1009, (g*7+4)%1009, (g*7+5)%1009)
		}
		vecs, err := fake.Embed(ctx, texts, embed.Document)
		require.NoError(t, err)
		ids := directConcepts(t, db, kb.ID, start, m)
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
		require.NoError(t, err)
	}
	qv, err := fake.Embed(ctx, []string{"note 000000 0001 0002 0003"}, embed.Query)
	require.NoError(t, err)
	return qv[0], kb.ID
}

// directConcepts inserts m concepts of the large base, the first numbered start, and answers their ids in order.
func directConcepts(t *testing.T, db *sql.DB, bundle string, start, m int) []int64 {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data,
			created_at, updated_at)
			SELECT $1, 'notes/'||g, 'big/notes/'||g, CASE WHEN g % 50 = 0 THEN 'Rare' ELSE 'Note' END, 'stable', 1, 'h',
			CASE WHEN g % 50 = 2 THEN '{"type":"Note","frontmatter":"{\"type\":\"Note\",\"tier\":\"x\"}"}' ELSE '{"type":"Note"}' END::jsonb,
			now(), now() FROM generate_series($2::bigint, $3::bigint) g RETURNING id`, bundle, start, start+m-1)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	ids := make([]int64, 0, m)
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	return ids
}

// The exact statement on the largest base a direct insert makes in a minute or two: fifty thousand chunks of the
// fake's vectors, behind no vector index. The count and the exact statement are timed under three filters — the
// bundle alone, a type and a where that keep a thousand each — and logged, with the plans' first line: a person
// reads whether a bound is wanted. Nothing is asserted but the counts.
func TestTheExactStatementOnALargeBase(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	qv, bundle := directChunks(t, s, db, 50000, 1000)
	_, err := db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles`)
	require.NoError(t, err)
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, setVectorSettings(ctx, tx))
	for _, name := range []string{"bundle", "type", "where"} {
		f := shortAnswerFilters(bundle)[name]
		kept, err := s.vectorCountStatement(f, nil).count(ctx, tx)
		require.NoError(t, err)
		c50, c95 := timed(t, 10, func() {
			_, err := s.vectorCountStatement(f, nil).count(ctx, tx)
			require.NoError(t, err)
		})
		answered := 0
		e50, e95 := timed(t, 10, func() {
			hits, err := s.vectorExactStatement(qv, f, nil, 100).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered = len(hits)
		})
		plan, err := explain(ctx, tx, s.vectorExactStatement(qv, f, nil, 100))
		require.NoError(t, err)
		t.Logf("%s: the filter keeps %d; the count p50 %v p95 %v; the exact statement answers %d, p50 %v p95 %v", name, kept, c50, c95, answered, e50, e95)
		t.Logf("the exact statement's plan, %s:\n%s", name, plan)
	}
}
