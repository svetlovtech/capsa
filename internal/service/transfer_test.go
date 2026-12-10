package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// bundlePath says whether a part's name is a path in the bundle: relative, /-separated, no empty
// segment, no .., no backslash, no leading slash and no control character. Anything else is refused
// before a byte of the request is written.
func TestBundlePathIsAPathInABundle(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
	}{
		{"a.md", true},
		{"index.md", true},
		{"concepts/deploys.md", true},
		{"a/b/c/d.md", true},
		{"a b.md", true},
		{"концепция.md", true},
		{".hidden.md", true}, // a segment with dots is a name; .. alone is not
		{"..a.md", true},
		{"a..md", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../a.md", false},
		{"a/../b.md", false},
		{"./a.md", false},
		{"a/./b.md", false},
		{"/a.md", false},
		{"a/", false},
		{"a//b.md", false},
		{`a\b.md`, false},
		{`\\server\share\a.md`, false},
		{`C:\a.md`, false},
		{"a\x00b.md", false},
		{"a\nb.md", false},
		{"a\x01b.md", false},
		{"a\x7fb.md", false},
	} {
		assert.Equal(t, c.ok, bundlePath(c.name), "%q", c.name)
	}
}
