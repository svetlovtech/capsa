package main

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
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

// packResult is what packing the folder ended with: the error of the walk, when there is one, the paths of
// the notes the adapter could not read as a concept — they are left out of the archive, as the import
// leaves them out of the store — and, for a file of the archive, the hash of what it carried.
type packResult struct {
	err     error
	skipped []string
	// sent is, by a file's name, the SHA-256 of what the archive carried: the store's own copy of what the
	// watch sent, as an export gives it back.
	sent map[string]string
}

// packVault is a vault as one archive of what it became: every converted concept under its path, and the
// bundle's reserved files — index.md keeps its block — in path order. A note the adapter could not read
// is not in it and is named in the result. Nothing of .obsidian/, of a dot-file, of a conflict's file or
// of a file that is not Markdown is read: the scan and the pattern leave them out.
func packVault(w *io.PipeWriter, dir string, now snapshot) packResult {
	converted, err := readVault(dir)
	if err != nil {
		return packResult{err: err}
	}
	files := vaultFiles(converted)
	// The archive is the bytes the walk hashed: a note gone or changed since the walk ends the pack here,
	// before the first byte is written, and the folder is walked again.
	if moved := now.movedUnder(dir); moved != "" {
		_ = w.CloseWithError(errFolderMoved)
		return packResult{err: fmt.Errorf("%s: %w", moved, errFolderMoved)}
	}
	var res packResult
	for _, f := range converted.FileErrors {
		res.skipped = append(res.skipped, f.Path)
	}
	slices.Sort(res.skipped)
	res.sent = make(map[string]string, len(files))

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
		res.sent[f.name] = sumOfBytes(f.data)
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

// readVault is the vault as the import reads it before it stores anything: scanned leniently — a
// frontmatter that does not parse is the adapter's to count —, read by the adapter's own reader through
// the root the scan went through, and converted.
func readVault(dir string) (*okf.Bundle, error) {
	b, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Exclude: []string{vaultConflict}, Lenient: true})
	if err != nil {
		return nil, fmt.Errorf("the vault was not scanned: %w", err)
	}
	src, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("the vault was not opened: %w", err)
	}
	defer func() { _ = src.Close() }()
	v, err := service.ReadVault(src, b)
	if err != nil {
		return nil, fmt.Errorf("the vault was not read: %w", err)
	}
	converted, _ := obsidian.Convert(v)
	return converted, nil
}

// vaultFiles is the converted vault as the archive carries it: every concept under its path and the
// bundle's reserved files, in path order.
func vaultFiles(converted *okf.Bundle) []vaultFile {
	files := make([]vaultFile, 0, len(converted.Concepts)+len(converted.Reserved))
	for _, c := range converted.Concepts {
		files = append(files, vaultFile{name: c.ID + ".md", data: []byte(c.Content)})
	}
	for _, r := range converted.Reserved {
		files = append(files, vaultFile{name: r.Path, data: r.Content})
	}
	slices.SortFunc(files, func(a, c vaultFile) int { return cmp.Compare(a.name, c.name) })
	return files
}

// vaultFile is one file of the converted vault's archive.
type vaultFile struct {
	name string
	data []byte
}

// sumOfBytes is the SHA-256 of some bytes, as the walk writes it.
func sumOfBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// takeNote is one concept's file of the export against a note of the vault. No note comes back from the
// store as it was written — the adapter gives a plain one its frontmatter and rewrites its links —, so
// the store's file is never written over a note of a person's. It is written where the vault lacks the
// path (a concept an agent stored) and over a file the watch itself wrote that nobody touched since. A
// note changed since the last pass while the store holds other bytes than the watch sends for it now is
// a conflict, as in the plain way, and the folder's version goes to the store converted. The store's
// holding what the watch sends now is its own copy of the note: written nowhere; its file unchanged since
// the last pass leaves the change, if any, to the folder. The rest is left as it stands and counted — a
// person's note the store changed, and a note the adapter cannot read.
func (w *watch) takeNote(name string, data []byte, now *snapshot, synced map[string]string, row *change, c *storeCounts) error {
	digest, remote := sumOfBytes(data), c.remote
	have, there := now.sums[name]
	switch {
	case slices.Contains(now.unread, name):
		c.left++
	case !there && (remote[name] == digest || w.state.Gone[name] == digest):
		// The store's own copy of what the watch last sent, and the person let the note go.
		c.left++
	case !there:
		if err := w.write(name, data); err != nil {
			return fmt.Errorf("watch %s: writing %s: %w", w.slug, name, err)
		}
		now.sums[name], now.sizes[name] = digest, int64(len(data))
		synced[name], remote[name] = digest, digest
		delete(w.state.Gone, name)
		c.written++
	case there && have == digest:
		synced[name], remote[name] = digest, digest // the note is the store's file: nothing to send
	default:
		converted, err := w.convertedOf(name, now, c)
		if err != nil {
			return err
		}
		switch {
		case len(converted) > 0 && bytes.Equal(converted, data):
			// The store holds what the watch sends now: its own copy of the note.
			synced[name], remote[name] = have, digest
		case digest == remote[name]:
			// The store's file is as the last pass saw it: a change here is the folder's alone, and goes
			// with the archive.
		case have != synced[name] && len(converted) == 0:
			// Changed in the folder, and nothing of it can go to the store: it is left as it stands.
			c.left++
			synced[name] = have
		case have != synced[name]:
			// Changed on both sides: the store's version beside, the folder's to the store converted.
			if err := w.writeConflict(name, row, data); err != nil {
				return err
			}
			c.conflicts++
			c.puts = append(c.puts, put{name: name, version: versionOf(row), named: row != nil, data: converted})
			synced[name], remote[name] = have, sumOfBytes(converted)
		case remote[name] == have:
			// Untouched since the last pass, and the store's file as the last pass gave it: the watch's own.
			if err := w.write(name, data); err != nil {
				return fmt.Errorf("watch %s: writing %s: %w", w.slug, name, err)
			}
			now.sums[name], now.sizes[name] = digest, int64(len(data))
			synced[name], remote[name] = digest, digest
			c.written++
		default:
			// Untouched, a person's note: the store's change is not written over it.
			c.left++
			remote[name] = digest
		}
	}
	return nil
}

// convertedOf is a note of the vault as the pack would send it — converted by the adapter, under its
// path — or nothing, for a note the adapter could not read. The vault is converted once a pass, at the
// first note the store's file is held against. Its bytes are read where they stand, so a note gone or
// changed since the walk ends the pass here: nothing more is written and the folder is walked again.
func (w *watch) convertedOf(name string, now *snapshot, c *storeCounts) ([]byte, error) {
	if !c.converted {
		files, err := convertVault(w.dir)
		if err != nil {
			return nil, err
		}
		if moved := now.movedUnder(w.dir); moved != "" {
			return nil, fmt.Errorf("%s: %w", moved, errFolderMoved)
		}
		c.vault, c.converted = files, true
	}
	return c.vault[name], nil
}

// convertVault is every converted file of the vault under its name.
func convertVault(dir string) (map[string][]byte, error) {
	converted, err := readVault(dir)
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte, len(converted.Concepts)+len(converted.Reserved))
	for _, f := range vaultFiles(converted) {
		files[f.name] = f.data
	}
	return files, nil
}

// versionOf is the version a row of the feed names; a path no row names has none.
func versionOf(row *change) int {
	if row == nil {
		return 0
	}
	return row.Version
}
