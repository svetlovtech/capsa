package okf

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Bundle is a scanned OKF bundle directory.
type Bundle struct {
	// Root is the bundle root directory as scanned.
	Root string
	// Version, Title and Description come from the frontmatter of the bundle-root index.md, when it has
	// one (§8.1). Version is "" when the bundle declares none.
	Version     string
	Title       string
	Description string
	// Concepts are the concepts of the bundle, in path order.
	Concepts []*Concept
	// Assets are the non-Markdown files, bundle-relative (§3.2 rule 3).
	Assets []string
	// NonConcepts are the .md files that are not concepts: no frontmatter or no `type` (§3.2 rule 2). A
	// consumer skips them; an importer may wrap them into concepts (okf.WrapDocument).
	NonConcepts []string
	// Skipped lists the symbolic links met under the root. They are not followed: a link is a way out of
	// the bundle, and a bundle is its files. The root itself may be a link (it is resolved first).
	Skipped []string
	// Excluded counts the files the scan's Exclude patterns left out, and everything under a directory a
	// pattern named. A dot-path is not counted; a symbolic link under such a directory is neither listed nor counted.
	Excluded int
	// Reserved are the index.md and log.md files of the tree (§3.1) with their content; a bundle built in memory has none.
	Reserved []ReservedFile
	// ByteOrderMark lists the Markdown files that start with a byte order mark: ParseConcept strips it before Content, so only the scan knows.
	ByteOrderMark []string
	// FileErrors are the files a lenient scan (ScanBundleOptions.Lenient) could not read as OKF; a strict scan fails on the first.
	FileErrors []FileError
	// Manifest is what the root index.md says of the bundle under capsa's keys, as an import keeps it; a bundle built in memory has the zero value.
	Manifest Manifest
}

// ReservedFile is an index.md or log.md of a bundle, with its content.
type ReservedFile struct {
	Path    string
	Content []byte
}

// FileError is a Markdown file whose frontmatter does not parse: a strict scan returns it as the
// bundle error, a lenient one collects it here, with the content, so that a linter can point at the line.
type FileError struct {
	Path    string
	Err     error
	Content []byte
}

// ScanBundleOptions tunes ScanBundleWith.
type ScanBundleOptions struct {
	// Lenient keeps scanning past a file whose frontmatter does not parse: the error is collected in Bundle.FileErrors.
	Lenient bool
	// Exclude leaves out what its patterns name, and Bundle.Excluded counts the files. A pattern is read
	// against the bundle-relative path, `/`-separated: one with no slash names a file or a directory by its
	// name at any depth, one with a slash a path from the root; a directory a pattern names, or one ending
	// with `/`, is left out with everything under it. `*` does not cross `/`; there is no `!` and no `**`.
	Exclude []string
}

// ScanBundle reads the bundle under root: dot-paths are not part of it, index.md and log.md are reserved, a .md file
// without a `type` is skipped, every other .md file is a concept and every other file an asset. Symbolic links are
// skipped and listed. Every read goes through an os.Root, so a link swapped in under the walk cannot lead outside it.
func ScanBundle(root string) (*Bundle, error) {
	return ScanBundleWith(root, ScanBundleOptions{})
}

// ScanBundleWith is ScanBundle with options; a pattern of Exclude that cannot be read fails the scan before the root is opened.
func ScanBundleWith(root string, opts ScanBundleOptions) (*Bundle, error) {
	excl, err := newExcludes(opts.Exclude)
	if err != nil {
		return nil, fmt.Errorf("okf: scan bundle: %w", err)
	}
	root = filepath.Clean(root)
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical // the root may itself be a link: it is the bundle the caller named
	}
	rt, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("okf: open bundle root: %w", err)
	}
	defer func() { _ = rt.Close() }()
	s := &bundleScanner{root: root, rt: rt, opts: opts, excl: excl, b: &Bundle{Root: root}}
	if err := filepath.WalkDir(root, s.walk); err != nil {
		return nil, fmt.Errorf("okf: scan bundle: %w", err)
	}
	return s.b, nil
}

// bundleScanner is one walk through a bundle; every read goes through rt.
type bundleScanner struct {
	root string
	rt   *os.Root
	opts ScanBundleOptions
	excl *excludes
	b    *Bundle
}

// walk is one step of the walk. A directory a pattern named is walked to count the files under it, and read by none.
func (s *bundleScanner) walk(p string, d fs.DirEntry, err error) error {
	rel, rerr := filepath.Rel(s.root, p)
	if rerr != nil {
		return fmt.Errorf("okf: relative path of %s: %w", p, rerr)
	}
	rel = filepath.ToSlash(rel)
	if s.excl.inside(rel) {
		// Under a directory a pattern named the files are counted, never read, and a directory that cannot be
		// listed ends its count there: it is out of the bundle, not a file capsa cannot read.
		if err != nil {
			return fs.SkipDir
		}
		switch {
		case strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir(), d.Type()&fs.ModeSymlink != 0:
			return nil
		}
		s.b.Excluded++
		return nil
	}
	if err != nil {
		return err
	}
	// A dot-path is not part of the bundle (§3.1), but the root itself is the bundle however it was named.
	if p != s.root && strings.HasPrefix(d.Name(), ".") {
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if d.IsDir() {
		if s.excl.names(rel, true) {
			s.excl.under = rel
		}
		return nil
	}
	if d.Type()&fs.ModeSymlink != 0 {
		s.b.Skipped = append(s.b.Skipped, rel)
		return nil
	}
	if s.excl.names(rel, false) {
		s.b.Excluded++
		return nil
	}
	if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
		s.b.Assets = append(s.b.Assets, rel)
		return nil
	}
	return s.markdown(rel, d.Name())
}

// markdown reads one Markdown file, rel its bundle-relative path: a reserved one is kept with its content
// (the root index carries the bundle's metadata, §8.1), any other is a concept or is skipped as a file
// without a `type`. A file that does not read as OKF ends the scan, or is collected as a file error when the scan is lenient.
func (s *bundleScanner) markdown(rel, name string) error {
	raw, rerr := s.rt.ReadFile(rel)
	if rerr != nil {
		return fmt.Errorf("okf: read %s: %w", rel, rerr)
	}
	if bytes.HasPrefix(raw, []byte("\ufeff")) {
		s.b.ByteOrderMark = append(s.b.ByteOrderMark, rel)
	}
	if reserved[strings.ToLower(name)] {
		s.b.Reserved = append(s.b.Reserved, ReservedFile{Path: rel, Content: raw})
		if rel == indexFile {
			s.b.readRootIndex(raw)
		}
		return nil
	}
	c, perr := ParseConcept(ConceptID(rel), path.Dir(rel), raw)
	if errors.Is(perr, ErrNotConcept) {
		s.b.NonConcepts = append(s.b.NonConcepts, rel)
		return nil
	}
	if perr != nil {
		err := fmt.Errorf("okf: bundle file %s: %w", rel, perr)
		if s.opts.Lenient {
			s.b.FileErrors = append(s.b.FileErrors, FileError{Path: rel, Err: err, Content: raw})
			return nil
		}
		return err
	}
	s.b.Concepts = append(s.b.Concepts, c)
	return nil
}

func (b *Bundle) readRootIndex(raw []byte) {
	fm, err := indexFrontmatter(raw)
	if err != nil {
		return
	}
	b.Version = str(fm["okf_version"])
	b.Title = str(fm["title"])
	b.Description = str(fm["description"])
	// A key of the wrong shape leaves the bundle no mapping: an import stores none then.
	m, problems := manifestOf(fm)
	for _, p := range problems {
		if !p.Unknown {
			return
		}
	}
	b.Manifest = m
}

// indexFrontmatter decodes the frontmatter of a bundle root's index.md, every key as parsed. A file without
// frontmatter has none; the error is a block that does not parse as a mapping.
func indexFrontmatter(raw []byte) (map[string]any, error) {
	front, _, ok := SplitFrontmatter(strings.TrimPrefix(string(raw), "\ufeff"))
	if !ok {
		return nil, nil
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(front.Text()), &fm); err != nil {
		return nil, fmt.Errorf("okf: index.md: frontmatter: %w", err)
	}
	return fm, nil
}

// Edge kinds of the bundle graph.
const (
	EdgeLink         = "link"
	EdgeSource       = "source"
	EdgeResource     = "resource"
	EdgeSupersededBy = "superseded_by"
	// EdgeDependsOn goes from a task to the task it waits for (the DependsOnKey extension key, §6.4).
	EdgeDependsOn = "depends_on"
	// EdgeBlocks is its reverse, from the dependency to the task it holds up; it is computed and never written to a file.
	EdgeBlocks = "blocks"
	// EdgeHasNote goes from an entry of a task's journal to the task it names (the TaskKey extension key) — the
	// way a file writes it. The store's edge HAS_NOTE goes the other way, from the task to the entry.
	EdgeHasNote = "has_note"
)

// Edge is a directed edge of the bundle graph (§6.4): a link from a concept to a concept, a path field that resolves to one, or a field the manifest maps (ManifestLinksKey).
type Edge struct {
	From string
	To   string
	Kind string
}

// Edges lists the bundle graph. A broken link is not an edge: its target is not a concept of the bundle
// (§6.1), and neither is a link to an asset, and neither is a mapped field's value that is not. The `blocks`
// edges are derived here from the `depends_on` ones and never stored in a file: the frontmatter of a task
// names what it waits for once. An entry's `has_note` edge is made to a Task of the bundle alone.
func (b *Bundle) Edges() []Edge {
	l := &edgeList{ids: make(map[string]bool, len(b.Concepts)), types: make(map[string]string, len(b.Concepts)),
		seen: map[Edge]bool{}, links: b.Manifest.Links}
	for _, c := range b.Concepts {
		l.ids[c.ID] = true
		l.types[c.ID] = c.Type
	}
	for _, c := range b.Concepts {
		l.of(c)
	}
	return l.out
}

type edgeList struct {
	ids map[string]bool
	// types is each concept's type, by id.
	types map[string]string
	// links is the manifest's mapping of a frontmatter field to the kind of the edge it makes.
	links map[string]string
	seen  map[Edge]bool
	out   []Edge
}

// add appends an edge unless its target is not a concept of the bundle (a broken link is not an edge, §6.1) or the edge is there already.
func (l *edgeList) add(from, to, kind string) {
	e := Edge{From: from, To: to, Kind: kind}
	if l.ids[to] && !l.seen[e] {
		l.seen[e] = true
		l.out = append(l.out, e)
	}
}

func (l *edgeList) resolved(c *Concept, target, kind string) {
	p, ok := ResolvePath(c.Dir, target)
	if !ok {
		return
	}
	l.add(c.ID, strings.TrimSuffix(p, ".md"), kind)
}

// of adds the edges that leave concept c.
func (l *edgeList) of(c *Concept) {
	for _, t := range c.Links {
		l.resolved(c, t, EdgeLink)
	}
	if c.SupersededBy != "" {
		l.resolved(c, c.SupersededBy, EdgeSupersededBy)
	}
	if r := str(c.Frontmatter["resource"]); r != "" {
		l.resolved(c, r, EdgeResource)
	}
	for _, s := range c.Sources {
		l.resolved(c, s.Resource, EdgeSource)
	}
	for _, m := range c.mappedLinks(l.links) {
		l.add(c.ID, strings.TrimSuffix(m.path, ".md"), m.kind)
	}
	// A dependency is already a concept id (DependsOn normalizes it), so it needs no resolution, only the
	// check that it is in the bundle. add makes that check on the target of an edge, which for the reverse
	// edge is the task itself: so the dependency is checked first.
	for _, dep := range c.DependsOn() {
		if !l.ids[dep] {
			continue
		}
		l.add(c.ID, dep, EdgeDependsOn)
		l.add(dep, c.ID, EdgeBlocks)
	}
	// An entry of a journal points at its task: a Task of the bundle alone.
	if task, ok := c.EntryTask(); ok && l.types[task] == TaskType {
		l.add(c.ID, task, EdgeHasNote)
	}
}
