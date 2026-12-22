package postgres

import (
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// countWithWidth is the count as it stood before the width was left out — the search's whole WHERE under count(*):
// the measure's twin, read beside the store's own.
func (s *Store) countWithWidth(f *store.Filter) *stmt {
	q := &stmt{sql: `SELECT count(*)` + hitFrom}
	s.vectorPredicate(q, f, nil, true)
	return q
}

// standLimit is the limit every statement of the stand asks for.
const standLimit = 100

// exactFromConcepts is the exact statement read from the concepts: the concepts the filter keeps, as a materialized
// CTE, then their chunks — a vector stands, is as wide and was made by the model — the distance, the order and
// standLimit. A measure's form, not the store's: it is better under a filter that keeps a thousand of fifty thousand and
// worse under no filter, which reads every concept by its key where one sequential scan passes them (2026-12-17,
// docs/postgresql.md). It stands beside countWithWidth so both figures can be read again.
func (s *Store) exactFromConcepts(query []float32, f *store.Filter) *stmt {
	kept := &stmt{sql: `SELECT c.id FROM concepts c JOIN bundles b ON b.id = c.bundle_id WHERE c.deleted_at IS NULL`}
	s.filter(kept, f, nil)
	q := &stmt{args: slices.Clone(kept.args)}
	vector := q.param(pgvector.NewVector(query).String())
	distance := `(k.embedding <=> ` + vector + fmt.Sprintf(`::vector(%d))`, s.dim)
	q.sql = `WITH kept AS MATERIALIZED (` + kept.sql + `) ` + hitColumns + `1 - ` + distance + hitFrom + ` JOIN kept ON kept.id = k.concept_id` +
		` WHERE k.embedding IS NOT NULL AND vector_dims(k.embedding) = ` + strconv.Itoa(s.dim) + ` AND (k.embedding_model = ` + q.param(f.EmbeddingModel)
	if s.dim == store.FirstVectorDim {
		q.add(` OR k.embedding_model IS NULL`)
	}
	q.add(`) ORDER BY ` + distance + ` LIMIT ` + strconv.Itoa(standLimit))
	return q
}

// vectorTransaction is a read-only transaction with the search's three settings set in it, as the store opens for a
// search: a statement of the search is asked in it, one at a time.
func vectorTransaction(tb testing.TB, db *sql.DB) *sql.Tx {
	tb.Helper()
	ctx := tb.Context()
	conn, err := db.Conn(ctx)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = conn.Close() })
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = tx.Rollback() })
	require.NoError(tb, setVectorSettings(ctx, tx))
	return tx
}

// Each statement of a search the filter keeps short answers over two thousand chunks, in the four shapes of a
// filter: the index statement alone, the count as it stood with the width and the store's without it — the same
// number — the exact statement from the chunks and from the concepts, and the whole search through the store. It is
// what the stands asserted before they became benchmarks (search_count_bench_test.go): their figures are read from
// those now, and nothing of the base of fifty thousand chunks runs in the suite.
func TestTheStatementsAnswerInEachShape(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	qv, bundle := filteredChunks(t, s, 2000)
	_, err := db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles, tags, concept_tags`)
	require.NoError(t, err)
	tx := vectorTransaction(t, db)
	filters := shortAnswerFilters(bundle)
	for _, name := range slices.Sorted(maps.Keys(filters)) {
		f := filters[name]
		wide, err := s.countWithWidth(f).count(ctx, tx)
		require.NoError(t, err, "%s: the count with the width", name)
		kept, err := s.vectorCountStatement(f, nil).count(ctx, tx)
		require.NoError(t, err, "%s: the count", name)
		require.Equal(t, wide, kept, "%s: the width leaves the count where it stands", name)
		for _, statement := range []struct {
			name string
			q    *stmt
		}{
			{"the index statement", s.vectorStatement(qv, f, nil, standLimit)},
			{"the exact statement", s.vectorExactStatement(qv, f, nil, standLimit)},
			{"the exact statement from the concepts", s.exactFromConcepts(qv, f)},
		} {
			_, err := statement.q.hits(ctx, tx, "probe")
			require.NoError(t, err, "%s: %s", name, statement.name)
		}
		_, err = s.SearchVector(ctx, qv, f, standLimit)
		require.NoError(t, err, "%s: through the store", name)
	}
}
