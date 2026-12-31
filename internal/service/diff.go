package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// memory_diff's answer: the difference of two versions of a concept by the heading tree — one read
// where a client would read both versions whole. The content that crosses is the text of the sections
// that differ, alone; the rest is identifiers.

// The three changes a section stands between two versions.
const (
	DiffAdded   = "added"
	DiffRemoved = "removed"
	DiffChanged = "changed"
)

// SectionDiff is one section's difference: the heading — a chain by level, "Parent > Child", a top
// heading alone — the text before the first heading under an empty heading; the change; and the section's
// text as it stood in the version it is read from, up to the next heading of any level, as memory_get
// with section answers it. An added section has To alone, a removed one From alone, a changed one both; an empty text
// leaves its key out. Two versions whose sections all stand equal answer an empty list: the frontmatter is
// not a section and is not compared.
type SectionDiff struct {
	Heading string  `json:"heading"`
	Change  string  `json:"change"`
	From    *string `json:"from,omitempty"`
	To      *string `json:"to,omitempty"`
}

// VersionDiff is the difference of two versions: the versions, resolved, and the sections that differ in
// the order of the tree — a changed or removed section where the earlier version had it, an added one
// where the later version has it, before the kept section it precedes.
type VersionDiff struct {
	FromVersion int           `json:"from_version"`
	ToVersion   int           `json:"to_version"`
	Sections    []SectionDiff `json:"sections"`
}

// diffVersionsMax is the versions a refusal names when a version is not kept.
const diffVersionsMax = 50

// DiffVersions is the difference between version from and version to of a concept, by the heading tree.
// to 0 is the latest; from 0 is the version before to — for a first version, nothing: every section is
// added. A section is placed by its chain of headings: a heading under another that was renamed is
// removed and added with it. A Task is answered as any concept. A version that is not kept — never
// written, or taken by the retention — is not found, and NoVersionsError names the versions that are; so
// is a concept that is not there for this token. from stands before to: the door refuses the other order.
func (s *Service) DiffVersions(ctx context.Context, tok *store.Token, slug, conceptPath string, from, to int) (*VersionDiff, error) {
	_, repo, c, err := s.browserConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	if to <= 0 {
		to = c.Version
	}
	if from <= 0 || from >= to {
		from = to - 1 // the version before to; a first version is compared with nothing
	}
	after, err := diffContent(ctx, repo, c, to)
	if err != nil {
		return nil, err
	}
	before := ""
	if from >= 1 {
		if before, err = diffContent(ctx, repo, c, from); err != nil {
			return nil, err
		}
	}
	sections, err := diffSections(before, after)
	if err != nil {
		return nil, err
	}
	return &VersionDiff{FromVersion: from, ToVersion: to, Sections: sections}, nil
}

// NoVersionsError says a concept has no version Asked, and names the versions it keeps, newest first;
// Newest is the latest. It carries identifiers alone, so it may go where an error goes.
type NoVersionsError struct {
	Asked   int
	Newest  int
	Version []int
}

func (e *NoVersionsError) Error() string {
	return fmt.Sprintf("%v: %d, the latest is %d", errNoVersion, e.Asked, e.Newest)
}

func (e *NoVersionsError) Unwrap() error { return store.ErrNotFound }

// Kept lists the versions the concept keeps, newest first.
func (e *NoVersionsError) Kept() []int { return e.Version }

// diffContent is the file of version n; a version that is not kept answers the versions that are.
func diffContent(ctx context.Context, repo store.Store, c *store.Concept, n int) (string, error) {
	if n < 1 {
		return "", keptVersions(ctx, repo, c, n)
	}
	v, err := repo.GetVersion(ctx, c.ID, n)
	if errors.Is(err, store.ErrNotFound) {
		return "", keptVersions(ctx, repo, c, n)
	}
	if err != nil {
		return "", wrap("get version", err)
	}
	return v.Content, nil
}

// keptVersions is the refusal for a version that is not kept, naming the versions that are.
func keptVersions(ctx context.Context, repo store.Store, c *store.Concept, asked int) *NoVersionsError {
	e := &NoVersionsError{Asked: asked, Newest: c.Version}
	page, err := repo.ListVersionsPage(ctx, c.ID, 0, diffVersionsMax)
	if err != nil {
		return e
	}
	for _, v := range page {
		e.Version = append(e.Version, v.Version)
	}
	return e
}

// diffNode is one section of a file as the tree reads it: its heading — the chain of the headings above
// it by level, "Parent > Child" — its own text up to the next heading of any level, and the sections
// under it. The root is the file: its text is the text before the first heading, and the sections hang
// under it or under a heading of a higher level.
type diffNode struct {
	heading  string
	text     string
	level    int
	children []*diffNode
}

// diffTree is a file's sections as a tree. A file that carries no frontmatter is invalid, as a section
// read finds it.
func diffTree(content string) (*diffNode, error) {
	o, body, err := bodyOutline(content)
	if err != nil {
		return nil, err
	}
	root := &diffNode{}
	stack := []*diffNode{root}
	for i := range o.Len() {
		sec := o.At(i)
		if sec.Level == 0 {
			root.text = textUnderHeading(o, body, i)
			continue
		}
		node := &diffNode{text: textUnderHeading(o, body, i), level: sec.Level}
		for len(stack) > 1 && stack[len(stack)-1].level >= sec.Level {
			stack = stack[:len(stack)-1]
		}
		parent := stack[len(stack)-1]
		node.heading = sec.Title
		if parent.heading != "" {
			node.heading = parent.heading + " > " + sec.Title
		}
		parent.children = append(parent.children, node)
		stack = append(stack, node)
	}
	return root, nil
}

// diffSections is the difference of two files by their heading trees — an empty earlier file is no file, the
// nothing a first version was written over: the sections of equal heading —
// the whole chain — are compared by their own text, and the rest are added or removed. A changed or a
// removed section stands where the earlier version had it; an added one where the later version has it,
// before the kept section it precedes. Under a renamed heading every section is added or removed, as its
// chain changed with it.
func diffSections(before, after string) ([]SectionDiff, error) {
	var err error
	a := &diffNode{} // nothing stands before a first version: every section is added
	if before != "" {
		if a, err = diffTree(before); err != nil {
			return nil, err
		}
	}
	b, err := diffTree(after)
	if err != nil {
		return nil, err
	}
	out := []SectionDiff{}
	if a.text != b.text {
		out = append(out, SectionDiff{Heading: "", Change: DiffChanged, From: textAt(a.text), To: textAt(b.text)})
	}
	diffChildren(a, b, &out)
	return out, nil
}

// diffChildren compares the sections under two matched nodes by heading among siblings: a section kept
// in both is compared by its own text and its sections are walked next; one that stands in the earlier
// version alone is removed, in the later alone is added — each with the sections under it, it first.
// Added sections stand before the kept one they precede in the later version.
func diffChildren(a, b *diffNode, out *[]SectionDiff) {
	used := make([]bool, len(b.children))
	later := make(map[string][]int, len(b.children))
	for j, n := range b.children {
		later[n.heading] = append(later[n.heading], j)
	}
	for _, old := range a.children {
		j := -1
		for _, k := range later[old.heading] {
			if !used[k] {
				j = k
				break
			}
		}
		if j < 0 {
			removed(old, out)
			continue
		}
		for k := range j {
			n := b.children[k]
			if !used[k] && !slices.ContainsFunc(a.children, func(o *diffNode) bool { return o.heading == n.heading }) {
				added(n, out)
				used[k] = true
			}
		}
		used[j] = true
		if cur := b.children[j]; old.text != cur.text {
			*out = append(*out, SectionDiff{Heading: old.heading, Change: DiffChanged, From: textAt(old.text), To: textAt(cur.text)})
		}
		diffChildren(old, b.children[j], out)
	}
	for k, n := range b.children {
		if !used[k] {
			added(n, out)
			used[k] = true
		}
	}
}

// textAt answers a pointer to a text that stands — nil for the empty one.
func textAt(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// removed writes a section and the sections under it, it first, as removed.
func removed(n *diffNode, out *[]SectionDiff) {
	*out = append(*out, SectionDiff{Heading: n.heading, Change: DiffRemoved, From: textAt(n.text)})
	for _, c := range n.children {
		removed(c, out)
	}
}

// added writes a section and the sections under it, it first, as added.
func added(n *diffNode, out *[]SectionDiff) {
	*out = append(*out, SectionDiff{Heading: n.heading, Change: DiffAdded, To: textAt(n.text)})
	for _, c := range n.children {
		added(c, out)
	}
}
