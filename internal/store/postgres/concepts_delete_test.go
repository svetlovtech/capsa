package postgres_test

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// What the suite cannot seed through the interface: a lease on a task, whose methods are another family's, and a
// concept with no version on record. They are made by statements, and what the delete wrote is counted by
// statements too.
func TestPruneKeepsWhatALiveLeaseHoldsAndWhatNoImportGave(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)

	task := func(path string) int64 {
		c := &store.Concept{BundleID: b.ID, Path: path, Type: okf.TaskType, Status: okf.TaskOpen, Content: path, ContentHash: path}
		res, err := s.UpsertConceptIn(ctx, c, b, "cli", store.WriteOptions{
			Imported: true, Chunks: []store.ChunkInput{{Ord: 0, Text: "the task's"}},
		})
		require.NoError(t, err)
		return res.ID
	}
	task("a")
	held, free := task("tasks/held"), task("tasks/free")
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_token = 'holder-token', lease_until = now() + interval '60 seconds'
		WHERE id = ANY($1::bigint[])`, []int64{held, free})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_until = now() - interval '1 second' WHERE id = $1`, free)
	require.NoError(t, err)
	// A concept with no version on record: nothing says an import gave it.
	_, err = db.ExecContext(ctx, `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		VALUES ($1, 'bare', $2, 'Note', 'stable', 1, 'h', '{}'::jsonb, now(), now())`, b.ID, "kb/bare")
	require.NoError(t, err)

	missing, native, total, err := s.MissingConcepts(ctx, b.ID, []string{"tasks/held"})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a", "tasks/free"}, missing, "no lease is judged before the delete")
	assert.Equal(t, []string{"bare"}, native)
	assert.Equal(t, 3, total)

	audit := store.AuditRow{Actor: "importer", Action: "concept.delete"}
	deleted, kept, err := s.DeleteConceptsNotIn(ctx, b.ID, []string{"tasks/held"}, &audit)
	require.NoError(t, err)
	assert.Equal(t, int64(2), deleted, "a and the free task: its lease ran out")
	assert.Zero(t, kept)
	_, err = s.GetConcept(ctx, b.ID, "a")
	require.ErrorIs(t, err, store.ErrNotFound)

	// A delete takes nothing: what hangs under a trashed concept stays in place, and each has its row. The column
	// alone says it is in the trash.
	var chunks, versions, rows, inTrash int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM chunks), (SELECT count(*) FROM versions), (SELECT count(*) FROM audit_log),
		(SELECT count(*) FROM concepts WHERE deleted_at IS NOT NULL)`).
		Scan(&chunks, &versions, &rows, &inTrash))
	assert.Equal(t, 3, chunks, "a's, the free task's and the held task's: a delete takes none")
	assert.Equal(t, 3, versions, "the versions stay in place too")
	assert.Equal(t, 2, rows, "a row per trashed concept")
	assert.Equal(t, 2, inTrash, "a and the free task are in the trash; the held task is live")
	type entry struct {
		Path   string
		Detail []byte
	}
	var entries []entry
	rowsOf, err := db.QueryContext(ctx, `SELECT path, data->'detail' FROM audit_log ORDER BY seq`)
	require.NoError(t, err)
	defer func() { _ = rowsOf.Close() }()
	for rowsOf.Next() {
		var e entry
		require.NoError(t, rowsOf.Scan(&e.Path, &e.Detail))
		entries = append(entries, e)
	}
	require.NoError(t, rowsOf.Err())
	require.Len(t, entries, 2)
	assert.Equal(t, "a", entries[0].Path)
	assert.JSONEq(t, `{"deleted": true, "changed": true, "version": 1}`, string(entries[0].Detail))

	// The held task alone is a candidate now, and its live lease keeps it; the concept no version gave is none.
	deleted, kept, err = s.DeleteConceptsNotIn(ctx, b.ID, nil, nil)
	require.NoError(t, err)
	assert.Zero(t, deleted)
	assert.Equal(t, int64(1), kept, "the held task stays")
	_, err = s.GetConcept(ctx, b.ID, "tasks/held")
	require.NoError(t, err)
	_, err = s.GetConcept(ctx, b.ID, "bare")
	require.NoError(t, err)

	// Once its lease has run out, the held task goes.
	_, err = db.ExecContext(ctx, `UPDATE concepts SET lease_until = now() - interval '1 second' WHERE id = $1`, held)
	require.NoError(t, err)
	deleted, kept, err = s.DeleteConceptsNotIn(ctx, b.ID, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)
	assert.Zero(t, kept)
}

// storeWithItsDatabase is the suite's store on an empty database of its own, with the database open beside it:
// what a statement seeds, a statement reads back.
func storeWithItsDatabase(t *testing.T) (*postgres.Store, *sql.DB) {
	t.Helper()
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension); err != nil {
			t.Fatalf("the extension %s: %v", extension, err)
		}
	}
	s, err := postgres.New(t.Context(), db)
	if err != nil {
		t.Fatalf("the store on PostgreSQL: %v", err)
	}
	return s, db
}
