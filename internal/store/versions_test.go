package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The versions of a concept, newest first: each the write that made it —
// the content as written, by its own actor. An unchanged write makes none.
func TestListVersionsIsNewestFirst(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConcept(ctx, concept(b.ID, "a", "one"), actorImport)
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", textTwo), actorEditor, WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", textTwo), "retrying agent", WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)

	versions, err := r.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2, "one per change: the retried write made none")
	two, one := concept(b.ID, "a", textTwo), concept(b.ID, "a", "one")
	assert.Equal(t, []Version{
		{Version: 2, Content: two.Content, ContentHash: two.ContentHash, Actor: actorEditor, CreatedAt: versions[0].CreatedAt},
		{Version: 1, Content: one.Content, ContentHash: one.ContentHash, Actor: actorImport, CreatedAt: versions[1].CreatedAt},
	}, versions)
	assert.False(t, versions[1].CreatedAt.IsZero())
	assert.False(t, versions[0].CreatedAt.Before(versions[1].CreatedAt), "the newer version is not older")

	versions, err = r.ListVersions(ctx, goneID)
	require.NoError(t, err)
	assert.Empty(t, versions, "a concept that is not there has none")
}

// A page of a concept's versions: newest first, below a bound, with the size
// of what each wrote and not what it wrote; and one version opened whole.
func TestListVersionsPageAndGetVersion(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConcept(ctx, concept(b.ID, "a", "one"), actorImport)
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", textTwo), actorEditor, WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", textThree), "admin:owner", WriteOptions{ExpectedVersion: 2})
	require.NoError(t, err)

	all, err := r.ListVersionsPage(ctx, res.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, all, 3)
	three, two, one := concept(b.ID, "a", textThree), concept(b.ID, "a", textTwo), concept(b.ID, "a", "one")
	assert.Equal(t, []VersionSummary{
		{Version: 3, Actor: "admin:owner", CreatedAt: all[0].CreatedAt, Size: len(three.Content), ContentHash: three.ContentHash},
		{Version: 2, Actor: actorEditor, CreatedAt: all[1].CreatedAt, Size: len(two.Content), ContentHash: two.ContentHash},
		{Version: 1, Actor: actorImport, CreatedAt: all[2].CreatedAt, Size: len(one.Content), ContentHash: one.ContentHash},
	}, all)

	// A limit cuts the page; the bound is the lowest version shown.
	page, err := r.ListVersionsPage(ctx, res.ID, 0, 2)
	require.NoError(t, err)
	assert.Equal(t, []int{3, 2}, []int{page[0].Version, page[1].Version})
	page, err = r.ListVersionsPage(ctx, res.ID, 2, 2)
	require.NoError(t, err)
	assert.Equal(t, []int{1}, []int{page[0].Version})
	page, err = r.ListVersionsPage(ctx, res.ID, 1, 2)
	require.NoError(t, err)
	assert.Empty(t, page)

	v, err := r.GetVersion(ctx, res.ID, 2)
	require.NoError(t, err)
	assert.Equal(t, Version{Version: 2, Content: two.Content, ContentHash: two.ContentHash, Actor: actorEditor, CreatedAt: all[1].CreatedAt}, *v)
	_, err = r.GetVersion(ctx, res.ID, 9)
	require.ErrorIs(t, err, ErrNotFound, "a version the concept never had")

	none, err := r.ListVersionsPage(ctx, goneID, 0, 0)
	require.NoError(t, err)
	assert.Empty(t, none, "a concept that is not there has none")
	_, err = r.GetVersion(ctx, goneID, 1)
	assert.ErrorIs(t, err, ErrNotFound)
}

// The mark of an import on a version, and the base it gives the next import: the content of the newest
// version an import wrote, and whether the newest version is one. A version no import wrote is never a
// base; a version written by an older capsa carries no mark, and its actor says it.
func TestImportBasesReadWhatTheVersionsSayOfImports(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	one, two, three := concept(b.ID, "a", textOne), concept(b.ID, "a", textTwo), concept(b.ID, "b", textThree)
	imported, err := r.UpsertConceptIf(ctx, one, "eval", WriteOptions{Imported: true})
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, two, actorEditor, WriteOptions{ExpectedVersion: 1}) // another door wrote since
	require.NoError(t, err)
	native, err := r.UpsertConceptIf(ctx, three, actorEditor, WriteOptions{}) // no import wrote it
	require.NoError(t, err)
	old, err := r.UpsertConcept(ctx, concept(b.ID, "c", textOne), "cli") // the mark absent
	require.NoError(t, err)

	bases, err := r.ImportBases(ctx, []int64{imported.ID, native.ID, old.ID, goneID})
	require.NoError(t, err)
	assert.Equal(t, map[int64]ImportBase{
		imported.ID: {Versions: 2, ImportHash: one.ContentHash},
		native.ID:   {Versions: 1},
		old.ID:      {Versions: 1, NewestImported: true, ImportHash: one.ContentHash},
		goneID:      {},
	}, bases)

	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", textThree), "cli", WriteOptions{Imported: true})
	require.NoError(t, err)
	bases, err = r.ImportBases(ctx, []int64{imported.ID})
	require.NoError(t, err)
	assert.Equal(t, map[int64]ImportBase{imported.ID: {Versions: 3, NewestImported: true, ImportHash: three.ContentHash}}, bases,
		"the newest import's content is the base")

	empty, err := r.ImportBases(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}
