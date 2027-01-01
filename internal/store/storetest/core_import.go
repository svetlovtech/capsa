package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The mark of an import on a version, and the base it gives the next import: the content of the newest version
// an import wrote, and whether the newest version is one. A version no import wrote is never a base; a version
// written by an older capsa carries no mark, and its actor says it.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func theVersionsSayWhatAnImportStoredLast(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "imports")
	one, two, three := coreConcept(b.ID, "a", textOne), coreConcept(b.ID, "a", textTwo), coreConcept(b.ID, "b", textThree)
	imported, err := r.UpsertConceptIn(ctx, one, b, "eval", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, two, b, actorEditor, store.WriteOptions{ExpectedVersion: 1}) // another door wrote since
	require.NoError(t, err)
	native, err := r.UpsertConceptIn(ctx, three, b, actorEditor, store.WriteOptions{}) // no import wrote it
	require.NoError(t, err)
	old, err := r.UpsertConcept(ctx, coreConcept(b.ID, "c", textOne), "cli") // the mark absent
	require.NoError(t, err)

	bases, err := r.ImportBases(ctx, []int64{imported.ID, native.ID, old.ID, goneID})
	require.NoError(t, err)
	assert.Equal(t, map[int64]store.ImportBase{
		imported.ID: {Versions: 2, ImportHash: one.ContentHash},
		native.ID:   {Versions: 1},
		old.ID:      {Versions: 1, NewestImported: true, ImportHash: one.ContentHash},
		goneID:      {},
	}, bases)

	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textThree), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	bases, err = r.ImportBases(ctx, []int64{imported.ID})
	require.NoError(t, err)
	assert.Equal(t, map[int64]store.ImportBase{imported.ID: {Versions: 3, NewestImported: true, ImportHash: three.ContentHash}}, bases,
		"the newest import's content is the base")

	empty, err := r.ImportBases(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)

	// The hashes an import compares carry the version each concept stands at: the import's write of a file is
	// conditional on it.
	hashes, err := r.StoredHashes(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]store.StoredConcept{
		"a": {ID: imported.ID, Hash: three.ContentHash, Version: 3},
		"b": {ID: native.ID, Hash: three.ContentHash, Version: 1},
		"c": {ID: old.ID, Hash: one.ContentHash, Version: 1},
	}, hashes)
}

// The prune takes back only what an import gave. A concept another way wrote, and one an import wrote and
// another way changed since, stay though nothing keeps their path; the count a prune's tenth is taken of is
// what an import gave.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func thePruneTakesBackOnlyWhatAnImportGave(t *testing.T, newStore factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConceptIn(ctx, coreConcept(b.ID, "given", "given"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "edited", "edited"), b, "cli", store.WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "edited", "edited in capsa"), b, "agent", store.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "native", "native"), b, "seeder", store.WriteOptions{})
	require.NoError(t, err)

	missing, native, total, err := r.MissingConcepts(ctx, b.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"given"}, missing)
	assert.ElementsMatch(t, []string{"edited", "native"}, native)
	assert.Equal(t, 1, total)

	// A path the directory names is not a candidate, and an unknown bundle has none.
	deleted, kept, err := r.DeleteConceptsNotIn(ctx, b.ID, []string{"given"}, nil)
	require.NoError(t, err)
	assert.Zero(t, deleted)
	assert.Zero(t, kept, "named, so not a candidate")
	deleted, kept, err = r.DeleteConceptsNotIn(ctx, "00000000-0000-0000-0000-000000000000", []string{"x"}, nil)
	require.NoError(t, err)
	assert.Zero(t, deleted)
	assert.Zero(t, kept)

	gone, held, err := r.DeleteConceptsNotIn(ctx, b.ID, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), gone)
	assert.Zero(t, held)
	_, err = r.GetConcept(ctx, b.ID, "given")
	assert.ErrorIs(t, err, store.ErrNotFound)
	for _, path := range []string{"edited", "native"} {
		_, err = r.GetConcept(ctx, b.ID, path)
		assert.NoError(t, err, path)
	}
}
