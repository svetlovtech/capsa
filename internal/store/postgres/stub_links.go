package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the links' reads, the relink pass, the literal search and the graph.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) BundleGraph(_ context.Context, _ string, _ store.GraphOptions) ([]store.GraphNode, []store.GraphLink, []store.GraphNearEdge, error) {
	return nil, nil, nil, notBuilt("BundleGraph")
}

func (s *Store) CountLinks(_ context.Context, _ string) (int, error) {
	return 0, notBuilt("CountLinks")
}

func (s *Store) ListDependsOn(_ context.Context, _ []int64) ([]store.DependencyEdge, error) {
	return nil, notBuilt("ListDependsOn")
}

func (s *Store) ListNeighbors(_ context.Context, _ int64) ([]store.Neighbor, error) {
	return nil, notBuilt("ListNeighbors")
}

func (s *Store) RelinkBundle(_ context.Context, _, _ string, _ func(store.RelinkSource) ([]store.LinkInput, error), _ ...store.SendOption) (int, error) {
	return 0, notBuilt("RelinkBundle")
}

func (s *Store) SearchLiteral(_ context.Context, _ string, _ store.LiteralQuery, _ *store.Filter, _ store.LiteralPos, _ int) (*store.LiteralPage, error) {
	return nil, notBuilt("SearchLiteral")
}
