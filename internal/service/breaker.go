package service

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
)

// The breaker of a provider that capsa asks over HTTP: a provider that timed out is not asked again for a pause, and the
// answer stands without it. One for the embeddings provider, whichever path asked — a search's query, a write's
// embedding or the worker's pass — and one of its own for the reranker: a dead reranker is not a dead embeddings
// provider, and neither opens the other.

// The breaker's pause: providerPause after the first failure in a row, each failure in a row multiplying it by
// providerPauseGrowth, maxProviderPause capping it — sixty seconds, five minutes, and fifteen minutes from the third
// on. Named constants: no setting.
const (
	providerPause       = 60 * time.Second
	providerPauseGrowth = 5
	maxProviderPause    = 15 * time.Minute
)

// The breaker's two states, as an answer names them.
const (
	breakerOpen   = "open"
	breakerClosed = "closed"
)

// breaker remembers the failures of the provider it stands over that time can change, by its classifier. Its state
// is in atomics: the path of a search takes no mutex. It is closed at its start. A failure that can change — an
// exchange that ran out of its time or did not complete, a server error — opens it for a pause that grows with the
// failures in a row (pauseFor); a refusal that comes back as long as the configuration stands, a 4xx, leaves it as
// it was. Open, the provider is not asked and a search answers without it at once. After the pause one request asks
// it again, once: a success closes the breaker and its count is zero, a failure opens it again for a longer pause.
// Nothing is stored — the breaker is its process's.
type breaker struct {
	// failures is the count of the failures in a row, zero while the breaker is closed.
	failures atomic.Int64
	// last is the time of the last failure, in Unix nanoseconds; zero while the breaker is closed. The pause
	// is counted from it.
	last atomic.Int64
	// short is the last failure's short error; nil while the breaker is closed.
	short atomic.Pointer[string]
	// probing says the one request a half-open breaker lets through is with the provider.
	probing atomic.Bool
	// now is the clock, read at every decision; a test's line sets it before the breaker is first asked.
	now func() time.Time
	// who is how a refusal's text names the provider the breaker stands over — not asked — and with is how it names
	// it while the one request after the pause is with it. down is the provider's classifier: whether a failure is one
	// time can change (embed.IsDown, rerank.IsDown).
	who, with string
	down      func(error) bool
}

// newBreaker makes the breaker of a provider: who and with name it in a refusal's text, and down is its classifier.
func newBreaker(who, with string, down func(error) bool) *breaker {
	return &breaker{now: time.Now, who: who, with: with, down: down}
}

// pauseFor is how long the breaker stands open after a count of failures in a row: providerPause after one, each
// one more multiplying it by providerPauseGrowth, and maxProviderPause from the third on. A count under one
// answers the first pause.
func pauseFor(failures int64) time.Duration {
	pause := providerPause
	for range max(failures-1, 0) {
		pause *= providerPauseGrowth
		if pause >= maxProviderPause {
			return maxProviderPause
		}
	}
	return pause
}

// skip is why the provider is not asked now — nil when it is. A closed breaker asks always. An open one asks
// nothing inside its pause; after the pause one request asks — probe says it is that one, and it asks the provider
// once (embed.OneAttempt) — and the ones beside it are refused until it returns.
func (b *breaker) skip() (skip *breakerError, probe bool) {
	if b == nil {
		return nil, false
	}
	last := b.last.Load()
	if last == 0 {
		return nil, false
	}
	since := time.Unix(0, last)
	failures := b.failures.Load()
	if b.now().Sub(since) < pauseFor(failures) {
		return b.refusal(since, failures, false), false
	}
	if !b.probing.CompareAndSwap(false, true) {
		return b.refusal(since, failures, true), false
	}
	// The seat is won, but the state may have moved while this caller waited for it: a probe that ran, failed
	// and recorded a new last has the breaker open again — this caller is a request beside that probe, not it.
	// The state is read again; inside the pause, the seat is given back and the refusal names the pause the
	// failed probe opened.
	if again := b.last.Load(); again != 0 {
		sinceAgain := time.Unix(0, again)
		failuresAgain := b.failures.Load()
		if b.now().Sub(sinceAgain) < pauseFor(failuresAgain) {
			b.probing.Store(false)
			return b.refusal(sinceAgain, failuresAgain, false), false
		}
	}
	return nil, true
}

// refusal is the breaker's answer while it stands open: inside the pause, or after it while the one request is
// with the provider.
func (b *breaker) refusal(since time.Time, failures int64, probing bool) *breakerError {
	short := ""
	if p := b.short.Load(); p != nil {
		short = *p
	}
	return &breakerError{who: b.who, with: b.with, since: since, failures: failures, pause: pauseFor(failures), short: short, now: b.now, probing: probing}
}

// record is the outcome of a request the breaker let through: a success closes it, a failure that can change
// opens it, and anything else — a 4xx, a call the caller cancelled — leaves the state and ends the probe.
func (b *breaker) record(err error) {
	if b == nil {
		return
	}
	if err == nil {
		b.failures.Store(0)
		b.short.Store(nil)
		b.last.Store(0)
	} else if b.down(err) {
		short := shortErr(err)
		b.failures.Add(1)
		b.short.Store(&short)
		b.last.Store(b.now().UnixNano())
	}
	b.probing.Store(false)
}

// state is the breaker at this moment. Open it stays until a request succeeds: inside the pause, and after it
// while the one request asks.
func (b *breaker) state() EmbeddingsHealth {
	st := EmbeddingsHealth{Configured: true, Breaker: breakerClosed}
	last := b.last.Load()
	if last == 0 {
		return st
	}
	st.Breaker, st.Failures = breakerOpen, b.failures.Load()
	st.Since = time.Unix(0, last).UTC().Format(time.RFC3339)
	if p := b.short.Load(); p != nil {
		st.LastError = *p
	}
	return st
}

// breakers is the embeddings provider's breaker, the one every path that asks the provider goes through. A service
// built without its search answers nil, which skip and record take for a closed breaker.
func (s *Service) breakers() *breaker {
	if s == nil || s.search == nil {
		return nil
	}
	return s.search.breakers
}

// ask is the breaker's leave before the provider is asked: skip, and under the probe the context that asks the
// provider once — and whether it was the probe, won by skip's compare-and-swap, so the caller never reads the
// flag again. A nil breaker answers a closed one. The three paths that ask the embeddings provider for a text go
// through it — a search's query, a write's embedding, the worker's batch — and the reranker's stage for its one
// call, which reads no mark: it is one as it is. Each records the outcome once it has returned (record).
func (b *breaker) ask(ctx context.Context) (context.Context, *breakerError, bool) {
	skip, probe := b.skip()
	if skip != nil {
		return nil, skip, false
	}
	if probe {
		return embed.OneAttempt(ctx), nil, true
	}
	return ctx, nil, false
}

// EmbeddingsHealth is the embeddings provider as memory_health answers it: whether one is configured, and —
// when one is — the breaker: open or closed, the failures in a row, the time of the last one (RFC 3339, UTC;
// the pause is counted from it) and its short error, capsa's own class of the failure — never a key, never an
// address. The last three are empty, and left out, while the breaker is closed. Without a provider the object
// is Configured alone.
type EmbeddingsHealth struct {
	Configured bool   `json:"configured"`
	Breaker    string `json:"breaker,omitempty"`
	Failures   int64  `json:"failures,omitempty"`
	Since      string `json:"since,omitempty"`
	LastError  string `json:"last_error,omitempty"`
}

// Embeddings answers the state of the embeddings provider: without one configured, Configured is false and
// nothing else stands in it. A nil service answers the same.
func (s *Service) Embeddings() EmbeddingsHealth {
	if s == nil || s.embed == nil || s.search == nil {
		return EmbeddingsHealth{}
	}
	return s.search.breakers.state()
}

// breakerError is a failure while a breaker stands open — the vector leg's when the embeddings provider was not
// asked, the reranker's stage when the reranker was not: the provider was not asked. It is not the provider's
// failure — no providerError — and its text is the answer's reason: how long ago the provider failed, the class of
// it, and when it is asked again — the seconds until the pause ends, or that the one request is with it now.
type breakerError struct {
	who, with string
	since     time.Time
	failures  int64
	short     string
	now       func() time.Time
	// pause is how long the breaker stood open after its last failure, as the failures in a row count it.
	pause time.Duration
	// probing says the pause is over and the one request a half-open breaker lets through is with the provider.
	probing bool
}

func (e *breakerError) Error() string {
	s := fmt.Sprintf("%s not asked: it failed %d s ago (%s)", e.who, int(e.now().Sub(e.since).Seconds()), e.short)
	if e.probing {
		return s + "; one request is with the " + e.with + " now"
	}
	// Rounded up: a pause with a fraction of a second left is not asked in no time.
	left := e.pause - e.now().Sub(e.since)
	return s + fmt.Sprintf("; asked again in %d s", int((left+time.Second-1)/time.Second))
}
