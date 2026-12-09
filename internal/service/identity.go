package service

import (
	"strconv"

	"github.com/svetlovtech/capsa/okf"

	"github.com/svetlovtech/capsa/internal/store"
)

// VectorIdentity is what a stored vector is recorded with and ranked by —
// the one rule, for a chunk's vector and for an episode's. It is the
// model's name; under recipe v2 the recipe after it (`<model>@v2`); and the
// width after that at any other width (`<model>@768`, `<model>@v2@768`).
// The bare names carry every graph stored before the width was a setting:
// a vector of another width is never ranked with the configured one. ""
// without a model.
func VectorIdentity(model string, titleFirst bool, dim int) string {
	if model == "" {
		return ""
	}
	if titleFirst {
		model += "@" + RecipeV2
	}
	if dim > 0 && dim != store.VectorDim && dim != store.FirstVectorDim {
		model += "@" + strconv.Itoa(dim)
	}
	return model
}

// embedDim is the width of the configured provider's vectors; 0 without a provider.
func (s *Service) embedDim() int {
	if s.embed == nil {
		return 0
	}
	return s.embed.Dim()
}

// episodeIdentity is what an episode's backlog vector is recorded with and
// ranked by: the model and the width, and no recipe — an episode is embedded
// as it was remembered.
func (s *Service) episodeIdentity() string {
	return VectorIdentity(s.embedName(), false, s.embedDim())
}

// embedName is the configured embedding model's name, or "" when there is no provider.
func (s *Service) embedName() string {
	if s.embed == nil {
		return ""
	}
	return s.embed.Name()
}

// chunkIdentity is what a chunk's vector is recorded with and ranked by:
// VectorIdentity of the configured model. The identity of a stored vector
// is the model AND the recipe AND the width — a vector is ranked only when
// the configured identity made it — so a recipe or a width switch is like a
// model switch: every vector is made again at the next index pass. ""
// without a provider.
func (s *Service) chunkIdentity() string {
	return VectorIdentity(s.embedName(), s.cfg.EmbeddingsTitleFirst, s.embedDim())
}

// chunkInput is the text a chunk is embedded as — the one function both
// indexers take it from. v1: the breadcrumb and the text; v2: the concept's
// title before the chunk's text, in EmbeddingGemma's titled form.
func (s *Service) chunkInput(p *store.PendingChunk) string {
	if s.cfg.EmbeddingsTitleFirst {
		return "title: " + p.Title + " | text: " + p.Text
	}
	return okf.Chunk{Heading: p.Heading, Text: p.Text}.Input()
}
