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
// a file it cannot read as OKF.
func ScanBundleWith(root string, opts ScanBundleOptions) (*Bundle, error) {
	root = filepath.Clean(root)
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical // the root may itself be a link: it is the bundle the caller named
	}
	rt, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("okf: open bundle root: %w", err)
	}
	defer func() { _ = rt.Close() }()
	b := &Bundle{Root: root}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// A dot-path is not part of the bundle (§3.1) — but the root itself
		// is the bundle however it was named: ".", or a directory of a
		// dot-name the caller chose.
		if p != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return fmt.Errorf("okf: relative path of %s: %w", p, rerr)
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&fs.ModeSymlink != 0 {
			b.Skipped = append(b.Skipped, rel)
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			b.Assets = append(b.Assets, rel)
			return nil
		}
		raw, rerr := rt.ReadFile(rel)
		if rerr != nil {
			return fmt.Errorf("okf: read %s: %w", rel, rerr)
		}
		if bytes.HasPrefix(raw, []byte("\ufeff")) {
			b.ByteOrderMark = append(b.ByteOrderMark, rel)
		}
		if reserved[strings.ToLower(d.Name())] {
			b.Reserved = append(b.Reserved, ReservedFile{Path: rel, Content: raw})
			if rel == "index.md" {
				b.readRootIndex(raw)
			}
			return nil
		}
		c, perr := ParseConcept(ConceptID(rel), path.Dir(rel), raw)
		if errors.Is(perr, ErrNotConcept) {
			b.NonConcepts = append(b.NonConcepts, rel)
			return nil
		}
		if perr != nil {
			err := fmt.Errorf("okf: bundle file %s: %w", rel, perr)
			if opts.Lenient {
				b.FileErrors = append(b.FileErrors, FileError{Path: rel, Err: err, Content: raw})
				return nil
			}
			return err
		}
		b.Concepts = append(b.Concepts, c)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("okf: scan bundle: %w", err)
	}
	return b, nil
}

// readRootIndex reads the optional bundle metadata (§8.1).
func (b *Bundle) readRootIndex(raw []byte) {
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		return
	}
	rest := text[len("---\n"):]
	end, _ := closingDelimiter(rest)
	if end < 0 {
		return
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(rest[:end]), &fm); err != nil {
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
	ids := make(map[string]bool, len(b.Concepts))
	for _, c := range b.Concepts {
		ids[c.ID] = true
	}
	var out []Edge
	seen := map[Edge]bool{}
	add := func(from, to, kind string) {
		e := Edge{From: from, To: to, Kind: kind}
		if ids[to] && !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	for _, c := range b.Concepts {
		resolve := func(target, kind string) {
			p, ok := ResolvePath(c.Dir, target)
			if !ok {
				return
			}
			add(c.ID, strings.TrimSuffix(p, ".md"), kind)
		}
		for _, l := range c.Links {
			resolve(l, EdgeLink)
		}
		if c.SupersededBy != "" {
			resolve(c.SupersededBy, EdgeSupersededBy)
		}
		if r := str(c.Frontmatter["resource"]); r != "" {
			resolve(r, EdgeResource)
		}
		for _, s := range c.Sources {
			resolve(s.Resource, EdgeSource)
		}
		// A dependency is already a concept id (DependsOn normalizes it), so
		// it needs no resolution — only the check that it is in the bundle,
		// which add makes on the target of an edge: here that is the task
		// itself for the reverse edge, so the dependency is checked first.
		for _, dep := range c.DependsOn() {
			if !ids[dep] {
				continue
			}
			add(c.ID, dep, EdgeDependsOn)
			add(dep, c.ID, EdgeBlocks)
		}
	}
	return out
}
