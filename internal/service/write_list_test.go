package service

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A list is one request: everything lands or nothing does, and the answer of a refused list names the item.
func TestPutConcepts(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	ctx := t.Context()
	const note = "---\ntype: Note\n---\nfirst\n"
	absent := func(path string) {
		_, err := svc.GetConcept(ctx, writer, f.slug, path)
		assert.ErrorIs(t, err, store.ErrNotFound, "%s is not stored", path)
	}

	views, err := svc.PutConcepts(ctx, writer, f.slug, []ConceptWrite{
		{Path: "list/a", Content: note}, {Path: "list/b", Content: note + "b\n"}, {Path: "list/c", Content: note + "c\n"},
	})
	require.NoError(t, err)
	require.Len(t, views, 3)
	for i, path := range []string{"list/a", "list/b", "list/c"} {
		assert.Equal(t, path, views[i].Path)
		assert.True(t, views[i].Changed, path)
		assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, path).Version, path)
	}

	// One item under a version that is not the stored one: the item before it, which would have
	// created a path, is not stored either.
	_, err = svc.PutConcepts(ctx, writer, f.slug, []ConceptWrite{
		{Path: "list/new", Content: note},
		{Path: "list/a", Content: note + "moved\n", Opts: []WriteOption{ExpectVersion(7)}},
	})
	require.ErrorIs(t, err, ErrVersionConflict)
	item, ok := errors.AsType[*ItemError](err)
	require.True(t, ok, "the answer names the item")
	assert.Equal(t, 1, item.Index)
	assert.Equal(t, "list/a", item.Path)
	absent("list/new")
	assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, "list/a").Version, "the concept the list would have changed stands as it was")

	// Zero on a path that exists creates only: the list is refused.
	_, err = svc.PutConcepts(ctx, writer, f.slug, []ConceptWrite{
		{Path: "list/fresh", Content: note},
		{Path: "list/a", Content: note, Opts: []WriteOption{ExpectVersion(0)}},
	})
	require.ErrorIs(t, err, ErrVersionConflict)
	item, ok = errors.AsType[*ItemError](err)
	require.True(t, ok)
	assert.Equal(t, 1, item.Index)
	absent("list/fresh")

	// A path named twice.
	_, err = svc.PutConcepts(ctx, writer, f.slug, []ConceptWrite{{Path: "dup", Content: note}, {Path: "dup", Content: note}})
	require.ErrorIs(t, err, ErrPathTwice)
	item, ok = errors.AsType[*ItemError](err)
	require.True(t, ok)
	assert.Equal(t, 1, item.Index)
	assert.Equal(t, "dup", item.Path)
	absent("dup")

	// An unchanged item among changed ones: changed is false for it alone.
	views, err = svc.PutConcepts(ctx, writer, f.slug, []ConceptWrite{
		{Path: "list/a", Content: note},
		{Path: "list/b", Content: note + "moved\n"},
	})
	require.NoError(t, err)
	require.Len(t, views, 2)
	assert.False(t, views[0].Changed)
	assert.Equal(t, 1, views[0].Version)
	assert.True(t, views[1].Changed)
	assert.Equal(t, 2, views[1].Version)
}
