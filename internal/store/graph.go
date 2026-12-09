package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The graph of one bundle as the console's map draws it: every concept and
// every link between them, read whole in one request. It is the store's one
// listing that is not a page, on purpose: the map ranks by degree, and a
// degree is known only once every link is.

// graphProps are what the map reads of a concept: identifiers, the facts a
// star encodes and the time of its version — never its file.
var graphProps = []string{propID, propPath, propType, propTitle, propStatus, "trust_tier", propVersion, propUpdatedAt}

// GraphOptions is what a view asks of the graph's read beside the stars and
// the links.
type GraphOptions struct {
	// Near asks for the near edges too: the request's fifth answer, and of
	// each concept the two properties that say whether it waits for the pass.
	Near bool
	// Model is the identity whose near edges are answered. Near without one
	// answers no edge: nothing is the configured identity's, and every
	// concept waits.
	Model string
}

// GraphNode is a concept of the map, with its counts. LinksIn and LinksOut
// count the links between the bundle's concepts that reach it and leave it,
// a parallel edge of one kind counted once. Waiting is how many of the
// bundle's waiting episodes cite it (a CITES edge: a write with derived_from
// made it, and no mark took the episode out of the queue yet). Waits says the
// concept waits for the near pass — its edges are not the configured
// identity's — and is read when a view asks for the near edges. No text of
// a chunk is here.
type GraphNode struct {
	ID        int64
	Path      string
	Type      string
	Title     string
	Status    string
	TrustTier string
	Version   int64
	UpdatedAt time.Time
	Chunks    int
	LinksIn   int
	LinksOut  int
	Waiting   int
	Waits     bool
}

// GraphLink is one link between two concepts of the bundle, by their ids.
type GraphLink struct {
	From, To int64
	Kind     string
}

// GraphNearEdge is one near edge leaving a concept of the bundle: its two ends
// by their ids, the identity that made it and its score. The score is the
// cosine the engine's distance hides, as the pass stored it.
type GraphNearEdge struct {
	From, To int64
	Model    string
	Score    float64
}

// BundleGraph reads every concept of the bundle — by its bundle_id, the
// equality index — and the links between them: one request of four answers,
// the concepts, the LINKS edges that leave them, and two group counts, the
// chunks of each concept and the waiting episodes that cite each. Asked for
// the near edges, the same request answers them as its fifth answer, and of
// each concept whether it waits for the pass. No task is left out here: the
// service decides what a view draws.
func (r *Repo) BundleGraph(ctx context.Context, bundleID string, opts GraphOptions) (nodes []GraphNode, links []GraphLink, near []GraphNearEdge, err error) {
	const op = "bundle graph"
	read, err := r.bundleGraphRead(ctx, bundleID, opts)
	if err != nil {
		return nil, nil, nil, err
	}
	nodes, err = graphNodes(read.rows, read.chunks, read.waiting, opts)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", op, err)
	}
	links = graphLinks(read.edges)
	near = graphNearEdges(read.near, opts.Model)
	index := make(map[int64]*GraphNode, len(nodes))
	for i := range nodes {
		index[nodes[i].ID] = &nodes[i]
	}
	for _, l := range links {
		if from, ok := index[l.From]; ok {
			from.LinksOut++
		}
		if to, ok := index[l.To]; ok {
			to.LinksIn++
		}
	}
	return nodes, links, near, nil
}

// graphRead is what the bundle graph's one request brought back, decoded.
type graphRead struct {
	rows    []Row
	edges   []linkEdge
	chunks  map[string]int64
	waiting map[string]int64
	near    []GraphNearEdge
}

// bundleGraphRead is the bundle graph's request and its answers decoded: four,
// and the near edges as the fifth when a view asks for them. Without them the
// request is what it always was.
func (r *Repo) bundleGraphRead(ctx context.Context, bundleID string, opts GraphOptions) (*graphRead, error) {
	const op = "bundle graph"
	q := helix.ReadQuery("bundle_graph")
	// The parameter is declared once and named in three traversals: the
	// client refuses a duplicate.
	ofBundle := helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID))
	under := func() *helix.Traversal {
		return helix.G().NWithLabelWhere(helixdb.LabelConcept, ofBundle)
	}
	props := graphProps
	if opts.Near {
		props = append(slices.Clone(graphProps), propNearQueued, propNearModel)
	}
	q.VarAs("concepts", under().ValueMap(props...))
	q.VarAs("edges", under().OutE(helixdb.EdgeLinks).ValueMap("$from", "$to", propKind))
	q.VarAs("chunks", under().Out(helixdb.EdgeHasChunk).In(helixdb.EdgeHasChunk).GroupCount(propPath))
	q.VarAs("waiting", helix.G().NWithLabelWhere(helixdb.LabelEpisode,
		helix.SourceAnd(ofBundle, helix.SourceEq("pending", true))).Out(helixdb.EdgeCites).GroupCount(propPath))
	names := []string{"concepts", "edges", "chunks", "waiting"}
	if opts.Near {
		q.VarAs("near", under().OutE(helixdb.EdgeNear).ValueMap("$from", "$to", "score", "embedding_model"))
		names = append(names, "near")
	}
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning(names...), &out); err != nil {
		return nil, opErr(op, err)
	}
	rows, err := Rows(out["concepts"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	edges, err := edgeRows(out["edges"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	chunks, err := countsBy(out["chunks"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	waiting, err := countsBy(out["waiting"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	near, err := nearEdgeRows(out["near"], opts.Near)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return &graphRead{rows: rows, edges: edges, chunks: chunks, waiting: waiting, near: near}, nil
}

// graphNodes is the graph's nodes: each concept with the counts of its chunks
// and of the episodes waiting on it, in path order. A row that did not decode
// is an error. A concept waits for the near pass while near_queued is set, or
// when the identity that made its edges is not the configured one.
func graphNodes(rows []Row, chunks, waiting map[string]int64, opts GraphOptions) ([]GraphNode, error) {
	nodes := make([]GraphNode, 0, len(rows))
	for i := range rows {
		n := GraphNode{
			ID:        rows[i].ID(),
			Path:      rows[i].Str(propPath),
			Type:      rows[i].Str(propType),
			Title:     rows[i].Str(propTitle),
			Status:    rows[i].Str(propStatus),
			TrustTier: rows[i].Str("trust_tier"),
			Version:   rows[i].Int64(propVersion),
			UpdatedAt: rows[i].Time(propUpdatedAt),
			Chunks:    int(chunks[rows[i].Str(propPath)]),
			Waiting:   int(waiting[rows[i].Str(propPath)]),
		}
		if opts.Near {
			n.Waits = rows[i].Has(propNearQueued) || rows[i].Str(propNearModel) != opts.Model
		}
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	slices.SortFunc(nodes, func(a, b GraphNode) int {
		return cmp.Compare(a.Path, b.Path)
	})
	return nodes, nil
}

// graphLinks is the graph's links: the edges of the answer, a parallel edge
// of one kind once.
func graphLinks(edges []linkEdge) []GraphLink {
	links := make([]GraphLink, 0, len(edges))
	seen := make(map[GraphLink]bool, len(edges))
	for _, e := range edges {
		g := GraphLink{From: e.from, To: e.to, Kind: e.kind}
		// A link is between two of the bundle's concepts; one end outside
		// it is not the map's to draw.
		if seen[g] {
			continue
		}
		seen[g] = true
		links = append(links, g)
	}
	return links
}

// nearEdgeRows decodes the near edges a request answered: each with its
// `$from`, its `$to`, its score and the identity that made it. An answer that
// was not asked for is none.
func nearEdgeRows(raw json.RawMessage, asked bool) ([]GraphNearEdge, error) {
	if !asked {
		return nil, nil
	}
	rows, err := Rows(raw)
	if err != nil {
		return nil, err
	}
	edges := make([]GraphNearEdge, 0, len(rows))
	for i := range rows {
		edges = append(edges, GraphNearEdge{
			From: rows[i].Int64("$from"), To: rows[i].Int64("$to"),
			Model: rows[i].Str("embedding_model"), Score: rows[i].Float64("score"),
		})
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
	}
	return edges, nil
}

// graphNearEdges keeps the near edges the identity made: one of another
// identity is never answered, as such a vector is never ranked. Without an
// identity none is.
func graphNearEdges(edges []GraphNearEdge, model string) []GraphNearEdge {
	out := make([]GraphNearEdge, 0, len(edges))
	for _, e := range edges {
		if model != "" && e.Model == model {
			out = append(out, e)
		}
	}
	return out
}

// countsBy decodes a GroupCount's answer by its grouped property: the count
// of each value (grouped, in bundles.go, reads the one keyed by bundle_id).
func countsBy(raw json.RawMessage) (map[string]int64, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for i := range rows {
		out[rows[i].Str(propPath)] = rows[i].Int64("count")
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
