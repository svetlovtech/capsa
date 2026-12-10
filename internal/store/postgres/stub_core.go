package postgres

import (
	"context"
	"encoding/json"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the core: bundles, concepts, their versions and chunks, and the one write.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) ConceptFilesByKeys(_ context.Context, _ []string) ([]store.ConceptContent, error) {
	return nil, notBuilt("ConceptFilesByKeys")
}

func (s *Store) CountChunks(_ context.Context) (int64, error) {
	return 0, notBuilt("CountChunks")
}

func (s *Store) CountPendingChunks(_ context.Context, _, _ string) (int, error) {
	return 0, notBuilt("CountPendingChunks")
}

func (s *Store) CountStaleEmbeddings(_ context.Context, _, _ string) (int, error) {
	return 0, notBuilt("CountStaleEmbeddings")
}

func (s *Store) CreateBundle(_ context.Context, _, _, _, _ string, _ json.RawMessage, _ *store.AuditRow) (*store.Bundle, error) {
	return nil, notBuilt("CreateBundle")
}

func (s *Store) DeleteBundle(_ context.Context, _ string, _ *store.AuditRow) error {
	return notBuilt("DeleteBundle")
}

func (s *Store) DeleteConceptsNotIn(_ context.Context, _ string, _ []string, _ *store.AuditRow) (int64, int64, error) {
	return 0, 0, notBuilt("DeleteConceptsNotIn")
}

func (s *Store) GetBundle(_ context.Context, _ string) (*store.Bundle, error) {
	return nil, notBuilt("GetBundle")
}

func (s *Store) GetConcept(_ context.Context, _, _ string) (*store.Concept, error) {
	return nil, notBuilt("GetConcept")
}

func (s *Store) GetConceptOf(_ context.Context, _ *store.Bundle, _ string) (*store.Concept, error) {
	return nil, notBuilt("GetConceptOf")
}

func (s *Store) GetVersion(_ context.Context, _ int64, _ int) (*store.Version, error) {
	return nil, notBuilt("GetVersion")
}

func (s *Store) ImportBases(_ context.Context, _ []int64) (map[int64]store.ImportBase, error) {
	return nil, notBuilt("ImportBases")
}

func (s *Store) ListBundles(_ context.Context, _ string) ([]store.BundleWithCount, error) {
	return nil, notBuilt("ListBundles")
}

func (s *Store) ListChunksOf(_ context.Context, _ int64, _, _ int, _ string) ([]store.ChunkSummary, error) {
	return nil, notBuilt("ListChunksOf")
}

func (s *Store) ListConceptChunks(_ context.Context, _ *store.ChunkPage) ([]store.ConceptChunks, string, bool, error) {
	return nil, "", false, notBuilt("ListConceptChunks")
}

func (s *Store) ListConceptContents(_ context.Context, _ string) ([]store.ConceptContent, error) {
	return nil, notBuilt("ListConceptContents")
}

func (s *Store) ListConcepts(_ context.Context, _, _ string, _ bool) ([]store.ConceptSummary, error) {
	return nil, notBuilt("ListConcepts")
}

func (s *Store) ListConceptsByType(_ context.Context, _, _ string, _ store.TypedQuery) ([]store.TypedConcept, error) {
	return nil, notBuilt("ListConceptsByType")
}

func (s *Store) ListConceptsPage(_ context.Context, _, _, _ string, _ int, _ bool) ([]store.ConceptSummary, error) {
	return nil, notBuilt("ListConceptsPage")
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

func (s *Store) MissingConcepts(_ context.Context, _ string, _ []string) ([]string, []string, int, error) {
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

func (s *Store) UpsertBundle(_ context.Context, _, _, _, _ string, _ json.RawMessage, _ ...store.SendOption) (*store.Bundle, error) {
	return nil, notBuilt("UpsertBundle")
}

func (s *Store) UpsertConcept(_ context.Context, _ *store.Concept, _ string) (store.UpsertConceptResult, error) {
	return store.UpsertConceptResult{}, notBuilt("UpsertConcept")
}

func (s *Store) UpsertConceptIn(_ context.Context, _ *store.Concept, _ *store.Bundle, _ string, _ store.WriteOptions) (store.UpsertConceptResult, error) {
	return store.UpsertConceptResult{}, notBuilt("UpsertConceptIn")
}

func (s *Store) UpsertConceptInSeq(_ context.Context, _ *store.Concept, _ *store.Bundle, _ string, _ store.WriteOptions, _ ...store.SendOption) (store.UpsertConceptResult, error) {
	return store.UpsertConceptResult{}, notBuilt("UpsertConceptInSeq")
}
