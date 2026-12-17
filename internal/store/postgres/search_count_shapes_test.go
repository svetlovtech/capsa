package postgres

import (
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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
	kept.filter(f, nil)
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

// head is the first lines of a plan without the sort keys — a query vector stands in one, whole.
func head(plan string, n int) string {
	var lines []string
	for line := range strings.SplitSeq(plan, "\n") {
		if strings.Contains(line, "Sort Key") {
			continue
		}
		if lines = append(lines, line); len(lines) == n {
			break
		}
	}
	return strings.Join(lines, "\n")
}

// The count and the exact statement in the shapes of a filter, at two thousand chunks: the count as it stood with
// the width and the store's without it, the exact statement from the chunks and from the concepts, and the index
// statement alone — each in the search's transaction, under four filters — and the whole search through the store
// beside one index scan alone. The figures are logged and asserted by none: a slow machine can break a timing. The
// ones read stand in the comment of searchVectors and in docs/postgresql.md, with their day.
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
		wide, err := s.countWithWidth(f).count(ctx, tx)
		require.NoError(t, err)
		kept, err := s.vectorCountStatement(f, nil).count(ctx, tx)
		require.NoError(t, err)
		require.Equal(t, wide, kept, "%s: the width leaves the count where it stands", name)
		answered := map[string]int{}
		i50, i95 := timed(t, 100, func() {
			hits, err := s.vectorStatement(qv, f, nil, 100).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["index"] = len(hits)
		})
		w50, w95 := timed(t, 100, func() {
			_, err := s.countWithWidth(f).count(ctx, tx)
			require.NoError(t, err)
		})
		c50, c95 := timed(t, 100, func() {
			_, err := s.vectorCountStatement(f, nil).count(ctx, tx)
			require.NoError(t, err)
		})
		e50, e95 := timed(t, 100, func() {
			hits, err := s.vectorExactStatement(qv, f, nil, 100).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["exact"] = len(hits)
		})
		m50, m95 := timed(t, 100, func() {
			hits, err := s.exactFromConcepts(qv, f).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["from concepts"] = len(hits)
		})
		t.Logf("%s: the filter keeps %d; the index alone answers %d, p50 %v p95 %v; the count with the width p50 %v p95 %v; "+
			"the count p50 %v p95 %v; the exact answers %d, p50 %v p95 %v; from the concepts answers %d, p50 %v p95 %v",
			name, kept, answered["index"], i50, i95, w50, w95, c50, c95, answered["exact"], e50, e95, answered["from concepts"], m50, m95)
		for _, statement := range []struct {
			name string
			q    *stmt
		}{
			{"count", s.vectorCountStatement(f, nil)},
			{"exact statement from the concepts", s.exactFromConcepts(qv, f)},
		} {
			plan, err := explain(ctx, tx, statement.q)
			require.NoError(t, err)
			t.Logf("the %s's plan, %s:\n%s", statement.name, name, head(plan, 12))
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

// The count and the exact statement on the largest base a direct insert makes in a minute: fifty thousand chunks
// of the fake's vectors, the vector index built in bulk behind them. The count with the width and without, the
// exact statement from the chunks and from the concepts — thirty asks of the index statement and of the count, ten
// of the rest, under three filters: the bundle alone, a type and a where that keep a thousand each — and a hundred
// asks through the store, so the suite's time stays bounded. Logged, with the plans' first lines: a person reads
// whether a bound is wanted. Nothing is asserted but the counts.
func TestTheCountAndTheExactStatementOnALargeBase(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	qv, bundle := directChunks(t, s, db, 50000, 1000)
	start := time.Now()
	_, err := db.ExecContext(ctx, vectorIndexDefinition(s.dim))
	require.NoError(t, err)
	t.Logf("the index built over fifty thousand vectors in %v", time.Since(start))
	_, err = db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles`)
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
		wide, err := s.countWithWidth(f).count(ctx, tx)
		require.NoError(t, err)
		kept, err := s.vectorCountStatement(f, nil).count(ctx, tx)
		require.NoError(t, err)
		require.Equal(t, wide, kept, "%s: the width leaves the count where it stands", name)
		answered := map[string]int{}
		i50, i95 := timed(t, 30, func() {
			hits, err := s.vectorStatement(qv, f, nil, 100).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["index"] = len(hits)
		})
		w50, w95 := timed(t, 10, func() {
			_, err := s.countWithWidth(f).count(ctx, tx)
			require.NoError(t, err)
		})
		c50, c95 := timed(t, 30, func() {
			_, err := s.vectorCountStatement(f, nil).count(ctx, tx)
			require.NoError(t, err)
		})
		e50, e95 := timed(t, 10, func() {
			hits, err := s.vectorExactStatement(qv, f, nil, 100).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["exact"] = len(hits)
		})
		m50, m95 := timed(t, 30, func() {
			hits, err := s.exactFromConcepts(qv, f).hits(ctx, tx, "probe")
			require.NoError(t, err)
			answered["from concepts"] = len(hits)
		})
		t.Logf("%s: the filter keeps %d; the index alone answers %d, p50 %v p95 %v; the count with the width p50 %v p95 %v; "+
			"the count p50 %v p95 %v; the exact answers %d, p50 %v p95 %v; from the concepts answers %d, p50 %v p95 %v",
			name, kept, answered["index"], i50, i95, w50, w95, c50, c95, answered["exact"], e50, e95, answered["from concepts"], m50, m95)
		for _, statement := range []struct {
			name string
			q    *stmt
		}{
			{"count", s.vectorCountStatement(f, nil)},
			{"exact statement from the concepts", s.exactFromConcepts(qv, f)},
		} {
			plan, err := explain(ctx, tx, statement.q)
			require.NoError(t, err)
			t.Logf("the %s's plan, %s:\n%s", statement.name, name, head(plan, 12))
		}
	}
	require.NoError(t, tx.Rollback())
	for _, name := range []string{"bundle", "type", "where"} {
		answered := 0
		s50, s95 := timed(t, 100, func() {
			hits, err := s.SearchVector(ctx, qv, shortAnswerFilters(bundle)[name], 100)
			require.NoError(t, err)
			answered = len(hits)
		})
		t.Logf("%s: through the store %d hits, p50 %v p95 %v", name, answered, s50, s95)
	}
}
