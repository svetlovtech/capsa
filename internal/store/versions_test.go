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
	res, err := r.UpsertConcept(ctx, concept(b.ID, "a", "one"), "import")
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", "two"), "editor", WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	_, err = r.UpsertConceptIf(ctx, concept(b.ID, "a", "two"), "retrying agent", WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)

	versions, err := r.ListVersions(ctx, res.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2, "one per change: the retried write made none")
	two, one := concept(b.ID, "a", "two"), concept(b.ID, "a", "one")
	assert.Equal(t, []Version{
		{Version: 2, Content: two.Content, ContentHash: two.ContentHash, Actor: "editor", CreatedAt: versions[0].CreatedAt},
		{Version: 1, Content: one.Content, ContentHash: one.ContentHash, Actor: "import", CreatedAt: versions[1].CreatedAt},
	}, versions)
	assert.False(t, versions[1].CreatedAt.IsZero())
	assert.False(t, versions[0].CreatedAt.Before(versions[1].CreatedAt), "the newer version is not older")

	versions, err = r.ListVersions(ctx, 9999)
	require.NoError(t, err)
	assert.Empty(t, versions, "a concept that is not there has none")
}
