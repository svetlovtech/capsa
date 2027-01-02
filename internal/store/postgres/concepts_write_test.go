package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A write that names the version it read is refused over a concept trashed between the write's own read and its
// statement: the trash keeps the version, so the statement's guard on the version alone would let the write through
// and bring the concept back. Under RefusesTrashed the statement asks that the concept stand live as the read saw
// it, and a row in the trash answers the conflict of a concept that is not there. The read and the statement are
// held by hand on one connection, the way writeIn makes them, and the delete lands on a connection of its own; the
// hand-held write is rolled back either way.
func TestAChangedWriteNamingTheVersionIsRefusedOverAConceptTrashedAfterItsRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refuses bool
	}{
		{"a write that names the version", true},
		{"a write with no version of a caller's", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := storeOnItsDatabase(t)
			ctx := t.Context()
			b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
			require.NoError(t, err)
			_, err = s.UpsertConceptIn(ctx, &store.Concept{
				BundleID: b.ID, Path: "notes/a", Type: "Note", Title: "a", Status: "stable", Content: "one", ContentHash: "one",
			}, b, "cli", store.WriteOptions{})
			require.NoError(t, err)

			// The write's read, on the connection that will make its statement.
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			key := b.Slug + "/notes/a"
			stored, chunks, err := readStored(ctx, tx, key)
			require.NoError(t, err)
			require.NotNil(t, stored)

			// The delete lands after that read, on a connection of its own, and commits.
			_, err = s.TrashConcept(ctx, b.ID, "notes/a", store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
			require.NoError(t, err)

			// The statement, as the changed lane makes it.
			c := &store.Concept{
				BundleID: b.ID, Path: "notes/a", Type: "Note", Title: "a", Status: "stable", Content: "two", ContentHash: "two",
			}
			o := store.WriteOptions{ExpectedVersion: stored.Version, RefusesTrashed: tc.refuses, Audit: &store.AuditRow{Actor: "agent:ada", Action: store.ActionConceptPut}}
			_, _, paths := linkRows(key, o.Links)
			err = changeConcept(ctx, tx, c, stored, chunks, b.Slug, key, "agent:ada", o, conceptDataOf(c, paths), false, nil, "", s.writeRule())
			var version int
			var trashed bool
			require.NoError(t, tx.QueryRowContext(ctx, `SELECT version, deleted_at IS NOT NULL FROM concepts WHERE id = $1`, stored.ID).Scan(&version, &trashed))
			if !tc.refuses {
				// The guard on the version alone lets the write through, and it makes the concept live.
				require.NoError(t, err)
				assert.Equal(t, stored.Version+1, version)
				assert.False(t, trashed, "the statement brought it back")
				return
			}
			var conflict *store.VersionConflictError
			require.ErrorAs(t, err, &conflict)
			assert.Equal(t, stored.Version, conflict.Expected)
			assert.Zero(t, conflict.Stored, "the answer is the one of a concept that is not there")
			assert.ErrorIs(t, err, store.ErrNotFound)
			assert.Equal(t, stored.Version, version, "nothing was written")
			assert.True(t, trashed, "and the concept is where the delete put it")
		})
	}
}
