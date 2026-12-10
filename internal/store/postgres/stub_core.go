package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the core: bundles, concepts, their versions and chunks, and the one write.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) ListPendingChunks(_ context.Context, _ int, _ string) ([]store.PendingChunk, error) {
	return nil, notBuilt("ListPendingChunks")
}

func (s *Store) ListPendingChunksAfter(_ context.Context, _ int, _ string, _ store.ChunkKey) ([]store.PendingChunk, error) {
	return nil, notBuilt("ListPendingChunksAfter")
}
