package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A literal match is read as the text carries it: a part of an identifier,
// another case, a run the tokeniser keeps whole — where the word search
// finds the whole form alone. The index is the measurement's to build
// (EnsureSubstring); the restriction holds as on every read, and a bound
// cuts the answer.
func TestSearchGrepFindsAnIdentifierAsWritten(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	for path, chunk := range map[string]*chunkSpec{
		"notes/changes": {heading: "The queue", text: "The worker calls memoryChanges before the mark."},
		"notes/setting": {heading: "Settings", text: "CAPSA_FTS_NORM=1 normalises the words."},
		"notes/other":   {heading: "Other", text: "Nothing of an identifier here."},
	} {
		seedChunk(t, r, seedFull(t, r, kb, &conceptSpec{path: path}), chunk)
	}
	require.NoError(t, r.EnsureSubstring(ctx))
	for needle, want := range map[string][]string{
		"memoryChanges": {"notes/changes"},
		"MEMORYCHANGES": {"notes/changes"}, // whatever the case
		"Changes":       {"notes/changes"}, // a part of the identifier: no term of the index
		"CAPSA_FTS_":    {"notes/setting"}, // the tokeniser cuts at `_`; the text keeps it
		"trmlpqx":       nil,
	} {
		hits, err := r.SearchGrep(ctx, needle, &Filter{}, 10)
		require.NoError(t, err)
		assert.Equal(t, want, sortedPaths(hits), "%q", needle)
	}
	hits, err := r.SearchGrep(ctx, "CAPSA", &Filter{}, 1)
	require.NoError(t, err)
	require.Len(t, hits, 1, "the bound cuts the answer")

	// A bundle outside the restriction answers nothing and sends no request;
	// a needle of nothing asks nothing.
	other := seedBundle(t, r, "other")
	hits, err = r.SearchGrep(ctx, "memoryChanges", &Filter{BundleIDs: []string{other.ID}}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits, "the restriction holds on the literal lookup")
	hits, err = r.SearchGrep(ctx, "", &Filter{}, 10)
	require.NoError(t, err)
	assert.Empty(t, hits)
}
