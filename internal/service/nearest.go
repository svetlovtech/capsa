package service

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// NearestPaths answers the paths of a bundle nearest to a path: the nearest to one a caller asked for and the
// bundle does not hold, which a tool's not-found answer names. The bundle stands behind the gate of every read
// of one — a bundle the token may not read answers ErrNoBundle, as an unknown one does, and nothing is asked of
// the store. A base in a database of its own is read there, as every read of it is. n at or below zero answers
// none.
func (s *Service) NearestPaths(ctx context.Context, tok *store.Token, slug, conceptPath string, n int) ([]store.NearPath, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	near, err := repo.NearestPaths(ctx, b.ID, NormalizePath(conceptPath), n)
	if err != nil {
		return nil, fmt.Errorf("nearest paths: %w", err)
	}
	return near, nil
}
