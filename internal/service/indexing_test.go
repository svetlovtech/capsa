package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// wideBody is a concept of n chunks, a paragraph each: the body the pass's tests give sixty-four chunks.
func wideBody(t *testing.T, n int) string {
	t.Helper()
	var body strings.Builder
	body.WriteString("---\ntype: Note\ntitle: Wide\n---\n")
	for range n {
		body.WriteString(paragraph(t, "") + "\n")
	}
	return body.String()
}

// drowsy is a provider of the test's own that names a request's time and refuses everything: a batch at once, a
// text alone after its sleep — unless the call's time ends first, as a caller's bound cuts it.
type drowsy struct {
	*embedtest.Fake
	timeout time.Duration
	sleep   time.Duration
	alones  int
}

func (d *drowsy) Timeout() time.Duration { return d.timeout }

func (d *drowsy) Embed(ctx context.Context, texts []string, _ embed.Kind) ([][]float32, error) {
	if len(texts) > 1 {
		return nil, errors.New("embeddings API status 400")
	}
	d.alones++
	select {
	case <-ctx.Done():
	case <-time.After(d.sleep):
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("embeddings cancelled: %w", err)
	}
	return nil, errors.New("embeddings API status 400")
}

// waiting is a provider that answers nothing until the call's time ends — or as the fake does, where answer
// stands: the context it was given is the test's to read — until is how long its deadline stood off at the
// call, zero where it named none.
type waiting struct {
	*embedtest.Fake
	timeout time.Duration
	answer  bool
	until   time.Duration
	// deadline says whether the context of the call named one at all.
	deadline bool
	calls    int
}

func (w *waiting) Timeout() time.Duration { return w.timeout }

func (w *waiting) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	w.calls++
	if at, ok := ctx.Deadline(); ok {
		w.deadline = true
		w.until = time.Until(at)
	}
	if w.answer {
		return w.Fake.Embed(ctx, texts, kind)
	}
	<-ctx.Done()
	return nil, fmt.Errorf("embeddings cancelled: %w", ctx.Err())
}

// manyChunks is n pending chunks of one concept.
func manyChunks(n int) []store.PendingChunk {
	pending := make([]store.PendingChunk, n)
	for i := range pending {
		pending[i] = store.PendingChunk{ConceptID: 7, Ord: i, Version: 3, Text: "a chunk"}
	}
	return pending
}

// The write's embedding is bounded by the provider's own request time — one for each request its chunks take —
// and the verdict is the provider's only when that bound, not the caller, ended the call.
func TestAConceptsEmbeddingIsBoundedByTheProvidersRequestTime(t *testing.T) {
	t.Run("a provider that names no time is asked under the caller's context alone", func(t *testing.T) {
		st := &refusedStore{pending: conceptPending}
		p := &waiting{Fake: embedtest.NewFake(store.VectorDim), answer: true}
		svc := &Service{repo: st, embed: p}
		err := svc.indexConcept(t.Context(), st, 7)
		require.NoError(t, err)
		assert.Zero(t, p.until, "no deadline of its own was set")
		assert.Equal(t, 1, st.asks, "the vectors reached the store")
	})
	t.Run("one request's time is the bound of a concept one request takes", func(t *testing.T) {
		st := &refusedStore{pending: manyChunks(8)}
		p := &waiting{Fake: embedtest.NewFake(store.VectorDim), timeout: 20 * time.Millisecond}
		svc := &Service{repo: st, embed: p}
		// The caller's time is wide: a safety net, so that a write without a bound of its own ends here too.
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		err := svc.indexConcept(ctx, st, 7)
		require.Error(t, err)
		assert.EqualError(t, err, "index concept: embeddings API: timeout")
		assert.True(t, embed.IsDown(err), "a provider that answered nothing in a request's time is down")
		assert.Equal(t, embed.ClassTimeout, embed.Classify(err))
		assert.ErrorIs(t, err, context.DeadlineExceeded, "the cause stays in the chain")
		assert.Equal(t, 1, p.calls)
		assert.True(t, p.deadline, "the call ran under a deadline of its own")
		assert.LessOrEqual(t, p.until, p.timeout, "one request's time, however late the call began")
		assert.Zero(t, st.asks, "nothing is asked of the store")
	})
	t.Run("a concept two requests take gets two", func(t *testing.T) {
		st := &refusedStore{pending: manyChunks(WarmChunk + 1)}
		p := &waiting{Fake: embedtest.NewFake(store.VectorDim), timeout: time.Minute}
		svc := &Service{repo: st, embed: p}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			time.Sleep(10 * time.Millisecond)
			cancel()
		}()
		_ = svc.indexConcept(ctx, st, 7)
		assert.Greater(t, p.until, p.timeout+p.timeout/2, "one request's time for each of the two requests")
		assert.LessOrEqual(t, p.until, 2*p.timeout)
	})
	t.Run("the caller's own end is not the provider's failure", func(t *testing.T) {
		st := &refusedStore{pending: conceptPending}
		p := &waiting{Fake: embedtest.NewFake(store.VectorDim), timeout: time.Minute}
		svc := &Service{repo: st, embed: p}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		err := svc.indexConcept(ctx, st, 7)
		require.Error(t, err)
		assert.False(t, embed.IsDown(err), "a caller that went away is not the provider's failure")
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

// A write waits one request's time for its vectors and no more. A provider that answers inside the time stores
// them by the write. A provider that hangs costs the write one request's time — the client's split asks nothing
// more, where it asked the leftmost path, each request its whole time — and the concept is stored, its chunks
// wait for the worker, and the breaker counts the provider's timeout: after the pause the pass is the probe, one
// ask, and the vectors are stored.
func TestAWriteWaitsOneRequestsTimeForItsVectors(t *testing.T) {
	const timeout = 400 * time.Millisecond
	f := newBreakerFixture(t, timeout)

	// A provider that answers inside the time: the vectors are stored by the write.
	_, _, err := f.svc.PutConcept(t.Context(), f.writer, "kb", "soon", wideBody(t, 8))
	require.NoError(t, err)
	pending, err := f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, pending, "the write stored its concept's vectors")

	// The provider hangs: the write is stored within one request's time.
	f.hung.Store(true)
	calls := f.calls.Load()
	began := time.Now()
	_, _, err = f.svc.PutConcept(t.Context(), f.writer, "kb", "late", wideBody(t, 8))
	took := time.Since(began)
	require.NoError(t, err, "a write is stored whatever the provider does")
	stored, err := f.svc.GetConcept(t.Context(), f.writer, "kb", "late")
	require.NoError(t, err, "the concept is stored")
	assert.Equal(t, "late", stored.Path)
	assert.GreaterOrEqual(t, took, timeout/2, "the write waited for the provider")
	assert.Less(t, took, 3*timeout, "one request's time, and no more")
	assert.Equal(t, calls+1, f.calls.Load(), "one request: the batch was not split")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerOpen, Failures: 1,
		Since: f.began.Format(time.RFC3339), LastError: "embeddings API: timeout"}, f.svc.Embeddings(), "the provider's timeout is the breaker's")

	// The write's chunks wait for the worker.
	pending, err = f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 8, pending, "the write's chunks wait for their vector")
	chunks, err := f.svc.repo.ListPendingChunksAfter(t.Context(), 100, f.svc.chunkIdentity(), store.ChunkKey{})
	require.NoError(t, err)
	assert.Len(t, chunks, 8, "the pass lists them")

	// The pause is over: the pass is the probe — one ask — and the vectors are stored; the breaker closes.
	f.hung.Store(false)
	f.clock.Store(f.began.Add(80 * time.Second).UnixNano())
	step, err := f.svc.IndexPending(t.Context(), 100)
	require.NoError(t, err)
	assert.Equal(t, 8, step.Embedded)
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings())
	pending, err = f.svc.PendingChunks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, pending)
}

// A text the pass asks alone gets one request's time, as a write's embedding does: a provider that takes its
// time to refuse is cut at the time, the chunk is counted refused — the class of a timeout — and the pass is not
// held for eight sleeps.
func TestATextThePassAsksAloneGetsOneRequestsTime(t *testing.T) {
	f := newBreakerFixture(t, 100*time.Millisecond)
	// Eight chunks waiting for the pass, none embedded by its write.
	_, _, err := f.svc.PutConcept(t.Context(), f.writer, "kb", "wide", wideBody(t, 8), leavingChunks())
	require.NoError(t, err)
	slow := &drowsy{Fake: embedtest.NewFake(store.VectorDim), timeout: 50 * time.Millisecond, sleep: 300 * time.Millisecond}
	provider := f.svc.embed
	f.svc.embed = slow
	t.Cleanup(func() { f.svc.embed = provider })

	began := time.Now()
	step, err := f.svc.IndexPending(t.Context(), 8)
	took := time.Since(began)
	require.Error(t, err, "nothing was stored: the batch's refusal ends the step")
	assert.Equal(t, 8, step.Sent)
	assert.Equal(t, 8, step.Failed, "each chunk alone, refused")
	assert.Equal(t, 8, slow.alones)
	assert.Equal(t, embed.ClassTimeout, step.class(), "a text cut at its request's time is a timeout")
	assert.Less(t, took, 4*slow.sleep, "eight texts, one request's time each")
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, f.svc.Embeddings(), "the batch's refusal is not down")
}
