package okf

import (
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
	// Heading is the breadcrumb of the chunk's first section
	// ("Parent > Child"); "" for the text before the first heading.
	Heading string
	// Text is the markdown of the chunk. The heading lines of the sections
	// it holds after the first are kept, so they keep their context.
	Text string
}

// Input is what gets embedded: the breadcrumb gives the chunk the context
// of its place in the document.
func (c Chunk) Input() string {
	if c.Heading == "" {
		return c.Text
	}
	return c.Heading + "\n" + c.Text
}

// ChunkBody splits a markdown body into pieces of Min..Max bytes along its ATX
// headings (a `#` inside a code fence is not a heading). Small sections are
// packed together in document order until they reach Min; a section longer
// than Max is cut at paragraph boundaries outside code fences, and a single
// oversized paragraph at line boundaries. Every chunk carries the breadcrumb
// of its first section.
func ChunkBody(body string, opt ChunkOptions) []Chunk {
	if opt.Min <= 0 || opt.Max <= opt.Min {
		opt = DefaultChunkOptions()
	}
	sections := splitSections(strings.ReplaceAll(body, "\r\n", "\n"))
	pieces := make([]section, 0, len(sections))
	for _, s := range sections {
		pieces = append(pieces, splitLong(s, opt.Max)...)
	}
	var out []Chunk
	var text, heading string
	// A chunk still under Min takes the next piece unless that would push it
	// past Max by more than half of Min: a cut fence tail of a few bytes is
	// worth attaching, a whole paragraph is not.
	slack := opt.Min / 2
	for _, p := range pieces {
		if text != "" && (len(text) >= opt.Min || len(text)+2+len(p.text) > opt.Max+slack) {
			out = append(out, Chunk{Ord: len(out), Heading: heading, Text: strings.TrimSpace(text)})
			text = ""
		}
		if text == "" {
			heading = strings.Join(p.breadcrumb, " > ")
			text = p.text
			continue
		}
		if p.continuation {
			text += "\n\n" + p.text
		} else {
			text += "\n\n" + p.headingLine() + "\n" + p.text
		}
	}
	if text != "" {
		out = append(out, Chunk{Ord: len(out), Heading: heading, Text: strings.TrimSpace(text)})
	}
	return out
}

// section is one heading-delimited part of the body; continuation marks the
// pieces of a section that was cut because it exceeded Max.
type section struct {
	level        int
	title        string
	breadcrumb   []string
	text         string
	continuation bool
}

func (s section) headingLine() string {
	return strings.Repeat("#", s.level) + " " + s.title
}

// splitSections cuts the body at its ATX headings. Text before the first
// heading is a section with no breadcrumb; a code fence keeps its `#` lines.
func splitSections(body string) []section {
	var (
		out    []section
		stack  []string
		cur    *section
		buf    []string
		fence  bool
		marker string
	)
	flush := func() {
		if cur == nil && len(buf) == 0 {
			return
		}
		s := section{text: strings.TrimSpace(strings.Join(buf, "\n"))}
		if cur != nil {
			s = *cur
			s.text = strings.TrimSpace(strings.Join(buf, "\n"))
		}
		out = append(out, s)
		cur, buf = nil, nil
	}
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if !fence {
				fence, marker = true, trimmed[:3]
			} else if strings.HasPrefix(trimmed, marker) {
				fence = false
			}
		} else if !fence {
			if m := atxHeading.FindStringSubmatch(line); m != nil {
				flush()
				level := len(m[1])
				if level-1 <= len(stack) {
					stack = stack[:level-1]
				}
				stack = append(stack, m[2])
				cur = &section{level: level, title: m[2], breadcrumb: slices.Clone(stack)}
				continue
			}
		}
		buf = append(buf, line)
	}
	flush()
	return out
}

// splitLong cuts a section that exceeds max at paragraph boundaries outside
// code fences; one oversized paragraph is cut at line boundaries.
func splitLong(s section, maxSize int) []section {
	if len(s.text) <= maxSize {
		return []section{s}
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

func (s section) with(text string, continuation bool) section {
	s.text, s.continuation = text, continuation
	return s
}

// paragraphs splits text at blank lines outside code fences; a fenced block
// stays with the paragraph it follows.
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

// cutParagraph cuts a paragraph longer than max at line boundaries, and a
// single line longer than max at its last space before a rune boundary.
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

func lastSpaceBefore(s string, maxSize int) int {
	cut := strings.LastIndexByte(s[:maxSize], ' ')
	if cut <= 0 {
		cut = maxSize
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
	}
	return cut
}
