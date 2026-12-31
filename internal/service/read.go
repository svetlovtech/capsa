package service

// ReadPassages: the passage of each named document that best meets a question. One call answers what an
// agent otherwise assembles from a read of each document a search named — from each, one chunk: the one
// nearest to the query's vector, the search's own candidates (the chunks the configured identity made and
// those of no recorded model), or, without a vector, the first of the words' order over the document's
// chunks. No model is asked and nothing is ranked again.

import (
	"context"
	"errors"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ReadRequest is one call of ReadPassages: the documents by their paths in one bundle, the question and
// the bytes of a passage. A section looks inside one heading alone.
type ReadRequest struct {
	Bundle       string   `json:"bundle"`
	Paths        []string `json:"paths"`
	Query        string   `json:"query"`
	PassageBytes int      `json:"passage_bytes"`
	Section      string   `json:"section,omitempty"`
}

// ReadDocument is one named document's answer, in the order asked: its title and version, the heading of
// the chunk chosen and its text — the passage, cut by the door to the bytes asked — and the chunk's score,
// the cosine for a vector's choice and the BM25 for the words'. Pending says the document's chunks were not
// ranked: none has a vector the configured identity made, and its first chunk answers. Error says why the
// document could not be read; the other keys are absent then, and so is a score of zero: a document the
// words did not meet answers its first chunk.
type ReadDocument struct {
	Path    string  `json:"path"`
	Title   string  `json:"title,omitzero"`
	Heading string  `json:"heading,omitempty"`
	Passage string  `json:"passage,omitzero"`
	Score   float32 `json:"score,omitzero"`
	Version int     `json:"version,omitzero"`
	Pending bool    `json:"pending,omitzero"`
	Error   string  `json:"error,omitzero"`
}

// ReadResult is the call's answer: the mode the chunks were chosen by — the vectors' or the words' — and,
// when the words answered, Fallback saying why, as a search's answer names it.
type ReadResult struct {
	Mode      string         `json:"mode"`
	Documents []ReadDocument `json:"documents"`
	Fallback  string         `json:"fallback_reason,omitempty"`
	// QueryRunes is how many characters the query had when it was over the bound and was read as its
	// first ones; absent when it was read whole.
	QueryRunes int `json:"query_runes,omitzero"`
	// Views are the concepts the documents were read from, one a document in its order — nil for a path
	// that could not be read. The door counts the openings of the entries its answer keeps, and names
	// their keys in its journal, from these: a document the budget dropped, or one that stands with an
	// error, was no read of it.
	Views []*ConceptView `json:"-"`
}

// ReadPassages answers, for each path, the chunk of the document that best meets the query. The bundle is
// named, and a base the token may not read answers as an unknown one (searchDatabases); a path that is not
// there, or in the trash, is the entry's error, never the call's. The openings are the door's to count:
// the answer carries the views, and what it keeps is what was read.
func (s *Service) ReadPassages(ctx context.Context, tok *store.Token, req *ReadRequest) (*ReadResult, error) {
	text, cutFrom, err := (&Query{Text: req.Query}).textOf()
	if err != nil {
		return nil, err
	}
	if req.Bundle == "" {
		return nil, ErrNoBundle
	}
	filter, dbs, err := s.search.searchDatabases(ctx, tok, &Query{Bundle: req.Bundle})
	if err != nil {
		return nil, err
	}
	defer dbs.release()
	repo := dbs.repos[0]
	section := strings.TrimSpace(req.Section)

	out := &ReadResult{Mode: ModeVector, Documents: make([]ReadDocument, 0, len(req.Paths)), QueryRunes: cutFrom}
	// The query's vector, made once for the call as a search makes it: without a provider none is made, and
	// a provider that fails — or that the breaker keeps from being asked — leaves the words to answer.
	var qv queryVector
	vec, qerr := qv.of(ctx, s.search, text)
	byWords := true
	switch {
	case s.search.providers.embedProvider() == nil:
		out.Mode, out.Fallback = ModeWord, "no embedding provider configured"
	case qerr != nil:
		reason, _, ok := providerFall(qerr)
		if !ok {
			return nil, qerr
		}
		out.Mode, out.Fallback = ModeWord, reason
	default:
		byWords = false
	}

	views := make([]*ConceptView, 0, len(req.Paths))
	for _, asked := range req.Paths {
		path := NormalizePath(asked)
		d := ReadDocument{Path: path}
		v, err := s.GetConcept(ctx, tok, req.Bundle, path)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				d.Error = "not found"
				out.Documents = append(out.Documents, d)
				views = append(views, nil)
				continue
			}
			return nil, err
		}
		views = append(views, v)
		d.Title, d.Version = v.Title, v.Version
		_, body, _ := okf.SplitFrontmatter(v.Content)
		chunks := chunkInputs(body)
		var sec *readSection
		if section != "" {
			sec = readSectionOf(body, section)
		}
		first, holds := 0, []sectionHold(nil)
		if sec != nil {
			// The outline's place of the section, and the chunk that holds it: the walk says, one
			// chunk in order, the run of sections each holds — a heading line the outline has under
			// another parent is a different section's, whatever its text says.
			holds = sectionHolds(chunks, sec)
			first = -1
			for i := range holds {
				if holds[i].holds(sec.at) {
					first = i
					break
				}
			}
		} else if section != "" {
			first = -1
		}
		switch {
		case len(chunks) == 0:
			d.Error = "the document has no text"
		case first < 0:
			d.Error = "no section of the document is: " + section
		default:
			open := 0
			if sec != nil {
				open = holds[first].start
			}
			if err := s.readChunk(ctx, repo, &filter, path, text, chunks[first], open, sec, vec, byWords, &d); err != nil {
				return nil, err
			}
		}
		out.Documents = append(out.Documents, d)
	}
	out.Views = views
	return out, nil
}

// readChunk chooses the document's chunk: the store's order over the document's chunks alone — the one
// path, exact, its type admitted as the document's own read admitted it — by the vectors or by the words,
// the section asked when the request names one. A chunk the store does not answer — the words met none, or
// no vector is the configured identity's — leaves the chunk the outline gives the section to answer; by
// the vectors that is said (Pending). open is the outline index the chunk opens at.
func (s *Service) readChunk(ctx context.Context, repo store.Store, filter *store.Filter, path, text string, first store.ChunkInput, open int, sec *readSection, vec []float32, byWords bool, d *ReadDocument) error {
	f := *filter
	f.PathExact, f.IncludeNotCurrent, f.IncludeNotCurrentTypes = path, true, true
	f.EmbeddingModel = ""
	how := "word search"
	if !byWords {
		f.EmbeddingModel = s.search.identity.chunkIdentity()
		how = "vector search"
	}
	var (
		hits []store.Hit
		err  error
	)
	if byWords {
		hits, err = repo.SearchFTS(ctx, text, &f, maxReadChunks)
		if err == nil && len(hits) == 0 {
			// The normalised words met no chunk of the document: the words as written, a search's
			// standby — an identifier glued in lower case is one term there and the stem of nothing
			// in the normalised words. Its scores are the plain index's own, asked alone: the two
			// indexes are not one measure.
			hits, err = repo.SearchFTSAsWritten(ctx, text, &f, maxReadChunks)
		}
	} else {
		hits, err = repo.SearchVector(ctx, vec, &f, maxReadChunks)
	}
	if err != nil {
		return wrap(how, err)
	}
	d.Heading, d.Passage = first.Heading, first.Text
	d.Pending = !byWords
	if sec != nil {
		// The section's own text: the chunk holds the section and the sections packed after it, and
		// the passage is what the section alone holds.
		if passage, ok := clipOf(first.Text, sec, open); ok {
			d.Heading, d.Passage = sec.breadcrumb, passage
		}
	}
	var best *store.Hit
	for i := range hits {
		h := &hits[i]
		// The section's chunk is one: the walk named it, and a hit of another ordinal is another
		// chunk's text — another parent's section of the same name among them.
		if h.Path != path || (sec != nil && h.Ord != first.Ord) {
			continue
		}
		if best == nil || h.Score > best.Score {
			best = h
		}
	}
	if best != nil && best.Version != d.Version {
		best = nil // a write committed between the read and the search: the hit is another version's text
	}
	if best != nil {
		d.Heading, d.Passage, d.Score, d.Pending = best.Heading, best.Text, best.Score, false
		if sec != nil {
			if passage, ok := clipOf(best.Text, sec, open); ok {
				d.Heading, d.Passage = sec.breadcrumb, passage
			}
		}
	}
	return nil
}

// readSection is the section a read is narrowed to, as the document's own outline resolves it: the
// breadcrumb the answer names, the section's place in the outline — what a heading line repeated
// under another parent does not say — every section's heading line at its index, the run a chunk's
// text is read against, and every section's breadcrumb at that index, the heading a cut chunk is
// known by.
type readSection struct {
	breadcrumb string
	at         int
	lines      []string
	crumbs     []string
}

// readSectionOf is the section of a document's body a name addresses: the outline's first — a heading text, or
// a breadcrumb, or any end of one, as the editors read it. nil when the outline has none: the chunker
// packs the sections after the first under it, and a chunk's heading is its first section's alone.
func readSectionOf(body, name string) *readSection {
	o := okf.SplitSections(body)
	i, ok := o.Find(name)
	if !ok {
		return nil
	}
	lines := make([]string, o.Len())
	crumbs := make([]string, o.Len())
	for j := range lines {
		s := o.At(j)
		if s.Level > 0 {
			lines[j] = strings.Repeat("#", s.Level) + " " + s.Title
			crumbs[j] = strings.Join(s.Breadcrumb, " > ")
		}
	}
	s := o.At(i)
	return &readSection{
		breadcrumb: strings.Join(s.Breadcrumb, " > "),
		at:         i,
		lines:      lines,
		crumbs:     crumbs,
	}
}

// sectionHold is the run of outline sections one chunk holds: the section the chunk opens with and
// the ones packed under it, each the next the outline has.
type sectionHold struct {
	start, end int
}

func (h sectionHold) holds(i int) bool { return h.start <= i && i <= h.end }

// sectionHolds walks a document's chunks with its outline, one a chunk in order: the chunker packs
// the sections in document order, and a chunk opens where the one before it ended — a section longer
// than a chunk is cut, and the next chunk opens with that section's next piece, under the section's
// own breadcrumb, with no heading line of it in the text. Such a chunk the walk keeps where the one
// before ended: its start is that section's index, and the heading lines in its text run from the
// section after. A heading line the outline does not name next ends a chunk's run there — a body the
// chunks were not made from can lose a section to the walk, never answer one it does not hold.
func sectionHolds(chunks []store.ChunkInput, sec *readSection) []sectionHold {
	out := make([]sectionHold, len(chunks))
	at := 0
	for i := range chunks {
		start := at
		// The chunk's heading is the breadcrumb of the piece the chunker opened it with: when it
		// names the section the walk stands after, the chunk opens with that section's cut, not
		// with the next section fresh.
		if at > 0 && chunks[i].Heading == sec.crumbs[at-1] {
			start = at - 1
		}
		out[i] = sectionHold{start: start, end: start + runOf(chunks[i].Text, sec, start)}
		at = out[i].end + 1
	}
	return out
}

// runOf is how many heading lines a chunk's text carries that run with the outline from the section
// after at: each the next section's own line, and a `#` inside a code fence none of them.
func runOf(text string, sec *readSection, at int) int {
	run := 0
	for k, h := range scanHeadings(text) {
		if at+1+k >= len(sec.lines) || h.line != sec.lines[at+1+k] {
			break
		}
		run = k + 1
	}
	return run
}

// clipOf is the section's own text inside the chunk that holds it. The chunker leaves the opening
// section's heading line out of a chunk's text and packs the sections after it under it, each with
// its line: the passage runs from the section's heading line's end — from the chunk's start, when
// the section opens the chunk — to the next section's line, or the chunk's end. ok is false when the
// chunk does not hold the section asked: a chunk answers what the outline gives its place alone,
// never another section that wrote the same heading line.
func clipOf(text string, sec *readSection, open int) (string, bool) {
	headings := scanHeadings(text)
	for k, h := range headings {
		if open+1+k >= len(sec.lines) || h.line != sec.lines[open+1+k] {
			headings = headings[:k]
			break
		}
	}
	if sec.at < open || sec.at > open+len(headings) {
		return "", false
	}
	start := 0
	if sec.at > open {
		at := headings[sec.at-open-1]
		start = min(at.off+len(at.line)+1, len(text))
	}
	rest := text[start:]
	if at := sec.at - open; at < len(headings) {
		rest = rest[:headings[at].off-start]
	}
	return strings.TrimSpace(rest), true
}

// headingAt is a heading line of a text and the byte offset of its start.
type headingAt struct {
	line string
	off  int
}

// scanHeadings lists a text's heading lines outside code fences, in order, each with the offset of
// its start — a `#` inside a code fence not one.
func scanHeadings(text string) []headingAt {
	var out []headingAt
	var (
		fence  bool
		marker string
		off    int
	)
	for l := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimLeft(l, " ")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			switch {
			case !fence:
				fence, marker = true, trimmed[:3]
			case strings.HasPrefix(trimmed, marker):
				fence = false
			}
		} else if !fence {
			if _, _, ok := okf.ATXHeading(l); ok {
				out = append(out, headingAt{line: l, off: off})
			}
		}
		off += len(l) + 1
	}
	return out
}

// maxReadChunks is how many chunks a document's search answers: a document's chunks alone are the
// candidates, and a file is bounded (CAPSA_FILE_MAX_MB) far under this many chunks of the chunker's size.
const maxReadChunks = 10000
