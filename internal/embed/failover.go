package embed

import "context"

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
}

// NewFailover wraps primary with secondary as its failover; host is the second endpoint's host.
func NewFailover(primary, secondary Provider, host string) *Failover {
	return &Failover{primary: primary, secondary: secondary, Host: host}
}

// Name identifies the provider by the primary's model.
func (f *Failover) Name() string { return f.primary.Name() }

// Dim returns the vector size, the same at both endpoints.
func (f *Failover) Dim() int { return f.primary.Dim() }

// Primary is the first endpoint.
func (f *Failover) Primary() Provider { return f.primary }

// Secondary is the second endpoint, asked when the first fails.
func (f *Failover) Secondary() Provider { return f.secondary }

// Embed asks the primary and, when it fails in a way that can change, the secondary once.
func (f *Failover) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	vecs, err := f.primary.Embed(ctx, texts, kind)
	if err == nil || !Retryable(err) {
		return vecs, err //nolint:wrapcheck // the provider's error as it is: a wrapper must not change what the caller reads from it
	}
	vecs, err = f.secondary.Embed(ctx, texts, kind)
	if err == nil && f.OnFallback != nil {
		f.OnFallback(f.Host)
	}
	return vecs, err //nolint:wrapcheck // the second endpoint's answer, or its error, as the caller would have had it
}
