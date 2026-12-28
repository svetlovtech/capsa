package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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

// writeBundleTo writes the concepts as OKF files under dir and generates the root index.md from the
// bundle metadata: its title, description and manifest as frontmatter, then one link per concept in path order,
// each with the concept's title as its text. It is the inverse of ImportBundle for concept files (stored
// verbatim); index.md and log.md are not stored, so index.md is regenerated — without the prose the
// original may have had — and log.md is not written.
func writeBundleTo(ctx context.Context, dir string, b *store.Bundle, rows []store.ConceptContent, repo store.Store) error {
	root, err := openExportDir(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := walkBundle(ctx, b, rows, &exportWalk{repo: repo, b: b, e: &dirExport{root: root}, seen: map[string]bool{}}); err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	return nil
}

// exportSink is where an export puts a bundle as it walks it: a concept's file as the export writes it, a
// Document's source under files/<sha256> after its file, and index.md from the bundle and its concepts. The
// directory an export writes is one sink, the archive the HTTP API streams another — one walker feeds both.
// An export in step with the feed takes files away too (deltaSink).
type exportSink interface {
	file(c store.ConceptContent) error
	// source writes a Document's source: size bytes of r — read once, a stream, never held whole.
	source(sum string, meta *store.BlobMeta, r io.Reader) error
	index(b *store.Bundle, entries []indexEntry) error
}

// deltaSink is the sink of an export in step with the change feed: besides a file and index.md, a concept's
// file taken away.
type deltaSink interface {
	exportSink
	remove(conceptPath string) error
}

// dirExport is the sink of a whole export: the directory its files are written to, through the root.
type dirExport struct {
	root *os.Root
}

func (d *dirExport) file(c store.ConceptContent) error { //nolint:gocritic // exportSink's signature: one walk feeds every sink alike
	_, err := writeConceptFile(d.root, c, false)
	return err
}

func (d *dirExport) source(sum string, meta *store.BlobMeta, r io.Reader) error {
	_, err := writeSource(d.root, sum, meta.Size, r, false)
	return err
}

func (d *dirExport) index(b *store.Bundle, entries []indexEntry) error {
	_, err := writeIndex(d.root, b, entries, false)
	return err
}

// streamExport is the sink of an export that streams (ExportBundleTo): each file goes to the ExportSink as
// it is walked — compared with nothing, counted nowhere. A concept taken away was named to the sink before
// its first file (ExportHead.Removed), so there is nothing to tell it here.
type streamExport struct {
	sink ExportSink
}

func (e *streamExport) source(sum string, meta *store.BlobMeta, r io.Reader) error {
	if err := e.sink.PutFile(SourceName(sum), meta.Size, r); err != nil {
		return fmt.Errorf("export %s: %w", SourceName(sum), err)
	}
	return nil
}

func (e *streamExport) file(c store.ConceptContent) error { //nolint:gocritic // exportSink's signature: one walk feeds every sink alike
	content, err := contentAsExported(c)
	if err != nil {
		return fmt.Errorf("export %s: %w", c.Path, err)
	}
	if err := e.sink.Put(c.Path+".md", []byte(content)); err != nil {
		return fmt.Errorf("export %s: %w", c.Path, err)
	}
	return nil
}

func (e *streamExport) remove(string) error { return nil }

func (e *streamExport) index(b *store.Bundle, entries []indexEntry) error {
	if err := e.sink.Put("index.md", bundleIndex(b, entries)); err != nil {
		return fmt.Errorf("export index.md: %w", err)
	}
	return nil
}

// walkBundle feeds a whole bundle to an export's walk: each concept's file in the store's order — a
// Document's with its source —, then index.md — its title as each concept's own file states it.
func walkBundle(ctx context.Context, b *store.Bundle, rows []store.ConceptContent, w *exportWalk) error {
	entries := make([]indexEntry, 0, len(rows))
	for _, r := range rows {
		if err := w.concept(ctx, &r); err != nil {
			return err
		}
		entries = append(entries, indexEntry{path: r.Path, title: indexLinkText(r)})
	}
	return w.e.index(b, entries)
}

// ExportSink is where an export that streams puts what it walks. Begin comes once, before the first file, with
// what the export knows of itself; then Put for each file — its name under the bundle's root, / between its
// directories — with the bytes the export writes it with. Put must not keep data past its return. PutFile is
// one entry from a stream, size bytes long: a Document's source, as large as a file — read once as it is
// written, held whole by nobody.
type ExportSink interface {
	Begin(h ExportHead) error
	Put(name string, data []byte) error
	PutFile(name string, size int64, r io.Reader) error
}

// ExportHead is what an export that streams knows before its first file: Since, the cursor it started from
// (0 for a whole export); Cursor, the head of the change feed when it was read, where the next export starts;
// Whole, whether the feed showed a change of the whole bundle, after which every concept is in the export;
// and Removed, the paths of the concepts a delete took away, in path order — none in a whole export.
type ExportHead struct {
	Since   int64    `json:"since"`
	Cursor  int64    `json:"cursor"`
	Whole   bool     `json:"whole"`
	Removed []string `json:"removed"`
}

// ExportBundleTo walks the bundle as an export does and hands every file to sink as it is walked — the
// whole bundle and index.md, or with since what ExportBundleSince would write — under its name and with the
// bytes the export writes it with. Nothing is written to disk: each concept is read once and handed on,
// as an export into a directory reads them one at a time. With since, the feed is read in the base's own log, wherever
// the base lives: what changed before a move is in it under the number it had.
func (s *Service) ExportBundleTo(ctx context.Context, slug string, since *int64, sink ExportSink) error {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return err
	}
	// The base's store, held while the files stream: a slow reader is no reason for the idle pass to close it.
	repo, done, err := s.holdStore(ctx, b)
	if err != nil {
		return err
	}
	defer done()
	if since == nil {
		return s.exportWholeTo(ctx, repo, b, sink)
	}
	w, err := s.exportSince(ctx, repo, b, *since)
	if err != nil {
		return err
	}
	// A collision is refused before the first byte (refuseCollision): the window is walked once into nothing,
	// and only where a path it carries stands under files/<sha256>/ — the files and the sources, no index.
	paths, err := carriedPaths(ctx, repo, b, w)
	if err != nil {
		return err
	}
	if err := refuseCollision(func(d *drySink) error { return s.writeDeltaFiles(ctx, repo, b, d, w) }, paths); err != nil {
		return err
	}
	// Removed is never null in the entry: an archive that removed nothing says so with an empty list.
	head := ExportHead{Since: w.since, Cursor: w.cursor, Whole: w.whole, Removed: []string{}}
	head.Removed = append(head.Removed, slices.Collect(maps.Keys(w.gone))...)
	slices.Sort(head.Removed)
	if err := sink.Begin(head); err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	if err := s.writeDelta(ctx, repo, b, &streamExport{sink: sink}, w); err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	return nil
}

// exportWholeTo streams the whole bundle: the cursor is read before the files, so a change committed while
// they are walked is in the next window, where it is written again with the same bytes. It is the head of the
// base's own log — the one the next export by --since walks.
func (s *Service) exportWholeTo(ctx context.Context, repo store.Store, b *store.Bundle, sink ExportSink) error {
	cursor, err := repo.AuditHead(ctx)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	rows, err := repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	// A collision is refused before the first byte (refuseCollision): the rows are walked once into nothing,
	// and only where one of their paths stands under files/<sha256>/.
	paths := make([]string, 0, len(rows))
	for i := range rows {
		paths = append(paths, rows[i].Path)
	}
	k := &exportWalk{repo: repo, b: b, seen: map[string]bool{}}
	if err := refuseCollision(func(d *drySink) error {
		k.e = d
		for i := range rows {
			if err := k.concept(ctx, &rows[i]); err != nil {
				return err
			}
		}
		return nil
	}, paths); err != nil {
		return err
	}
	if err := sink.Begin(ExportHead{Cursor: cursor, Removed: []string{}}); err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	w := &exportWalk{repo: repo, b: b, e: &streamExport{sink: sink}, seen: map[string]bool{}}
	if err := walkBundle(ctx, b, rows, w); err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	return nil
}

// contentAsExported is a concept's file as an export writes it: a task carries its rank as
// x-capsa-rank — on every task, also one whose rank is the default: else a round trip moves it
// behind its explicitly ranked neighbours.
func contentAsExported(r store.ConceptContent) (string, error) { //nolint:gocritic // hugeParam: a ConceptContent by value, as exportSink takes it
	if r.Rank == nil {
		return r.Content, nil
	}
	return setFrontmatterKeys(r.Content, map[string]string{okf.RankKey: strconv.FormatInt(*r.Rank, 10)})
}

// writeConceptFile writes a concept's file under root, through the directories its path needs.
// With changedOnly, a file that is already there with the same bytes is left alone — its time of
// modification stays, so a folder under git shows no difference. It says whether a file was written.
func writeConceptFile(root *os.Root, r store.ConceptContent, changedOnly bool) (bool, error) { //nolint:gocritic // hugeParam: a ConceptContent by value, as exportSink takes it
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

// holdsFile says whether the file under root is there with exactly these bytes. A read that fails
// for any reason says no: the write that follows reports its own error.
func holdsFile(root *os.Root, rel string, data []byte) bool {
	old, err := root.ReadFile(rel)
	return err == nil && bytes.Equal(old, data)
}

// removeConceptFile takes a deleted concept's file out of the directory, and the directories that the
// removal left empty — as an export into an empty directory would not have made them.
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

// removeEmptyDirs takes away the directories above a removed file that the removal left empty, the
// nearest first. A directory that is not there, or that still holds something, is not capsa's to remove.
func removeEmptyDirs(root *os.Root, rel string) {
	for dir := path.Dir(rel); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		if root.Remove(dir) != nil {
			return
		}
	}
}

// indexEntry is one concept of the generated index.md: where its file is and the text it is linked by.
type indexEntry struct {
	path  string
	title string
}

// bundleIndex is the root index.md of a bundle: its metadata as frontmatter, the manifest's keys last,
// then one link per concept in path order — as the bundle's own index would have it.
func bundleIndex(b *store.Bundle, entries []indexEntry) []byte {
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, c indexEntry) int { return strings.Compare(a.path, c.path) })
	var sb strings.Builder
	manifest := bundleManifest(b).Frontmatter()
	if b.OKFVersion != "" || b.Title != "" || b.Description != "" || manifest != "" {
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
		sb.WriteString(manifest)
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

// writeIndex writes the generated index.md and says whether it did; with changedOnly, an index that
// is already there with the same bytes is left alone.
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

// indexLinkText is what a concept is called in the generated index.md: its frontmatter `title`, else
// the last segment of its path — the same title the concept is stored under. A file that does not parse keeps its name.
func indexLinkText(r store.ConceptContent) string { //nolint:gocritic // hugeParam: a ConceptContent by value, as exportSink takes it
	title := ""
	if c, err := okf.ParseConcept(r.Path, path.Dir(r.Path), []byte(r.Content)); err == nil {
		title = strings.TrimSpace(c.Title)
	}
	return indexTitle(title, r.Path)
}

// indexTitle is what a concept is called in the generated index.md when its title is known — the title
// the concept is stored under, the same text as its file's frontmatter gives. A title that is not
// there is the last segment of the path.
func indexTitle(title, p string) string {
	if title == "" {
		title = path.Base(p)
	}
	return indexBrackets.Replace(title)
}

// ExportDelta is what an export with --since did: the numbers the command prints. Since is the cursor it
// started from and Cursor the head of the change feed when it was read — where the next export starts.
// Changed is how many concepts the feed named, Written how many files were written (index.md among them
// when the bundle's list changed), Removed how many were taken away, and Whole whether the feed showed a
// change of the whole bundle (an import), after which every concept was compared.
type exportDelta struct {
	Since   int64 `json:"since"`
	Cursor  int64 `json:"cursor"`
	Changed int   `json:"changed"`
	Written int   `json:"written"`
	Removed int   `json:"removed"`
	Whole   bool  `json:"whole_bundle"`
}

// FeedHead is the head of the log an export of the base named walks — the cursor a whole export prints, so that the
// next export with --since, which reads that log, starts there: the home's for a base of the home, and the database
// of its own for a base in one. The command reads it before the files are written: a change committed while they
// are is in them and in the next window, where it is written again with the same bytes and left alone.
func (s *Service) FeedHead(ctx context.Context, slug string) (int64, error) {
	st, err := s.storeOfSlug(ctx, slug)
	if err != nil {
		return 0, err
	}
	head, err := st.AuditHead(ctx)
	if err != nil {
		return 0, fmt.Errorf("changes: %w", err)
	}
	return head, nil
}

// ExportBundleSince brings dir — an earlier export of the bundle — in step with the change feed since the
// cursor: every concept the feed changed is written as it is stored now, and a file already there with the
// same bytes is not rewritten. A concept the feed deleted has its file removed, and the directories that
// empties. index.md is made again from the bundle as it is now, and left alone when its bytes are the same.
// The feed naming a change of the whole bundle (an import: its row names no concept) means every concept is
// compared, and only a differing file is written.
//
// The feed is read in the base's own log, wherever the base lives: what changed before a move is in it under
// the number it had, and a cursor held before the move resumes over those rows.
//
// The folder ends as a whole export into an empty one would write it, for what the feed shows: a path the
// feed does not name is not looked at. The directory rule is the export's (ExportBundle): not empty needs
// overwrite. Returns the head of the feed when it was read, as the next cursor.
func (s *Service) ExportBundleSince(ctx context.Context, slug, dir string, since int64, overwrite bool) (*exportDelta, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := exportDirState(dir, overwrite); err != nil {
		return nil, err // worded for the caller, who names the command
	}
	repo, done, err := s.holdStore(ctx, b)
	if err != nil {
		return nil, err
	}
	defer done()
	w, err := s.exportSince(ctx, repo, b, since)
	if err != nil {
		return nil, err
	}
	root, err := openExportDir(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	e := &deltaExport{root: root, d: &exportDelta{Since: w.since, Cursor: w.cursor, Changed: len(w.paths), Whole: w.whole}}
	if err := s.writeDelta(ctx, repo, b, e, w); err != nil {
		return nil, err
	}
	return e.d, nil
}

// exportWindow is what an export in step with the change feed read of it: the cursor it started from,
// the head of the base's log when it was read — where the next export starts —, whether the feed showed a
// change of the whole bundle, the concepts the feed named and those a delete took away.
type exportWindow struct {
	since  int64
	cursor int64
	whole  bool
	paths  map[string]bool
	gone   map[string]bool
	// rows are a whole window's concepts where they were read before its walk (carriedPaths): the walks after
	// — the one into nothing and the export's — write them, and read none again. A walk with none reads them.
	rows []store.ConceptContent
}

// exportSince reads the change feed of the bundle from a cursor to the head of the base's log and names
// the concepts a delete took away: what the two doors of an export in step with the feed walk. Both are read
// before any file is written: a sink that streams names them in the entry that comes first.
func (s *Service) exportSince(ctx context.Context, repo store.Store, b *store.Bundle, since int64) (*exportWindow, error) {
	paths, whole, cursor, err := s.changedSince(ctx, b, since)
	if err != nil {
		return nil, fmt.Errorf("export bundle: %w", err)
	}
	gone, err := s.goneConcepts(ctx, repo, b, paths)
	if err != nil {
		return nil, err
	}
	return &exportWindow{since: since, cursor: cursor, whole: whole, paths: paths, gone: gone}, nil
}

// writeDelta is the walk of an export in step with the feed, over what it read of it (exportWindow): the
// concepts a delete took away are removed — first, so a sink that streams can name them before its first
// file —, every concept is written when the feed showed a change of the whole bundle, then the changed ones
// in path order, then index.md is made again.
func (s *Service) writeDelta(ctx context.Context, repo store.Store, b *store.Bundle, e deltaSink, w *exportWindow) error {
	if err := s.writeDeltaFiles(ctx, repo, b, e, w); err != nil {
		return err
	}
	return s.exportIndex(ctx, repo, b, e)
}

// writeDeltaFiles is writeDelta before index.md: the files and the sources the window carries. It is the
// walk an export into nothing makes (refuseCollision) — an index lists the whole bundle, to write nothing.
func (s *Service) writeDeltaFiles(ctx context.Context, repo store.Store, b *store.Bundle, e deltaSink, w *exportWindow) error {
	for _, p := range slices.Sorted(maps.Keys(w.gone)) {
		if err := e.remove(p); err != nil {
			return err
		}
	}
	k := &exportWalk{repo: repo, b: b, e: e, seen: map[string]bool{}}
	stored, err := s.exportWhole(ctx, repo, b, k, w)
	if err != nil {
		return err
	}
	return s.exportChanged(ctx, repo, b, e, k, w.paths, stored, w.gone)
}

// openExportDir is the export's directory, made when it is missing and opened as a root: every file is
// written and removed through it, so neither a path from the database nor a symbolic link left in the
// directory can direct a write outside dir.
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
	d    *exportDelta
}

// file writes a concept's file as it is stored, unless the one there has
// the same bytes, and counts it among the written.
func (e *deltaExport) file(c store.ConceptContent) error { //nolint:gocritic // exportSink's signature: one walk feeds every sink alike
	wrote, err := writeConceptFile(e.root, c, true)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	if wrote {
		e.d.Written++
	}
	return nil
}

// source carries a Document's source unless the one there has the hash's bytes, and counts it among the
// written when it did.
func (e *deltaExport) source(sum string, meta *store.BlobMeta, r io.Reader) error {
	wrote, err := writeSource(e.root, sum, meta.Size, r, true)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	if wrote {
		e.d.Written++
	}
	return nil
}

// index writes index.md again from the bundle as it is now, unless the one
// there has the same bytes, and counts it among the written.
func (e *deltaExport) index(b *store.Bundle, entries []indexEntry) error {
	wrote, err := writeIndex(e.root, b, entries, true)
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

// exportWhole is what a change of the whole bundle (an import) asks: every concept compared and
// written as it is stored now. It answers the paths written — the ones the feed names are skipped
// after it — and nothing to skip when the feed showed no such change. The concepts are the window's
// where they were read before the walk, and the walk's own read else.
func (s *Service) exportWhole(ctx context.Context, repo store.Listings, b *store.Bundle, k *exportWalk, w *exportWindow) (map[string]bool, error) {
	stored := map[string]bool{}
	if !w.whole {
		return stored, nil
	}
	rows := w.rows
	if rows == nil {
		var err error
		rows, err = repo.ListConceptContents(ctx, b.Slug)
		if err != nil {
			return nil, fmt.Errorf("export bundle: %w", err)
		}
	}
	for _, r := range rows {
		stored[r.Path] = true
		if err := k.concept(ctx, &r); err != nil {
			return nil, err
		}
	}
	return stored, nil
}

// exportChanged brings the files of the concepts the feed named in step with the store, in path order.
// One the whole bundle's comparison wrote is skipped: it is as stored now; one taken away above is too.
func (s *Service) exportChanged(ctx context.Context, repo store.Store, b *store.Bundle, e deltaSink, k *exportWalk, paths, stored, gone map[string]bool) error {
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if stored[p] || gone[p] {
			continue // written or removed above
		}
		if err := s.exportOne(ctx, repo, b, e, k, p, paths[p]); err != nil {
			return err
		}
	}
	return nil
}

// exportOne brings one concept the feed named in step with the store. Gone from it: its file is removed
// when a delete of it is among the feed's rows, and left alone otherwise — the concept is gone by a row the
// feed shows too, or the path was never a concept the feed wrote. Stored: it is written as it is now.
func (s *Service) exportOne(ctx context.Context, repo store.Concepts, b *store.Bundle, e deltaSink, k *exportWalk, conceptPath string, deleted bool) error {
	c, err := repo.GetConceptOf(ctx, b, conceptPath)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if !deleted {
			return nil
		}
		return e.remove(conceptPath)
	case err != nil:
		return fmt.Errorf("export bundle: %w", err)
	default:
		return k.concept(ctx, &store.ConceptContent{ID: c.ID, Path: c.Path, Content: c.Content, Rank: c.Rank})
	}
}

// exportIndex makes the bundle's index.md again from the bundle as it is now, and leaves it alone
// when its bytes are the same. The index lists the whole bundle — a new concept is a line in it, and
// so is a changed title: its rows are the listing without the files.
func (s *Service) exportIndex(ctx context.Context, repo store.Listings, b *store.Bundle, e exportSink) error {
	list, err := repo.ListConcepts(ctx, b.Slug, "", true)
	if err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	entries := make([]indexEntry, 0, len(list))
	for i := range list {
		c := &list[i]
		entries = append(entries, indexEntry{path: c.Path, title: indexTitle(c.Title, c.Path)})
	}
	if err := e.index(b, entries); err != nil {
		return fmt.Errorf("export bundle: %w", err)
	}
	return nil
}

// goneConcepts names the concepts among the feed's that a delete took away and the store holds no more —
// the files an export removes, in path order. They are read before any file is written: a sink that streams
// names them in the entry that comes first. A path the feed named without a delete is not looked at here.
func (s *Service) goneConcepts(ctx context.Context, repo store.Concepts, b *store.Bundle, paths map[string]bool) (map[string]bool, error) {
	gone := map[string]bool{}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if !paths[p] {
			continue
		}
		if _, err := repo.GetConceptOf(ctx, b, p); errors.Is(err, store.ErrNotFound) {
			gone[p] = true
		} else if err != nil {
			return nil, fmt.Errorf("export bundle: %w", err)
		}
	}
	return gone, nil
}

// changedSince walks the change feed of the bundle from the cursor to its head, a page at a time: the
// concepts the feed named — each with whether a delete of it is among the rows —, whether the feed
// showed a change of the whole bundle, and the head of the base's log, where the next export starts.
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

// feedChanges is what the change feed named since a cursor: each concept's path with whether a delete
// of it is among the rows, and whether the feed showed a change of the whole bundle.
type feedChanges struct {
	paths map[string]bool
	whole bool
}

// note records one row of the feed. A row that names no concept is a change of the whole bundle when
// it is an import's; a delete marks its concept deleted, whatever else the feed says of it; any other
// row marks its concept changed, once a delete has not marked it.
func (f *feedChanges) note(ch *Change) {
	switch {
	case ch.Path == "":
		f.whole = f.whole || ch.Kind == store.ActionBundleImport || ch.Kind == store.ActionBundleImportSkills
	case ch.Kind == store.ActionConceptDelete:
		f.paths[ch.Path] = true
	default:
		if _, seen := f.paths[ch.Path]; !seen {
			f.paths[ch.Path] = false
		}
	}
}

// ErrDirNotEmpty is an export's refusal (the CLI: exit 1, rerun with --yes).
var ErrDirNotEmpty = errors.New("capsa: directory is not empty")

// exportDirState is the directory rule of every export: dir is written only when it does not exist yet
// or is empty, unless overwrite is set. Its refusal (ErrDirNotEmpty) is worded for the command that reports it.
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

// ExportBundle writes the concepts of the bundle as OKF files under dir, each exactly as stored, plus a
// generated root index.md. Reserved files (index.md, log.md) are not stored, so the export regenerates
// index.md and writes no log.md. A Document's source is carried under files/<sha256> when the store holds
// it, once a hash; a bundle without a Document writes nothing there. Returns the number of concepts written.
//
// dir is written only when it does not exist yet or is empty, unless overwrite is set, and then the files
// written replace those of the same name and nothing else in dir is touched. The export is a copy of the
// bundle's content: the directory is the operator's to protect (docs/hardening.md).
func (s *Service) ExportBundle(ctx context.Context, slug, dir string, overwrite bool) (int, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return 0, err
	}
	if err := exportDirState(dir, overwrite); err != nil {
		return 0, err // worded for the caller, who names the command
	}
	// The store is asked once, for the listing the files are written from: nothing is held while they are.
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return 0, err
	}
	rows, err := repo.ListConceptContents(ctx, b.Slug)
	if err != nil {
		return 0, fmt.Errorf("export bundle: %w", err)
	}
	if err := writeBundleTo(ctx, dir, b, rows, repo); err != nil {
		return 0, err
	}
	return len(rows), nil
}
