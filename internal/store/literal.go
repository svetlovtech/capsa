package store

import (
	"strings"
)

// The literal search (memory_grep): the lines of a bundle's concepts that
// hold a string as written. No ranking and no model: the engine's grep step
// names the chunks (a literal — never a regular expression), and the lines
// are taken here, from each chunk's text, with their context. A literal
// match has no status: a concept is matched current or not, like every
// concept the token may read.

// LiteralQuery is what a literal search asks.
type LiteralQuery struct {
	// Needle is the string as written, 1–256 characters.
	Needle string
	// IgnoreCase folds the case of both sides.
	IgnoreCase bool
	// Context is the number of lines before and after each match, 0–5.
	Context int
}

// LiteralMatch is one line of a concept that holds the needle.
type LiteralMatch struct {
	Path string
	// Line is the line's number in the concept's content, from 1.
	Line int
	// Text is the line, without its line break.
	Text   string
	Before []string
	After  []string

	// chunk is the match's chunk in the page's: what places it in the
	// concept (placeLiteral).
	chunk int
}

// literalChunk is a chunk the engine named: enough to place its lines.
type literalChunk struct {
	Key  string // the concept's: the bundle's slug and the path
	Path string
	Ord  int
	Text string
}

// literalPos is where a page stopped: a chunk, by its concept's key and its
// place, and how many of its matching lines were shown. A zero value is the
// start.
type literalPos struct {
	Key   string
	Ord   int
	Lines int
}

// holds reports whether the line has the needle, as the query folds. The
// folding is Go's lower-casing: a line the engine's case folding matched and
// this does not is a chunk with no line — never a wrong one.
func (q LiteralQuery) holds(line string) bool {
	if !q.IgnoreCase {
		return strings.Contains(line, q.Needle)
	}
	return strings.Contains(strings.ToLower(line), strings.ToLower(q.Needle))
}

// linesOf is the text's lines, a line break at its end making no empty last
// line.
func linesOf(text string) []string {
	lines := strings.Split(text, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// cutLiteral takes at most limit matching lines out of the chunks the engine
// named, in the order given — the concept's key, then the chunk's place.
// skip is where a cursor continues, and chunks start there — the chunk it
// names is the first, none before it: the matching lines of that chunk are
// dropped up to its count. A page that stopped at the limit answers more,
// and pos where to continue: the chunk of the last line shown and the count
// of its matching lines shown. A page that ran through every chunk answers
// the position after the last of them, and no more: whether the engine has
// chunks beyond these is the caller's (the request takes one extra).
func cutLiteral(chunks []literalChunk, q LiteralQuery, skip literalPos, limit int) (out []LiteralMatch, pos literalPos, more bool) {
	shown := make([]int, len(chunks)) // the matching lines shown of each chunk
	last := -1                        // the chunk of the last line shown
	for i, chunk := range chunks {
		for n, line := range linesOf(chunk.Text) {
			if !q.holds(line) {
				continue
			}
			if skip.Key != "" && chunk.Key == skip.Key && chunk.Ord == skip.Ord && shown[i] < skip.Lines {
				shown[i]++
				continue
			}
			if len(out) == limit {
				return out, literalPos{Key: chunks[last].Key, Ord: chunks[last].Ord, Lines: shown[last]}, true
			}
			out = append(out, newLiteralMatch(chunk, i, n, q))
			last = i
			shown[i]++
		}
	}
	if len(chunks) == 0 {
		return out, literalPos{}, false
	}
	return out, endLiteral(chunks[len(chunks)-1], q), false
}

// newLiteralMatch is a line with its context.
func newLiteralMatch(chunk literalChunk, at, n int, q LiteralQuery) LiteralMatch {
	lines := linesOf(chunk.Text)
	m := LiteralMatch{Path: chunk.Path, Line: n + 1, Text: trimBreak(lines[n]), chunk: at}
	for i := q.Context; i >= 1; i-- {
		if from := n - i; from >= 0 {
			m.Before = append(m.Before, trimBreak(lines[from]))
		}
	}
	for i := 1; i <= q.Context; i++ {
		if to := n + i; to < len(lines) {
			m.After = append(m.After, trimBreak(lines[to]))
		}
	}
	return m
}

// endLiteral is the position after a chunk: all its matching lines shown.
func endLiteral(chunk literalChunk, q LiteralQuery) literalPos {
	lines := 0
	for _, line := range linesOf(chunk.Text) {
		if q.holds(line) {
			lines++
		}
	}
	return literalPos{Key: chunk.Key, Ord: chunk.Ord, Lines: lines}
}

// trimBreak is a line without the carriage return of a CRLF file.
func trimBreak(line string) string { return strings.TrimSuffix(line, "\r") }

// placeLiteral gives the matches of one concept their lines in its content:
// the body's place in the content, the chunk's in the body — searched from
// where the chunk before it ended, so a text that occurs twice is placed by
// its order — and the line's in the chunk. The matches are in the order of
// their chunks. A chunk whose text is not in the body as stored keeps the
// line of its chunk's text, which is what a match carries before it is placed.
func placeLiteral(matches []LiteralMatch, chunks []literalChunk, content, body string) {
	origin := 0
	if head, _, found := strings.Cut(content, body); found {
		origin = strings.Count(head, "\n")
	}
	from := 0
	for i := range matches {
		chunk := chunks[matches[i].chunk]
		line := matches[i].Line // kept when the chunk's text is not the body's
		if head, _, found := strings.Cut(body[from:], chunk.Text); found {
			matches[i].Line = line + origin + strings.Count(body[:from+len(head)], "\n")
			from += len(head) + len(chunk.Text)
		}
	}
}
