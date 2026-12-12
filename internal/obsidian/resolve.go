package obsidian

import (
	"cmp"
	"path"
	"slices"
	"strings"
)

// Index resolves a wikilink's target over the files of a vault: by name without regard to case, as Obsidian
// resolves. A name that several files share is resolved too, by a tie-break that is always the same — the
// shortest path, then the lexicographically first — and is reported as ambiguous.
type Index struct {
	// full keys a file by its whole path; base by its name alone. A key is lower case, and a Markdown file's
	// is without ".md", so that `[[Note]]` and `[[Note.md]]` are one target.
	full, base map[string][]string
}

// NewIndex answers an index over the vault's files: the notes with ".md" and every other file as it is named.
func NewIndex(paths []string) *Index {
	ix := &Index{full: make(map[string][]string, len(paths)), base: make(map[string][]string, len(paths))}
	for _, p := range paths {
		k := keyOf(p)
		ix.full[k] = append(ix.full[k], p)
		b := keyOf(path.Base(p))
		ix.base[b] = append(ix.base[b], p)
	}
	return ix
}

// Resolve answers the file a wikilink names. A target with a slash is a path from the vault root, or the end
// of one; without, a name anywhere in the vault. ok is false for a file the vault does not hold.
func (ix *Index) Resolve(target string) (p string, ambiguous, ok bool) {
	k := keyOf(strings.TrimSpace(target))
	if k == "" || strings.HasPrefix(k, "/") {
		return "", false, false
	}
	var candidates []string
	if strings.Contains(k, "/") {
		candidates = append(candidates, ix.full[k]...)
		if len(candidates) == 0 {
			for full, ps := range ix.full {
				if strings.HasSuffix(full, "/"+k) {
					candidates = append(candidates, ps...)
				}
			}
		}
	} else {
		candidates = ix.base[k]
	}
	if len(candidates) == 0 {
		return "", false, false
	}
	slices.SortFunc(candidates, func(a, b string) int {
		if c := cmp.Compare(len(a), len(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return candidates[0], len(candidates) > 1, true
}

// keyOf is a target or a path as the index reads it: lower case, a Markdown file's without ".md".
func keyOf(s string) string {
	return strings.TrimSuffix(strings.ToLower(s), ".md")
}
