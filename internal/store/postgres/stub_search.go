package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the two searches, the switch of the normalised words and the grep.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) SearchFTS(_ context.Context, _ string, _ *store.Filter, _ int) ([]store.Hit, error) {
	return nil, notBuilt("SearchFTS")
}

func (s *Store) SearchGrep(_ context.Context, _ string, _ *store.Filter, _ int) ([]store.Hit, error) {
	return nil, notBuilt("SearchGrep")
}

func (s *Store) SearchVector(_ context.Context, _ []float32, _ *store.Filter, _ int) ([]store.Hit, error) {
	return nil, notBuilt("SearchVector")
}

func (s *Store) SetNormalisedWords(_ bool) {}
