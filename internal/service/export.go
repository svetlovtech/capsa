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

// contentAsExported is a concept's file as an export writes it. A task's
// carries its rank as x-capsa-rank — on every task, also one whose rank is
// the default: else a round trip moves it behind its explicitly ranked
// neighbours.
func contentAsExported(r store.ConceptContent) (string, error) {
	if r.Rank == nil {
		return r.Content, nil
	}
	return setFrontmatterKeys(r.Content, map[string]string{okf.RankKey: strconv.FormatInt(*r.Rank, 10)})
}

// writeConceptFile writes a concept's file under root, through the
// directories its path needs. With changedOnly, a file that is already there
// with the same bytes is left alone — its time of modification stays, so a
// folder under git shows no difference (an export with --since). It says
// whether a file was written.
func writeConceptFile(root *os.Root, r store.ConceptContent, changedOnly bool) (bool, error) {
	rel := r.Path + ".md"
	content, err := contentAsExported(r)
	if err != nil {
		return false, fmt.Errorf("export %s: %w", r.Path, err)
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
	root, err := openExportDir(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	e := &deltaExport{root: root, d: &ExportDelta{Since: since, Cursor: cursor, Changed: len(paths), Whole: whole}}
	stored, err := s.exportWhole(ctx, b, e, whole)
	if err != nil {
		return nil, err
	}
	if err := s.exportChanged(ctx, b, e, paths, stored); err != nil {
		return nil, err
	}
	if err := s.exportIndex(ctx, b, e); err != nil {
		return nil, err
	}
	return e.d, nil
}

// openExportDir is the export's directory, made when it is missing and
// opened as a root: every file is written and removed through it, as
// writeBundle does — a path from the feed cannot direct a write outside dir.
func openExportDir(dir string) (*os.Root, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("export bundle: create bundle directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("export bundle: open bundle directory: %w", err)
	}
	return root, nil
}

// deltaExport is an export in step with the change feed: the root its files
// are written and removed through, and the numbers the command prints.
type deltaExport struct {
	root *os.Root
	d    *ExportDelta
}

// write writes a concept's file as it is stored, unless the one there has
// the same bytes, and counts it among the written.
func (e *deltaExport) write(c store.ConceptContent) error {
	wrote, err := writeConceptFile(e.root, c, true)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	if wrote {
		e.d.Written++
	}
	return nil
}

// remove takes a concept's file away and counts it among the removed when
// it was there.
func (e *deltaExport) remove(conceptPath string) error {
	removed, err := removeConceptFile(e.root, conceptPath+".md")
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	if removed {
		e.d.Removed++
	}
	return nil
}

// exportWhole is what a change of the whole bundle (an import) asks: every
// concept compared and written as it is stored now. It answers the paths
// written — the ones the feed names are skipped after it — and nothing to
// skip when the feed showed no such change.
func (s *Service) exportWhole(ctx context.Context, b *store.Bundle, e *deltaExport, whole bool) (map[string]bool, error) {
	stored := map[string]bool{}
	if !whole {
		return stored, nil
	}
	rows, err := s.repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return nil, fmt.Errorf("export bundle: %w", err)
	}
	for _, r := range rows {
		stored[r.Path] = true
		if err := e.write(r); err != nil {
			return nil, err
		}
	}
	return stored, nil
}

// exportChanged brings the files of the concepts the feed named in step with
// the store, in path order. One the whole bundle's comparison wrote is
// skipped: it is as stored now.
func (s *Service) exportChanged(ctx context.Context, b *store.Bundle, e *deltaExport, paths, stored map[string]bool) error {
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if stored[p] {
			continue // written above, as it is stored now
		}
		if err := s.exportOne(ctx, b, e, p, paths[p]); err != nil {
			return err
		}
	}
	return nil
}

// exportOne brings one concept the feed named in step with the store. Gone
// from it: its file is removed when a delete of it is among the feed's rows,
// and left alone otherwise — the path was not a concept the feed wrote, or
// the concept is gone by a row the feed shows too. Stored: it is written as
// it is now.
func (s *Service) exportOne(ctx context.Context, b *store.Bundle, e *deltaExport, conceptPath string, deleted bool) error {
	c, err := s.repo.GetConceptOf(ctx, b, conceptPath)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if !deleted {
			return nil
		}
		return e.remove(conceptPath)
	case err != nil:
		return fmt.Errorf("export bundle: %w", err)
	default:
		return e.write(store.ConceptContent{ID: c.ID, Path: c.Path, Content: c.Content, Rank: c.Rank})
	}
}

// exportIndex makes the bundle's index.md again from the bundle as it is
// now, and leaves it alone when its bytes are the same. The index lists the
// whole bundle — a new concept is a line in it, and so is a changed title:
// its rows are the listing without the files.
func (s *Service) exportIndex(ctx context.Context, b *store.Bundle, e *deltaExport) error {
	list, err := s.repo.ListConcepts(ctx, b.Slug, "", true)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	entries := make([]indexEntry, 0, len(list))
	for i := range list {
		c := &list[i]
		entries = append(entries, indexEntry{path: c.Path, title: indexTitle(c.Title, c.Path)})
	}
	wrote, err := writeIndex(e.root, b, entries, true)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	if wrote {
		e.d.Written++
	}
	return nil
}

// changedSince walks the change feed of the bundle from the cursor to its
// head, a page at a time: the concepts the feed named — each with whether a
// delete of it is among the rows —, whether the feed showed a change of the
// whole bundle, and the head, where the next export starts.
func (s *Service) changedSince(ctx context.Context, b *store.Bundle, since int64) (paths map[string]bool, whole bool, head int64, err error) {
	f := feedChanges{paths: map[string]bool{}}
	tok := systemToken("cli:export")
	for cursor := max(since, 0); ; cursor = head {
		page, err := s.Changes(ctx, tok, &cursor, b.Slug, MaxChangesLimit)
		if err != nil {
			return nil, false, 0, err
		}
		for i := range page.Changes {
			f.note(&page.Changes[i])
		}
		head = page.Next
		if !page.HasMore {
			return f.paths, f.whole, head, nil
		}
	}
}

// feedChanges is what the change feed named since a cursor: each concept's
// path with whether a delete of it is among the rows, and whether the feed
// showed a change of the whole bundle.
type feedChanges struct {
	paths map[string]bool
	whole bool
}

// note records one row of the feed. A row that names no concept is a change
// of the whole bundle when it is an import's; a delete marks its concept
// deleted, whatever else the feed says of it; any other row marks its concept
// changed, once a delete has not marked it.
func (f *feedChanges) note(ch *Change) {
	switch {
	case ch.Path == "":
		f.whole = f.whole || ch.Kind == "bundle.import" || ch.Kind == "bundle.import_skills"
	case ch.Kind == "concept.delete":
		f.paths[ch.Path] = true
	default:
		if _, seen := f.paths[ch.Path]; !seen {
			f.paths[ch.Path] = false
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
