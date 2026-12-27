package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// A frontmatter that does not parse names the parser's problem beside the path — the advice after the
// one of a colon-space — and never a value of the file: the words of the parser are read by
// okf.YAMLReason alone, and an error whose words quote the file names the path and nothing more.
func TestParseSaysWhyAFrontmatterDoesNotParse(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"a value holding a colon-space unquoted", "---\ntype: Note\ntitle: one: two\n---\n\nBody.\n",
			"capsa: frontmatter does not parse: notes/one.md: " + okf.YAMLProblemMappingValues + yamlColonSpaceAdvice},
		{"a list as a key, a TypeError", "---\ntype: Note\n[a, b]: 1\n---\n\nBody.\n",
			"capsa: frontmatter does not parse: notes/one.md"},
		{"an anchor that is nowhere, a message quoting the file", "---\ntype: Note\ntags: *v4lue-th4t-must-n0t-sh0w\n---\n\nBody.\n",
			"capsa: frontmatter does not parse: notes/one.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parse("notes/one.md", tc.content)
			require.ErrorIs(t, err, errMalformedFrontmatter)
			assert.Equal(t, tc.want, err.Error())
			assert.NotContains(t, err.Error(), "v4lue-th4t-must-n0t-sh0w", "a value of the file never enters the error")
		})
	}

	// A frontmatter that parses answers as before: the same value, quoted, is a concept.
	c, err := parse("notes/one.md", "---\ntype: Note\ntitle: \"one: two # not a comment\"\n---\n\nBody.\n")
	require.NoError(t, err)
	assert.Equal(t, "one: two # not a comment", c.Title)
}
