package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
)

// A write in a base's own database wakes the change feed's reader as a write in the home does: the signal
// Service.SetWake carries is on the store the registry opened for the base, and the write pings it as it commits.
// Before, the home's store alone had the signal, and such a write reached a stream at its next heartbeat.
func TestAWriteInABaseDatabaseWakesTheFeed(t *testing.T) {
	svc, _, _, _, _ := twoLogs(t)
	// The base's store stands open since the writes above; closed, it is opened again by the write below — as a
	// server's is after its wire, the signal set before any store of a base was.
	require.NoError(t, svc.CloseBaseStores())
	sig := feedsignal.New()
	svc.SetWake(sig)
	pinged := func() bool {
		select {
		case <-sig.Wake():
			return true
		default:
			return false
		}
	}
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, w := range []struct{ slug, path, log string }{
		{"home-base", "notes/woken", "the home's database"},
		{"ops", "notes/woken", "the base's own database"},
	} {
		_, _, err := svc.PutConcept(t.Context(), writer, w.slug, w.path, noteOf(w.slug, w.path))
		require.NoError(t, err)
		assert.True(t, pinged(), "a write in "+w.log+" pinged the wake")
	}
}
