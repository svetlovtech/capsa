package okf

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// excludedTree is one bundle the patterns of a scan are read against: four
// concepts — two beside a subdirectory, one under a directory named drafts —
// two assets, a file without a type, and a dot-path that was never in it.
func excludedTree(t *testing.T) string {
	t.Helper()
	return writeBundle(t, map[string]string{
		indexName:                "---\nokf_version: \"0.3\"\n---\n# Ops\n",
		"services/chat.md":       "---\ntype: Service\ntitle: chat\ndescription: The bridge\n---\n# chat\n",
		"services/joy.md":        "---\ntype: Service\ntitle: joy\ndescription: The other\n---\n# joy\n",
		"services/deep/run.md":   "---\ntype: Playbook\ntitle: run\ndescription: How to run it\n---\n# run\n",
		"drafts/old.md":          "---\ntype: Convention\ntitle: old\ndescription: An old draft\n---\n# old\n",
		"drafts/notes/pic.png":   "png",
		"drafts/.hidden/skip.md": "---\ntype: Convention\ntitle: hidden\ndescription: Under a dot-path\n---\n# hidden\n",
		"images/pic.png":         "png",
		"README.md":              "not a concept: no frontmatter\n",
		".config/keep.yml":       "a: 1\n",
	})
}

// The patterns as the scan reads them: a name at any depth, a directory and
// everything under it, a trailing slash, a path from the root, and `*` that
// does not cross `/`. The count is of the files left out — a concept, a file
// without a type and an asset alike — and a dot-path is in no count.
func TestScanBundleExclude(t *testing.T) {
	// The concepts stand in the walk's path order, and are compared as they
	// stand: none is left out.
	full := []string{"drafts/old", "services/chat", "services/deep/run", "services/joy"}
	tests := []struct {
		name                          string
		exclude                       []string
		concepts, assets, nonConcepts []string
		excluded                      int
	}{
		{name: "none", exclude: nil, concepts: full,
			assets: []string{"drafts/notes/pic.png", "images/pic.png"}, nonConcepts: []string{"README.md"}},
		{name: "a name at any depth", exclude: []string{"old.md"},
			concepts: []string{"services/chat", "services/deep/run", "services/joy"}, assets: []string{"drafts/notes/pic.png", "images/pic.png"},
			nonConcepts: []string{"README.md"}, excluded: 1},
		{name: "a directory and everything under it", exclude: []string{"drafts"},
			concepts: []string{"services/chat", "services/deep/run", "services/joy"}, assets: []string{"images/pic.png"},
			nonConcepts: []string{"README.md"}, excluded: 2},
		{name: "a trailing slash", exclude: []string{"drafts/"},
			concepts: []string{"services/chat", "services/deep/run", "services/joy"}, assets: []string{"images/pic.png"},
			nonConcepts: []string{"README.md"}, excluded: 2},
		{name: "a path from the root", exclude: []string{"services/joy.md"},
			concepts: []string{"drafts/old", "services/chat", "services/deep/run"}, assets: []string{"drafts/notes/pic.png", "images/pic.png"},
			nonConcepts: []string{"README.md"}, excluded: 1},
		{name: "* does not cross /", exclude: []string{"services/*.md"},
			concepts: []string{"drafts/old", "services/deep/run"}, assets: []string{"drafts/notes/pic.png", "images/pic.png"},
			nonConcepts: []string{"README.md"}, excluded: 2},
		{name: "a name of any type, at any depth", exclude: []string{"*.png"},
			concepts: full, nonConcepts: []string{"README.md"}, excluded: 2},
		{name: "a file without a type", exclude: []string{"README.md"},
			concepts: full, assets: []string{"drafts/notes/pic.png", "images/pic.png"}, excluded: 1},
		{name: "several patterns", exclude: []string{"images", "old.md"},
			concepts: []string{"services/chat", "services/deep/run", "services/joy"}, assets: []string{"drafts/notes/pic.png"},
			nonConcepts: []string{"README.md"}, excluded: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := ScanBundleWith(excludedTree(t), ScanBundleOptions{Exclude: tc.exclude})
			require.NoError(t, err)
			assert.Equal(t, tc.concepts, conceptIDs(b))
			assert.Equal(t, tc.assets, b.Assets)
			assert.Equal(t, tc.nonConcepts, b.NonConcepts)
			assert.Equal(t, tc.excluded, b.Excluded)
		})
	}
}

// A pattern is not content: one that cannot be read fails the scan before
// the root is opened, and the error names it.
func TestScanBundleRefusesWhatItCannotReadOfExclude(t *testing.T) {
	for _, pat := range []string{"", "/services", "../secrets", "./README.md", "!keep.md", "**/drafts", "a//b", "["} {
		t.Run(pat, func(t *testing.T) {
			_, err := ScanBundleWith("no-such-root", ScanBundleOptions{Exclude: []string{"services", pat}})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "okf: scan bundle: okf: exclude pattern \""+pat+"\"", "the second pattern, named; not the root")
		})
	}
	_, err := ScanBundleWith("no-such-root", ScanBundleOptions{Exclude: []string{"services"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open bundle root", "a pattern that reads is not what fails")
}

// A bundle kept beside other files is scanned without them: a file a pattern
// left out is never read, so one that does not parse as OKF is not an error
// of the scan — and one that would have been a concept is not one.
func TestScanBundleExcludeLeavesAFileOutOfTheBundle(t *testing.T) {
	root := writeBundle(t, map[string]string{"a.md": fmTypeXDoc, "bad.md": fmBadType, "pic.png": "png"})
	b, err := ScanBundleWith(root, ScanBundleOptions{Exclude: []string{"bad.md", "pic.png"}})
	require.NoError(t, err, "the file that does not parse is left out, not read")
	assert.Equal(t, []string{"a"}, conceptIDs(b))
	assert.Empty(t, b.Assets)
	assert.Equal(t, 2, b.Excluded)
}

// A symbolic link under a directory a pattern named is neither listed nor
// counted: the walk counts the files under it and reads nothing there.
func TestScanBundleExcludeOfADirectoryCountsItsFilesAlone(t *testing.T) {
	root := excludedTree(t)
	require.NoError(t, os.Symlink(filepath.Join("..", "README.md"), filepath.Join(root, "drafts", "link.md")))
	b, err := ScanBundleWith(root, ScanBundleOptions{Exclude: []string{"drafts/"}})
	require.NoError(t, err)
	assert.Empty(t, b.Skipped)
	assert.Equal(t, 2, b.Excluded, "the concept and the asset; not the link, not the dot-path")
}
