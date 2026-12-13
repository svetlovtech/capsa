package service

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// The files of an export for the client of the HTTP API. `capsa export` on a machine that reaches a server
// alone receives the archive the route answers and writes it into a directory with these — the writes of
// export.go, under its root — and with no writer of its own: both exports leave a file that is there with
// the same bytes alone, its time of modification staying, and take a removed concept's file away with the
// directories that the removal left empty.

// CheckExportDir is the directory rule of every export (exportDirState), for the client of the HTTP API:
// it is asked before the request is sent, so a refused directory costs no transfer.
func CheckExportDir(dir string, overwrite bool) error {
	return exportDirState(dir, overwrite)
}

// Files is the directory an export's received files are written into and removed from, through an os.Root:
// a name from the network directs no write outside it.
type Files struct {
	root *os.Root
}

// OpenExportFiles makes dir when it is missing and opens it as the root of an export's files.
func OpenExportFiles(dir string) (*Files, error) {
	root, err := openExportDir(dir)
	if err != nil {
		return nil, err
	}
	return &Files{root: root}, nil
}

// Put writes one file of an export under the root as an export into a directory writes it: a concept's
// file — `<path>.md`, its bytes as the export carries them — through writeConceptFile, or index.md. A file
// that is already there with the same bytes is left alone. It says whether a file was written.
func (f *Files) Put(name string, data []byte) (bool, error) {
	if name == "index.md" {
		return f.index(data)
	}
	p, ok := strings.CutSuffix(name, ".md")
	if !ok {
		return false, fmt.Errorf("export %s: not a concept's file", name)
	}
	return writeConceptFile(f.root, store.ConceptContent{Path: p, Content: string(data)}, true)
}

// SourceOf is the hash a name of an export carries a Document's source under — files/<sha256> — and false
// for any other name.
func SourceOf(name string) (string, bool) {
	sum, ok := strings.CutPrefix(name, SourceDir+"/")
	if !ok || !validSourceHash(sum) {
		return "", false
	}
	return sum, true
}

// PutSource writes a Document's source the archive carries under the root, as an export into a directory
// writes one: size bytes of r under files/<sha256>, left alone when the one there has the hash's bytes. It
// says whether a file was written. Any other name is refused before a byte is read — the reader of an
// archive hands a name from the network to it.
func PutSource(root *os.Root, name string, size int64, r io.Reader) (bool, error) {
	sum, ok := SourceOf(name)
	if !ok {
		return false, fmt.Errorf("export %s: not a source's name", name)
	}
	return writeSource(root, sum, size, r, true)
}

// PutSource is PutSource under the directory of these files.
func (f *Files) PutSource(name string, size int64, r io.Reader) (bool, error) {
	return PutSource(f.root, name, size, r)
}

// index writes index.md as the archive has it — left alone when the one there has the same bytes — with
// the write writeIndex makes.
func (f *Files) index(data []byte) (bool, error) {
	if holdsFile(f.root, "index.md", data) {
		return false, nil
	}
	if err := f.root.WriteFile("index.md", data, 0o600); err != nil {
		return false, fmt.Errorf("write index.md: %w", err)
	}
	return true, nil
}

// Remove takes a deleted concept's file — conceptPath without .md — out of the directory, and the
// directories that the removal left empty. It says whether a file was there.
func (f *Files) Remove(conceptPath string) (bool, error) {
	return removeConceptFile(f.root, conceptPath+".md")
}

// Close releases the root and answers its error alone: nil when the root closed.
func (f *Files) Close() error {
	return f.root.Close() //nolint:wrapcheck // the root's own error, alone: a word around it made every good close an error
}
