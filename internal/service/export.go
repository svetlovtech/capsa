package service

import (
	"fmt"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// writeBundle writes the concepts as OKF files under dir and generates the
// root index.md from the bundle metadata. It is the inverse of ImportBundle
// for concept files (stored verbatim); the original index.md and log.md are
// not stored, so index.md is regenerated and log.md is not written.
func writeBundle(dir string, b *store.Bundle, rows []store.ConceptContent) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create bundle directory: %w", err)
	}
	// Everything is written through an os.Root: neither a path from the
	// database nor a symbolic link left in the directory can direct a write
	// outside dir.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open bundle directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	for _, r := range rows {
		rel := r.Path + ".md"
		if err := root.MkdirAll(path.Dir(rel), 0o750); err != nil {
			return fmt.Errorf("create concept directory: %w", err)
		}
		if err := root.WriteFile(rel, []byte(r.Content), 0o600); err != nil {
			return fmt.Errorf("write %s: %w", r.Path, err)
		}
	}
	var sb strings.Builder
	if b.OKFVersion != "" || b.Title != "" || b.Description != "" {
		sb.WriteString("---\n")
		if b.OKFVersion != "" {
			fmt.Fprintf(&sb, "okf_version: %q\n", b.OKFVersion)
		}
		if b.Title != "" {
			fmt.Fprintf(&sb, "title: %q\n", b.Title)
		}
		if b.Description != "" {
			fmt.Fprintf(&sb, "description: %q\n", b.Description)
		}
		sb.WriteString("---\n\n")
	}
	title := b.Title
	if title == "" {
		title = b.Slug
	}
	fmt.Fprintf(&sb, "# %s\n\n", title)
	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		paths = append(paths, r.Path)
	}
	slices.Sort(paths)
	for _, p := range paths {
		fmt.Fprintf(&sb, "- [%s](%s.md)\n", p, p)
	}
	if err := root.WriteFile("index.md", []byte(sb.String()), 0o600); err != nil {
		return fmt.Errorf("write index.md: %w", err)
	}
	return nil
}
