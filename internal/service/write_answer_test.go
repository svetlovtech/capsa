package service

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The answer of a write says what the write made and where its links lead: a first write makes the bundle and says
// so, the next finds it standing; a link to a path that is not stored is named, once, a link to one that stands and
// a URL are not. The store is not asked for the bundle a second time: the bundle the write was handed carries it.
func TestAWriteAnswerNamesTheBundleItMadeAndTheLinksThatLeadNowhere(t *testing.T) {
	svc := New(teststore.Store(t), nil, slog.New(slog.DiscardHandler), Config{})
	ctx := t.Context()
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)

	v, _, err := svc.PutConcept(ctx, writer, "fresh", "target/stands", "---\ntype: Note\n---\ntext\n")
	require.NoError(t, err)
	assert.True(t, v.BundleCreated, "the first write made the bundle")
	assert.Nil(t, v.Dangling, "no link in the file")

	v, _, err = svc.PutConcept(ctx, writer, "fresh", "source/a",
		"---\ntype: Note\n---\n[stands](/target/stands) [nowhere](/target/missing) [site](https://example.com)\n")
	require.NoError(t, err)
	assert.False(t, v.BundleCreated, "the bundle stood")
	assert.Equal(t, []string{"target/missing"}, v.Dangling, "a link to a path that is not stored, once; a URL is no link to a concept")

	v, _, err = svc.PutConcept(ctx, writer, "fresh", "source/b",
		"---\ntype: Note\n---\n[stands](/target/stands.md#part)\n")
	require.NoError(t, err)
	assert.False(t, v.BundleCreated)
	assert.Nil(t, v.Dangling, "a link whose target stands is not named")

	restricted := &store.Token{Name: "restricted", Scopes: []string{store.ScopeRead, store.ScopeWrite}, BundleIDs: []string{"another-base"}}
	_, _, err = svc.PutConcept(ctx, restricted, "fresh-elsewhere", "notes/x", "---\ntype: Note\n---\ntext\n")
	assert.ErrorIs(t, err, ErrNoBundle, "a token restricted to its bundles makes no bundle")
}

// A list is answered as its items were written one by one: the bundle a first list makes is named on each item.
func TestAListAnswersTheBundleItMadeOnEachItem(t *testing.T) {
	svc := New(teststore.Store(t), nil, slog.New(slog.DiscardHandler), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	views, err := svc.PutConcepts(t.Context(), writer, "made-by-a-list", []ConceptWrite{
		{Path: "list/a", Content: "---\ntype: Note\n---\n[list](/list/b)\n"},
		{Path: "list/b", Content: "---\ntype: Note\n---\ntext\n"},
	})
	require.NoError(t, err)
	require.Len(t, views, 2)
	assert.True(t, views[0].BundleCreated)
	assert.True(t, views[1].BundleCreated)
	assert.Nil(t, views[0].Dangling, "a link to an item of the same list leads somewhere: the list stands")
}

// staleLookup is the store as a second writer read it: the bundle's row stands and its lookup says nothing — the
// read was made before the first writer's request inserted the row.
type staleLookup struct {
	store.Store
	slug string
}

func (s staleLookup) GetBundle(ctx context.Context, slug string) (*store.Bundle, error) {
	if slug == s.slug {
		return nil, store.ErrNotFound
	}
	return s.Store.GetBundle(ctx, slug)
}

// A write that comes as a draft and finds the bundle standing — another request made it under the slug between
// the lookup and the write — is written into it and answers without bundle_created: the outcome is the statement's
// that made the row, never the draft's flag.
func TestAWriteThatAdoptsAStandingBundleDoesNotSayItMadeIt(t *testing.T) {
	home := teststore.Store(t)
	first := New(home, nil, slog.New(slog.DiscardHandler), Config{})
	writer := token(t, first, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()

	v, _, err := first.PutConcept(ctx, writer, "shared", "first/a", "---\ntype: Note\n---\ntext\n")
	require.NoError(t, err)
	assert.True(t, v.BundleCreated, "the first writer made the bundle")

	second := New(staleLookup{Store: home, slug: "shared"}, nil, slog.New(slog.DiscardHandler), Config{})
	v, _, err = second.PutConcept(ctx, writer, "shared", "second/a", "---\ntype: Note\n---\ntext\n")
	require.NoError(t, err)
	assert.False(t, v.BundleCreated, "the write adopted the bundle another request made")
	assert.Equal(t, "shared", v.Bundle, "written into the bundle that stands")
}
