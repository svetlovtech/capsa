package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/storetest"
)

// The family of the connections, over the PostgreSQL store.
func TestSuiteConnections(t *testing.T) {
	storetest.Connections(t, newEmptyStore)
}

// A write of a connection that commits its audit row wakes the feed's reader, as every such write does: the make,
// a change and a drop — and a pass's cursor that lands with a row. A pass that changed nothing, one whose write
// another replica's refused and a write the server refuses wake nobody: nothing of the feed changed.
func TestAConnectionWriteThatCommitsItsRowWakesTheFeed(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", nil)
	require.NoError(t, err)
	sig := feedsignal.New()
	s.SetWake(sig)
	due := time.Now().Add(time.Hour)

	told := func(what string) {
		t.Helper()
		select {
		case <-sig.Wake():
		case <-ctx.Done():
			t.Fatalf("the feed was not told of %s", what)
		}
	}
	silent := func(what string) {
		t.Helper()
		select {
		case <-sig.Wake():
			t.Fatalf("the feed was told of %s, which changed nothing of it", what)
		default:
		}
	}

	made, err := s.CreateConnection(ctx, &store.Connection{BundleID: b.ID, Provider: "gdrive", Title: "Papers", Root: "folder-1",
		MaxMB: 20, NextPassAt: due, State: store.ConnectionActive}, `{"refresh_token":"fixture"}`,
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	told("the make")

	_, err = s.UpdateConnection(ctx, made.ID, made, "", store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionUpdate})
	require.NoError(t, err)
	told("the change")

	row := store.AuditRow{Actor: "worker:connections", Action: store.ActionConnectionSync}
	landed, err := s.ConnectionSynced(ctx, made.ID, "", "page-1", due, &row, nil)
	require.NoError(t, err)
	require.True(t, landed)
	told("the pass that changed something")

	_, err = s.ConnectionSynced(ctx, made.ID, "page-1", "page-2", due, nil, nil)
	require.NoError(t, err)
	_, err = s.ConnectionSynced(ctx, made.ID, "", "page-9", due, &row, nil)
	require.NoError(t, err)
	silent("a pass without a row and one another replica's write refused")

	require.NoError(t, s.DeleteConnection(ctx, made.ID, store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionDelete}))
	told("the drop")
}
