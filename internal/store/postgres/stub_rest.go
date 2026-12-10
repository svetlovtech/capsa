package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the near edges, the resends and the rest.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) CountNearWaiting(_ context.Context) (int64, error) {
	return 0, notBuilt("CountNearWaiting")
}

func (s *Store) NearOf(_ context.Context, _ int64, _ string, _ int) ([]store.NearEdge, bool, error) {
	return nil, false, notBuilt("NearOf")
}

func (s *Store) NearPass(_ context.Context, _, _ string, _ int) (made int, next string, err error) {
	return 0, "", notBuilt("NearPass")
}

func (s *Store) Resends() store.ResendStats {
	return store.ResendStats{}
}

func (s *Store) Rows(_ context.Context, _ *store.Page) ([]store.Row, error) {
	return nil, notBuilt("Rows")
}
