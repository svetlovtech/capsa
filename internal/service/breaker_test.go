package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// stub is an embeddings server a test rules: answering a vector along the axis of each text's place, held until
// the client gives up (hung), or refusing with a status. It counts its requests.
type stub struct {
	*httptest.Server
	calls  atomic.Int64
	hung   atomic.Bool
	status atomic.Int64
	// release lets the held requests end at the test's end: a client that gave up does not end its server's.
	release chan struct{}
}

func newStub(t *testing.T) *stub {
	t.Helper()
	s := &stub{release: make(chan struct{})}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		if st := s.status.Load(); st != 0 {
			w.WriteHeader(int(st))
			return
		}
		if s.hung.Load() {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-s.release:
			}
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			v := make([]float32, store.VectorDim)
			v[i] = 1
			data = append(data, map[string]any{"index": i, "embedding": v})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(func() { close(s.release); s.Close() })
	return s
}

// breakerFixture is a service over two concepts, its provider the stub behind a short timeout, and the breaker's
// clock in the test's hand: the pause is crossed by moving the clock, never by waiting.
type breakerFixture struct {
	*stub
	svc    *Service
	writer *store.Token
	clock  atomic.Int64
	// began is the fixture's hour.
	began time.Time
}

func newBreakerFixture(t *testing.T, timeout time.Duration) *breakerFixture {
	t.Helper()
	f := &breakerFixture{stub: newStub(t)}
	f.began = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	f.clock.Store(f.began.UnixNano())
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: f.URL, Model: "m", Dim: store.VectorDim, Timeout: timeout, Attempts: 1})
	require.NoError(t, err)
	f.svc = New(teststore.Store(t), emb, slog.New(slog.DiscardHandler), Config{})
	f.svc.search.breakers.now = func() time.Time { return time.Unix(0, f.clock.Load()) }
	f.writer = token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	for path, body := range map[string]string{"a": "canary one", "b": "canary two"} {
		_, _, err := f.svc.PutConcept(t.Context(), f.writer, "kb", path, "---\ntype: Note\n---\n"+body+"\n")
		require.NoError(t, err)
	}
	return f
}

// search is one hybrid search of the fixture's word, as long as it took.
func (f *breakerFixture) search(t *testing.T) (*Result, time.Duration) {
	t.Helper()
	began := time.Now()
	res, err := f.svc.Search(t.Context(), f.writer, &Query{Text: "canary", Bundle: "kb"})
	require.NoError(t, err)
	return res, time.Since(began)
}

// A provider that ran out of its time is not asked again inside the pause: the search that met the failure waits
// for it and the words answer; the next one, inside the pause, answers at once and the server is asked nothing —
// the hybrid, the vector mode and a write's near alike. After the pause the provider is asked again, and a
// recovered one closes the breaker.
func TestASearchDoesNotAskAProviderThatTimedOutInsideThePause(t *testing.T) {
	f := newBreakerFixture(t, 300*time.Millisecond)

	// A provider that answers inside its timeout is never cut: every search asks it and both legs answer.
	for range 2 {
		res, _ := f.search(t)
		assert.Equal(t, modeHybrid, res.Mode)
		assert.Empty(t, res.Fallback)
	}
	calls := f.calls.Load()
	assert.Positive(t, calls, "every search asked the server")

	// The provider is silent: the search waits for its timeout, and the words answer with the provider's failure.
	f.hung.Store(true)
	f.clock.Add(10 * time.Second.Nanoseconds())
	res, took := f.search(t)
	assert.Equal(t, modeFTS, res.Mode)
	assert.Equal(t, "embedding provider failed: embed 0..1 of 1 with m: embeddings API: timeout", res.Fallback)
	assert.GreaterOrEqual(t, took, 150*time.Millisecond, "the search waited for the provider")
	assert.Equal(t, calls+1, f.calls.Load())
	open := f.svc.Embeddings()
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerOpen, Failures: 1,
		Since: f.began.Add(10 * time.Second).Format(time.RFC3339), LastError: "embed 0..1 of 1 with m: embeddings API: timeout"}, open)

	// Inside the pause: at once, the breaker's reason, and the server is asked nothing.
	f.clock.Add(5 * time.Second.Nanoseconds())
	res, took = f.search(t)
	assert.Less(t, took, 100*time.Millisecond, "no wait: the provider is not asked")
	assert.Equal(t, modeFTS, res.Mode)
	assert.Equal(t, "embedding provider not asked: it failed 5 s ago (embed 0..1 of 1 with m: embeddings API: timeout); asked again in 55 s", res.Fallback)
	assert.Equal(t, calls+1, f.calls.Load(), "the server is asked nothing")

	// The vector mode by name and a write's near take the same road.
	res, _ = f.search(t)
	vec, err := f.svc.Search(t.Context(), f.writer, &Query{Text: "canary", Bundle: "kb", Mode: ModeVector})
	require.NoError(t, err)
	assert.Equal(t, modeFTS, vec.Mode)
	assert.Equal(t, res.Fallback, vec.Fallback)
	near, err := f.svc.NearOf(t.Context(), f.writer, "kb", "a")
	require.NoError(t, err)
	assert.Equal(t, modeFTS, near.Mode)
	assert.Equal(t, "embedding provider not asked: it failed 5 s ago (embed 0..1 of 1 with m: embeddings API: timeout); asked again in 55 s", near.Fallback)
	assert.Equal(t, calls+1, f.calls.Load(), "the server is asked nothing")

	// The pause is over and the provider answers: it is asked, and the hybrid answers whole.
	f.hung.Store(false)
	f.clock.Store(f.began.Add(80 * time.Second).UnixNano())
	res, _ = f.search(t)
	assert.Equal(t, modeHybrid, res.Mode)
	assert.Empty(t, res.Fallback)
	assert.Equal(t, calls+2, f.calls.Load(), "the provider was asked once more")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
}

// After the pause one request asks the provider again: a provider still silent opens the breaker for a new
// pause, and the count of the failures in a row stands.
func TestABreakerHalfOpenAsksOnceAndOpensAgainOnAFailure(t *testing.T) {
	f := newBreakerFixture(t, 100*time.Millisecond)
	f.hung.Store(true)
	res, _ := f.search(t)
	assert.Equal(t, modeFTS, res.Mode)
	assert.Contains(t, res.Fallback, "embedding provider failed")

	// The pause is over: the one request asks, waits for the timeout, and the breaker opens again.
	f.clock.Add(providerPause.Nanoseconds())
	calls := f.calls.Load()
	res, _ = f.search(t)
	assert.Equal(t, modeFTS, res.Mode)
	assert.Contains(t, res.Fallback, "embedding provider failed", "the request that asked met the failure")
	assert.Equal(t, calls+1, f.calls.Load())
	st := f.svc.Embeddings()
	assert.Equal(t, breakerOpen, st.Breaker)
	assert.EqualValues(t, 2, st.Failures)

	// Inside the new pause nothing is asked again.
	res, _ = f.search(t)
	assert.Equal(t, "embedding provider not asked: it failed 0 s ago (embed 0..1 of 1 with m: embeddings API: timeout); asked again in 300 s", res.Fallback)
	assert.Equal(t, calls+1, f.calls.Load())
}

// The pause grows with the failures in a row: sixty seconds after the first, five minutes after the second, the cap
// of fifteen minutes from the third on — and the reason says when the provider is asked again. A success closes
// the breaker, and the next failure's pause is sixty seconds again.
func TestTheBreakersPauseGrowsWithTheFailuresInARow(t *testing.T) {
	f := newBreakerFixture(t, 100*time.Millisecond)
	f.hung.Store(true)
	const failure = "(embed 0..1 of 1 with m: embeddings API: timeout)"
	_, _ = f.search(t)
	assert.EqualValues(t, 1, f.svc.Embeddings().Failures)

	// The pause of one failure is over: the probe asks, fails, and the second failure's pause is five minutes.
	f.clock.Store(f.began.Add(providerPause).UnixNano())
	res, _ := f.search(t)
	assert.Contains(t, res.Fallback, "embedding provider failed", "the probe asked the provider")
	assert.EqualValues(t, 2, f.svc.Embeddings().Failures)
	f.clock.Add(299 * time.Second.Nanoseconds())
	calls := f.calls.Load()
	res, _ = f.search(t)
	assert.Equal(t, "embedding provider not asked: it failed 299 s ago "+failure+"; asked again in 1 s", res.Fallback)
	assert.Equal(t, calls, f.calls.Load(), "inside the five minutes the server is asked nothing")

	// The third failure: sixty seconds times five twice is more than the cap, and the cap stands.
	f.clock.Add(time.Second.Nanoseconds())
	_, _ = f.search(t)
	assert.EqualValues(t, 3, f.svc.Embeddings().Failures)
	f.clock.Add((maxProviderPause - time.Second).Nanoseconds())
	res, _ = f.search(t)
	assert.Equal(t, "embedding provider not asked: it failed 899 s ago "+failure+"; asked again in 1 s", res.Fallback)
	f.clock.Add(time.Second.Nanoseconds())
	_, _ = f.search(t)
	assert.EqualValues(t, 4, f.svc.Embeddings().Failures, "a fourth failure in a row")
	f.clock.Add(14 * time.Minute.Nanoseconds())
	res, _ = f.search(t)
	assert.Equal(t, "embedding provider not asked: it failed 840 s ago "+failure+"; asked again in 60 s", res.Fallback)

	// The provider answers: the breaker closes, and the pause of the next failure is sixty seconds again.
	f.hung.Store(false)
	f.clock.Add(time.Minute.Nanoseconds())
	res, _ = f.search(t)
	assert.Equal(t, modeHybrid, res.Mode)
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
	f.hung.Store(true)
	_, _ = f.search(t)
	f.clock.Add(59 * time.Second.Nanoseconds())
	res, _ = f.search(t)
	assert.Equal(t, "embedding provider not asked: it failed 59 s ago "+failure+"; asked again in 1 s", res.Fallback)
}

// While the one request after the pause is with the provider, the ones beside it are refused and their reason says
// so — never a number.
func TestWhileTheProbeIsWithTheProviderTheReasonSaysSo(t *testing.T) {
	f := newBreakerFixture(t, 100*time.Millisecond)
	f.hung.Store(true)
	_, _ = f.search(t)
	f.clock.Add(providerPause.Nanoseconds())
	b := f.svc.search.breakers
	_, skip := b.ask(t.Context())
	require.Nil(t, skip, "the one request after the pause goes through")
	_, beside := b.ask(t.Context())
	require.NotNil(t, beside, "the ones beside it are refused until it returns")
	assert.Contains(t, beside.Error(), "; one request is with the provider now")
	b.record(nil)
	_, skip = b.ask(t.Context())
	assert.Nil(t, skip, "the probe's answer lets the next request through")
}

// A probe asks the provider once, and a closed breaker's ask keeps the client's attempts: three, as the
// configuration has them, with the backoff between them.
func TestAProbeAsksTheProviderOnceAndAClosedBreakersAskKeepsTheAttempts(t *testing.T) {
	f := newBreakerFixture(t, 50*time.Millisecond)
	three, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: f.URL, Model: "m", Dim: store.VectorDim, Timeout: 50 * time.Millisecond, Attempts: 3})
	require.NoError(t, err)
	f.svc.embed = three
	f.hung.Store(true)

	// The breaker is closed: the client asks three times.
	before := f.calls.Load()
	res, closed := f.search(t)
	assert.Contains(t, res.Fallback, "embedding provider failed")
	assert.Equal(t, before+3, f.calls.Load(), "a closed breaker's ask keeps the client's attempts")

	// The pause is over: the probe asks once, and the backoff between attempts is not waited.
	f.clock.Add(providerPause.Nanoseconds())
	calls := f.calls.Load()
	res, probe := f.search(t)
	assert.Contains(t, res.Fallback, "embedding provider failed", "the probe asked the provider")
	assert.Equal(t, calls+1, f.calls.Load(), "the probe asked once")
	assert.EqualValues(t, 2, f.svc.Embeddings().Failures)
	assert.Less(t, probe, time.Second, "one attempt")
	t.Logf("a closed breaker's ask with three attempts took %s; the probe's one attempt took %s", closed, probe)
}

// A write's embedding asks the breaker as a search does: inside the pause the concept is stored, nothing is asked
// and its chunks stay pending — the state of a write without a provider; the worker's pass asks nothing inside the
// pause, and after it is the probe: one ask, the chunks stored, the breaker closed. A failure on a write opens the
// breaker for the search beside it.
func TestAWriteAsksTheBreakerAndItsChunksWaitForTheWorker(t *testing.T) {
	f := newBreakerFixture(t, 100*time.Millisecond)
	pending, err := f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, pending, "the fixture's concepts are embedded")

	// The provider fails on a search: the breaker opens.
	f.hung.Store(true)
	_, _ = f.search(t)
	calls := f.calls.Load()
	f.clock.Add(5 * time.Second.Nanoseconds())

	// Inside the pause: a write is stored and the server is asked nothing; the worker's pass ends at its first batch.
	_, _, err = f.svc.PutConcept(t.Context(), f.writer, "kb", "c", "---\ntype: Note\n---\ncanary three\n")
	require.NoError(t, err, "a write is stored whatever the breaker says")
	assert.Equal(t, calls, f.calls.Load(), "the write asked nothing")
	pending, err = f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Positive(t, pending, "the write's chunks wait for their vector")
	step, err := f.svc.IndexPending(t.Context(), 100)
	require.Error(t, err, "the pass ends at the batch the breaker refused")
	assert.Contains(t, err.Error(), "embedding provider not asked: it failed 5 s ago")
	assert.Zero(t, step.Sent)
	assert.Equal(t, calls, f.calls.Load(), "the pass asked nothing")

	// The pause is over: the worker's pass is the probe — one ask — and the chunks are stored; the breaker closes.
	f.hung.Store(false)
	f.clock.Store(f.began.Add(80 * time.Second).UnixNano())
	step, err = f.svc.IndexPending(t.Context(), 100)
	require.NoError(t, err)
	assert.Equal(t, pending, step.Embedded)
	assert.Equal(t, calls+1, f.calls.Load(), "the probe asked once")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
	pending, err = f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, pending)

	// A failure on a write is the breaker's: the provider is asked by the write, and the search beside it is not.
	f.hung.Store(true)
	calls = f.calls.Load()
	_, _, err = f.svc.PutConcept(t.Context(), f.writer, "kb", "d", "---\ntype: Note\n---\ncanary four\n")
	require.NoError(t, err)
	assert.Equal(t, calls+1, f.calls.Load(), "the write asked the provider")
	assert.Equal(t, breakerOpen, f.svc.Embeddings().Breaker)
	res, took := f.search(t)
	assert.Equal(t, modeFTS, res.Mode)
	assert.Equal(t, calls+1, f.calls.Load(), "the search asked nothing")
	assert.Less(t, took, 100*time.Millisecond, "no wait: the provider is not asked")
}

// A refusal that comes back as long as the configuration stands — a 400 — leaves the breaker closed: the
// provider is asked again on the next search, and answers as it always did.
func TestARefusalThatRepeatsLeavesTheBreakerClosed(t *testing.T) {
	f := newBreakerFixture(t, time.Second)
	f.status.Store(http.StatusBadRequest)
	calls := f.calls.Load()
	for range 2 {
		res, _ := f.search(t)
		assert.Equal(t, modeFTS, res.Mode)
		assert.Equal(t, "embedding provider failed: embed 0..1 of 1 with m: embeddings API status 400", res.Fallback)
	}
	assert.Equal(t, calls+2, f.calls.Load(), "the provider is asked on every search")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
}

// A provider that is slow inside its timeout is never cut, and nothing of it stands in the breaker's state.
func TestAProviderSlowInsideItsTimeoutIsNeverCut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[` + axis(store.VectorDim) + `]}]}`))
	}))
	t.Cleanup(srv.Close)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: srv.URL, Model: "m", Dim: store.VectorDim, Timeout: 5 * time.Second, Attempts: 1})
	require.NoError(t, err)
	svc := New(teststore.Store(t), emb, slog.New(slog.DiscardHandler), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "a", "---\ntype: Note\n---\ncanary one\n")
	require.NoError(t, err)
	for range 2 {
		res, err := svc.Search(t.Context(), writer, &Query{Text: "canary", Bundle: "kb"})
		require.NoError(t, err)
		assert.Equal(t, modeHybrid, res.Mode)
		assert.Empty(t, res.Fallback)
	}
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, svc.Embeddings())
}

// axis is a vector of n floats along the first axis, as JSON.
func axis(n int) string {
	b := make([]byte, 0, 2*n)
	for i := range n {
		if i > 0 {
			b = append(b, ',')
		}
		if i == 0 {
			b = append(b, '1')
			continue
		}
		b = append(b, '0')
	}
	return string(b)
}

// The classes of the two falls to the words: the breaker's and the provider's; the store's failure is neither.
func TestProviderFallNamesItsClass(t *testing.T) {
	at := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	reason, class, ok := providerFall(&breakerError{since: at, pause: providerPause, short: "embeddings API: timeout", now: func() time.Time { return at.Add(3 * time.Second) }})
	require.True(t, ok)
	assert.Equal(t, "embedding provider not asked: it failed 3 s ago (embeddings API: timeout); asked again in 57 s", reason)
	// The pause over, the one request with the provider: the reason says that, and never a number.
	reason, _, ok = providerFall(&breakerError{since: at, pause: providerPause, short: "embeddings API: timeout", now: func() time.Time { return at.Add(time.Minute) }, probing: true})
	require.True(t, ok)
	assert.Equal(t, "embedding provider not asked: it failed 60 s ago (embeddings API: timeout); one request is with the provider now", reason)
	assert.Equal(t, fallbackProviderSkipped, class)
	reason, class, ok = providerFall(providerError{errors.New("embeddings API: timeout")})
	require.True(t, ok)
	assert.Equal(t, "embedding provider failed: embeddings API: timeout", reason)
	assert.Equal(t, fallbackProviderFailed, class)
	_, _, ok = providerFall(errors.New("vector search: down"))
	assert.False(t, ok, "the store's failure is answered as it is")
}

// Without a provider the answer is configured alone; a nil service answers the same as one without.
func TestEmbeddingsAnswersConfiguredAloneWithoutAProvider(t *testing.T) {
	svc := New(teststore.Store(t), nil, slog.New(slog.DiscardHandler), Config{})
	assert.Equal(t, EmbeddingsHealth{}, svc.Embeddings())
	var none *Service
	assert.Equal(t, EmbeddingsHealth{}, none.Embeddings())
}

// A call the caller cancelled does not open the breaker: the exchange comes back as a transport error, which
// record counted through IsDown, while the reason of record says a caller's cancellation is not the provider's
// failure. The state stands as it was, the next ask is let through, and the provider reads healthy.
func TestACallTheCallerCancelledLeavesTheBreakerClosed(t *testing.T) {
	s := newStub(t)
	s.hung.Store(true)
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: s.URL, Model: "m", Dim: store.VectorDim, Timeout: 5 * time.Second, Attempts: 1})
	require.NoError(t, err)
	b := newBreaker()
	ctx, cancel := context.WithCancel(context.Background())
	_, skip := b.ask(ctx)
	require.Nil(t, skip, "a closed breaker asks")
	errc := make(chan error, 1)
	go func() {
		_, err := emb.Embed(ctx, []string{"canary"}, embed.Query)
		errc <- err
	}()
	require.Eventually(t, func() bool { return s.calls.Load() == 1 }, time.Second, time.Millisecond, "the exchange is with the server")
	cancel() // the caller gives up while the server hangs
	select {
	case err := <-errc:
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		b.record(err)
	case <-time.After(10 * time.Second):
		t.Fatal("Embed did not answer the cancellation")
	}
	_, skip = b.ask(t.Context())
	assert.Nil(t, skip, "the breaker did not open: the next ask goes to the provider")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, b.state())
}
