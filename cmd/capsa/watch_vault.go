package main

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/svetlovtech/capsa/internal/obsidian"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/okf"
)

// The Obsidian way of the watch. `capsa import --from obsidian` is refused against a server: the
// conversion runs where the database is. A watch is a client always, and the vault is where the watch is —
// so the folder is converted here, read as the import reads it and made a bundle as the import makes it,
// and what it became goes through the plain import's door, where the lint and the secrets gate run over
// it as over any archive. One rule, one copy: the reading and the adapter are the import's own.

// vaultConflict is the scan's pattern for a conflict's file, the watch's own rule: a name at any depth.
const vaultConflict = "*" + watchConflict

// packResult is what packing the folder ended with: the error of the walk, when there is one, and — the
// Obsidian way — the paths of the notes the adapter could not read as a concept. They are left out of the
// archive, as the import leaves them out of the store.
type packResult struct {
	err     error
	skipped []string
}

// packVault is a vault as one archive of what it became: every converted concept under its path, and the
// bundle's reserved files — index.md keeps its block — in path order. A note the adapter could not read
// is not in it and is named in the result. Nothing of .obsidian/, of a dot-file, of a conflict's file or
// of a file that is not Markdown is read: the scan and the pattern leave them out.
func packVault(w *io.PipeWriter, dir string, now snapshot) packResult {
	// Lenient, as the import scans: a frontmatter that does not parse is the adapter's to count.
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Exclude: []string{vaultConflict}, Lenient: true})
	if err != nil {
		return packResult{err: fmt.Errorf("the vault was not scanned: %w", err)}
	}
	src, err := os.OpenRoot(dir)
	if err != nil {
		return packResult{err: fmt.Errorf("the vault was not opened: %w", err)}
	}
	defer func() { _ = src.Close() }()
	v, err := service.ReadVault(src, b)
	if err != nil {
		return packResult{err: fmt.Errorf("the vault was not read: %w", err)}
	}
	converted, _ := obsidian.Convert(v)
	files := make([]vaultFile, 0, len(converted.Concepts)+len(converted.Reserved))
	for _, c := range converted.Concepts {
		files = append(files, vaultFile{name: c.ID + ".md", data: []byte(c.Content)})
	}
	for _, r := range converted.Reserved {
		files = append(files, vaultFile{name: r.Path, data: r.Content})
	}
	// The archive is the bytes the walk hashed: a note gone or changed since the walk ends the pack here,
	// before the first byte is written, and the folder is walked again.
	if moved := now.movedUnder(dir); moved != "" {
		_ = w.CloseWithError(errFolderMoved)
		return packResult{err: fmt.Errorf("%s: %w", moved, errFolderMoved)}
	}
	slices.SortFunc(files, func(a, c vaultFile) int { return cmp.Compare(a.name, c.name) })
	var res packResult
	for _, f := range converted.FileErrors {
		res.skipped = append(res.skipped, f.Path)
	}
	slices.Sort(res.skipped)

	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	for _, f := range files {
		err = tw.WriteHeader(&tar.Header{Name: f.name, Typeflag: tar.TypeReg, Mode: archiveMode, Size: int64(len(f.data))})
		if err == nil {
			_, err = tw.Write(f.data)
		}
		if err != nil {
			err = fmt.Errorf("%s: %w", f.name, err)
			break
		}
	}
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = zw.Close()
	}
	_ = w.CloseWithError(err)
	if err != nil {
		return packResult{err: fmt.Errorf("the vault was not packed: %w", err)}
	}
	return res
}

// vaultFile is one file of the converted vault's archive.
type vaultFile struct {
	name string
	data []byte
}
