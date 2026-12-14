package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept is stored with what hangs under it, read back, and listed in the byte order of its path: the
// upper case before the lower, as Go's strings order and a database's collation does not.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aConceptIsStoredReadBackAndListedInPathOrder(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	put := func(path, body string, tags ...string) store.UpsertConceptResult {
		res, err := r.UpsertConceptIn(ctx, &store.Concept{
			BundleID: b.ID, Path: path, Type: "Note", Title: path, Status: "draft", Tags: tags,
			Frontmatter: []byte("---\ntype: Note\n---\n"), Body: body, Content: "---\ntype: Note\n---\n" + body,
			ContentHash: path + ":" + body,
		}, b, "tok", store.WriteOptions{Chunks: []store.ChunkInput{{Ord: 0, Heading: "h", Text: body}}})
		require.NoError(t, err)
		return res
	}
	made := put("Zeta", "first", "b", "a")
	assert.True(t, made.Created)
	assert.True(t, made.Changed)
	assert.Equal(t, 1, made.Version)
	other := put("adam", "second")
	assert.NotEqual(t, made.ID, other.ID)

	got, err := r.GetConceptOf(ctx, b, "Zeta")
	require.NoError(t, err)
	assert.Equal(t, made.ID, got.ID)
	assert.Equal(t, "first", got.Body)
	assert.Equal(t, []string{"b", "a"}, got.Tags, "the tags as the file names them")
	assert.Equal(t, "tok", got.CreatedBy)
	bundles, err := r.ListBundles(ctx, "m")
	require.NoError(t, err)
	require.Len(t, bundles, 1)
	assert.Equal(t, int64(2), bundles[0].Concepts)
	assert.Equal(t, int64(2), bundles[0].Chunks)
	assert.Equal(t, int64(2), bundles[0].Pending, "a chunk with no vector waits for one")
	assert.Equal(t, int64(0), bundles[0].Indexed)
	byID, err := r.GetConcept(ctx, b.ID, "adam")
	require.NoError(t, err)
	assert.Equal(t, other.ID, byID.ID)
	_, err = r.GetConceptOf(ctx, b, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)

	list, err := r.ListConcepts(ctx, "kb", "", false)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "Zeta", list[0].Path, "the byte order, not a collation's")
	assert.Equal(t, "adam", list[1].Path)
	page, err := r.ListConceptsPage(ctx, "kb", "", "Zeta", nil, 1, false)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "adam", page[0].Path)
	files, err := r.ListConceptContents(ctx, "kb")
	require.NoError(t, err)
	require.Len(t, files, 2)
	assert.Equal(t, "---\ntype: Note\n---\nfirst", files[0].Content)

	// A rewrite makes a version; the same content again writes nothing.
	again := put("Zeta", "rewritten")
	assert.False(t, again.Created)
	assert.Equal(t, 2, again.Version)
	same := put("Zeta", "rewritten")
	assert.False(t, same.Changed, "an unchanged write is a no-op")
	assert.Equal(t, 2, same.Version)
	assert.Equal(t, made.ID, same.ID)
	got, err = r.GetConceptOf(ctx, b, "Zeta")
	require.NoError(t, err)
	assert.Equal(t, 2, got.Version)
	assert.Empty(t, got.Tags, "a rewrite names its tags anew, and this one named none")
}

// A tag named twice is stored as written: the concept answers the list as its file names it, twice.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aTagNamedTwiceComesBackTwice(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	_, err := r.UpsertConceptIn(ctx, &store.Concept{
		BundleID: b.ID, Path: "a", Type: "Note", Title: "a", Status: "draft", Tags: []string{"t", "t", "u", "t"},
		Content: "x", ContentHash: "h",
	}, b, "tok", store.WriteOptions{})
	require.NoError(t, err)
	got, err := r.GetConceptOf(ctx, b, "a")
	require.NoError(t, err)
	assert.Equal(t, []string{"t", "t", "u", "t"}, got.Tags, "the list as it was written")
}

// The guards of the one write: the expected version, a creation only, and a bundle nobody wrote into.
//
//nolint:thelper // a case of the core, run as the body of its own subtest
func aWriteIsRefusedByItsGuardsAndWritesNothing(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	c := &store.Concept{BundleID: b.ID, Path: "notes/a", Type: "Note", Status: "stable", Content: "a", ContentHash: "h1"}
	_, err := r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{ExpectedVersion: 1})
	require.ErrorIs(t, err, store.ErrVersionConflict, "a version expected of a concept that is not there")
	require.ErrorIs(t, err, store.ErrNotFound)
	made, err := r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{MustNotExist: true})
	require.NoError(t, err)
	assert.True(t, made.Created)
	_, err = r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{MustNotExist: true})
	require.ErrorIs(t, err, store.ErrVersionConflict, "a creation only, over a concept that stands")

	c.Content, c.ContentHash = "b", "h2"
	_, err = r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{ExpectedVersion: 7})
	require.ErrorIs(t, err, store.ErrVersionConflict, "another version than the stored one")
	res, err := r.UpsertConceptIn(ctx, c, b, "tok", store.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	assert.Equal(t, 2, res.Version)

	// A bundle nobody wrote into is made by the first write that needs it.
	draft := &store.Bundle{Slug: "fresh", Title: "Fresh"}
	_, err = r.UpsertConceptIn(ctx, &store.Concept{BundleID: "none", Path: "p", Type: "Note", Status: "draft", Content: "c", ContentHash: "h"},
		draft, "tok", store.WriteOptions{})
	require.NoError(t, err)
	_, err = r.GetBundle(ctx, "fresh")
	require.NoError(t, err)
	_, err = r.UpsertConceptIn(ctx, &store.Concept{BundleID: "none", Path: "p", Type: "Note", Status: "draft", ContentHash: "h"},
		draft, "tok", store.WriteOptions{ExpectedVersion: 9})
	require.ErrorIs(t, err, store.ErrVersionConflict)
}
