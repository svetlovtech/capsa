package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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
// the client gives up (hung), or refusing with a status. It counts its requests. A request carrying stopChunk —
// the text the model cannot take — is refused with marker's status, or held while hungMarker stands.
type stub struct {
	*httptest.Server
	calls  atomic.Int64
	hung   atomic.Bool
	status atomic.Int64
	// marker is the status answered to a request carrying stopChunk while it is not zero.
	marker atomic.Int64
	// hungMarker holds a request carrying stopChunk until the client gives up.
	hungMarker atomic.Bool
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
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(stopChunk)) {
			if s.hungMarker.Load() {
				select {
				case <-r.Context().Done():
				case <-s.release:
				}
				return
			}
			if st := s.marker.Load(); st != 0 {
				w.WriteHeader(int(st))
				return
			}
		}
		if s.hung.Load() {
			select {
			case <-r.Context().Done():
			case <-s.release:
			}
			return
		}
		var req struct {
			// A text's request carries strings and a picture's carries objects: the count alone is read.
			Input []json.RawMessage `json:"input"`
		}
		_ = json.Unmarshal(body, &req)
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
	// picture is the path of the fixture's picture, under a model that takes them.
	picture string
}

func newBreakerFixture(t *testing.T, timeout time.Duration) *breakerFixture {
	t.Helper()
	return newBreakerFixtureOf(t, timeout, "m")
}

// newBreakerFixtureOf is the fixture under the model named — one that takes pictures serves the pictures' step —
// over two concepts embedded by their writes.
func newBreakerFixtureOf(t *testing.T, timeout time.Duration, model string) *breakerFixture {
	t.Helper()
	f := &breakerFixture{stub: newStub(t)}
	f.began = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	f.clock.Store(f.began.UnixNano())
	emb, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: f.URL, Model: model, Dim: store.VectorDim, Timeout: timeout, Attempts: 1})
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

// newPictureBreakerFixture is the fixture under a model that takes pictures, its file store a directory of the
// test's own, with one picture uploaded and waiting for the pass. The stub answers a picture's request as a text's:
// a vector a picture, counted with every request.
func newPictureBreakerFixture(t *testing.T, timeout time.Duration) *breakerFixture {
	t.Helper()
	f := newBreakerFixtureOf(t, timeout, "pplx-embed-v2-context-0.6b")
	f.svc.SetFileDir(t.TempDir())
	f.picture = uploadPicture(t, f.svc)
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
	_, skip, _ := b.ask(t.Context())
	require.Nil(t, skip, "the one request after the pause goes through")
	_, beside, _ := b.ask(t.Context())
	require.NotNil(t, beside, "the ones beside it are refused until it returns")
	assert.Contains(t, beside.Error(), "; one request is with the provider now")
	b.record(nil)
	_, skip, _ = b.ask(t.Context())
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

// The pictures' step asks the breaker as a text's batch does: the breaker opened by a search's failure, a picture
// pending, the pass inside the pause — the image provider is asked zero times, the picture still waits, and the pass
// ends with the breaker's reason. After the pause the pass is the probe: one ask, the picture stored, the breaker
// closed.
func TestAPicturesStepAsksTheBreakerAndItsPicturesWait(t *testing.T) {
	f := newPictureBreakerFixture(t, 100*time.Millisecond)

	// The provider fails on a search: the breaker opens.
	f.hung.Store(true)
	_, _ = f.search(t)
	before := f.calls.Load()
	f.clock.Add(5 * time.Second.Nanoseconds())

	// Inside the pause: the step is refused before a byte is read, and the picture stays as the upload left it.
	pass, err := f.svc.IndexPass(t.Context(), 8)
	require.Error(t, err)
	reason := err.Error()
	_, refused := errors.AsType[*breakerError](err)
	assert.True(t, refused, "the pass's error is the breaker's: %v", err)
	assert.Contains(t, err.Error(), "index images: embedding provider not asked: it failed 5 s ago (")
	assert.Contains(t, err.Error(), "embeddings API: timeout); asked again in 55 s")
	assert.Zero(t, pass.Images+pass.ImagesUnembedded, "nothing stored, nothing judged")
	assert.Equal(t, before, f.calls.Load(), "the image provider was asked zero times")
	a := assetState(t, f.svc, f.picture)
	assert.Equal(t, store.AssetRead, a.State, "the picture still waits for the pass")
	assert.Nil(t, a.EmbeddedAt)
	st, err := f.svc.Stats(t.Context())
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{"waiting": 1}, st.ImagesUnembeddedBy)
	t.Logf("a refused pictures' step: the provider was asked %d times before the pass and %d after; the pass answers: %s",
		before, f.calls.Load(), reason)

	// The pause is over and the provider answers: the pass is the probe — one ask, the picture stored, the breaker closed.
	f.hung.Store(false)
	f.clock.Store(f.began.Add(80 * time.Second).UnixNano())
	pass, err = f.svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.Images)
	assert.Equal(t, before+1, f.calls.Load(), "the probe asked the image provider once")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
	a = assetState(t, f.svc, f.picture)
	assert.Equal(t, store.AssetEmbedded, a.State)
	assert.Empty(t, a.Unembedded)
}

// Under the probe every image request is one attempt, as a text's is: a client of three attempts asks the provider
// once a request — the batch and the picture alone — and the step's error opens the breaker again, its failures in a
// row grown; the picture stays pending. The provider answering at the next pause ends the step well, and the record
// of a good end closes the breaker.
func TestAProbeOfThePicturesStepAsksOnceARequestAndRecordsTheStepsEnd(t *testing.T) {
	f := newPictureBreakerFixture(t, 50*time.Millisecond)
	three, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: f.URL, Model: "pplx-embed-v2-context-0.6b",
		Dim: store.VectorDim, Timeout: 50 * time.Millisecond, Attempts: 3})
	require.NoError(t, err)

	// The provider fails on a search: the breaker opens.
	f.hung.Store(true)
	_, _ = f.search(t)
	before := f.calls.Load()

	// The pause is over: the pictures' step is the probe, with a client of three attempts. The provider is still
	// silent, and each of the step's two requests is asked once.
	f.svc.embed = three
	f.clock.Add(providerPause.Nanoseconds())
	pass, err := f.svc.IndexPass(t.Context(), 8)
	require.Error(t, err)
	assert.Equal(t, before+2, f.calls.Load(), "the batch and the picture alone, one attempt each")
	assert.Equal(t, embed.ClassTimeout, pass.class())
	assert.Equal(t, 1, pass.Failed, "counted as refused, once")
	open := f.svc.Embeddings()
	assert.Equal(t, breakerOpen, open.Breaker, "the step's error is the breaker's")
	assert.EqualValues(t, 2, open.Failures, "the failures in a row grow")
	assert.Equal(t, store.AssetRead, assetState(t, f.svc, f.picture).State, "the picture still waits")
	t.Logf("the probe with three attempts configured: the provider was asked %d times before the pass and %d after", before, f.calls.Load())

	// The second pause is over and the provider answers: the probe asks once, the picture is stored, and the good end
	// is recorded — the breaker closes.
	f.hung.Store(false)
	f.clock.Add(pauseFor(2).Nanoseconds())
	pass, err = f.svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 1, pass.Images)
	assert.Equal(t, before+3, f.calls.Load(), "one ask")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
	assert.Equal(t, store.AssetEmbedded, assetState(t, f.svc, f.picture).State)
}

// A database with no picture to send asks the breaker nothing and records nothing — as a text's batch with no chunk
// pending: a pass with nothing to embed ends well while the breaker stands open, and a breaker whose pause is over
// stays for the search's probe, which asks the provider once. Were the step to record a good end without an ask, the
// worker's pass would close the breaker on nothing at every pause's end, and the search would pay the provider's
// three attempts again.
func TestAPassWithNoPictureToSendAsksTheBreakerNothing(t *testing.T) {
	f := newBreakerFixtureOf(t, 100*time.Millisecond, "pplx-embed-v2-context-0.6b")
	f.hung.Store(true)
	_, _ = f.search(t)
	before := f.calls.Load()

	// Inside the pause and after it: the pass ends well, asks nothing, and the breaker stays as the search left it.
	for _, step := range []time.Duration{5 * time.Second, providerPause} {
		f.clock.Add(step.Nanoseconds())
		pass, err := f.svc.IndexPass(t.Context(), 8)
		require.NoError(t, err)
		assert.Zero(t, pass.Images+pass.ImagesUnembedded+pass.Embedded)
		assert.Equal(t, before, f.calls.Load(), "nothing to embed: the provider is asked nothing")
		assert.Equal(t, breakerOpen, f.svc.Embeddings().Breaker)
	}

	// The pause is over: the search is the probe — one ask — and a provider answering closes the breaker.
	f.hung.Store(false)
	res, _ := f.search(t)
	assert.Equal(t, modeHybrid, res.Mode)
	assert.Equal(t, before+1, f.calls.Load(), "the probe asked once")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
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
	reason, class, ok := providerFall(&breakerError{who: "embedding provider", with: "provider", since: at, pause: providerPause, short: "embeddings API: timeout", now: func() time.Time { return at.Add(3 * time.Second) }})
	require.True(t, ok)
	assert.Equal(t, "embedding provider not asked: it failed 3 s ago (embeddings API: timeout); asked again in 57 s", reason)
	// The pause over, the one request with the provider: the reason says that, and never a number.
	reason, _, ok = providerFall(&breakerError{who: "embedding provider", with: "provider", since: at, pause: providerPause, short: "embeddings API: timeout", now: func() time.Time { return at.Add(time.Minute) }, probing: true})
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
	b := newBreaker("embedding provider", "provider", embed.IsDown)
	ctx, cancel := context.WithCancel(context.Background())
	_, skip, _ := b.ask(ctx)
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
	_, skip, _ = b.ask(t.Context())
	assert.Nil(t, skip, "the breaker did not open: the next ask goes to the provider")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, b.state())
}

// A caller that read the state before the pause and won the probe's seat after a failed probe recorded a new
// failure is a request beside that probe, not it: skip reads the state again once the seat is won and refuses
// inside the pause that record opened — the seat back, so the next probe is not lost.
func TestSkipReReadsTheStateOnceTheProbeSeatIsWon(t *testing.T) {
	b := newBreaker("embedding provider", "provider", embed.IsDown)
	base := time.Unix(1_800_000_000, 0)
	after := base.Add(providerPause).Add(time.Second)
	var reads atomic.Int64
	// The clock sits between the first read of the state and the seat's CAS: its first answer stands after the
	// pause, and while it is read the failed probe's record lands — a second failure in the row, the breaker
	// open again from the hour the clock answers. Every later read stands inside that pause.
	b.now = func() time.Time {
		if reads.Add(1) == 1 {
			b.failures.Store(2)
			b.last.Store(after.UnixNano())
		}
		return after
	}
	b.failures.Store(1)
	b.last.Store(base.UnixNano())

	skip, probe := b.skip()
	require.NotNil(t, skip, "refused inside the pause the failed probe opened")
	assert.False(t, probe, "the caller is no probe")
	assert.False(t, b.probing.Load(), "the seat is given back")
	assert.EqualValues(t, 2, skip.failures, "the refusal carries the state as it is now, not as it was first read")
	assert.Equal(t, pauseFor(2), skip.pause)
	// The seat is back, so the refusal names the pause the failed probe opened — the pause's seconds left,
	// never an active probe.
	assert.Contains(t, skip.Error(), "asked again in ")
	assert.NotContains(t, skip.Error(), "one request is with")
}

// A chunk the provider refuses alone — a 400 to the request that carries it, and it is its batch's one text —
// ends no pass: counted refused, it stays pending, and the pass goes on to the pictures on its database and to
// the database after it. The 400 is no failure the breaker reads as down: it stays closed.
func TestAPassGoesOnPastAChunkRefusedAlone(t *testing.T) {
	s := newStub(t)
	s.marker.Store(http.StatusBadRequest)
	client, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: s.URL, Model: "pplx-embed-v2-context-0.6b", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	svc := New(home, client, slog.New(slog.DiscardHandler),
		Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	svc.SetFileDir(t.TempDir())
	ctx := t.Context()
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	kb, err := svc.CreateBundle(ctx, "agent", "kb", "Knowledge", "")
	require.NoError(t, err)
	// One chunk carrying the marker: refused at its write too, it waits alone in its batch, the first of the listing.
	_, _, err = svc.PutConcept(ctx, writer, "kb", "poison", "---\ntype: Note\ntitle: Poison\n---\n"+paragraph(t, stopChunk)+"\n")
	require.NoError(t, err)
	uploadPicture(t, svc)
	// A base after it in the walk, its database its own, with a chunk waiting for the pass: written as without a
	// provider.
	own, err := svc.CreateBundle(ctx, "agent", "own", "Own", "")
	require.NoError(t, err)
	for _, b := range []*store.Bundle{kb, own} {
		t.Cleanup(func() {
			_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.DatabaseName(b.ID, b.Slug)+`" WITH (FORCE)`)
		})
	}
	provider := svc.embed
	svc.embed = nil
	_, _, err = svc.PutConcept(ctx, writer, "own", "note", "---\ntype: Note\ntitle: Note\n---\n"+paragraph(t, "")+"\n")
	require.NoError(t, err)
	svc.embed = provider

	pass, err := svc.IndexPass(ctx, 8)
	require.NoError(t, err, "a chunk refused alone ends no pass")
	assert.Equal(t, 1, pass.Failed, "the refused chunk is counted, once")
	assert.Equal(t, []string{"poison"}, pass.FailedPaths)
	assert.Error(t, pass.First)
	assert.Equal(t, 1, pass.Embedded, "the base's chunk, in the database after the refused one's")
	assert.Equal(t, 1, pass.Images, "the picture, on the refused chunk's database, after it")
	assert.Equal(t, 3, pass.Sent, "the refused chunk, the picture and the base's chunk")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, svc.Embeddings(), "a 400 is not down")
	pending, err := svc.PendingChunks(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, pending, "the refused chunk alone still waits")
}

// A batch with one chunk that times out and the rest answered opens no breaker: the provider answered the rest,
// one chunk is its own case, and the breaker hears the provider's verdict once the batch's outcome is known —
// never the batch's error, which the client's split had narrowed to that chunk. A following ask is not refused.
func TestABatchWithOneChunkThatTimesOutOpensNoBreaker(t *testing.T) {
	s := newStub(t)
	s.hungMarker.Store(true)
	client, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: s.URL, Model: "m", Dim: store.VectorDim,
		Timeout: 200 * time.Millisecond, Attempts: 1})
	require.NoError(t, err)
	svc, _ := newService(t, client)
	poisonBundle(t, svc)

	pass, err := svc.IndexPass(t.Context(), 8)
	require.NoError(t, err)
	assert.Equal(t, 7, pass.Sent)
	assert.Equal(t, 6, pass.Embedded, "the rest stored")
	assert.Equal(t, 1, pass.Failed, "the one that ran out of its time, refused")
	assert.Equal(t, []string{"b"}, pass.FailedPaths)
	assert.Equal(t, embed.ClassTimeout, pass.class())
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, svc.Embeddings())
	_, skip, _ := svc.breakers().ask(t.Context())
	assert.Nil(t, skip, "a following ask is not refused")
}

// A probe of the breaker asks the batch once. The breaker opened by three failures in a row and its pause over
// by the clock, the pass is the probe: one call for the batch as it stands, and a provider that fails every
// request ends the step at once — the breaker hears the batch's error, the chunks stay pending, and none is asked
// for alone. The client's split stands inside that one call (a request that ran out of time has its batch halved,
// the one-attempt mark notwithstanding): a timeout costs the leftmost path's requests, seven for sixty-four,
// where the closed breaker's batch costs fifteen — seven and eight alone, as to-day; a status that can change
// costs one request, where the closed batch costs nine.
func TestAProbeOfTheBreakerAsksTheBatchOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		hung   bool
		status int
		// closed and probe are the requests a closed breaker's failing batch of sixty-four asks, and the probe's.
		closed, probe int64
		// class is the class the probe's pass leaves behind: the batch's error, as the status keeps it.
		class embed.FailureClass
	}{
		{name: "timeout", hung: true, closed: 15, probe: 7, class: embed.ClassTimeout},
		{name: "status", status: http.StatusServiceUnavailable, closed: 9, probe: 1, class: embed.ClassOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBreakerFixture(t, 50*time.Millisecond)
			failing := func(on bool) {
				f.hung.Store(on && tc.hung)
				if on && !tc.hung {
					f.status.Store(int64(tc.status))
				} else {
					f.status.Store(0)
				}
			}
			// Sixty-four chunks waiting for the pass, one concept's: written as without a provider.
			provider := f.svc.embed
			f.svc.embed = nil
			var body strings.Builder
			body.WriteString("---\ntype: Note\ntitle: Wide\n---\n")
			for range 64 {
				body.WriteString(paragraph(t, "") + "\n")
			}
			_, _, err := f.svc.PutConcept(t.Context(), f.writer, "kb", "wide", body.String())
			require.NoError(t, err)
			f.svc.embed = provider
			pending, err := f.svc.PendingChunks(t.Context())
			require.NoError(t, err)
			require.Equal(t, 64, pending)

			// Three failures in a row, each after the pause before it: the breaker is open, its pause fifteen minutes.
			failing(true)
			for n := int64(1); n <= 3; n++ {
				_, _ = f.search(t)
				st := f.svc.Embeddings()
				assert.Equal(t, breakerOpen, st.Breaker)
				assert.Equal(t, n, st.Failures)
				f.clock.Add(pauseFor(n).Nanoseconds())
			}

			// The pause is over: the pass is the probe. The batch is asked once, the step ends with its error, and
			// the breaker hears it — nothing is asked alone, nothing stored, nothing counted refused.
			before := f.calls.Load()
			pass, err := f.svc.IndexPass(t.Context(), 64)
			require.Error(t, err, "a refused batch ends the probe's step")
			assert.Equal(t, tc.probe, f.calls.Load()-before, "the probe's requests")
			assert.Equal(t, 64, pass.Sent)
			assert.Zero(t, pass.Embedded+pass.Failed, "nothing stored, nothing asked alone")
			assert.Equal(t, tc.class, f.svc.ProviderFailure(), "the status keeps the class of the pass's end")
			st := f.svc.Embeddings()
			assert.Equal(t, breakerOpen, st.Breaker, "the batch's error opens the breaker again")
			assert.EqualValues(t, 4, st.Failures)
			pending, err = f.svc.PendingChunks(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 64, pending, "the batch stays pending")
			t.Logf("the probe under a provider that fails by %s: %d requests, the step's error", tc.name, f.calls.Load()-before)

			// The provider answers and a search closes the breaker; failing again, the closed breaker's batch
			// splits and asks alone as to-day.
			failing(false)
			f.clock.Add(pauseFor(4).Nanoseconds())
			_, _ = f.search(t)
			require.Equal(t, breakerClosed, f.svc.Embeddings().Breaker)
			failing(true)
			before = f.calls.Load()
			_, err = f.svc.IndexPass(t.Context(), 64)
			require.Error(t, err)
			assert.Equal(t, tc.closed, f.calls.Load()-before, "the closed breaker's batch: the split and the alone path")
			assert.Equal(t, breakerOpen, f.svc.Embeddings().Breaker)
			t.Logf("the closed breaker's batch under a provider that fails by %s: %d requests", tc.name, f.calls.Load()-before)
		})
	}
}

// A probe answered with a refusal that is not the provider's down — a 400, a chunk the model would not take — is
// the provider answering: the outage is over, the breaker stands closed, and the next pass asks the batch on the
// closed path, where the one-by-one counts the refused chunks while the pass goes on. The refused chunks stay
// pending, and nothing is blocked behind them.
func TestAProbeAnsweredWithARefusalReleasesTheBreaker(t *testing.T) {
	f := newBreakerFixture(t, 50*time.Millisecond)
	// Sixty-four chunks waiting for the pass, one concept's: written as without a provider.
	provider := f.svc.embed
	f.svc.embed = nil
	var body strings.Builder
	body.WriteString("---\ntype: Note\ntitle: Wide\n---\n")
	for range 64 {
		body.WriteString(paragraph(t, "") + "\n")
	}
	_, _, err := f.svc.PutConcept(t.Context(), f.writer, "kb", "wide", body.String())
	require.NoError(t, err)
	f.svc.embed = provider
	pending, err := f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	require.Equal(t, 64, pending)

	// One failure of the provider's down opens the breaker, and the pause passes on the clock.
	f.status.Store(int64(http.StatusServiceUnavailable))
	_, _ = f.search(t)
	require.Equal(t, breakerOpen, f.svc.Embeddings().Breaker)
	f.clock.Add(providerPause.Nanoseconds())

	// The pass is the probe: the batch asked once, refused with a 400 — not down. The pass ends with the
	// batch's error and the breaker stands closed: the next ask is no probe.
	f.status.Store(http.StatusBadRequest)
	before := f.calls.Load()
	pass, err := f.svc.IndexPass(t.Context(), 64)
	require.Error(t, err, "the refused batch ends the probe's step")
	assert.Equal(t, int64(1), f.calls.Load()-before, "the probe's one request")
	assert.Equal(t, 64, pass.Sent)
	assert.Equal(t, embed.ClassRefused, f.svc.ProviderFailure(), "the status keeps the class of the pass's end")
	st := f.svc.Embeddings()
	assert.Equal(t, breakerClosed, st.Breaker, "a refusal that is not down is the provider answering: the outage is over")
	assert.Zero(t, st.Failures)
	pending, err = f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 64, pending, "the batch stays pending")

	// The next pass asks on the closed path: the batch, then the chunks one by one, each refused — and
	// the breaker stays closed, a 400 opening nothing.
	before = f.calls.Load()
	_, err = f.svc.IndexPass(t.Context(), 64)
	require.Error(t, err)
	assert.Equal(t, int64(1+indexProbe), f.calls.Load()-before, "the closed path: the batch and the one-by-one")
	assert.Equal(t, breakerClosed, f.svc.Embeddings().Breaker)
}

// cutAsItAnswered is the fixture's provider as a pass sees it when the caller's cut lands as the provider's
// answer does: the answer is the provider's own, and the caller's context is done before it returns.
type cutAsItAnswered struct {
	embed.Provider
	cancel context.CancelFunc
}

func (c *cutAsItAnswered) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	vecs, err := c.Provider.Embed(ctx, texts, kind)
	c.cancel()
	return vecs, err
}

// A probe the caller cuts — the contract of a pass cut short. A cut before any refusal says nothing: the pass
// names no refusal, the class kept before it stands, and the breaker heard no verdict. A refusal the provider
// answered before the cut landed — a 503, and the context done as the answer reaches the pass — was the
// provider's: the pass ends with the batch's error, names its class, and the breaker counts the refusal.
func TestAProbeTheCallerCutsNamesARefusalBeforeTheCutAlone(t *testing.T) {
	f := newBreakerFixture(t, 5*time.Second)
	// Sixty-four chunks waiting for the pass, one concept's: written as without a provider.
	provider := f.svc.embed
	f.svc.embed = nil
	var body strings.Builder
	body.WriteString("---\ntype: Note\ntitle: Wide\n---\n")
	for range 64 {
		body.WriteString(paragraph(t, "") + "\n")
	}
	_, _, err := f.svc.PutConcept(t.Context(), f.writer, "kb", "wide", body.String())
	require.NoError(t, err)
	f.svc.embed = provider
	pending, err := f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	require.Equal(t, 64, pending)

	// One failure of the provider's down opens the breaker, and the pause passes on the clock. A class an
	// earlier pass kept stands for the status.
	f.status.Store(int64(http.StatusServiceUnavailable))
	_, _ = f.search(t)
	require.Equal(t, breakerOpen, f.svc.Embeddings().Breaker)
	f.clock.Add(providerPause.Nanoseconds())
	f.svc.providerFailure.Store(embed.ClassTimeout)

	// A cut before any refusal: the pass is the probe, the server holds its one request, and the caller gives
	// up. The pass ends with the cut, names no refusal, what was kept stands, and the breaker's state with it.
	f.status.Store(0)
	f.hung.Store(true)
	before := f.calls.Load()
	ctx, cancel := context.WithCancel(t.Context())
	type outcome struct {
		pass IndexResult
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		pass, err := f.svc.IndexPass(ctx, 64)
		done <- outcome{pass, err}
	}()
	require.Eventually(t, func() bool { return f.calls.Load() > before }, 5*time.Second, time.Millisecond, "the probe's request is with the server")
	cancel()
	got := <-done
	f.hung.Store(false)
	require.ErrorIs(t, got.err, context.Canceled)
	assert.NoError(t, got.pass.First, "a cut before any refusal names none")
	assert.Equal(t, embed.ClassTimeout, f.svc.ProviderFailure(), "a cut before any refusal keeps the class kept")
	st := f.svc.Embeddings()
	assert.Equal(t, breakerOpen, st.Breaker)
	assert.EqualValues(t, 1, st.Failures, "the cut is no verdict")

	// The pause passes again, the server answers 503, and the caller's context is done as the answer reaches the
	// pass: the refusal was the provider's, before the cut.
	f.clock.Add(providerPause.Nanoseconds())
	f.status.Store(int64(http.StatusServiceUnavailable))
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	f.svc.embed = &cutAsItAnswered{Provider: provider, cancel: cancel}
	before = f.calls.Load()
	pass, err := f.svc.IndexPass(ctx, 64)
	f.svc.embed = provider
	require.Error(t, err, "the refused batch ends the probe's step")
	assert.NotErrorIs(t, err, context.Canceled, "the error is the batch's — the provider's refusal — not the cut's")
	assert.Equal(t, int64(1), f.calls.Load()-before, "the probe's one request")
	assert.Equal(t, 64, pass.Sent)
	assert.Error(t, pass.First, "the refusal before the cut is the pass's first refusal")
	assert.Equal(t, embed.ClassOther, f.svc.ProviderFailure(), "the class of the 503: the provider refused before the cut")
	st = f.svc.Embeddings()
	assert.Equal(t, breakerOpen, st.Breaker, "a 503 is down: the breaker hears it")
	assert.EqualValues(t, 2, st.Failures)
	pending, err = f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 64, pending, "the batch stays pending")
}
