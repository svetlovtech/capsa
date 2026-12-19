package postgres_test

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
)

func TestSuiteTrashPage(t *testing.T) {
	storetest.TrashPage(t, newEmptyStore, newDeletedStore)
}

// newDeletedStore is an empty store and the way a concept's delete is dated on its database: the test's own
// statement, since the store reads the clock at a delete and no door of it takes that time.
func newDeletedStore(tb testing.TB) (store.Store, storetest.Dater) {
	tb.Helper()
	s, db := storeAndDB(tb)
	return s, deletedDater(db)
}

// deletedDater writes when a concept — by its key — was deleted, on the database.
func deletedDater(db *sql.DB) storetest.Dater {
	return func(tb testing.TB, _ store.Store, key string, at time.Time) {
		tb.Helper()
		if _, err := db.ExecContext(tb.Context(), `UPDATE concepts SET deleted_at = $1 WHERE key = $2`, at.UTC(), key); err != nil {
			tb.Fatalf("the delete's time of a concept: %v", err)
		}
	}
}

// storeAndDB is an empty store and its database, for a test's own statements.
func storeAndDB(tb testing.TB) (store.Store, *sql.DB) {
	tb.Helper()
	db := newEmptyDB(tb)
	s, err := postgres.New(tb.Context(), db)
	if err != nil {
		tb.Fatalf("the store on PostgreSQL: %v", err)
	}
	return s, db
}

// count is one number of the database, by the test's own statement.
func count(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&n))
	return n
}

// A purged concept goes for good, with everything keyed to it: its row, its chunks, its links — the edge from a
// live concept among them — and its versions. The audit log, the journal and the query log keep their rows, and
// the purge writes its own: concept.purge, the path and the version it was deleted at, no change of the knowledge.
func TestThePurgeTakesEverythingOfAConceptAndKeepsTheLogs(t *testing.T) {
	s, db := storeAndDB(t)
	date := deletedDater(db)
	ctx := t.Context()
	b := seedOrStore(t, s, "kb")
	res := seedChunkedConcept(t, s, b, "old/one")
	seedChunkedConcept(t, s, b, "old/two")
	linkTheConcept(t, s, b, "old/two", "old/one")
	require.NoError(t, s.Journal(ctx, store.JournalEntry{TokenID: "t", Actor: "a", Kind: "tool", Name: "memory_get", Bundle: "kb", Target: "old/one", Status: "ok"}))
	require.NoError(t, s.QueryLog(ctx, "t", "memory_search", "a query", b.ID, "hybrid", time.Millisecond, 1, nil, []string{"old/one"}, nil))

	_, err := s.TrashConcept(ctx, b.ID, "old/one", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	date(t, s, "kb/old/one", time.Now().Add(-31*24*time.Hour))

	audit, journal, queries := count(t, db, `SELECT count(*) FROM audit_log`), count(t, db, `SELECT count(*) FROM journal`),
		count(t, db, `SELECT count(*) FROM query_log`)
	require.Positive(t, count(t, db, `SELECT count(*) FROM chunks c JOIN concepts o ON o.id = c.concept_id WHERE o.key = 'kb/old/one'`), "the concept has its chunks")
	require.Positive(t, count(t, db, `SELECT count(*) FROM versions v JOIN concepts o ON o.id = v.concept_id WHERE o.key = 'kb/old/one'`))

	gone, held, more, err := s.PurgeTrash(ctx, time.Now().Add(-30*24*time.Hour), 0, store.AuditRow{Actor: "system:purge", Action: store.ActionConceptPurge})
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	assert.Zero(t, held)
	assert.False(t, more)

	assert.Zero(t, count(t, db, `SELECT count(*) FROM concepts WHERE key = 'kb/old/one'`), "the row is gone")
	assert.Zero(t, count(t, db, `SELECT count(*) FROM chunks WHERE concept_id = $1`, res.ID), "its chunks with it")
	assert.Zero(t, count(t, db, `SELECT count(*) FROM versions WHERE concept_id = $1`, res.ID), "its versions with it")
	assert.Zero(t, count(t, db, `SELECT count(*) FROM links WHERE dst_id = $1`, res.ID), "the edges into it")
	assert.Equal(t, audit+1, count(t, db, `SELECT count(*) FROM audit_log`), "the audit log keeps its rows and takes the purge's")
	assert.Equal(t, journal, count(t, db, `SELECT count(*) FROM journal`), "the journal keeps its rows")
	assert.Equal(t, queries, count(t, db, `SELECT count(*) FROM query_log`), "the query log keeps its rows")
	var changed bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT changed FROM audit_log WHERE action = 'concept.purge' AND path = 'old/one'`).Scan(&changed))
	assert.False(t, changed, "the purge changes no knowledge: the delete's row said it")
	_, err = s.GetConcept(ctx, b.ID, "old/two")
	require.NoError(t, err, "the other concept stands")
}

// A Task a live lease sits on is never purged, though it is older than the bound: the pass keeps it and counts it
// held, and the pass after the lease ran out takes it. No door puts a live lease on a concept in the trash — a
// delete refuses a live lease and a claim refuses the trash — so the lease is the test's own statement: the
// purge's rule is pinned on the state it guards.
func TestATrashedConceptUnderALiveLeaseIsKeptUntilTheLeaseRunsOut(t *testing.T) {
	s, db := storeAndDB(t)
	ctx := t.Context()
	b := seedOrStore(t, s, "kb")
	task := seedOpenTask(t, s, b, "tasks/held")
	// A lease that ran out lets the delete through; the row keeps its token.
	_, ok, err := s.ClaimTaskRowBy(ctx, task, "token-1", store.Claimant{Holder: "worker"}, 0)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = s.TrashConcept(ctx, b.ID, "tasks/held", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_until = now() + interval '15 minutes' WHERE key = 'kb/tasks/held'`)
	require.NoError(t, err)
	audit := store.AuditRow{Actor: "system:purge", Action: store.ActionConceptPurge}
	before := time.Now().Add(24 * time.Hour)

	page, err := s.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	assert.True(t, page.Rows[0].Held, "the listing says the lease sits on it")

	gone, held, _, err := s.PurgeTrash(ctx, before, 0, audit)
	require.NoError(t, err)
	assert.Zero(t, gone, "a live lease keeps the concept out of the purge")
	assert.Equal(t, int64(1), held, "and it is counted: it waits")
	assert.Zero(t, count(t, db, `SELECT count(*) FROM audit_log WHERE action = 'concept.purge'`), "nothing purged, no row")

	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_until = now() - interval '1 minute' WHERE key = 'kb/tasks/held'`)
	require.NoError(t, err)
	gone, held, _, err = s.PurgeTrash(ctx, before, 0, audit)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone, "the lease ran out: the pass after takes it")
	assert.Zero(t, held)
	assert.Equal(t, int64(1), count(t, db, `SELECT count(*) FROM audit_log WHERE action = 'concept.purge' AND path = 'tasks/held'`))
}

// The listing answers a concept in the trash whose path is live again — a write took the path under another key —
// as one the restore answers the conflict to: LiveAgain. No door makes the state to-day (a key never changes), so
// the key is the test's own statement.
func TestTheListingSaysALiveConceptStandsOnThePath(t *testing.T) {
	s, db := storeAndDB(t)
	ctx := t.Context()
	b := seedOrStore(t, s, "kb")
	seedChunkedConcept(t, s, b, "old/one")
	_, err := s.TrashConcept(ctx, b.ID, "old/one", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE concepts SET key = 'kb/old/one-before' WHERE key = 'kb/old/one' AND deleted_at IS NOT NULL`)
	require.NoError(t, err)
	seedChunkedConcept(t, s, b, "old/one")

	page, err := s.ListTrash(ctx, b.ID, store.TrashCursor{}, 0)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	assert.Equal(t, "old/one", page.Rows[0].Path)
	assert.True(t, page.Rows[0].LiveAgain, "a live concept stands on its path")
}

// seedOrStore makes a bundle through the store, as the suite does, for a test outside the suite's package.
func seedOrStore(t *testing.T, r store.Store, slug string) *store.Bundle {
	t.Helper()
	b, err := r.UpsertBundle(t.Context(), slug, slug, "", "0.3", []byte(`{}`))
	require.NoError(t, err)
	return b
}

// seedChunkedConcept stores a note with a chunk, through the one write, and gives the result.
func seedChunkedConcept(t *testing.T, r store.Store, b *store.Bundle, path string) store.UpsertConceptResult {
	t.Helper()
	in := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Title: "A note", Status: "stable", Content: path}
	res, err := r.UpsertConceptIn(t.Context(), in, b, "seeder", store.WriteOptions{Chunks: []store.ChunkInput{{Heading: "H", Text: "the text of a chunk"}}})
	require.NoError(t, err)
	return res
}

// linkTheConcept writes a concept again with a link to target, as a file's link is stored.
func linkTheConcept(t *testing.T, r store.Store, b *store.Bundle, path, target string) {
	t.Helper()
	in := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Title: "A note", Status: "stable", Content: path + " again"}
	_, err := r.UpsertConceptIn(t.Context(), in, b, "seeder", store.WriteOptions{Links: []store.LinkInput{{Kind: "relates", Path: target}}})
	require.NoError(t, err)
}

// seedOpenTask stores an open Task and gives its id.
func seedOpenTask(t *testing.T, r store.Store, b *store.Bundle, path string) int64 {
	t.Helper()
	in := &store.Concept{BundleID: b.ID, Path: path, Type: "Task", Title: "A task", Status: "open", Content: "---\ntype: Task\nstatus: open\n---\nA task"}
	res, err := r.UpsertConceptIn(t.Context(), in, b, "seeder", store.WriteOptions{})
	require.NoError(t, err)
	return res.ID
}
