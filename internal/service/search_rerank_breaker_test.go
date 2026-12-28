package service

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/rerank"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The reranker's breaker: a reranker that fails in a way time can change is not asked for the embeddings' pauses,
// the leg's order answers at once with the pause's reason, and after the pause one probe asks — a success closes
// the breaker, a failure opens it for the longer pause. A 4xx leaves it closed. The clock is the test's, as the
// embeddings' breaker's is, and the embeddings' breaker never hears the reranker.

// rerankBreakerFixture is a service over three concepts with the test's reranker, the reranker's breaker clock in
// the test's hand: the pause is crossed by moving the clock, never by waiting.
type rerankBreakerFixture struct {
	svc   *Service
	token *store.Token
	clock atomic.Int64
	// began is the fixture's hour.
	began time.Time
}

func newRerankBreakerFixture(t *testing.T, rr rerank.Provider) *rerankBreakerFixture {
	t.Helper()
	client := teststore.Store(t)
	fake := embedtest.NewFake(store.VectorDim)
	seed := New(client, fake, slog.New(slog.DiscardHandler), Config{})
	writer := token(t, seed, store.ScopeWrite)
	for path, text := range map[string]string{"a": fixtureAlpha, "b": fixtureBeta, "c": "gamma"} {
		_, _, err := seed.PutConcept(t.Context(), writer, "kb", path, "---\ntype: Note\n---\n"+text+"\n")
		require.NoError(t, err)
	}
	f := &rerankBreakerFixture{began: time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)}
	f.clock.Store(f.began.UnixNano())
	f.svc = searchOver(client, fake, &Config{Reranker: rr, RerankCandidates: 20, RerankWords: true, RerankVector: true})
	f.svc.search.rerankBreaker.now = func() time.Time { return time.Unix(0, f.clock.Load()) }
	f.token = writer
	return f
}

// search is one search by the words — the leg the reranker orders by default.
func (f *rerankBreakerFixture) search(t *testing.T) (*Result, time.Duration) {
	t.Helper()
	began := time.Now()
	res, err := f.svc.Search(t.Context(), f.token, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: ModeWord})
	require.NoError(t, err)
	return res, time.Since(began)
}

// failures is the reranker's breaker count of the failures in a row.
func (f *rerankBreakerFixture) failures() int64 { return f.svc.search.rerankBreaker.failures.Load() }

// A reranker that times out is not asked again inside the pause: the search that met the failure answers the leg's
// order with the failure's reason; the next one, inside the pause, answers at once with the pause's and asks
// nothing. Each probe after a pause that fails opens the breaker for the longer one — three failures in a row,
// and inside the fifteen minutes the reranker is asked nothing. The embeddings' breaker stays closed through it.
func TestARerankerThatTimesOutIsNotAskedInsideThePause(t *testing.T) {
	rr := &fakeReranker{err: context.DeadlineExceeded}
	f := newRerankBreakerFixture(t, rr)
	const failure = "(rerank fake-reranker: context deadline exceeded)"

	// The leg's order as a server without the reranker answers it: the same hits, in the same order.
	plain, err := f.svc.Search(t.Context(), f.token, &Query{Text: fixtureAlphaBetaGamma, Bundle: "kb", Limit: 5, Mode: ModeWord, SkipRerank: true})
	require.NoError(t, err)
	res, _ := f.search(t)
	assert.Equal(t, modeFTS, res.Mode, "the leg's order stands")
	assert.Equal(t, "reranker failed: rerank fake-reranker: context deadline exceeded", res.Fallback)
	assert.Equal(t, "", res.Reranker)
	assert.Equal(t, 1, rr.calls)
	assert.EqualValues(t, 1, f.failures())

	// Inside the first pause: at once, the breaker's reason, and the reranker is asked nothing.
	f.clock.Add(5 * time.Second.Nanoseconds())
	res, _ = f.search(t)
	assert.Equal(t, modeFTS, res.Mode, "the mode stays the leg's")
	assert.Equal(t, "reranker not asked: it failed 5 s ago "+failure+"; asked again in 55 s", res.Fallback)
	assert.Equal(t, "", res.Reranker)
	assert.Equal(t, 1, rr.calls, "the reranker was asked nothing")
	require.Len(t, res.Hits, len(plain.Hits), "the leg's order, as it was ranked")
	for i := range plain.Hits {
		assert.Equal(t, plain.Hits[i].Path, res.Hits[i].Path, "hit %d", i)
		assert.Equal(t, plain.Hits[i].Score, res.Hits[i].Score, "hit %d", i)
	}

	// The pause is over: the one probe asks, fails, and the second failure's pause is five minutes.
	f.clock.Store(f.began.Add(providerPause).UnixNano())
	_, _ = f.search(t)
	assert.Equal(t, 2, rr.calls, "the probe asked once")
	assert.EqualValues(t, 2, f.failures())
	f.clock.Add(299 * time.Second.Nanoseconds())
	res, _ = f.search(t)
	assert.Equal(t, "reranker not asked: it failed 299 s ago "+failure+"; asked again in 1 s", res.Fallback)
	assert.Equal(t, 2, rr.calls, "inside the five minutes the reranker is asked nothing")

	// The third: the probe asks, fails, and the cap of fifteen minutes stands.
	f.clock.Add(time.Second.Nanoseconds())
	_, _ = f.search(t)
	assert.Equal(t, 3, rr.calls)
	assert.EqualValues(t, 3, f.failures())
	f.clock.Add(14 * time.Minute.Nanoseconds())
	res, _ = f.search(t)
	assert.Equal(t, "reranker not asked: it failed 840 s ago "+failure+"; asked again in 60 s", res.Fallback)
	assert.Equal(t, 3, rr.calls)

	// The reranker's failures are not the embeddings provider's.
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
}

// After the pause one probe asks the reranker: an answer closes the breaker, and the next search is reranked.
func TestTheRerankersBreakerClosesOnAProbeThatAnswers(t *testing.T) {
	rr := &fakeReranker{err: context.DeadlineExceeded}
	f := newRerankBreakerFixture(t, rr)
	_, _ = f.search(t)
	assert.EqualValues(t, 1, f.failures())

	// The pause is over: the probe asks, the reranker answers, and the breaker is closed.
	rr.err, rr.order = nil, []int{2, 0, 1}
	f.clock.Store(f.began.Add(providerPause).UnixNano())
	res, _ := f.search(t)
	assert.Equal(t, 2, rr.calls, "the probe asked once")
	assert.Equal(t, modeFTS+rerankSuffix, res.Mode)
	assert.Equal(t, "fake-reranker", res.Reranker)
	assert.Empty(t, res.Fallback)
	assert.Zero(t, f.failures(), "a success closes the breaker")
	require.Len(t, res.Hits, 3)
	assert.Equal(t, "c", res.Hits[0].Path, "the reranker's order is the answer's")

	// The breaker closed: the next search asks as the first one did.
	res, _ = f.search(t)
	assert.Equal(t, modeFTS+rerankSuffix, res.Mode)
	assert.Equal(t, 3, rr.calls)
}

// A refusal of the request — a 4xx — is not a failure time can change: the breaker stays closed, every search asks
// the reranker and answers the failure's reason as to-day.
func TestARefusedRerankerRequestLeavesTheBreakerClosed(t *testing.T) {
	var calls atomic.Int64
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(refusing.Close)
	rr, err := rerank.New(&rerank.Config{BaseURL: refusing.URL + "/v1", Model: "m"})
	require.NoError(t, err)
	f := newRerankBreakerFixture(t, rr)

	for range 3 {
		f.clock.Add(5 * time.Minute.Nanoseconds())
		res, _ := f.search(t)
		assert.Equal(t, modeFTS, res.Mode)
		assert.Equal(t, "reranker failed: rerank rerank:m: rerank: status 400", res.Fallback)
		assert.Equal(t, "", res.Reranker)
	}
	assert.EqualValues(t, 3, calls.Load(), "every search asked the reranker")
	assert.Zero(t, f.failures(), "the breaker never opened")
	_, skip := f.svc.search.rerankBreaker.ask(t.Context())
	assert.Nil(t, skip, "closed: the next ask goes to the reranker")
}

// The measurement: a reranker slower than the bound of a call is paid its timeout by the search that met it — and
// by that one alone. Inside the pause a search answers at once and the endpoint is asked nothing.
func TestARerankerOverItsBoundIsPaidItsTimeoutOnce(t *testing.T) {
	var calls atomic.Int64
	// The endpoint holds its answer longer than the bound; the client gives up first (as the bound's test says).
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{"data":[{"index":0,"relevance_score":1}]}`))
	}))
	t.Cleanup(hung.Close)
	bounded, err := rerank.New(&rerank.Config{BaseURL: hung.URL + "/v1", Timeout: 100 * time.Millisecond})
	require.NoError(t, err)
	f := newRerankBreakerFixture(t, bounded)

	_, took := f.search(t)
	assert.GreaterOrEqual(t, took, 50*time.Millisecond, "the search waited for the reranker")
	assert.EqualValues(t, 1, f.failures())
	f.clock.Add(time.Second.Nanoseconds())
	res, took := f.search(t)
	assert.Less(t, took, 50*time.Millisecond, "no wait: the reranker is not asked")
	assert.Equal(t, "reranker not asked: it failed 1 s ago (rerank "+bounded.Name()+": rerank: timeout); asked again in 59 s", res.Fallback)
	assert.Equal(t, modeFTS, res.Mode)
	assert.EqualValues(t, 1, calls.Load(), "the endpoint was asked once")
}
