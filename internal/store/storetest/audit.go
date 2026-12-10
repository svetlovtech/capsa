package storetest

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The literals of the audit log's tests: an actor, a delete, and the path of a note.
const (
	actorAnn            = "ann"
	actionConceptDelete = "concept.delete"
	pathNotesA          = "notes/a"
)

// writeAuditer is a store that writes a concept's row on its own. No package outside the store calls it, so it is
// in no interface: both stores have it.
type writeAuditer interface {
	WriteAudit(ctx context.Context, a store.AuditRow, c *store.Concept, res store.UpsertConceptResult) error
}

// Audit is the suite of the audit log's rows: a row on its own, a concept write's row, and the numbers many
// writers leave.
func Audit(t *testing.T, newStore Factory) {
	t.Helper()

	// An audit row on its own is one transaction: the first row makes the head 1. A detail that is nil is an
	// empty object.
	t.Run("a row on its own is read back with its detail", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		before := time.Now()
		require.NoError(t, r.Audit(ctx, "", actorImport, "bundle.import", "", pathNotesA, nil))

		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(1), head)
		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, int64(1), entries[0].ID, "the row's id is its seq")
		assert.Equal(t, actorImport, entries[0].Actor)
		assert.Equal(t, "bundle.import", entries[0].Action)
		assert.Equal(t, pathNotesA, entries[0].Path)
		assert.JSONEq(t, `{}`, string(entries[0].Detail))
		assert.WithinDuration(t, before, entries[0].CreatedAt, time.Second, "the server's clock")

		// With a bundle: the row carries its id and its slug, looked up.
		b := seedBundle(t, r, "kb")
		require.NoError(t, r.Audit(ctx, "tok-1", actorAnn, actionConceptPut, b.ID, pathNotesA, json.RawMessage(`{"changed":true,"version":2}`)))
		changes, _, err := r.Changes(ctx, 1, 10, nil)
		require.NoError(t, err)
		require.Len(t, changes, 1)
		assert.Equal(t, store.Change{Cursor: 2, At: changes[0].At, Kind: actionConceptPut, Actor: actorAnn, TokenID: "tok-1",
			Bundle: "kb", Path: pathNotesA, Version: 2}, changes[0])

		// A bundle that is gone names itself in the detail.
		require.NoError(t, r.Audit(ctx, "", store.ScopeAdmin, "bundle.delete", "00000000-0000-0000-0000-00000000dead", "", json.RawMessage(`{"slug":"old"}`)))
		changes, _, err = r.Changes(ctx, 2, 10, nil)
		require.NoError(t, err)
		require.Len(t, changes, 1)
		assert.Equal(t, store.Change{Cursor: 3, At: changes[0].At, Kind: "bundle.delete", Actor: store.ScopeAdmin, Bundle: pathOld}, changes[0])
	})

	// WriteAudit is a concept write's row on its own: the detail carries what the concept write adds — created,
	// changed, the version after the write and the content hash — beside the caller's own.
	t.Run("a concept write's row carries its detail", func(t *testing.T) {
		s := newStore(t)
		r, ok := s.(writeAuditer)
		require.True(t, ok, "the store writes a concept's row on its own")
		ctx := t.Context()
		b := seedBundle(t, s, "kb")
		c := &store.Concept{ID: 7, BundleID: b.ID, Path: pathNotesA, ContentHash: "h1"}
		res := store.UpsertConceptResult{ID: 7, Changed: true, Created: true, Version: 1}
		require.NoError(t, r.WriteAudit(ctx, store.AuditRow{TokenID: tokenTok, Actor: actorAnn, Action: actionConceptPut, Extra: map[string]any{"heading": "N"}}, c, res))

		entries, err := s.RecentAudit(ctx, 1)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.JSONEq(t, `{"created":true,"changed":true,"version":1,"hash":"h1","heading":"N"}`, string(entries[0].Detail))
		changes, _, err := s.Changes(ctx, 0, 10, nil)
		require.NoError(t, err)
		require.Len(t, changes, 1)
		assert.Equal(t, store.Change{Cursor: 1, At: changes[0].At, Kind: actionConceptPut, Actor: actorAnn, TokenID: tokenTok,
			Bundle: "kb", Path: pathNotesA, Version: 1}, changes[0])
	})

	// Eight writers, twenty-five rows each, through the sender's retry: the numbers are distinct, and the set is
	// gapless 1…200 — the counter is the order, whatever the interleaving.
	t.Run("eight writers leave numbers without a gap", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		const writers, each = 8, 25
		var wg sync.WaitGroup
		errs := make(chan error, writers*each)
		start := make(chan struct{})
		for w := range writers {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				<-start
				for i := range each {
					if _, err := r.CreateToken(ctx, fmt.Sprintf("agent-%d-%d", w, i), fmt.Sprintf("hash-%d-%d", w, i), "mem_",
						[]string{store.ScopeRead}, nil, &store.AuditRow{Actor: actorAnn, Action: actionConceptPut, Extra: map[string]any{"changed": true}}); err != nil {
						errs <- err
					}
				}
			}(w)
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}

		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(writers*each), head)
		entries, err := r.AuditAfter(ctx, 0, writers*each+100)
		require.NoError(t, err)
		require.Len(t, entries, writers*each)
		for i, e := range entries {
			assert.Equal(t, int64(i+1), e.ID, "oldest first: distinct, and not one missing")
		}
	})
}
