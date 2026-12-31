package postgres

import (
	"database/sql"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The statements of a search the filter keeps short, as benchmarks: a statement is asked b.N times in a shape of a
// filter, in the search's transaction — the index statement alone, the count as it stood with the width and the
// store's without it, the exact statement from the chunks and from the concepts — and the whole search through the
// store, in its own transaction. The p50 and the p95 of the asks are given through ReportMetric beside the ns/op.
// Run by `go test -bench` alone and never by the suite, a slow machine being no fault of the tree, over the two
// bases of the stands they were: two thousand chunks stored through the store's writes at -benchtime 100x, fifty
// thousand by a direct insert, the vector index built in bulk behind them, at -benchtime 30x — without -race. The
// figures read stand in the comment of searchVectors and in docs/postgresql.md, with their day.
func BenchmarkAShortAnswerByTheFilter2000(b *testing.B) {
	b.StopTimer()
	s, db := opened(b)
	ctx := b.Context()
	qv, bundle := filteredChunks(b, s, 2000)
	_, err := db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles, tags, concept_tags`)
	require.NoError(b, err)
	tx := vectorTransaction(b, db)
	filters := shortAnswerFilters(bundle)
	for _, name := range slices.Sorted(maps.Keys(filters)) {
		f := filters[name]
		b.Run(name, func(b *testing.B) { askEachStatement(b, s, tx, qv, f) })
	}
}

// The same statements over fifty thousand chunks of the fake's vectors, by a direct insert: the bundle alone and
// a type and a where that keep a thousand each — no tag, which the insert makes none of. The base and the index's
// build stand outside the timed loops.
func BenchmarkAShortAnswerByTheFilter50000(b *testing.B) {
	b.StopTimer()
	s, db := opened(b)
	ctx := b.Context()
	qv, bundle := directChunks(b, s, db, 50000, 1000)
	start := time.Now()
	_, err := db.ExecContext(ctx, vectorIndexDefinition(s.dim, false))
	require.NoError(b, err)
	b.Logf("the index built over fifty thousand vectors in %v", time.Since(start))
	_, err = db.ExecContext(ctx, `ANALYZE chunks, concepts, bundles`)
	require.NoError(b, err)
	tx := vectorTransaction(b, db)
	filters := shortAnswerFilters(bundle)
	for _, name := range []string{"bundle", "type", "where"} {
		f := filters[name]
		b.Run(name, func(b *testing.B) { askEachStatement(b, s, tx, qv, f) })
	}
}

// askEachStatement asks each statement of a search the filter keeps short b.N times in the shape given, and gives
// the p50 and the p95 of its asks and the rows its last ask answered.
func askEachStatement(b *testing.B, s *Store, tx *sql.Tx, qv []float32, f *store.Filter) {
	b.Helper()
	ctx := b.Context()
	ask := func(q *stmt) func() (int, error) {
		return func() (int, error) {
			hits, err := q.hits(ctx, tx, "probe")
			return len(hits), err
		}
	}
	askCount := func(q *stmt) func() (int, error) {
		return func() (int, error) {
			n, err := q.count(ctx, tx)
			return int(n), err
		}
	}
	for _, statement := range []struct {
		name string
		ask  func() (int, error)
	}{
		{"index", ask(s.vectorStatement(qv, f, nil, standLimit))},
		{"count-width", askCount(s.countWithWidth(f))},
		{"count", askCount(s.vectorCountStatement(f, nil))},
		{"exact", ask(s.vectorExactStatement(qv, f, nil, standLimit))},
		{"exact-concepts", ask(s.exactFromConcepts(qv, f))},
		{"store", func() (int, error) {
			hits, err := s.SearchVector(ctx, qv, f, standLimit)
			return len(hits), err
		}},
	} {
		b.Run(statement.name, func(b *testing.B) {
			rows := 0
			b.ResetTimer()
			p50, p95 := timed(b, b.N, func() {
				n, err := statement.ask()
				if err != nil {
					b.Fatal(err)
				}
				rows = n
			})
			b.ReportMetric(float64(p50)/float64(time.Millisecond), "p50-ms")
			b.ReportMetric(float64(p95)/float64(time.Millisecond), "p95-ms")
			b.ReportMetric(float64(rows), "rows")
		})
	}
}
