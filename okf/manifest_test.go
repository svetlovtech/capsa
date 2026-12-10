package okf

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// index is a bundle root's index.md whose frontmatter is fm.
func index(fm string) []byte {
	return []byte("---\n" + fm + "---\n# KB\n\n- [Deploy](c.md) - How to deploy.\n")
}

// problemsOf lists a parse's problems as "key" or "key/field", with "?" for one capsa does not know.
func problemsOf(problems []ManifestProblem) []string {
	if len(problems) == 0 {
		return nil
	}
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		s := p.Key
		if p.Field != "" {
			s += "/" + p.Field
		}
		if p.Unknown {
			s += "?"
		}
		out = append(out, s)
	}
	return out
}

func TestParseManifest(t *testing.T) {
	both := Manifest{Links: map[string]string{"related": "related", "x-part-of": "part_of"}, Write: WriteReadOnly}
	cases := []struct {
		name     string
		index    []byte
		want     Manifest
		problems []string
		err      bool
	}{
		{name: "both keys", index: index("okf_version: \"0.3\"\nx-capsa-links: { x-part-of: part_of, related: related }\nx-capsa-write: read_only\n"),
			want: both},
		{name: "writable is the default", index: index("x-capsa-write: writable\n"), want: Manifest{}},
		{name: "links alone", index: index("x-capsa-links:\n  resource: supports\n"), want: Manifest{Links: map[string]string{"resource": "supports"}}},
		{name: "a null and an empty value are an absent key", index: index("x-capsa-links:\nx-capsa-write: \"\"\n"), want: Manifest{}},
		{name: "a string where an object was due", index: index("x-capsa-links: related\nx-capsa-write: read_only\n"),
			want:     Manifest{Write: WriteReadOnly}, // what could be read; the problem says it is not to be stored
			problems: []string{ManifestLinksKey}},
		{name: "a list where an object was due", index: index(ManifestLinksKey + ":\n  - related\n"),
			problems: []string{ManifestLinksKey}},
		{name: "a field that is not a name", index: index("x-capsa-links: { \"re lated\": related }\n"),
			problems: []string{ManifestLinksKey + "/re lated"}},
		{name: "a kind that is not a name", index: index("x-capsa-links: { related: 'sup ports' }\n"),
			problems: []string{ManifestLinksKey + "/related"}},
		{name: "a kind that is a number", index: index("x-capsa-links: { related: 3 }\n"),
			problems: []string{ManifestLinksKey + "/related"}},
		{name: "the dependency key is never mapped", index: index("x-capsa-links: { related: related, x-capsa-depends-on: waits_for }\n"),
			want:     Manifest{Links: map[string]string{"related": "related"}}, // what could be read; the problem says it is not to be stored
			problems: []string{ManifestLinksKey + "/" + dependsOnKey}},
		{name: "the journal's key is never mapped", index: index("x-capsa-links: { related: related, x-capsa-task: has_note }\n"),
			want:     Manifest{Links: map[string]string{"related": "related"}}, // what could be read; the problem says it is not to be stored
			problems: []string{ManifestLinksKey + "/" + TaskKey}},
		{name: "the journal's kind maps no field", index: index("x-capsa-links: { related: related, about: has_note }\n"),
			want:     Manifest{Links: map[string]string{"related": "related"}}, // what could be read; the problem says it is not to be stored
			problems: []string{ManifestLinksKey + "/about"}},
		{name: "an unknown policy word", index: index("x-capsa-write: readonly\n"), problems: []string{ManifestWriteKey}},
		{name: "a policy that is a list", index: index("x-capsa-write: [read_only]\n"), problems: []string{ManifestWriteKey}},
		{name: "an unknown key", index: index("x-capsa-links: { related: related }\nx-capsa-vectors: dense\n"),
			want:     Manifest{Links: map[string]string{"related": "related"}},
			problems: []string{"x-capsa-vectors?"}},
		{name: "an unknown key beside a wrong value", index: index("x-capsa-write: nope\nx-capsa-: 1\n"),
			problems: []string{"x-capsa-?", ManifestWriteKey}},
		{name: "an empty manifest", index: index("okf_version: \"0.3\"\n"), want: Manifest{}},
		{name: "no frontmatter", index: []byte("# KB\n\n- [Deploy](c.md) - How to deploy.\n"), want: Manifest{}},
		{name: "an empty block", index: index(""), want: Manifest{}},
		{name: "a byte order mark and CRLF", index: []byte("\ufeff---\r\nx-capsa-write: read_only\r\n---\r\n"), want: Manifest{Write: WriteReadOnly}},
		{name: "a block that does not parse", index: []byte("---\nx-capsa-links: [\n---\n"), err: true},
		{name: "a block that is a list", index: []byte("---\n- a\n---\n"), err: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, problems, err := ParseManifest(tc.index)
			if tc.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, m)
			assert.Equal(t, tc.problems, problemsOf(problems))
			for _, p := range problems {
				assert.Contains(t, p.Message, p.Key, "a problem names its key")
			}
		})
	}
}

// The manifest an export writes reads back whole: one shape, the fields sorted.
func TestManifestRoundTripsThroughFrontmatter(t *testing.T) {
	m := Manifest{Links: map[string]string{"x-part-of": "part_of", "related": "related"}, Write: WriteReadOnly}
	lines := m.Frontmatter()
	assert.Equal(t, "x-capsa-links:\n  related: related\n  x-part-of: part_of\nx-capsa-write: read_only\n", lines)
	back, problems, err := ParseManifest(index(lines))
	require.NoError(t, err)
	assert.Empty(t, problems)
	assert.Equal(t, m, back)
	assert.False(t, m.IsDefault())
}

// A mapping a manifest stored before a name was capsa's own maps nothing from then on: what ParseManifest
// refuses is left out, what it keeps is kept, and nothing kept is no mapping.
func TestKeptLinks(t *testing.T) {
	links := map[string]string{"about": EdgeHasNote, "serves": "supports", TaskKey: "notes", "": "kind", "a b": "kind", "fine": "no kind"}
	assert.Equal(t, map[string]string{"serves": "supports"}, KeptLinks(links))
	assert.Nil(t, KeptLinks(nil), "no mapping is no mapping")
	assert.Nil(t, KeptLinks(map[string]string{TaskKey: "notes"}), "nothing kept is no mapping")
}

// The defaults are nothing in a file and nothing on the wire.
func TestDefaultManifestIsNothing(t *testing.T) {
	for _, m := range []Manifest{{}, {Links: map[string]string{}}, {Write: WriteWritable}} {
		assert.True(t, m.IsDefault(), "writable, written or not, is the default")
		assert.Empty(t, m.Frontmatter())
	}
	assert.False(t, Manifest{Links: map[string]string{"a": "b"}}.IsDefault())
	assert.False(t, Manifest{Write: WriteReadOnly}.IsDefault())
	for _, m := range []Manifest{{}, {Links: map[string]string{}}} {
		raw, err := json.Marshal(m)
		require.NoError(t, err)
		assert.JSONEq(t, `{}`, string(raw), "the defaults are an empty object on the wire")
	}
}
