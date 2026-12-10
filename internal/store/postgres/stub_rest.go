package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the rest.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) Rows(_ context.Context, _ *store.Page) ([]store.Row, error) {
	return nil, notBuilt("Rows")
}
