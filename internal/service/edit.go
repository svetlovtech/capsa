package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Edit is a section-level change to the body of a concept: the text under one heading is replaced, or a
// section is appended, deleted or renamed — the frontmatter is left as it is —, or one key of the frontmatter
// is set or cleared as a line edit (Set, Clear), which leaves the body as it is.
type Edit struct {
	// Section names the section by its heading text, matched case-insensitively at any level; "Parent > Child"
	// names the one meant, and a name that addresses more than one section is refused as ambiguous. With
	// Append it is the heading to add, with or without its hashes; a heading the body already has is refused
	// — unless the text is the one under it, which is a retried append.
	Section string `json:"section"`
	// Content is the new text of the section, without the heading line.
	Content string `json:"content"`
	// Append adds the section at the end of the body instead of replacing an existing one. The text may
	// open with the section's own heading line: the heading is written once. An append sent again unchanged
	// is a no-op, and so is one whose text is the first part of what landed under that heading: the stored
	// body alone cannot tell the two apart.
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
	// Set gives one key of the frontmatter a value: exactly one entry, and the value is written as the
	// caller wrote it — one line `key: value`, quoted by nobody and re-marshalled by nobody. The key's
	// line is replaced where it stands; a key the frontmatter lacks is added as the block's last line.
	// It takes no section's operation and not Clear.
	Set map[string]string `json:"set"`
	// Clear removes from the frontmatter the key it names, with the indented lines of a block value
	// under it. Empty is no clear. The frontmatter must have the key.
	Clear string `json:"clear"`
	// Key is the frontmatter's key a set or a clear addressed. EditConcept sets it; it is empty for
	// the other operations.
	Key string `json:"-"`
	// Move carries the section's block — its heading, its own text and its subsections — to another place:
	// "up" trades places with the previous sibling, "down" with the next, "under" makes it the last child
	// of the section Under names. It takes no other operation argument. A move is relative: up twice
	// moves twice.
	Move string `json:"move"`
	// Under is the new parent's heading, named as Section names one; it goes with Move "under" alone.
	Under string `json:"under"`
	// Renamed is what a move answered — the heading paths that changed, the moved section first and its
	// subsections after. EditConcept sets it; it is nil for the other operations and for a move that
	// changes no path.
	Renamed []RenamedPath `json:"-"`
}

// RenamedPath is a heading's path as a caller names it, "Parent > Child", before a move and after it.
type RenamedPath struct {
	From string `json:"from"`
	To   string `json:"to"`
}

var (
	// ErrInvalidSection marks an edit that cannot be made: two operations at
	// once, a heading with no text or of more than one line, a name that
	// addresses several sections, an append or a rename that would double a heading,
	// and a frontmatter key that is the model's, is not there to be cleared, or a value
	// that leaves the block unparsable.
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
// text inside the section and nothing else; a set or a clear changes one line of the frontmatter and nothing of the
// body. The five section operations never touch the frontmatter; when the file carries `verified` events and the
// content changed, `generated.at` is stamped anew, so the concept reads as unverified until a person confirms it
// again — as on every write that changes a file under a badge.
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
	e.Replaced, e.Key, e.Renamed = info.replaced, info.key, info.renamed
	v, _, err := s.PutConcept(ctx, tok, slug, conceptPath, edited, append(orExpected(opts, c.Version), auditAs(store.ActionConceptEdit, editDetail(info)))...)
	if v != nil {
		v.Changed = changed // the same answer as the second return value
	}
	return v, changed, err
}

// editInfo says what an edit did: its operation, the position of the heading among the body's headings (1-based; 0 for an append)
// and, for a substitute, how many occurrences changed; for a frontmatter operation, the key.
type editInfo struct {
	op       string
	heading  int
	replaced int
	key      string
	renamed  []RenamedPath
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
	if info.op == opFrontmatter {
		detail["key"] = info.key // the key, never the value
	}
	if info.op == opSubstitute {
		detail["replaced"] = info.replaced // a count, never a text
	}
	if info.op == opMove {
		detail["renamed"] = len(info.renamed) // a count, never a text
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
	if e.frontmatterOp() {
		return frontmatterEdit(front, body, e)
	}
	o := okf.SplitSections(body)
	nl := bodyLineBreak(body)
	if e.Append {
		return appendEdit(content, front, body, o, e, nl)
	}
	if e.moveOp() {
		return moveEdit(front, body, o, e, nl)
	}
	return editSection(front, body, o, e, nl)
}

// checkEdit refuses an edit whose fields contradict one another: none given, a section both deleted and
// renamed, an append that also deletes or renames, and a delete or a rename that carries content.
func checkEdit(e *Edit) error {
	if e == nil {
		return fmt.Errorf("%w: no edit given", ErrInvalidSection)
	}
	if e.moveOp() {
		return checkMove(e)
	}
	if e.frontmatterOp() {
		return checkFrontmatter(e)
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

// opFrontmatter is what the answer and the audit row call a set or a clear of one key of the frontmatter.
const opFrontmatter = "frontmatter"

// frontmatterOp says whether the edit carries the frontmatter's operation: a set or a clear.
func (e *Edit) frontmatterOp() bool { return e.Set != nil || e.Clear != "" }

// notBlank says whether a string says something: not empty, not spaces only.
func notBlank(s string) bool { return strings.TrimSpace(s) != "" }

// leaseKeys are the seven properties of a task's lease, as the task tools write them: a line edit may not.
var leaseKeys = []string{"lease_token", "lease_holder", "lease_claimed_at", "lease_until", "lease_session", "lease_harness", "lease_machine"}

// maxKeyBytes is the bound of a key of the frontmatter — a set's as a clear's: a key is short, so a refusal
// that names it stays inside the byte budget of every answer.
const maxKeyBytes = 256

// lineBreaks are the characters YAML reads as a line break: LF, CR, NEL, LS and PS. A value is one line, and no
// one of them lets a second key in behind it.
const lineBreaks = "\r\n\u0085\u2028\u2029"

// checkFrontmatter refuses a frontmatter operation that says two things or none — set and clear together, a set
// with no key or with two, beside the text or the flag of another operation —, a key of the model's, a key that is
// not a plain name, and a value of more than one line: the line edit writes one line. The model's keys keep
// their own reasons, so they are asked first.
func checkFrontmatter(e *Edit) error {
	switch {
	case e.Clear != "" && e.Set != nil:
		return fmt.Errorf("%w: set and clear take one key each, not both", ErrInvalidSection)
	case notBlank(e.Section) || notBlank(e.Content) || e.Append || e.Delete || notBlank(e.Rename) || e.Find != "" || e.ReplaceWith != nil || e.All:
		return fmt.Errorf("%w: set or clear changes one key of the frontmatter: it takes no section, content, append, delete, rename, find, replace_with or all", ErrInvalidSection)
	case e.Set != nil && len(e.Set) != 1:
		return fmt.Errorf("%w: set takes exactly one key of the frontmatter", ErrInvalidSection)
	}
	key, value := e.Clear, ""
	if e.Set != nil {
		for k, v := range e.Set {
			key, value = k, v
		}
	}
	if err := refuseModelKey(key); err != nil {
		return err
	}
	if err := refusePlainKey(key); err != nil {
		return err
	}
	if strings.ContainsAny(value, lineBreaks) {
		return fmt.Errorf("%w: the value of %s is one line, as you write it; a block is memory_store's", ErrInvalidSection, key)
	}
	return nil
}

// plainKeyRule is the rule of a key of the frontmatter, as a refusal says it on every door.
const plainKeyRule = "a key of the frontmatter is a plain name: letters, digits, underscore, hyphen and dot, its first a letter, a digit or an underscore, at most 256 characters"

// refusePlainKey refuses a key that is not a plain name, saying the rule — and the key when its quoted form is
// short enough to be one: a control character is escaped four bytes wide, and a key of such bytes is not named.
// Never a value. A key is read as the parser reads it: a quoted `"status"` or `status :` would be
// the model's key under another spelling, `x:y` another key, and the line edit matches a plain name alone.
func refusePlainKey(key string) error {
	if isPlainKey(key) {
		return nil
	}
	named := ""
	if quoted := strconv.Quote(key); key != "" && len(quoted) <= maxKeyBytes {
		named = " — " + quoted + " is not one"
	}
	return fmt.Errorf("%w: %s%s", ErrInvalidSection, plainKeyRule, named)
}

// isPlainKey says whether key is a plain name: not empty, at most maxKeyBytes, ASCII letters, digits, `_`, `-`
// and `.` alone, and its first a letter, a digit or `_`.
func isPlainKey(key string) bool {
	if key == "" || len(key) > maxKeyBytes {
		return false
	}
	for i := range len(key) {
		if c := key[i]; !plainKeyByte(c) && (c != '-' && c != '.' || i == 0) {
			return false
		}
	}
	return true
}

// plainKeyByte says whether c is a letter, a digit or the underscore.
func plainKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// refuseModelKey refuses a key the model owns, with the reason: the tools that own the key write it, and a
// line edit may not. Every other key is the author's. A record capsa keeps is the model's too: `generated` is
// renewed on a write under a badge, so a line edit's clear of it would answer a key the stored file still
// holds — and on a file without a badge it would forge or erase who made the document.
func refuseModelKey(key string) error {
	why := ""
	switch key {
	case "verified":
		why = "verified is the administrator's: a person confirms a document"
	case "generated":
		why = "generated is the record of a document's making: memory_store stores it as the author wrote it, and capsa renews it under a badge"
	case "type":
		why = "type is the model's: memory_store writes a concept's type"
	case "status":
		why = "status is the model's: memory_deprecate retires a concept, and the task tools write a task's status"
	case "trust_tier":
		why = "trust_tier is the model's: memory_store writes a concept's trust tier"
	case "superseded_by":
		why = "superseded_by is the model's: memory_deprecate retires a concept"
	case okf.DependsOnKey, okf.RankKey, okf.ReceiptKey, okf.ReceiptReasonKey, okf.AssignKey:
		why = key + " is a task's field: the task tools write a task's fields"
	default:
		if slices.Contains(leaseKeys, key) {
			why = key + " is a task's lease: the task tools write a task's fields"
		}
	}
	if why == "" {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidSection, why)
}

// frontmatterEdit is the file with one key of its frontmatter set or cleared, as a line edit: the key's line is
// replaced where it stands — its indentation and its `key:` kept, the value's bytes the caller's — and what is
// under it goes with it: the indented lines of a block value, the items of an indentless sequence, the other
// lines of a quoted or a block scalar; a key the frontmatter lacks is added as the block's last line, above a
// `...` that ends the document; a clear takes the line and what is under it. Every other line of the frontmatter
// and the whole body stand byte for byte, the file's own line endings kept. The result is parsed before it is
// returned — the last guard: a frontmatter that no longer parses is refused naming the key — never the value,
// which the parser's own message may quote — and nothing is written. A block the parser does not read as a
// mapping is refused the same way, naming nothing of it. Then the guard (frontmatterGuard): the splice changed
// one key and nothing of what the block reads.
func frontmatterEdit(front okf.Frontmatter, body string, e *Edit) (string, editInfo, error) {
	key, value, set := e.Clear, "", false
	if e.Set != nil {
		set = true
		for k, v := range e.Set {
			key, value = k, v
		}
	}
	verb := "clearing"
	if set {
		verb = "setting"
	}
	refused := func() error { return fmt.Errorf("%w after %s %q", ErrMalformedFrontmatter, verb, key) }
	lines := front.Lines
	at, end, indent, err := keyLine(front, key)
	if err != nil {
		return "", editInfo{}, refused()
	}
	if !set && at < 0 {
		return "", editInfo{}, fmt.Errorf("%w: the frontmatter has no key %q to clear", ErrInvalidSection, key)
	}
	before, err := fmValues(front.Text())
	if err != nil {
		return "", editInfo{}, refused()
	}
	out := make([]string, 0, len(lines)+1)
	switch {
	case !set:
		out = append(out, lines[:at]...)
		out = append(out, lines[end:]...)
	case at < 0:
		doc := documentEnd(lines, before, end)
		out = append(out, lines[:doc]...)
		out = append(out, rootIndent(lines)+key+": "+value+lineBreak(front.Open))
		out = append(out, lines[doc:]...)
	default:
		out = append(out, lines[:at]...)
		out = append(out, indent+key+": "+value+lineBreak(lines[at]))
		out = append(out, lines[end:]...)
	}
	front.Lines = out
	content := front.String() + body
	if _, err := parse("", content); err != nil {
		return "", editInfo{}, refused()
	}
	if err := frontmatterGuard(before, front.Text(), key, value, set); err != nil {
		return "", editInfo{}, err
	}
	return content, editInfo{op: opFrontmatter, key: key}, nil
}

// fmValues is a block as a reader gets it: the mapping of its root values, decoded as a bundle's index is
// (yaml.Unmarshal into a map) — an alias is resolved, so two blocks compare by what a reader reads. A block that
// does not decode is an error naming nothing of it.
func fmValues(text string) (map[string]any, error) {
	var m map[string]any
	if err := yaml.Unmarshal([]byte(text), &m); err != nil {
		return nil, errNotAMapping
	}
	return m, nil
}

// frontmatterGuard is what makes a set or a clear true rather than hoped: after the splice every other root
// value is what it was, a set leaves the key reading as the value reads alone — an alias, an anchor or a tag that
// does not read the same alone is refused; the caller's text is quoted by nobody — and a clear leaves the key
// absent; or the edit is refused, nothing written. A block that does not decode after the splice does not
// parse, and is refused as the last guard refuses it.
func frontmatterGuard(before map[string]any, text, key, value string, set bool) error {
	after, err := fmValues(text)
	if err != nil {
		return fmt.Errorf("%w after %s %q", ErrMalformedFrontmatter, verbOf(set), key)
	}
	for k, v := range before {
		if w, ok := after[k]; k != key && (!ok || !equalValues(v, w)) {
			return changedAnother(set, key)
		}
	}
	for k := range after {
		if k != key {
			if _, ok := before[k]; !ok {
				return changedAnother(set, key)
			}
		}
	}
	if set {
		alone, err := fmValues(key + ": " + value + "\n")
		v, ok := after[key]
		if err != nil || !ok || !equalValues(v, alone[key]) {
			return fmt.Errorf("%w: setting %q would not read as written", ErrInvalidSection, key)
		}
	} else if _, ok := after[key]; ok {
		return fmt.Errorf("%w: clearing %q would not read as written", ErrInvalidSection, key)
	}
	return nil
}

// nanMark stands for a NaN in a decoded value, so that two NaNs compare equal.
type nanMark struct{}

var nan = nanMark{}

// equalValues says whether two values as the YAML parser decodes them read the same: as reflect.DeepEqual
// reads them, with one difference — two NaNs are equal. A NaN is not equal to itself, and without this a
// `.nan` set would always read as changed, and an unchanged NaN under another key would refuse the edit.
// Maps and slices are walked into by their values; a key is left as the parser gave it (withoutNaN).
func equalValues(a, b any) bool {
	return reflect.DeepEqual(withoutNaN(a), withoutNaN(b))
}

// withoutNaN is a decoded value with every NaN replaced by nan, in place where it can be. The values are
// the guard's own — decoded for its comparison — so nothing of a caller's is changed. A key of a mapping is
// never marked: two NaN keys read as two keys to a reader, and marking them would read them as one — the
// guard would take a change of another key's mapping for none. A NaN key is equal to nothing under
// reflect.DeepEqual, so a mapping that has one, before or after the splice, refuses the edit beside it: such
// a mapping cannot be compared safely, and the corner is not capsa's to resolve.
func withoutNaN(v any) any {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) {
			return nan
		}
	case map[string]any:
		for k, w := range x {
			x[k] = withoutNaN(w)
		}
	case map[any]any:
		out := make(map[any]any, len(x))
		for k, w := range x {
			out[k] = withoutNaN(w)
		}
		return out
	case []any:
		for i, w := range x {
			x[i] = withoutNaN(w)
		}
	}
	return v
}

// changedAnother is the guard's refusal of a splice that moved what another key reads — a retained blank line
// a `|+` neighbour swallows, an anchor a value redefines.
func changedAnother(set bool, key string) error {
	return fmt.Errorf("%w: %s %q would change another key of the frontmatter", ErrInvalidSection, verbOf(set), key)
}

// verbOf is the operation as the guard's refusals name it.
func verbOf(set bool) string {
	if set {
		return "setting"
	}
	return "clearing"
}

// documentEnd is the line of the block that ends its document — `...` at the block's own indentation, at or
// after from — and the end of the block when no line does: a key added goes above it. whole is the block as
// its values read (fmValues). A line that reads so is the marker when the document ends there: the lines
// above it decode as the whole block does, every value whole. Inside a quoted scalar of the last pair the
// line is content, the scalar above it is cut and does not decode; the marker and the comments after it
// stay under a set and a clear of the last key.
func documentEnd(lines []string, whole map[string]any, from int) int {
	root := rootIndent(lines)
	for i := max(from, 0); i < len(lines); i++ {
		lead := leading(lines[i])
		if len(lead) != len(root) || !isMarker(lines[i][len(lead):], "...") {
			continue
		}
		if above, err := fmValues(blockText(lines[:i])); err == nil && equalValues(above, whole) {
			return i
		}
	}
	return len(lines)
}

// blockText is a block's lines as the YAML parser reads them: each ending with a line feed.
func blockText(lines []string) string {
	return okf.Frontmatter{Lines: lines}.Text()
}

// isMarker says whether rest — a line without its indentation — is the marker alone: its text, then a space, a
// tab or the end of the line.
func isMarker(rest, text string) bool {
	rest = strings.TrimRight(rest, "\r\n")
	return strings.HasPrefix(rest, text) && (len(rest) == len(text) || rest[len(text)] == ' ' || rest[len(text)] == '\t')
}

// errNotAMapping says that the frontmatter's block is no mapping the YAML parser reads: it does not decode, it is
// empty, or it is a sequence or a scalar — or a key's node stands on no line of the block. It names nothing of the
// block: the parser's own message may quote a value.
var errNotAMapping = errors.New("capsa: the frontmatter is not a YAML mapping")

// fmPair is one pair of the frontmatter's top mapping, as the YAML parser reads the block.
type fmPair struct {
	name  string // the key as the parser reads it
	line  int    // the line of the block its key node starts on
	plain bool   // that line is the key's own line in the plain form
}

// frontmatterPairs reads the block as the YAML parser reads it: each pair of the top mapping with the line of
// the block its key node starts on and the kind of its value. A block that does not decode as a mapping, or
// whose key node stands on no line of the block, is an error naming nothing of it.
func frontmatterPairs(front okf.Frontmatter) ([]fmPair, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(front.Text()), &doc); err != nil {
		return nil, errNotAMapping
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errNotAMapping
	}
	root, of, lines := doc.Content[0], lineOf(front.Lines), front.Lines
	pairs := make([]fmPair, 0, len(root.Content)/2)
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, line := root.Content[i], -1
		if k.Line >= 1 && k.Line <= len(of) {
			line = of[k.Line-1]
		}
		if line < 0 {
			return nil, errNotAMapping
		}
		plain := k.Kind == yaml.ScalarNode && keyIsLine(lines[line][len(leading(lines[line])):], k.Value)
		pairs = append(pairs, fmPair{name: k.Value, line: line, plain: plain})
	}
	return pairs, nil
}

// lineOf maps the lines of the YAML scanner to the lines of the block: of[L-1] is the index of the block's
// line where the scanner's line L — a node's Line — starts, and -1 where none does. A line of the block is one
// line to the scanner, and more when it carries a line break of another kind inside it.
func lineOf(lines []string) []int {
	of := make([]int, 0, len(lines))
	for i, line := range lines {
		of = append(of, i)
		for range scannerLines(line) - 1 {
			of = append(of, -1)
		}
	}
	return of
}

// scannerLines is how many lines the YAML scanner reads in a line of the block — it reads each with a line feed
// at its end: one, and one more for every line break inside it: a carriage return alone, NEL, LS or PS.
func scannerLines(line string) int {
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") + "\n"
	n := 0
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\r':
			if i+1 < len(line) && line[i+1] == '\n' {
				i++
			}
			n++
		case line[i] == '\n':
			n++
		case strings.HasPrefix(line[i:], "\u0085"), strings.HasPrefix(line[i:], "\u2028"), strings.HasPrefix(line[i:], "\u2029"):
			n++
		}
	}
	return n
}

// keyLine finds a frontmatter key's own line among the lines of its block — the line the YAML parser gives its
// key node, written in the plain form — and where what is under it ends (pairEnd). The parser's nodes say the
// keys and never the shape of a line: a line inside a quoted scalar that reads like a key is no key's. at is -1
// when the parser has no such key at the root, or when its key node sits on a line that is not the plain form —
// quoted, a space before its colon, beside the key of its own pair's line —; and end is then the last pair's
// end, where a new key's search for the document's end starts.
func keyLine(front okf.Frontmatter, key string) (at, end int, indent string, err error) {
	pairs, err := frontmatterPairs(front)
	if err != nil {
		return -1, 0, "", err
	}
	whole, err := fmValues(front.Text())
	if err != nil {
		return -1, 0, "", err
	}
	lines := front.Lines
	at, end = -1, pairEnd(pairs, lines, whole, len(pairs)-1)
	for i, p := range pairs {
		if p.name != key || !p.plain || i+1 < len(pairs) && pairs[i+1].line <= p.line {
			continue
		}
		at, indent, end = p.line, leading(lines[p.line]), pairEnd(pairs, lines, whole, i)
		break
	}
	return at, end, indent, nil
}

// pairEnd is where the value of the pair i ends: the line after its last (valueEnd), and so before the next
// pair's key node, the document's end and every blank and comment line that follows the value. No pair (i
// below zero) ends at the block's first line. whole is the block as its values read (fmValues).
func pairEnd(pairs []fmPair, lines []string, whole map[string]any, i int) int {
	if i < 0 {
		return 0
	}
	bound := len(lines)
	if i+1 < len(pairs) {
		bound = pairs[i+1].line
	} else if doc := documentEnd(lines, whole, pairs[i].line+1); doc < bound {
		bound = doc
	}
	return valueEnd(lines, whole, pairs[:i+1], bound) + 1
}

// valueEnd is the last line of the value of the pairs' last pair, at or before bound — found, never assumed at
// the key's line. It is the first line through which the block's lines read as the whole block does (whole):
// the key present with a whole value, and every pair before it as it reads whole. The lines inside a quoted
// scalar, a block scalar or a collection are the value's, a last one that reads like a comment included; a
// comment-only or a blank line after it, at any indentation, is no line of the value and stays under a set
// and a clear. The search starts at the last line of the span that is none of those three (afterValue), since
// the value's last line is at or after it — one probe wherever the value ends there, whatever stands before.
// A line is asked of the parser once: the probe is made per pair, never once per line trimmed. When no line
// through the bound reads so, the line before it ends the value.
func valueEnd(lines []string, whole map[string]any, pairs []fmPair, bound int) int {
	root, last := rootIndent(lines), pairs[len(pairs)-1].line
	for l := bound - 1; l > last; l-- {
		if !afterValue(lines[l], root) {
			last = l
			break
		}
	}
	for l := last; l < bound; l++ {
		if above, err := fmValues(blockText(lines[:l+1])); err == nil && pairsRead(above, whole, pairs) {
			return l
		}
	}
	return bound - 1
}

// pairsRead says whether the block's values through a line read as the whole block does for every pair of
// pairs — its key present with a whole value: the probe of a value's end.
func pairsRead(above, whole map[string]any, pairs []fmPair) bool {
	for _, p := range pairs {
		v, ok := above[p.name]
		if !ok || !equalValues(v, whole[p.name]) {
			return false
		}
	}
	return true
}

// keyIsLine says whether rest — a line without its indentation — is the key's own line: the key, its colon, and
// after the colon a space, a tab or the end of the line. `x:y` is the line of another key.
func keyIsLine(rest, key string) bool {
	if !strings.HasPrefix(rest, key+":") {
		return false
	}
	after := strings.TrimRight(rest[len(key)+1:], "\r\n")
	return after == "" || after[0] == ' ' || after[0] == '\t'
}

// afterValue says whether a line of a key's span is no line of its value: blank; a comment, at any indentation;
// or the document's end (`...`) and the `?` that opens the next pair's explicit key, each at the block's own
// indentation. What stands after the value's last line is of these alone, and stays under a set and a clear.
func afterValue(line, root string) bool {
	lead := leading(line)
	rest := strings.TrimRight(line[len(lead):], "\r\n")
	switch {
	case rest == "", strings.HasPrefix(rest, "#"):
		return true
	case len(lead) == len(root):
		return isMarker(rest, "...") || isMarker(rest, "?")
	}
	return false
}

// leading is a line's indentation: its spaces and tabs.
func leading(line string) string { return line[:len(line)-len(strings.TrimLeft(line, " \t"))] }

// rootIndent is the indentation of a frontmatter block's own keys: that of its first line that is neither
// blank nor a comment.
func rootIndent(lines []string) string {
	for _, line := range lines {
		if rest := line[len(leading(line)):]; strings.TrimSpace(rest) != "" && !strings.HasPrefix(rest, "#") {
			return leading(line)
		}
	}
	return ""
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
// The text may open with the heading line of the section it is the text of: the line is the section's own, and
// the heading is written once.
func appendEdit(content string, front okf.Frontmatter, body string, o *okf.Outline, e *Edit, nl string) (string, editInfo, error) {
	level, title, err := appendedHeading(e.Section, o)
	if err != nil {
		return "", editInfo{}, err
	}
	text, own := withoutOwnHeading(sectionText(e.Content, nl), title, nl)
	if own && text == "" {
		return "", editInfo{}, fmt.Errorf("%w: an append needs the text under the heading", ErrInvalidSection)
	}
	// The retry is read by the title alone, at any level — a bare name takes the level the body gives it,
	// and a leveled name is found where its first append landed: under the heading it had then, before a
	// later append of a level above took it in, where the level of now would put a second one. Another text
	// under that name is no retry, and goes on as it stands.
	if i, landed := landedAppend(body, o, title, text, nl); landed {
		return content, editInfo{op: "append", heading: headingPosition(o, i)}, nil
	}
	out := appendedBody(body, level, title, text, nl)
	after := okf.SplitSections(out)
	if bc, dup := newDuplicate(o, after); dup {
		// The no-op of a retry is the appended section's own: the one of the very breadcrumb the append
		// takes. A breadcrumb of another name is the appended text's collision with a heading the body
		// shares — a body may hold a text twice — and is refused below, whatever stands under its first
		// heading.
		appended := strings.EqualFold(strings.Join(after.At(o.Len()).Breadcrumb, " > "), bc)
		existing, found := firstOf(bc, o)
		if found && appended && landedBlock(body, o, existing, text, nl) {
			return content, editInfo{op: "append", heading: headingPosition(o, existing)}, nil
		}
		heading, where := placeOf(bc)
		if !found {
			// Nothing under that name stood in the body: the appended text carries the heading twice.
			if !strings.Contains(bc, " > ") {
				where = "at the top level"
			}
			return "", editInfo{}, fmt.Errorf("%w: the text you append carries the heading %q twice %s; a heading is never doubled, as a section is found by its heading: give one another text", ErrInvalidSection, heading, where)
		}
		if appended {
			return "", editInfo{}, fmt.Errorf("%w: the heading %q exists %s; replace it, or name another", ErrInvalidSection, heading, where)
		}
		return "", editInfo{}, fmt.Errorf("%w: the text you append carries the heading %q, which exists %s; a heading is never doubled, as a section is found by its heading: give it another text, or a level under the new heading", ErrInvalidSection, heading, where)
	}
	return front.String() + out, editInfo{op: "append"}, nil
}

// withoutOwnHeading drops the heading line a text opens with when it names title — the heading of the section
// the text is the text of, at whatever level: the append writes the heading once. The blank lines after the
// line go with it. own says whether a line went.
func withoutOwnHeading(text, title, nl string) (string, bool) {
	lines := strings.Split(text, nl)
	if _, line, ok := okf.ATXHeading(lines[0]); !ok || !strings.EqualFold(line, title) {
		return text, false
	}
	lines = lines[1:]
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	return strings.Join(lines, nl), true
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
			return 0, 0, fmt.Errorf("%w: section names the heading to edit — a replace carries its new text in content, a new section is append: true with its heading and text, a delete is delete: true and a rename is rename: the new heading, neither taking content", ErrInvalidSection)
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

// firstOf is the section of the body whose breadcrumb is bc, and false when none is: 0 is then no place.
func firstOf(bc string, o *okf.Outline) (int, bool) {
	for i := range o.Len() {
		if strings.EqualFold(strings.Join(o.At(i).Breadcrumb, " > "), bc) {
			return i, true
		}
	}
	return 0, false
}

// landedBlock says whether section i is what an append of text under its heading left, so that the retry
// of that append is its no-op. The body from past the heading line starts with the block the append
// writes — a blank line, the text and a line break, byte for byte in the body's own line endings: the
// indentation of the first content line is the text's, and the sections the text carries are inside the
// block. What follows the block is the end of the body or, after blank lines, a later section's heading as
// the outline reads it: a line that only looks like a heading, inside a fenced block of the stored text, is
// no boundary. An append goes to the end, so a later append lands below the block and the retry of the
// first is still read; a text line under the same heading is the block changed, and is no retry. The
// stored text is changed by nothing here.
func landedBlock(body string, o *okf.Outline, i int, text, nl string) bool {
	sec := o.At(i)
	rest := body[sec.Start+sec.HeadingLen:]
	if text != "" {
		block := nl + text + nl
		if !strings.HasPrefix(rest, block) {
			return false
		}
		rest = rest[len(block):]
	}
	rest = strings.TrimLeft(rest, "\r\n")
	if rest == "" {
		return true
	}
	start := len(body) - len(rest)
	for j := i + 1; j < o.Len(); j++ {
		if s := o.At(j).Start; s >= start {
			return s == start
		}
	}
	return false
}

// landedAppend is the section an append of text under a heading of the title left — its heading's text is
// the title, at any level, and the block the append wrote is under it —, and false when none did.
func landedAppend(body string, o *okf.Outline, title, text, nl string) (int, bool) {
	for i := range o.Len() {
		if sec := o.At(i); sec.Level > 0 && strings.EqualFold(sec.Title, title) && landedBlock(body, o, i, text, nl) {
			return i, true
		}
	}
	return 0, false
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

// opMove is what the answer and the audit row call a move.
const opMove = "move"

// moveOp says whether the edit carries a move: a move or a new parent.
func (e *Edit) moveOp() bool { return e.Move != "" || e.Under != "" }

// checkMove refuses a move that says two things or none: no section, a move that is not one of the three,
// a new parent without the move that takes one, under beside up or down, under without a parent, and a move
// beside the argument of another operation.
func checkMove(e *Edit) error {
	switch {
	case !notBlank(e.Section):
		return fmt.Errorf("%w: a move needs the section's heading in section", ErrInvalidSection)
	case e.Move == "":
		return fmt.Errorf("%w: under names the parent of move \"under\": name move", ErrInvalidSection)
	case e.Move != "up" && e.Move != "down" && e.Move != "under":
		return fmt.Errorf("%w: move is up, down or under", ErrInvalidSection)
	case e.Move != "under" && strings.TrimSpace(e.Under) != "":
		return fmt.Errorf("%w: up and down take no under — it names the parent of move \"under\"", ErrInvalidSection)
	case e.Move == "under" && strings.TrimSpace(e.Under) == "":
		return fmt.Errorf("%w: move \"under\" needs the new parent's heading in under", ErrInvalidSection)
	case notBlank(e.Content) || e.Append || e.Delete || notBlank(e.Rename) || e.Find != "" || e.ReplaceWith != nil || e.All || e.Set != nil || e.Clear != "":
		return fmt.Errorf("%w: a move takes no content, append, delete, rename, find, replace_with, set or clear", ErrInvalidSection)
	}
	return nil
}

// moveEdit is an edit that carries the section's block to another place: up, down or under the parent the
// caller names. The frontmatter is left as it is.
func moveEdit(front okf.Frontmatter, body string, o *okf.Outline, e *Edit, nl string) (string, editInfo, error) {
	i, heading, err := addressedSection(o, e.Section)
	if err != nil {
		return "", editInfo{}, err
	}
	out, renamed, err := movedBody(body, o, i, e, nl)
	if err != nil {
		return "", editInfo{}, err
	}
	return front.String() + out, editInfo{op: opMove, heading: heading, renamed: renamed}, nil
}

// movedBody is the body with section i's block — its heading line, its own text and its subsections — in
// another place, and the paths of the headings whose breadcrumb changed, the moved section first and its
// subsections after; nil when none changed. up and down trade the block with its sibling — the nearest
// section of the same level, which is under the same parent or the search meets a heading that ends the
// parent first — and change no byte of it. under makes the block the last child of the section named as the
// parent: the moved heading takes the parent's level plus one, and each subsection's shifts by as many
// levels, its text kept; the block that was the parent's last child already is given back as it stands. The
// blank lines between blocks stay where they are — a block travels without the line breaks that follow it,
// and one blank line separates an inserted block from the text before it and from the text after it — and the
// body's end is kept.
func movedBody(body string, o *okf.Outline, i int, e *Edit, nl string) (out string, renamed []RenamedPath, err error) {
	sec, from, to := o.At(i), o.At(i).Start, o.SubtreeEnd(i)
	if e.Move != "under" {
		out, err := swappedBody(body, o, i, e.Move == "up")
		return out, nil, err
	}
	p, _, err := addressedSection(o, e.Under)
	if err != nil {
		return "", nil, err
	}
	parent := o.At(p)
	if p == i || p > i && parent.Start < to {
		return "", nil, fmt.Errorf("%w: a section does not go under itself or under its own subsection", ErrInvalidSection)
	}
	delta := parent.Level + 1 - sec.Level
	for j := i; j < o.Len() && o.At(j).Start < to; j++ {
		if o.At(j).Level+delta > maxHeadingLevel {
			if j == i {
				return "", nil, fmt.Errorf("%w: %q is at the sixth level: a section under it would be the seventh", ErrInvalidSection, strings.TrimSpace(e.Under))
			}
			return "", nil, fmt.Errorf("%w: moving %q would put a heading under it past the sixth level", ErrInvalidSection, strings.TrimSpace(e.Section))
		}
	}
	if delta == 0 && o.SubtreeEnd(p) == to {
		return body, nil, nil // already the last child of its own parent
	}
	same := slices.Equal(parent.Breadcrumb, sec.Breadcrumb[:len(sec.Breadcrumb)-1])
	var block strings.Builder
	for j := i; j < o.Len() && o.At(j).Start < to; j++ {
		heading, bc := o.At(j), o.At(j).Breadcrumb
		block.WriteString(body[from:heading.Start])
		if delta == 0 {
			block.WriteString(body[heading.Start : heading.Start+heading.HeadingLen])
		} else {
			block.WriteString(shiftedHeading(body, heading, heading.Level+delta))
		}
		if !same {
			renamed = append(renamed, RenamedPath{From: strings.Join(bc, " > "), To: strings.Join(append(slices.Clone(parent.Breadcrumb), bc[len(sec.Breadcrumb)-1:]...), " > ")})
		}
		from = heading.Start + heading.HeadingLen
	}
	block.WriteString(body[from:solidEnd(body, to)])
	rest := body[:sec.Start] + body[to:]
	at := o.SubtreeEnd(p)
	if at >= to {
		at -= to - sec.Start // the block was taken out before the place
	}
	head := rest[:at]
	if head != "" {
		if !strings.HasSuffix(head, nl) {
			head += nl
		}
		if !strings.HasSuffix(head, nl+nl) {
			head += nl // a blank line after what precedes it
		}
	}
	out = head + block.String()
	if at < len(rest) {
		out += nl + nl // a blank line before what follows
	}
	out += rest[at:]
	out = strings.TrimRight(out, "\r\n") + endRun(body)
	if bc, dup := newDuplicate(o, okf.SplitSections(out)); dup {
		heading, where := placeOf(bc)
		return "", nil, fmt.Errorf("%w: moving it would make a second heading %q %s; name another parent", ErrInvalidSection, heading, where)
	}
	return out, renamed, nil
}

// maxHeadingLevel is the deepest a heading goes: six hashes.
const maxHeadingLevel = 6

// swappedBody is the body with section i's block traded with the sibling above it (up) or below it (down):
// the nearest section of the same level, which is a section under the same parent — the search stops at a
// heading of the same or a higher level, and one of another level means there is no sibling there. Each block
// travels without the line breaks that follow it, and those between the two stay between them.
func swappedBody(body string, o *okf.Outline, i int, up bool) (string, error) {
	level := o.At(i).Level
	var a int
	if up {
		for a = i - 1; a >= 0 && o.At(a).Level > level; {
			a--
		}
		if a < 0 || o.At(a).Level != level {
			return "", fmt.Errorf("%w: the section has none above it at its level", ErrInvalidSection)
		}
	} else {
		for a = i + 1; a < o.Len() && (o.At(a).Level <= 0 || o.At(a).Level > level); {
			a++
		}
		if a >= o.Len() || o.At(a).Level != level {
			return "", fmt.Errorf("%w: the section has none below it at its level", ErrInvalidSection)
		}
	}
	if !up {
		a, i = i, a // the block above and the one below
	}
	start, mid, end := o.At(a).Start, o.At(i).Start, o.SubtreeEnd(i)
	first := body[start:solidEnd(body, mid)]
	second := body[mid:solidEnd(body, end)]
	return body[:start] + second + body[solidEnd(body, mid):mid] + first + body[solidEnd(body, end):], nil
}

// shiftedHeading is a heading line at another level, written as renameSection writes one: the hashes, a
// space, the title and the line break the line had.
func shiftedHeading(body string, sec okf.Section, level int) string {
	line := body[sec.Start : sec.Start+sec.HeadingLen]
	return strings.Repeat("#", level) + " " + sec.Title + line[len(strings.TrimRight(line, "\r\n")):]
}

// solidEnd is where the text before at ends: at less the line breaks that end it.
func solidEnd(body string, at int) int {
	for at > 0 && (body[at-1] == '\r' || body[at-1] == '\n') {
		at--
	}
	return at
}

// endRun is the line breaks a body ends with.
func endRun(body string) string { return body[solidEnd(body, len(body)):] }
