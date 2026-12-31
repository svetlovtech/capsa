package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// What a hit of a search's listing says of its concept beside the chunk: the snippet, made of the chunk's own text
// by no model, and three keys read through the store for the whole page in two requests.

// SnippetMaxRunes is a snippet's bound, in characters.
const SnippetMaxRunes = 200

// headShort is how few characters a chunk's first line may have for the second line to be taken with it: a head
// of no term of the query is one line, or two while the first is short.
const headShort = 80

// ellipsis ends a snippet that was cut.
const ellipsis = "…"

// queryTermsOf reads a search's query as the snippet reads its terms: once a search, for the snippet of
// every hit of its page. A variable: a test counts its calls.
var queryTermsOf = termsOf

// Snippet is the snippet of a chunk about a query: the first line that holds a term of the query — a term as the
// word search's tokeniser reads it, a run of letters and digits in either's case —; when no line holds one (a
// vector hit, a question in another language), the first line and, while that is short, the second. Blank lines are
// not lines; runs of spaces are one; the line is cut at a word boundary before SnippetMaxRunes characters and ends
// with an ellipsis when it was cut. An empty text answers an empty snippet. It is the head a hit keeps that the words
// did not match: a hit they matched answers windowOf.
func snippet(text, query string) string { return snippetOf(text, termsOf(query)) }

// snippetOf is snippet under the query's terms, read once for a search's page.
func snippetOf(text string, terms map[string]struct{}) string {
	lines := snippetLines(text)
	if len(lines) == 0 {
		return ""
	}
	for _, line := range lines {
		if holdsTerm(line, terms) {
			return clipLine(line)
		}
	}
	// No line holds a term — a vector hit, a question in another language: the head answers, two lines while the
	// first is short.
	if len(lines) > 1 && utf8.RuneCountInString(lines[0]) < headShort {
		return clipLine(lines[0] + "\n" + lines[1])
	}
	return clipLine(lines[0])
}

// windowOf is the snippet of a hit the word leg matched: the window of SnippetMaxRunes characters centred on the
// text's densest run of the query's terms — the terms as the word search's tokeniser reads them, no language named
// —, a word left whole at each edge and an ellipsis at each cut, the ellipses in the bound. The run that holds the
// most terms answers, the closest of equals first. A text that holds no term keeps the head (snippetOf); one that
// fits the bound is answered whole.
func windowOf(text string, terms map[string]struct{}) string {
	rs := []rune(strings.Join(snippetLines(text), "\n"))
	marks := termMarks(rs, terms)
	if len(marks) == 0 {
		return snippetOf(text, terms)
	}
	if len(rs) <= SnippetMaxRunes {
		return string(rs)
	}
	// The content's bound leaves a character to each ellipsis: a run is judged within what a cut window holds.
	const room = SnippetMaxRunes - 2
	best, bestEnd, bestCount, bestSpan := 0, 0, -1, 0
	j := 0
	for i := range marks {
		if j < i {
			j = i
		}
		for j+1 < len(marks) && marks[j+1].end-marks[i].start <= room {
			j++
		}
		if count, span := j-i+1, marks[j].end-marks[i].start; count > bestCount || (count == bestCount && span < bestSpan) {
			best, bestEnd, bestCount, bestSpan = i, j, count, span
		}
	}
	centre := (marks[best].start + marks[bestEnd].end) / 2
	a := max(0, min(centre-room/2, len(rs)-room))
	// A word cut at the start is left out whole, never the first term of the run.
	for a > 0 && a < marks[best].start && !notTermRune(rs[a-1]) {
		a++
	}
	for a > 0 && a < marks[best].start && (rs[a] == ' ' || rs[a] == '\n') {
		a++
	}
	b := min(len(rs), a+SnippetMaxRunes-1-btoi(a > 0))
	if b < len(rs) {
		// A word cut at the end is left out whole, never the last term of the run.
		for b > marks[bestEnd].end && !notTermRune(rs[b-1]) {
			b--
		}
		for b > marks[bestEnd].end && (rs[b-1] == ' ' || rs[b-1] == '\n') {
			b--
		}
	}
	var out strings.Builder
	if a > 0 {
		out.WriteString(ellipsis)
	}
	out.WriteString(string(rs[a:b]))
	if b < len(rs) {
		out.WriteString(ellipsis)
	}
	return out.String()
}

// btoi is one for true and zero for false.
func btoi(ok bool) int {
	if ok {
		return 1
	}
	return 0
}

// snippetLines is a text as the snippet reads its lines: the ends of a line as a file writes them (LF, CRLF, a lone
// CR), blank lines left out, the edges trimmed and every run of spaces one.
func snippetLines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var out []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// termsOf is a text as the word search's tokeniser reads its terms: the runs of letters and digits, a combining
// mark with its letter, in the lower case.
func termsOf(text string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), notTermRune) {
		out[w] = struct{}{}
	}
	return out
}

// notTermRune says whether a character ends a term: everything but a letter, a digit and a combining mark — the
// word search's tokeniser's own classes, no language named.
func notTermRune(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
}

// termMarks is a text's terms that the query's terms hold, in the text's order: where each stands, in characters.
func termMarks(rs []rune, terms map[string]struct{}) []termSpan {
	var out []termSpan
	for i := 0; i < len(rs); {
		if notTermRune(rs[i]) {
			i++
			continue
		}
		j := i
		for j < len(rs) && !notTermRune(rs[j]) {
			j++
		}
		if _, is := terms[strings.ToLower(string(rs[i:j]))]; is {
			out = append(out, termSpan{start: i, end: j})
		}
		i = j
	}
	return out
}

// termSpan is a term's place in a text, in characters: [start, end).
type termSpan struct {
	start, end int
}

// holdsTerm says whether a line holds a term of the query.
func holdsTerm(line string, terms map[string]struct{}) bool {
	for w := range termsOf(line) {
		if _, is := terms[w]; is {
			return true
		}
	}
	return false
}

// clipLine is a line within SnippetMaxRunes characters (ClipSnippet).
func clipLine(line string) string { return ClipSnippet(line, SnippetMaxRunes) }

// ClipSnippet is a line within n characters: whole when it fits, else its beginning to the last word boundary
// before the bound, the ellipsis in the bound's place — never a character in two. n of one is the ellipsis alone,
// and nothing is left under it.
func ClipSnippet(line string, n int) string {
	switch {
	case n <= 0:
		return ""
	case n == 1:
		return ellipsis
	case utf8.RuneCountInString(line) <= n:
		return line
	}
	head := string([]rune(line)[:n-1])
	if i := strings.LastIndexAny(head, " \n"); i > 0 {
		head = head[:i]
	}
	return strings.TrimRight(head, " \n") + ellipsis
}

// listing fills on every hit of a search's answer what it says of its concept beside the chunk: the snippet of the
// hit's own text, then the tags, the time of the last change and the number of links, read through the store in two
// requests for the page — ConceptMeta and LinkCounts, whatever the page's size. One database answered: its store, the
// one the search holds. Several: the store of each hit's database, held again eight at a time, as the search held them.
// A read that fails ends the search, as a read of the chunks would; a concept a read does not answer keeps the keys
// empty — a concept in the trash, taken between the search and the read.
func (s *search) listing(ctx context.Context, st *searchState, res *Result, text string) error {
	terms := queryTermsOf(text)
	byWords := wordMatched(st)
	for i := range res.Hits {
		res.Hits[i].Snippet = snippetOf(res.Hits[i].Text, terms)
		if _, is := byWords[keyOf(&st.hits[i])]; is {
			res.Hits[i].Snippet = windowOf(res.Hits[i].Text, terms)
		}
		if res.Hits[i].Tags == nil {
			res.Hits[i].Tags = []string{} // a hit's tags are an array, empty when the concept has none
		}
	}
	// The page's concepts, once each, by the store that holds them: the hits of the concept by its key.
	one := map[string][]int{}
	byRow := map[string]*rowHits{}
	for i := range res.Hits {
		h := &st.hits[i]
		key := h.BundleSlug + "/" + h.Path
		if row, is := st.stores[h.BundleID]; is {
			if byRow[row.Database] == nil {
				byRow[row.Database] = &rowHits{row: row, at: map[string][]int{}}
			}
			byRow[row.Database].at[key] = append(byRow[row.Database].at[key], i)
			continue
		}
		one[key] = append(one[key], i)
	}
	if len(one) > 0 {
		if err := s.readListing(ctx, st.repo, one, res); err != nil {
			return err
		}
	}
	rows := make([]store.BundleDatabase, 0, len(byRow))
	for _, b := range byRow {
		rows = append(rows, *b.row)
	}
	for start := 0; start < len(rows); start += maxHeldStores {
		batch := rows[start:min(start+maxHeldStores, len(rows))]
		held, err := s.batches.holdRows(ctx, batch, "search")
		if err != nil {
			return err
		}
		if len(held.repos) < len(batch) {
			held.release()
			return fmt.Errorf("%w: the listing of a search reads its hits, and a database of them cannot be opened", ErrBaseDatabase)
		}
		for i, repo := range held.repos {
			if err := s.readListing(ctx, repo, byRow[held.rows[i].Database].at, res); err != nil {
				held.release()
				return err
			}
		}
		held.release()
	}
	return nil
}

// rowHits is the page's concepts of one database: the registry's row of that database and, by each concept's key,
// its hits.
type rowHits struct {
	row *store.BundleDatabase
	at  map[string][]int
}

// wordMatched is the chunks the word leg answered, by their keys: a hit among them — every hit of the word mode,
// those the words placed in the hybrid — answers the window around its terms (windowOf); one the vectors placed
// alone, and one of the nearest words, keeps the head. No state's words: nil, and nobody is matched.
func wordMatched(st *searchState) map[hitKey]struct{} {
	if len(st.words) == 0 {
		return nil
	}
	out := make(map[hitKey]struct{}, len(st.words))
	for i := range st.words {
		out[keyOf(&st.words[i])] = struct{}{}
	}
	return out
}

// readListing reads through one store the listing's keys of the concepts named by their keys, and sets them on each
// concept's hits.
func (s *search) readListing(ctx context.Context, repo store.Links, at map[string][]int, res *Result) error {
	keys := make([]string, 0, len(at))
	for key := range at {
		keys = append(keys, key)
	}
	meta, err := repo.ConceptMeta(ctx, keys)
	if err != nil {
		return wrap("the listing of a search", err)
	}
	counts, err := repo.LinkCounts(ctx, keys)
	if err != nil {
		return wrap("the listing of a search", err)
	}
	for _, m := range meta {
		for _, i := range at[m.Key] {
			if m.Tags != nil {
				res.Hits[i].Tags = m.Tags
			}
			res.Hits[i].Updated = m.UpdatedAt.Format(time.RFC3339Nano)
		}
	}
	for _, c := range counts {
		for _, i := range at[c.Key] {
			res.Hits[i].Links = c.N
		}
	}
	return nil
}
