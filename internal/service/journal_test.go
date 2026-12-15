package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// journalTokenShaped is a concept's name with a token's shape — the prefix and the 32 URL-safe characters of
// a value — and is no token: nothing judges a name by what it spells, and a concept stored under it has it
// for a key.
const journalTokenShaped = "sk-capsa-" + "aB3-aB3-aB3-aB3-aB3-aB3-aB3-aB3"

// TestJournalTargetIsTheStoredKeyOrEmpty: the key of the concept a read found is the store's own — the view's
// bundle and path, as the read answered them — and a read that answered no concept keeps none.
func TestJournalTargetIsTheStoredKeyOrEmpty(t *testing.T) {
	cases := []struct {
		name string
		view *ConceptView
		want string
	}{
		{"a concept found", &ConceptView{Bundle: "notes", Path: "dir/one"}, "notes/dir/one"},
		{"a concept stored under a path ending in .md", &ConceptView{Bundle: "notes", Path: "dir/one.md"}, "notes/dir/one.md"},
		{"a concept stored under a name that spells a token", &ConceptView{Bundle: "notes", Path: journalTokenShaped}, "notes/" + journalTokenShaped},
		{"a deep path", &ConceptView{Bundle: "ops", Path: "a/b/c/d"}, "ops/a/b/c/d"},
		{"no concept answered", nil, ""},
		{"a view with no path", &ConceptView{Bundle: "notes"}, ""},
		{"a bundle that is not a slug", &ConceptView{Bundle: "a private text", Path: "dir/one"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, JournalTarget(c.view))
		})
	}
}

// TestAReadsKeyIsTheStoredOneWhateverTheSpelling: a concept is asked for under one spelling and answered
// under the key it is stored with — the suffix a file has, the spaces around and a slash at either end are
// not the key's, and a concept stored under a path ending in `.md` keeps it — and a read that finds no
// concept answers no view and no key: one that is not stored, a path that is refused and a bundle the token
// may not read.
func TestAReadsKeyIsTheStoredOneWhateverTheSpelling(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	tok := &store.Token{Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	const content = "---\ntype: Note\n---\nbody\n"
	for _, p := range []string{"dir/one", "dir/two.md.md"} {
		_, _, err := f.svc.PutConcept(ctx, tok, f.slug, p, content)
		require.NoError(t, err, p)
	}
	found := []struct{ asked, key string }{
		{"dir/one", f.slug + "/dir/one"},
		{"dir/one.md", f.slug + "/dir/one"},
		{" dir/one ", f.slug + "/dir/one"},
		{"/dir/one", f.slug + "/dir/one"},
		{"dir/two.md.md", f.slug + "/dir/two.md"}, // the file's name is dir/two.md.md: the key ends in .md
		{"dir/two.md/", f.slug + "/dir/two.md"},   // a slash at the end names the file whose path carries one
	}
	for _, c := range found {
		v, err := f.svc.GetConcept(ctx, tok, f.slug, c.asked)
		require.NoError(t, err, c.asked)
		assert.Equal(t, c.key, JournalTarget(v), "%q is asked: the key is the one it is stored under", c.asked)
	}
	missing := []string{"gone", "dir/one.md.md", "a/.md.md", "index", ".hidden", "../one"}
	for _, asked := range missing {
		v, err := f.svc.GetConcept(ctx, tok, f.slug, asked)
		require.Error(t, err, asked)
		assert.Nil(t, v, asked)
		assert.Empty(t, JournalTarget(v), "%q: a read that finds no concept keeps no key", asked)
	}
	// A bundle the token may not read — one restricted to another: the same.
	outer := &store.Token{Scopes: []string{store.ScopeRead}, BundleIDs: []string{"another-base"}}
	v, err := f.svc.GetConcept(ctx, outer, f.slug, "dir/one")
	require.ErrorIs(t, err, ErrNoBundle)
	assert.Nil(t, v)
	assert.Empty(t, JournalTarget(v))
}

// TestAPathIsNeverNormalizedAgainToBeJudged: the rule of a key holds a hidden segment out in the path as it
// is written and in its normal form — `a/.md.md` comes to `a/.md`, a hidden segment, and is never the
// concept `a` — while a path that names a file under a spelling that is not the key's stays valid.
func TestAPathIsNeverNormalizedAgainToBeJudged(t *testing.T) {
	valid := []string{"a", "dir/one", "dir/one.md", " dir/one ", "dir/one.md.md", " dir/one.md/ ", "dir/one/", "one.md.md", "INDEX2.md"}
	for _, p := range valid {
		assert.NoError(t, ValidatePath(p), "%q", p)
	}
	refused := []string{"a/.md.md", "a/.md", ".md", "a/.env.md", ".hidden", ".git/one", "index", "INDEX.md", "index/", "../one", "dir/../one", "/one", "", " / ", strings.Repeat("a", 501)}
	for _, p := range refused {
		assert.Error(t, ValidatePath(p), "%q", p)
	}
}
