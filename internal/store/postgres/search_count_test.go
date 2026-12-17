package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// What names a statement of the vector search in its text: the index's order is of the column cast to the width,
// the exact statement's of the column as it stands, and the count begins as no hit does.
const (
	indexText = ` ORDER BY (k.embedding::vector(`
	exactText = ` ORDER BY (k.embedding <=> $`
	countText = `SELECT count(*) FROM chunks k`
)

// statements counts the statements of the vector search that cross the store's pool, by their text. A driver of the
// test's own wraps the pool's: every query of a connection — a transaction's queries included, since the database's
// own layer sends them through the connection that began it — is counted before it runs. The store holds no hook
// for it, and no server setting is needed: the count is the same on a server the tests start and on one adopted.
type statements struct{ index, count, exact atomic.Int64 }

func (st *statements) add(query string) {
	switch {
	case strings.HasPrefix(query, countText):
		st.count.Add(1)
	case strings.Contains(query, exactText):
		st.exact.Add(1)
	case strings.Contains(query, indexText):
		st.index.Add(1)
	}
}

// read is the three counts: the index's, the count's and the exact's.
func (st *statements) read() [3]int64 {
	return [3]int64{st.index.Load(), st.count.Load(), st.exact.Load()}
}

// openedCounted is opened, with every statement of the vector search counted.
func openedCounted(t *testing.T) (*Store, *sql.DB, *statements) {
	t.Helper()
	seen := &statements{}
	db := sql.OpenDB(&countedConnector{url: testdb.NewPG(t).URL, seen: seen})
	t.Cleanup(func() { _ = db.Close() })
	s, _ := openOn(t, db)
	return s, db, seen
}

// countedConnector opens the pool's connections, each wrapped to count.
type countedConnector struct {
	url  string
	seen *statements
}

func (c *countedConnector) Connect(context.Context) (sqldriver.Conn, error) {
	conn, err := (&stdlib.Driver{}).Open(c.url)
	if err != nil {
		return nil, err
	}
	return &countedConn{Conn: conn, seen: c.seen}, nil
}
func (c *countedConnector) Driver() sqldriver.Driver { return &stdlib.Driver{} }

// countedConn is a connection of the pool's that counts a query before the pool's connection runs it. The
// values of the parameters are still the pool's own to check — a vector of the store's travels as pgx takes it —
// and a transaction begins as it was asked, read-only or not.
type countedConn struct {
	sqldriver.Conn
	seen *statements
}

func (c *countedConn) QueryContext(ctx context.Context, query string, args []sqldriver.NamedValue) (sqldriver.Rows, error) {
	c.seen.add(query)
	return c.Conn.(sqldriver.QueryerContext).QueryContext(ctx, query, args)
}

// ExecContext is the pool's own, unprepared: a statement of several commands — a migration — is sent as it
// stands, as the pool's connection sends it.
func (c *countedConn) ExecContext(ctx context.Context, query string, args []sqldriver.NamedValue) (sqldriver.Result, error) {
	return c.Conn.(sqldriver.ExecerContext).ExecContext(ctx, query, args)
}
func (c *countedConn) CheckNamedValue(value *sqldriver.NamedValue) error {
	return c.Conn.(sqldriver.NamedValueChecker).CheckNamedValue(value)
}
func (c *countedConn) BeginTx(ctx context.Context, opts sqldriver.TxOptions) (sqldriver.Tx, error) {
	return c.Conn.(sqldriver.ConnBeginTx).BeginTx(ctx, opts)
}

// filteredChunks stores n concepts of one chunk whose texts are words drawn apart by their index, so no two vectors
// are near-identical, every chunk with one vector of the fake's. Of every fifty, one is of the type Rare, one
// carries the tag few and one the frontmatter key tier = x; the rest are Notes. It answers the query's vector and
// the bundle's id.
func filteredChunks(tb testing.TB, s *Store, n int) (query []float32, bundle string) {
	tb.Helper()
	ctx := tb.Context()
	kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(tb, err)
	fake := embedtest.NewFake(s.dim)
	texts := make([]string, n)
	for i := range texts {
		texts[i] = fmt.Sprintf("note %04d %03d %03d %03d %03d %03d %03d %03d %03d %03d %03d %03d", i,
			(i*7+1)%311, (i*7+2)%311, (i*7+3)%311, (i*7+4)%311, (i*7+5)%311, (i*7+6)%311, (i*7+7)%311, (i*7+8)%311,
			(i*7+9)%311, (i*7+10)%311, (i*7+11)%311)
	}
	vecs, err := fake.Embed(ctx, texts, embed.Document)
	require.NoError(tb, err)
	for i, text := range texts {
		c := &store.Concept{BundleID: kb.ID, Path: fmt.Sprintf("notes/%04d", i), Type: "Note",
			Status: okf.StatusStable, Frontmatter: json.RawMessage(`{"type":"Note"}`), Content: "---\ntype: Note\n---\nbody\n",
			ContentHash: hex.EncodeToString(func() []byte { sum := sha256.Sum256([]byte(text)); return sum[:] }())}
		switch i % 50 {
		case 0:
			c.Type = "Rare"
		case 1:
			c.Tags = []string{"few"}
		case 2:
			c.Frontmatter = json.RawMessage(`{"type":"Note","tier":"x"}`)
		}
		res, err := s.UpsertConceptIn(ctx, c, kb, "ann",
			store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Text: text}}})
		require.NoError(tb, err)
		m, err := s.SetChunkEmbeddings(ctx, res.ID, res.Version, "fake", []int{0}, [][]float32{vecs[i]})
		require.NoError(tb, err)
		require.Equal(tb, 1, m)
	}
	qv, err := fake.Embed(ctx, []string{"note 003 017"}, embed.Query)
	require.NoError(tb, err)
	return qv[0], kb.ID
}

// A filter that keeps fewer chunks than the limit is answered in full by the index alone: the answer is short and
// complete, the count says so, and the exact statement does not run. Of two hundred concepts a type, a tag and a
// where keep four each, where a hundred are asked: each is answered in one index scan and one count. A full answer
// is the index statement alone.
func TestAShortAnswerByTheFilterIsCompleteWithOneCount(t *testing.T) {
	s, _, seen := openedCounted(t)
	ctx := t.Context()
	qv, bundle := filteredChunks(t, s, 200)
	_, err := s.db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles, tags, concept_tags`)
	require.NoError(t, err)
	for name, f := range shortAnswerFilters(bundle) {
		if name == "bundle" {
			continue
		}
		hits, err := s.SearchVector(ctx, qv, f, 100)
		require.NoError(t, err)
		require.Len(t, hits, 4, "%s: the filter keeps four and four are answered", name)
	}
	require.Equal(t, [3]int64{3, 3, 0}, seen.read(), "each search: the index and the count, never the exact statement")
	hits, err := s.SearchVector(ctx, qv, &store.Filter{EmbeddingModel: "fake", BundleID: bundle}, 100)
	require.NoError(t, err)
	require.Len(t, hits, 100, "a full answer")
	require.Equal(t, [3]int64{4, 3, 0}, seen.read(), "a full answer is the index statement alone")
	// What the three counts said, asked once more outside the searches.
	for name, f := range map[string]*store.Filter{
		"type":  {EmbeddingModel: "fake", BundleID: bundle, Type: "Rare"},
		"tag":   {EmbeddingModel: "fake", BundleID: bundle, Tags: []string{"few"}},
		"where": {EmbeddingModel: "fake", BundleID: bundle, Where: map[string]string{"tier": "x"}},
	} {
		kept, err := s.vectorCountStatement(f, nil).count(ctx, s.db)
		require.NoError(t, err)
		require.Equal(t, int64(4), kept, name)
	}
}

// count runs the statement of the count and answers how many chunks the filter keeps.
func (st *stmt) count(ctx context.Context, q querier) (int64, error) {
	var kept int64
	err := q.QueryRowContext(ctx, st.sql, st.args...).Scan(&kept)
	return kept, err
}

// timed runs what is given n times and answers its p50 and its p95. The figures are read by a person — from the
// benchmarks of a short answer's statements and from the test's log; no timing is asserted, since a slow machine
// can break one.
func timed(tb testing.TB, n int, what func()) (p50, p95 time.Duration) {
	tb.Helper()
	times := make([]time.Duration, 0, n)
	for range n {
		start := time.Now()
		what()
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	return times[n/2], times[n*95/100]
}

// extraChunk stores one concept of one chunk by a direct insert — outside every write path, as a store's write would
// not make it: a chunk waiting for its vector, or one whose vector is of another width. The concept is of the type
// given, and its key is the bundle's slug and its path.
func extraChunk(t *testing.T, db *sql.DB, bundle, slug, path, typ string, vector []float32, model string, pending bool) {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRowContext(t.Context(), `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash,
		data, created_at, updated_at) VALUES ($1, $2, $3, $4, 'stable', 1, 'h', '{"type":"Note"}', now(), now()) RETURNING id`,
		bundle, path, slug+"/"+path, typ).Scan(&id))
	var v, m any
	if vector != nil {
		v = pgvector.NewVector(vector).String()
	}
	if model != "" {
		m = model
	}
	_, err := db.ExecContext(t.Context(), `INSERT INTO chunks (concept_id, ord, text, embedding, embedding_model, pending, data)
		VALUES ($1, 0, 'note', $2::vector, $3::text, $4, '{}')`, id, v, m, pending)
	require.NoError(t, err)
}

// What the count reads, pinned: plain columns alone. A chunk waiting for its vector is not counted — no search ranks
// it — so an answer the filter keeps short stays one index scan and one count. A chunk of another width is counted,
// its width not being read: the count says one more than were answered, and the exact statement, which keeps the
// whole predicate, runs once and answers without it. A full answer stays one statement. The completable case stays
// three (TestTheVectorSearchCompletesAShortAnswer).
func TestWhatTheCountReads(t *testing.T) {
	s, db, seen := openedCounted(t)
	ctx := t.Context()
	qv, bundle := filteredChunks(t, s, 200)
	f := &store.Filter{EmbeddingModel: "fake", BundleID: bundle, Type: "Rare"}
	extraChunk(t, db, bundle, "kb", "notes/waiting", "Rare", nil, "", true)
	hits, err := s.SearchVector(ctx, qv, f, 100)
	require.NoError(t, err)
	require.Len(t, hits, 4, "four are ranked and four are answered")
	require.Equal(t, [3]int64{1, 1, 0}, seen.read(), "the index and the count: nothing more runs")
	kept, err := s.vectorCountStatement(f, nil).count(ctx, s.db)
	require.NoError(t, err)
	require.Equal(t, int64(4), kept, "a chunk with no vector is not counted")

	extraChunk(t, db, bundle, "kb", "notes/other-width", "Rare", []float32{1, 0, 0}, "fake", false)
	hits, err = s.SearchVector(ctx, qv, f, 100)
	require.NoError(t, err)
	require.Len(t, hits, 4, "the exact statement answers without the chunk of another width")
	for _, h := range hits {
		require.NotEqual(t, "notes/other-width", h.Path)
	}
	require.Equal(t, [3]int64{2, 3, 1}, seen.read(), "the index, the count and the exact statement; the third count is the test's own, of the block before")
	kept, err = s.vectorCountStatement(f, nil).count(ctx, s.db)
	require.NoError(t, err)
	require.Equal(t, int64(5), kept, "a chunk of another width is counted: its width is not read")

	hits, err = s.SearchVector(ctx, qv, &store.Filter{EmbeddingModel: "fake", BundleID: bundle}, 100)
	require.NoError(t, err)
	require.Len(t, hits, 100, "a full answer")
	require.Equal(t, [3]int64{3, 4, 1}, seen.read(), "a full answer is the index statement alone: the counts but two are the test's own")
}
