package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The versions of a concept, newest first: each the write that made it — the content as written, by its own
// actor. An unchanged write makes none.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func theVersionsOfAConceptAreTheNewestFirst(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConcept(ctx, coreConcept(b.ID, "a", textOne), actorImport)
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, actorEditor, store.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, "retrying agent", store.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)

	versions, err := r.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2, "one per change: the retried write made none")
	two, one := coreConcept(b.ID, "a", textTwo), coreConcept(b.ID, "a", textOne)
	assert.Equal(t, []store.Version{
		{Version: 2, Content: two.Content, ContentHash: two.ContentHash, Actor: actorEditor, CreatedAt: versions[0].CreatedAt},
		{Version: 1, Content: one.Content, ContentHash: one.ContentHash, Actor: actorImport, CreatedAt: versions[1].CreatedAt},
	}, versions)
	assert.False(t, versions[1].CreatedAt.IsZero())
	assert.False(t, versions[0].CreatedAt.Before(versions[1].CreatedAt), "the newer version is not older")

	versions, err = r.ListVersions(ctx, goneID)
	require.NoError(t, err)
	assert.Empty(t, versions, "a concept that is not there has none")
}

// A page of a concept's versions: newest first, below a bound, with the size of what each wrote and not what
// it wrote; and one version opened whole.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aPageOfTheVersionsCarriesTheSizeAndOneOpensWhole(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConcept(ctx, coreConcept(b.ID, "a", textOne), actorImport)
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textTwo), b, actorEditor, store.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, coreConcept(b.ID, "a", textThree), b, "admin:owner", store.WriteOptions{ExpectedVersion: 2})
	require.NoError(t, err)

	all, err := r.ListVersionsPage(ctx, res.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, all, 3)
	three, two, one := coreConcept(b.ID, "a", textThree), coreConcept(b.ID, "a", textTwo), coreConcept(b.ID, "a", textOne)
	assert.Equal(t, []store.VersionSummary{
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
	assert.Equal(t, store.Version{Version: 2, Content: two.Content, ContentHash: two.ContentHash, Actor: actorEditor, CreatedAt: all[1].CreatedAt}, *v)
	_, err = r.GetVersion(ctx, res.ID, 9)
	require.ErrorIs(t, err, store.ErrNotFound, "a version the concept never had")

	none, err := r.ListVersionsPage(ctx, goneID, 0, 0)
	require.NoError(t, err)
	assert.Empty(t, none, "a concept that is not there has none")
	_, err = r.GetVersion(ctx, goneID, 1)
	assert.ErrorIs(t, err, store.ErrNotFound)
}
