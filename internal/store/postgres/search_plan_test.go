package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// explain is the plan the database gives the statement, a line a row.
func explain(ctx context.Context, q querier, statement *stmt) (string, error) {
	rows, err := q.QueryContext(ctx, `EXPLAIN (ANALYZE) `+statement.sql, statement.args...)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), rows.Err()
}

// chunksWithVectors writes concepts of three chunks each, every chunk with one vector of the store's width, made by
// one model, and answers that vector: each is the nearest to it.
func chunksWithVectors(t *testing.T, s *Store, concepts int) []float32 {
	t.Helper()
	ctx := t.Context()
	kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	unit := make([]float32, s.dim)
	unit[0] = 1
	const content = "---\ntype: Note\n---\nbody\n"
	sum := sha256.Sum256([]byte(content))
	for i := range concepts {
		c, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: kb.ID, Path: fmt.Sprintf("note-%02d", i), Type: "Note",
			Status: okf.StatusStable, Content: content, ContentHash: hex.EncodeToString(sum[:])}, kb, "ann",
			store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Text: "one"}, {Ord: 1, Text: "two"}, {Ord: 2, Text: "three"}}})
		require.NoError(t, err)
		n, err := s.SetChunkEmbeddings(ctx, c.ID, c.Version, "m", []int{0, 1, 2}, [][]float32{unit, unit, unit})
		require.NoError(t, err)
		require.Equal(t, 3, n, "each chunk took its vector")
	}
	return unit
}

// With a sequential scan refused, the statement of the vector search walks its index: the expression it orders by
// is the one the index is over, and its WHERE repeats the index's predicate. Were either another expression, the
// index would not serve the order, and the plan would be a sort. The three settings of the search's transaction are
// the ones the document names, inside that transaction and not after it.
func TestTheVectorSearchWalksItsIndexUnderItsSettings(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	unit := chunksWithVectors(t, s, 12)

	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	require.NoError(t, setVectorSettings(ctx, tx))
	for setting, want := range map[string]string{
		"hnsw.ef_search":       "100",
		"hnsw.iterative_scan":  "strict_order",
		"hnsw.max_scan_tuples": "20000",
	} {
		var got string
		require.NoError(t, tx.QueryRowContext(ctx, `SELECT current_setting($1)`, setting).Scan(&got))
		require.Equal(t, want, got, setting)
	}
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`)
	require.NoError(t, err)
	plan, err := explain(ctx, tx, s.vectorStatement(unit, &store.Filter{EmbeddingModel: "m"}, nil, 10))
	require.NoError(t, err)
	require.Contains(t, plan, "Index Scan using "+vectorIndex+" on chunks k")
	require.NotContains(t, plan, "Sort", "the order is the index's")
	require.NoError(t, tx.Rollback())

	var after string
	require.NoError(t, conn.QueryRowContext(ctx, `SHOW hnsw.ef_search`).Scan(&after))
	require.NotEqual(t, "100", after, "the settings hold for the transaction's statements alone")
}
