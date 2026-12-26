package capsa

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// wakePending takes a wake when one waits, and says whether it did: without blocking.
func wakePending(wakes <-chan struct{}) bool {
	select {
	case <-wakes:
		return true
	default:
		return false
	}
}

// A write that carries audit rows wakes the change feed's reader: the event streams read the feed when
// there is something to read. A write the store refused wakes nobody — it wrote no row, and the feed
// holds nothing new. A failure at the commit or after it wakes still: an outcome the store could not
// know may have landed, and the readers then read the truth and the truth alone.
func TestAWriteWakesTheChangeFeed(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase}, nil)
	require.NoError(t, srv.Start(context.Background(), st, slog.New(slog.DiscardHandler)))
	_, tok, err := srv.svc.Tokens().CreateToken(t.Context(), "test", "feed", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	for wakePending(srv.feed.Wake()) { // what the start and the token wrote
	}
	base, err := srv.svc.Changes(t.Context(), tok, nil, "", 0)
	require.NoError(t, err)
	head := base.Next

	_, _, err = srv.svc.PutConcept(t.Context(), tok, "kb", "wakes/one", "---\ntype: Note\n---\nalpha beta\n")
	require.NoError(t, err)
	require.True(t, wakePending(srv.feed.Wake()), "the write woke the reader")

	_, _, err = srv.svc.PutConcept(t.Context(), tok, "kb", "wakes/two", "---\ntype: Note\n---\nalpha beta\n", service.ExpectVersion(7))
	require.ErrorIs(t, err, service.ErrVersionConflict)
	require.False(t, wakePending(srv.feed.Wake()), "a refused write wakes nobody: it wrote no row, and the feed holds nothing new")
	page, err := srv.svc.Changes(t.Context(), tok, &head, "", 0)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1, "the feed holds the first write alone: the refused one wrote no row")
}
