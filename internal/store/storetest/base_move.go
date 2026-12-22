package storetest

// The suite of a base's move into a database of its own: what the two logs hold after it.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// AHome answers the home's store, its connection string and the opener of a database of the same server.
type AHome func(tb testing.TB) (store.Store, string, store.OpenDatabase)

// BaseMove runs the suite of a move. The move's row stands in both logs under ONE number — the home's next at the
// move, read under the audit's lock there and given to the row the base's database writes — so a cursor of either
// log goes on from the move, and the next write of each log takes its own one past it.
func BaseMove(t *testing.T, home AHome) {
	t.Helper()

	t.Run("a moved base's row stands in both logs under one number", func(t *testing.T) {
		homeStore, homeURL, open := home(t)
		ctx := t.Context()

		// A base with a concept, written through the store: its creation's row and the concept's are the home's log.
		b, err := homeStore.CreateBundle(ctx, "moved", "Moved", "", "0.3", nil,
			&store.AuditRow{Actor: "cli:test", Action: store.ActionBundleCreate})
		require.NoError(t, err)
		sum := sha256.Sum256([]byte("a body"))
		_, err = homeStore.UpsertConceptIn(ctx, &store.Concept{BundleID: b.ID, Path: "notes/a", Type: typeNote, Status: okf.StatusStable,
			Title: "A", Body: "a body", Content: "a body", ContentHash: hex.EncodeToString(sum[:])}, b, "cli:test",
			store.WriteOptions{Audit: &store.AuditRow{Actor: "cli:test", Action: store.ActionConceptPut}})
		require.NoError(t, err)
		before, err := homeStore.AuditHead(ctx)
		require.NoError(t, err)
		require.Equal(t, int64(2), before, "the base's two rows are the home's log")

		moved, err := homeStore.MigrateBase(ctx, b, homeURL, open, store.AuditRow{Actor: "cli:migrate", Action: store.ActionBundleMigrate})
		require.NoError(t, err)
		head := before + 1
		assert.Equal(t, head, moved.Head, "the move's row takes one past the home's head")

		// The same row in both logs, under that number: the action, the actor and the slug as the path.
		base, err := open(ctx, moved.Database)
		require.NoError(t, err)
		here, err := homeStore.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, here, 1, "the home keeps of the base's log the move's row alone")
		there, err := base.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, there, 3, "the base's database holds the base's two rows and the move's")
		assert.Equal(t, int64(2), there[1].ID, "the base's rows stand in its database under their numbers")
		assert.Equal(t, store.ActionConceptPut, there[1].Action)
		assert.Equal(t, store.ActionBundleCreate, there[2].Action)
		theRow := func(row *store.AuditEntry, log string) {
			assert.Equal(t, head, row.ID, log)
			assert.Equal(t, store.ActionBundleMigrate, row.Action, log)
			assert.Equal(t, "cli:migrate", row.Actor, log)
			assert.Equal(t, "moved", row.Path, log)
		}
		theRow(&here[0], "the home's log")
		theRow(&there[0], "the base's log")
		assert.JSONEq(t, string(here[0].Detail), string(there[0].Detail), "the detail is the same in both logs")
		var detail map[string]any
		require.NoError(t, json.Unmarshal(here[0].Detail, &detail))
		assert.Equal(t, "moved", detail["slug"])
		assert.Equal(t, moved.Database, detail["database"])
		assert.Contains(t, detail, "rows")

		// The feed of each log answers the move once — under that number, with no path; a row the feed shows says
		// changed.
		for _, log := range []struct {
			name string
			st   store.Store
		}{{"the home's", homeStore}, {"the base's", base}} {
			page, feed, err := log.st.Changes(ctx, head-1, 10, nil)
			require.NoError(t, err)
			assert.Equal(t, head, feed, log.name)
			if assert.Len(t, page, 1, log.name) {
				assert.Equal(t, store.Change{Cursor: head, At: page[0].At, Kind: store.ActionBundleMigrate, Actor: "cli:migrate",
					Bundle: "moved"}, page[0], log.name)
			}
		}

		// The next write of each log takes one past the move's row: the base's in its database, the home's its own.
		require.NoError(t, base.Audit(ctx, "", "cli:test", store.ActionConceptPut, b.ID, "notes/a", json.RawMessage(`{}`)))
		after, err := base.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, head+1, after, "the base's next number is one past the move's")
		require.NoError(t, homeStore.Audit(ctx, "", "cli:test", store.ActionTokenCreate, "", "", json.RawMessage(`{}`)))
		after, err = homeStore.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, head+1, after, "the home's next is one past the move's too: the base's row is no number of the home's")
	})
}
