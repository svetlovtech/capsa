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
// listing that is not a page, on purpose — the map ranks by degree, and a
// degree is known only once every link is. Its cost is measured and written
// beside the route; past that scale a bundle asks for the top of a ranking
// by a stored property, as a page does.

// graphProps are what the map reads of a concept: identifiers, the facts a
// star encodes and the time of its version — never its file.
var graphProps = []string{propID, propPath, propType, propTitle, propStatus, "trust_tier", propVersion, propUpdatedAt}

// GraphNode is a concept of the map, with its counts. LinksIn and LinksOut
// count the links between the bundle's concepts that reach it and leave it,
// a parallel edge of one kind counted once. Waiting is how many of the
// bundle's waiting episodes cite it (a CITES edge: a write with derived_from
// made it, and no mark took the episode out of the queue yet). No text of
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
}

// GraphLink is one link between two concepts of the bundle, by their ids.
type GraphLink struct {
	From, To int64
	Kind     string
}

// BundleGraph reads every concept of the bundle — a label scan by its
// bundle_id, the equality index — and the links between them: one request of
// four answers, the concepts, the LINKS edges that leave them, and two group
// counts, the chunks of each concept and the waiting episodes that cite
// each. The nodes are in path order; the links follow their edges, a
// parallel edge of one kind once. No task is left out here: the service
// decides what a view draws.
func (r *Repo) BundleGraph(ctx context.Context, bundleID string) ([]GraphNode, []GraphLink, error) {
	const op = "bundle graph"
	read, err := r.bundleGraphRead(ctx, bundleID)
	if err != nil {
		return nil, nil, err
	}
	nodes, err := graphNodes(read.rows, read.chunks, read.waiting)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", op, err)
	}
	links := graphLinks(read.edges)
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
	return nodes, links, nil
}

// graphRead is what the bundle graph's one request brought back, decoded.
type graphRead struct {
	rows    []Row
	edges   []linkEdge
	chunks  map[string]int64
	waiting map[string]int64
}

// bundleGraphRead is the bundle graph's request — the concepts, the LINKS
// edges that leave them, and two group counts, the chunks of each concept and
// the waiting episodes that cite each — and its four answers decoded.
func (r *Repo) bundleGraphRead(ctx context.Context, bundleID string) (*graphRead, error) {
	const op = "bundle graph"
	q := helix.ReadQuery("bundle_graph")
	// The parameter is declared once and named in three traversals: the
	// client refuses a duplicate.
	ofBundle := helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID))
	under := func() *helix.Traversal {
		return helix.G().NWithLabelWhere(helixdb.LabelConcept, ofBundle)
	}
	q.VarAs("concepts", under().ValueMap(graphProps...))
	q.VarAs("edges", under().OutE(helixdb.EdgeLinks).ValueMap("$from", "$to", propKind))
	q.VarAs("chunks", under().Out(helixdb.EdgeHasChunk).In(helixdb.EdgeHasChunk).GroupCount(propPath))
	q.VarAs("waiting", helix.G().NWithLabelWhere(helixdb.LabelEpisode,
		helix.SourceAnd(ofBundle, helix.SourceEq("pending", true))).Out(helixdb.EdgeCites).GroupCount(propPath))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("concepts", "edges", "chunks", "waiting"), &out); err != nil {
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
	return &graphRead{rows: rows, edges: edges, chunks: chunks, waiting: waiting}, nil
}

// graphNodes is the graph's nodes: each concept with the counts of its chunks
// and of the episodes waiting on it, in path order. A row that did not decode
// is an error.
func graphNodes(rows []Row, chunks, waiting map[string]int64) ([]GraphNode, error) {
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
