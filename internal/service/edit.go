package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Edit is a section-level change to the body of a concept: the text under one heading is replaced, or a
// section is appended, deleted or renamed. The frontmatter is left as it is.
type Edit struct {
	// Section names the section by its heading text, matched case-insensitively at any level; "Parent > Child"
	// names the one meant, and a name that addresses more than one section is refused as ambiguous. With
	// Append it is the heading to add, with or without its hashes; a heading the body already has is refused
	// — unless the text is the one under it, which is a retried append.
	Section string `json:"section"`
	// Content is the new text of the section, without the heading line.
	Content string `json:"content"`
	// Append adds the section at the end of the body instead of replacing an existing one.
	Append bool `json:"append"`
	// Delete removes the section with everything under it (its subsections). Content is ignored.
	Delete bool `json:"delete"`
	// Rename gives the section another heading text. Its level and its text stay; Content is ignored.
	Rename string `json:"rename"`
	// Find substitutes a text inside the section instead of replacing its text whole: every occurrence
	// of Find in the section's own text — literal, case-sensitive, across lines; never its heading
	// line — becomes ReplaceWith, and every other byte of the body stands as it was. It takes
	// ReplaceWith alone: no Content, Append, Delete or Rename.
	Find string `json:"find"`
	// ReplaceWith is what Find becomes. Nil is an absent key, refused beside Find: an empty string
	// removes the text, an absent key is a misuse.
	ReplaceWith *string `json:"replace_with"`
	// All replaces every occurrence of Find; without it the text must stand exactly once.
	All bool `json:"all"`
	// Replaced is what a substitute answered — how many occurrences it changed, one or more.
	// EditConcept sets it; it is 0 for the other operations.
	Replaced int `json:"-"`
}

var (
	// ErrInvalidSection marks an edit that cannot be made: two operations at
	// once, a heading with no text or of more than one line, a name that
	// addresses several sections, an append or a rename that would double a heading.
	ErrInvalidSection = errors.New("capsa: invalid section")
	// ErrSectionNotFound marks a heading the body does not have.
	ErrSectionNotFound = errors.New("capsa: section not found")
	// ErrTextNotFound marks a substitute whose text stands nowhere in the section it names.
	ErrTextNotFound = errors.New("capsa: text not found")
	// ErrTaskBody marks a section edit of a Task. Its body is the work and the outcome, not shared knowledge:
	// the task tools write it, and a claimed task by its holder only.
	ErrTaskBody = errors.New("capsa: the body of a task is written by the task tools")
)

// SectionNotFoundError names a section the body does not have. It carries the name that was asked for and
// nothing of the body: a heading is content, and an error travels wherever a transport sends it — to a
// token that may hold `write` without `read`.
type SectionNotFoundError struct {
	Section string
}

func (e *SectionNotFoundError) Error() string {
	return fmt.Sprintf("%v: %q; memory_get returns the concept: name the heading as it is written, or as \"Parent > Child\"", ErrSectionNotFound, e.Section)
}

func (e *SectionNotFoundError) Unwrap() error { return ErrSectionNotFound }

// EditConcept replaces the text of one section of a concept, appends, deletes or renames a section, and
// stores the result the way PutConcept does: one write path, a new version, one audit row (`concept.edit`,
// identifiers only). changed is false when the body reads the same after the edit; the expected version
// is still checked. A replace changes the text under the heading up to its first subsection; a delete
// takes the subsections with it; a rename keeps the text and changes the heading; a substitute changes one literal
// text inside the section and nothing else. The frontmatter is
// never touched; when the file carries `verified` events and the body changed, `generated.at` is stamped
// anew, so the concept reads as unverified until a person confirms it again.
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
	e.Replaced = info.replaced
	v, _, err := s.PutConcept(ctx, tok, slug, conceptPath, edited, append(orExpected(opts, c.Version), auditAs(store.ActionConceptEdit, editDetail(info)))...)
	if v != nil {
		v.Changed = changed // the same answer as the second return value
	}
	return v, changed, err
}

// editInfo says what an edit did: its operation, the position of the heading among the body's headings (1-based; 0 for an append)
// and, for a substitute, how many occurrences changed.
type editInfo struct {
	op       string
	heading  int
	replaced int
}

// editableConcept is the concept a section edit addresses: its bundle must exist (an edit creates nothing),
// the token may write in it, and the concept is not a Task — its body is its holder's.
func (s *Service) editableConcept(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Concept, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	c, err := repo.GetConcept(ctx, b.ID, NormalizePath(conceptPath))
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

// renewIfChanged is the file as edited with a new generation when it differs from the stored one, and as
// edited when it does not.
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

// editDetail is what the audit row of a section edit says: the operation and the position of the
// heading — identifiers, never a text.
func editDetail(info editInfo) map[string]any {
	detail := map[string]any{"op": info.op}
	if info.heading > 0 {
		detail["heading"] = info.heading
	}
	if info.op == opSubstitute {
		detail["replaced"] = info.replaced // a count, never a text
	}
	return detail
}

// applyEdit returns the content with e applied to its body, and what was done. Everything outside the
// edited range stays byte for byte, the file's own line endings included.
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

// checkEdit refuses an edit whose fields contradict one another: none given, a section both deleted and
// renamed, an append that also deletes or renames, and a delete or a rename that carries content.
func checkEdit(e *Edit) error {
	if e == nil {
		return fmt.Errorf("%w: no edit given", ErrInvalidSection)
	}
	if e.Find != "" {
		return checkSubstitute(e)
	}
	if e.All {
		return fmt.Errorf("%w: all replaces every occurrence of a text: name it in find", ErrInvalidSection)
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

// opSubstitute is what the answer and the audit row call a substitute.
const opSubstitute = "substitute"

// checkSubstitute refuses a substitute that says two things or none: find beside the text or the flag of another
// operation, find without its replacement — the key must stand: an empty string removes the text, an absent key is a
// misuse —, and a replacement that is the text itself, which would write a version that changes nothing.
func checkSubstitute(e *Edit) error {
	switch {
	case e.Append || e.Delete || strings.TrimSpace(e.Content) != "" || strings.TrimSpace(e.Rename) != "":
		return fmt.Errorf("%w: find replaces a text inside the section: it takes replace_with, not content, append, delete or rename", ErrInvalidSection)
	case e.ReplaceWith == nil:
		return fmt.Errorf("%w: find needs replace_with — an empty string removes the text, an absent key is no edit", ErrInvalidSection)
	case *e.ReplaceWith == e.Find:
		return fmt.Errorf("%w: the replacement is the text itself", ErrInvalidSection)
	}
	return nil
}

// substituteSection is the body with every occurrence of e.Find replaced by e.ReplaceWith in the own text of section
// i — from past its heading line to its first subsection. The search is literal: bytes, case-sensitive, a text across
// lines; the heading line and the other sections are never searched, and nothing else moves. Without All the text must
// stand exactly once, with it at least once; the count is what changed. A refusal names the section and the count, never
// a text.
func substituteSection(body string, o *okf.Outline, i int, e *Edit, nl string) (out string, n int, err error) {
	sec := o.At(i)
	from, to := sec.Start+sec.HeadingLen, o.End(i)
	find, with := fileBreak(e.Find, nl), fileBreak(*e.ReplaceWith, nl)
	name := strings.TrimSpace(e.Section)
	n = strings.Count(body[from:to], find)
	switch {
	case n == 0:
		return "", 0, fmt.Errorf("%w: the text stands 0 times in the section %q; memory_get with section returns it as it is written", ErrTextNotFound, name)
	case n > 1 && !e.All:
		return "", 0, fmt.Errorf("%w: the text stands %d times in the section %q; name all: true to replace every one", ErrInvalidSection, n, name)
	}
	return body[:from] + strings.ReplaceAll(body[from:to], find, with) + body[to:], n, nil
}

// fileBreak gives a caller's text the body's own line break: in a body written with CRLF a bare line feed is one. A
// text of an LF body is taken as written, byte for byte.
func fileBreak(text, nl string) string {
	if nl != "\r\n" {
		return text
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", nl)
}

// appendEdit is an edit that appends a section to the end of the body. The heading must be new, so that
// a heading is never doubled — unless it has the very text: the append landed and its answer was lost, a no-op.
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

// editSection is an edit that addresses a section by its heading: a replace of its text up to its first
// subsection, a delete with its subsections, or a rename that keeps the text.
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
	if e.Find != "" {
		out, n, err := substituteSection(body, o, i, e, nl)
		if err != nil {
			return "", editInfo{}, err
		}
		info.op, info.replaced = opSubstitute, n
		return front.String() + out, info, nil
	}
	info.op = "replace"
	return front.String() + spliceSection(body, o, i, o.End(i), sectionText(e.Content, nl), nl), info, nil
}

// addressedSection is the one section a name addresses, with the 1-based position of its heading. A name
// that addresses none is not found; one that addresses several is refused: the first match would be a guess.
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

// renamedSection is the body with section i's heading renamed: one no other section under the same
// parent has, so that a heading is never doubled.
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

// newDuplicate returns the first breadcrumb — as a caller writes it, "Parent > Child" — that an edit of
// a body turned into a duplicate: one that appears at least twice afterwards and more often than before.
// A body that already shared a heading text is not refused for it.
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

func firstOf(bc string, o *okf.Outline) int {
	for i := range o.Len() {
		if strings.EqualFold(strings.Join(o.At(i).Breadcrumb, " > "), bc) {
			return i
		}
	}
	return 0
}

func ownText(body string, o *okf.Outline, i int) string {
	sec := o.At(i)
	return strings.ReplaceAll(strings.TrimSpace(body[sec.Start+sec.HeadingLen:o.End(i)]), "\r\n", "\n")
}

// placeOf says where a breadcrumb's heading sits: its text, and under the breadcrumb above it or at
// the top of the body.
func placeOf(bc string) (heading, where string) {
	if parent, heading, found := strings.CutLast(bc, " > "); found {
		return heading, "under " + strconv.Quote(parent)
	}
	return bc, "at the top of the body"
}

// headingPosition is the 1-based position of section i among the body's headings.
func headingPosition(o *okf.Outline, i int) int {
	n := 0
	for j := 0; j <= i; j++ {
		if o.At(j).Level > 0 {
			n++
		}
	}
	return n
}

// cutSection removes section i with everything under it; what follows the removed range keeps the
// blank line that separated it.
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

// renameSection gives section i another heading text; its level, its text and its line break stay.
func renameSection(body string, o *okf.Outline, i int, name string) string {
	sec := o.At(i)
	line := body[sec.Start : sec.Start+sec.HeadingLen]
	text := strings.TrimRight(line, "\r\n")
	return body[:sec.Start] + strings.Repeat("#", sec.Level) + " " + name + line[len(text):] + body[sec.Start+sec.HeadingLen:]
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
