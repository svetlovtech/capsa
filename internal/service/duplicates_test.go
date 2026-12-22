package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// duplicatesWorld is a service over a store, a base of three notes written through it and the administrator's token.
// The provider is the fake: with nil, no identity is configured.
func duplicatesWorld(t *testing.T, provider *embedtest.Fake) (*Service, *store.Token) {
	t.Helper()
	var p embed.Provider
	if provider != nil {
		p = provider
	}
	svc, _ := newService(t, p)
	admin := &store.Token{ID: "tok-admin", Name: "admin", Scopes: []string{store.ScopeAdmin}}
	for _, slug := range []string{"kb", "other"} {
		_, err := svc.CreateBundle(t.Context(), "cli:test", slug, slug, "")
		require.NoError(t, err)
	}
	for i, p := range []string{"notes/a", "notes/b", "notes/c"} {
		_, _, err := svc.PutConcept(t.Context(), admin, "kb", p, "---\ntype: Note\n---\n# "+p+"\n\n"+p+" the note number "+string(rune('a'+i))+"\n")
		require.NoError(t, err, p)
	}
	_, _, err := svc.PutConcept(t.Context(), admin, "other", "hr/forms", "---\ntype: Note\n---\n# Forms\n\nAsk the office.\n")
	require.NoError(t, err)
	return svc, admin
}

// DuplicatesOf answers one page of a base's pairs of near documents from the edges the pass made, the heaviest first,
// with the figures of the base and the cursor of the next page; without an embeddings provider the page is empty and
// says so; a base the token was not given answers as an unknown one; a limit above the bound is the bound.
func TestDuplicatesOf(t *testing.T) {
	// Without a provider: no identity, no edge, an empty page that says why.
	svc, admin := duplicatesWorld(t, nil)
	page, err := svc.DuplicatesOf(t.Context(), admin, "kb", &DuplicatesQuery{})
	require.NoError(t, err)
	assert.False(t, page.Identity)
	assert.Empty(t, page.Pairs)
	assert.EqualValues(t, 0, page.Total)
	assert.Nil(t, page.Next)

	svc, admin = duplicatesWorld(t, embedtest.NewFake(store.VectorDim))
	_, err = svc.IndexPass(t.Context(), 256)
	require.NoError(t, err)
	_, err = svc.NearPassAll(t.Context(), 256)
	require.NoError(t, err)

	page, err = svc.DuplicatesOf(t.Context(), admin, "kb", &DuplicatesQuery{Limit: 1})
	require.NoError(t, err)
	assert.True(t, page.Identity)
	require.Len(t, page.Pairs, 1)
	assert.EqualValues(t, 3, page.Total, "three notes, three pairs")
	assert.EqualValues(t, 3, page.Mutual, "every edge stands each way here")
	first := page.Pairs[0]
	require.NotNil(t, page.Next)
	assert.Equal(t, first.ScoreText, page.Next.Score, "the cursor carries the score as the server printed it")
	assert.Equal(t, first.A, page.Next.A)
	assert.Equal(t, first.B, page.Next.B)

	rest, err := svc.DuplicatesOf(t.Context(), admin, "kb", &DuplicatesQuery{Limit: 500, After: page.Next})
	require.NoError(t, err)
	require.Len(t, rest.Pairs, 2, "a limit above the bound is the bound; the two other pairs follow")
	assert.Nil(t, rest.Next)
	for _, pair := range rest.Pairs {
		assert.LessOrEqual(t, rest.Pairs[0].Score, first.Score, "the heaviest first")
		assert.NotEqual(t, first.A+first.B, pair.A+pair.B, "a row is answered once")
	}

	// A token given the base alone: another base answers as an unknown one.
	kb, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	given := &store.Token{ID: "tok-given", Name: "given", Scopes: []string{store.ScopeRead}, BundleIDs: []string{kb.ID}}
	_, err = svc.DuplicatesOf(t.Context(), given, "other", &DuplicatesQuery{})
	require.ErrorIs(t, err, ErrNoBundle, "a base the token was not given")
	_, err = svc.DuplicatesOf(t.Context(), given, "ghost", &DuplicatesQuery{})
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.DuplicatesOf(t.Context(), admin, "ghost", &DuplicatesQuery{})
	require.ErrorIs(t, err, ErrNoBundle, "an unknown base and a foreign one answer alike")
	_, err = svc.DuplicatesOf(t.Context(), given, "kb", &DuplicatesQuery{})
	require.NoError(t, err)
}
