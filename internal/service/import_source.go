package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A Document's source in an import. An export carries the source of every Document under files/<sha256>
// (export_source.go), and the import takes it back by the hash: a blob that stands is not written again, and
// one the directory holds is stored under its hash — the store refuses bytes that are not the ones their
// hash names, whole. A Document whose source is in neither the directory nor the store is stored (or
// stands) as its text, and the import's document says how many such it met (ImportStats.SourcesMissing).

// heldSources names the Documents' sources a directory holds: the files the scan found under files/, each
// named by the SHA-256 of its bytes.
func heldSources(b *okf.Bundle) map[string]bool {
	held := make(map[string]bool)
	for _, rel := range b.Assets {
		if sum, ok := SourceOf(rel); ok {
			held[sum] = true
		}
	}
	return held
}

// sourceSum is the hash of the source a concept names: a Document's whose frontmatter carries a well-formed
// x-capsa-source-sha256 — 64 lower-case hex characters, as a source is named by it. Any other concept, and
// a Document whose key is not a hash, names none.
func sourceSum(c *okf.Concept) (string, bool) {
	if c.Type != okf.DocumentType {
		return "", false
	}
	sum, _ := c.Frontmatter[okf.SourceSHAKey].(string)
	if !validSourceHash(sum) {
		return "", false
	}
	return sum, true
}

// storeSources takes the sources of the directory's Documents back into the store, by the hash. A blob
// that stands is not written again and is not counted; one the directory holds is written and counted —
// once a hash, whatever many Documents name it; a Document whose source is in neither is counted missing,
// and its path is kept for the run's line. With dry nothing is written: the counts say what the import
// would do.
func (r *importRun) storeSources(ctx context.Context, dir string, concepts []*okf.Concept, held map[string]bool, dry bool) error {
	var root *os.Root
	defer func() {
		if root != nil {
			_ = root.Close()
		}
	}()
	// stored is the hashes this run stored, or would: a hash is counted once, whatever many
	// Documents name it — as the import counts it when a blob stands.
	stored := make(map[string]bool)
	for _, c := range concepts {
		sum, ok := sourceSum(c)
		if !ok || stored[sum] {
			continue
		}
		if !fresh(r.bundle) { // a bundle nothing stored yet holds no blob
			_, err := r.repo.BlobMeta(ctx, r.bundle, sum)
			switch {
			case err == nil:
				continue // a blob that stands is not written again
			case !errors.Is(err, store.ErrNotFound):
				return fmt.Errorf("import bundle: the source %s: %w", sum, err)
			}
		}
		if !held[sum] {
			r.st.SourcesMissing++
			r.noSource = append(r.noSource, c.ID)
			continue // a source nowhere is counted for each Document that names it
		}
		stored[sum] = true
		if dry {
			r.st.SourcesStored++
			continue
		}
		if root == nil {
			opened, openErr := os.OpenRoot(dir)
			if openErr != nil {
				return fmt.Errorf("import bundle: %w", openErr)
			}
			root = opened
		}
		if err := r.putSource(ctx, root, sum); err != nil {
			return err
		}
		r.st.SourcesStored++
	}
	return nil
}

// sourceHead is how many bytes of a source are read to name its type.
const sourceHead = 512

// putSource stores one source the directory holds, by its hash. The type is what its first bytes say: the
// archive carries bytes, not the type the client gave the door — and octet-stream when they say nothing.
// The bytes are read once, as a stream; the store refuses a file that is not the one its name says.
func (r *importRun) putSource(ctx context.Context, root *os.Root, sum string) error {
	f, err := root.Open(SourceName(sum))
	if err != nil {
		return fmt.Errorf("import bundle: the source %s: %w", sum, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("import bundle: the source %s: %w", sum, err)
	}
	head := make([]byte, sourceHead)
	// A source shorter than the head is read to its end: an empty one answers io.EOF, and its type is
	// what no bytes say. The store is asked next, and refuses what it refuses.
	n, rerr := io.ReadFull(f, head)
	if rerr != nil && !errors.Is(rerr, io.ErrUnexpectedEOF) && !errors.Is(rerr, io.EOF) {
		return fmt.Errorf("import bundle: the source %s: %w", sum, rerr)
	}
	audit := &store.AuditRow{Actor: r.actor, Action: store.ActionBlobPut}
	mediaType, size := mediaTypeOf(http.DetectContentType(head[:n])), info.Size()
	if _, err := r.repo.PutBlob(ctx, r.bundle, sum, size, mediaType, io.MultiReader(bytes.NewReader(head[:n]), f), audit); err != nil {
		return fmt.Errorf("import bundle: the source %s: %w", sum, err)
	}
	return nil
}

// importNoSource warns, by path alone, of the Documents the import met whose source is in neither the
// directory nor the store. A line names at most pruneNamed paths.
func (s *Service) importNoSource(slug string, st *ImportStats, paths []string) {
	if st.SourcesMissing == 0 {
		return
	}
	s.logger.Warn("capsa: import met Documents whose source is in neither the directory nor the store: their text stands, the original does not — store the file again through the door",
		"bundle", slug, "count", st.SourcesMissing, "paths", namedPaths(paths))
}
