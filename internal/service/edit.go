package service

// The expected version of a write, and the section edits of a concept.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ---------------------------------------------------------------------------
// The expected version of a write
// ---------------------------------------------------------------------------

// WriteOption tunes the write of a concept.
type WriteOption func(*writeOptions)

type writeOptions struct {
	// expectedVersion is the version the caller read, when versionChecked:
	// zero then means the concept must not exist yet, any other value must
	// be the stored one.
	expectedVersion int
	versionChecked  bool
	// anyLeaseRefuses is the janitor's rule (store.WriteOptions). It sits
	// beside versionChecked on purpose: the two share one word, and the
	// options travel by value through every write — under gocritic's line.
	anyLeaseRefuses bool
	// action is what the audit row of the write says: "concept.put" unless
	// said otherwise.
	action string
	// exceptLeaseOf is the token a task transition belongs to.
	exceptLeaseOf string
	// detail holds identifiers the audit row adds to its own.
	detail map[string]any
	// derivedFrom is the episodes a write cites (DerivedFrom): distinct ids
	// in id order, behind a pointer — the options travel by value through
	// every write, and stay small (episodes reads them).
	derivedFrom *[]int64
	// resolved is what the caller resolved before the write — the bundle it
	// checked the token against, and what it read of the path — behind a
	// pointer, like derivedFrom: the options stay small. nil: the write
	// resolves both itself.
	resolved *resolved
}

// resolved is a write's knowledge from its caller (inBundle, justRead): the
// write does not look up again what its caller just did.
type resolved struct {
	// bundle is the bundle of the write, resolved and checked against the
	// token, as bundleForWrite does.
	bundle *store.Bundle
	// stored is what the caller read of the path a moment ago — the concept
	// the write overwrites — and read says it was read: nil with read set
	// means the path is free, not unknown. The write's first decision is made
	// on it, not on a read of its own. A retried write reads again, so a
	// pre-read that went stale is answered by the write's own condition,
	// never written over.
	stored *store.Concept
	read   bool
}

// episodes is the ids a write cites, nil for none.
func (o *writeOptions) episodes() []int64 {
	if o.derivedFrom == nil {
		return nil
	}
	return *o.derivedFrom
}

// ExpectVersion makes the write conditional on the concept's version, the
// way an agent read it: n == 0 creates only — a concept that is already
// there is refused — and any other n must be the stored version. Without
// the option nothing is checked. A refused write stores nothing
// (ErrVersionConflict; StoredVersion reads the two versions out of the
// error). The check is made in the transaction of the write itself, under
// the row lock: two writers that read the same version cannot both pass,
// and two creators of one path cannot both create it.
func ExpectVersion(n int) WriteOption {
	return func(o *writeOptions) { o.expectedVersion, o.versionChecked = n, true }
}

// MustNotExist is ExpectVersion(0), spelled out: the write creates the
// concept and is refused when a concept of that path is already there.
func MustNotExist() WriteOption { return ExpectVersion(0) }

// ErrInvalidVersion marks an expected version that makes no sense where it
// was given: negative, or "must not exist" on a write that needs the
// concept.
var ErrInvalidVersion = errors.New("capsa: invalid expected_version")

// auditAs records the write under another action (an edit or a deprecation
// is not a put), with identifiers to add to its detail.
func auditAs(action string, detail map[string]any) WriteOption {
	return func(o *writeOptions) { o.action, o.detail = action, detail }
}

// holdingLease is the write of a task transition by its holder: it is refused
// (store.ErrLeaseHeld) when another token holds the lease of the concept.
func holdingLease(tokenID string) WriteOption {
	return func(o *writeOptions) { o.exceptLeaseOf = tokenID }
}

// asJanitor is the janitor's write: refused while any lease sits on the task.
func asJanitor() WriteOption {
	return func(o *writeOptions) { o.anyLeaseRefuses = true }
}

// inBundle is a write whose bundle the caller resolved and checked the token
// against: the write goes into it without a lookup of its own. A draft — no
// request has stored it — still asks the store whether it stands by now.
func inBundle(b *store.Bundle) WriteOption {
	return func(o *writeOptions) { o.handed().bundle = b }
}

// justRead is a write that follows the caller's own read of the path: what
// the caller saw — the concept, or nil when the path is free — is the
// write's pre-read, the first round alone (resolved.stored).
func justRead(c *store.Concept) WriteOption {
	return func(o *writeOptions) {
		r := o.handed()
		r.stored, r.read = c, true
	}
}

// handed is the options' record of what the caller handed the write
// (inBundle, justRead), made on first use.
func (o *writeOptions) handed() *resolved {
	if o.resolved == nil {
		o.resolved = &resolved{}
	}
	return o.resolved
}

func writeOpts(opts []WriteOption) writeOptions {
	o := writeOptions{action: "concept.put"}
	for _, opt := range opts {
		opt(&o)
	}
	if o.versionChecked {
		if o.detail == nil {
			o.detail = map[string]any{}
		}
		o.detail["expected_version"] = o.expectedVersion
	}
	return o
}

// storeOptions is the repository's view of the options of a write. The audit
// row's detail carries the episodes a write cites, beside what the write
// itself adds: identifiers, never a text.
func (o *writeOptions) storeOptions(tok *store.Token) store.WriteOptions {
	detail := o.detail
	if o.derivedFrom != nil {
		detail = make(map[string]any, len(o.detail)+1)
		maps.Copy(detail, o.detail)
		detail["episodes"] = *o.derivedFrom
	}
	return store.WriteOptions{
		ExpectedVersion: o.expectedVersion, MustNotExist: o.versionChecked && o.expectedVersion == 0,
		ExceptLeaseOf: o.exceptLeaseOf, AnyLeaseRefuses: o.anyLeaseRefuses,
		Audit: &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: o.action, Extra: detail},
	}
}

// ErrVersionConflict marks a write refused because the concept is at another
// version than the caller expected, or does not exist yet.
var ErrVersionConflict = store.ErrVersionConflict

// StoredVersion returns the stored and the expected version of a version
// conflict, and whether err is one. The stored version is 0 for a concept
// that does not exist.
func StoredVersion(err error) (stored, expected int, ok bool) {
	if conflict, ok := errors.AsType[*store.VersionConflictError](err); ok {
		return conflict.Stored, conflict.Expected, true
	}
	return 0, 0, false
}

// orExpected is the version a read-modify-write makes its write conditional
// on: the caller's, or the version the service itself read when the caller
// gave none — so that a deprecation or an edit never overwrites a change
// that landed between its own read and its write.
func orExpected(opts []WriteOption, read int) []WriteOption {
	if writeOpts(opts).versionChecked {
		return opts
	}
	return append(slices.Clone(opts), ExpectVersion(read))
}

// ---------------------------------------------------------------------------
// Section edits
// ---------------------------------------------------------------------------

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

// ---------------------------------------------------------------------------
// The generation stamp
// ---------------------------------------------------------------------------

// renewGenerated stamps generated.at with now on a file that carries
// verification events: capsa changed the body, so the write is a new
// generation, and a verification from before it is no longer current (OKF
// §5.3). generated.by is kept, or set to by when the file has none. Only the
// `generated` lines change — the frontmatter is edited line by line, never
// re-marshalled — and a file without `verified` is returned untouched. The
// result is read back before it is returned: a stamp that did not take is an
// error, never a stored file.
func renewGenerated(content, by string) (string, error) {
	c, err := okf.ParseConcept("", "", []byte(content))
	if err != nil {
		return content, fmt.Errorf("stamp generation: read: %w", err)
	}
	if len(c.Verified) == 0 {
		return content, nil
	}
	if c.Generated != nil && c.Generated.By != "" {
		by = c.Generated.By
	}
	stamp := time.Now().UTC().Format(time.RFC3339)
	edited, err := editFrontmatter(content, func(lines []string, nl string) []string {
		return stampGenerated(lines, by, stamp, nl)
	})
	if err != nil {
		return "", err
	}
	if err := checkStamp(edited, by, stamp); err != nil {
		return "", err
	}
	return edited, nil
}

// stampGenerated rewrites the `generated` line of a frontmatter with the new
// generation. A one-line mapping keeps its other entries and takes the
// stamp; a block mapping has its `at:` line stamped, a missing `at:` or
// `by:` line added; anything else on the line — a scalar, an empty value —
// is replaced by a new one-line record. A frontmatter without the key gets
// the line right after `type:`, else at the end of the block.
func stampGenerated(lines []string, by, stamp, nl string) []string {
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "generated:") })
	if i < 0 {
		return slices.Insert(lines, afterType(lines), "generated: "+generatedFlow(by, stamp)+nl)
	}
	value := strings.TrimSuffix(strings.TrimPrefix(lines[i], "generated:"), nl)
	switch {
	case strings.HasPrefix(value, "{"):
		lines[i] = "generated: " + stampFlow(value, by, stamp) + nl
	case strings.TrimSpace(value) != "":
		lines[i] = "generated: " + generatedFlow(by, stamp) + nl // not a mapping: a new record takes the line
	case i+1 < len(lines) && indented(lines[i+1]):
		return stampBlock(lines, i, by, stamp, nl)
	default:
		lines[i] = "generated: " + generatedFlow(by, stamp) + nl // an empty value
	}
	return lines
}

// afterType is where a frontmatter's new line goes: right after `type:`,
// else at the end of the block.
func afterType(lines []string) int {
	for j, l := range lines {
		if strings.HasPrefix(l, "type:") {
			return j + 1
		}
	}
	return len(lines)
}

// checkStamp reads an edited file back: its generation must be the one just
// written — the stamp, with its author — or the file is refused.
func checkStamp(content, by, stamp string) error {
	after, err := okf.ParseConcept("", "", []byte(content))
	if err != nil || after.Generated == nil || !after.Generated.HasAt || after.Generated.At.Format(time.RFC3339) != stamp || after.Generated.By != by {
		return fmt.Errorf("%w: generated.at could not be stamped", ErrInvalidConcept)
	}
	return nil
}

// generatedFlow is a one-line generation record.
func generatedFlow(by, stamp string) string {
	return "{ by: " + strconv.Quote(by) + ", at: " + stamp + " }"
}

// flowEntry finds a key of a one-line `{ … }` mapping: the key's value
// starts at group 2. A quoted value is taken whole; a plain one ends at the
// next comma or the closing brace.
func flowEntry(mapping, key string) []int {
	return regexp.MustCompile(`[{,]\s*` + key + `:\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^,}]*)`).FindStringSubmatchIndex(mapping)
}

// stampFlow sets the `at` of a one-line `generated: { … }` mapping, keeping
// every other entry and a comment after the brace. A missing `by` or `at`
// is added in front.
func stampFlow(mapping, by, stamp string) string {
	if m := flowEntry(mapping, "at"); m != nil {
		return mapping[:m[2]] + stamp + mapping[m[3]:]
	}
	added := " at: " + stamp + ","
	if flowEntry(mapping, "by") == nil {
		added = " by: " + strconv.Quote(by) + "," + added
	}
	return "{" + added + mapping[len("{"):]
}

// stampBlock stamps a block `generated:` mapping — the indented lines after
// i. Its `at:` line gets the stamp; a missing `at:` or `by:` line is added at
// the mapping's own indentation, `by` first.
func stampBlock(lines []string, i int, by, stamp, nl string) []string {
	indent := indentation(lines[i+1])
	at, hasBy := -1, false
	for j := i + 1; j < len(lines) && indentation(lines[j]) == indent; j++ {
		switch key := strings.TrimPrefix(lines[j], indent); {
		case strings.HasPrefix(key, "at:"):
			at = j
		case strings.HasPrefix(key, "by:"):
			hasBy = true
		}
	}
	if at >= 0 {
		lines[at] = indent + "at: " + stamp + nl
	} else {
		lines = slices.Insert(lines, i+1, indent+"at: "+stamp+nl)
	}
	if !hasBy {
		lines = slices.Insert(lines, i+1, indent+"by: "+strconv.Quote(by)+nl)
	}
	return lines
}

// indentation is the white space a frontmatter line starts with.
func indentation(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func indented(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
}

// ---------------------------------------------------------------------------
// The episodes a write was derived from
// ---------------------------------------------------------------------------

// DerivedFromKey is the frontmatter key that holds the episodes a concept
// was written from: a list of episode ids. An `x-` key, by the convention
// x-capsa-depends-on set (OKF §4.1: a producer names its own keys
// x-<producer>-<name>), and not `sources`: an entry there costs some 170
// bytes an episode in every memory_get against about 15 for an id here, and
// an episode is in no bundle directory that a `sources.resource` could name
// until episodes export (journal 016).
const DerivedFromKey = "x-capsa-derived-from"

// MaxDerivedFrom is the most episodes one write may cite.
const MaxDerivedFrom = 200

// ErrHumanReviewed marks a write refused because the concept it cites
// episodes onto is human-reviewed. A whole-file put does not restamp
// generated.at (journal 010), so a verified concept could otherwise change
// under a person's verification and keep its tier; the draft-and-task path
// is the only one a consolidated write has to a verified concept.
var ErrHumanReviewed = errors.New("capsa: a human-reviewed concept is not rewritten by a write that cites episodes")

// DerivedFrom cites the episodes a write consolidates. Their ids are merged
// into the file's x-capsa-derived-from as a line edit — the entries the
// file already has stay in order, none is repeated, a CRLF file stays CRLF
// — and the write records them in one transaction three times: in the file,
// in memory_episode_sources (so the inbox shows cited_by and the console
// lists a concept's episodes without opening sealed files) and in the audit
// row's `episodes`. Every id must be an episode of the write's bundle,
// whatever its state — citing an old, consolidated episode is legitimate
// provenance; a foreign id refuses the write (store.ErrNotFound) and
// nothing is stored. Onto a human-reviewed concept the write is refused
// with ErrHumanReviewed. A later whole-file put that drops the key empties
// the link rows: the table follows the file.
func DerivedFrom(ids []int64) WriteOption {
	return func(o *writeOptions) {
		if len(ids) == 0 {
			o.derivedFrom = nil
			return
		}
		distinct := slices.Compact(slices.Sorted(slices.Values(slices.Clone(ids))))
		o.derivedFrom = &distinct
	}
}

// ErrInvalidDerivedFrom marks cited episodes that make no sense: an id
// that is not positive, or too many of them.
var ErrInvalidDerivedFrom = errors.New("capsa: invalid derived_from")

// checkDerivedFrom refuses ids that cannot be an episode's, or too many.
func checkDerivedFrom(ids []int64) error {
	if len(ids) > MaxDerivedFrom {
		return fmt.Errorf("%w: at most %d episodes a write, got %d", ErrInvalidDerivedFrom, MaxDerivedFrom, len(ids))
	}
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("%w: an episode id is 1 or more, got %d", ErrInvalidDerivedFrom, id)
		}
	}
	return nil
}

// withDerivedFrom is the concept of a write read again with the cited
// episodes merged into its file: the merged file is what is stored — one
// version, one content hash. A file that cites them all already is read as
// it is.
func withDerivedFrom(p, content string, c *okf.Concept, o writeOptions) (*okf.Concept, error) {
	ids := o.episodes()
	if len(ids) == 0 {
		return c, nil
	}
	if err := checkDerivedFrom(ids); err != nil {
		return nil, err
	}
	merged, err := mergeDerivedFrom(content, ids)
	if err != nil {
		return nil, fmt.Errorf("derived_from: %w", err)
	}
	if merged == content {
		return c, nil
	}
	return parse(p, merged)
}

// mergeDerivedFrom returns the content with the ids added to its
// x-capsa-derived-from: the entries the file has stay first, in their
// order, and each new id follows; none is repeated. A flow list is
// rewritten on its own line, a block list gains item lines after its last
// item, and a missing key gets a line where setFrontmatterKeys puts a new
// one — right after `type:`, else at the end of the block. Everything else
// stays byte for byte: the delimiters, a byte order mark, the body, the
// file's line endings.
func mergeDerivedFrom(content string, ids []int64) (string, error) {
	existing := derivedFromOfContent(content)
	merged := mergedIDs(existing, ids)
	if len(merged) == len(existing) {
		return content, nil // the file cites them all already
	}
	added := merged[len(existing):] // what the file did not have, in order
	return editFrontmatter(content, func(lines []string, nl string) []string {
		return citeEpisodes(lines, merged, added, nl)
	})
}

// mergedIDs is the ids a file cites once a write adds its own: the ones the
// file had, in their order, and each new one after; none is repeated.
func mergedIDs(existing, ids []int64) []int64 {
	merged := slices.Clone(existing)
	for _, id := range ids {
		if !slices.Contains(merged, id) {
			merged = append(merged, id)
		}
	}
	return merged
}

// citeEpisodes rewrites a frontmatter's x-capsa-derived-from to list ids, of
// which added are new: a block list gains item lines after its last item, a
// flow list is rewritten on its own line with a comment after the list kept,
// and a missing key gets its line right after `type:`, else at the end of
// the block, with the line break of the line it follows.
func citeEpisodes(lines []string, ids, added []int64, nl string) []string {
	key := DerivedFromKey + ":"
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, key) })
	if i < 0 {
		return insertKeyLines(lines, []string{key + " [" + idList(ids) + "]"}, nl)
	}
	line := lines[i]
	br := lineBreak(line)
	value := strings.TrimSuffix(line[len(key):], br)
	if strings.TrimSpace(value) == "" && i+1 < len(lines) && indented(lines[i+1]) {
		// A block list: the new ids join as item lines, at the list's
		// own indentation, after its last item.
		return appendCitationItems(lines, i, added, br)
	}
	// A flow list — or a scalar that should have been one: the line is
	// rewritten in place, a comment after the list kept.
	_, comment, _ := strings.CutLast(value, "]")
	lines[i] = key + " [" + idList(ids) + "]" + comment + br
	return lines
}

// appendCitationItems adds ids as item lines to a block
// x-capsa-derived-from list — the indented lines after i — at the list's own
// indentation, after its last item.
func appendCitationItems(lines []string, i int, ids []int64, br string) []string {
	indent := indentation(lines[i+1])
	at := i + 1
	for at < len(lines) && indented(lines[at]) {
		at++
	}
	items := make([]string, 0, len(ids))
	for _, id := range ids {
		items = append(items, indent+"- "+strconv.FormatInt(id, 10)+br)
	}
	return slices.Insert(lines, at, items...)
}

// idList is a list of episode ids as a flow list writes them: "1, 2, 3".
func idList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ", ")
}

// derivedFromOfContent is derivedFromOf on a concept file.
func derivedFromOfContent(content string) []int64 {
	c, err := okf.ParseConcept("", "", []byte(content))
	if err != nil {
		return nil
	}
	return derivedFromOf(c.Frontmatter)
}

// derivedFromOf reads the ids in a frontmatter's x-capsa-derived-from, in
// their order and without repeats. A list is a list; a bare value is a list
// of one (§11.2 rule 2); an entry that is not a positive integer is dropped
// — it cannot name an episode, as a dependency that does not normalize is
// dropped.
func derivedFromOf(fm map[string]any) []int64 {
	var out []int64
	add := func(v any) {
		if id := episodeID(v); id > 0 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	switch v := fm[DerivedFromKey].(type) {
	case []any:
		for _, it := range v {
			add(it)
		}
	default:
		add(v)
	}
	return out
}

// episodeID is the episode an entry of x-capsa-derived-from names — a
// number, or one written as text — and 0 when it names none: an entry that
// is not a positive integer cannot name an episode.
func episodeID(v any) int64 {
	var id int64
	switch t := v.(type) {
	case int:
		id = int64(t)
	case int64:
		id = t
	case uint64:
		if t <= math.MaxInt64 {
			id = int64(t)
		}
	case float64:
		id = int64(t)
	case string:
		id, _ = strconv.ParseInt(strings.TrimSpace(t), 10, 64)
	}
	if id <= 0 {
		return 0
	}
	return id
}
