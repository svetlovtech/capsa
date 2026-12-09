package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// nearKept is how many near edges an answer carries for one concept.
const nearKept = 3

// NearPass makes the near edges of the concepts that wait for them: at most
// page, the first after the key after — one step of the pass. No provider and
// no model is asked (docs/helixdb.md §5). A concept whose chunks do not all
// carry the configured identity's vector stays waiting. next is the key the
// next step starts after: "" when the page was short, and the pass then
// starts again from the beginning. The error is nil unless the page ended
// before its end; the edges made by then stand.
func (s *Service) NearPass(ctx context.Context, after string, page int) (made int, next string, err error) {
	identity := s.chunkIdentity()
	if identity == "" {
		// Without a provider no vector is the configured identity's: nothing can be made.
		return 0, after, nil
	}
	made, next, err = s.repo.NearPass(ctx, identity, after, page)
	if err != nil {
		return made, next, wrap("near pass", err)
	}
	return made, next, nil
}

// NearPassAll is the pass to its end, page by page until a page is short: what
// `capsa index` runs once the vectors are made. It answers how many concepts
// got their edges; on an error the pass ended before its end, and what was
// made stands.
func (s *Service) NearPassAll(ctx context.Context, page int) (int, error) {
	total, after := 0, ""
	for {
		made, next, err := s.NearPass(ctx, after, page)
		total += made
		if err != nil || next == "" {
			return total, err
		}
		after = next
	}
}

// NearWaiting is how many concepts wait for the near pass: the worker's, or `capsa index`.
func (s *Service) NearWaiting(ctx context.Context) (int64, error) {
	n, err := s.repo.CountNearWaiting(ctx)
	if err != nil {
		return 0, fmt.Errorf("near waiting: %w", err)
	}
	return n, nil
}

// NearEdges is a concept's near edges as memory_get answers them: the nearest
// first, at most three, those the configured identity made. pending is true
// while they are not made yet. Nothing is asked of a provider. The concept is
// one the caller read through the token's restriction: an edge never leaves
// its bundle.
func (s *Service) NearEdges(ctx context.Context, v *ConceptView) (edges []store.NearEdge, pending bool, err error) {
	edges, pending, err = s.repo.NearOf(ctx, v.id, s.chunkIdentity(), nearKept)
	if err != nil {
		return nil, false, wrap("near of "+v.Path, err)
	}
	return edges, pending, nil
}
