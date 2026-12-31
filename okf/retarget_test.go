package okf

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A target is rewritten where the file holds it and nowhere else: the anchor, the text of a link, the image, an external
// and a root-absolute target, the line breaks stay; a reference definition and superseded_by are targets too.
func TestRewriteTargetsInPlace(t *testing.T) {
	const file = "---\r\ntype: Note\r\nsuperseded_by: old/next\r\n---\r\n# Title\r\n\r\nSee [a](old/a.md#sec), [b](./old/b.md) and [c](/old/c.md), [d](https://example.com/x) and ![i](old/i.png).\r\n\r\n[ref]: old/r.md\r\n"
	// Every target that resolves under old/ is renamed; whatever else is left as it is.
	rename := func(asWritten, resolved string, inBundle bool) string {
		if !inBundle || !strings.Contains("/"+resolved, "/old/") {
			return asWritten
		}
		return strings.ReplaceAll(asWritten, "old/", "new/")
	}
	out, n := RewriteTargets(file, "notes", rename)
	const want = "---\r\ntype: Note\r\nsuperseded_by: new/next\r\n---\r\n# Title\r\n\r\nSee [a](new/a.md#sec), [b](./new/b.md) and [c](/new/c.md), [d](https://example.com/x) and ![i](old/i.png).\r\n\r\n[ref]: new/r.md\r\n"
	assert.Equal(t, want, out)
	assert.Equal(t, 5, n)

	same, n := RewriteTargets(file, "notes", func(asWritten, _ string, _ bool) string { return asWritten })
	assert.Equal(t, file, same, "a target left alone leaves every byte")
	assert.Equal(t, 0, n)
	plain, n := RewriteTargets("# no frontmatter\n[a](old/a.md)\n", ".", rename)
	assert.Equal(t, "# no frontmatter\n[a](old/a.md)\n", plain, "a file that is not a concept is returned as it is")
	assert.Equal(t, 0, n)
}

// A task's dependency is rewritten in the form it was written: a block list, a scalar, a flow list, quoted or not, with
// ".md" or without.
func TestRewriteDependency(t *testing.T) {
	cases := []struct{ name, file, want string }{
		{"a block list", "x-capsa-depends-on:\n  - tasks/a\n  - tasks/b\n", "x-capsa-depends-on:\n  - tasks/a2\n  - tasks/b\n"},
		{"with .md", "x-capsa-depends-on:\n  - tasks/a.md # first\n", "x-capsa-depends-on:\n  - tasks/a2.md # first\n"},
		{"a scalar", "x-capsa-depends-on: tasks/a\n", "x-capsa-depends-on: tasks/a2\n"},
		{"a flow list", "x-capsa-depends-on: [tasks/b,tasks/a, tasks/c]\n", "x-capsa-depends-on: [tasks/b,tasks/a2, tasks/c]\n"},
		{"quoted", "x-capsa-depends-on: [\"tasks/a\"]\n", "x-capsa-depends-on: [\"tasks/a2\"]\n"},
		{"another task", "x-capsa-depends-on:\n  - tasks/other\n", "x-capsa-depends-on:\n  - tasks/other\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const front = "---\ntype: Task\n"
			out, n := RewriteDependency(front+tc.file+"---\nbody\n", "tasks/a", "tasks/a2")
			assert.Equal(t, front+tc.want+"---\nbody\n", out)
			if tc.want == tc.file {
				assert.Equal(t, 0, n)
			} else {
				assert.Equal(t, 1, n)
			}
		})
	}
}

// EncodeTarget writes what §6 asks: a space, a bracket, a "#" and a lone "%" are percent-encoded, a letter of any alphabet
// and a reserved character of a path stay.
func TestEncodeTarget(t *testing.T) {
	assert.Equal(t, "my%20concept%231%25.md", EncodeTarget("my concept#1%.md"))
	assert.Equal(t, "a/b-c_d.~e/тест.md", EncodeTarget("a/b-c_d.~e/тест.md"))
	assert.Equal(t, "x%28y%29.md", EncodeTarget("x(y).md"))
}

// A link whose target is gone leaves the body: an inline link's text stands without its brackets, an image's stays, a
// reference definition's line goes with its line break, and the frontmatter and every other byte stay.
func TestRemoveTargetsInPlace(t *testing.T) {
	const file = "---\r\ntype: Note\r\nsuperseded_by: gone/next\r\n---\r\n# Title\r\n\r\nSee [a](gone/a.md#sec), [b](./gone/b.md) and [c](here/c.md), ![i](gone/i.png).\r\n\r\n[ref]: gone/r.md\r\nAfter.\r\n"
	gone := func(asWritten, resolved string, inBundle bool) string {
		if !inBundle || !strings.Contains("/"+resolved, "/gone/") {
			return asWritten
		}
		return ""
	}
	out, n := RemoveTargets(file, "notes", gone)
	const want = "---\r\ntype: Note\r\nsuperseded_by: gone/next\r\n---\r\n# Title\r\n\r\nSee a, b and [c](here/c.md), ![i](gone/i.png).\r\n\r\nAfter.\r\n"
	assert.Equal(t, want, out)
	assert.Equal(t, 3, n)
	same, n := RemoveTargets(file, "notes", func(asWritten, _ string, _ bool) string { return asWritten })
	assert.Equal(t, file, same)
	assert.Equal(t, 0, n)
	plain, n := RemoveTargets("# no frontmatter\n[a](gone/a.md)\n", ".", gone)
	assert.Equal(t, "# no frontmatter\n[a](gone/a.md)\n", plain, "a file that is not a concept is returned as it is")
	assert.Equal(t, 0, n)
}
