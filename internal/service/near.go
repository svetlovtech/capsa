package service

// The mirror of a create: the concepts nearest to the concept a write
// created, so a writer sees what it nearly repeated and updates instead.

import (
	"context"
	"fmt"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// nearHits is how many concepts a create answers beside the new one. The
// search is asked for one more — the place the new concept itself takes —
// and answers three after it is left out.
const nearHits = 3

// noTextReason is what near says when the concept has neither a title nor
// a description to search by.
const noTextReason = "the concept has neither a title nor a description to search by"

// Near is what a write that created a concept answers beside its lint: the
// concepts of its bundle nearest to it — a mirror, never a gate. The
// concepts are one search by the new concept's title and description (never
// the body: it is long, and a query's vector is one call), the call
// memory_search makes, with a configured reranker left out. Mode and
// Fallback say which leg answered; a concept with neither a title nor a
// description answers none, with the reason.
type Near struct {
	Mode     string `json:"mode"`
	Fallback string `json:"fallback_reason,omitempty"`
	Related  []Hit  `json:"related"`
}

// NearOf reads the concepts nearest to the concept at path: a read of its
// own, made after a write that created it and never inside its request. It
// writes nothing — the search leaves the query log alone (Query.Unlogged),
// the write being audited already. The token's bundle restriction holds as
// on every read, and the new concept itself is left out.
func (s *Service) NearOf(ctx context.Context, tok *store.Token, slug, conceptPath string) (*Near, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	out := &Near{Related: []Hit{}}
	text := nearQuery(c.Title, c.Description)
	if text == "" {
		out.Fallback = noTextReason
		return out, nil
	}
	// The vector leg by name: the near view answers cosines ("the nearest by their
	// vectors"), never the fusion's shares; without a provider it falls to the words.
	res, err := s.Search(ctx, tok, &Query{Text: text, Bundle: b.Slug, Limit: nearHits + 1, Mode: ModeVector, SkipRerank: true, Unlogged: true})
	if err != nil {
		return nil, wrap("the near search", err)
	}
	out.Mode, out.Fallback = res.Mode, res.Fallback
	for i := range res.Hits {
		if res.Hits[i].Bundle == b.Slug && res.Hits[i].Path != c.Path {
			out.Related = append(out.Related, res.Hits[i])
		}
	}
	if len(out.Related) > nearHits {
		out.Related = out.Related[:nearHits]
	}
	return out, nil
}

// nearQuery is what the search is asked by: the title, and the description
// after it.
func nearQuery(title, description string) string {
	return strings.TrimSpace(strings.TrimSpace(title) + " " + strings.TrimSpace(description))
}
