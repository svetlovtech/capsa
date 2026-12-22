package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A deprecation addresses a key as every read does — one suffix taken off, once: the key `dir/two.md` is asked as its
// file's name, `dir/two.md.md`, and deprecated; the key without the suffix, which one normalization more would name,
// stands.
func TestADeprecationNamesTheKeyItWasAsked(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const content = "---\ntype: Note\n---\nbody\n"
	for _, p := range []string{"dir/two", "dir/two.md.md", "dir/keep"} {
		_, _, err := f.svc.PutConcept(ctx, tok, f.slug, p, content)
		require.NoError(t, err, p)
	}
	v, err := f.svc.DeprecateConcept(ctx, tok, f.slug, "dir/two.md.md", "dir/keep", ExpectVersion(1))
	require.NoError(t, err)
	assert.Equal(t, "dir/two.md", v.Path, "the key is the one it is stored under")
	assert.Equal(t, "deprecated", v.Status)
	other, err := f.svc.GetConcept(ctx, tok, f.slug, "dir/two")
	require.NoError(t, err)
	assert.NotEqual(t, "deprecated", other.Status, "the key without the suffix stands")
}
