package postgres

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// weekOfReads is the week the tests of the counters name for their reads: a Monday. They read the counters alone.
var weekOfReads = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

// What the suite cannot see through the interface: the table's own columns, and what one page of each order costs
// on a thousand concepts.

// The table is counts and stamps alone: no column where a query's text or a chunk's could stand.
func TestConceptReadsIsCountsAndStampsAlone(t *testing.T) {
	s, db := opened(t)
	rows, err := db.QueryContext(t.Context(), `SELECT column_name, data_type FROM information_schema.columns
		WHERE table_name = 'concept_reads' ORDER BY ordinal_position`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var got [][2]string
	for rows.Next() {
		var name, typ string
		require.NoError(t, rows.Scan(&name, &typ))
		got = append(got, [2]string{name, typ})
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, [][2]string{
		{"concept_id", "bigint"}, {"shown_vector", "bigint"}, {"shown_word", "bigint"}, {"shown_w", "bigint"},
		{"opened", "bigint"}, {"last_shown_at", "timestamp with time zone"}, {"last_opened_at", "timestamp with time zone"},
	}, got)

	// A delete by hand takes the row too: the foreign key agrees with the prune.
	b, err := s.UpsertBundle(t.Context(), "fk", "FK", "", "0.3", []byte(`{}`))
	require.NoError(t, err)
	c := &store.Concept{BundleID: b.ID, Path: "a", Type: "Note", Status: "stable", Content: "a", ContentHash: "a"}
	res, err := s.UpsertConceptIn(t.Context(), c, b, "t", store.WriteOptions{})
	require.NoError(t, err)
	require.NoError(t, s.GrowReads(t.Context(), []store.ReadDelta{{ConceptID: res.ID, Opened: 1}}, weekOfReads))
	_, err = db.ExecContext(t.Context(), `DELETE FROM concepts WHERE id = $1`, res.ID)
	require.NoError(t, err)
	reads, err := s.ConceptReads(t.Context(), []int64{res.ID})
	require.NoError(t, err)
	assert.Empty(t, reads)
}

// A page of each order on a thousand concepts is one statement that sorts the bundle's rows: the figures are
// logged for the report and asserted against no bound — a slow machine is not a failure. The time is measured on
// the test binary's own server.
func TestAListingByReadsOnAThousandConcepts(t *testing.T) {
	s, db := opened(t)
	b, err := s.UpsertBundle(t.Context(), "thousand", "Thousand", "", "0.3", []byte(`{}`))
	require.NoError(t, err)
	ids := make([]int64, 0, 1000)
	for i := range 1000 {
		c := &store.Concept{BundleID: b.ID, Path: fmt.Sprintf("notes/%04d", i), Type: "Note", Status: "stable",
			Content: "the body", ContentHash: fmt.Sprintf("h%d", i)}
		res, err := s.UpsertConceptIn(t.Context(), c, b, "t", store.WriteOptions{Imported: true})
		require.NoError(t, err)
		ids = append(ids, res.ID)
	}
	deltas := make([]store.ReadDelta, 0, len(ids))
	for i, id := range ids {
		deltas = append(deltas, store.ReadDelta{ConceptID: id, ShownVector: int64(i % 7), ShownWord: int64(i % 3), ShownW: int64(i%5) * 289, Opened: int64(i % 11)})
	}
	require.NoError(t, s.GrowReads(t.Context(), deltas[:800], weekOfReads))

	// explain is the plan of a statement, a line an entry.
	explain := func(query string, args []any) []string {
		rows, err := db.QueryContext(t.Context(), `EXPLAIN (FORMAT TEXT) `+query, args...)
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		var plan []string
		for rows.Next() {
			var line string
			require.NoError(t, rows.Scan(&line))
			plan = append(plan, line)
		}
		require.NoError(t, rows.Err())
		return plan
	}
	for _, q := range []store.ReadQuery{
		{Sort: store.ReadByUse}, {Sort: store.ReadByOpened}, {Sort: store.ReadByShown}, {Sort: store.ReadByLastRead},
		{Sort: store.ReadByLastRead, Desc: true}, {Unopened: true, Sort: store.ReadByUse},
	} {
		whole, err := s.ListConceptsByReads(t.Context(), "thousand", q, store.ReadCursor{}, 0)
		require.NoError(t, err)
		// Every concept once — 273 under the filter: the 200 without a row and the 73 whose figure is 0.
		want := 1000
		if q.Unopened {
			want = 273
		}
		assert.Equal(t, want, len(whole), "the walk follows the cursor")
		// One page of a hundred after a cursor: the statement as the tool asks it.
		after := store.ReadCursorOf(&whole[len(whole)/2], q.Sort)
		const rounds = 20
		took := make([]time.Duration, 0, rounds)
		for range rounds {
			start := time.Now()
			page, err := s.ListConceptsByReads(t.Context(), "thousand", q, after, 100)
			require.NoError(t, err)
			assert.Equal(t, 100, len(page))
			took = append(took, time.Since(start))
		}
		slices.Sort(took)
		statement, args := readsStatement("thousand", q, after, 100, []string{okf.StatusDraft, okf.StatusStable}, []string{okf.TaskType})
		assert.NotContains(t, explain(statement, args), "Seq Scan on concept_reads", "the join reads the table by the concept's id")
		t.Logf("sort %q desc=%v unopened=%v on 1,000 concepts: a page of 100 after a cursor took %v at the median of %d",
			q.Sort, q.Desc, q.Unopened, took[rounds/2], rounds)
	}
}
