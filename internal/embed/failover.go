package embed

// A second embeddings endpoint, tried when the first fails in a way that can
// change.

import "context"

// Failover is a Provider that asks a second endpoint when the first fails in
// a way that can change — a connection error, a timeout, a rate limit or a
// server error after the first one's own retries (Retryable) — once per
// call. A client error from the first (a 400: a bad request, a wrong model
// name) is final and is not tried elsewhere: the second endpoint would be
// asked the same impossible thing. The next call starts with the first
// again: nothing flaps.
//
// Both endpoints serve one model, the primary's name: the second is built
// from the same configuration — model, dimensions, prefixes, input type —
// with its own URL and key. A second endpoint that silently served another
// model would show as vectors of the wrong identity: with the model
// recorded per chunk (memory_chunks.embedding_model) those vectors are not
// ranked and are made again, so a mislabelled mirror cannot corrupt
// ranking; it costs a re-embedding, not the search.
//
// OnFallback, when set, is called with the second endpoint's host — an
// identifier, never a text — after it answered. Name and Dim are the
// primary's.
type Failover struct {
	primary, secondary Provider
	// Host is the second endpoint's host, as OnFallback names it.
	Host string
	// OnFallback is told, by host, when the second endpoint answered.
	OnFallback func(host string)
}

// NewFailover wraps primary with secondary as its failover; host is the
// second endpoint's host, an identifier for the log line.
func NewFailover(primary, secondary Provider, host string) *Failover {
	return &Failover{primary: primary, secondary: secondary, Host: host}
}

// Name identifies the provider by the primary's model: the second endpoint
// serves the same one.
func (f *Failover) Name() string { return f.primary.Name() }

// Dim returns the vector size, the same at both endpoints.
func (f *Failover) Dim() int { return f.primary.Dim() }

// Primary is the first endpoint.
func (f *Failover) Primary() Provider { return f.primary }

// Secondary is the second endpoint, asked when the first fails.
func (f *Failover) Secondary() Provider { return f.secondary }

// Embed asks the primary and, when it fails in a way that can change, the
// secondary once.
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
