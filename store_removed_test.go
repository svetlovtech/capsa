package capsa

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// No file of the tree names the store that left. The CHANGELOG's released
// sections are the one exception: they stay as they were written. The test
// walks the files CI checks them out as — no working directory, no build —
// and names every file and line it finds, so the next one needs no search.
func TestNoFileNamesTheRemovedStore(t *testing.T) {
	needle := []byte{0x68, 0x65, 0x6c, 0x69, 0x78} // the name, spelled so this file does not carry it
	var hits []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			case ".git", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if name == ".env" { // gitignored; CI checks the tree out without it
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(bytes.ToLower(data), needle) {
			return nil
		}
		if path == "CHANGELOG.md" {
			return changelogHits(t, path, data, needle, &hits)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(strings.ToLower(line), string(needle)) {
				hits = append(hits, path+":"+strconv.Itoa(i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Errorf("the tree names the removed store in %d lines:\n%s", len(hits), strings.Join(hits, "\n"))
	}
}

// changelogHits names the matches outside the released sections: a heading
// `## [X.Y.Z] - date` opens one, and `[Unreleased]` is not one.
func changelogHits(t *testing.T, path string, data, needle []byte, hits *[]string) error {
	t.Helper()
	released := false
	for i, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "## [") {
			version := line
			version = strings.TrimPrefix(version, "## [")
			version, _, _ = strings.Cut(version, "]")
			released = version != "Unreleased"
			continue
		}
		if released || !strings.Contains(strings.ToLower(line), string(needle)) {
			continue
		}
		*hits = append(*hits, path+":"+strconv.Itoa(i+1)+" (outside the released sections)")
	}
	return nil
}
