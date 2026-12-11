package capsa

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// No file of the tree names the store that left. The CHANGELOG is the one
// exception, whole: its released sections stay as they were written, and the
// lines of the coming release name what was left — a removal is recorded by
// its name, and a removal a reader cannot see named is no migration note.
// The test walks the files CI checks them out as — no working directory,
// no build — and names every file and line it finds, so the next one needs
// no search.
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
			case ".git", "node_modules", ".ruff_cache", "__pycache__": // a working copy's, not the tree's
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
		if path == "CHANGELOG.md" { // the exception, whole: see the comment above
			return nil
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
