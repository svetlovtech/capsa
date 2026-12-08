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
	// Version, Title and Description come from the frontmatter of the
	// bundle-root index.md, when it has one (§8.1). Version is "" when the
	// bundle declares none.
	Version     string
	Title       string
	Description string
	// Concepts are the concepts of the bundle, in path order.
	Concepts []*Concept
	// Assets are the non-Markdown files, bundle-relative (§3.2 rule 3).
	Assets []string
	// NonConcepts are the .md files that are not concepts: no frontmatter
	// or no `type` (§3.2 rule 2), bundle-relative. A consumer skips them;
	// an importer may wrap them into concepts (okf.WrapDocument).
	NonConcepts []string
	// Skipped lists the symbolic links met under the root, bundle-relative.
	// They are not followed: a link is a way out of the bundle, and a bundle
	// is its files. The root itself may be a link (it is resolved first).
	Skipped []string
	// Excluded counts the files the scan's Exclude patterns left out:
	// concepts, non-concepts and assets alike, and everything under a
	// directory a pattern named. A dot-path was never in the bundle and is
	// not counted, a symbolic link under such a directory is neither listed
	// nor counted.
	Excluded int
	// Reserved are the index.md and log.md files of the tree (§3.1) with
	// their content, in path order. A bundle built in memory (stored
	// concepts) has none.
	Reserved []ReservedFile
	// ByteOrderMark lists the Markdown files that start with a byte order
	// mark: ParseConcept strips it before Content, so only the scan knows.
	ByteOrderMark []string
	// FileErrors are the files a lenient scan (ScanBundleOptions.Lenient)
	// could not read as OKF; a strict scan fails on the first of them.
	FileErrors []FileError
}

// ReservedFile is an index.md or log.md of a bundle, with its content.
type ReservedFile struct {
	Path    string
	Content []byte
}

// FileError is a Markdown file whose frontmatter does not parse: a strict
// scan returns it as the bundle error, a lenient one collects it here, with
// the content, so that a linter can point at the line.
type FileError struct {
	Path    string
	Err     error
	Content []byte
}

// ScanBundleOptions tunes ScanBundleWith.
type ScanBundleOptions struct {
	// Lenient keeps scanning past a file whose frontmatter does not parse:
	// the error is collected in Bundle.FileErrors instead of aborting the
	// scan with it.
	Lenient bool
	// Exclude leaves out what its patterns name, and Bundle.Excluded
	// counts the files. A pattern is read against the bundle-relative
	// path, `/`-separated: one with no slash names a file or a directory
	// by its name at any depth, one with a slash names a path from the
	// root. A directory a pattern names — or one ending with `/` — is left
	// out with everything under it. `*` does not cross `/`; there is no
	// `!` and no `**`. A pattern that cannot be read — one of those, an
	// absolute one, one that climbs, an empty one, one path.Match cannot
	// parse — fails the scan, and the error names it.
	Exclude []string
}

// ScanBundle reads the bundle under root: dot-paths are not part of it,
// index.md and log.md are reserved, a .md file without a `type` is skipped,
// every other .md file is a concept, every other file is an asset. Symbolic
// links are skipped and listed; every read goes through an os.Root, so a link
// swapped in under the walk cannot lead outside the bundle either.
func ScanBundle(root string) (*Bundle, error) {
	return ScanBundleWith(root, ScanBundleOptions{})
}

// ScanBundleWith is ScanBundle with options: a lenient scan does not stop at
// a file it cannot read as OKF; a pattern of Exclude fails the scan when it
// cannot be read, before the root is opened.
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

// bundleScanner is one walk through a bundle: the root, the os.Root every
// read goes through, the options, the patterns of the Exclude, and what has
// been read so far.
type bundleScanner struct {
	root string
	rt   *os.Root
	opts ScanBundleOptions
	excl *excludes
	b    *Bundle
}

// walk is one step of the walk: a dot-path is left out, a directory is
// descended, a file that is not Markdown is an asset, and a symlink is
// skipped and listed. What a pattern names is left out and counted. A
// directory a pattern named is walked to count the files under it, and read
// by none.
func (s *bundleScanner) walk(p string, d fs.DirEntry, err error) error {
	rel, rerr := filepath.Rel(s.root, p)
	if rerr != nil {
		return fmt.Errorf("okf: relative path of %s: %w", p, rerr)
	}
	rel = filepath.ToSlash(rel)
	if s.excl.inside(rel) {
		// Under a directory a pattern named: the files are counted, never
		// read, and a directory that cannot be listed ends its count there —
		// it is out of the bundle, not a file capsa cannot read.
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
	// A dot-path is not part of the bundle (§3.1) — but the root itself
	// is the bundle however it was named: ".", or a directory of a
	// dot-name the caller chose.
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

// markdown reads one Markdown file, rel its bundle-relative path: a reserved
// one is kept with its content (the root index carries the bundle's
// metadata, §8.1); any other is a concept, or is skipped as a file without a
// `type`; a file that does not read as OKF ends the scan, or is collected as
// a file error when the scan is lenient.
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

// readRootIndex reads the optional bundle metadata (§8.1).
func (b *Bundle) readRootIndex(raw []byte) {
	front, _, ok := SplitFrontmatter(strings.TrimPrefix(string(raw), "\ufeff"))
	if !ok {
		return
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(front.Text()), &fm); err != nil {
		return
	}
	b.Version = str(fm["okf_version"])
	b.Title = str(fm["title"])
	b.Description = str(fm["description"])
}

// Edge kinds of the bundle graph.
const (
	EdgeLink         = "link"
	EdgeSource       = "source"
	EdgeResource     = "resource"
	EdgeSupersededBy = "superseded_by"
	// EdgeDependsOn goes from a task to the task it waits for (the
	// DependsOnKey extension key, §6.4: a path field that resolves to a
	// concept is an edge).
	EdgeDependsOn = "depends_on"
	// EdgeBlocks is its reverse: from the dependency to the task it holds
	// up. It is computed here and never written to a file.
	EdgeBlocks = "blocks"
)

// Edge is a directed edge of the bundle graph (§6.4): a link from a concept
// to a concept, or a path field that resolves to a concept. Both ends are
// concept ids.
type Edge struct {
	From string
	To   string
	Kind string
}

// Edges lists the bundle graph. A broken link is not an edge: its target is
// not a concept of the bundle (§6.1), and neither is a link to an asset. The
// `blocks` edges are derived here from the `depends_on` ones and never stored
// in a file: the frontmatter of a task names what it waits for once.
func (b *Bundle) Edges() []Edge {
	l := &edgeList{ids: make(map[string]bool, len(b.Concepts)), seen: map[Edge]bool{}}
	for _, c := range b.Concepts {
		l.ids[c.ID] = true
	}
	for _, c := range b.Concepts {
		l.of(c)
	}
	return l.out
}

// edgeList collects the edges of one bundle.
type edgeList struct {
	// ids are the concepts of the bundle.
	ids  map[string]bool
	seen map[Edge]bool
	out  []Edge
}

// add appends an edge unless its target is not a concept of the bundle (a
// broken link is not an edge, §6.1) or the edge is there already.
func (l *edgeList) add(from, to, kind string) {
	e := Edge{From: from, To: to, Kind: kind}
	if l.ids[to] && !l.seen[e] {
		l.seen[e] = true
		l.out = append(l.out, e)
	}
}

// resolved adds the edge of a link target or a path field of concept c, when
// it resolves to a path inside the bundle.
func (l *edgeList) resolved(c *Concept, target, kind string) {
	p, ok := ResolvePath(c.Dir, target)
	if !ok {
		return
	}
	l.add(c.ID, strings.TrimSuffix(p, ".md"), kind)
}

// of adds the edges that leave concept c: its links, its superseded_by, its
// resource, its sources' resources and its dependencies.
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
	// A dependency is already a concept id (DependsOn normalizes it), so
	// it needs no resolution — only the check that it is in the bundle,
	// which add makes on the target of an edge: here that is the task
	// itself for the reverse edge, so the dependency is checked first.
	for _, dep := range c.DependsOn() {
		if !l.ids[dep] {
			continue
		}
		l.add(c.ID, dep, EdgeDependsOn)
		l.add(dep, c.ID, EdgeBlocks)
	}
}
