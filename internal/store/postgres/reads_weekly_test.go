package postgres_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/store/storetest"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// weekOfReads is the week the tests of the record name for their reads: a Monday.
var weekOfReads = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

// The suite of the record of a week over the PostgreSQL store.
func TestSuiteReadsWeekly(t *testing.T) {
	storetest.ReadsWeekly(t, newEmptyStore)
}

// A concept's delete takes its rows of the weeks with it: the foreign key of the record, as concept_reads's. The
// purge of the trash deletes the row of a concept as this does; what hangs under it goes, and nothing else does.
func TestReadsWeeklyGoWithTheConcept(t *testing.T) {
	db := testdb.NewPG(t).DB(t)
	for _, extension := range []string{"vector", "pg_textsearch"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err, extension)
	}
	r, err := postgres.New(t.Context(), db)
	require.NoError(t, err)
	ctx := t.Context()
	b, err := r.UpsertBundle(ctx, "ops", "ops", "", "0.3", nil)
	require.NoError(t, err)
	write := func(path string) int64 {
		body := "# " + path
		sum := sha256.Sum256([]byte(body))
		res, err := r.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: "stable", Body: body,
			Content: body, ContentHash: hex.EncodeToString(sum[:])}, b, "ann", store.WriteOptions{})
		require.NoError(t, err, path)
		return res.ID
	}
	a, c := write("a"), write("c")
	require.NoError(t, r.GrowReads(ctx, []store.ReadDelta{{ConceptID: a, Opened: 1}, {ConceptID: c, Opened: 1}}, weekOfReads))
	_, err = db.ExecContext(ctx, `DELETE FROM concepts WHERE id = $1`, a)
	require.NoError(t, err)
	var left int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM concept_reads_weekly`).Scan(&left))
	require.Equal(t, 1, left, "the row of the concept deleted is gone, the other stands")
	// The week before the one read is not measured (it is earlier than the record's first): c is in the answer;
	// asked against its own week, a document read the same would be in no row of a list of documents read more.
	rows, stood, err := r.ReadsGrowth(ctx, weekOfReads, weekOfReads.AddDate(0, 0, -7), 0, 10, nil)
	require.NoError(t, err)
	require.Equal(t, store.WeeksStanding{First: weekOfReads, Stands: true}, stood)
	require.Len(t, rows, 1, "the concept deleted is in no row; its row went with it")
	require.Equal(t, "c", rows[0].Path)
}
