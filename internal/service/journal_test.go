package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestJournalTargetIsAKeyOrEmpty: the key of the concept a call reads is spelled as a read asks for it, and a
// slug or a path that is not one leaves it empty — whatever the client sent.
func TestJournalTargetIsAKeyOrEmpty(t *testing.T) {
	cases := []struct {
		name, slug, path, want string
	}{
		{"a concept's key", "notes", "dir/one", "notes/dir/one"},
		{"the suffix a file has", "notes", "dir/one.md", "notes/dir/one"},
		{"the spaces around", "notes", " dir/one ", "notes/dir/one"},
		{"a slash at the end names the file whose path carries one", "notes", " dir/one.md/ ", "notes/dir/one.md"},
		{"a slash at the start: the read strips it", "notes", "/dir/one", "notes/dir/one"},
		{"a slash at the start under its spaces", "notes", "  /dir/one  ", "notes/dir/one"},
		{"a read of one that is not stored keeps its key", "notes", "gone", "notes/gone"},
		{"no bundle", "", "dir/one", ""},
		{"a bundle that is not a slug", "a private text", "dir/one", ""},
		{"a bundle spelled with a capital", "Notes", "dir/one", ""},
		{"no path", "notes", "", ""},
		{"a path that is spaces and slashes", "notes", " / ", ""},
		{"a path that escapes the bundle", "notes", "../one", ""},
		{"a path that climbs inside", "notes", "dir/../one", ""},
		{"a hidden file", "notes", ".hidden", ""},
		{"a hidden directory", "notes", ".git/one", ""},
		{"the index", "notes", "index", ""},
		{"the index as a file", "notes", "INDEX.md", ""},
		{"a path too long", "notes", strings.Repeat("a", 501), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, JournalTarget(c.slug, c.path))
		})
	}
}
