// Package embed defines the providers that turn text into vectors: a search query on one side, the chunks of a concept on the other.
package embed

import "context"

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
