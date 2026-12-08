package okf

// How a scan leaves files out: the Exclude patterns of ScanBundleOptions.

import (
	"fmt"
	"path"
	"strings"
)

// excludes is the Exclude patterns of one scan, read once before the walk.
type excludes struct {
	pats []excludePattern
	// under is the bundle-relative path of the directory a pattern named
	// that the walk is inside, or "" outside one. The walk is in path
	// order, so a path that has it for a prefix is inside it, and the first
	// path past it is out.
	under string
}

// excludePattern is one pattern as it was written: anchored is one with a
// slash in it, read against the whole path from the root — the others
// against a name at any depth; dir is one ending with a slash, which names
// a directory alone.
type excludePattern struct {
	pattern  string
	anchored bool
	dir      bool
}

// newExcludes reads the patterns of a scan. A pattern is not content: one
// that cannot be read fails the scan, and the error names it.
func newExcludes(pats []string) (*excludes, error) {
	if len(pats) == 0 {
		return nil, nil
	}
	e := &excludes{pats: make([]excludePattern, 0, len(pats))}
	for _, pat := range pats {
		p, err := readExclude(pat)
		if err != nil {
			return nil, err
		}
		e.pats = append(e.pats, p)
	}
	return e, nil
}

// readExclude reads one pattern.
func readExclude(pat string) (excludePattern, error) {
	if err := refuseExclude(pat); err != nil {
		return excludePattern{}, err
	}
	target := strings.TrimSuffix(pat, "/")
	if _, err := path.Match(target, ""); err != nil {
		return excludePattern{}, fmt.Errorf("okf: exclude pattern %q: %w", pat, err)
	}
	return excludePattern{pattern: pat, anchored: strings.Contains(target, "/"), dir: pat != target}, nil
}

// refuseExclude names what a pattern may not be. `!` and `**` are not read
// here — nothing is included back, and `*` does not cross `/` — and a
// pattern is read from the bundle root: never absolute, never empty, and
// never through `.` or `..`, which no path under the root spells.
func refuseExclude(pat string) error {
	refused := func(why string) error { return fmt.Errorf("okf: exclude pattern %q: %s", pat, why) }
	switch {
	case pat == "":
		return refused("it is empty")
	case strings.HasPrefix(pat, "/"):
		return refused("it is absolute: a pattern is read against the bundle root")
	case strings.Contains(pat, "!"):
		return refused(`there is no "!": nothing is included back`)
	case strings.Contains(pat, "**"):
		return refused(`there is no "**": * does not cross "/"`)
	}
	for seg := range strings.SplitSeq(strings.TrimSuffix(pat, "/"), "/") {
		switch seg {
		case "":
			return refused("it has an empty segment")
		case ".", "..":
			return refused(`it is read from the bundle root: no "./" and no "../"`)
		}
	}
	return nil
}

// match says whether the pattern names rel, a bundle-relative path — of a
// directory when isDir. The pattern was read once, so Match cannot fail.
func (p excludePattern) match(rel string, isDir bool) bool {
	if p.dir && !isDir {
		return false
	}
	target := strings.TrimSuffix(p.pattern, "/")
	if !p.anchored {
		rel = path.Base(rel)
	}
	ok, _ := path.Match(target, rel)
	return ok
}

// names says whether a pattern names rel. A directory a pattern names is
// left out with everything under it, which the walk counts from there.
func (e *excludes) names(rel string, isDir bool) bool {
	if e == nil {
		return false
	}
	for _, p := range e.pats {
		if p.match(rel, isDir) {
			return true
		}
	}
	return false
}

// inside says whether the walk is under the directory a pattern named —
// at it or below it.
func (e *excludes) inside(rel string) bool {
	return e != nil && e.under != "" && (rel == e.under || strings.HasPrefix(rel, e.under+"/"))
}
