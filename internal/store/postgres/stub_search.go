package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the searches, the normalised words and the grep.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) EnsureSubstring(_ context.Context) error {
	return notBuilt("EnsureSubstring")
}

func (s *Store) FillTextNorm(_ context.Context, _ string, _ int, _ ...store.SendOption) (made int, last string, more bool, err error) {
	return 0, "", false, notBuilt("FillTextNorm")
}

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
