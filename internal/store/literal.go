package store

import (
	"strings"
	"time"
)

// LiteralQuery is what a literal search asks.
type LiteralQuery struct {
	// Needle is the string as written, 1–256 characters.
	Needle string `json:"needle"`
	// IgnoreCase folds the case of both sides.
	IgnoreCase bool `json:"ignore_case"`
	// Context is the number of lines before and after each match, 0–5.
	Context int `json:"context"`
}

// LiteralMatch is one line of a concept's stored source that holds the
// needle.
type LiteralMatch struct {
	Path string `json:"path"`
	// Line is the line's number in the concept's stored source, from 1 —
	// the frontmatter's lines counted.
	Line int `json:"line"`
	// Text is the line, without its line break.
	Text   string   `json:"text"`
	Before []string `json:"before"`
	After  []string `json:"after"`

	// Pos is the position right behind the line: a next page starts there
	// (SearchLiteral), whoever cuts the page — the store at its limit, a
	// transport at its byte budget.
	Pos LiteralPos `json:"-"`

	// StaleAfter and StaleMalformed are the concept's staleness, for the
	// service's stale filter: staleness is under no index, so a page is cut
	// by the caller, on what its rows carry.
	StaleAfter     *time.Time `json:"-"`
	StaleMalformed bool       `json:"-"`
}

// StaleAt says the line's concept is stale at now (Hit.StaleAt).
func (m *LiteralMatch) StaleAt(now time.Time) bool {
	return staleAt(m.StaleAfter, m.StaleMalformed, now)
}

// LiteralConcept is a concept the walk read: enough to take its lines.
type LiteralConcept struct {
	Key            string // the bundle's slug and the path
	Path           string
	Content        string // the stored source, what memory_get answers
	StaleAfter     *time.Time
	StaleMalformed bool
}

// LiteralPos is where a page of a literal search stopped: a concept, by its
// key, and how many of its matching lines were shown — the last one
// included. The zero value is the start.
type LiteralPos struct {
	Key   string `json:"key"`
	Lines int    `json:"lines"`
}

// holds reports whether the line has the needle, as the query folds. The
// folding is Go's lower-casing.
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

// trimBreak is a line without the carriage return of a CRLF file.
func trimBreak(line string) string { return strings.TrimSuffix(line, "\r") }

// CutLiteral takes at most limit matching lines out of the concepts the walk
// read, in the order given. skip is where a cursor continues: the walk
// starts at the concept it names, its matching lines dropped up to their
// count. A page that stopped at the limit answers more, and pos where to
// continue. A page that ran through every concept answers the position
// behind the last of them and no more: whether the bundle has concepts
// beyond these is the caller's.
func CutLiteral(concepts []LiteralConcept, q LiteralQuery, skip LiteralPos, limit int) (out []LiteralMatch, pos LiteralPos, more bool) {
	shown := make([]int, len(concepts)) // the matching lines taken of each concept: the cursor's skipped with the page's
	for i, c := range concepts {
		for n, line := range linesOf(c.Content) {
			if !q.holds(line) {
				continue
			}
			if skip.drops(c.Key, shown[i]) {
				shown[i]++
				continue
			}
			if len(out) == limit {
				return out, out[len(out)-1].Pos, true
			}
			shown[i]++
			out = append(out, takeLine(c, n, shown[i], q))
		}
	}
	if len(concepts) == 0 {
		return out, LiteralPos{}, false
	}
	return out, endLiteral(concepts[len(concepts)-1], q), false
}

// drops says the cursor passes over the concept's matching line: the cursor
// names the concept, and fewer of its lines are taken than it counts.
func (p LiteralPos) drops(key string, taken int) bool {
	return p.Key != "" && key == p.Key && taken < p.Lines
}

// newLiteralMatch is a line of a stored source with its context — the
// file's lines, as far as it has them on each side.
func newLiteralMatch(content, path string, n int, q LiteralQuery) LiteralMatch {
	lines := linesOf(content)
	m := LiteralMatch{Path: path, Line: n + 1, Text: trimBreak(lines[n])}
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

// takeLine is the concept's n-th line as a page takes it: the line with its
// context, the position behind it — lines, the concept's matching lines taken,
// this one the last — and the concept's staleness.
func takeLine(c LiteralConcept, n, lines int, q LiteralQuery) LiteralMatch {
	m := newLiteralMatch(c.Content, c.Path, n, q)
	m.Pos = LiteralPos{Key: c.Key, Lines: lines}
	m.StaleAfter, m.StaleMalformed = c.StaleAfter, c.StaleMalformed
	return m
}

// endLiteral is the position behind a concept: all its matching lines shown.
func endLiteral(c LiteralConcept, q LiteralQuery) LiteralPos {
	lines := 0
	for _, line := range linesOf(c.Content) {
		if q.holds(line) {
			lines++
		}
	}
	return LiteralPos{Key: c.Key, Lines: lines}
}

// LiteralPage is one page of a literal search: the lines, in the order of
// their concepts' keys; and Next, where a next page continues — nil when
// the bundle was walked through and nothing more follows. Each line carries
// the position behind it (LiteralMatch.Pos).
type LiteralPage struct {
	Matches []LiteralMatch `json:"matches"`
	Next    *LiteralPos    `json:"next"`
}

// LiteralBatch is how many concepts one round of the walk reads, with their stored source.
const LiteralBatch = 128

// LiteralRounds bounds the rounds one page makes: a round that brought a full batch and fewer lines than the limit
// asks again.
const LiteralRounds = 8

// UnderPrefix is the concepts up to the first whose path is not under the
// prefix: the paths are in the order of the keys, so nothing behind it is
// under it either. A batch cut here is not full, and the walk ends.
func UnderPrefix(concepts []LiteralConcept, prefix string) []LiteralConcept {
	if prefix == "" {
		return concepts
	}
	for i := range concepts {
		if !strings.HasPrefix(concepts[i].Path, prefix) {
			return concepts[:i]
		}
	}
	return concepts
}
