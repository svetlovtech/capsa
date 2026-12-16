package okf

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// ChunkOptions bounds a chunk's size, in bytes of markdown.
type ChunkOptions struct {
	Min int
	Max int
}

// DefaultChunkOptions are the bounds the retrieval benchmark ran with.
func DefaultChunkOptions() ChunkOptions { return ChunkOptions{Min: 700, Max: 1400} }

// Chunk is a piece of a concept body, small enough to embed.
type Chunk struct {
	// Ord is the position of the chunk in the body, from 0.
	Ord int
	// Heading is the breadcrumb of the chunk's first section ("Parent > Child"); "" before the first heading.
	Heading string
	// Text is the chunk's markdown. The heading lines of the sections it holds after the first are kept.
	Text string
}

// Input is what gets embedded: the breadcrumb gives the chunk the context of its place in the document.
func (c Chunk) Input() string {
	if c.Heading == "" {
		return c.Text
	}
	return c.Heading + "\n" + c.Text
}

// ChunkBody splits a markdown body into chunks of Min..Max bytes along its ATX headings (a `#` inside
// a code fence is not one). Small sections are packed in document order until they reach Min; a long
// one is cut at paragraph boundaries outside code fences, an oversized paragraph at line boundaries.
// A rune is never cut: one wider than Max is a piece of its own, so a chunk may be wider than Max by
// less than one rune. Every line end is read as a line feed before anything is cut, so no chunk carries a
// carriage return.
func ChunkBody(body string, opt ChunkOptions) []Chunk {
	if opt.Min <= 0 || opt.Max <= opt.Min {
		opt = DefaultChunkOptions()
	}
	sections := SplitSections(normaliseLineEnds(body))
	pieces := make([]section, 0, len(sections.secs))
	for _, s := range sections.secs {
		pieces = append(pieces, splitLong(&s, opt.Max)...)
	}
	var out []Chunk
	var text, heading string
	for _, p := range pieces {
		if text != "" && chunkIsFull(text, p.text, opt) {
			out = append(out, Chunk{Ord: len(out), Heading: heading, Text: strings.TrimSpace(text)})
			text = ""
		}
		if text == "" {
			heading = strings.Join(p.breadcrumb, " > ")
			text = p.text
			continue
		}
		text += "\n\n" + joinedPiece(&p)
	}
	if text != "" {
		out = append(out, Chunk{Ord: len(out), Heading: heading, Text: strings.TrimSpace(text)})
	}
	return out
}

// normaliseLineEnds reads every line end of a text as a line feed, in one pass: a CRLF, and a lone
// carriage return — the line break of a body written on an old Mac or by a tool that writes bare returns.
// The pairs are not taken one at a time: of three returns before a line feed the first would stay on its
// line. A text without a carriage return is given back as it is.
func normaliseLineEnds(s string) string {
	next := strings.IndexByte(s, '\r')
	if next < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for next >= 0 {
		b.WriteString(s[:next])
		s = s[next:]
		if len(s) > 1 && s[1] == '\n' {
			s = s[1:]
		}
		b.WriteByte('\n')
		s = s[1:]
		next = strings.IndexByte(s, '\r')
	}
	b.WriteString(s)
	return b.String()
}

// chunkIsFull says a chunk being packed takes no more pieces: it has reached Min, or the next piece
// would push it past Max by more than half of Min — a cut fence tail is worth attaching, a paragraph is not.
func chunkIsFull(text, next string, opt ChunkOptions) bool {
	if len(text) >= opt.Min {
		return true
	}
	return len(text)+2+len(next) > opt.Max+opt.Min/2
}

// joinedPiece is a piece as it is appended to a chunk: a continuation of a cut section follows directly, and a section follows its heading line.
func joinedPiece(p *section) string {
	if p.continuation {
		return p.text
	}
	return p.headingLine() + "\n" + p.text
}

// section is one heading-delimited part of the body. continuation marks the pieces of a section cut
// because it exceeded Max. start and headingLen are the offset and the length of its heading line
// with its line break, 0 for the text before the first heading.
type section struct {
	level        int
	title        string
	breadcrumb   []string
	text         string
	continuation bool
	start        int
	headingLen   int
}

func (s *section) headingLine() string {
	return strings.Repeat("#", s.level) + " " + s.title
}

var (
	// atxHeading matches an ATX heading line as CommonMark defines one: one to six hashes, then a space
	// or a tab, then the rest of the line, taken with that space so the closing sequence is checked
	// against it. A line of hashes alone is not a heading.
	atxHeading = regexp.MustCompile(`^(#{1,6})([ \t].*)$`)
	// closingHashes is the optional closing sequence of a heading: a run of hashes that a space or a tab precedes; `## C#` has none.
	closingHashes = regexp.MustCompile(`[ \t]+#+$`)
)

// ATXHeading reads a heading line the way the chunker does: its level (1 to 6) and its text, without
// the hashes and without a closing sequence. A line that is not a heading answers false.
func ATXHeading(line string) (level int, title string, ok bool) {
	m := atxHeading.FindStringSubmatch(line)
	if m == nil {
		return 0, "", false
	}
	// The closing sequence may be followed by spaces or a tab.
	title = strings.TrimRight(m[2], " \t")
	title = strings.TrimSpace(closingHashes.ReplaceAllString(title, ""))
	return len(m[1]), title, true
}

// lineSpan is one line of a text as written; br is its line break's length, a carriage return included, 0 for a last line without one.
type lineSpan struct{ start, text, br int }

func lineSpans(s string) []lineSpan {
	var out []lineSpan
	for off := 0; off < len(s); {
		nl := strings.IndexByte(s[off:], '\n')
		if nl < 0 {
			return append(out, lineSpan{start: off, text: len(s) - off})
		}
		text := nl
		if nl > 0 && s[off+nl-1] == '\r' {
			text = nl - 1
		}
		out = append(out, lineSpan{start: off, text: text, br: nl + 1 - text})
		off += nl + 1
	}
	return out
}

// SplitSections cuts a markdown body, line feeds or CRLF and a byte order mark whatever it holds,
// at its ATX headings; a code fence keeps its `#` lines, and offsets are in bytes of the body given.
// The text before the first heading is a section with no breadcrumb.
func SplitSections(body string) *Outline {
	o := &Outline{length: len(body)}
	var (
		stack  []string
		cur    = -1 // index of the section being filled
		buf    []string
		fence  bool
		marker string
	)
	flush := func() {
		if cur < 0 && len(buf) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(buf, "\n"))
		if cur < 0 {
			o.secs = append(o.secs, section{text: text})
		} else {
			o.secs[cur].text = text
		}
		cur, buf = -1, nil
	}
	// The fence's own marker closes it; a `#` line inside a fence is code, not a heading.
	fenceStep := func(trimmed string) {
		switch {
		case !fence:
			fence, marker = true, trimmed[:3]
		case strings.HasPrefix(trimmed, marker):
			fence = false
		}
	}
	for _, span := range lineSpans(body) {
		line := body[span.start : span.start+span.text]
		trimmed := strings.TrimLeft(line, " ")
		if isFenceLine(trimmed) {
			fenceStep(trimmed)
		} else if !fence {
			if level, title, ok := ATXHeading(line); ok {
				flush()
				// The stack is cut to the parent's depth, then this heading is pushed.
				stack = append(stack[:min(level-1, len(stack))], title)
				o.secs = append(o.secs, section{level: level, title: title, breadcrumb: slices.Clone(stack),
					start: span.start, headingLen: span.text + span.br})
				cur = len(o.secs) - 1
				continue
			}
		}
		buf = append(buf, line)
	}
	flush()
	return o
}

// isFenceLine reports whether a line, trimmed of its leading spaces, opens or closes a code fence.
func isFenceLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
}

// Outline is a body cut at its headings by SplitSections: the one definition of a section that the
// chunker and every editor of a body share. The text before the first heading is a section of level 0.
type Outline struct {
	secs   []section
	length int
}

// Len is the number of sections, the text before the first heading included.
func (o *Outline) Len() int { return len(o.secs) }

// Section is one section of an Outline as a caller reads it.
type Section struct {
	// Level is 1 to 6, and 0 for the text before the first heading.
	Level int
	// Title is the heading's text, without hashes.
	Title string
	// Breadcrumb is the chain of headings from the document's top down to this one.
	Breadcrumb []string
	// Start is the byte offset of the heading line in the body, 0 for the text before the first heading.
	Start int
	// HeadingLen is the length of the heading line with its line break; 0 for the text before the first heading.
	HeadingLen int
}

// At returns section i.
func (o *Outline) At(i int) Section {
	s := o.secs[i]
	return Section{Level: s.level, Title: s.title, Breadcrumb: s.breadcrumb, Start: s.start, HeadingLen: s.headingLen}
}

// End is where the section's own text ends: at the next heading of any level, or at the end of the body.
func (o *Outline) End(i int) int {
	if i+1 < len(o.secs) {
		return o.secs[i+1].start
	}
	return o.length
}

// SubtreeEnd is where the section ends with everything under it: at the next heading of the same or a higher level, or at the end of the body.
func (o *Outline) SubtreeEnd(i int) int {
	for j := i + 1; j < len(o.secs); j++ {
		if o.secs[j].level > 0 && o.secs[j].level <= o.secs[i].level {
			return o.secs[j].start
		}
	}
	return o.length
}

// Breadcrumbs lists the headings of the body top to bottom, as a caller names them: "Parent > Child".
func (o *Outline) Breadcrumbs() []string {
	var out []string
	for _, s := range o.secs {
		if s.level > 0 {
			out = append(out, strings.Join(s.breadcrumb, " > "))
		}
	}
	return out
}

// Find returns the section a name addresses: a heading text, or a breadcrumb ("Parent > Child", or
// any end of it) when the same text appears more than once. Case and surrounding space do not count.
// A name that addresses several sections answers the first: an editor that must not guess asks FindAll.
func (o *Outline) Find(name string) (int, bool) {
	all := o.FindAll(name)
	if len(all) == 0 {
		return 0, false
	}
	return all[0], true
}

// FindAll lists every section a name addresses, in document order. A bare heading text addresses
// every section of that text; a breadcrumb addresses the sections whose breadcrumb ends with it.
// More than one is an ambiguous name: an editor refuses it and asks for "Parent > Child".
func (o *Outline) FindAll(name string) []int {
	want := strings.TrimSpace(name)
	if want == "" {
		return nil
	}
	for pass := range 2 {
		var out []int
		for i, s := range o.secs {
			if s.level == 0 {
				continue
			}
			if pass == 1 && strings.EqualFold(s.title, want) || pass == 0 && breadcrumbHasSuffix(s.breadcrumb, want) {
				out = append(out, i)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// breadcrumbHasSuffix reports whether want is the breadcrumb's chain of headings, or an end of it.
func breadcrumbHasSuffix(bc []string, want string) bool {
	for start := range bc {
		if strings.EqualFold(strings.Join(bc[start:], " > "), want) {
			return true
		}
	}
	return false
}

// DocumentLevel is the level a new section takes in a document: that of its top-level headings,
// except that one lone top-level heading is the title and a section goes under it. A body without
// headings takes a level-1 heading.
func (o *Outline) DocumentLevel() int {
	lowest, count, first := 0, 0, -1
	for i, s := range o.secs {
		switch {
		case s.level == 0:
		case lowest == 0 || s.level < lowest:
			lowest, count, first = s.level, 1, i
		case s.level == lowest:
			count++
		}
	}
	if lowest == 0 {
		return 1
	}
	if count == 1 && first <= 1 {
		return min(lowest+1, 6)
	}
	return lowest
}

// splitLong cuts a section that exceeds max at paragraph boundaries outside code fences; an oversized paragraph at line boundaries.
func splitLong(s *section, maxSize int) []section {
	if len(s.text) <= maxSize {
		return []section{*s}
	}
	var out []section
	var text string
	for _, para := range paragraphs(s.text) {
		for _, part := range cutParagraph(para, maxSize) {
			if text != "" && len(text)+2+len(part) > maxSize {
				out = append(out, s.with(text, true))
				text = ""
			}
			if text != "" {
				text += "\n\n"
			}
			text += part
		}
	}
	if text != "" {
		out = append(out, s.with(text, true))
	}
	if len(out) > 0 {
		out[0].continuation = false
	}
	return out
}

func (s *section) with(text string, continuation bool) section {
	c := *s
	c.text, c.continuation = text, continuation
	return c
}

// paragraphs splits text at blank lines outside code fences; a fenced block stays with the paragraph it follows.
func paragraphs(text string) []string {
	var (
		out    []string
		cur    []string
		fence  bool
		marker string
	)
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if !fence {
				fence, marker = true, trimmed[:3]
			} else if strings.HasPrefix(trimmed, marker) {
				fence = false
			}
		} else if !fence && strings.TrimSpace(line) == "" {
			if p := strings.TrimSpace(strings.Join(cur, "\n")); p != "" {
				out = append(out, p)
			}
			cur = nil
			continue
		}
		cur = append(cur, line)
	}
	if p := strings.TrimSpace(strings.Join(cur, "\n")); p != "" {
		out = append(out, p)
	}
	return out
}

// cutParagraph cuts a paragraph longer than max at line boundaries, and a single line at its last space before a rune boundary.
func cutParagraph(p string, maxSize int) []string {
	if len(p) <= maxSize {
		return []string{p}
	}
	var parts []string
	for line := range strings.SplitSeq(p, "\n") {
		for len(line) > maxSize {
			cut := lastSpaceBefore(line, maxSize)
			parts = append(parts, strings.TrimSpace(line[:cut]))
			line = strings.TrimSpace(line[cut:])
		}
		if line != "" {
			parts = append(parts, line)
		}
	}
	return parts
}

// lastSpaceBefore is where a line longer than maxSize is cut: before its last space under maxSize,
// else at maxSize stepped back to the start of the rune that holds it. When the step reaches the
// line's first byte, the bound leaves no start to cut at: the first rune is a piece of its own, cut
// at its width (an invalid byte is one byte), so a cut always consumes something and never splits a
// rune.
func lastSpaceBefore(s string, maxSize int) int {
	cut := strings.LastIndexByte(s[:maxSize], ' ')
	if cut <= 0 {
		cut = maxSize
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		if cut == 0 {
			_, cut = utf8.DecodeRuneInString(s)
		}
	}
	return cut
}
