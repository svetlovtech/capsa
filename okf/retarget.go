package okf

// A target rewritten in place: what the rename of a concept needs from the files that named it, and from its own file once
// its directory changes. Nothing here is parsed to be written back — a target is found where the file holds it and replaced
// there, and every other byte stays.

import (
	"regexp"
	"slices"
	"strings"
)

// TargetFunc answers what a target is written as from now on. It is given the target as the file holds it, without its
// anchor, and what it resolves to from the file's directory (ResolvePath). The first argument returned as it is leaves it.
type TargetFunc func(asWritten, resolved string, inBundle bool) string

// targetSpan is one target of a file: where it stands in the body and what it is written as now.
type targetSpan struct {
	start, end int
	text       string
}

// RewriteTargets rewrites in place the targets of a concept's file that target changes: every link of the body — an inline
// link's, never an image's — and every reference definition's, then superseded_by. A target's anchor, the text of a link, the
// line breaks and every other byte stay as the file holds them. How many targets changed is the second answer. A file that is
// not a concept, or a superseded_by that is not a plain scalar, is returned as it is.
func RewriteTargets(content, dir string, target TargetFunc) (out string, changed int) {
	out, n := rewriteBodyTargets(content, dir, target)
	if next := rewriteSuccessor(out, dir, target); next != out {
		return next, n + 1
	}
	return out, n
}

// RewriteLinks rewrites in place the targets of the links in a body that is not a whole file — a block carried from
// one document into another: every inline link's, never an image's, and every reference definition's, as
// RewriteTargets does a file's. The targets are read from dir, the directory of the document the block stood in; a
// target's anchor, the text of a link and every other byte stay. How many targets changed is the second answer.
func RewriteLinks(body, dir string, target TargetFunc) (out string, changed int) {
	return rewriteBodyLinks(body, dir, target)
}

// rewriteBodyTargets rewrites the targets of the links in the body of a concept's file.
func rewriteBodyTargets(content, dir string, target TargetFunc) (out string, changed int) {
	sp, ok := findFrontmatter(content)
	if !ok {
		return content, 0
	}
	body, changed := rewriteBodyLinks(content[sp.body:], dir, target)
	if changed == 0 {
		return content, 0
	}
	return content[:sp.body] + body, changed
}

// rewriteBodyLinks rewrites the targets of a body's links, in place and from the last span back.
func rewriteBodyLinks(body, dir string, target TargetFunc) (out string, changed int) {
	var edits []targetSpan
	take := func(start, end int, asWritten string) {
		path, anchor := cutAnchor(asWritten)
		resolved, inBundle := ResolvePath(dir, path)
		if next := target(path, resolved, inBundle); next != path {
			edits = append(edits, targetSpan{start: start, end: end, text: next + anchor})
		}
	}
	for _, m := range inlineLink.FindAllStringSubmatchIndex(body, -1) {
		if m[2] == m[3] { // the "!" of an image: it embeds an asset and is no link
			take(m[4], m[5], body[m[4]:m[5]])
		}
	}
	for _, m := range refDef.FindAllStringSubmatchIndex(body, -1) {
		take(m[2], m[3], body[m[2]:m[3]])
	}
	if len(edits) == 0 {
		return body, 0
	}
	slices.SortFunc(edits, func(a, b targetSpan) int { return a.start - b.start })
	kept, last := 0, 0
	for _, e := range edits {
		if e.start < last {
			continue // inside a target already taken: the outer one stands
		}
		edits[kept], last = e, e.end
		kept++
	}
	for _, e := range slices.Backward(edits[:kept]) {
		body = body[:e.start] + e.text + body[e.end:]
	}
	// The spans are applied from the last one back, so the ones before keep their offsets.
	return body, kept
}

// RemoveTargets removes from a concept's file the links whose target gone takes — every link of the body, as
// RewriteTargets finds them: gone is asked as a TargetFunc is, and a link whose target it answers other than as written
// leaves — an inline link's brackets and target go and its text stands, never an image's, and a reference definition's
// line goes with its line break. superseded_by and every other byte stay. How many links left is the second answer. A
// file that is not a concept is returned as it is.
func RemoveTargets(content, dir string, gone TargetFunc) (out string, removed int) {
	sp, ok := findFrontmatter(content)
	if !ok {
		return content, 0
	}
	body := content[sp.body:]
	type span struct{ start, end int }
	var edits []span
	take := func(start, end int, asWritten string) {
		path, _ := cutAnchor(asWritten)
		resolved, inBundle := ResolvePath(dir, path)
		if gone(path, resolved, inBundle) != path {
			edits = append(edits, span{start, end})
		}
	}
	for _, m := range inlineLink.FindAllStringSubmatchIndex(body, -1) {
		if m[2] == m[3] { // the "!" of an image: it embeds an asset and is no link
			take(m[0], m[1], body[m[4]:m[5]])
		}
	}
	for _, m := range refDef.FindAllStringSubmatchIndex(body, -1) {
		end := m[1]
		if nl := strings.IndexAny(body[end:], "\r\n"); nl >= 0 {
			if body[end+nl] == '\r' && end+nl+1 < len(body) && body[end+nl+1] == '\n' {
				nl++
			}
			end += nl + 1
		}
		take(m[0], end, body[m[2]:m[3]])
	}
	if len(edits) == 0 {
		return content, 0
	}
	slices.SortFunc(edits, func(a, b span) int { return a.start - b.start })
	kept, last := 0, 0
	for _, e := range edits {
		if e.start < last {
			continue // inside a link already taken: the outer one stands
		}
		edits[kept], last = e, e.end
		kept++
	}
	for _, e := range slices.Backward(edits[:kept]) {
		text := ""
		if i := strings.IndexByte(body[e.start:], '['); i >= 0 && i < e.end-e.start {
			if j := strings.IndexByte(body[e.start+i:], ']'); j >= 0 && e.start+i+j < e.end && body[e.start+i+j+1] == '(' {
				text = body[e.start+i+1 : e.start+i+j] // an inline link: its text stands
			}
		}
		body = body[:e.start] + text + body[e.end:]
	}
	return content[:sp.body] + body, kept
}

// cutAnchor divides a target as a file writes it: the path and the anchor with its "#", empty when there is none.
func cutAnchor(asWritten string) (path, anchor string) {
	if i := strings.IndexByte(asWritten, '#'); i >= 0 {
		return asWritten[:i], asWritten[i:]
	}
	return asWritten, ""
}

// rewriteSuccessor rewrites superseded_by when it is a plain scalar — quoted as the file quotes it or not — that target
// changes; the rest of the line, a comment included, stays.
func rewriteSuccessor(content, dir string, target TargetFunc) string {
	d := splitDocument([]byte(content))
	i := d.keyLine("superseded_by")
	if i == 0 {
		return content
	}
	m := keyValueLine("superseded_by").FindStringSubmatch(d.lines[i-1])
	if m == nil {
		return content
	}
	value, quote := unquoteScalar(m[2])
	resolved, inBundle := ResolvePath(dir, value)
	next := target(value, resolved, inBundle)
	if next == value {
		return content
	}
	lines := splitKeep(content)
	lines[i-1] = strings.TrimRight(m[1], " \t") + " " + quote + next + quote + m[3] + lineTerminator(lines[i-1])
	return strings.Join(lines, "")
}

// RewriteDependency rewrites in place what a task's DependsOnKey names as from, so that it names to: a scalar, an item of a
// block list or an item of a flow list, each in the form it was written — with or without ".md", with a leading slash or
// without, quoted as it was. The rest of the file stays byte for byte. How many values changed is the second answer; a task
// without the key, or with a value of another shape, is returned as it is.
func RewriteDependency(content, from, to string) (out string, changed int) {
	d := splitDocument([]byte(content))
	i := d.keyLine(DependsOnKey)
	if i == 0 {
		return content, 0
	}
	m := keyValueLine(DependsOnKey).FindStringSubmatch(d.lines[i-1])
	if m == nil {
		return content, 0
	}
	lines := splitKeep(content)
	if value := strings.TrimSpace(m[2]); value != "" {
		if next, n := rewriteFlow(value, from, to); n > 0 {
			lines[i-1] = m[1] + next + m[3] + lineTerminator(lines[i-1])
			changed += n
		}
	} else {
		for j := i; j < len(d.lines) && isDependencyItem(d.lines[j]); j++ {
			if item := dependencyItem.FindStringSubmatch(d.lines[j]); item != nil {
				if next := dependencyValue(item[2], from, to); next != item[2] {
					lines[j] = item[1] + next + item[3] + lineTerminator(lines[j])
					changed++
				}
			}
		}
	}
	if changed == 0 {
		return content, 0
	}
	return strings.Join(lines, ""), changed
}

// dependencyItem is an item of a block list: the dash, the value, and a comment after it.
var dependencyItem = regexp.MustCompile(`^([ \t]*-[ \t]*)(.*?)([ \t]+#.*)?$`)

// isDependencyItem says whether a frontmatter line is an item of the list above it.
func isDependencyItem(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "- ")
}

// dependencyValue answers what a dependency's value is written as when it names from: to in the form of the old one, quoted
// as it was. Any other value is returned as it is.
func dependencyValue(asWritten, from, to string) string {
	value, quote := unquoteScalar(asWritten)
	if id, ok := NormalizeDependency(value); !ok || id != from {
		return asWritten
	}
	return quote + inTheFormOf(value, to) + quote
}

// inTheFormOf writes to the way value writes a concept: with ".md" when value has it, with a leading slash when value has it.
func inTheFormOf(value, to string) string {
	out := to
	if strings.HasSuffix(value, ".md") {
		out += ".md"
	}
	if strings.HasPrefix(value, "/") {
		out = "/" + out
	}
	return out
}

// rewriteFlow rewrites the items of a flow list, `[a, b]`, that name from; the separators and the spaces between the items
// stay as they are.
func rewriteFlow(value, from, to string) (rewritten string, changed int) {
	if len(value) < 2 || value[0] != '[' {
		if next := dependencyValue(value, from, to); next != value {
			return next, 1
		}
		return value, 0
	}
	inner, at, changed := value[1:len(value)-1], 1, 0
	var spans []targetSpan
	for part := range strings.SplitSeq(inner, ",") {
		start := at + len(part) - len(strings.TrimLeft(part, " \t"))
		end := start + len(strings.TrimSpace(part))
		if next := dependencyValue(strings.TrimSpace(part), from, to); next != strings.TrimSpace(part) {
			spans = append(spans, targetSpan{start: start, end: end, text: next})
			changed++
		}
		at += len(part) + 1
	}
	for _, e := range slices.Backward(spans) {
		value = value[:e.start] + e.text + value[e.end:]
	}
	return value, changed
}

// unquoteScalar reads a scalar as the YAML reader would: the value between a pair of quotes, with the quote; else as written.
func unquoteScalar(s string) (value, quote string) {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1], s[:1]
	}
	return s, ""
}

// EncodeTarget writes a path the way §6 asks a target to be written: every byte that would end a link or read as an anchor —
// a space, a tab, a bracket, a "#", a "%" that is no escape, a control character — is percent-encoded, and a letter of any
// alphabet stays as it is. The result is a target the linter's link-encoding rule accepts and the parser's link reads whole.
func EncodeTarget(p string) string {
	var b strings.Builder
	b.Grow(len(p))
	for i := range len(p) {
		c := p[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~', c == '/', c >= 0x80:
			b.WriteByte(c)
		default:
			const hex = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}
