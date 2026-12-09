package store

// The sidecar of an export — its read and its write. A page of concepts of
// a bundle with their chunks (ListConceptChunks): the export's, with the
// vectors the identity made; the import's, with the texts the chunks were
// cut as, so the service can say which record is the stored chunk's. And
// the write (StoreChunkVectors): a concept's vectors stored under its
// version, a lane a chunk — the indexer's own guards (pendingFor), as
// setEmbeddings does, with no audit row and no counter: a vector is not
// knowledge.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// ConceptChunks is a concept as the sidecar reads it: its id, version, the
// hash of its content as stored, its title (the recipe v2 puts it before a
// chunk's text), the rank a Task carries on the graph, and its chunks in
// ordinal order.
type ConceptChunks struct {
	ID      int64
	Path    string
	Version int
	Title   string
	Hash    string
	Rank    *int64
	Chunks  []ChunkVector
}

// ChunkVector is one chunk of a ConceptChunks: its place, its heading and
// text, the model that made its vector ("" when it has none), and the
// vector itself — read only when the page asked for an identity's, nil
// otherwise.
type ChunkVector struct {
	Ord     int
	Heading string
	Text    string
	Model   string
	Vector  []float32
}

// ChunkPage is one read of concepts with their chunks: of the bundle Slug.
// With Keys the concepts are read by their keys (`slug/path`) — the
// import's page of a sidecar's paths; otherwise the page is the bundle's
// concepts in key order after the path After, up to Limit — the export's
// walk. Identity names the vectors: with one, a concept's chunks are the
// ones it made, with their vectors; with none, every chunk is, with the
// model that made its vector and without the vectors — what the import
// matches a record against.
type ChunkPage struct {
	Slug     string
	After    string
	Keys     []string
	Limit    int
	Identity string
}

// conceptChunksProps and identityChunksProps are what a chunk row carries:
// every chunk with the model of its vector, or the identity's with it.
var (
	conceptChunksProps  = []string{"ord", "heading", propText, "embedding_model"}
	identityChunksProps = []string{"ord", "heading", propText, "embedding"}
)

// ListConceptChunks is one native read with one bound: a page of a
// bundle's concepts (doc.go, rule 1) with their chunks — three projections
// of the one traversal: the chunk rows, the concept id behind each and the
// concept rows. It answers the concepts of the page in key order, the path
// of the last — the cursor the next page starts after — and whether more
// follow: the walk ends at the bundle's last concept, where another
// bundle's keys begin. With Keys the concepts are the keys' and more is
// false.
func (r *Repo) ListConceptChunks(ctx context.Context, p *ChunkPage) (out []ConceptChunks, last string, more bool, err error) {
	if len(p.Keys) == 0 && p.Limit <= 0 {
		p.Limit = contentPage
	}
	q := helix.ReadQuery("concept_chunks")
	byKey := len(p.Keys) > 0
	// Every parameter is declared once: the traversal is built three times
	// below, and a second declaration of one name is the server's
	// "duplicate parameter".
	keys := q.ParamArray("keys", orEmpty(p.Keys), helix.ParamTypeString())
	after := q.ParamString("after", p.Slug+"/"+p.After)
	at := func() *helix.Traversal {
		if byKey {
			return helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceIsIn(propKey, keys))
		}
		return helix.G().NWithLabelWhere(helixdb.LabelConcept,
			helix.SourceGt(propKey, after)).OrderBy(propKey, helix.OrderAsc).Limit(p.Limit + 1)
	}
	chunks := at().Out(helixdb.EdgeHasChunk)
	props := conceptChunksProps
	if p.Identity != "" {
		chunks = chunks.Where(helix.PredEq("embedding_model", q.ParamString("model", p.Identity)))
		props = identityChunksProps
	}
	// The nodes first — the order is theirs, by ordinal — then the two
	// projections behind them: the chunk's properties, and the one concept
	// a chunk has.
	q.VarAs("kn", chunks.OrderBy("ord", helix.OrderAsc))
	q.VarAs("kr", helix.G().N(helix.NodeVar("kn")).ValueMap(props...))
	q.VarAs("ko", helix.G().N(helix.NodeVar("kn")).In(helixdb.EdgeHasChunk).ValueMap(propID))
	q.VarAs("cn", at().ValueMap(propKey, propID, propPath, propVersion, propTitle, "content_hash", taskRank))
	var res map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("kr", "ko", "cn"), &res); err != nil {
		return nil, "", false, opErr("list concept chunks", err)
	}
	return conceptChunksOf(res, p, byKey, props)
}

// conceptChunksOf decodes the read's answer: the concept rows by id, each
// chunk row under the concept its behind-row names. With the bound (no
// keys) the rows are the bundle's up to the limit — the first row outside
// the bundle ends them, and the look-ahead row past the limit says more —
// and the cursor is the last row's. The chunk rows of a row cut off are in
// the answer and are not the page's.
func conceptChunksOf(res map[string]json.RawMessage, p *ChunkPage, byKey bool, props []string) (out []ConceptChunks, last string, more bool, err error) {
	var errs []error
	// cut holds the ids of the concept rows a page leaves out.
	cut := make(map[int64]bool, 1)
	cn, err := Rows(res["cn"])
	errs = append(errs, err)
	kr, err := Rows(res["kr"])
	errs = append(errs, err)
	ko, err := Rows(res["ko"])
	errs = append(errs, err)
	if err := errors.Join(errs...); err != nil {
		return nil, "", false, fmt.Errorf("list concept chunks: %w", err)
	}
	if len(kr) != len(ko) {
		return nil, "", false, fmt.Errorf("list concept chunks: %d chunks and %d concepts behind them", len(kr), len(ko))
	}
	if !byKey {
		all := cn
		cn = cn[:bundleEnd(cn, p.Slug)]
		if len(cn) > p.Limit {
			cn, more = cn[:p.Limit], true
		}
		for _, r := range all[len(cn):] {
			cut[r.ID()] = true
		}
	}
	out = make([]ConceptChunks, len(cn))
	byID := make(map[int64]*ConceptChunks, len(cn))
	for i := range cn {
		out[i] = ConceptChunks{ID: cn[i].ID(), Path: cn[i].Str(propPath), Version: cn[i].Int(propVersion),
			Title: cn[i].Str(propTitle), Hash: cn[i].Str("content_hash")}
		if cn[i].Has(taskRank) {
			rank := cn[i].Int64(taskRank)
			out[i].Rank = &rank
		}
		byID[out[i].ID] = &out[i]
		errs = append(errs, cn[i].Err())
	}
	for i := range kr {
		c := byID[ko[i].ID()]
		if c == nil {
			if cut[ko[i].ID()] {
				continue // the look-ahead row's, or another bundle's
			}
			return nil, "", false, errors.New("list concept chunks: a chunk behind a concept outside the page")
		}
		cv := ChunkVector{Ord: kr[i].Int("ord"), Heading: kr[i].Str("heading"), Text: kr[i].Str(propText), Model: kr[i].Str("embedding_model")}
		if slices.Contains(props, "embedding") {
			cv.Vector = kr[i].Vec("embedding")
		}
		c.Chunks = append(c.Chunks, cv)
		errs = append(errs, kr[i].Err(), ko[i].Err())
	}
	if err := errors.Join(errs...); err != nil {
		return nil, "", false, fmt.Errorf("list concept chunks: %w", err)
	}
	if len(out) > 0 {
		last = out[len(out)-1].Path
	}
	return out, last, more, nil
}

// bundleEnd is where a bundle's rows end in a page in key order: the key is
// `slug + "/" + path`, and a bundle's keys are contiguous, so the first key
// outside `slug + "/"` ends them.
func bundleEnd(cn []Row, slug string) int {
	for i := range cn {
		if !strings.HasPrefix(cn[i].Str(propKey), slug+"/") {
			return i
		}
	}
	return len(cn)
}

// ConceptFilesByKeys reads the files of the concepts named by their keys
// (`slug/path`): the path, the content and the rank of each.
func (r *Repo) ConceptFilesByKeys(ctx context.Context, keys []string) ([]ConceptContent, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).In(propKey, keys).Props(contentProps...))
	if err != nil {
		return nil, opErr("list concept files", err)
	}
	out := make([]ConceptContent, 0, len(rows))
	for i := range rows {
		c, err := contentOf(&rows[i])
		if err != nil {
			return nil, opErr("list concept files", err)
		}
		out = append(out, c)
	}
	return out, nil
}

// ConceptVectorsIn is one concept's vectors for StoreChunkVectors: the
// concept at a version, and per chunk its ordinal and vector.
type ConceptVectorsIn struct {
	ID      int64
	Version int
	Ords    []int
	Vectors [][]float32
}

// StoreChunkVectors stores the vectors of concepts' chunks as the indexer
// does (SetChunkEmbeddings): under each concept's version, a chunk taking
// one only while it is pending for the identity — never over the identity's
// own. Unlike the indexer it is one request for what the caller gives it —
// the caller bounds a page — and unawaited unless awaited: a sequence of
// pages ends with one awaited write, which makes them durable (doc.go). No
// audit row, no counter. Every vector is validated before anything is sent;
// one unusable refuses the page and nothing is written. The count is the
// chunks the answer says were set.
func (r *Repo) StoreChunkVectors(ctx context.Context, identity string, in []ConceptVectorsIn, awaited bool) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	if identity == "" {
		return 0, errors.New("store vectors: no identity")
	}
	w := newWrite("store_chunk_vectors")
	m := w.Str("model", identity)
	var lanes []string
	for ci := range in {
		c := &in[ci]
		if len(c.Ords) != len(c.Vectors) {
			return 0, fmt.Errorf("store vectors: concept %d: %d ords for %d vectors", c.ID, len(c.Ords), len(c.Vectors))
		}
		p := "c" + strconv.Itoa(ci)
		w.Bind(p+"n", ByID(w.I64s(p+"ids", []int64{c.ID}), helix.PredEq(propVersion, w.I64(p+"ver", int64(c.Version)))))
		for i, ord := range c.Ords {
			if !validVector(c.Vectors[i], r.dim) {
				return 0, fmt.Errorf("store vectors: concept %d chunk %d has an unusable vector (length %d, NaN, Inf or all zero; the width is %d)", c.ID, ord, len(c.Vectors[i]), r.dim)
			}
			n := p + "_" + strconv.Itoa(i)
			w.When(n+"l", p+"n", helix.G().N(helix.NodeVar(p+"n")).Out(helixdb.EdgeHasChunk).
				Where(helix.PredAnd(helix.PredEq("ord", w.I64(n+"o", int64(ord))), pendingFor(identity, m))))
			w.Set(n+"s", n+"l", n+"l", helix.Props{
				helix.Prop("embedding", w.F32s(n+"v", c.Vectors[i])),
				helix.Prop("embedding_model", m),
				helix.Prop("pending", helix.ExprVal(false)),
			}, "queued")
			lanes = append(lanes, n+"s")
		}
	}
	var opts []SendOption
	if !awaited {
		opts = append(opts, Unawaited())
	}
	ans, err := r.Send(ctx, w, opts...)
	if err != nil {
		return 0, err
	}
	set := 0
	for _, lane := range lanes {
		if ans.Has(lane) {
			set++
		}
	}
	return set, nil
}
