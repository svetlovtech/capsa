package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the core: bundles, concepts, their versions and chunks, and the one write.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) ConceptFilesByKeys(_ context.Context, _ []string) ([]store.ConceptContent, error) {
	return nil, notBuilt("ConceptFilesByKeys")
}

func (s *Store) DeleteConceptsNotIn(_ context.Context, _ string, _ []string, _ *store.AuditRow) (gone, kept int64, err error) {
	return 0, 0, notBuilt("DeleteConceptsNotIn")
}

func (s *Store) GetVersion(_ context.Context, _ int64, _ int) (*store.Version, error) {
	return nil, notBuilt("GetVersion")
}

func (s *Store) ImportBases(_ context.Context, _ []int64) (map[int64]store.ImportBase, error) {
	return nil, notBuilt("ImportBases")
}

func (s *Store) ListChunksOf(_ context.Context, _ int64, _, _ int, _ string) ([]store.ChunkSummary, error) {
	return nil, notBuilt("ListChunksOf")
}

func (s *Store) ListConceptChunks(_ context.Context, _ *store.ChunkPage) (out []store.ConceptChunks, last string, more bool, err error) {
	return nil, "", false, notBuilt("ListConceptChunks")
}

func (s *Store) ListPendingChunks(_ context.Context, _ int, _ string) ([]store.PendingChunk, error) {
	return nil, notBuilt("ListPendingChunks")
}

func (s *Store) ListPendingChunksAfter(_ context.Context, _ int, _ string, _ store.ChunkKey) ([]store.PendingChunk, error) {
	return nil, notBuilt("ListPendingChunksAfter")
}

func (s *Store) ListPendingChunksOf(_ context.Context, _ int64, _ string) ([]store.PendingChunk, error) {
	return nil, notBuilt("ListPendingChunksOf")
}

func (s *Store) ListVersions(_ context.Context, _ int64) ([]store.Version, error) {
	return nil, notBuilt("ListVersions")
}

func (s *Store) ListVersionsPage(_ context.Context, _ int64, _, _ int) ([]store.VersionSummary, error) {
	return nil, notBuilt("ListVersionsPage")
}

func (s *Store) MissingConcepts(_ context.Context, _ string, _ []string) (missing, native []string, total int, err error) {
	return nil, nil, 0, notBuilt("MissingConcepts")
}

func (s *Store) SetChunkEmbeddings(_ context.Context, _ int64, _ int, _ string, _ []int, _ [][]float32) (int, error) {
	return 0, notBuilt("SetChunkEmbeddings")
}

func (s *Store) StoreChunkVectors(_ context.Context, _ string, _ []store.ConceptVectorsIn, _ bool) (int, error) {
	return 0, notBuilt("StoreChunkVectors")
}

func (s *Store) StoredHashes(_ context.Context, _ string) (map[string]store.StoredConcept, error) {
	return nil, notBuilt("StoredHashes")
}
