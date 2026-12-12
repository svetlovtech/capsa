package example

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// smoke is the bundle the test imports: the one this package's files are held to.
const smoke = "../../testdata/smoke"

// TestBundleIsTheSmokeBundle holds the bundle to testdata/smoke, file by file
// and byte for byte: the two are one bundle, and neither moves without the
// other.
func TestBundleIsTheSmokeBundle(t *testing.T) {
	require.Equal(t, treeOf(t, os.DirFS(smoke)), treeOf(t, Bundle))
}

// treeOf is every file of a tree with its bytes, by its slash-separated path.
func treeOf(t *testing.T, fsys fs.FS) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		files[p] = data
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, files)
	return files
}

// entriesOf is every path under a directory, the directories too, as it stands.
func entriesOf(t *testing.T, dir string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel != "." {
			paths = append(paths, filepath.ToSlash(rel))
		}
		return nil
	})
	require.NoError(t, err)
	return paths
}

// The bundle lints to zero errors wherever Write puts it, and Write answers
// its files.
func TestWriteLintsClean(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "kb")
	n, err := Write(dir)
	require.NoError(t, err)
	assert.Equal(t, len(treeOf(t, Bundle)), n)
	assert.Equal(t, treeOf(t, Bundle), treeOf(t, os.DirFS(dir)))

	bundle, err := okf.ScanBundle(dir)
	require.NoError(t, err)
	report, err := okf.LintBundle(bundle, okf.LintOptions{})
	require.NoError(t, err)
	assert.Zero(t, report.Errors, "the written bundle is conformant")
}

// A directory that holds anything is refused, and so is a path that is a file:
// nothing is written, and what stood stands as it was.
func TestWriteRefusesWhatStands(t *testing.T) {
	tests := []struct {
		name string
		hold func(path string) error
		want error
	}{
		{"a file", func(path string) error {
			return os.WriteFile(filepath.Join(path, "notes.md"), []byte("mine"), fileMode)
		}, ErrNotEmpty},
		{"a hidden file", func(path string) error {
			return os.WriteFile(filepath.Join(path, ".DS_Store"), nil, fileMode)
		}, ErrNotEmpty},
		{"an empty directory", func(path string) error {
			return os.Mkdir(filepath.Join(path, "sub"), dirMode)
		}, ErrNotEmpty},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "kb")
			require.NoError(t, os.Mkdir(dir, dirMode))
			require.NoError(t, tt.hold(dir))
			before := entriesOf(t, dir)

			n, err := Write(dir)

			assert.Zero(t, n)
			require.ErrorIs(t, err, tt.want)
			assert.Equal(t, before, entriesOf(t, dir), "nothing was written")
		})
	}
	t.Run("a file where the directory should be", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "kb")
		require.NoError(t, os.WriteFile(path, []byte("mine"), fileMode))

		n, err := Write(path)

		assert.Zero(t, n)
		require.ErrorIs(t, err, ErrNotDirectory)
		raw, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		assert.Equal(t, "mine", string(raw), "the file stands as it was")
	})
}

// A file that cannot be written takes back those written before it: the
// directory is as it was — absent when Write made it, empty when it stood.
func TestWriteTakesBackWhatAFailedWriteLeft(t *testing.T) {
	previous := writeOne
	t.Cleanup(func() { writeOne = previous })
	var calls int
	writeOne = func(dir, name string) ([]string, error) {
		calls++
		if calls == 3 {
			return nil, errors.New("the disk is full")
		}
		return previous(dir, name)
	}

	for _, stood := range []string{"absent", "empty"} {
		t.Run(stood, func(t *testing.T) {
			calls = 0
			dir := filepath.Join(t.TempDir(), "kb")
			if stood == "empty" {
				require.NoError(t, os.Mkdir(dir, dirMode))
			}

			n, err := Write(dir)

			assert.Zero(t, n)
			require.ErrorContains(t, err, "the disk is full")
			entries, err := os.ReadDir(dir)
			if stood == "absent" {
				require.ErrorIs(t, err, fs.ErrNotExist, "the directory Write made is gone")
				return
			}
			require.NoError(t, err)
			assert.Empty(t, entries, "the directory that stood is empty again")
		})
	}
}

// A file another hand wrote while Write worked is not Write's to take back: the exclusive
// create refuses it, and only what Write itself wrote goes.
func TestWriteTakesBackOnlyWhatItWrote(t *testing.T) {
	previous := writeOne
	t.Cleanup(func() { writeOne = previous })
	writeOne = func(dir, name string) ([]string, error) {
		if name == "index.md" {
			// Another hand: the file stands by the time the exclusive create comes.
			if err := os.WriteFile(filepath.Join(dir, name), []byte("another hand\n"), fileMode); err != nil {
				return nil, err
			}
		}
		return previous(dir, name)
	}
	dir := filepath.Join(t.TempDir(), "kb")

	n, err := Write(dir)

	assert.Zero(t, n)
	require.ErrorIs(t, err, fs.ErrExist)
	body, err := os.ReadFile(filepath.Join(dir, "index.md"))
	require.NoError(t, err, "the file another hand wrote stands")
	assert.Equal(t, "another hand\n", string(body))
}

// A destination named with a separator at its end is one directory to the cleanup as without:
// a destination that stood is empty again after a failed write, and is not removed.
func TestWriteKeepsADestinationNamedWithASeparator(t *testing.T) {
	previous := writeOne
	t.Cleanup(func() { writeOne = previous })
	var calls int
	writeOne = func(dir, name string) ([]string, error) {
		calls++
		if calls == 3 {
			return nil, errors.New("the disk is full")
		}
		return previous(dir, name)
	}
	sep := string(filepath.Separator)
	dir := t.TempDir() + sep + "kb" + sep
	require.NoError(t, os.Mkdir(dir, dirMode))

	n, err := Write(dir)

	assert.Zero(t, n)
	require.ErrorContains(t, err, "the disk is full")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err, "the destination that stood still stands")
	assert.Empty(t, entries, "and is empty again")
}

// A directory the write made for a file it then failed to write is this call's too: a
// destination that stood is empty again when the very first write fails.
func TestWriteTakesBackTheDirectoryItMade(t *testing.T) {
	previous := writeOne
	t.Cleanup(func() { writeOne = previous })
	writeOne = func(dir, _ string) ([]string, error) {
		// As the real write begins: the file's directory is made, then the write fails.
		mine, err := makeDirs(dir, filepath.Join(dir, "concepts"))
		if err != nil {
			return nil, err
		}
		return mine, errors.New("the disk is full")
	}
	dir := filepath.Join(t.TempDir(), "kb")
	require.NoError(t, os.Mkdir(dir, dirMode))

	n, err := Write(dir)

	assert.Zero(t, n)
	require.ErrorContains(t, err, "the disk is full")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "the directory that stood is empty again: the one the write made is gone")
}

// A directory another hand made while this call wrote is not this call's: a failed write leaves it.
func TestWriteLeavesADirectoryAnotherHandMade(t *testing.T) {
	previous := writeOne
	t.Cleanup(func() { writeOne = previous })
	writeOne = func(dir, _ string) ([]string, error) {
		// Another hand makes the file's directory first; the write finds it and fails.
		if err := os.Mkdir(filepath.Join(dir, "concepts"), dirMode); err != nil {
			return nil, err
		}
		return nil, errors.New("the disk is full")
	}
	dir := filepath.Join(t.TempDir(), "kb")
	require.NoError(t, os.Mkdir(dir, dirMode))

	n, err := Write(dir)

	assert.Zero(t, n)
	require.ErrorContains(t, err, "the disk is full")
	assert.DirExists(t, filepath.Join(dir, "concepts"), "the directory another hand made stands")
}

// A destination another hand made first, between the look and the making, is not this call's either:
// a failed write leaves it, empty.
func TestWriteLeavesADestinationAnotherHandMadeFirst(t *testing.T) {
	previousWrite, previousMkdir := writeOne, mkdirOne
	t.Cleanup(func() { writeOne, mkdirOne = previousWrite, previousMkdir })
	mkdirOne = func(name string, mode os.FileMode) error {
		// Another hand made it a moment before: the exclusive making answers that it stands.
		if err := os.Mkdir(name, mode); err != nil {
			return err
		}
		return fs.ErrExist
	}
	writeOne = func(_, _ string) ([]string, error) {
		return nil, errors.New("the disk is full")
	}
	dir := filepath.Join(t.TempDir(), "kb")

	n, err := Write(dir)

	assert.Zero(t, n)
	require.ErrorContains(t, err, "the disk is full")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err, "the destination another hand made stands")
	assert.Empty(t, entries)
}
