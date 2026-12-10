package postgres_test

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/usage"
)

// The installation's own records on PostgreSQL, read back by a statement where the audit's two reads are not
// built yet: the usage rows, the audit rows, the feed, the seek and the pulse.

func cursorsOf(changes []store.Change) []int64 {
	out := make([]int64, len(changes))
	for i := range changes {
		out[i] = changes[i].Cursor
	}
	return out
}

// A usage row is made with the first delta and grown by the next ones; two writers of one row leave the sum;
// the read answers the days asked, the newest first. A grown row is no audit row.
func TestUsageRowsOnPostgreSQL(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	delta := func(day, role string, calls int64) usage.Delta {
		return usage.Delta{Day: day, Role: role, Kind: "document", Model: "m", Host: "stub:1", Calls: calls, Texts: calls * 2}
	}
	require.NoError(t, s.GrowUsage(ctx, nil, store.Unawaited()))
	require.NoError(t, s.Grow(ctx, []usage.Delta{delta("2026-01-05", "embeddings", 3)}))
	// One key twice in one statement: the two are summed, and nothing is refused.
	require.NoError(t, s.Grow(ctx, []usage.Delta{
		{Day: "2026-01-05", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 2, Errors: 1, Texts: 4, Tokens: 9, NoUsage: 1},
		{Day: "2026-01-05", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 1, Texts: 2},
		delta("2026-01-05", "rerank", 1),
	}))

	const writers, rounds = 2, 60
	for range rounds {
		start := make(chan struct{})
		done := make(chan error, writers)
		for range writers {
			go func() {
				<-start
				done <- s.GrowUsage(t.Context(), []usage.Delta{delta("2026-02-01", "embeddings", 1)}, store.Unawaited())
			}()
		}
		close(start)
		for range writers {
			require.NoError(t, <-done)
		}
	}
	for _, day := range []string{"2026-01-01", "2026-01-09"} {
		require.NoError(t, s.Grow(ctx, []usage.Delta{delta(day, "embeddings", 1)}))
	}

	since := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	rows, err := s.UsageRows(ctx, since, 100)
	require.NoError(t, err)
	require.Len(t, rows, 4)
	assert.Equal(t, store.UsageRow{Day: "2026-02-01", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: writers * rounds, Texts: 2 * writers * rounds}, rows[0],
		"the sum of the two writers' deltas; a day after the one asked is answered too")
	assert.Equal(t, store.UsageRow{Day: "2026-01-09", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 1, Texts: 2}, rows[1])
	assert.Equal(t, store.UsageRow{Day: "2026-01-05", Role: "rerank", Kind: "document", Model: "m", Host: "stub:1", Calls: 1, Texts: 2}, rows[2],
		"inside a day the primary key's order, read backwards: the role that sorts last is first")
	assert.Equal(t, store.UsageRow{Day: "2026-01-05", Role: "embeddings", Kind: "document", Model: "m", Host: "stub:1", Calls: 6, Errors: 1, Texts: 12, Tokens: 9, NoUsage: 1}, rows[3],
		"made with the first delta, grown by the next ones, each delta once")

	// The day before the one asked is not answered, nor is a day older still.
	rows, err = s.UsageRows(ctx, time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC), 100)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "2026-02-01", rows[0].Day)
	assert.Equal(t, "2026-01-09", rows[1].Day)

	rows, err = s.UsageRows(ctx, since, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "2026-02-01", rows[0].Day)
	rows, err = s.UsageRows(ctx, since, 0)
	require.NoError(t, err)
	assert.Empty(t, rows)

	var audited int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&audited))
	assert.Zero(t, audited, "the row grows no counter: the change feed never shows it")
}

// An audit row is a transaction of its own, with its detail; a bundle that is gone keeps its id and takes the
// slug from the detail. The log is read oldest first from a cursor.
func TestAuditRowsOnPostgreSQL(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.CreateBundle(ctx, "kb", "KB", "", "0.3.0", nil, nil)
	require.NoError(t, err)

	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.put", b.ID, "notes/a", nil))
	require.NoError(t, s.Audit(ctx, "", "cli:lint", "bundle.lint_fix", b.ID, "notes/a", []byte(`{"fixed":1}`)))
	require.NoError(t, s.Audit(ctx, "", "cli", "bundle.delete", "gone", "", []byte(`{"slug":"old","concepts":2}`)))

	entries, err := s.AuditAfter(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 3)
	assert.Equal(t, int64(1), entries[0].ID, "oldest first")
	assert.Equal(t, store.AuditEntry{ID: 2, Actor: "cli:lint", Action: "bundle.lint_fix", Path: "notes/a", Detail: []byte(`{"fixed": 1}`), CreatedAt: entries[1].CreatedAt}, entries[1],
		"every row is shown, the feed's hidden kinds among them")
	assert.Equal(t, "", entries[2].Path)
	var (
		bundleID string
		slug     string
	)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT bundle_id, data->>'bundle' FROM audit_log WHERE seq = 3`).Scan(&bundleID, &slug))
	assert.Equal(t, "gone", bundleID, "a bundle that is gone keeps its id on the row")
	assert.Equal(t, "old", slug, "and names itself in the detail")

	entries, err = s.AuditAfter(ctx, 2, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, int64(3), entries[0].ID, "a page from where the last one stopped")
	entries, err = s.AuditAfter(ctx, 0, 0)
	require.NoError(t, err)
	assert.Empty(t, entries)

	require.NoError(t, s.WriteAudit(ctx, store.AuditRow{TokenID: "tok", Actor: "ann", Action: "concept.put", Extra: map[string]any{"heading": "N"}},
		&store.Concept{ID: 7, BundleID: b.ID, Path: "notes/a", ContentHash: "h1"}, store.UpsertConceptResult{ID: 7, Changed: true, Created: true, Version: 1}))
	entries, err = s.AuditAfter(ctx, 3, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.JSONEq(t, `{"token":"tok","actor":"ann","bundle":"kb","detail":{"created":true,"changed":true,"version":1,"hash":"h1","heading":"N"}}`, mustOne(t, db, `SELECT data::text FROM audit_log WHERE seq = 4`))
	assert.ErrorIs(t, s.WriteAudit(ctx, store.AuditRow{Action: "concept.put"}, &store.Concept{BundleID: "nobody", Path: "p"}, store.UpsertConceptResult{}), store.ErrNotFound)
}

// mustOne reads one text by a statement: a row as the database keeps it.
func mustOne(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	var out string
	require.NoError(t, db.QueryRowContext(t.Context(), query).Scan(&out))
	return out
}

// Eight writers, twenty-five rows each: the numbers are distinct and the set is gapless 1…200.
func TestTheAuditSequenceSurvivesEightWritersOnPostgreSQL(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	const writers, rows = 8, 25
	start := make(chan struct{})
	done := make(chan error, writers)
	for w := range writers {
		go func(w int) {
			<-start
			for i := range rows {
				if err := s.Audit(t.Context(), "tok", fmt.Sprintf("w%d", w), "concept.put", "", fmt.Sprintf("p%d", i), nil); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}(w)
	}
	close(start)
	for range writers {
		require.NoError(t, <-done)
	}
	entries, err := s.AuditAfter(t.Context(), 0, 300)
	require.NoError(t, err)
	require.Len(t, entries, writers*rows)
	seen := map[int64]bool{}
	for _, e := range entries {
		assert.False(t, seen[e.ID], "the number %d is written twice", e.ID)
		seen[e.ID] = true
	}
	for n := int64(1); n <= writers*rows; n++ {
		assert.True(t, seen[n], "the number %d is missing", n)
	}
}

// The feed shows the rows that changed the knowledge: oldest first from a cursor, the head beside the page, the
// token's bundles a filter of the statement, and a concept's rows alone.
func TestTheFeedOnPostgreSQL(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	alpha, err := s.CreateBundle(ctx, "alpha", "", "", "0.3.0", nil, nil)
	require.NoError(t, err)
	beta, err := s.CreateBundle(ctx, "beta", "", "", "0.3.0", nil, nil)
	require.NoError(t, err)
	// A token's row is not a change.
	require.NoError(t, s.Audit(ctx, "tok", "ann", "token.create", "", "agent", nil))
	// 2: a write that changed nothing is hidden.
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.put", alpha.ID, "notes/a", []byte(`{"changed":false,"version":1}`)))
	// 3.
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.put", alpha.ID, "notes/a", []byte(`{"changed":true,"version":2}`)))
	// 4: a whole bundle's row, its path a directory.
	require.NoError(t, s.Audit(ctx, "", "cli:import", "bundle.import", beta.ID, "/dir", []byte(`{"concepts":3}`)))
	// 5: no `changed` at all — shown.
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.put", beta.ID, "notes/b", []byte(`{"version":1}`)))
	// 6: a lint run's summary is not a change.
	require.NoError(t, s.Audit(ctx, "", "cli:lint", "bundle.lint_fix", alpha.ID, "", []byte(`{"fixed":1}`)))
	// 7.
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.delete", alpha.ID, "notes/old", []byte(`{"deleted":true,"version":4,"changed":true}`)))

	// The baseline at the head: nothing, and the head again.
	changes, head, err := s.Changes(ctx, 7, 10, nil)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Equal(t, int64(7), head)
	changes, head, err = s.Changes(ctx, 7, 0, nil)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Equal(t, int64(7), head, "no rows asked for: the head still")

	changes, head, err = s.Changes(ctx, 0, 3, nil)
	require.NoError(t, err)
	assert.Equal(t, []int64{3, 4, 5}, cursorsOf(changes), "oldest first, an exclusive cursor")
	assert.Equal(t, int64(7), head)
	assert.Equal(t, []string{"tok", "", "tok"}, []string{changes[0].TokenID, changes[1].TokenID, changes[2].TokenID})
	assert.Equal(t, "", changes[1].Path, "a whole bundle's row is shown with no path")
	assert.Equal(t, "beta", changes[1].Bundle)
	assert.Equal(t, 2, changes[0].Version)

	// The token's restriction is a filter of the statement: a row of another bundle, or of none, never appears.
	changes, _, err = s.Changes(ctx, 0, 10, []string{beta.ID})
	require.NoError(t, err)
	assert.Equal(t, []int64{4, 5}, cursorsOf(changes))
	changes, _, err = s.Changes(ctx, 0, 10, []string{alpha.ID, beta.ID})
	require.NoError(t, err)
	assert.Equal(t, []int64{3, 4, 5, 7}, cursorsOf(changes))

	changes, _, err = s.ChangesOf(ctx, 0, 10, nil, "notes/a")
	require.NoError(t, err)
	assert.Equal(t, []int64{3}, cursorsOf(changes), "a row that changed nothing is not a change")
	changes, head, err = s.ChangesOf(ctx, 0, 10, nil, "notes/nobody")
	require.NoError(t, err)
	assert.Empty(t, changes, "the feed says whether rows are there, never whether a concept is")
	assert.Equal(t, int64(7), head)
	changes, head, err = s.ChangesOf(ctx, 0, 10, []string{beta.ID}, "")
	require.NoError(t, err)
	assert.Empty(t, changes, "no path names no concept")
	assert.Equal(t, int64(7), head)

	changes, head, err = s.RecentChanges(ctx, 2, nil)
	require.NoError(t, err)
	assert.Equal(t, []int64{7, 5}, cursorsOf(changes), "the newest first")
	assert.Equal(t, int64(7), head)
	changes, _, err = s.RecentChanges(ctx, 1, []string{alpha.ID})
	require.NoError(t, err)
	assert.Equal(t, []int64{7}, cursorsOf(changes), "a bundle's own window")

	// A row written after the baseline is the next page, and the head moved with it.
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.put", alpha.ID, "notes/new", []byte(`{"changed":true,"version":1}`)))
	changes, head, err = s.Changes(ctx, 7, 10, nil)
	require.NoError(t, err)
	assert.Equal(t, []int64{8}, cursorsOf(changes))
	assert.Equal(t, int64(8), head)
}

// The seek is the smallest number among the rows at or after a time, by the index on the time: exact after a
// step of the clock, first at a time before the first row, and none after the last.
func TestTheSeekOnPostgreSQL(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	seed := func(seq int, offset time.Duration) {
		t.Helper()
		_, err := db.ExecContext(ctx, `INSERT INTO audit_log (seq, at, action, path, data) VALUES ($1, $2, 'concept.put', 'p', '{"detail":{}}')`, seq, at.Add(offset))
		require.NoError(t, err)
	}
	seed(1, 0)
	seed(2, time.Minute)
	seed(3, 2*time.Minute)
	seed(10, 5*time.Minute)
	seed(11, -time.Minute) // the clock stepped back
	seed(12, time.Minute)

	seq, ok, err := s.FirstChangeSince(ctx, at.Add(-time.Hour))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(1), seq, "a time before the first row answers the first row")
	seq, ok, err = s.FirstChangeSince(ctx, at.Add(time.Second))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(2), seq)
	// Rows after a step of the clock: the smallest number among them, not the earliest time.
	seq, ok, err = s.FirstChangeSince(ctx, at.Add(30*time.Second))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(2), seq)
	seq, ok, err = s.FirstChangeSince(ctx, at.Add(90*time.Second))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(3), seq)
	seq, ok, err = s.FirstChangeSince(ctx, at.Add(4*time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(10), seq, "exact: not 11, whose time is before the step")
	_, ok, err = s.FirstChangeSince(ctx, at.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, ok, "no row at or after the time")
}

// The pulse walks the feed and the query log over a window, newest first, cut to a number of rows. The query
// log's bundle restriction is a filter of the statement: the bound is met by the rows answered.
func TestThePulseOnPostgreSQL(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	since := time.Now().Add(-time.Hour)
	alpha, err := s.CreateBundle(ctx, "alpha", "", "", "0.3.0", nil, nil)
	require.NoError(t, err)
	beta, err := s.CreateBundle(ctx, "beta", "", "", "0.3.0", nil, nil)
	require.NoError(t, err)
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.put", alpha.ID, "notes/a", nil))
	require.NoError(t, s.Audit(ctx, "", "ann", "concept.put", beta.ID, "notes/b", nil))
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.delete", alpha.ID, "notes/old", nil))
	require.NoError(t, s.Audit(ctx, "tok", "ann", "token.create", "", "agent", nil))
	require.NoError(t, s.Audit(ctx, "tok", "ann", "concept.put", alpha.ID, "notes/c", []byte(`{"changed":false}`)))

	ticks, cut, err := s.ChangeTicks(ctx, since, nil, 10)
	require.NoError(t, err)
	require.Len(t, ticks, 3)
	assert.Equal(t, []string{"concept.delete", "concept.put", "concept.put"}, []string{ticks[0].Kind, ticks[1].Kind, ticks[2].Kind}, "newest first")
	assert.False(t, cut, "the window was read whole")
	ticks, cut, err = s.ChangeTicks(ctx, since, nil, 2)
	require.NoError(t, err)
	require.Len(t, ticks, 2)
	assert.True(t, cut, "cut at the number of rows")
	ticks, _, err = s.ChangeTicks(ctx, since, []string{beta.ID}, 10)
	require.NoError(t, err)
	require.Len(t, ticks, 1)
	assert.Equal(t, "concept.put", ticks[0].Kind, "a row of another bundle, or of none, never appears")
	ticks, _, err = s.ChangeTicks(ctx, time.Now().Add(time.Hour), nil, 10)
	require.NoError(t, err)
	assert.Empty(t, ticks, "nothing at or since a time to come")

	for range 3 {
		require.NoError(t, s.QueryLog(ctx, "tok", "memory_search", "a search", alpha.ID, "vector", 0, 1, nil, nil))
	}
	require.NoError(t, s.QueryLog(ctx, "tok", "memory_search", "a search", beta.ID, "vector", 0, 2, nil, nil))
	require.NoError(t, s.QueryLog(ctx, "tok", "memory_search", "a search", "", "vector", 0, 3, nil, nil))
	queries, cut, err := s.QueryTicks(ctx, since, nil, 10)
	require.NoError(t, err)
	require.Len(t, queries, 5)
	assert.False(t, cut)
	assert.Equal(t, "", queries[0].BundleID, "the newest first")
	assert.Equal(t, beta.ID, queries[1].BundleID)
	queries, cut, err = s.QueryTicks(ctx, since, []string{alpha.ID}, 2)
	require.NoError(t, err)
	require.Len(t, queries, 2)
	assert.True(t, cut, "the bound was met by kept rows")
	queries, cut, err = s.QueryTicks(ctx, since, []string{beta.ID}, 10)
	require.NoError(t, err)
	require.Len(t, queries, 1)
	assert.False(t, cut)
	queries, _, err = s.QueryTicks(ctx, since, []string{alpha.ID, beta.ID}, 10)
	require.NoError(t, err)
	assert.Len(t, queries, 4, "never a row that searched every bundle")
	queries, _, err = s.QueryTicks(ctx, time.Now().Add(time.Hour), nil, 10)
	require.NoError(t, err)
	assert.Empty(t, queries)
}
