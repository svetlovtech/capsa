package embed

import (
	"context"
	"errors"
	"time"
)

// Failover is a Provider that asks a second endpoint once per call when the first fails in a way that can change
// (Retryable). A client error is final: the second would be asked the same impossible thing. Every call starts with
// the first again. Both endpoints serve one model, the primary's; the second is built from the same configuration
// with its own URL and key, and a mirror of another model shows as vectors of the wrong identity, which are not
// ranked and are made again. Name and Dim are the primary's.
type Failover struct {
	primary, secondary Provider
	// Host is the second endpoint's host, as OnFallback names it.
	Host string
	// OnFallback, when set, is called with the host after the second endpoint answered; an identifier, never a text.
	OnFallback func(host string)
	// OnAsk, when set, is called with the host as the second endpoint is asked, before it answers: the texts of the
	// call went out to it whatever comes back; an identifier, never a text.
	OnAsk func(host string)
}

// NewFailover wraps primary with secondary as its failover; host is the second endpoint's host.
func NewFailover(primary, secondary Provider, host string) *Failover {
	return &Failover{primary: primary, secondary: secondary, Host: host}
}

// Name identifies the provider by the primary's model.
func (f *Failover) Name() string { return f.primary.Name() }

// Dim returns the vector size, the same at both endpoints.
func (f *Failover) Dim() int { return f.primary.Dim() }

// Timeout is how long one of its calls gets: the first endpoint's request time and, where the first fails in a
// way that can change, the second's after it — a call may go to both. Zero where neither names a time.
func (f *Failover) Timeout() time.Duration {
	primary, _ := TimeoutOf(f.primary)
	secondary, _ := TimeoutOf(f.secondary)
	return primary + secondary
}

// Primary is the first endpoint.
func (f *Failover) Primary() Provider { return f.primary }

// Secondary is the second endpoint, asked when the first fails.
func (f *Failover) Secondary() Provider { return f.secondary }

// Modalities is the primary's declaration: a mirror is asked for a picture only when it declares the capability too.
func (f *Failover) Modalities() Modality { return modalitiesOf(f.primary) }

// EmbedImage asks the primary and, when it fails in a way that can change, the secondary once — a secondary that takes
// pictures too. One that does not is not asked: the primary's error stands, and the caller leaves the chunk pending.
func (f *Failover) EmbedImage(ctx context.Context, images []Image) ([][]float32, error) {
	primary, ok := ImageEmbedderOf(f.primary)
	if !ok {
		return nil, ErrNoImage
	}
	vecs, err := primary.EmbedImage(ctx, images)
	if err == nil || !Retryable(err) {
		return vecs, err //nolint:wrapcheck // the provider's error as it is: a wrapper must not change what the caller reads from it
	}
	if secondary, ok := ImageEmbedderOf(f.secondary); ok {
		if f.OnAsk != nil {
			f.OnAsk(f.Host)
		}
		vecs, err = secondary.EmbedImage(ctx, images)
		if err == nil && f.OnFallback != nil {
			f.OnFallback(f.Host)
		}
	}
	return vecs, err //nolint:wrapcheck // the second endpoint's answer, or the first one's error, as the caller would have had it
}

// Embed asks the primary and, when it fails in a way that can change, the secondary once. The secondary's time is
// kept for it out of the caller's (firstShare): where the caller names a deadline, the primary is asked under that
// deadline less one request's time of the secondary's for each request the texts take, so a primary that hangs,
// splits or retries cannot spend what the second needs to answer. A caller that bounds its call at Timeout gives
// the first exactly its own time; one that names no deadline gives it all there is, as before.
func (f *Failover) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	first, cancel := f.firstShare(ctx, len(texts))
	vecs, err := f.primary.Embed(first, texts, kind)
	// A call the share's end cut is a request that ran out of its time, as the client's own bound names it: the
	// second is asked for it as for any failure that can change.
	shareEnded := err != nil && first.Err() != nil && errors.Is(err, context.DeadlineExceeded)
	cancel()
	if err == nil || ctx.Err() != nil || (!Retryable(err) && !shareEnded) {
		return vecs, err //nolint:wrapcheck // the provider's error as it is: a wrapper must not change what the caller reads from it
	}
	if f.OnAsk != nil {
		f.OnAsk(f.Host)
	}
	vecs, err = f.secondary.Embed(ctx, texts, kind)
	if err == nil && f.OnFallback != nil {
		f.OnFallback(f.Host)
	}
	return vecs, err //nolint:wrapcheck // the second endpoint's answer, or its error, as the caller would have had it
}

// firstShare is the context the primary is asked under: the caller's, with its deadline less the secondary's
// time — one request's for each request the texts take at the client's batch — where the caller names a deadline,
// the secondary a time, and the share stands in the future. Otherwise the caller's context as it is: a caller
// whose time cannot hold both keeps its own division, and a deadline-less one leaves the client's split of a
// batch its whole path.
func (f *Failover) firstShare(ctx context.Context, texts int) (context.Context, context.CancelFunc) {
	secondary, ok := TimeoutOf(f.secondary)
	if !ok {
		return ctx, context.CancelFunc(func() {})
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return ctx, context.CancelFunc(func() {})
	}
	requests := max(1, (texts+defaultBatch-1)/defaultBatch)
	share := deadline.Add(-secondary * time.Duration(requests))
	if !share.After(time.Now()) {
		return ctx, context.CancelFunc(func() {})
	}
	return context.WithDeadline(ctx, share)
}
