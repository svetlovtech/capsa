package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The answer of one concept carries its source on both doors: a Document's hash and reader as the
// server parsed the frontmatter, for the forms a reader of lines missed; a concept that is no Document
// with a well-formed hash answers no member at all, and never null.
func TestOneConceptAnswerCarriesItsSource(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	_, err := svc.CreateBundle(t.Context(), nameTest, "kb", "Knowledge", "")
	require.NoError(t, err)
	tok := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	// /api/v1 is behind a bearer alone: the door asks the read scope by its name.
	read, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		name string
		keys string
		want map[string]any
	}{
		{name: "a plain key", keys: "type: Document\nx-capsa-source-sha256: " + sum + "\nx-capsa-source-reader: pdftotext\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "an anchor before the scalar", keys: "type: &document Document\nx-capsa-source-sha256: " + sum + "\nx-capsa-source-reader: pdftotext\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "a tag", keys: "type: !!str Document\nx-capsa-source-sha256: " + sum + "\nx-capsa-source-reader: pdftotext\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext"}},
		{name: "an escape inside a quoted value", keys: "type: Document\nx-capsa-source-sha256: \"" + sum + "\"\nx-capsa-source-reader: \"pdftotext\\t#1\"\n",
			want: map[string]any{"sha256": sum, "reader": "pdftotext\t#1"}},
		{name: "a Note", keys: "type: Note\nx-capsa-source-sha256: " + sum + "\n"},
		{name: "a short hash", keys: "type: Document\nx-capsa-source-sha256: " + sum[1:] + "\n"},
		{name: "no hash", keys: "type: Document\nx-capsa-source-reader: pdftotext\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := svc.PutConcept(t.Context(), tok, "kb", "docs/spec", "---\n"+tc.keys+"---\n\nA body.\n")
			require.NoError(t, err)
			for door, bearer := range map[string]string{Prefix: jwt, V1Prefix: read} {
				res := call(t, h, http.MethodGet, door+"/bundles/kb/concepts/docs/spec", bearer, "")
				require.Equal(t, http.StatusOK, res.status, res.raw)
				got, has := res.obj()["source"]
				if tc.want == nil {
					assert.False(t, has, "%s: no source is answered: %s", door, res.raw)
					continue
				}
				assert.Equal(t, tc.want, got, door)
			}
		})
	}
}
