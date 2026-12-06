package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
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
	Needle string `json:"needle"`
	// IgnoreCase folds the case of both sides.
	IgnoreCase bool `json:"ignore_case"`
	// Context is the number of lines before and after each match, 0–5.
	Context int `json:"context"`
}

// LiteralMatch is one line of a concept that holds the needle.
type LiteralMatch struct {
	Path string `json:"path"`
	// Line is the line's number in the concept's content, from 1.
	Line int `json:"line"`
	// Text is the line, without its line break.
	Text   string   `json:"text"`
	Before []string `json:"before"`
	After  []string `json:"after"`

	// Pos is the position right behind the line: a next page starts there
	// (SearchLiteral), whoever cuts the page — the store at its limit, a
	// transport at its byte budget.
	Pos LiteralPos `json:"-"`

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

// LiteralPos is where a page of a literal search stopped: a chunk, by its
// concept's key and its place, and how many of its matching lines were
// shown — the last one included. The zero value is the start.
type LiteralPos struct {
	Key   string `json:"key"`
	Ord   int    `json:"ord"`
	Lines int    `json:"lines"`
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
func cutLiteral(chunks []literalChunk, q LiteralQuery, skip LiteralPos, limit int) (out []LiteralMatch, pos LiteralPos, more bool) {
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
				return out, LiteralPos{Key: chunks[last].Key, Ord: chunks[last].Ord, Lines: shown[last]}, true
			}
			out = append(out, newLiteralMatch(chunk, i, n, q))
			last = i
			shown[i]++
			out[len(out)-1].Pos = LiteralPos{Key: chunk.Key, Ord: chunk.Ord, Lines: shown[i]}
		}
	}
	if len(chunks) == 0 {
		return out, LiteralPos{}, false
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
func endLiteral(chunk literalChunk, q LiteralQuery) LiteralPos {
	lines := 0
	for _, line := range linesOf(chunk.Text) {
		if q.holds(line) {
			lines++
		}
	}
	return LiteralPos{Key: chunk.Key, Ord: chunk.Ord, Lines: lines}
}

// trimBreak is a line without the carriage return of a CRLF file.
func trimBreak(line string) string { return strings.TrimSuffix(line, "\r") }

// placeLiteral gives the matches of one concept — the ones whose chunk is
// under key — their lines in its content: the body's place in the content,
// the chunk's in the body — searched from where the chunk before it ended,
// so a text that occurs twice is placed by its order — and the line's in
// the chunk. The matches are in the order of their chunks. A chunk whose
// text is not in the body as stored keeps the line of its chunk's text,
// which is what a match carries before it is placed.
func placeLiteral(matches []LiteralMatch, chunks []literalChunk, key, content, body string) {
	origin := 0
	if head, _, found := strings.Cut(content, body); found {
		origin = strings.Count(head, "\n")
	}
	from := 0
	placed, base := -1, -1 // the chunk placed last, and where the body holds it
	for i := range matches {
		if chunks[matches[i].chunk].Key != key {
			continue
		}
		chunk := chunks[matches[i].chunk]
		line := matches[i].Line // kept when the chunk's text is not the body's
		if matches[i].chunk != placed {
			// A chunk is looked for once: every line of it is placed from
			// where it was found, and the next chunk is looked for behind
			// it.
			placed, base = matches[i].chunk, -1
			if head, _, found := strings.Cut(body[from:], chunk.Text); found {
				base = from + len(head)
				from = base + len(chunk.Text)
			}
		}
		if base >= 0 {
			matches[i].Line = line + origin + strings.Count(body[:base], "\n")
		}
	}
}

// LiteralPage is one page of a literal search: the lines, in the order of
// their concepts' keys and their chunks; and Next, where a next page
// continues — nil when the bundle was walked through and nothing more
// follows. Each line carries the position behind it (LiteralMatch.Pos).
type LiteralPage struct {
	Matches []LiteralMatch `json:"matches"`
	Next    *LiteralPos    `json:"next"`
}

// literalRounds bounds the requests one page makes. A round that brought a
// full page of chunks and fewer lines than the limit asks again from behind
// the last of them — a chunk the engine matched of which no line holds the
// needle gives no line — and every round moves by a chunk at least.
const literalRounds = 8

// SearchLiteral answers the lines of one bundle's concepts that hold the
// needle as written — at most limit, with their context — current or not,
// a Task or a Skill alike: a literal match has no status. The token's
// restriction holds as in every search: the bundle asked for is searched
// only inside it, through Filter.BundleIDs (allowedBundles), and no request
// is made for one outside.
//
// It is the engine's grep step over the bundle's chunks — a literal, never a
// pattern — read in the order of the concepts' keys, which is the order of
// the cursor: a page starts at one bound of the key index and the engine
// cuts it after the grep. No substring index is built: on this shape it made
// no needle faster (docs/helixdb.md §5). skip is where a cursor continues:
// the rest of the chunk it names, then the concepts after its key. A page
// ends at the limit (Next: behind its last line) or at the end of the bundle
// (Next: nil).
func (r *Repo) SearchLiteral(ctx context.Context, slug string, q LiteralQuery, f *Filter, skip LiteralPos, limit int) (*LiteralPage, error) {
	page := &LiteralPage{Matches: []LiteralMatch{}}
	allowed, ok := allowedBundles(f)
	if !ok || limit <= 0 || q.Needle == "" {
		return page, nil // a bundle outside the token's restriction, or nothing asked: no request
	}
	pos := skip
	var all []literalChunk // every chunk of the page's rounds; a match names its place in it
	exhausted := false
	for range literalRounds {
		rest, more, err := r.literalChunks(ctx, slug, q, allowed, pos, limit)
		if err != nil {
			return nil, err
		}
		out, end, full := cutLiteral(append(rest, more...), q, pos, limit)
		for i := range out {
			out[i].chunk += len(all)
		}
		all = append(all, rest...)
		all = append(all, more...)
		page.Matches = append(page.Matches, out...)
		switch {
		case full:
			// The limit is reached: the next page starts behind the last line.
			next := page.Matches[len(page.Matches)-1].Pos
			page.Next = &next
			exhausted = true
		case len(more) <= limit:
			// The engine walked the bundle through: nothing is behind.
			exhausted = true
		default:
			pos = end
		}
		if exhausted {
			break
		}
	}
	if page.Next == nil && !exhausted {
		// Every round brought a full page of chunks and no line filled
		// the limit: the answer says a next page follows, from behind the
		// last chunk read.
		page.Next = &pos
	}
	if err := r.place(ctx, page, all); err != nil {
		return nil, opErr("literal search", err)
	}
	return page, nil
}

// literalChunks is one read: the chunks the engine names for the needle —
// `rest`, those of the concept at pos (its chunk pos.Ord and the ones after
// it), and `more`, those of the concepts after pos's key, at most limit + 1
// of them, in the order of the keys. With no position there is no `rest`.
// Both start at one bound of the key index and are cut after the grep; the
// token's restriction is a filter on the concepts beside the bound.
func (r *Repo) literalChunks(ctx context.Context, slug string, q LiteralQuery, allowed []string, pos LiteralPos, limit int) (rest, more []literalChunk, err error) {
	b := helix.ReadQuery("literal")
	b.ParamString("needle", q.Needle)
	pattern := helix.GrepLiteralParam("needle")
	if q.IgnoreCase {
		pattern = pattern.CaseInsensitive()
	}
	k := b.ParamI64("k", int64(limit)+1)
	bundles := b.ParamArray("bundles", allowed, helix.ParamTypeString())
	inBundle := helix.SourceIsIn("bundle_id", bundles)
	named := func(concepts *helix.Traversal, bounded bool) *helix.Traversal {
		t := concepts.Out(helixdb.EdgeHasChunk).GrepNodesWithin(helixdb.LabelChunk, "text", pattern)
		if bounded {
			t = t.Limit(k)
		}
		return t.
			Bind("hit").
			In(helixdb.EdgeHasChunk).
			ProjectBindings(
				helix.ProjectCurrentBinding("key", "key"),
				helix.ProjectCurrentBinding("path", "path"),
				helix.ProjectNamedBinding("hit", "ord", "ord"),
				helix.ProjectNamedBinding("hit", "text", "text"),
			)
	}
	var entries []string
	if pos.Key != "" {
		restKey := b.ParamString("rest", pos.Key)
		// Whole: a limit here would cut the chunks after the position's, and
		// they are the page's first lines. One concept's matching chunks is
		// the bound.
		b.VarAs("rest", named(helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceAnd(helix.SourceEq("key", restKey), inBundle)), false))
		entries = append(entries, "rest")
	}
	after := b.ParamString("after", max(pos.Key, slug+"/"))
	b.VarAs("more", named(helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceAnd(helix.SourceGt("key", after), inBundle)), true))
	entries = append(entries, "more")
	var out map[string]json.RawMessage
	if err := r.read(ctx, b.Returning(entries...), &out); err != nil {
		return nil, nil, opErr("literal search", codedError{err})
	}
	decode := func(name string) ([]literalChunk, error) {
		rows, err := Rows(out[name])
		if err != nil {
			return nil, err
		}
		chunks := make([]literalChunk, 0, len(rows))
		for i := range rows {
			chunks = append(chunks, literalChunk{Key: rows[i].Str("key"), Path: rows[i].Str("path"), Ord: rows[i].Int("ord"), Text: rows[i].Str("text")})
			if err := rows[i].Err(); err != nil {
				return nil, err
			}
		}
		return chunks, nil
	}
	if pos.Key != "" {
		if rest, err = decode("rest"); err != nil {
			return nil, nil, fmt.Errorf("literal search: %w", err)
		}
		// Only the chunk the position names and the ones after it; a
		// cursor is not signed, so the key it names may be another
		// bundle's — the prefix of the bundle asked for holds.
		rest = slices.DeleteFunc(slices.Clone(rest), func(c literalChunk) bool { return c.Ord < pos.Ord || !strings.HasPrefix(c.Key, slug+"/") })
		slices.SortStableFunc(rest, func(a, b literalChunk) int { return cmp.Compare(a.Ord, b.Ord) })
	}
	if more, err = decode("more"); err != nil {
		return nil, nil, fmt.Errorf("literal search: %w", err)
	}
	slices.SortStableFunc(more, func(a, b literalChunk) int { return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.Ord, b.Ord)) })
	return rest, more, nil
}

// place gives each line its number in its concept's content: the page's
// concepts are read once, by their keys.
func (r *Repo) place(ctx context.Context, page *LiteralPage, chunks []literalChunk) error {
	if len(page.Matches) == 0 {
		return nil
	}
	var keys []string
	seen := map[string]bool{}
	for i := range page.Matches {
		if key := chunks[page.Matches[i].chunk].Key; !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).In("key", keys).Props("key", "content", "body"))
	if err != nil {
		return err
	}
	byKey := make(map[string]*Row, len(rows))
	for i := range rows {
		byKey[rows[i].Str("key")] = &rows[i]
	}
	for _, key := range keys {
		if row, ok := byKey[key]; ok {
			placeLiteral(page.Matches, chunks, key, row.Str("content"), row.Str("body"))
		}
	}
	return nil
}
