package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept read at a version carries that version's file under the concept's own fields; a version it
// never had is not found. The read counts nothing here: a door counts it once it answers.
func TestReadFileAtAVersion(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const path = "notes/a"
	files := []string{
		"---\ntype: Note\n---\n# First\n\nThe first text.\n",
		"---\ntype: Note\n---\n# Second\n\nThe second text.\n",
		"---\ntype: Note\n---\n# Third\n\nThe third text.\n",
	}
	for i, content := range files {
		_, _, err := f.svc.PutConcept(ctx, tok, f.slug, path, content)
		require.NoError(t, err)
		assert.Equal(t, i+1, mustVersion(t, f, path), "the write made version %d", i+1)
	}
	at := func(n int) (*ConceptView, error) {
		v, _, err := f.svc.ReadFile(ctx, tok, f.slug, path, "", n)
		return v, err
	}

	first, err := at(1)
	require.NoError(t, err)
	assert.Equal(t, files[0], first.Content, "the file as version 1 wrote it")
	assert.Equal(t, 3, first.Version, "the concept's version is the latest, whatever version was read")
	assert.Equal(t, path, first.Path)
	third, err := at(3)
	require.NoError(t, err)
	assert.Equal(t, files[2], third.Content)
	today, err := f.svc.GetConcept(ctx, tok, f.slug, path)
	require.NoError(t, err)
	assert.Equal(t, third.Content, today.Content, "the latest version is today's file")

	// Without a version the latest file is read, as a door that names none reads it; a version the
	// concept never had is not found.
	none, err := at(0)
	require.NoError(t, err)
	assert.Equal(t, files[2], none.Content)
	_, err = at(4)
	assert.ErrorIs(t, err, store.ErrNotFound, "version 4")
	// A concept that is not there is not found, at any version.
	_, _, err = f.svc.ReadFile(ctx, tok, f.slug, "notes/never", "", 1)
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.NotErrorIs(t, err, ErrNoBundle)
}

// mustVersion is the concept's stored version.
func mustVersion(t *testing.T, f serviceFixture, conceptPath string) int {
	t.Helper()
	v := f.get(t, conceptPath)
	return v.Version
}
