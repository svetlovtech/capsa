package capsa

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// treeFiles lists the files of the tree as git knows them: the tracked files
// and the new ones not yet added, the ignored ones left out — a built binary,
// a tool's directory, an editor's swap is no file of the tree, and a page
// added and not yet staged is still read. One call of git ls-files from the
// module's root, the records split at the NUL, sorted for the walk's order;
// the directories of skipDirs and the files under them are left out. Where
// git is not found the helper walks the tree as the walks before it did, and
// the test's verdict stands either way; the helper logs nothing.
func treeFiles(t *testing.T) []string {
	t.Helper()
	if _, err := exec.LookPath("git"); err == nil {
		out, err := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
		if err == nil {
			var files []string
			for path := range strings.SplitSeq(string(out), "\x00") {
				if path != "" && !inSkippedDir(path) {
					files = append(files, path)
				}
			}
			sort.Strings(files)
			return files
		}
	}
	return walkTreeFiles(t)
}

// walkTreeFiles is treeFiles's fallback on a machine without git: a walk that
// leaves the directories of skipDirs out. An ignored file is read here — the
// walk cannot know git's list — and the test's verdict stands either way.
func walkTreeFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if slices.Contains(skipDirs, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		files = append(files, filepath.ToSlash(path))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

// inSkippedDir says whether a path stands under a directory of skipDirs — the
// list applied by path prefix: a directory of the list, its files left out.
func inSkippedDir(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for _, part := range parts[:len(parts)-1] { // the last part is the file's own name
		if slices.Contains(skipDirs, part) {
			return true
		}
	}
	return false
}

// TestTreeFilesListsWhatGitKnows pins the helper on a small tree of its own: a
// tracked file and a new one not yet staged are answered, the file a
// .gitignore names and the directory of the skip list are not. There the skip
// list does the leaving out — the directory is no ignored one — and the
// fallback walk is pinned on the same tree: it reads the ignored file, for it
// cannot know git's list.
func TestTreeFilesListsWhatGitKnows(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on the PATH: the git list of the helper is proven where git stands")
	}
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	write(".gitignore", "ignored.log\n")
	write("kept.md", "# a tracked file\n")
	if err := os.Mkdir(filepath.Join(root, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join("node_modules", "installed.txt"), "a tool's own, untracked and not ignored\n")
	git("init", "--quiet", ".")
	git("add", ".gitignore", "kept.md")
	git("-c", "user.name=tree", "-c", "user.email=tree@example.invalid", "-c", "commit.gpgsign=false",
		"commit", "--quiet", "-m", "the tree")
	write("new.md", "# a new file, not staged\n")
	write("ignored.log", "the file the .gitignore names\n")

	t.Chdir(root)
	want := []string{".gitignore", "kept.md", "new.md"}
	if files := treeFiles(t); !slices.Equal(files, want) {
		t.Errorf("treeFiles answers %v, %v wanted", files, want)
	}
	walkWant := append(slices.Clone(want), "ignored.log")
	sort.Strings(walkWant)
	if walked := walkTreeFiles(t); !slices.Equal(walked, walkWant) {
		t.Errorf("the fallback walk answers %v, %v wanted", walked, walkWant)
	}
}
