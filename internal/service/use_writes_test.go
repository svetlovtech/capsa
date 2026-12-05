package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A search and an inbox call send no awaited request (step H1b; ANSWERS.md,
// "Awaited writes and the write-ahead log's interval"). Both end with writes
// that record use — a row of the query log (a search alone) and the token's
// `last_used_at` — and a write that records use is never awaited
// (store/doc.go, "A sequence of requests"): an awaited one costs a flush
// interval of the write-ahead log on every call, 100 ms at the server's
// default — measured 2026-12-05, a search 78.5 ms p50 against 12.9. The
// transport reads X-Helix-Await-Durable on every write that leaves; a read
// carries none. What writes knowledge still ends awaited: a put is the
// control.
func TestSearchAndInboxSendNoAwaitedWrite(t *testing.T) {
	svc, tr := newModeService(t)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/n1", "---\ntype: Note\n---\nA note on the harbour beacon.")
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), writer, "kb", "A note on the beacon, remembered by an agent.")
	require.NoError(t, err)

	t.Run("a put ends awaited, the control", func(t *testing.T) {
		tr.take()
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/n2", "---\ntype: Note\n---\nAnother note.")
		require.NoError(t, err)
		awaited, _ := split(tr.take())
		assert.Len(t, awaited, 1, "a write of knowledge ends awaited")
	})

	t.Run("memory_search", func(t *testing.T) {
		tr.take()
		_, err := svc.Search(t.Context(), writer, &Query{Text: "beacon", Bundle: "kb"})
		require.NoError(t, err)
		awaited, others := split(tr.take())
		assert.Empty(t, awaited, "a search sends no awaited request")
		assert.Len(t, others, 2, "the row of the query log and the token's touch, both unawaited")
	})

	t.Run("memory_inbox", func(t *testing.T) {
		tr.take()
		_, err := svc.Inbox(t.Context(), writer, "kb", 0, 10)
		require.NoError(t, err)
		awaited, others := split(tr.take())
		assert.Empty(t, awaited, "an inbox call sends no awaited request")
		assert.Len(t, others, 1, "the token's touch, unawaited")
	})
}
