// Package embed defines the providers that turn text into vectors: a search query on one side, the chunks of a concept on the other.
package embed

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Kind tells a provider which side of a search a text is on; a provider that needs an instruction or an input_type for a query takes it from the kind.
type Kind int

// Text kinds.
const (
	Query Kind = iota
	Document
)

// Provider embeds texts into vectors of Dim dimensions, stably for one provider and model: vectors of different models are not comparable.
type Provider interface {
	Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error)
	Dim() int
	// Name identifies the provider and model; the service records it with every bundle it indexes.
	Name() string
}

// Bounded is a Provider that names how long one of its requests gets — the client's own Timeout, a wrapper's
// what it wraps — so a caller that must not wait longer than a request asks it first (TimeoutOf).
type Bounded interface {
	Provider
	// Timeout is how long one of this provider's requests gets; zero where it names no time.
	Timeout() time.Duration
}

// TimeoutOf answers how long one of p's requests gets, and whether p names one: false for a provider without
// the door — a test's double — and for one that names no time. A wrapper declares what it wraps.
func TimeoutOf(p Provider) (time.Duration, bool) {
	b, ok := p.(Bounded)
	if !ok || b.Timeout() <= 0 {
		return 0, false
	}
	return b.Timeout(), true
}

// Modality is what a model takes as an input, a flag set: a provider declares its own, and nobody names it for it.
type Modality uint8

// The modalities. Text is every provider's; Image is a multimodal model's; Document — a file's bytes, not a picture's —
// is taken by none of the providers built, and stands so that one which does declares it.
const (
	ModalityText Modality = 1 << iota
	ModalityImage
	modalityDocument
)

// Has says whether m takes every modality of want.
func (m Modality) has(want Modality) bool { return m&want == want }

// String names the modalities of m, for a log line and a document.
func (m Modality) String() string {
	var names []string
	if m.has(ModalityText) {
		names = append(names, "text")
	}
	if m.has(ModalityImage) {
		names = append(names, "image")
	}
	if m.has(modalityDocument) {
		names = append(names, "document")
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ",")
}

// Image is a picture as a provider takes it: its bytes and its media type — image/png, image/jpeg or image/webp for the
// documented model. The bytes never reach a log line, an error or an answer: a provider that refuses one names its
// place in the batch, never its content.
type Image struct {
	MediaType string
	Data      []byte
}

// ErrNoImage marks a provider that does not take pictures: asked for one, it answers this and sends nothing.
var ErrNoImage = errors.New("embed: the provider does not take pictures")

// ImageEmbedder is a Provider that embeds pictures too. The capability is the provider's to declare (Modalities): a
// model without it leaves a picture without a vector, and the service asks through ImageEmbedderOf, never by a setting.
// EmbedImage answers one vector per picture, in order, a document's vector — the side of the search an indexed chunk is on.
type ImageEmbedder interface {
	Provider
	// Modalities is what the model takes.
	Modalities() Modality
	EmbedImage(ctx context.Context, images []Image) ([][]float32, error)
}

// ImageEmbedderOf answers p as an ImageEmbedder when it declares that it takes pictures, and false for every other
// provider: one that declares nothing — built before the capability — takes text alone. A wrapper declares what it
// wraps, so the question is asked of the outermost.
func ImageEmbedderOf(p Provider) (ImageEmbedder, bool) {
	ie, ok := p.(ImageEmbedder)
	return ie, ok && ie.Modalities().has(ModalityImage)
}

// oneAttemptKey is the mark of a context whose call asks the provider once.
type oneAttemptKey struct{}

// OneAttempt marks the context of a call whose every request is asked of the provider once: an attempt that fails
// in a way that can change is not tried again, and the failure is the call's. The client's timeout stands, and
// with it the split of a batch that ran out of the time. A breaker's probe goes under it — the one request a
// half-open breaker lets through asks once — and the mark passes through every wrapper, which hands the context on;
// a provider that does not read it answers as it always did.
func OneAttempt(ctx context.Context) context.Context {
	return context.WithValue(ctx, oneAttemptKey{}, true)
}

// asksOnce says whether the context's call asks the provider once.
func asksOnce(ctx context.Context) bool {
	once, _ := ctx.Value(oneAttemptKey{}).(bool)
	return once
}

// ModalitiesOf is what p declares; a provider outside ImageEmbedder declares text.
func modalitiesOf(p Provider) Modality {
	if ie, ok := p.(ImageEmbedder); ok {
		return ie.Modalities()
	}
	return ModalityText
}
