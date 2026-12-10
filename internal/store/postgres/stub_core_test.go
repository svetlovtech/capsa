package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the core: bundles, concepts, their versions and chunks, and the one write.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestCoreStubs(t *testing.T) {
	familyStubs(t, "core", []string{
		"ConceptFilesByKeys",
		"CountChunks",
		"CountPendingChunks",
		"CountStaleEmbeddings",
		"CreateBundle",
		"DeleteBundle",
		"DeleteConceptsNotIn",
		"GetBundle",
		"GetConcept",
		"GetConceptOf",
		"GetVersion",
		"ImportBases",
		"ListBundles",
		"ListChunksOf",
		"ListConceptChunks",
		"ListConceptContents",
		"ListConcepts",
		"ListConceptsByType",
		"ListConceptsPage",
		"ListPendingChunks",
		"ListPendingChunksAfter",
		"ListPendingChunksOf",
		"ListVersions",
		"ListVersionsPage",
		"MissingConcepts",
		"SetChunkEmbeddings",
		"StoreChunkVectors",
		"StoredHashes",
		"UpsertBundle",
		"UpsertConcept",
		"UpsertConceptIn",
		"UpsertConceptInSeq",
	})
}
