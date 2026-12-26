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
	"time"

	"github.com/stretchr/testify/assert"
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

// chunksWithVectors writes concepts of three chunks each — a frontmatter of one key, as a write stores it — every
// chunk with one vector of the store's width, made by one model, and answers that vector: each is the nearest to it.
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
			Status: okf.StatusStable, Frontmatter: json.RawMessage(`{"type":"Note"}`), Content: content,
			ContentHash: hex.EncodeToString(sum[:])}, kb, "ann",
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
// index would not serve the order, and the plan would be a sort of every row. The second key — the path's — is
// sorted in step with the index's order and above the scan alone: an incremental sort, the distance its presorted
// key, so no row beyond a tie at the page's edge is read for it. The three settings of the search's transaction are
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
	defer func() { _ = tx.Rollback() }() // before any assertion can end the test with the transaction open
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
	require.Contains(t, plan, "Incremental Sort", "the second key is sorted in step with the index's order")
	require.Contains(t, plan, "Presorted Key: (((k.embedding)::vector(", "the index serves the order's first key")
	require.NotRegexp(t, `(?m)^\s*->\s+Sort\s+\(`, plan, "the order of equals is sorted in step with the index, never over every row")
	require.NoError(t, tx.Rollback())

	var after string
	require.NoError(t, conn.QueryRowContext(ctx, `SHOW hnsw.ef_search`).Scan(&after))
	require.NotEqual(t, "100", after, "the settings hold for the transaction's statements alone")
}

// explainJSON is the plan the database gives the statement, as one JSON text.
func explainJSON(ctx context.Context, q querier, statement *stmt) (string, error) {
	var plan string
	if err := q.QueryRowContext(ctx, `EXPLAIN (FORMAT JSON) `+statement.sql, statement.args...).Scan(&plan); err != nil {
		return "", err
	}
	return plan, nil
}

// With a sequential scan refused, the plans of the two searches carry the prefilter's newer conditions
// — the updated range, the frontmatter's and the tags' — and walk no table whole: the conditions ride
// on the indexes of the rows they compare — the chunks', the concepts' key, the tags' — and none of them
// is served by an index of its own. The frontmatter's condition parses each row's small JSON: the plan's
// shape stays. The plan of the ranking itself is the planner's on a small
// installation, and the document says so; the pin here is the conditions' cost, which the document
// bounds by the candidates visited, not by the table.
func TestThePrefiltersConditionsKeepTheSearchesOnTheirIndexes(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	unit := chunksWithVectors(t, s, 200)

	var bundle string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM bundles WHERE slug = 'kb'`).Scan(&bundle))
	_, err := db.ExecContext(ctx, `INSERT INTO tags (name) VALUES ('t1'), ('t2') ON CONFLICT (name) DO NOTHING`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO concept_tags (concept_id, tag_id, position)
		SELECT c.id, t.id, 0 FROM concepts c CROSS JOIN tags t
		WHERE c.bundle_id = $1 AND (t.name = 't1' OR (t.name = 't2' AND c.id % 10 = 0))`, bundle)
	require.NoError(t, err)

	f := &store.Filter{
		EmbeddingModel: "m",
		UpdatedAfter:   time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		UpdatedBefore:  time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC),
		Where:          map[string]string{"type": "Note"},
		Tags:           []string{"t1"}, TagsAll: true,
	}

	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }() // before any assertion can end the test with the transaction open
	require.NoError(t, setVectorSettings(ctx, tx))
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`)
	require.NoError(t, err)

	vector, err := explainJSON(ctx, tx, s.vectorStatement(unit, f, nil, 10))
	require.NoError(t, err)
	assert.NotContains(t, vector, `"Node Type": "Seq Scan"`, "no table is walked whole for the vector search")

	words, err := explainJSON(ctx, tx, s.wordsStatement("k.text", wordsIndex, "one", f, nil, 10))
	require.NoError(t, err)
	assert.NotContains(t, words, `"Node Type": "Seq Scan"`, "no table is walked whole for the word search")
}
