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
		{name: "an unknown policy word", index: index("x-capsa-write: readonly\n"), problems: []string{ManifestWriteKey}},
		{name: "a policy that is a list", index: index("x-capsa-write: [read_only]\n"), problems: []string{ManifestWriteKey}},
		{name: "an unknown key", index: index("x-capsa-links: { related: related }\nx-capsa-vectors: dense\n"),
			want:     Manifest{Links: map[string]string{"related": "related"}},
			problems: []string{"x-capsa-vectors?"}},
		{name: "an unknown key beside a wrong value", index: index("x-capsa-write: nope\nx-capsa-: 1\n"),
			problems: []string{"x-capsa-?", ManifestWriteKey}},

		// ---- the fields a type requires ----
		{name: "the three keys", index: index("x-capsa-links: { related: related }\nx-capsa-required: { Run: [owner, service] }\nx-capsa-write: read_only\n"),
			want: Manifest{Links: map[string]string{"related": "related"}, Write: WriteReadOnly, Required: map[string][]string{"Run": {"owner", "service"}}}},
		{name: "a type that names no field is not named", index: index("x-capsa-required: { Run: [] }\n"), want: Manifest{}},
		{name: "a null mapping of required fields is an absent key", index: index("x-capsa-required:\n"), want: Manifest{}},
		{name: "an empty mapping of required fields is an absent key", index: index("x-capsa-required: {}\n"), want: Manifest{}},
		{name: "required fields that are a string", index: index("x-capsa-required: owner\n"), problems: []string{ManifestRequiredKey}},
		{name: "required fields that are a list", index: index("x-capsa-required:\n  - owner\n"), problems: []string{ManifestRequiredKey}},
		{name: "a type that is not a name", index: index("x-capsa-required: { \"Run Type\": [owner] }\n"),
			problems: []string{ManifestRequiredKey + "/Run Type"}},
		{name: "a type mapped to a string, not a list", index: index("x-capsa-required: { Run: owner }\n"),
			problems: []string{ManifestRequiredKey + "/Run"}},
		{name: "a type mapped to nothing, not a list", index: index("x-capsa-required: { Run: }\n"),
			problems: []string{ManifestRequiredKey + "/Run"}},
		{name: "a field that is not a name", index: index("x-capsa-required: { Run: [owner, \"re lated\"] }\n"),
			want:     Manifest{Required: map[string][]string{"Run": {"owner"}}}, // what could be read; the problem says it is not to be stored
			problems: []string{ManifestRequiredKey + "/Run"}},
		{name: "a field that is a number", index: index("x-capsa-required: { Run: [3] }\n"),
			problems: []string{ManifestRequiredKey + "/Run"}},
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

// The required fields travel as written: the types sorted, a type's fields in their order, one a line; and a
// manifest that names none puts no key on the wire, so one stored before the key existed reads whole.
func TestManifestRequiredRoundTrips(t *testing.T) {
	m := Manifest{Required: map[string][]string{"Run": {"service", "owner"}, "Document": {"source"}}}
	lines := m.Frontmatter()
	assert.Equal(t, "x-capsa-required:\n  Document:\n    - source\n  Run:\n    - service\n    - owner\n", lines)
	back, problems, err := ParseManifest(index(lines))
	require.NoError(t, err)
	assert.Empty(t, problems)
	assert.Equal(t, m, back)
	assert.False(t, m.IsDefault())

	raw, err := json.Marshal(m)
	require.NoError(t, err)
	assert.JSONEq(t, `{"required":{"Document":["source"],"Run":["service","owner"]}}`, string(raw))

	// A manifest stored before the key existed: the two keys as they were written, nothing required.
	stored := []byte(`{"links":{"related":"related"},"write":"read_only"}`)
	var old Manifest
	require.NoError(t, json.Unmarshal(stored, &old))
	assert.Equal(t, Manifest{Links: map[string]string{"related": "related"}, Write: WriteReadOnly}, old)
	assert.Nil(t, old.Required)

	none, err := json.Marshal(Manifest{Links: map[string]string{"related": "related"}, Required: map[string][]string{}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"links":{"related":"related"}}`, string(none), "no required field, no key on the wire")
}

// A name the YAML decoder would read as another scalar — a number, a boolean, a null — is quoted on the way out,
// so the manifest an export writes reads back whole, the write policy with it; an ordinary name is written as it
// stands. Written bare, such a name made the re-import answer CAPSA-W008 and store no manifest.
func TestManifestRequiredQuotesAmbiguousNames(t *testing.T) {
	m := Manifest{Required: map[string][]string{"null": {"owner"}, "Run": {"123", "true", "service"}}, Write: WriteReadOnly}
	lines := m.Frontmatter()
	assert.Equal(t, "x-capsa-required:\n  Run:\n    - \"123\"\n    - \"true\"\n    - service\n  \"null\":\n    - owner\n"+
		"x-capsa-write: read_only\n", lines)
	back, problems, err := ParseManifest(index(lines))
	require.NoError(t, err)
	assert.Empty(t, problems)
	assert.Equal(t, m, back)
}

// The links' names take the same rule: a field the YAML decoder would read as a number or as a null, and a kind
// it would read as a boolean, are quoted on the way out, so the mapping an export writes reads back whole; an
// ordinary field and kind are written as they stand. Written bare, the mapping did not survive the re-import.
func TestManifestLinksQuoteAmbiguousNames(t *testing.T) {
	m := Manifest{Links: map[string]string{"123": "related", "null": "related", "related": "true"}, Write: WriteReadOnly}
	lines := m.Frontmatter()
	assert.Equal(t, "x-capsa-links:\n  \"123\": related\n  \"null\": related\n  related: \"true\"\n"+
		"x-capsa-write: read_only\n", lines)
	back, problems, err := ParseManifest(index(lines))
	require.NoError(t, err)
	assert.Empty(t, problems)
	assert.Equal(t, m, back)
}

// The defaults are nothing in a file and nothing on the wire.
func TestDefaultManifestIsNothing(t *testing.T) {
	for _, m := range []Manifest{{}, {Links: map[string]string{}}, {Write: WriteWritable}, {Required: map[string][]string{}}} {
		assert.True(t, m.IsDefault(), "writable, written or not, is the default")
		assert.Empty(t, m.Frontmatter())
	}
	assert.False(t, Manifest{Links: map[string]string{"a": "b"}}.IsDefault())
	assert.False(t, Manifest{Write: WriteReadOnly}.IsDefault())
	assert.False(t, Manifest{Required: map[string][]string{"Run": {"owner"}}}.IsDefault())
	for _, m := range []Manifest{{}, {Links: map[string]string{}}, {Required: map[string][]string{}}} {
		raw, err := json.Marshal(m)
		require.NoError(t, err)
		assert.JSONEq(t, `{}`, string(raw), "the defaults are an empty object on the wire")
	}
}
