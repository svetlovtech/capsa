package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the graph. Every method in this file answers ErrNotBuilt.
// A family's port takes its methods off, and the last deletes the file with its test.

func (s *Store) BundleGraph(_ context.Context, _ string, _ store.GraphOptions) ([]store.GraphNode, []store.GraphLink, []store.GraphNearEdge, error) {
	return nil, nil, nil, notBuilt("BundleGraph")
}
