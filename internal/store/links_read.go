package store

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// dependsOnKind is the one kind of a task edge the store keeps: `blocks` is
// its reverse, computed from it and never stored.
const dependsOnKind = "depends_on"

// ListNeighbors returns the concepts linked to and from a concept: each with
// the kind of its link and whether it leaves the concept (Out) or reaches it.
// In path order, then by kind, then by direction. A link the concept made to
// itself is both ways, as it was. An unknown concept has no neighbours.
func (r *Repo) ListNeighbors(ctx context.Context, conceptID int64) ([]Neighbor, error) {
	edges, paths, err := r.neighborEdges(ctx, conceptID)
	if err != nil {
		return nil, err
	}
	// A parallel edge of the same kind is one neighbour, as it was under the
	// old store's unique index on (source, target, kind).
	seen := make(map[Neighbor]bool, len(edges))
	list := make([]Neighbor, 0, len(edges))
	add := func(path, kind string, out bool) {
		n := Neighbor{Path: path, Kind: kind, Out: out}
		if !seen[n] {
			seen[n] = true
			list = append(list, n)
		}
	}
	for _, e := range edges {
		if e.from == conceptID {
			add(paths[e.to], e.kind, true)
		}
		if e.to == conceptID {
			add(paths[e.from], e.kind, false)
		}
	}
	// A link that reaches the concept sorts before one that leaves it.
	slices.SortFunc(list, func(a, b Neighbor) int {
		if c := cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Kind, b.Kind)); c != 0 {
			return c
		}
		return boolOrder(a.Out, b.Out)
	})
	return list, nil
}

// neighborEdges is the read under ListNeighbors: the edges that reach or
// leave the concept — both ends and the kind of each — and the path of every
// node at their ends, the concept itself included. One request, two value
// maps; a row that did not decode is an error.
func (r *Repo) neighborEdges(ctx context.Context, conceptID int64) ([]linkEdge, map[int64]string, error) {
	q := helix.ReadQuery("neighbors")
	ids := q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	q.VarAs("edges", helix.G().N(helix.NodeParam(ids.Name)).BothE(helixdb.EdgeLinks).ValueMap("$from", "$to", propKind))
	q.VarAs("nodes", helix.G().N(helix.NodeParam(ids.Name)).Both(helixdb.EdgeLinks).ValueMap(propID, propPath))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("edges", "nodes"), &out); err != nil {
		return nil, nil, opErr("list neighbors", err)
	}
	edges, err := edgeRows(out["edges"])
	if err != nil {
		return nil, nil, opErr("list neighbors", err)
	}
	nodes, err := Rows(out["nodes"])
	if err != nil {
		return nil, nil, opErr("list neighbors", err)
	}
	paths := make(map[int64]string, len(nodes))
	for i := range nodes {
		paths[nodes[i].ID()] = nodes[i].Str(propPath)
		if err := nodes[i].Err(); err != nil {
			return nil, nil, opErr("list neighbors", err)
		}
	}
	return edges, paths, nil
}

// ListDependsOn returns the depends_on links that leave the concepts, each
// with the path and the status of its target: what tells a blocked task from a
// ready one. Ordered by the source's path, then the target's. No ids, no
// request: an empty answer. A link never leaves its bundle, so none is named.
func (r *Repo) ListDependsOn(ctx context.Context, conceptIDs []int64) ([]DependencyEdge, error) {
	if len(conceptIDs) == 0 {
		return nil, nil
	}
	q := helix.ReadQuery("depends_on")
	ids := q.ParamArray("ids", conceptIDs, helix.ParamTypeI64())
	q.VarAs("edges", helix.G().N(helix.NodeParam(ids.Name)).OutE(helixdb.EdgeLinks).ValueMap("$from", "$to", propKind))
	q.VarAs("sources", helix.G().N(helix.NodeParam(ids.Name)).ValueMap(propID, propPath))
	q.VarAs("targets", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeLinks).ValueMap(propID, propPath, propStatus))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("edges", "sources", "targets"), &out); err != nil {
		return nil, opErr("list dependencies", err)
	}
	edges, err := edgeRows(out["edges"])
	if err != nil {
		return nil, opErr("list dependencies", err)
	}
	sources, targets, err := indexRows(out["sources"], out["targets"])
	if err != nil {
		return nil, opErr("list dependencies", err)
	}
	seen := make(map[DependencyEdge]bool, len(edges))
	list := make([]DependencyEdge, 0, len(edges))
	for _, e := range edges {
		if e.kind != dependsOnKind {
			continue
		}
		src, dst := sources[e.from], targets[e.to]
		d := DependencyEdge{SrcPath: src.Str(propPath), DstPath: dst.Str(propPath), DstStatus: dst.Str(propStatus)}
		if err := src.Err(); err != nil {
			return nil, opErr("list dependencies", err)
		}
		if err := dst.Err(); err != nil {
			return nil, opErr("list dependencies", err)
		}
		if !seen[d] {
			seen[d] = true
			list = append(list, d)
		}
	}
	slices.SortFunc(list, func(a, b DependencyEdge) int {
		return cmp.Or(cmp.Compare(a.SrcPath, b.SrcPath), cmp.Compare(a.DstPath, b.DstPath))
	})
	return list, nil
}

// linkEdge is one link as a request reads it: its two ends and its kind.
type linkEdge struct {
	from, to int64
	kind     string
}

// boolOrder compares two booleans: false before true.
func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}

// edgeRows decodes the links a request answered, each with its `$from`, its
// `$to` and its kind.
func edgeRows(raw json.RawMessage) ([]linkEdge, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, err
	}
	edges := make([]linkEdge, 0, len(rows))
	for i := range rows {
		edges = append(edges, linkEdge{from: rows[i].Int64("$from"), to: rows[i].Int64("$to"), kind: rows[i].Str(propKind)})
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
	}
	return edges, nil
}

// indexRows decodes two answers of nodes into maps by `$id`: read through the
// map, never through a copy (a Row keeps its own reading error).
func indexRows(a, b json.RawMessage) (byIDA, byIDB map[int64]*Row, err error) {
	first, err := Rows(a)
	if err != nil {
		return nil, nil, err
	}
	second, err := Rows(b)
	if err != nil {
		return nil, nil, err
	}
	index := func(rows []Row) map[int64]*Row {
		out := make(map[int64]*Row, len(rows))
		for i := range rows {
			out[rows[i].ID()] = &rows[i]
		}
		return out
	}
	byIDA, byIDB = index(first), index(second)
	return byIDA, byIDB, nil
}
