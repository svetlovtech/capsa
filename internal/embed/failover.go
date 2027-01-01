package embed

import (
	"context"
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

// Timeout is how long one of its endpoints' requests gets, the longer where they differ: a request may go to
// either. Zero where neither names a time.
func (f *Failover) Timeout() time.Duration {
	primary, _ := TimeoutOf(f.primary)
	secondary, _ := TimeoutOf(f.secondary)
	return max(primary, secondary)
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

// Embed asks the primary and, when it fails in a way that can change, the secondary once.
func (f *Failover) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	vecs, err := f.primary.Embed(ctx, texts, kind)
	if err == nil || !Retryable(err) {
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
