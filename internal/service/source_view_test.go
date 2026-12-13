package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A Document's source is in the answer of its concept as the server parsed the frontmatter — a YAML
// reader's, once: for every form the server reads, the hash and the reader are the keys' as it read
// them. A concept that is no Document with a well-formed hash answers none of it, and never null. A
// version's answer is as it was: the file of a version carries no source.
func TestConceptAnswerCarriesItsSource(t *testing.T) {
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	cases := []struct {
		name   string
		keys   string
		want   map[string]any
		noRead bool
	}{
		{name: "a plain key", keys: "type: Document\nx-capsa-source-sha256: " + sum + "\nx-capsa-source-reader: pdftotext\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "a key in quotes", keys: "\"type\": \"Document\"\n\"x-capsa-source-sha256\": \"" + sum + "\"\n\"x-capsa-source-reader\": \"pdftotext\"\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "a comment after a value", keys: "type: Document # one of a file\nx-capsa-source-sha256: " + sum + " # the sum\nx-capsa-source-reader: pdftotext # who read it\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "a single-quoted value", keys: "type: Document\nx-capsa-source-sha256: '" + sum + "'\nx-capsa-source-reader: 'pdftotext'\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "an anchor before the scalar", keys: "type: &document Document\nx-capsa-source-sha256: " + sum + "\nx-capsa-source-reader: pdftotext\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "a tag", keys: "type: !!str Document\nx-capsa-source-sha256: " + sum + "\nx-capsa-source-reader: pdftotext\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "an escape inside a quoted value", keys: "type: Document\nx-capsa-source-sha256: \"" + sum + "\"\nx-capsa-source-reader: \"pdftotext\\t#1\"\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext\t#1"}},
		{name: "no reader named", keys: "type: Document\nx-capsa-source-sha256: " + sum + "\n",
			want: map[string]any{"sha256": sum, "reader": ""}},
		{name: "a Note", keys: "type: Note\nx-capsa-source-sha256: " + sum + "\nx-capsa-source-reader: pdftotext\n"},
		{name: "a short hash", keys: "type: Document\nx-capsa-source-sha256: " + sum[1:] + "\nx-capsa-source-reader: pdftotext\n"},
		{name: "no hash", keys: "type: Document\nx-capsa-source-reader: pdftotext\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture(t)
			ctx := t.Context()
			_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
			require.NoError(t, err)
			_, _, err = f.svc.PutConcept(ctx, tok, f.slug, "docs/spec", "---\n"+tc.keys+"---\n\nA body.\n")
			require.NoError(t, err)
			assertSource(t, mustGet(t, f.svc, tok, f.slug, "docs/spec"), tc.want)

			// A second version stands; the first one's answer is as it was.
			_, _, err = f.svc.PutConcept(ctx, tok, f.slug, "docs/spec", "---\n"+tc.keys+"---\n\nAnother body.\n")
			require.NoError(t, err)
			assertSource(t, mustGet(t, f.svc, tok, f.slug, "docs/spec"), tc.want)
			old, err := f.svc.ConceptAtVersion(ctx, tok, f.slug, "docs/spec", 1)
			require.NoError(t, err)
			assert.Equal(t, "A body.", bodyOf(old.Content))
			assertSource(t, old, nil)
		})
	}
}

// assertSource is what a view's answer carries under `source`: the hash and the reader, or no member
// at all — never null.
func assertSource(t *testing.T, v *ConceptView, want map[string]any) {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var answered map[string]any
	require.NoError(t, json.Unmarshal(raw, &answered))
	got, has := answered["source"]
	if want == nil {
		assert.False(t, has, "no source is answered: %s", raw)
		return
	}
	assert.True(t, has, "the source is answered: %s", raw)
	assert.Equal(t, want, got)
}

// bodyOf is a file's body: what stands after the frontmatter block, trimmed.
func bodyOf(content string) string {
	_, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return ""
	}
	return strings.TrimSpace(body)
}
