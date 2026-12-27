package postgres_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
)

// The wake of a row of the audit log written by Audit — a row of its own: a login's, refused or made, or an
// import's summary. A row the change feed shows wakes its readers; a row of another action is the audit log's
// alone and wakes nobody: a reader woken for it would find no row of the feed.

func TestTheAuditRowOfALoginWakesNobody(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	sig := feedsignal.New()
	s.SetWake(sig)
	// A login refused by the throttle: the row the login writes, with the reason and the peer.
	err := s.Audit(ctx, "", "", store.ActionSessionLogin, "", "", json.RawMessage(`{"reason":"throttled","peer":"192.0.2.1"}`))
	require.NoError(t, err)
	require.False(t, wakeArrived(sig), "the audit row of a refused login woke the feed")
	// A login made: the row of its session, of the same action.
	err = s.Audit(ctx, "", "user:alice", store.ActionSessionLogin, "", "", nil)
	require.NoError(t, err)
	require.False(t, wakeArrived(sig), "the audit row of a login made woke the feed")
	// A row the change feed shows: an import's, under its bundle.
	b, err := s.UpsertBundle(ctx, "kb", "Knowledge", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	err = s.Audit(ctx, "", "cli:import", store.ActionBundleImport, b.ID, "/dir", json.RawMessage(`{"concepts":1}`))
	require.NoError(t, err)
	require.True(t, wakeArrived(sig), "a row the change feed shows did not wake the feed")
	require.False(t, wakeArrived(sig), "one row woke the feed once")
}
