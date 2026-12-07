package service

// The section edits of a concept.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Section edits

// Edit is a section-level change to the body of a concept: the text under one
// heading is replaced, or a section is appended, deleted or renamed. The
// frontmatter is left as it is — memory_put is for that.
type Edit struct {
	// Section names the section by its heading text, matched
	// case-insensitively at any level; a name that addresses more than one
	// section is refused as ambiguous, and "Parent > Child" names the one
	// meant. With Append it is the heading to add, with or without its
	// hashes ("Notes" or "### Notes"); a heading the body already has at
	// that place is refused — unless the text is the one under it, which
	// is a retried append.
	Section string `json:"section"`
	// Content is the new text of the section, without the heading line.
	Content string `json:"content"`
	// Append adds the section at the end of the body instead of replacing
	// an existing one.
	Append bool `json:"append"`
	// Delete removes the section with everything under it (its subsections).
	// Content is ignored.
	Delete bool `json:"delete"`
	// Rename gives the section another heading text. Its level and its text
	// stay; Content is ignored.
	Rename string `json:"rename"`
}

var (
	// ErrInvalidSection marks an edit that cannot be made: two operations at
	// once, a heading with no text, a heading of more than one line, a
	// name that addresses several sections, an append or a rename that
	// would double a heading.
	ErrInvalidSection = errors.New("capsa: invalid section")
	// ErrSectionNotFound marks a heading the body does not have.
	ErrSectionNotFound = errors.New("capsa: section not found")
	// ErrTaskBody marks a section edit of a Task. Its body is the work and
	// the outcome, not shared knowledge: the task tools write it, and a
	// claimed task by its holder only (PutConcept's lease guard).
	ErrTaskBody = errors.New("capsa: the body of a task is written by the task tools")
)

// SectionNotFoundError names a section the body does not have. It carries
// the name that was asked for and nothing of the body: a heading is
// content, and an error travels wherever a transport sends it — to a token
// that may hold `write` without `read`. The headings of a body are a
// successful read's to give.
type SectionNotFoundError struct {
	Section string
}

func (e *SectionNotFoundError) Error() string {
	return fmt.Sprintf("%v: %q; memory_get returns the concept: name the heading as it is written, or as \"Parent > Child\"", ErrSectionNotFound, e.Section)
}

func (e *SectionNotFoundError) Unwrap() error { return ErrSectionNotFound }

// EditConcept replaces the text of one section of a concept, appends,
// deletes or renames a section, and stores the result the way PutConcept
// does: one write path, a new version, the chunks and the edges rebuilt, one
// audit row (`concept.edit`, identifiers only: the operation and the
// position of the heading — its text is content). changed is false when the
// body reads the same after the edit and nothing is written then; the
// expected version is still checked. A section is addressed by its heading
// text. A replace changes the text under the heading up to its first
// subsection; a delete takes the subsections with it; a rename keeps the
// text and changes the heading, so the chunks are re-headed. The edit itself
// never touches the frontmatter; when the file carries `verified` events and
// the body changed, `generated.at` is stamped with the time of the write, so
// the concept reads as unverified until a person confirms it again (OKF
// §5.3). The bundle must exist: an edit creates nothing.
func (s *Service) EditConcept(ctx context.Context, tok *store.Token, slug, conceptPath string, e *Edit, opts ...WriteOption) (*ConceptView, bool, error) {
	if err := ValidatePath(conceptPath); err != nil {
		return nil, false, err
	}
	c, err := s.editableConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, false, err
	}
	edited, info, changed, err := editedContent(c, e, "capsa/"+tok.Name)
	if err != nil {
		return nil, false, err
	}
	v, _, err := s.PutConcept(ctx, tok, slug, conceptPath, edited, append(orExpected(opts, c.Version), auditAs("concept.edit", editDetail(info)))...)
	if v != nil {
		v.Changed = changed // the same answer as the second return value
	}
	return v, changed, err
}

// editInfo says what an edit did: its operation, and the position of the
// heading among the body's headings (1-based; 0 for an append).
type editInfo struct {
	op      string
	heading int
}

// editableConcept is the concept a section edit addresses: its bundle must
// exist (an edit creates nothing), the token may write in it and may write at
// all, and the concept is not a Task — its body is its holder's, under the
// lease.
func (s *Service) editableConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Concept, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := allowed(tok, b); err != nil {
		return nil, err
	}
	c, err := s.repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
	if err != nil {
		return nil, fmt.Errorf("get concept: %w", err)
	}
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	if c.Type == okf.TaskType {
		return nil, fmt.Errorf("%w: %s", ErrTaskBody, c.Path)
	}
	return c, nil
}

// editedContent is a concept's content with an edit applied, what the edit
// did, and whether the content changed; when it did, the generation is
// stamped anew: the body capsa changed reads as unverified until a person
// confirms it again.
func editedContent(c *store.Concept, e *Edit, by string) (content string, info editInfo, changed bool, err error) {
	content, info, err = applyEdit(c.Content, e)
	if err != nil {
		return "", info, false, err
	}
	content, changed, err = renewIfChanged(c.Content, content, by)
	if err != nil {
		return "", info, false, err
	}
	return content, info, changed, nil
}

// renewIfChanged is the file as edited with a new generation when it differs
// from the stored one — capsa changed the body, as on a section edit — and
// as edited when it does not; changed says which.
func renewIfChanged(stored, content, by string) (edited string, changed bool, err error) {
	if content == stored {
		return content, false, nil
	}
	edited, err = renewGenerated(content, by)
	if err != nil {
		return "", false, err
	}
	return edited, true, nil
}

// editDetail is what the audit row of a section edit says: the operation and
// the position of the heading among the body's headings — none for an
// append; identifiers, never a text.
func editDetail(info editInfo) map[string]any {
	detail := map[string]any{"op": info.op}
	if info.heading > 0 {
		detail["heading"] = info.heading
	}
	return detail
}

// applyEdit returns the content with e applied to its body, and what was
// done. Everything outside the edited range stays byte for byte, the file's
// own line endings included.
func applyEdit(content string, e *Edit) (string, editInfo, error) {
	if err := checkEdit(e); err != nil {
		return "", editInfo{}, err
	}
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", editInfo{}, ErrInvalidConcept
	}
	o := okf.SplitSections(body)
	nl := bodyLineBreak(body)
	if e.Append {
		return appendEdit(content, front, body, o, e, nl)
	}
	return editSection(front, body, o, e, nl)
}

// checkEdit refuses an edit whose fields contradict one another: none given,
// a section both deleted and renamed, an append that also deletes or
// renames, and a delete or a rename that carries content.
func checkEdit(e *Edit) error {
	if e == nil {
		return fmt.Errorf("%w: no edit given", ErrInvalidSection)
	}
	renames, deletes := strings.TrimSpace(e.Rename) != "", e.Delete
	if deletes && renames {
		return fmt.Errorf("%w: a section is deleted or renamed, not both", ErrInvalidSection)
	}
	if deletes || renames {
		if e.Append {
			return fmt.Errorf("%w: append takes a heading and text, nothing else", ErrInvalidSection)
		}
		if strings.TrimSpace(e.Content) != "" {
			return fmt.Errorf("%w: a delete or a rename takes no content", ErrInvalidSection)
		}
	}
	return nil
}

// appendEdit is an edit that appends a section to the end of the body. The
// heading must be new: one that is there already is refused, so that a
// heading is never doubled (and a section stays addressable) — unless it has
// the very text, and then the append landed and its answer was lost: a no-op.
func appendEdit(content string, front okf.Frontmatter, body string, o *okf.Outline, e *Edit, nl string) (string, editInfo, error) {
	text := sectionText(e.Content, nl)
	out, err := appendSection(body, o, e.Section, text, nl)
	if err != nil {
		return "", editInfo{}, err
	}
	if bc, dup := newDuplicate(o, okf.SplitSections(out)); dup {
		existing := firstOf(bc, o)
		if ownText(body, o, existing) == strings.ReplaceAll(text, nl, "\n") {
			return content, editInfo{op: "append", heading: headingPosition(o, existing)}, nil
		}
		heading, where := placeOf(bc)
		return "", editInfo{}, fmt.Errorf("%w: the heading %q exists %s; replace it, or name another", ErrInvalidSection, heading, where)
	}
	return front.String() + out, editInfo{op: "append"}, nil
}

// editSection is an edit that addresses a section by its heading: a replace
// of its text up to its first subsection, a delete with its subsections, or
// a rename that keeps the text.
func editSection(front okf.Frontmatter, body string, o *okf.Outline, e *Edit, nl string) (string, editInfo, error) {
	i, heading, err := addressedSection(o, e.Section)
	if err != nil {
		return "", editInfo{}, err
	}
	info := editInfo{heading: heading}
	if e.Delete {
		info.op = "delete"
		return front.String() + cutSection(body, o, i), info, nil
	}
	if strings.TrimSpace(e.Rename) != "" {
		out, err := renamedSection(body, o, i, e.Rename)
		if err != nil {
			return "", editInfo{}, err
		}
		info.op = "rename"
		return front.String() + out, info, nil
	}
	info.op = "replace"
	return front.String() + spliceSection(body, o, i, o.End(i), sectionText(e.Content, nl), nl), info, nil
}

// addressedSection is the one section a name addresses, with the 1-based
// position of its heading among the body's. A name that addresses none is
// not found — refused when it is empty; one that addresses several is
// refused: the first match would be a guess, and the caller names the one it
// means.
func addressedSection(o *okf.Outline, name string) (i, heading int, err error) {
	matches := o.FindAll(name)
	switch len(matches) {
	case 0:
		if strings.TrimSpace(name) == "" {
			return 0, 0, fmt.Errorf("%w: name the heading to edit, or use append", ErrInvalidSection)
		}
		return 0, 0, &SectionNotFoundError{Section: name}
	case 1: // the one section the name addresses
	default:
		return 0, 0, fmt.Errorf("%w: %q names %d sections; name it as \"Parent > Child\"", ErrInvalidSection, name, len(matches))
	}
	return matches[0], headingPosition(o, matches[0]), nil
}

// renamedSection is the body with section i's heading renamed: one line, and
// one no other section under the same parent has, so that a heading is never
// doubled and a section stays addressable.
func renamedSection(body string, o *okf.Outline, i int, name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.ContainsAny(name, "\r\n") {
		return "", fmt.Errorf("%w: a heading is one line", ErrInvalidSection)
	}
	out := renameSection(body, o, i, name)
	if bc, dup := newDuplicate(o, okf.SplitSections(out)); dup {
		heading, where := placeOf(bc)
		return "", fmt.Errorf("%w: renaming it would make a second heading %q %s; name another", ErrInvalidSection, heading, where)
	}
	return out, nil
}

// newDuplicate returns the first breadcrumb — as a caller writes it,
// "Parent > Child" — that an edit of a body turned into a duplicate: one
// that appears at least twice afterwards and more often than before. A
// body that already shared a heading text is not refused for it; only a
// collision the edit causes is. Case does not count, as Find does not.
func newDuplicate(before, after *okf.Outline) (string, bool) {
	count := func(o *okf.Outline) map[string]int {
		m := make(map[string]int)
		for _, bc := range o.Breadcrumbs() {
			m[strings.ToLower(bc)]++
		}
		return m
	}
	was, now := count(before), count(after)
	for _, bc := range after.Breadcrumbs() {
		key := strings.ToLower(bc)
		if now[key] >= 2 && now[key] > was[key] {
			return bc, true
		}
	}
	return "", false
}

// firstOf is the first section of an outline whose breadcrumb is bc.
func firstOf(bc string, o *okf.Outline) int {
	for i := range o.Len() {
		if strings.EqualFold(strings.Join(o.At(i).Breadcrumb, " > "), bc) {
			return i
		}
	}
	return 0
}

// ownText is the text of section i up to its first subsection — what a
// replace of the section writes over — trimmed, with line feeds.
func ownText(body string, o *okf.Outline, i int) string {
	sec := o.At(i)
	return strings.ReplaceAll(strings.TrimSpace(body[sec.Start+sec.HeadingLen:o.End(i)]), "\r\n", "\n")
}

// placeOf words where a breadcrumb's heading sits: its text — the last link
// of the chain — and the place: under the breadcrumb above it, or at the
// top of the body. Identifiers, never a text.
func placeOf(bc string) (heading, where string) {
	if parent, heading, found := strings.CutLast(bc, " > "); found {
		return heading, "under " + strconv.Quote(parent)
	}
	return bc, "at the top of the body"
}

// headingPosition is the 1-based position of section i among the body's
// headings.
func headingPosition(o *okf.Outline, i int) int {
	n := 0
	for j := 0; j <= i; j++ {
		if o.At(j).Level > 0 {
			n++
		}
	}
	return n
}

// sectionText is the text of an edit as the body will hold it: trimmed, and
// with the body's own line break.
func sectionText(text, nl string) string {
	return strings.ReplaceAll(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), "\n", nl)
}

// bodyLineBreak is the line break a body is written with: CRLF when it has
// one, a line feed otherwise.
func bodyLineBreak(body string) string {
	if strings.Contains(body, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// spliceSection replaces the text of section i, from past its heading line
// to end, with text. The heading line stays as written; the new text
// follows after a blank line, and a blank line separates it from what comes
// after — when anything does.
func spliceSection(body string, o *okf.Outline, i, end int, text, nl string) string {
	sec := o.At(i)
	out := body[:sec.Start+sec.HeadingLen]
	if text != "" {
		out += nl + text + nl // a blank line after the heading
	}
	if end < len(body) {
		out += nl // and one before what follows
	}
	return out + body[end:]
}

// cutSection removes section i with everything under it. What follows the
// removed range keeps the blank line that separated it; a section that was
// last leaves the body ending in one line break.
func cutSection(body string, o *okf.Outline, i int) string {
	sec := o.At(i)
	before, after := body[:sec.Start], body[o.SubtreeEnd(i):]
	if after == "" {
		before = strings.TrimRight(before, "\r\n")
		if before != "" {
			before += bodyLineBreak(body)
		}
	}
	return before + after
}

// renameSection gives section i another heading text; its level, its text
// and its line break stay.
func renameSection(body string, o *okf.Outline, i int, name string) string {
	sec := o.At(i)
	line := body[sec.Start : sec.Start+sec.HeadingLen]
	text := strings.TrimRight(line, "\r\n")
	return body[:sec.Start] + strings.Repeat("#", sec.Level) + " " + name + line[len(text):] + body[sec.Start+sec.HeadingLen:]
}

// appendSection adds a section at the end of the body, after a blank line
// (after one line break when the body is empty). A heading written with its
// hashes ("### Notes") takes that level; a bare name takes the document's
// level (okf.Outline.DocumentLevel).
func appendSection(body string, o *okf.Outline, heading, text, nl string) (string, error) {
	level, title, err := appendedHeading(heading, o)
	if err != nil {
		return "", err
	}
	out := strings.TrimRight(body, "\r\n")
	if out == "" {
		out = nl // an empty body: one line break after the frontmatter
	} else {
		out += nl + nl // a blank line before the new section
	}
	out += strings.Repeat("#", level) + " " + title + nl
	if text != "" {
		out += nl + text + nl
	}
	return out, nil
}

// appendedHeading reads the heading an append adds.
func appendedHeading(written string, o *okf.Outline) (level int, title string, err error) {
	s := strings.TrimSpace(written)
	if strings.ContainsAny(s, "\r\n") {
		return 0, "", fmt.Errorf("%w: a heading is one line", ErrInvalidSection)
	}
	if level, title, ok := okf.ATXHeading(s); ok {
		return level, title, nil
	}
	if s == "" || strings.Trim(s, "#\t ") == "" {
		return 0, "", fmt.Errorf("%w: a heading needs text", ErrInvalidSection)
	}
	return o.DocumentLevel(), s, nil
}
