package capsa

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// published is the one writing of another's the tree carries whole: the English stemmer's vocabulary and its
// stems, as the algorithm's page publishes them. A word of the language is no naming of a store, and a line of
// capsa's own is never under these names — the exemption is bound to the publication's bytes, by their digest:
// a file that differs from it, here or under another name, is walked as any other.
var published = map[string]string{
	"internal/store/postgres/testdata/en_vocabulary.txt": "9e44b83e85d8b9c41ed40a0dd0d17a3ca9e7eb3a04683992982e7834f96ebc0f",
	"internal/store/postgres/testdata/en_stems.txt":      "8bb926ad62d3f4bb067f530ae754cee26ecd48de56192629af4dba32c34991a6",
}

// isPublished says whether a file is the publication's bytes under the name they have in the tree — as a walk
// gives it on a system, its separators and all.
func isPublished(path string, data []byte) bool {
	sum := sha256.Sum256(data)
	return published[filepath.ToSlash(path)] == hex.EncodeToString(sum[:])
}

// skipDirs are the directories the tree's document tests leave out: a working
// copy's and a build's, not the tree's — a stale binary is no file of the
// tree. The helper of the tree's file lists (tree_files_test.go) reads the
// list from here.
var skipDirs = []string{".git", "bin", "node_modules", ".ruff_cache", "__pycache__"}

// No file of the tree names another database: capsa stores on PostgreSQL, and
// the CHANGELOG with the rest — a released section tells what that release
// does in the names of the tree. The test reads the files the tree carries as
// git knows them (treeFiles) — no working directory, no build — and names
// every file and line it finds, so the next one needs no search. The
// publication's own files (published) are passed by while their bytes are the
// publication's.
func TestTheTreeNamesOneStore(t *testing.T) {
	needle := []byte{0x68, 0x65, 0x6c, 0x69, 0x78} // the name, spelled so this file does not carry it
	var hits []string
	for _, path := range treeFiles(t) {
		if filepath.Base(path) == ".env" { // gitignored; CI checks the tree out without it
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if isPublished(path, data) {
			continue
		}
		if !bytes.Contains(bytes.ToLower(data), needle) {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(strings.ToLower(line), string(needle)) {
				hits = append(hits, path+":"+strconv.Itoa(i+1))
			}
		}
	}
	if len(hits) > 0 {
		t.Errorf("the tree names another database in %d lines:\n%s", len(hits), strings.Join(hits, "\n"))
	}
}

// TestThePublicationIsBoundToItsBytes pins what the guard passes by: a file of the published list while its
// bytes are the publication's — under the name a walk gives it on this system — and nothing else: not the same
// bytes under another name, not the same name with one byte more.
func TestThePublicationIsBoundToItsBytes(t *testing.T) {
	if len(published) != 2 {
		t.Fatalf("the published list names %d files, 2 are the stemmer's", len(published))
	}
	for path := range published {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !isPublished(path, data) {
			t.Errorf("%s is not the publication's bytes under its name", path)
		}
		// The name a walk gives it: with the system's separators, as the guard asks.
		if !isPublished(filepath.FromSlash(path), data) {
			t.Errorf("%s is not the publication's bytes under the name a walk gives it on this system", path)
		}
		if isPublished(path+".txt", data) {
			t.Errorf("the bytes of %s pass under another name", path)
		}
		if isPublished(path, append(data, '\n')) {
			t.Errorf("%s passes with one byte more", path)
		}
	}
	if isPublished("README.md", nil) {
		t.Error("an empty file passes as published")
	}
}
