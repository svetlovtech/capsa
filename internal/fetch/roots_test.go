package fetch

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tree is a root of the test's own, with a file in it and one outside it.
type tree struct {
	root      string
	inside    string // root/spec.txt
	outside   string // the file beside the root
	missing   string // a path under the root at which nothing stands
	directory string
}

func newTree(t *testing.T) tree {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "sub"), 0o755))
	inside := filepath.Join(root, "spec.txt")
	outside := filepath.Join(base, "secret.txt")
	for p, body := range map[string]string{inside: "inside", outside: "outside", filepath.Join(root, "sub", "note.txt"): "a note"} {
		require.NoError(t, os.WriteFile(p, []byte(body), 0o644))
	}
	return tree{root: root, inside: inside, outside: outside, missing: filepath.Join(root, "nothing.txt"), directory: filepath.Join(root, "sub")}
}

// read is what an opened file answers.
func read(t *testing.T, f *os.File) string {
	t.Helper()
	t.Cleanup(func() { _ = f.Close() })
	body, err := io.ReadAll(f)
	require.NoError(t, err)
	return string(body)
}

func TestOpenUnderARoot(t *testing.T) {
	tr := newTree(t)
	f, _, err := Open(tr.inside, []string{tr.root})
	require.NoError(t, err)
	assert.Equal(t, "inside", read(t, f))
	// A link inside the root to a file inside it is walked; under a narrower root the same link leads out,
	// and each root is a boundary of its own.
	link := filepath.Join(tr.root, "sub", "link.txt")
	require.NoError(t, os.Symlink(filepath.Join("..", "spec.txt"), link))
	f, _, err = Open(link, []string{tr.root})
	require.NoError(t, err)
	assert.Equal(t, "inside", read(t, f))
	f, _, err = Open(link, []string{filepath.Join(tr.root, "sub")})
	require.Nil(t, f)
	assert.ErrorIs(t, err, ErrOutsideRoots)
	// A traversal that comes back is under the root as cleaned.
	f, _, err = Open(filepath.Join(tr.root, "sub", "..", "spec.txt"), []string{tr.root})
	require.NoError(t, err)
	assert.Equal(t, "inside", read(t, f))
}

func TestOpenRefused(t *testing.T) {
	tr := newTree(t)
	linkOut := filepath.Join(tr.root, "out.txt")
	require.NoError(t, os.Symlink(tr.outside, linkOut))
	cases := []struct {
		name  string
		path  string
		roots []string
		want  error
	}{
		{"no root is named", tr.inside, nil, ErrNoRoots},
		{"a relative path", "spec.txt", []string{tr.root}, ErrOutsideRoots},
		{"the root itself, a directory", tr.root, []string{tr.root}, ErrOutsideRoots},
		{"a directory under the root", tr.directory, []string{tr.root}, ErrOutsideRoots},
		{"a traversal out", filepath.Join(tr.root, "..", "secret.txt"), []string{tr.root}, ErrOutsideRoots},
		{"a file outside every root", tr.outside, []string{tr.root}, ErrOutsideRoots},
		{"a link out of the root", linkOut, []string{tr.root}, ErrOutsideRoots},
		{"a link out, to a path the root does not hold", filepath.Join(tr.root, "..", "nothing.txt"), []string{tr.root}, ErrOutsideRoots},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _, err := Open(tc.path, tc.roots)
			require.Nil(t, f)
			require.ErrorIs(t, err, tc.want)
		})
	}
	t.Run("no file stands at the path", func(t *testing.T) {
		f, _, err := Open(tr.missing, []string{tr.root})
		require.Nil(t, f)
		assert.ErrorContains(t, err, "no file stands at")
		assert.NotErrorIs(t, err, ErrOutsideRoots)
	})
}

func TestTheRootIsALink(t *testing.T) {
	tr := newTree(t)
	base := filepath.Dir(tr.root)
	named := filepath.Join(base, "named")
	require.NoError(t, os.Symlink("root", named))
	// The root is named through a link: the file is asked under the name the administrator gave.
	f, _, err := Open(filepath.Join(named, "spec.txt"), []string{named})
	require.NoError(t, err)
	assert.Equal(t, "inside", read(t, f))
}
