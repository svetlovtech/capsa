package service

import (
	"strconv"

	"github.com/svetlovtech/capsa/internal/store"
)

// VectorIdentity is what a stored vector is recorded with and ranked by —
// the one rule, for a chunk's vector and for an episode's. It is the
// model's name; under recipe v2 the recipe after it (`<model>@v2`); and the
// width after that at any other width (`<model>@768`, `<model>@v2@768`).
//
// The bare names are what every graph stored before the width was a setting
// carries, and every vector in such a graph is FirstVectorDim wide — the
// only width there was — so those graphs stay valid whatever the shipped
// width becomes; the shipped width (VectorDim) carries them too. At another
// width the identity is another one: a vector of another width is never
// ranked with the configured one, it is pending, and `capsa index` makes it
// again — a change of width is a change of model. "" without a model.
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

// embedDim is the width of the configured provider's vectors; 0 without a
// provider.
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
