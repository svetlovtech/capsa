package okf

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// What the fixers do: the text a Finding carries in Fix, and what
// ApplyFixes reports as applied.
const (
	fixTitleFromHeading  = "add title from the first heading"
	fixTitleFromFilename = "add title from the filename"
	fixDescription       = "add description from the first prose line"
	fixQuoteOKFVersion   = "quote okf_version"
)

// fixers maps a rule id to the edit that repairs its finding in place.
// Every edit changes frontmatter lines only: it inserts a key, or sets the
// value of a key that is empty, and never re-marshals the block (§4: a
// producer should not re-serialize what it did not change).
var fixers = map[string]func(content []byte, f *Finding) (after []byte, what string, ok bool){
	"OKF-I001": fixTitle,
	"OKF-I002": fixDescriptionFromProse,
	"OKF-W020": fixQuoteVersion,
}

// ApplyFixes applies the fixable findings to files, keyed by bundle-relative
// path, and returns the files that changed (new byte slices; files itself is
// not modified) with what was applied to each, as "path: fix". A finding
// whose fix turns out not to be possible (no heading and no prose line to
// take a description from, a frontmatter shape the editor does not touch)
// changes nothing and is not reported. Every edit is checked before it is
// kept: the result must parse, and the key must hold the intended value.
func ApplyFixes(fixable []Finding, files map[string][]byte) (changed map[string][]byte, applied []string, err error) {
	edits, err := planFixes(fixable, files)
	if err != nil {
		return nil, nil, err
	}
	changed = make(map[string][]byte, len(edits))
	for _, e := range edits {
		changed[e.path] = e.after
		applied = append(applied, e.path+": "+e.what)
	}
	return changed, applied, nil
}

// FixContent lints one file and applies the fixes in place: the stored form
// of a concept. It returns the fixed content (the input itself when nothing
// changed) and the fixes applied, as their descriptions. Fixing a fixed file
// changes nothing: every fixer checks its own precondition first.
func FixContent(id, dir string, content []byte, opts LintOptions) (fixed []byte, applied []string, err error) {
	findings := LintContent(id, dir, content, opts)
	edits, err := planFixes(findings, map[string][]byte{id + ".md": content})
	if err != nil {
		return nil, nil, err
	}
	if len(edits) == 0 {
		return content, nil, nil
	}
	fixed = content
	for _, e := range edits {
		fixed, applied = e.after, append(applied, e.what)
	}
	return fixed, applied, nil
}

// edit is one applied fix.
type edit struct {
	path, what string
	after      []byte
}

func planFixes(fixable []Finding, files map[string][]byte) ([]edit, error) {
	current := map[string][]byte{}
	var out []edit
	for _, f := range fixable {
		if f.Fix == "" {
			continue
		}
		fix := fixers[f.Rule]
		if fix == nil {
			return nil, fmt.Errorf("okf: fix: rule %s has no fix", f.Rule)
		}
		cur, seen := current[f.Path]
		if !seen {
			cur = files[f.Path]
		}
		if cur == nil {
			return nil, fmt.Errorf("okf: fix: %s is not among the files", f.Path)
		}
		after, what, ok := fix(cur, &f)
		if ok && !bytes.Equal(after, cur) {
			current[f.Path] = after
			out = append(out, edit{path: f.Path, what: what, after: after})
		}
	}
	return out, nil
}

// fixTitle sets an absent title from the first ATX heading, else the filename.
func fixTitle(content []byte, f *Finding) (after []byte, what string, ok bool) {
	var value string
	value, what = path.Base(ConceptID(f.Path)), fixTitleFromFilename
	if h := firstHeading(content); h != "" {
		value, what = h, fixTitleFromHeading
	}
	after, err := setFrontmatterString(content, "title", value, "type")
	return after, what, err == nil
}

// fixDescriptionFromProse sets an absent description from the first prose
// line of the body (the logic behind WrapDocument).
func fixDescriptionFromProse(content []byte, _ *Finding) (after []byte, what string, ok bool) {
	d := splitDocument(content)
	if d.close < 0 {
		return nil, "", false
	}
	prose := firstProseLine(strings.Join(d.lines[d.close+1:], "\n"))
	if prose == "" {
		return nil, "", false // nothing to take it from: the fix is not invented
	}
	after, err := setFrontmatterString(content, "description", prose, "title", "type")
	return after, fixDescription, err == nil
}

// fixQuoteVersion quotes the okf_version of the root index.md: the value as
// written, so that 0.10 becomes "0.10" and not "0.1".
func fixQuoteVersion(content []byte, f *Finding) (after []byte, what string, ok bool) {
	d := splitDocument(content)
	if d.close < 0 || f.Line < 2 || f.Line > d.close {
		return nil, "", false
	}
	m := versionLine.FindStringSubmatch(d.lines[f.Line-1])
	if len(m) < 3 || m[2] == "" || strings.ContainsAny(m[2][:1], "\"'!&*|>@`") {
		return nil, "", false // not a plain scalar: nothing the editor should touch
	}
	lines := splitKeep(string(content))
	lines[f.Line-1] = strings.TrimRight(m[1], " \t") + " " + strconv.Quote(strings.TrimSpace(m[2])) + m[3] + lineTerminator(lines[f.Line-1])
	after = []byte(strings.Join(lines, ""))
	if v, parsed := frontmatterValue(after, "okf_version"); !parsed || v != strings.TrimSpace(m[2]) {
		return nil, "", false
	}
	return after, fixQuoteOKFVersion, true
}

// versionLine is an `okf_version: value` line with an optional comment.
var versionLine = regexp.MustCompile(`^([ \t]*okf_version[ \t]*:[ \t]*)(.*?)([ \t]+#.*)?$`)

// setFrontmatterString sets key to value in the frontmatter of content: in
// place when the key exists with an empty value, else as a new line right
// after the first of the anchors that is present, so that the diff stays
// small. The result must parse and hold the value, or nothing is changed.
func setFrontmatterString(content []byte, key, value string, anchors ...string) ([]byte, error) {
	d := splitDocument(content)
	if d.close < 0 {
		return nil, errors.New("okf: fix: the frontmatter block does not close")
	}
	lines := splitKeep(string(content))
	sc := yamlScalar(value)
	if i := d.keyLine(key); i > 0 {
		m := keyValueLine(key).FindStringSubmatch(d.lines[i-1])
		if m == nil {
			return nil, fmt.Errorf("okf: fix: %s is not a plain line", key)
		}
		lines[i-1] = strings.TrimRight(m[1], " \t") + " " + sc + m[3] + lineTerminator(lines[i-1])
	} else {
		at, terminator := d.insertAfter(lines, anchors)
		lines = slices.Insert(lines, at, key+": "+sc+terminator)
	}
	after := []byte(strings.Join(lines, ""))
	if v, ok := frontmatterValue(after, key); !ok || v != value {
		return nil, fmt.Errorf("okf: fix: setting %s did not take", key)
	}
	return after, nil
}

// keyValueLine is a top-level `key: value` line with an optional comment.
func keyValueLine(key string) *regexp.Regexp {
	return regexp.MustCompile(`^([ \t]*` + regexp.QuoteMeta(key) + `[ \t]*:[ \t]*)(.*?)([ \t]+#.*)?$`)
}

// document is a file split the way the frontmatter rules read it.
type document struct {
	bom   bool
	lines []string // without terminators, CR stripped, byte order mark stripped
	close int      // index of the closing "---" line; -1 when none
}

func splitDocument(content []byte) *document {
	text := string(content)
	d := &document{close: -1, bom: strings.HasPrefix(text, "\ufeff")}
	norm := strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	d.lines = strings.Split(norm, "\n")
	if sp, ok := findFrontmatter(norm); ok {
		d.close = strings.Count(norm[:sp.closeAt], "\n") // the closing line's index: one line feed per line before it
	}
	return d
}

// keyLine is the 1-based line of a top-level key of the block; 0 when the
// key has no line of its own.
func (d *document) keyLine(key string) int {
	if d.close < 0 {
		return 0
	}
	for i := 1; i < d.close; i++ {
		if keyValueLine(key).MatchString(d.lines[i]) && !strings.HasPrefix(d.lines[i], " ") && !strings.HasPrefix(d.lines[i], "\t") {
			return i + 1
		}
	}
	return 0
}

// insertAfter returns where a new top-level key goes: right after the first
// anchor that has a line of its own (after the indented lines of its block
// scalar, when it ends with one), with the line terminator to use; before
// the closing "---" when no anchor is present.
func (d *document) insertAfter(lines, anchors []string) (at int, terminator string) {
	terminator = "\n"
	for _, a := range anchors {
		if i := d.keyLine(a); i > 0 {
			return d.afterBlock(i), lineTerminator(lines[i-1])
		}
	}
	if d.close < len(lines) {
		terminator = lineTerminator(lines[d.close-1])
	}
	return d.close, terminator
}

// afterBlock is the index after the line at (1-based) i and the indented
// lines that belong to a block scalar it may end with.
func (d *document) afterBlock(i int) int {
	body := d.lines[i-1]
	if !blockScalarSuffix.MatchString(body) {
		return i
	}
	j := i
	for j < d.close && (strings.HasPrefix(d.lines[j], " ") || strings.HasPrefix(d.lines[j], "\t") || d.lines[j] == "") {
		j++
	}
	return j
}

var blockScalarSuffix = regexp.MustCompile(`[|>][-+]?[ \t]*(#.*)?$`)

// lineTerminator is how a line ends: "\n" when it does not end.
func lineTerminator(raw string) string {
	if strings.HasSuffix(raw, "\r\n") {
		return "\r\n"
	}
	if strings.HasSuffix(raw, "\n") {
		return "\n"
	}
	return "\n"
}

// frontmatterValue reads a top-level string key of the frontmatter block.
func frontmatterValue(content []byte, key string) (string, bool) {
	d := splitDocument(content)
	if d.close < 0 {
		return "", false
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(d.lines[1:d.close], "\n")+"\n"), &fm); err != nil {
		return "", false
	}
	return str(fm[key]), true
}

// firstHeading is the text of the first ATX heading outside code.
func firstHeading(content []byte) string {
	d := splitDocument(content)
	if d.close < 0 {
		return ""
	}
	if h := scanBody(d.lines[d.close+1:], d.close+2).headings; len(h) > 0 {
		return h[0].text
	}
	return ""
}

// yamlScalar writes s as a YAML scalar: plain when that reads back as the
// same string, else double-quoted.
func yamlScalar(s string) string {
	if plainSafe(s) {
		return s
	}
	return strconv.Quote(s)
}

// plainSafe reports whether s reads back as itself from a plain scalar: no
// indicator character at the start, no ": " or " #" inside, no trailing
// colon or space, and nothing that looks like a number, a boolean or a date.
func plainSafe(s string) bool {
	if s == "" || s != strings.TrimSpace(s) || strings.ContainsAny(s, "\n\r\t") || !utf8.ValidString(s) {
		return false
	}
	return noIndicator(s) && notNumeric(s) && notKeyword(s)
}

// noIndicator reports whether s carries nothing a plain scalar reads as
// structure: an indicator character at the start, ": " or " #" inside, or a
// trailing colon.
func noIndicator(s string) bool {
	return !strings.ContainsAny(s[:1], "-?:,[]{}#&*!|>'\"%@`+") && !strings.Contains(s, ": ") && !strings.Contains(s, " #") && !strings.HasSuffix(s, ":")
}

// notNumeric reports whether s does not start as a number or a date does.
func notNumeric(s string) bool {
	return s[0] != '.' && (s[0] < '0' || s[0] > '9')
}

// notKeyword reports whether s is not one of the words a plain scalar reads
// as a boolean or as null.
func notKeyword(s string) bool {
	if s[0] >= utf8.RuneSelf {
		return true
	}
	switch strings.ToLower(s) {
	case "true", "false", "null", "~", "yes", "no", "on", "off":
		return false
	}
	return true
}
