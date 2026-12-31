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
// the bytes of a passage. A section looks inside one heading alone. Unlogged counts no read: a look, not a
// use.
type ReadRequest struct {
	Bundle       string   `json:"bundle"`
	Paths        []string `json:"paths"`
	Query        string   `json:"query"`
	PassageBytes int      `json:"passage_bytes"`
	Section      string   `json:"section,omitempty"`
	Unlogged     bool     `json:"unlogged,omitempty"`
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
}

// ReadPassages answers, for each path, the chunk of the document that best meets the query. The bundle is
// named, and a base the token may not read answers as an unknown one (searchDatabases); a path that is not
// there, or in the trash, is the entry's error, never the call's. Each document answered is a read of it —
// an opening counted — unless the request is Unlogged.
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

	read := make([]*ConceptView, 0, len(req.Paths))
	for _, asked := range req.Paths {
		path := NormalizePath(asked)
		d := ReadDocument{Path: path}
		v, err := s.GetConcept(ctx, tok, req.Bundle, path)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				d.Error = "not found"
				out.Documents = append(out.Documents, d)
				continue
			}
			return nil, err
		}
		read = append(read, v)
		d.Title, d.Version = v.Title, v.Version
		_, body, _ := okf.SplitFrontmatter(v.Content)
		chunks := chunkInputs(body)
		first := -1
		for i := range chunks {
			if section == "" || headingMeets(chunks[i].Heading, section) {
				first = i
				break
			}
		}
		switch {
		case len(chunks) == 0:
			d.Error = "the document has no text"
		case first < 0:
			d.Error = "no section of the document is: " + section
		default:
			if err := s.readChunk(ctx, repo, &filter, path, text, section, chunks[first], vec, byWords, &d); err != nil {
				return nil, err
			}
		}
		out.Documents = append(out.Documents, d)
	}
	if !req.Unlogged {
		for _, v := range read {
			s.CountOpened(ctx, v)
		}
	}
	return out, nil
}

// readChunk chooses the document's chunk: the store's order over the document's chunks alone — the path a
// prefix that excludes what stands under it — by the vectors or by the words, the section asked when the
// request names one. A chunk the store does not answer — the words met none, or no vector is the
// configured identity's — leaves the first chunk of the section to answer; by the vectors that is said
// (Pending).
func (s *Service) readChunk(ctx context.Context, repo store.Store, filter *store.Filter, path, text, section string, first store.ChunkInput, vec []float32, byWords bool, d *ReadDocument) error {
	f := *filter
	f.PathPrefix, f.ExcludePathPrefixes, f.IncludeNotCurrent = path, []string{path + "/"}, true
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
	} else {
		hits, err = repo.SearchVector(ctx, vec, &f, maxReadChunks)
	}
	if err != nil {
		return wrap(how, err)
	}
	d.Heading, d.Passage = first.Heading, first.Text
	d.Pending = !byWords
	var best *store.Hit
	for i := range hits {
		h := &hits[i]
		if h.Path != path || (section != "" && !headingMeets(h.Heading, section)) {
			continue
		}
		if best == nil || h.Score > best.Score {
			best = h
		}
	}
	if best != nil {
		d.Heading, d.Passage, d.Score, d.Pending = best.Heading, best.Text, best.Score, false
	}
	return nil
}

// headingMeets says whether a chunk's heading — the breadcrumb of its section — is the section asked: the
// whole breadcrumb, or its last link.
func headingMeets(breadcrumb, section string) bool {
	if strings.EqualFold(breadcrumb, section) {
		return true
	}
	if _, last, ok := strings.CutLast(breadcrumb, " > "); ok && strings.EqualFold(last, section) {
		return true
	}
	return false
}

// maxReadChunks is how many chunks a document's search answers: a document's chunks alone are the
// candidates, and a file is bounded (CAPSA_FILE_MAX_MB) far under this many chunks of the chunker's size.
const maxReadChunks = 10000
