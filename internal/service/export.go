package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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
		if _, err := writeConceptFile(root, r, false); err != nil {
			return err
		}
	}
	entries := make([]indexEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, indexEntry{path: r.Path, title: indexLinkText(r)})
	}
	_, err = writeIndex(root, b, entries, false)
	return err
}

// writeConceptFile writes a concept's file under root, through the
// directories its path needs. With changedOnly, a file that is already there
// with the same bytes is left alone — its time of modification stays, so a
// folder under git shows no difference (an export with --since). It says
// whether a file was written.
func writeConceptFile(root *os.Root, r store.ConceptContent, changedOnly bool) (bool, error) {
	rel := r.Path + ".md"
	content := r.Content
	if r.Rank != nil {
		// A task's rank travels as x-capsa-rank — on every task, also one
		// whose rank is the default: else a round trip moves it behind
		// its explicitly ranked neighbours (P3g).
		var err error
		if content, err = setFrontmatterKeys(content, map[string]string{okf.RankKey: strconv.FormatInt(*r.Rank, 10)}); err != nil {
			return false, fmt.Errorf("export %s: %w", r.Path, err)
		}
	}
	if changedOnly && holdsFile(root, rel, []byte(content)) {
		return false, nil
	}
	if err := root.MkdirAll(path.Dir(rel), 0o750); err != nil {
		return false, fmt.Errorf("create concept directory: %w", err)
	}
	if err := root.WriteFile(rel, []byte(content), 0o600); err != nil {
		return false, fmt.Errorf("write %s: %w", r.Path, err)
	}
	return true, nil
}

// holdsFile says whether the file under root is there with exactly these
// bytes. A read that fails for any reason says no: the write that follows
// reports its own error.
func holdsFile(root *os.Root, rel string, data []byte) bool {
	old, err := root.ReadFile(rel)
	return err == nil && bytes.Equal(old, data)
}

// removeConceptFile takes a deleted concept's file out of the directory, and
// the directories that the removal left empty — as an export into an empty
// directory would not have made them. It says whether a file was there.
func removeConceptFile(root *os.Root, rel string) (bool, error) {
	if err := root.Remove(rel); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("remove %s: %w", rel, err)
	}
	removeEmptyDirs(root, rel)
	return true, nil
}

// removeEmptyDirs takes away the directories above a removed file that the
// removal left empty, the nearest first. A directory that is not there, or
// that still holds something, is not capsa's to remove: there it stops.
func removeEmptyDirs(root *os.Root, rel string) {
	for dir := path.Dir(rel); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		if root.Remove(dir) != nil {
			return
		}
	}
}

// indexEntry is one concept of the generated index.md: where its file is and
// the text it is linked by.
type indexEntry struct {
	path  string
	title string
}

// bundleIndex is the root index.md of a bundle: its metadata as frontmatter,
// then one link per concept in path order — as the bundle's own index would
// have it.
func bundleIndex(b *store.Bundle, entries []indexEntry) []byte {
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, c indexEntry) int { return strings.Compare(a.path, c.path) })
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
	for _, e := range entries {
		fmt.Fprintf(&sb, "- [%s](%s)\n", e.title, indexLinkTarget(e.path+".md"))
	}
	return []byte(sb.String())
}

// writeIndex writes the generated index.md and says whether it did; with
// changedOnly, an index that is already there with the same bytes is left
// alone.
func writeIndex(root *os.Root, b *store.Bundle, entries []indexEntry, changedOnly bool) (bool, error) {
	data := bundleIndex(b, entries)
	if changedOnly && holdsFile(root, "index.md", data) {
		return false, nil
	}
	if err := root.WriteFile("index.md", data, 0o600); err != nil {
		return false, fmt.Errorf("write index.md: %w", err)
	}
	return true, nil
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
	title := ""
	if c, err := okf.ParseConcept(r.Path, path.Dir(r.Path), []byte(r.Content)); err == nil {
		title = strings.TrimSpace(c.Title)
	}
	return indexTitle(title, r.Path)
}

// indexTitle is what a concept is called in the generated index.md when its
// title is known — the title the concept is stored under: the same text as
// its file's frontmatter gives. A title that is not there is the last
// segment of the path.
func indexTitle(title, p string) string {
	if title == "" {
		title = path.Base(p)
	}
	return indexBrackets.Replace(title)
}

// ExportDelta is what an export with --since did: the numbers the command
// prints. Since is the cursor it started from and Cursor the head of the
// change feed when it was read — where the next export starts. Changed is
// how many concepts the feed named, Written how many files were written —
// index.md among them when the bundle's list changed —, Removed how many
// were taken away, and Whole whether the feed showed a change of the whole
// bundle (an import), after which every concept was compared.
type ExportDelta struct {
	Since   int64 `json:"since"`
	Cursor  int64 `json:"cursor"`
	Changed int   `json:"changed"`
	Written int   `json:"written"`
	Removed int   `json:"removed"`
	Whole   bool  `json:"whole_bundle"`
}

// FeedHead is the head of the change feed — the cursor a whole export
// prints, so that the next export with --since starts there. The command
// reads it before the files are written: a change committed while they are
// is in them and in the next window, where it is written again with the same
// bytes and left alone — never in neither.
func (s *Service) FeedHead(ctx context.Context) (int64, error) {
	head, err := s.repo.AuditHead(ctx)
	if err != nil {
		return 0, fmt.Errorf("changes: %w", err)
	}
	return head, nil
}

// ExportBundleSince brings dir — an earlier export of the bundle — in step
// with the change feed since the cursor: every concept the feed changed is
// written as it is stored now, and a file already there with the same bytes
// is not rewritten. A concept the feed deleted has its file removed, and the
// directories that empties. index.md is made again from the bundle as it is
// now, and left alone when its bytes are the same. The feed naming a change
// of the whole bundle (an import: its row names no concept) means every
// concept is compared, and only a differing file is written.
//
// The folder ends as a whole export into an empty one would write it, for
// what the feed shows: a path the feed does not name is not looked at. The
// directory rule is the export's (ExportBundle): not empty needs overwrite.
// Returns the head of the feed when it was read, as the next cursor.
func (s *Service) ExportBundleSince(ctx context.Context, slug, dir string, since int64, overwrite bool) (*ExportDelta, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := exportDirState(dir, overwrite); err != nil {
		return nil, err // worded for the caller, who names the command
	}
	paths, whole, cursor, err := s.changedSince(ctx, b, since)
	if err != nil {
		return nil, fmt.Errorf("export bundle: %w", err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("export bundle: create bundle directory: %w", err)
	}
	// Everything is written and removed through an os.Root, as writeBundle
	// does: a path from the feed cannot direct a write outside dir.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("export bundle: open bundle directory: %w", err)
	}
	defer func() { _ = root.Close() }()

	d := &ExportDelta{Since: since, Cursor: cursor, Changed: len(paths), Whole: whole}
	stored := map[string]bool{}
	if whole {
		rows, err := s.repo.ListConceptContents(ctx, b.Slug)
		if err != nil {
			return nil, fmt.Errorf("export bundle: %w", err)
		}
		for _, r := range rows {
			stored[r.Path] = true
			wrote, err := writeConceptFile(root, r, true)
			if err != nil {
				return nil, fmt.Errorf("export bundle: %w", err)
			}
			if wrote {
				d.Written++
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if stored[p] {
			continue // written above, as it is stored now
		}
		c, err := s.repo.GetConceptOf(ctx, b, p)
		switch {
		case errors.Is(err, store.ErrNotFound):
			if !paths[p] {
				continue // not a concept the feed wrote, or one gone by a row the feed shows too
			}
			removed, err := removeConceptFile(root, p+".md")
			if err != nil {
				return nil, fmt.Errorf("export bundle: %w", err)
			}
			if removed {
				d.Removed++
			}
		case err != nil:
			return nil, fmt.Errorf("export bundle: %w", err)
		default:
			wrote, err := writeConceptFile(root, store.ConceptContent{ID: c.ID, Path: c.Path, Content: c.Content, Rank: c.Rank}, true)
			if err != nil {
				return nil, fmt.Errorf("export bundle: %w", err)
			}
			if wrote {
				d.Written++
			}
		}
	}
	// The index lists the whole bundle — a new concept is a line in it, and
	// so is a changed title: its rows are the listing without the files.
	list, err := s.repo.ListConcepts(ctx, b.Slug, "", true)
	if err != nil {
		return nil, fmt.Errorf("export bundle: %w", err)
	}
	entries := make([]indexEntry, 0, len(list))
	for i := range list {
		c := &list[i]
		entries = append(entries, indexEntry{path: c.Path, title: indexTitle(c.Title, c.Path)})
	}
	wrote, err := writeIndex(root, b, entries, true)
	if err != nil {
		return nil, fmt.Errorf("export bundle: %w", err)
	}
	if wrote {
		d.Written++
	}
	return d, nil
}

// changedSince walks the change feed of the bundle from the cursor to its
// head, a page at a time: the concepts the feed named — each with whether a
// delete of it is among the rows —, whether the feed showed a change of the
// whole bundle, and the head, where the next export starts.
func (s *Service) changedSince(ctx context.Context, b *store.Bundle, since int64) (paths map[string]bool, whole bool, head int64, err error) {
	paths = map[string]bool{}
	tok := systemToken("cli:export")
	for cursor := max(since, 0); ; cursor = head {
		page, err := s.Changes(ctx, tok, &cursor, b.Slug, MaxChangesLimit)
		if err != nil {
			return nil, false, 0, err
		}
		for _, ch := range page.Changes {
			switch {
			case ch.Path == "":
				whole = whole || ch.Kind == "bundle.import" || ch.Kind == "bundle.import_skills"
			case ch.Kind == "concept.delete":
				paths[ch.Path] = true
			default:
				if _, seen := paths[ch.Path]; !seen {
					paths[ch.Path] = false
				}
			}
		}
		head = page.Next
		if !page.HasMore {
			return paths, whole, head, nil
		}
	}
}

// ErrDirNotEmpty is an export's refusal (the CLI: exit 1, rerun with --yes).
var ErrDirNotEmpty = errors.New("capsa: directory is not empty")

// exportDirState is the directory rule of every export: dir is written
// only when it does not exist yet or is empty, unless overwrite is set.
// Its refusal (ErrDirNotEmpty) is worded for the command that reports it.
func exportDirState(dir string, overwrite bool) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%w", err) // the caller names the export
	case len(entries) == 0:
		return nil
	case !overwrite:
		return fmt.Errorf("%w: %s holds %d entries and nothing was written", ErrDirNotEmpty, dir, len(entries))
	}
	return nil
}

// ExportBundle writes the concepts of the bundle as OKF files under dir,
// each exactly as stored, plus a generated root index.md. Reserved files
// (index.md, log.md) are not stored, so the export regenerates index.md and
// writes no log.md. Returns the number of concepts written.
//
// dir is written only when it does not exist yet or is empty — a mass
// write into a directory that holds something else is not capsa's to make
// (rule 4) — unless overwrite is set, and then the files written replace
// those of the same name and nothing else in dir is touched. The files are
// plaintext: treat the directory like the key.
func (s *Service) ExportBundle(ctx context.Context, slug, dir string, overwrite bool) (int, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return 0, err
	}
	if err := exportDirState(dir, overwrite); err != nil {
		return 0, err // worded for the caller, who names the command
	}
	rows, err := s.repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return 0, fmt.Errorf("export bundle: %w", err)
	}
	if err := writeBundle(dir, b, rows); err != nil {
		return 0, fmt.Errorf("export bundle: %w", err)
	}
	return len(rows), nil
}
