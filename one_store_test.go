package capsa

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// No file of the tree names another database: capsa stores on PostgreSQL, and
// the CHANGELOG with the rest — a released section tells what that release
// does in the names of the tree. The test walks the files CI checks out as —
// no working directory, no build — and names every file and line it finds, so
// the next one needs no search.
func TestTheTreeNamesOneStore(t *testing.T) {
	needle := []byte{0x68, 0x65, 0x6c, 0x69, 0x78} // the name, spelled so this file does not carry it
	var hits []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			// A working copy's and a build's, not the tree's: a stale binary is
			// no file of the tree.
			case ".git", "bin", "node_modules", ".ruff_cache", "__pycache__":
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
		t.Errorf("the tree names another database in %d lines:\n%s", len(hits), strings.Join(hits, "\n"))
	}
}
