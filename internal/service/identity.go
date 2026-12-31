package service

import (
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/okf"

	"github.com/svetlovtech/capsa/internal/store"
)

// VectorIdentity is what a stored vector is recorded with and ranked by —
// the one rule for a chunk's vector. It is the
// model's name; under a recipe other than v1 the recipe after it (`<model>@v2`,
// `<model>@v3`); and the width after that at any other width (`<model>@768`,
// `<model>@v2@768`). The bare names carry every database stored before the
// width was a setting: a vector of another width is never ranked with the
// configured one. "" without a model.
func VectorIdentity(model, recipe string, dim int) string {
	if model == "" {
		return ""
	}
	switch recipe {
	case RecipeV2, RecipeV3:
		model += "@" + recipe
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
	return VectorIdentity(s.embedName(), s.cfg.EmbeddingsRecipe, s.embedDim())
}

// chunkInput is the text a chunk is embedded as — the one function both
// indexers take it from. v1: the breadcrumb and the text; v2: the concept's
// title before the chunk's text, in EmbeddingGemma's titled form; v3: the
// description between them where the concept has one — a concept without one
// is embedded as under v2, and recorded as v3's.
func (s *Service) chunkInput(p *store.PendingChunk) string {
	switch s.cfg.EmbeddingsRecipe {
	case RecipeV3:
		if d := oneSpace(p.Description); d != "" {
			return "title: " + p.Title + " | description: " + d + " | text: " + p.Text
		}
		return "title: " + p.Title + " | text: " + p.Text
	case RecipeV2:
		return "title: " + p.Title + " | text: " + p.Text
	}
	return okf.Chunk{Heading: p.Heading, Text: p.Text}.Input()
}

// oneSpace is a description as one line — a frontmatter value may fold over several: its runs of
// whitespace one space, none at the ends.
func oneSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
