package store

import (
	"context"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The literal search (memory_grep): the lines of a bundle's concepts that
// hold a string as written. No ranking and no model: the walk reads the
// stored source of every concept of the bundle, what memory_get answers, and
// takes the lines that hold the needle, with their context — never the
// chunks' text, whose boundary cuts a line. A literal match has no status: a
// concept is matched current or not, like every concept the token may read.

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

// literalConcept is a concept the walk read: enough to take its lines.
type literalConcept struct {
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

// cutLiteral takes at most limit matching lines out of the concepts the walk
// read, in the order given. skip is where a cursor continues: the walk
// starts at the concept it names, its matching lines dropped up to their
// count. A page that stopped at the limit answers more, and pos where to
// continue. A page that ran through every concept answers the position
// behind the last of them and no more: whether the bundle has concepts
// beyond these is the caller's.
func cutLiteral(concepts []literalConcept, q LiteralQuery, skip LiteralPos, limit int) (out []LiteralMatch, pos LiteralPos, more bool) {
	shown := make([]int, len(concepts)) // the matching lines shown of each concept
	last := -1                          // the concept of the last line shown
	for i, c := range concepts {
		for n, line := range linesOf(c.Content) {
			if !q.holds(line) {
				continue
			}
			if skip.Key != "" && c.Key == skip.Key && shown[i] < skip.Lines {
				shown[i]++
				continue
			}
			if len(out) == limit {
				return out, LiteralPos{Key: concepts[last].Key, Lines: shown[last]}, true
			}
			out = append(out, newLiteralMatch(c.Content, c.Path, n, q))
			last = i
			shown[i]++
			out[len(out)-1].Pos = LiteralPos{Key: c.Key, Lines: shown[i]}
			out[len(out)-1].StaleAfter, out[len(out)-1].StaleMalformed = c.StaleAfter, c.StaleMalformed
		}
	}
	if len(concepts) == 0 {
		return out, LiteralPos{}, false
	}
	return out, endLiteral(concepts[len(concepts)-1], q), false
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

// endLiteral is the position behind a concept: all its matching lines shown.
func endLiteral(c literalConcept, q LiteralQuery) LiteralPos {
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

// literalBatch is how many concepts one request of the walk reads, with
// their stored source; literalRounds bounds the requests one page makes. A
// round that brought a full batch and fewer lines than the limit asks again.
const (
	literalBatch  = 128
	literalRounds = 8
)

// SearchLiteral answers the lines of one bundle's concepts that hold the
// needle as written — at most limit, with their context — current or not, a
// Task alike. The token's restriction holds as in every search: the bundle
// asked for is searched only inside it (allowedBundles), and no request is
// made for one outside. Filter.PathPrefix narrows the walk to the concepts
// under it, and its created range to those first written between its two
// times: both are filters of the request, so the walk reads the concepts
// they keep alone.
//
// It is a walk over the stored source of the bundle's concepts, in the order
// of the concepts' keys: a request starts at one bound of the key index and
// is cut at literalBatch; the needle is looked for here, line by line — a
// literal, never a pattern. skip is where a cursor continues. A page ends
// at the limit (Next: behind its last line) or at the end of what the prefix
// keeps (Next: nil).
func (r *Repo) SearchLiteral(ctx context.Context, slug string, q LiteralQuery, f *Filter, skip LiteralPos, limit int) (*LiteralPage, error) {
	page := &LiteralPage{Matches: []LiteralMatch{}}
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 || q.Needle == "" {
		return page, nil // a bundle outside the token's restriction, or nothing asked: no request
	}
	pos := skip
	for range literalRounds {
		end, again, err := r.literalRound(ctx, slug, allowed, q, pos, limit, f, page)
		if err != nil {
			return nil, err
		}
		if !again {
			return page, nil
		}
		pos = end
	}
	// Every round brought a full batch and no line filled the limit: the
	// answer says a next page follows, from behind the last concept read.
	page.Next = &pos
	return page, nil
}

// literalRound is one round of the literal search: the next batch of the
// bundle behind pos is read and cut at the limit, and its matches go onto the
// page. It answers where a next round continues and whether one may bring
// more: false when the limit is reached or the batch was not full.
func (r *Repo) literalRound(ctx context.Context, slug string, allowed []string, q LiteralQuery, pos LiteralPos, limit int, f *Filter, page *LiteralPage) (LiteralPos, bool, error) {
	concepts, err := r.literalConcepts(ctx, slug, allowed, pos, f)
	if err != nil {
		return pos, false, err
	}
	prefix := f.PathPrefix
	concepts = underPrefix(concepts, prefix)
	out, end, full := cutLiteral(concepts, q, pos, limit)
	page.Matches = append(page.Matches, out...)
	if full {
		next := page.Matches[len(page.Matches)-1].Pos
		page.Next = &next
		return end, false, nil
	}
	return end, len(concepts) == literalBatch, nil
}

// underPrefix is the concepts up to the first whose path is not under the
// prefix: the paths are in the order of the keys, so nothing behind it is
// under it either. A batch cut here is not full, and the walk ends.
func underPrefix(concepts []literalConcept, prefix string) []literalConcept {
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

// literalConcepts is one read: the next literalBatch concepts of the bundle
// behind pos, in the order of the keys, with their stored source. The
// token's restriction is a filter beside the bound, so a cursor's key — not
// signed, it may be another bundle's — is a bound alone: no row of another
// bundle comes back. Under a prefix the bound is the prefix's start, so the
// walk never reads what sorts before it. The filter's created range stands
// beside them: a concept outside it is never read.
func (r *Repo) literalConcepts(ctx context.Context, slug string, allowed []string, pos LiteralPos, f *Filter) ([]literalConcept, error) {
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).
		In("bundle_id", allowed).
		From(propKey, max(pos.Key, slug+"/"+f.PathPrefix)).
		Asc(propKey).
		CreatedRange(f.CreatedAfter, f.CreatedBefore).
		Limit(literalBatch).
		Props(propKey, propPath, propContent, "stale_after", "stale_malformed"))
	if err != nil {
		return nil, opErr("literal search", err)
	}
	concepts := make([]literalConcept, 0, len(rows))
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, opErr("literal search", err)
		}
		concepts = append(concepts, literalConcept{Key: rows[i].Str(propKey), Path: rows[i].Str(propPath), Content: rows[i].Str(propContent),
			StaleAfter: rows[i].TimePtr("stale_after"), StaleMalformed: rows[i].Bool("stale_malformed")})
	}
	return concepts, nil
}
