// Package okf is a consumer of Open Knowledge Format (OKF) v0.3 bundles.
//
// It implements the consumer side of the spec (SPEC.md §3–§6 and the consumer rules of §11.2): finding the
// concepts of a bundle, parsing a concept document (frontmatter + body) without ever rejecting unknown keys,
// resolving links and path fields, and deriving the trust tier and staleness the spec defines. Like the format
// it is minimally opinionated: only `type` is required; unknown types and extension keys are kept as they are.
//
// The words of the YAML parser are read in one place alone, YAMLReason: an error of a frontmatter that
// does not parse reaches a door with the parser's problem and never with the file's text.
package okf

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Status values of §5.4. An absent status is stable; any other value is kept
// raw and is not current knowledge.
const (
	StatusDraft      = "draft"
	StatusStable     = "stable"
	StatusDeprecated = "deprecated"
)

// Trust tiers of §5.3, lowest to highest.
const (
	TrustUnverified       = "unverified"
	TrustMachineConfirmed = "machine-confirmed"
	TrustHumanReviewed    = "human-reviewed"
)

// indexFile and logFile are the reserved filenames that are never concepts (§3.1): the index of the bundle root (§8.1) or of a directory, and the log.
const (
	indexFile = "index.md"
	logFile   = "log.md"
)

// reserved marks the filenames that are never concepts (§3.1).
var reserved = map[string]bool{indexFile: true, logFile: true}

// ErrNotConcept marks a Markdown file that is not a concept: no frontmatter or no `type` (§3.2 rule 2). It is not a bundle error: the file is skipped.
var ErrNotConcept = errors.New("okf: not a concept")

// Concept is one OKF concept document.
type Concept struct {
	// ID is the bundle-relative path without ".md": the concept id.
	ID string
	// Dir is the bundle-relative directory of the file; links and path fields without a leading "/" resolve from here (§6).
	Dir   string
	Type  string
	Title string
	// Description is the one-sentence summary of the frontmatter.
	Description string
	Tags        []string
	// Status is never empty: "stable" when absent; an unknown value is kept raw (§5.4) and is not current knowledge.
	Status string
	// StaleAfter is nil when absent or empty. StaleMalformed marks a value that did not parse: such a concept is never fresh (§5.5).
	StaleAfter     *time.Time
	StaleMalformed bool
	SupersededBy   string
	// Frontmatter holds every key as parsed, including unknown and `x-` keys.
	Frontmatter map[string]any
	// Generated is nil when the frontmatter has no `generated.by`.
	Generated *Event
	// Verified holds the events that have both `by` and `at`; a bare mapping is one event (§5.2).
	Verified []Event
	// Sources holds the entries that have a `resource` (§5.1).
	Sources []Source
	// Links are the link targets of the body, as written.
	Links []string
	// Body is the markdown after the frontmatter.
	Body string
	// Content is the whole file, for a 1:1 export.
	Content string
}

// Event is a `generated` or `verified` entry.
type Event struct {
	By    string
	At    time.Time
	HasAt bool
}

// Source is a `sources` entry.
type Source struct {
	Resource string
	ID       string
	Title    string
}

var (
	// inlineLink matches [text](target) and [text](target "title"). An image is matched too, with its "!" in
	// the first group, so that linksOf can leave it out: an embedded asset is not a link to a concept.
	inlineLink = regexp.MustCompile(`(!?)\[[^\]]*\]\(\s*([^)\s]+)(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)`)
	// refDef matches a reference-style definition, `[id]: target`; a footnote definition (`[^id]: text`) is not one.
	refDef = regexp.MustCompile(`(?m)^ {0,3}\[[^\]^][^\]]*\]:\s*(\S+)`)
)

// ParseConcept parses one concept document. id is the concept id (the bundle-relative path without ".md")
// and dir the bundle-relative directory of the file. ErrNotConcept is returned for a file that is not a concept;
// any other error is malformed frontmatter of a file that claims to be one.
func ParseConcept(id, dir string, content []byte) (*Concept, error) {
	raw := strings.TrimPrefix(string(content), "\ufeff")
	text := normaliseLineEnds(raw)
	// The file MUST start with a line that is exactly "---" (§4).
	front, body, ok := SplitFrontmatter(text)
	if !ok {
		return nil, ErrNotConcept
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(front.Text()), &fm); err != nil {
		return nil, fmt.Errorf("okf: %s: frontmatter: %w", id, err)
	}
	if typ, _ := fm["type"].(string); strings.TrimSpace(typ) == "" {
		return nil, ErrNotConcept
	}
	c := &Concept{
		ID:           id,
		Dir:          dir,
		Type:         strings.TrimSpace(str(fm["type"])),
		Title:        str(fm["title"]),
		Description:  str(fm["description"]),
		Tags:         strList(fm["tags"]),
		Status:       StatusStable,
		SupersededBy: str(fm["superseded_by"]),
		Frontmatter:  fm,
		Content:      raw,
	}
	if s := str(fm["status"]); s != "" {
		c.Status = s
	}
	if v, ok := fm["stale_after"]; ok && !isNull(v) {
		if t, ok := parseTime(v); ok {
			c.StaleAfter = &t
		} else {
			c.StaleMalformed = true
		}
	}
	c.Generated = eventOf(fm["generated"])
	c.Verified = eventsOf(fm["verified"])
	c.Sources = sourcesOf(fm["sources"])
	c.Body = body
	c.Links = linksOf(c.Body)
	return c, nil
}

// YAMLProblemMappingValues is the scanner's problem for a plain value that holds a colon-space: `title:
// one: two` reads the second colon as the start of a mapping. It is named here because a door adds a
// sentence to this problem alone.
const YAMLProblemMappingValues = "mapping values are not allowed in this context"

// yamlProblems are the problems the YAML scanner, parser and reader write, each a constant of go-yaml:
// a message that ends with one of them quotes nothing of the file. A problem built with a value — an
// anchor's name, a map key — is not here, so it never passes YAMLReason.
var yamlProblems = map[string]bool{
	"block sequence entries are not allowed in this context":       true,
	"control characters are not allowed":                           true,
	"could not find expected ':'":                                  true,
	"could not find expected directive name":                       true,
	"did not find expected ',' or ']'":                             true,
	"did not find expected ',' or '}'":                             true,
	"did not find expected '-' indicator":                          true,
	"did not find expected <document start>":                       true,
	"did not find expected <stream-start>":                         true,
	"did not find expected alphabetic or numeric character":        true,
	"did not find expected comment or line break":                  true,
	"did not find expected digit or '.' character":                 true,
	"did not find expected hexdecimal number":                      true,
	"did not find expected key":                                    true,
	"did not find expected node content":                           true,
	"did not find expected version number":                         true,
	"did not find expected whitespace":                             true,
	"did not find expected whitespace or line break":               true,
	"did not find the expected '>'":                                true,
	"expected low surrogate area":                                  true,
	"found a tab character that violates indentation":              true,
	"found a tab character where an indentation space is expected": true,
	"found an indentation indicator equal to 0":                    true,
	"found character that cannot start any token":                  true,
	"found duplicate %TAG directive":                               true,
	"found duplicate %YAML directive":                              true,
	"found extremely long version number":                          true,
	"found incompatible YAML document":                             true,
	"found invalid Unicode character escape code":                  true,
	"found undefined tag handle":                                   true,
	"found unexpected document indicator":                          true,
	"found unexpected end of stream":                               true,
	"found unexpected non-alphabetical character":                  true,
	"found unknown directive name":                                 true,
	"found unknown escape character":                               true,
	"incomplete UTF-16 character":                                  true,
	"incomplete UTF-16 surrogate pair":                             true,
	"incomplete UTF-8 octet sequence":                              true,
	"invalid Unicode character":                                    true,
	"invalid leading UTF-8 octet":                                  true,
	"invalid length of a UTF-8 sequence":                           true,
	"invalid trailing UTF-8 octet":                                 true,
	YAMLProblemMappingValues:                                       true,
	"mapping keys are not allowed in this context":                 true,
	"unexpected low surrogate area":                                true,
}

// yamlDepthProblem is the one problem go-yaml writes with a number in it: the depth it refused.
var yamlDepthProblem = regexp.MustCompile(`^exceeded max depth of \d+$`)

// yamlProblemPrefix cuts a parser's message to its problem: «yaml: », then «line N: » when the message
// names a line (the block's line, the first after `---` being 1).
var yamlProblemPrefix = regexp.MustCompile(`\Ayaml: (?:line \d+: )?`)

// YAMLReason answers why a frontmatter does not parse, in the parser's own words: the problem the
// scanner, the parser or the reader named — «mapping values are not allowed in this context» — without
// the «yaml: line N: » before it. The answer is empty for a *yaml.TypeError, whose message quotes a
// value of the file; for an error that is not the parser's; and for a parser's message built with a
// value of the file (an anchor's name). The file's text never enters the answer: a door prints it
// beside the path, or a finding's line, and nothing else of the parser's message is read anywhere.
func YAMLReason(err error) string {
	if _, isType := errors.AsType[*yaml.TypeError](err); err == nil || isType {
		return ""
	}
	// The parser's message may stand under a wrap («okf: id: frontmatter: yaml: …»): its own word is read.
	at := strings.LastIndex(err.Error(), "yaml: ")
	if at < 0 {
		return ""
	}
	msg := err.Error()[at:]
	// The pattern is anchored: a match starts the message, or there is none.
	loc := yamlProblemPrefix.FindStringIndex(msg)
	if loc == nil {
		return ""
	}
	problem := msg[loc[1]:]
	if !yamlProblems[problem] && !yamlDepthProblem.MatchString(problem) {
		return ""
	}
	return problem
}

// Frontmatter is the frontmatter block of a concept file, cut the way a writer needs it: the two delimiter lines and the lines between them, each with the line break it was written with.
type Frontmatter struct {
	// Open is the opening line, "---" with its line break; a byte order mark before it stays in front of it, as the file was written.
	Open string
	// Lines are the lines between the delimiters, each ending with its own line break.
	Lines []string
	// Close is the closing line, "---" with its line break when the file has one after it.
	Close string
}

// String is the block as the file holds it, byte for byte.
func (f Frontmatter) String() string {
	return f.Open + strings.Join(f.Lines, "") + f.Close
}

// Text is the block as a YAML reader wants it: the lines between the delimiters, each ending with a line feed.
func (f Frontmatter) Text() string {
	var b strings.Builder
	for _, l := range f.Lines {
		b.WriteString(strings.TrimSuffix(strings.TrimSuffix(l, "\n"), "\r"))
		b.WriteByte('\n')
	}
	return b.String()
}

// SplitFrontmatter divides a concept file into its frontmatter block and the body that follows it, both as
// the file holds them: line feeds, CRLF line breaks and a byte order mark stay where they are, so a writer that
// changes one line can put everything else back byte for byte. ok is false for a file that is not a concept (§4):
// no first line that is exactly "---", or a block that never closes. This is the one definition of where the
// block ends: the parser, the linter, the fixers and every writer of the service go through it.
func SplitFrontmatter(content string) (front Frontmatter, body string, ok bool) {
	sp, ok := findFrontmatter(content)
	if !ok {
		return Frontmatter{}, "", false
	}
	lines := splitKeep(content[:sp.body])
	front = Frontmatter{Open: lines[0], Close: lines[len(lines)-1]}
	if len(lines) > 2 {
		front.Lines = lines[1 : len(lines)-1]
	}
	return front, content[sp.body:], true
}

// fmSpan is where the frontmatter block of a file is, in bytes of the text: after the byte order mark, past the opening line, at the closing line, and where the body starts.
type fmSpan struct{ bom, open, closeAt, body int }

// findFrontmatter locates the frontmatter block of a file as written (§4): a byte order mark, a first line
// that is exactly "---", and the next line that is exactly "---" again. A carriage return before the line feed is
// not part of a line. ok is false when the block does not close; open is then past the opening line when the file has one, and 0 when it has none.
func findFrontmatter(s string) (sp fmSpan, ok bool) {
	if strings.HasPrefix(s, "\ufeff") {
		sp.bom = len("\ufeff")
	}
	rest := s[sp.bom:]
	switch {
	case strings.HasPrefix(rest, "---\n"):
		sp.open = sp.bom + len("---\n")
	case strings.HasPrefix(rest, "---\r\n"):
		sp.open = sp.bom + len("---\r\n")
	default:
		return sp, false
	}
	off := sp.open
	for {
		nl := strings.IndexByte(s[off:], '\n')
		line := s[off:]
		if nl >= 0 {
			line = s[off : off+nl]
		}
		if strings.TrimSuffix(line, "\r") == "---" {
			sp.closeAt = off
			sp.body = len(s)
			if nl >= 0 {
				sp.body = off + nl + 1
			}
			return sp, true
		}
		if nl < 0 {
			return sp, false
		}
		off += nl + 1
	}
}

// splitKeep cuts s at its line feeds and keeps them: every piece but the last ends with "
// ".
func splitKeep(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return append(out, s)
		}
		out, s = append(out, s[:i+1]), s[i+1:]
	}
	return out
}

// ConceptID turns a bundle-relative file path into a concept id: the path without its ".md" suffix. A path outside the bundle yields "".
func ConceptID(rel string) string {
	if strings.HasPrefix(rel, "../") || rel == ".." || strings.HasPrefix(rel, "/") {
		return ""
	}
	return strings.TrimSuffix(filepathSlash(rel), ".md")
}

// IsConceptFile reports whether the bundle-relative path may hold a concept: a Markdown file that is not reserved and not under a dot-path (§3.2).
func IsConceptFile(rel string) bool {
	rel = filepathSlash(rel)
	for part := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	base := path.Base(rel)
	return strings.HasSuffix(strings.ToLower(base), ".md") && !reserved[strings.ToLower(base)]
}

// ResolvePath resolves a link target or a path field value (§6): an absolute URL stays external, "/x" resolves
// from the bundle root, anything else from the directory of the file. The result is a clean slash-separated bundle
// path. inBundle is false for a value that is empty or escapes the bundle root: a consumer must not read it from the file system.
func ResolvePath(fileDir, target string) (p string, inBundle bool) {
	t, _, _ := strings.Cut(target, "#")
	t = strings.TrimSpace(t)
	if t == "" || strings.HasPrefix(t, "//") {
		return "", false
	}
	if u, err := url.Parse(t); err == nil && u.Scheme != "" {
		return "", false
	}
	u, err := url.PathUnescape(t)
	if err != nil {
		return "", false
	}
	t = strings.ReplaceAll(u, "\\", "/")
	if strings.HasPrefix(t, "/") {
		p = strings.TrimPrefix(path.Clean("/"+t), "/")
	} else {
		p = path.Clean(path.Join(fileDir, t))
	}
	if escapesRoot(p) {
		return "", false
	}
	return p, true
}

// escapesRoot reports whether a cleaned bundle path is not a path inside the bundle: empty, the root itself, or a path above it.
func escapesRoot(p string) bool {
	return p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../")
}

// TrustTier derives the trust tier from the CURRENT verification events only: an event is current when its
// `at` is not before `generated.at`, or when there is no `generated.at` (§5.3).
func (c *Concept) TrustTier() string {
	var generated time.Time
	hasGenerated := c.Generated != nil && c.Generated.HasAt
	if hasGenerated {
		generated = c.Generated.At
	}
	human, machine := false, false
	for _, e := range c.Verified {
		if !e.isCurrentAt(generated, hasGenerated) {
			continue
		}
		if strings.HasPrefix(e.By, "human:") {
			human = true
		} else {
			machine = true
		}
	}
	switch {
	case human:
		return TrustHumanReviewed
	case machine:
		return TrustMachineConfirmed
	default:
		return TrustUnverified
	}
}

// isCurrentAt reports whether a verification event is current (§5.3): it has an `at`, and that is not before the generated time, when the concept has one.
func (e Event) isCurrentAt(generated time.Time, hasGenerated bool) bool {
	return e.HasAt && (!hasGenerated || !e.At.Before(generated))
}

// IsStale reports the staleness decision of §5.5: a concept is stale when now >= stale_after, and a stale_after that did not parse is never fresh.
func (c *Concept) IsStale(now time.Time) bool {
	if c.StaleMalformed {
		return true
	}
	return c.StaleAfter != nil && !now.Before(*c.StaleAfter)
}

// IsCurrent reports whether the concept belongs to current knowledge: draft and stable do, deprecated and unknown statuses do not (§5.4).
func (c *Concept) IsCurrent() bool {
	return c.Status == StatusStable || c.Status == StatusDraft
}

// DocumentType is the type WrapDocument gives a plain markdown file.
const DocumentType = "Document"

// AssetType is the type of an asset: a file of a bundle whose text's chunks and vectors are a concept's and
// whose bytes live in a file store (docs/files.md). An asset is current knowledge as a Document is: the
// searches find it and memory_list lists it.
const AssetType = "Asset"

// WrapDocument turns a plain markdown file (no OKF frontmatter) into a concept: frontmatter with a type, a
// title from the first ATX heading (or the path), a description from the first prose line, and `generated` by
// the importing process. Such a concept is a projection of a document that is not maintained as OKF (a README,
// an AGENTS.md) and keeps the file's own text untouched below the frontmatter. The body is the file as it is.
func WrapDocument(id, dir string, raw []byte, now time.Time) *Concept {
	text := strings.TrimPrefix(string(raw), "\ufeff")
	title := path.Base(id)
	for _, s := range SplitSections(normaliseLineEnds(text)).secs {
		if len(s.breadcrumb) > 0 {
			title = strings.Join(s.breadcrumb, " > ")
			break
		}
	}
	fm := map[string]any{
		"type":            DocumentType,
		"title":           title,
		"description":     FirstProseLine(text),
		"status":          StatusStable,
		"generated":       map[string]any{"by": "process:memory-import", "at": now.UTC().Format(time.RFC3339)},
		"x-memory-source": id + ".md",
	}
	head, _ := yaml.Marshal(fm)
	content := "---\n" + string(head) + "---\n\n" + strings.TrimPrefix(text, "\n")
	c, err := ParseConcept(id, dir, []byte(content))
	if err != nil {
		// A synthesized frontmatter with plain values cannot fail to parse.
		panic("okf: wrap document: " + err.Error())
	}
	return c
}

// SourceSHAKey and SourceReaderKey are a Document's keys for the file its text was read from: the SHA-256 of
// the source's bytes as they were stored, and the name of the reader that made the text. A source comes back
// by its hash; the two are what ties a Document to its file.
const (
	SourceSHAKey    = "x-capsa-source-sha256"
	SourceReaderKey = "x-capsa-source-reader"
)

// FileReader is what `generated.by` names when a Document was made from a file's text: the door that stored the
// file, never a model.
const FileReader = "process:file"

// AssetSHAKey, AssetMimeKey and AssetSourceKey are an asset's keys for the file it is: the SHA-256 of the bytes
// a file store holds, the media type the reader of them named, and who wrote the row — upload, or connection.
// The Document's keys are the model; the facts the worker asks by stand in the table of the assets.
const (
	AssetSHAKey    = "x-capsa-asset-sha256"
	AssetMimeKey   = "x-capsa-asset-mime"
	AssetSourceKey = "x-capsa-asset-source"
)

// AssetUpload and AssetConnection name who wrote an asset's row, as AssetSourceKey carries it.
const (
	AssetUpload     = "upload"
	AssetConnection = "connection"
)

// WrapAsset turns a file's text — as a reader answers it, empty for a picture — into an asset: a concept of the
// type Asset, a title, a description from the first prose line, and the file's facts in the frontmatter. The
// concept's text is the file's; its bytes are a file store's, never the database's.
func WrapAsset(id, dir, title, text, sha256, mediaType, source string) *Concept {
	if title == "" {
		title = path.Base(id)
	}
	fm := map[string]any{
		"type":         AssetType,
		"title":        title,
		"description":  FirstProseLine(text),
		"status":       StatusStable,
		AssetSHAKey:    sha256,
		AssetMimeKey:   mediaType,
		AssetSourceKey: source,
	}
	head, _ := yaml.Marshal(fm)
	content := "---\n" + string(head) + "---\n\n" + strings.TrimPrefix(normaliseLineEnds(text), "\n")
	c, err := ParseConcept(id, dir, []byte(content))
	if err != nil {
		// A synthesized frontmatter with plain values cannot fail to parse.
		panic("okf: wrap asset: " + err.Error())
	}
	return c
}

// WrapSource turns a document's text — as a reader answers it — into a Document, as WrapDocument does a plain
// file's: a title, a description from the first prose line, `generated` by the door that stored the file, and
// the source's hash and the reader's name in the frontmatter. The text is the body as it is. An empty title is
// the path's base.
func WrapSource(id, dir, title, text, sha256, reader string, now time.Time) *Concept {
	if title == "" {
		title = path.Base(id)
	}
	fm := map[string]any{
		"type":          DocumentType,
		"title":         title,
		"description":   FirstProseLine(text),
		"status":        StatusStable,
		"generated":     map[string]any{"by": FileReader, "at": now.UTC().Format(time.RFC3339)},
		SourceSHAKey:    sha256,
		SourceReaderKey: reader,
	}
	head, _ := yaml.Marshal(fm)
	content := "---\n" + string(head) + "---\n\n" + strings.TrimPrefix(normaliseLineEnds(text), "\n")
	c, err := ParseConcept(id, dir, []byte(content))
	if err != nil {
		// A synthesized frontmatter with plain values cannot fail to parse.
		panic("okf: wrap source: " + err.Error())
	}
	return c
}

// FirstProseLine is the first line of the body that reads as text: not blank, not a heading, not a table
// row, not an image, not inside a fence; the list's and the quote's markers are trimmed, and the line is cut
// to 200 runes. Three things read it: WrapDocument and WrapSource write it as a description, the linter's
// fix offers it as one, and a read shows it in place of a description the frontmatter has none of. A body
// with no line of prose answers "".
func FirstProseLine(text string) string {
	inFence := false
	for line := range strings.SplitSeq(normaliseLineEnds(text), "\n") {
		t := strings.TrimSpace(line)
		if isFenceLine(t) {
			inFence = !inFence
			continue
		}
		if inFence || !isProseLine(t) {
			continue
		}
		t = strings.TrimLeft(t, ">-*0123456789. ")
		if t == "" {
			continue
		}
		r := []rune(t)
		if len(r) > 200 {
			r = r[:200]
		}
		return string(r)
	}
	return ""
}

// isProseLine reports whether a trimmed line is not blank and not a heading, a table row or an image: what is left may be prose.
func isProseLine(t string) bool {
	return t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "|") && !strings.HasPrefix(t, "![")
}

func linksOf(body string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, m := range inlineLink.FindAllStringSubmatch(body, -1) {
		if m[1] == "" {
			add(m[2]) // an image (m[1] == "!") embeds an asset: it is no link
		}
	}
	for _, m := range refDef.FindAllStringSubmatch(body, -1) {
		add(m[1])
	}
	return out
}

// eventOf reads a single `{ by, at }` mapping; `by` is required.
func eventOf(v any) *Event {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	by := str(m["by"])
	if by == "" {
		return nil
	}
	e := &Event{By: by}
	if t, ok := parseTime(m["at"]); ok {
		e.At, e.HasAt = t, true
	}
	return e
}

// listOf applies §11.2 rule 2 to a list field: a list is itself, a bare mapping is a list of one item, anything else is no list.
func listOf(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case map[string]any:
		return []any{t}
	}
	return nil
}

// eventsOf reads the `verified` events (§5.2): an entry without both `by` and `at` is ignored (§11.2 rule 3).
func eventsOf(v any) []Event {
	var out []Event
	for _, it := range listOf(v) {
		if e := eventOf(it); e != nil && e.HasAt {
			out = append(out, *e)
		}
	}
	return out
}

// sourcesOf reads the `sources` entries that carry a `resource` (§5.1).
func sourcesOf(v any) []Source {
	var out []Source
	for _, it := range listOf(v) {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if r := str(m["resource"]); r != "" {
			out = append(out, Source{Resource: r, ID: str(m["id"]), Title: str(m["title"])})
		}
	}
	return out
}

// parseTime accepts a YAML-native timestamp and the two RFC 3339 forms of §5: a date-time, or a full-date (the start of that day in UTC).
func parseTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t, true
	case string:
		s := strings.TrimSpace(t)
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
			if parsed, err := time.Parse(layout, s); err == nil {
				return parsed, true
			}
		}
	}
	return time.Time{}, false
}

// strList applies §11.2 rule 2: a list field accepts one item as a list of one; a scalar `tags` value is one tag and is never split at commas.
func strList(v any) []string {
	var out []string
	switch t := v.(type) {
	case []any:
		for _, it := range t {
			if s := str(it); s != "" {
				out = append(out, s)
			}
		}
	case string:
		if t != "" {
			out = []string{t}
		}
	}
	return out
}

func str(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// isNull applies §11.2 rule 1: a null value and an empty string are the same as an absent key.
func isNull(v any) bool { return v == nil || v == "" }

func filepathSlash(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}
