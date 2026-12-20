package postgres_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/okf"
)

// A result is the store's answer when it stands without an error. A write whose commit fails — a constraint
// trigger that waits for the commit raises there, the ledger's own way of a statement failing at it — answers
// nothing beside the error: whether the write landed is not read of a result, and nothing of it stays.
func TestAWriteWhoseCommitFailsAnswersNoResult(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	concept := func(path, text string) *store.Concept {
		return &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Status: okf.StatusStable, Content: text, ContentHash: text}
	}
	first, err := s.UpsertConceptIn(ctx, concept("notes/a", "one"), b, "editor", store.WriteOptions{})
	require.NoError(t, err)
	require.True(t, first.Changed)

	_, err = db.ExecContext(ctx, `CREATE FUNCTION refuse_at_the_commit() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'refused at the commit'; END $$;
		CREATE CONSTRAINT TRIGGER refused AFTER INSERT ON versions DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW EXECUTE FUNCTION refuse_at_the_commit()`)
	require.NoError(t, err)

	// A new path and a changed one: both write a version, and the trigger refuses the commit of each.
	for name, c := range map[string]*store.Concept{"a new path": concept("notes/b", "two"), "a changed path": concept("notes/a", "three")} {
		res, err := s.UpsertConceptIn(ctx, c, b, "editor", store.WriteOptions{})
		require.Error(t, err, name)
		var refused *postgres.Error
		require.ErrorAs(t, err, &refused, name)
		assert.Equal(t, "P0001", refused.SQLState, name)
		assert.Equal(t, store.UpsertConceptResult{}, res, name, "no result beside the error")
	}
	_, err = db.ExecContext(ctx, `DROP TRIGGER refused ON versions`)
	require.NoError(t, err)

	kept, err := s.GetConcept(ctx, b.ID, "notes/a")
	require.NoError(t, err)
	assert.Equal(t, 1, kept.Version, "the refused commit took the changed write back")
	assert.Equal(t, "one", kept.Content)
	_, err = s.GetConcept(ctx, b.ID, "notes/b")
	assert.ErrorIs(t, err, store.ErrNotFound, "the refused commit took the new one back")

	// The store answers as before once the commit stands.
	again, err := s.UpsertConceptIn(ctx, concept("notes/a", "three"), b, "editor", store.WriteOptions{})
	require.NoError(t, err)
	assert.Equal(t, store.UpsertConceptResult{ID: first.ID, Changed: true, Version: 2}, again)
}
