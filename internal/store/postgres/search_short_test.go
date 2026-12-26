package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// nearIdenticalChunks stores n concepts of one chunk whose texts differ by one token, so their vectors of the fake's
// are near-identical, and answers the query's vector and the bundle's id.
func nearIdenticalChunks(t *testing.T, s *Store, n int) (query []float32, bundle string) {
	t.Helper()
	ctx := t.Context()
	kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	fake := embedtest.NewFake(s.dim)
	texts := make([]string, n)
	for i := range texts {
		texts[i] = fmt.Sprintf("note %03d\nДеплой идёт через ansible, заметка %03d.\n", i, i)
	}
	vecs, err := fake.Embed(ctx, texts, embed.Document)
	require.NoError(t, err)
	for i, text := range texts {
		c, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: kb.ID, Path: fmt.Sprintf("notes/%03d", i), Type: "Note",
			Status: okf.StatusStable, Frontmatter: json.RawMessage(`{"type":"Note"}`), Content: "---\ntype: Note\n---\nbody\n",
			ContentHash: hex.EncodeToString(func() []byte { sum := sha256.Sum256([]byte(text)); return sum[:] }())}, kb, "ann",
			store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Text: text}}})
		require.NoError(t, err)
		m, err := s.SetChunkEmbeddings(ctx, c.ID, c.Version, "fake", []int{0}, [][]float32{vecs[i]})
		require.NoError(t, err)
		require.Equal(t, 1, m)
	}
	qv, err := fake.Embed(ctx, []string{"деплой ansible"}, embed.Query)
	require.NoError(t, err)
	return qv[0], kb.ID
}

// The mechanism of a short answer: the index's graph over near-identical points is not whole from its entry point.
// With the sequential scan refused — the index scan the planner takes on an installation whose statistics favour
// it — the statement of the vector search answers fewer rows than stand, where two hundred are asked: 33 to 36 of
// sixty over the indexes made again, whatever the width of its candidate list (2026-12-17: ef_search 40, 100, 200
// and 400, the iterative scan strict, relaxed and off, answer the same). The exact statement, the index unable to
// serve its order, reads and sorts the chunks the filter keeps and answers all of them.
func TestTheIndexScanAnswersShortOverNearIdenticalVectors(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	qv, bundle := nearIdenticalChunks(t, s, 60)
	f := &store.Filter{EmbeddingModel: "fake", BundleID: bundle}

	for range 20 {
		require.NoError(t, s.buildVectorIndex(ctx))
		conn, err := db.Conn(ctx)
		require.NoError(t, err)
		tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		require.NoError(t, err)
		require.NoError(t, setVectorSettings(ctx, tx))
		_, err = tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`)
		require.NoError(t, err)

		plan, err := explain(ctx, tx, s.vectorStatement(qv, f, nil, 200))
		require.NoError(t, err)
		require.Contains(t, plan, "Index Scan using "+vectorIndex+" on chunks k")
		hits, err := s.vectorStatement(qv, f, nil, 200).hits(ctx, tx, "probe")
		require.NoError(t, err)
		require.Less(t, len(hits), 60, "the index's graph does not reach every chunk")

		exact, err := explain(ctx, tx, s.vectorExactStatement(qv, f, nil, 200))
		require.NoError(t, err)
		require.NotContains(t, exact, vectorIndex+" on", "the index serves no order to the exact statement")
		require.Contains(t, exact, "Sort")
		complete, err := s.vectorExactStatement(qv, f, nil, 200).hits(ctx, tx, "probe")
		require.NoError(t, err)
		require.Len(t, complete, 60)
		t.Logf("an index made again: the index's scan answered %d of sixty, the exact statement %d", len(hits), len(complete))
		require.NoError(t, tx.Rollback())
		require.NoError(t, conn.Close())
	}
}

// The store completes a short answer: sixty near-identical chunks, fifty asked, answer fifty every time over
// indexes made again, with the index scan the plan the sessions take — in three statements each: the index,
// the count that says sixty and the exact statement. The database refuses the sequential scan for its sessions to
// come, and the pool keeps none open, so every statement of the store runs under that refusal.
func TestTheVectorSearchCompletesAShortAnswer(t *testing.T) {
	s, db, seen := openedCounted(t)
	ctx := t.Context()
	var name string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name))
	quoted := pgx.Identifier{name}.Sanitize()
	// enable_seqscan is set for the test's database alone; on an adopted server (DATABASE_URL) the role may not be
	// allowed to, and the refusal is said while the test skips — counted, never a pass.
	if _, err := db.ExecContext(ctx, `ALTER DATABASE `+quoted+` SET enable_seqscan = off`); err != nil {
		if e, ok := errors.AsType[*Error](mapErr(err)); ok && e.SQLState == insufficientPrivilege {
			t.Skipf("the role may not set enable_seqscan on an adopted server: %s", e.SQLState)
		}
		require.NoError(t, err)
	}
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), `ALTER DATABASE `+quoted+` RESET enable_seqscan`) })
	db.SetMaxIdleConns(0)

	qv, bundle := nearIdenticalChunks(t, s, 60)
	f := &store.Filter{EmbeddingModel: "fake", BundleID: bundle}
	for range 20 {
		require.NoError(t, s.buildVectorIndex(ctx))
		hits, err := s.SearchVector(ctx, qv, f, 50)
		require.NoError(t, err)
		require.Len(t, hits, 50, "fifty asked of sixty are answered, however short the index's scan is")
	}
	require.Equal(t, [3]int64{20, 20, 20}, seen.read(), "each search: the index statement, the count and the exact statement")

	// What the count said in each, asked once more outside the searches: sixty stand, more than the index answers.
	kept, err := s.vectorCountStatement(f, nil).count(ctx, s.db)
	require.NoError(t, err)
	require.Equal(t, int64(60), kept, "the count says sixty: more stand than the index answered")

	// The plan a session takes for the index statement is the index scan: without it the test would pass with no
	// completion.
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, setVectorSettings(ctx, tx))
	short, err := s.vectorStatement(qv, f, nil, 50).hits(ctx, tx, "probe")
	require.NoError(t, err)
	require.Less(t, len(short), 50, "the index answers fewer than fifty under the plan the sessions take")
	t.Logf("the index statement answered %d of sixty where fifty were asked; the count said sixty", len(short))
	plan, err := explain(ctx, tx, s.vectorStatement(qv, f, nil, 50))
	require.NoError(t, err)
	require.Contains(t, plan, "Index Scan using "+vectorIndex+" on chunks k")
}
