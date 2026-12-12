package obsidian

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// rewriter walks the text of one note outside its code: fenced blocks and inline code are left as they are.
type rewriter struct {
	ix *Index
	st *Stats
	// tags are the tags the note's body held, each once.
	tags map[string]bool
}

// body rewrites a note's text line by line.
func (r *rewriter) body(text string) string {
	if !strings.Contains(text, "[[") && !strings.Contains(text, "#") {
		return text
	}
	var b strings.Builder
	var fence struct {
		open bool
		c    byte
		n    int
	}
	for _, whole := range strings.SplitAfter(text, "\n") {
		line := strings.TrimSuffix(whole, "\n")
		body := strings.TrimSuffix(line, "\r")
		t := strings.TrimLeft(body, " ")
		switch {
		case fence.open:
			b.WriteString(line)
			if len(body)-len(t) <= 3 && closesFence(t, fence.c, fence.n) {
				fence.open = false
			}
		case len(body)-len(t) <= 3 && opensFence(t, &fence.c, &fence.n):
			fence.open = true
			b.WriteString(line)
		default:
			b.WriteString(r.line(body))
			b.WriteString(line[len(body):])
		}
		if whole != line {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// line rewrites one line outside code: a wikilink becomes a link, an embed a link, a tag is taken out.
func (r *rewriter) line(s string) string {
	var b strings.Builder
	// labelEnd is where the label of a Markdown link ends — none is open while it is zero.
	labelEnd := 0
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\\':
			// An escaped character is text: `\[\[` and `\#` are none of what this rewrites.
			if i+1 < len(s) {
				b.WriteString(s[i : i+2])
				i += 2
			} else {
				b.WriteByte(c)
				i++
			}
		case c == '`':
			n := runLen(s, i, '`')
			end := i + n
			if j := strings.Index(s[end:], s[i:end]); j >= 0 {
				end += j + n
			} else {
				end = len(s)
			}
			b.WriteString(s[i:end])
			i = end
		case strings.HasPrefix(s[i:], "[["), strings.HasPrefix(s[i:], "![["):
			inner, width, ok := wikilinkAt(s, i)
			if !ok {
				b.WriteByte(c)
				i++
				continue
			}
			out := r.link(inner)
			if out == "" {
				b.WriteString(s[i : i+width]) // unresolved: as written
			} else {
				b.WriteString(out)
			}
			i += width
		case c == '[':
			// The label of a Markdown link is no tag's: what a conversion wrote for an alias —
			// "[Note #abc](/Note.md#abc)" — must read the same by the next conversion.
			if i >= labelEnd {
				labelEnd = i + linkLabel(s, i)
			}
			b.WriteByte(c)
			i++
		case c == '#' && tagStart(s, i) && i >= labelEnd:
			tag, n := tagAt(s[i+1:])
			if n == 0 {
				b.WriteByte(c)
				i++
				continue
			}
			r.tags[tag] = true
			r.st.TagsMoved++
			i += 1 + n
			// The space the tag leaves behind is not doubled and does not trail.
			last := byte(0)
			if b.Len() > 0 {
				last = b.String()[b.Len()-1]
			}
			switch {
			case i < len(s) && s[i] == ' ' && (last == ' ' || b.Len() == 0):
				i++
			case i >= len(s) && last == ' ':
				out := b.String()
				b.Reset()
				b.WriteString(out[:len(out)-1])
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// link is the OKF link a wikilink becomes: "[label](path)" from the bundle root, the path percent-encoded.
// It answers "" for a link left as written. An embed (`![[file]]`) is the same link.
func (r *rewriter) link(inner string) string {
	target, alias := splitAlias(inner)
	name, anchor, _ := strings.Cut(target, "#")
	p, ambiguous, ok := r.ix.Resolve(name)
	if !ok {
		r.st.LinksUnresolved++
		return ""
	}
	r.st.LinksResolved++
	if ambiguous {
		r.st.LinksAmbiguous++
	}
	markdown := strings.EqualFold(path.Ext(p), ".md")
	href := "/" + escape(p, true)
	if markdown {
		href = "/" + escape(strings.TrimSuffix(p, ".md"), true) + ".md"
	} else {
		r.st.Attachments++
	}
	if markdown && anchor != "" && !strings.HasPrefix(anchor, "^") {
		// A block's id is no anchor in OKF: the link goes to the note, the id stays in the label.
		href += "#" + escape(anchor, false)
	}
	label := alias
	if label == "" {
		label = target
	}
	return "[" + label + "](" + href + ")"
}

// linkLabel is how many bytes the label of a Markdown link takes from its "[", through its "]"; zero when
// i is none — the "]" must have "(" after it.
func linkLabel(s string, i int) int {
	j := strings.IndexByte(s[i+1:], ']')
	if j < 0 || !strings.HasPrefix(s[i+1+j:], "](") {
		return 0
	}
	return j + 2
}

// splitAlias divides the inside of a wikilink at its `|`, the form a table writes as `\|` too.
func splitAlias(inner string) (target, alias string) {
	k := strings.IndexByte(inner, '|')
	if k < 0 {
		return strings.TrimSpace(inner), ""
	}
	cut := k
	if k > 0 && inner[k-1] == '\\' {
		cut--
	}
	return strings.TrimSpace(inner[:cut]), strings.TrimSpace(inner[k+1:])
}

// wikilinkAt reads the wikilink that starts at i: the text between its brackets and its width in bytes.
// ok is false when the brackets do not close, or hold a bracket: that is text.
func wikilinkAt(s string, i int) (inner string, width int, ok bool) {
	start := i + 2
	if s[i] == '!' {
		start++
	}
	j := strings.Index(s[start:], "]]")
	if j < 0 || strings.ContainsAny(s[start:start+j], "[]") {
		return "", 0, false
	}
	return s[start : start+j], start + j + 2 - i, true
}

// tagStart reports whether a `#` at i may open a tag: at the start of the line, or after whitespace. A tag
// inside a word is none.
func tagStart(s string, i int) bool {
	if i == 0 {
		return true
	}
	return s[i-1] == ' ' || s[i-1] == '\t'
}

// tagAt reads the tag that follows a `#`: n is its width in bytes, zero when the text is no tag. A tag is
// letters, digits, `_`, `-` and `/`; it starts with a letter, a digit or `_`, and holds a character that is
// not a digit.
func tagAt(rest string) (tag string, n int) {
	hasLetter, first := false, true
	for n < len(rest) {
		c, size := utf8.DecodeRuneInString(rest[n:])
		if c == utf8.RuneError && size <= 1 {
			break
		}
		letter, ok := tagRune(c)
		if !ok || (first && c == '/') {
			break
		}
		first, hasLetter = false, hasLetter || letter
		n += size
	}
	for n > 0 && rest[n-1] == '/' {
		n--
	}
	if n == 0 || !hasLetter {
		return "", 0
	}
	return rest[:n], n
}

// tagRune says whether a character may be in a tag, and whether it is one that is not a digit.
func tagRune(c rune) (letter, ok bool) {
	switch {
	case unicode.IsLetter(c), c == '_', c == '-':
		return true, true
	case unicode.IsDigit(c), c == '/':
		return false, true
	}
	return false, false
}

// escape percent-encodes a path, segment by segment, and an anchor: every byte that is not a letter, a digit
// or `-_.~`, and `/` when slash is set. The consumer's link carries no space.
func escape(s string, slash bool) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~':
			b.WriteByte(c)
		case c == '/' && slash:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// runLen is how many times c repeats from i.
func runLen(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// opensFence reports whether a line opens a code fence and says of which character and how long.
func opensFence(t string, c *byte, n *int) bool {
	if len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return false
	}
	*c, *n = t[0], runLen(t, 0, t[0])
	return *n >= 3
}

// closesFence reports whether a line closes the fence that is open: the same character, as long, and nothing
// after it but whitespace.
func closesFence(t string, c byte, n int) bool {
	if t == "" || t[0] != c || runLen(t, 0, c) < n {
		return false
	}
	return strings.TrimSpace(t) == t[:runLen(t, 0, c)]
}
