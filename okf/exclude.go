package okf

import (
	"fmt"
	"path"
	"strings"
)

// excludes is the Exclude patterns of one scan, read once before the walk.
type excludes struct {
	pats []excludePattern
	// under is the directory a pattern named. The walk is in path order, so a path that has it for a prefix is inside.
	under string
}

// excludePattern is one pattern as written: anchored is read against the whole path from the root, the others against a name at any depth; dir names a directory alone.
type excludePattern struct {
	pattern  string
	anchored bool
	dir      bool
}

// newExcludes reads the patterns of a scan. A pattern is not content: one that cannot be read fails the scan.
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

// match says whether the pattern names rel. The pattern was read once, so Match cannot fail.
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

func (e *excludes) inside(rel string) bool {
	return e != nil && e.under != "" && (rel == e.under || strings.HasPrefix(rel, e.under+"/"))
}
