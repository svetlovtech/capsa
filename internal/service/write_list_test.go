package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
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

// With the setting on a list runs on the store of its base, as a single write does: the base a first write makes is
// made in a database of its own before the list's request, its concepts stand there and nowhere in the home, and a
// refused list leaves what stands there as it was.
func TestAListIsStoredInTheDatabaseOfItsBase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	ctx := t.Context()
	teststore.StandTemplate(t, db, dsn)
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	const note = "---\ntype: Note\n---\nfirst\n"

	views, err := svc.PutConcepts(ctx, writer, "fresh-list", []ConceptWrite{
		{Path: "list/a", Content: note}, {Path: "list/b", Content: note + "b\n"},
	})
	require.NoError(t, err)
	require.Len(t, views, 2)
	b, err := home.GetBundle(ctx, "fresh-list")
	require.NoError(t, err, "the base stands in the registry of the home")
	name := store.DatabaseName(b.ID, "fresh-list")
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
	})
	assert.Equal(t, name, b.Database, "the registry's row names the database")

	st, err := svc.storeOf(ctx, b)
	require.NoError(t, err)
	for _, path := range []string{"list/a", "list/b"} {
		_, err := st.GetConcept(ctx, b.ID, path)
		require.NoError(t, err, "%s stands in the database of the base", path)
		_, err = home.GetConcept(ctx, b.ID, path)
		assert.ErrorIs(t, err, store.ErrNotFound, "%s stands nowhere in the home", path)
	}
	_, err = home.GetConcept(ctx, b.ID, "list/a")
	assert.ErrorIs(t, err, store.ErrNotFound)
	mustAudit(t, st, "concept.put", "list/a")
	mustAudit(t, st, "concept.put", "list/b")

	// A refused list changes nothing there: the path it would have created is absent, and the one it would have
	// changed stands as it was.
	_, err = svc.PutConcepts(ctx, writer, "fresh-list", []ConceptWrite{
		{Path: "list/new", Content: note},
		{Path: "list/a", Content: note + "moved\n", Opts: []WriteOption{ExpectVersion(7)}},
	})
	require.ErrorIs(t, err, ErrVersionConflict)
	_, err = st.GetConcept(ctx, b.ID, "list/new")
	assert.ErrorIs(t, err, store.ErrNotFound)
	c, err := st.GetConcept(ctx, b.ID, "list/a")
	require.NoError(t, err)
	assert.Equal(t, 1, c.Version, "at the version the list left")
}
