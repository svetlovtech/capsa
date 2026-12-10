package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
)

// A prune deletes each concept in a transaction of its own. One that stops on an error has deleted the ones
// before: the feed is told of them, as it is told of a prune that ran whole.
func TestAPruneThatStopsTellsTheFeedOfWhatItDeleted(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	for _, path := range []string{"a", "b", "c"} {
		_, err := s.UpsertConceptIn(ctx, &store.Concept{
			BundleID: b.ID, Path: path, Type: "Note", Title: path, Status: "stable", Content: path, ContentHash: path,
		}, b, "cli", store.WriteOptions{Imported: true})
		require.NoError(t, err)
	}
	// The server refuses the row of the second concept's deletion: that transaction is rolled back whole.
	_, err = db.ExecContext(ctx, `CREATE FUNCTION refuse_second() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.path = 'b' THEN RAISE EXCEPTION 'refused'; END IF; RETURN NEW; END $$`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE TRIGGER refuse_second BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION refuse_second()`)
	require.NoError(t, err)

	sig := feedsignal.New()
	s.SetWake(sig)
	gone, kept, err := s.DeleteConceptsNotIn(ctx, b.ID, nil, &store.AuditRow{Actor: "cli", Action: "concept.delete"})
	require.Error(t, err, "the second deletion is refused")
	assert.Equal(t, int64(1), gone, "the first is deleted, and stands")
	assert.Equal(t, int64(0), kept)
	select {
	case <-sig.Wake():
	case <-ctx.Done():
		t.Fatal("the feed was not told of the deleted concept")
	}
	_, err = s.GetConceptOf(ctx, b, "a")
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = s.GetConceptOf(ctx, b, "b")
	require.NoError(t, err, "a refused deletion leaves its concept")
}
