package store

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// quickRetry: five sends at most, the pauses as short as they come.
func quickRetry() helixdb.RetryPolicy {
	return helixdb.RetryPolicy{Attempts: 5, Base: time.Millisecond, Max: 2 * time.Millisecond}
}

// A resend is visible: the repository counts the requests it took, the sends
// that followed a conflict, and the writes that ended in ErrConflict — on
// the process, whatever the request (H1j).
func TestResendsAreCountedOnTheRepository(t *testing.T) {
	ctx := t.Context()
	conflict := answer{status: http.StatusConflict, code: codeTransactionConflict}

	t.Run("a write that commits at once: one send, no resend", func(t *testing.T) {
		c, seen := fakeServer(t)
		r := New(c)
		_, err := r.Send(ctx, tokenWrite())
		require.NoError(t, err)
		assert.Equal(t, ResendStats{Writes: 1}, r.Resends())
		assert.Len(t, *seen, 1)
	})

	t.Run("two conflicts, then a success: one write, two resends", func(t *testing.T) {
		c, seen := fakeServer(t, conflict, conflict)
		r := New(c)
		_, err := r.Send(ctx, tokenWrite())
		require.NoError(t, err)
		assert.Equal(t, ResendStats{Writes: 1, Resends: 2}, r.Resends())
		assert.Len(t, *seen, 3, "the sends: the first and one after each conflict")
	})

	t.Run("a conflict that outlives the attempts is typed, and counted", func(t *testing.T) {
		c, seen := fakeServer(t, conflict, conflict, conflict, conflict)
		r := New(c)
		r.retry = helixdb.RetryPolicy{Attempts: 4, Base: time.Millisecond, Max: 2 * time.Millisecond}
		_, err := r.Send(ctx, tokenWrite())
		var ce *ConflictError
		require.ErrorAs(t, err, &ce)
		require.ErrorIs(t, err, ErrConflict)
		assert.Equal(t, 4, ce.Attempts, "the sends the request was given")
		assert.Len(t, *seen, 4)
		assert.Equal(t, ResendStats{Writes: 1, Resends: 3, Exhausted: 1}, r.Resends())
	})

	t.Run("a request that cannot be built is not a write", func(t *testing.T) {
		c, seen := fakeServer(t)
		r := New(c)
		w := newWrite("mistake")
		w.Bind("x", nil) // the first building mistake: nothing is sent
		_, err := r.Send(ctx, w)
		require.Error(t, err)
		assert.Equal(t, ResendStats{}, r.Resends())
		assert.Empty(t, *seen)
	})

	t.Run("another error is a write with no resend", func(t *testing.T) {
		c, seen := fakeServer(t, answer{status: http.StatusInternalServerError, code: "internal_error"})
		r := New(c)
		_, err := r.Send(ctx, tokenWrite())
		require.Error(t, err)
		assert.Equal(t, ResendStats{Writes: 1}, r.Resends())
		assert.Len(t, *seen, 1)
	})
}

// ErrConflict after the last attempt is typed and says what the caller may
// do: nothing committed, and the same request can be sent again — a
// retryable answer, in the text an agent reads.
func TestErrConflictIsTypedAndRetryable(t *testing.T) {
	conflict := answer{status: http.StatusConflict, code: codeTransactionConflict}
	c, _ := fakeServer(t, conflict, conflict, conflict)
	r := New(c)
	r.retry = helixdb.RetryPolicy{Attempts: 3, Base: time.Millisecond, Max: time.Millisecond}
	_, err := r.Send(t.Context(), tokenWrite())
	require.Error(t, err)
	var ce *ConflictError
	require.ErrorAs(t, err, &ce)
	require.ErrorIs(t, err, ErrConflict)
	require.True(t, helixdb.IsConflict(ce.Err), "the server's answer is kept")
	require.NotErrorIs(t, err, ErrVersionConflict, "not a version: the caller need not read again")
	assert.Contains(t, err.Error(), "nothing written — it can be sent again")
	assert.Contains(t, err.Error(), "3 sends")
}

// The counters are the repository's under parallel writers: eight goroutines
// against a server that answers a conflict to the first send of every
// request — its body tells the sends of one request apart from another's —
// and a success to its second. What the server saw is what the repository
// counted: each request once, each resend once, and nothing exhausted.
func TestResendsHoldUnderParallelWriters(t *testing.T) {
	var answered atomic.Int64  // every request the server took
	var conflicts atomic.Int64 // the ones it answered with a conflict
	var mu sync.Mutex
	seen := map[string]bool{} // the bodies the server already answered once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/query" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		first := !seen[string(body)]
		seen[string(body)] = true
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if first {
			answered.Add(1)
			conflicts.Add(1)
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"transaction_conflict","msg":"fake","retryable":true}`))
			return
		}
		answered.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c, err := helixdb.New(srv.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	r := New(c)
	r.retry = quickRetry()

	const writers, each = 8, 5
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for range writers {
		wg.Go(func() {
			for range each {
				if _, err := r.Send(t.Context(), tokenWrite()); err != nil {
					errs <- err
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("a write failed: %v", err)
	}
	got := r.Resends()
	assert.Equal(t, int64(writers*each), got.Writes)
	assert.Equal(t, int64(writers*each), conflicts.Load(), "every request met a conflict once")
	assert.Equal(t, conflicts.Load(), got.Resends, "one resend after each conflict the server answered")
	assert.Zero(t, got.Exhausted)
	assert.Equal(t, answered.Load(), got.Writes+got.Resends, "every request the server saw is counted once")
}
