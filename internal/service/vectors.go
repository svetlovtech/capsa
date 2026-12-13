package service

// The sidecar of an export in the service: ExportVectors writes it and
// ImportVectors takes it before the indexing step, so the worker has nothing
// left to embed. A vector is attached to the text it was made from, never to a
// place: a record is taken only where its hashes equal the bytes the import stored.
// No audit row, no counter, and no model is called.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/svetlovtech/capsa/internal/store"
)

// vectorsPage is how many concepts a page of the export's walk reads: the
// listing's own figure, a native read with one bound.
const vectorsPage = 100

// sidecarVectorsPage is how many vectors a request of the import's
// sequence carries at most — the indexer's own figure for a request (the
// store's embedBatch): a vector is 4 KB at the width 1024, and a request
// has its size bounded (doc.go, "The size of one request"). The requests
// are sent unawaited and the last awaited, as the indexer's are.
const sidecarVectorsPage = 200

// ExportVectors writes the sidecar beside the files of dir: every concept
// of the bundle with the chunks the configured identity made — their
// vectors, as the store holds them now, whole, whatever an export with
// --since wrote. A chunk without a recorded identity is not exported: it
// is pending by the rule already. Nothing indexed yet: no file is written
// and 0 is answered. Without a provider it is ErrNoEmbeddings.
func (s *Service) ExportVectors(ctx context.Context, slug, dir string) (int, error) {
	if !s.HasEmbeddings() {
		return 0, ErrNoEmbeddings
	}
	// The base's store, held while the pages are written.
	repo, done, err := s.holdStoreOfSlug(ctx, slug)
	if err != nil {
		return 0, err
	}
	defer done()
	identity := s.chunkIdentity()
	w := &vectorsWriter{}
	after := ""
	for {
		page, last, more, err := repo.ListConceptChunks(ctx, &store.ChunkPage{Slug: slug, After: after, Limit: vectorsPage, Identity: identity})
		if err != nil {
			return 0, fmt.Errorf("export vectors: %w", err)
		}
		// lines is the page's, and keys the tasks among them: their hash
		// is read once the page is walked.
		var lines []ConceptVectors
		var keys []string
		for i := range page {
			line := s.vectorsLineOf(&page[i])
			if len(line.Chunks) == 0 {
				continue // the page's concepts are the bundle's; only the identity's chunks make a line
			}
			if page[i].Rank != nil {
				keys = append(keys, slug+"/"+page[i].Path)
			}
			lines = append(lines, line)
		}
		if err := s.hashAsExported(ctx, repo, lines, keys); err != nil {
			return 0, err
		}
		for i := range lines {
			if err := w.add(lines[i]); err != nil {
				return 0, err
			}
		}
		if !more {
			break
		}
		after = last
	}
	if w.concepts == 0 {
		return 0, nil
	}
	root, err := openExportDir(dir)
	if err != nil {
		return 0, fmt.Errorf("export vectors: %w", err)
	}
	defer func() { _ = root.Close() }()
	return w.write(root, identity, s.embedDim())
}

// hashAsExported sets a task's hash to the bytes its export writes: its
// file carries the rank as x-capsa-rank, a line the stored content may
// lack, and the import hashes what it stores. One read for the page's tasks.
func (s *Service) hashAsExported(ctx context.Context, repo store.Store, lines []ConceptVectors, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	files, err := repo.ConceptFilesByKeys(ctx, keys)
	if err != nil {
		return fmt.Errorf("export vectors: %w", err)
	}
	asExported := make(map[string]string, len(files))
	for i := range files {
		exported, err := contentAsExported(files[i])
		if err != nil {
			return fmt.Errorf("export vectors: %w", err)
		}
		asExported[files[i].Path] = hash(exported)
	}
	for i := range lines {
		if h, ok := asExported[lines[i].Path]; ok {
			lines[i].Hash = h
		}
	}
	return nil
}

// inputHash is the hash of the text a chunk is embedded as (chunkInput):
// what a sidecar's record carries beside its vector, and what the import
// compares the stored chunk's text by.
func (s *Service) inputHash(heading, text, title string) string {
	return hash(s.chunkInput(&store.PendingChunk{Heading: heading, Text: text, Title: title}))
}

// vectorsLineOf is a concept's line: its content's hash as stored, and a
// record a chunk the identity made — the hash of the text it was embedded
// as (inputHash) and the vector.
func (s *Service) vectorsLineOf(c *store.ConceptChunks) ConceptVectors {
	line := ConceptVectors{Path: c.Path, Hash: c.Hash}
	for i := range c.Chunks {
		if len(c.Chunks[i].Vector) == 0 {
			continue // the identity's chunks alone are in the page
		}
		line.Chunks = append(line.Chunks, VectorRecord{Ord: c.Chunks[i].Ord,
			Input: s.inputHash(c.Chunks[i].Heading, c.Chunks[i].Text, c.Title),
			V:     encodeVector(c.Chunks[i].Vector)})
	}
	return line
}

// VectorStats is what an import did with a sidecar's vectors — each a count
// of chunks. Taken: stored from the sidecar. Kept: a chunk that already
// carried the identity's vector. Stale: a record whose hashes did not equal
// the stored bytes — a concept edited after the export, a chunker that cuts
// otherwise, a concept the directory no longer has. Refused: a line or a
// vector that could not be taken.
type VectorStats struct {
	Taken   int `json:"taken"`
	Kept    int `json:"kept"`
	Stale   int `json:"stale"`
	Refused int `json:"refused"`
}

// VectorsOutcome is the `vectors` of an import's document: the counts, or
// — Skipped — why nothing was taken: no embeddings model, another
// identity, no such file, another format. The chunks are pending then, as
// they would be without a sidecar.
type VectorsOutcome struct {
	VectorStats
	Skipped string `json:"skipped,omitempty"`
	// Note says on stderr what the document leaves out: why nothing was
	// taken, or where the reading of a damaged sidecar ended.
	Note string `json:"-"`
}

// ImportVectors takes the sidecar of dir into the bundle — the vectors of
// the records whose hashes equal the very bytes the import stored — as a
// sequence of pages: each read from the store, matched, and sent
// unawaited, the last awaited. Nothing in the file fails an import: the
// files were stored before it was read. No file: said in the document alone.
// No provider, another identity than the configured one, another format:
// skipped, and said why.
func (s *Service) ImportVectors(ctx context.Context, slug, dir string) (out VectorsOutcome, err error) {
	vr, err := OpenVectors(filepath.Join(dir, VectorsFile))
	switch {
	case errors.Is(err, ErrNoVectorsFile):
		// The import of every directory without a sidecar, with a model or
		// without one: said in the document alone, and nothing is printed.
		return VectorsOutcome{Skipped: "no such file: " + VectorsFile}, nil
	case errors.Is(err, ErrVectorsFormat):
		return vectorsSkipped("another format: " + err.Error()), nil
	case err != nil:
		return out, fmt.Errorf("import vectors: %w", err)
	}
	defer func() { _ = vr.Close() }()
	if !s.HasEmbeddings() {
		// A sidecar is there, and without a model no vector can be
		// checked: the repository's width is the provider's.
		return vectorsSkipped("no embeddings model (CAPSA_EMBEDDINGS_BASE_URL and CAPSA_EMBEDDINGS_MODEL)"), nil
	}
	// The base's store, held while the pages are read.
	repo, done, err := s.holdStoreOfSlug(ctx, slug)
	if err != nil {
		return out, err
	}
	defer done()
	identity := s.chunkIdentity()
	if vr.Header.Identity != identity || vr.Header.Dim != s.embedDim() {
		// Both are quoted: the sidecar's identity is a file's, and a control
		// character in it must move no terminal.
		return vectorsSkipped(fmt.Sprintf("another identity: %q, the width %d; the configured one is %q", vr.Header.Identity, vr.Header.Dim, identity)), nil
	}
	st, err := s.takeVectors(ctx, repo, slug, identity, vr)
	out.VectorStats = st
	out.Refused += vr.Refused
	out.Note = vr.Note
	return out, err
}

// vectorsSkipped is the outcome of a sidecar nothing was taken from.
func vectorsSkipped(why string) VectorsOutcome {
	return VectorsOutcome{Skipped: why, Note: "not taken: " + why}
}

// vectorsLines is a page of the sidecar: the lines read, and their vectors
// decoded, line for line.
type vectorsLines struct {
	lines []*ConceptVectors
	vecs  [][]float32
}

// takeVectors streams the sidecar page by page: read, matched against the store
// and cut into requests (splitVectorPage — a line is whole, so a page may hold
// more vectors than its figure; its requests do not). The requests of the page
// matched last wait for the page behind them: unawaited while that page has
// vectors to store, awaited when it has none or the reading ended — the last
// write of the sequence is awaited (doc.go). A run that stops leaves what it
// stored; the rest is pending, and the next import or `capsa index` finishes it.
func (s *Service) takeVectors(ctx context.Context, repo store.Store, slug, identity string, vr *VectorsReader) (st VectorStats, err error) {
	send := func(reqs [][]store.ConceptVectorsIn, awaited bool) error {
		for i := range reqs {
			set, err := repo.StoreChunkVectors(ctx, identity, reqs[i], awaited && i == len(reqs)-1)
			if err != nil {
				return fmt.Errorf("import vectors: %w", err)
			}
			// What the store set, once the request is off: a page it
			// refuses, or a concept it finds at another version, is not
			// taken, and the document says how far the import came.
			st.Taken += set
		}
		return nil
	}
	var held [][]store.ConceptVectorsIn
	for {
		page, err := readVectorPage(vr)
		if err != nil {
			return st, fmt.Errorf("import vectors: %w", err)
		}
		if len(page.lines) == 0 {
			return st, send(held, true)
		}
		in, err := s.matchVectorPage(ctx, repo, slug, identity, page, &st)
		if err != nil {
			return st, err
		}
		reqs := splitVectorPage(in)
		if err := send(held, len(reqs) == 0); err != nil {
			return st, err
		}
		if vr.done {
			return st, send(reqs, true)
		}
		held = reqs
	}
}

// readVectorPage reads the next page of the sidecar: whole lines, until
// sidecarVectorsPage vectors are read or the reading ends.
func readVectorPage(vr *VectorsReader) (page vectorsLines, err error) {
	n := 0
	for n < sidecarVectorsPage {
		line, vecs, err := vr.Next()
		if errors.Is(err, io.EOF) {
			return page, nil
		}
		if err != nil {
			return page, err
		}
		if line == nil {
			continue // a line that does not parse: counted by the reader
		}
		page.lines = append(page.lines, line)
		page.vecs = append(page.vecs, vecs...)
		n += len(vecs)
	}
	return page, nil
}

// splitVectorPage cuts a page's concepts into requests of at most
// sidecarVectorsPage vectors: a concept of more goes in more than one, its
// chunks standing each under the concept's version.
func splitVectorPage(in []store.ConceptVectorsIn) (out [][]store.ConceptVectorsIn) {
	var cur []store.ConceptVectorsIn
	n := 0
	for i := range in {
		c := in[i]
		for len(c.Ords) > 0 {
			k := min(len(c.Ords), sidecarVectorsPage-n)
			if k == 0 {
				out, cur, n = append(out, cur), nil, 0
				continue
			}
			cur = append(cur, store.ConceptVectorsIn{ID: c.ID, Version: c.Version, Ords: c.Ords[:k], Vectors: c.Vectors[:k]})
			c.Ords, c.Vectors = c.Ords[k:], c.Vectors[k:]
			n += k
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// matchVectorPage reads the page's concepts from the store — by their keys,
// one read — and says of each record whether it is the stored chunk's: the
// vectors to store, and the counts. A concept the bundle does not have is
// stale, as one whose content moved is.
func (s *Service) matchVectorPage(ctx context.Context, repo store.Store, slug, identity string, page vectorsLines, st *VectorStats) ([]store.ConceptVectorsIn, error) {
	keys := make([]string, len(page.lines))
	for i := range page.lines {
		keys[i] = slug + "/" + page.lines[i].Path
	}
	stored, _, _, err := repo.ListConceptChunks(ctx, &store.ChunkPage{Slug: slug, Keys: keys})
	if err != nil {
		return nil, fmt.Errorf("import vectors: %w", err)
	}
	byPath := make(map[string]*store.ConceptChunks, len(stored))
	for i := range stored {
		byPath[stored[i].Path] = &stored[i]
	}
	var in []store.ConceptVectorsIn
	at := 0
	for _, line := range page.lines {
		in = append(in, store.ConceptVectorsIn{})
		s.matchVectors(line, page.vecs[at:], byPath[line.Path], identity, &in[len(in)-1], st)
		at += len(line.Chunks)
	}
	return in, nil
}

// matchVectors is one line against the stored concept: every record whose
// concept, content and input hashes are the stored bytes' takes its vector
// — unless the chunk already carries the identity's (kept). A concept that
// is not there, or whose content moved: stale, all of it. A record whose
// ordinal the concept does not have: refused. The vectors to store go to in.
func (s *Service) matchVectors(line *ConceptVectors, vecs [][]float32, stored *store.ConceptChunks, identity string, in *store.ConceptVectorsIn, st *VectorStats) {
	if stored == nil || stored.Hash != line.Hash {
		st.Stale += len(line.Chunks)
		return
	}
	byOrd := make(map[int]store.ChunkVector, len(stored.Chunks))
	for _, c := range stored.Chunks {
		byOrd[c.Ord] = c
	}
	for i := range line.Chunks {
		c, ok := byOrd[line.Chunks[i].Ord]
		switch {
		case !ok:
			st.Refused++
		case s.inputHash(c.Heading, c.Text, stored.Title) != line.Chunks[i].Input:
			st.Stale++
		case c.Model == identity:
			st.Kept++
		default:
			in.ID, in.Version = stored.ID, stored.Version
			in.Ords = append(in.Ords, c.Ord)
			in.Vectors = append(in.Vectors, vecs[i])
		}
	}
}
