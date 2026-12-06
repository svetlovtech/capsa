package service

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// writeBundle writes the concepts as OKF files under dir and generates the
// root index.md from the bundle metadata: its title and description as
// frontmatter, then one link per concept in path order, each with the
// concept's title as its text — as the bundle's own index would have it.
// It is the inverse of ImportBundle for concept files (stored verbatim);
// the original index.md and log.md are not stored, so index.md is
// regenerated — in path order, without the prose the original may have had —
// and log.md is not written.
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
		content := r.Content
		if r.Rank != nil {
			// A task's rank travels as x-capsa-rank — on every task, also one
			// whose rank is the default: else a round trip moves it behind
			// its explicitly ranked neighbours (P3g).
			if content, err = setFrontmatterKeys(content, map[string]string{okf.RankKey: strconv.FormatInt(*r.Rank, 10)}); err != nil {
				return fmt.Errorf("export %s: %w", r.Path, err)
			}
		}
		if err := root.MkdirAll(path.Dir(rel), 0o750); err != nil {
			return fmt.Errorf("create concept directory: %w", err)
		}
		if err := root.WriteFile(rel, []byte(content), 0o600); err != nil {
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
	byPath := make(map[string]store.ConceptContent, len(rows))
	for _, r := range rows {
		byPath[r.Path] = r
	}
	for _, p := range paths {
		fmt.Fprintf(&sb, "- [%s](%s)\n", indexLinkText(byPath[p]), indexLinkTarget(p+".md"))
	}
	if err := root.WriteFile("index.md", []byte(sb.String()), 0o600); err != nil {
		return fmt.Errorf("write index.md: %w", err)
	}
	return nil
}

// indexLinkTarget escapes raw file names for a relative OKF URI reference.
// Escape each segment separately so the slashes still mark directories.
func indexLinkTarget(file string) string {
	segments := strings.Split(file, "/")
	for i, segment := range segments {
		// QueryEscape escapes reserved characters. URI paths spell a space %20.
		segments[i] = strings.ReplaceAll(url.QueryEscape(segment), "+", "%20")
	}
	return strings.Join(segments, "/")
}

// indexBrackets keeps a title from breaking its own link: a bracket in the
// text of a Markdown link is escaped, a line break becomes a space.
var indexBrackets = strings.NewReplacer("[", `\[`, "]", `\]`, "\r", " ", "\n", " ")

// indexLinkText is what a concept is called in the generated index.md: its
// frontmatter `title`, else the last segment of its path — the same title
// the concept is stored under. A file that does not parse keeps its name.
func indexLinkText(r store.ConceptContent) string {
	title := path.Base(r.Path)
	if c, err := okf.ParseConcept(r.Path, path.Dir(r.Path), []byte(r.Content)); err == nil && strings.TrimSpace(c.Title) != "" {
		title = strings.TrimSpace(c.Title)
	}
	return indexBrackets.Replace(title)
}
