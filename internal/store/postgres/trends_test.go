package postgres_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The trends' suite over the PostgreSQL store.
func TestSuiteTrends(t *testing.T) {
	storetest.Trends(t, newEmptyStore)
}

// The trends over rows the store wrote days ago. The suite moves the windows around rows written now; here the
// rows are moved by the database's own clock — a document first written eight days ago and one sixteen days
// ago, a search that found nothing in each of the two weeks, and the writes' own rows in the feed — and the
// windows are the route's: the week ending now and the week before it. A state is read at each window's end: a
// document deleted since stood a week ago, and is counted there and not to-day.
func TestTrendsOverRowsOfEachWeek(t *testing.T) {
	ctx := t.Context()
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(ctx, `CREATE EXTENSION `+extension)
		require.NoError(t, err, extension)
	}
	s, err := postgres.New(ctx, db)
	require.NoError(t, err)
	b, err := s.CreateBundle(ctx, "ops", "Ops", "", "", nil, nil)
	require.NoError(t, err)
	write := func(path string) {
		content := "# " + path + "\n\nThe body of the note."
		sum := sha256.Sum256([]byte(content))
		_, err := s.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Title: path,
			Body: content, Content: content, ContentHash: hex.EncodeToString(sum[:])}, b, "agent",
			store.WriteOptions{Audit: &store.AuditRow{Actor: "agent", Action: store.ActionConceptPut}})
		require.NoError(t, err, path)
	}
	for _, path := range []string{"notes/today", "notes/last-week", "notes/before"} {
		write(path)
	}
	// A search that found nothing in each week, and one with hits: only the first kind is a miss.
	for _, q := range []struct {
		query   string
		results int
	}{{"asked to-day, not found", 0}, {"asked last week, not found", 0}, {"asked to-day, found", 5}} {
		require.NoError(t, s.QueryLog(ctx, "", "memory_search", q.query, b.ID, "hybrid", time.Millisecond, q.results, nil, nil, nil))
	}
	// The rows stand where they would have stood: eight and sixteen days back.
	for _, step := range []struct {
		days  int
		paths []string
	}{{8, []string{"notes/last-week"}}, {16, []string{"notes/before"}}} {
		_, err := db.ExecContext(ctx, `UPDATE concepts SET created_at = created_at - make_interval(days => $1) WHERE path = ANY($2)`, step.days, step.paths)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `UPDATE audit_log SET at = at - make_interval(days => $1) WHERE path = ANY($2)`, step.days, step.paths)
		require.NoError(t, err)
	}
	_, err = db.ExecContext(ctx, `UPDATE query_log SET at = at - make_interval(days => 8) WHERE data->>'query' = 'asked last week, not found'`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE bundles SET created_at = created_at - make_interval(days => 16) WHERE id = $1`, b.ID)
	require.NoError(t, err)

	now := time.Now()
	week := 7 * 24 * time.Hour
	w := store.TrendWindow{LastFrom: now.Add(-2 * week), LastUntil: now.Add(-week), ThisFrom: now.Add(-week), ThisUntil: now}

	got, err := s.Trends(ctx, w, nil)
	require.NoError(t, err)
	assert.Equal(t, [2]int{1, 1}, got.Documents, "one first written in each week; the one of sixteen days ago in neither")
	assert.Equal(t, [2]int{1, 1}, got.Misses, "a search that found nothing in each week; one with hits is no miss")
	assert.Equal(t, [2]int{1, 1}, got.Changes, "each write is a row of the feed, in the week it was written; the third in neither")
	assert.Equal(t, [2]int{1, 1}, got.Bundles)
	assert.Equal(t, [2]int{2, 3}, got.Concepts, "two stood a week ago, three to-day")

	// The document of last week is deleted since: it stood a week ago and is not a document to-day.
	stored, err := s.GetConcept(ctx, b.ID, "notes/last-week")
	require.NoError(t, err)
	_, err = s.TrashConcept(ctx, b.ID, "notes/last-week", store.WriteOptions{ExpectedVersion: stored.Version}, store.AuditRow{Actor: "agent", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	// The state of to-day is read at the window's end: the window is made again, after the delete.
	now = time.Now()
	w = store.TrendWindow{LastFrom: now.Add(-2 * week), LastUntil: now.Add(-week), ThisFrom: now.Add(-week), ThisUntil: now}
	got, err = s.Trends(ctx, w, []string{b.ID})
	require.NoError(t, err)
	assert.Equal(t, [2]int{0, 1}, got.Documents, "a concept in the trash is not a document")
	assert.Equal(t, [2]int{2, 2}, got.Concepts, "and stood a week ago: counted there")
	assert.Equal(t, [2]int{1, 1}, got.Misses, "the bundle's own searches")
}
