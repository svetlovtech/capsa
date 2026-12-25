package service

// The breaker of the embeddings provider on the path of a search: a provider that timed out is not asked again
// for a pause, and the words answer at once.

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
)

// providerPause is how long the breaker stands open after a failure. A named constant: no setting.
const providerPause = 60 * time.Second

// The breaker's two states, as an answer names them.
const (
	BreakerOpen   = "open"
	BreakerClosed = "closed"
)

// breaker remembers the failures of the embeddings provider that time can change. Its state is in atomics: the
// path of a search takes no mutex. It is closed at its start. A failure that can change — an exchange that ran
// out of its time or did not complete, a server error — opens it for providerPause; a refusal that comes back as
// long as the configuration stands, a 4xx, leaves it as it was. Open, the provider is not asked and a search
// answers by the words at once. After the pause one request asks it again: a success closes the breaker and its
// count is zero, a failure opens it again. Nothing is stored — the breaker is its process's.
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
}

func newBreaker() *breaker { return &breaker{now: time.Now} }

// skip is why the provider is not asked now — nil when it is asked. A closed breaker asks always. An open one
// asks nothing inside the pause; after the pause one request asks, and the ones beside it are refused until it
// returns.
func (b *breaker) skip() *breakerError {
	if b == nil {
		return nil
	}
	last := b.last.Load()
	if last == 0 {
		return nil
	}
	since := time.Unix(0, last)
	if b.now().Sub(since) < providerPause || !b.probing.CompareAndSwap(false, true) {
		short := ""
		if p := b.short.Load(); p != nil {
			short = *p
		}
		return &breakerError{since: since, failures: b.failures.Load(), short: short, now: b.now}
	}
	return nil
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
	} else if embed.IsDown(err) {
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
	st := EmbeddingsHealth{Configured: true, Breaker: BreakerClosed}
	last := b.last.Load()
	if last == 0 {
		return st
	}
	st.Breaker, st.Failures = BreakerOpen, b.failures.Load()
	st.Since = time.Unix(0, last).UTC().Format(time.RFC3339)
	if p := b.short.Load(); p != nil {
		st.LastError = *p
	}
	return st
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

// breakerError is the vector leg's failure while the breaker stands open: the provider was not asked. It is not
// the provider's failure — no providerError — and its text is the answer's reason: how long ago the provider
// failed and the class of it.
type breakerError struct {
	since    time.Time
	failures int64
	short    string
	now      func() time.Time
}

func (e *breakerError) Error() string {
	return fmt.Sprintf("embedding provider not asked: it failed %d s ago (%s)", int(e.now().Sub(e.since).Seconds()), e.short)
}
