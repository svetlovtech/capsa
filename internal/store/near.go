package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// A near edge joins a concept to one of its nearest concepts of its bundle.
// The pass that makes the edges asks no provider and no model: the mean of a
// concept's chunk vectors keys one search, and the best three other concepts
// become its edges (docs/helixdb.md §5).
//
// A concept says itself whether it waits for the pass. `near_queued` is its
// key while it waits and is gone once its edges are made; `near_model` names
// the identity that made them. A concept is created waiting, a changed write
// makes it wait again with the concepts its edges reached, and a model switch
// makes every concept wait. The page of the waiting is one read on the range
// of `near_queued`.
//
// A page's write is followed by one read of its targets' versions: a concept
// whose target was rewritten while the page was made waits again.

const (
	// nearKeep is how many near edges a concept keeps.
	nearKeep = 3
	// nearAsk is how many other chunks one search answers at least. A
	// concept's own chunks come first, so the bound is its own chunk count
	// plus nearAsk: three other concepts stand behind them at any count.
	nearAsk = 13
	// nearEdgePage is how many concepts' edges go in one request.
	nearEdgePage = 16
	// NearPage is how many waiting concepts a pass takes at most.
	NearPage = 256

	// propNearModel is the identity that made a concept's near edges.
	propNearModel = "near_model"
	// propNearQueued is a concept's key while it waits for the near pass.
	propNearQueued = "near_queued"
)

// NearPass makes the near edges of the concepts that wait for them: at most
// limit concepts after the key after. A concept whose chunks all carry the
// vectors of model gets its edges — one search by the mean of its vectors —
// and a concept whose chunks are not ready stays waiting for a later pass.
// The edges go in pages, unawaited, under one awaited write at the end, and
// each page's write is followed by one read of its targets (nearSettle).
//
// It answers how many concepts were made and the key the next pass starts
// after: "" when the page was short, and the next pass starts from the
// beginning. The vectors never leave the store.
func (r *Repo) NearPass(ctx context.Context, model, after string, limit int) (made int, next string, err error) {
	if model == "" {
		return 0, after, errors.New("near pass needs the identity of the model: without it an edge would name no vector")
	}
	if limit <= 0 || limit > NearPage {
		limit = NearPage
	}
	const op = "near pass"
	page, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).After(propNearQueued, after).Asc(propNearQueued).Limit(limit).
		Props(propID, propKey, propVersion, "bundle_id"))
	if err != nil {
		return 0, after, opErr(op, err)
	}
	next = ""
	if len(page) == limit {
		next = page[len(page)-1].Str(propKey)
	}
	batch := make([]nearWrite, 0, nearEdgePage)
	for i := range page {
		c, ready, err := r.nearMake(ctx, &page[i], model)
		if err != nil {
			return made, next, opErr(op, err)
		}
		if !ready {
			continue
		}
		batch = append(batch, c)
		if len(batch) == nearEdgePage {
			// A full page goes unawaited, unless it is the pass's last.
			if err := r.writeNear(ctx, model, batch, i == len(page)-1); err != nil {
				return made, next, opErr(op, err)
			}
			made += len(batch)
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		if err := r.writeNear(ctx, model, batch, true); err != nil {
			return made, next, opErr(op, err)
		}
		made += len(batch)
	}
	return made, next, errors.Join(rowErr(page))
}

// nearMake is one waiting concept's edges as the pass makes them. ready is
// true only when every chunk carries a vector of the model; a concept with
// no chunk, or whose vectors cancel, is made with no edge, and one with
// vectors gets one search by their mean.
func (r *Repo) nearMake(ctx context.Context, c *Row, model string) (nearWrite, bool, error) {
	n := nearWrite{id: c.ID(), version: c.Int64(propVersion)}
	vecs, ready, err := r.nearVectors(ctx, c.ID(), model)
	if err != nil || !ready || len(vecs) == 0 {
		return n, ready, err
	}
	key := nearMean(vecs)
	if key == nil {
		// An error here would stop the pass at this concept at every tick.
		return n, true, nil
	}
	hits, err := r.nearHits(ctx, c.Str("bundle_id"), key, model, len(vecs)+nearAsk)
	if err != nil {
		return n, false, err
	}
	n.edges = nearEdgesOf(hits, c.ID())
	return n, true, nil
}

// nearVectors reads a concept's chunks: the vectors the model made, and
// whether every chunk carries one — one request, two answers of the same
// walk. A chunk without a vector of the model leaves the concept waiting.
func (r *Repo) nearVectors(ctx context.Context, id int64, model string) (vecs [][]float32, ready bool, err error) {
	q := helix.ReadQuery("near_vectors")
	ids := q.ParamArray("ids", []int64{id}, helix.ParamTypeI64())
	m := q.ParamString("model", model)
	q.VarAs("chunks", ByID(ids).Out(helixdb.EdgeHasChunk).ValueMap("embedding_model"))
	q.VarAs("vecs", ByID(ids).Out(helixdb.EdgeHasChunk).
		Where(helix.PredAnd(helix.PredIsNotNull("embedding"), helix.PredEq("embedding_model", m))).ValueMap("embedding"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("chunks", "vecs"), &out); err != nil {
		return nil, false, err
	}
	chunks, err := Rows(out["chunks"])
	if err != nil {
		return nil, false, err
	}
	rows, err := Rows(out["vecs"])
	if err != nil {
		return nil, false, err
	}
	for i := range chunks {
		if chunks[i].Str("embedding_model") != model {
			return nil, false, errors.Join(rowErr(chunks), rowErr(rows))
		}
	}
	vecs = make([][]float32, 0, len(rows))
	for i := range rows {
		vecs = append(vecs, rows[i].Vec("embedding"))
	}
	return vecs, len(vecs) == len(chunks), errors.Join(rowErr(chunks), rowErr(rows))
}

// nearMean is the mean of the vectors, made a unit vector: the key of a
// concept's search. Vectors that cancel have no direction: the key is nil.
func nearMean(vecs [][]float32) []float32 {
	mean := make([]float64, len(vecs[0]))
	for _, v := range vecs {
		for i, x := range v {
			mean[i] += float64(x)
		}
	}
	var n float64
	for _, x := range mean {
		n += x * x
	}
	n = math.Sqrt(n)
	if n == 0 || math.IsNaN(n) {
		return nil
	}
	out := make([]float32, len(mean))
	for i := range out {
		out[i] = float32(mean[i] / n)
	}
	return out
}

// nearHits is one search: the chunks of the bundle's current concepts that
// carry the model's vector, nearest to key — at most ask, a concept's own
// chunk count plus nearAsk — each with its concept, the concept's version
// and the engine's distance, in the engine's order.
func (r *Repo) nearHits(ctx context.Context, bundleID string, key []float32, model string, ask int) ([]Row, error) {
	if len(key) != r.dim || !validVector(key, r.dim) {
		return nil, fmt.Errorf("near search: a stored vector is unusable (%d dimensions, want %d)", len(key), r.dim)
	}
	q := helix.ReadQuery("near_search")
	k := q.ParamI64("k", int64(ask))
	of := helix.SourceEq("bundle_id", q.ParamString("_b", bundleID))
	m := q.ParamString("model", model)
	q.VarAs("hits", helix.G().NWithLabelWhere(helixdb.LabelConcept, of).
		Where(helix.PredIsIn(propStatus, currentStatuses)).
		Out(helixdb.EdgeHasChunk).
		Where(helix.PredAnd(helix.PredIsNotNull("embedding"), helix.PredEq("embedding_model", m))).
		VectorSearchNodesWithin(helixdb.LabelChunk, "embedding", q.ParamArray("vec", key, helix.ParamTypeF32()), k).
		Bind("hit").In(helixdb.EdgeHasChunk).
		ProjectBindings(
			helix.ProjectNamedBinding("hit", "$distance", "score"),
			helix.ProjectCurrentBinding(propID, propID),
			helix.ProjectCurrentBinding(propVersion, propVersion)))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("hits"), &out); err != nil {
		// The server's message stays behind its code: the key is a parameter.
		return nil, codedError{err}
	}
	rows, err := Rows(out["hits"])
	if err != nil {
		return nil, err
	}
	return rows, rowErr(rows)
}

// nearEdgesOf is what a search answered, made the concept's edges: each other
// concept once, by its nearest chunk, the best nearKeep first. Among equal
// scores the lower id comes first. The score is the cosine the engine's
// distance hides: `$distance` is (1 − cos) / 2. Each edge carries the version
// its target had in the answer.
func nearEdgesOf(rows []Row, self int64) []nearEdge {
	type best struct {
		id      int64
		version int64
		score   float64
	}
	seen := make(map[int64]best, len(rows))
	for i := range rows {
		id := rows[i].Int64(propID)
		if _, found := seen[id]; !found {
			seen[id] = best{id, rows[i].Int64(propVersion), 1 - 2*rows[i].Float64("score")}
		}
	}
	all := make([]best, 0, len(seen))
	for id, b := range seen {
		if id != self {
			all = append(all, b)
		}
	}
	slices.SortFunc(all, func(a, b best) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.id, b.id))
	})
	edges := make([]nearEdge, 0, min(nearKeep, len(all)))
	for _, b := range all[:min(nearKeep, len(all))] {
		edges = append(edges, nearEdge{to: b.id, version: b.version, score: b.score})
	}
	return edges
}

// nearWrite is one concept's edges as the pass made them: the concept by its
// id, at the version its vectors were read, and the edges.
type nearWrite struct {
	id      int64
	version int64
	edges   []nearEdge
}

// nearEdge is one edge to make: the target concept, the version the search
// saw it at, and its score.
type nearEdge struct {
	to      int64
	version int64
	score   float64
}

// writeNear stores the edges of a page of concepts. Each concept is a lane:
// found by its id, at the version the pass read, still waiting — a concept
// rewritten meanwhile is left as that write made it. Its old edges go first,
// then one edge per target that is still a current concept; last `near_model`
// is set and `near_queued` goes. The page is unawaited unless awaited: one
// awaited write at the end of a pass makes the others durable (doc.go). The
// write is followed by one read of the page's targets: nearSettle.
func (r *Repo) writeNear(ctx context.Context, model string, page []nearWrite, awaited bool) error {
	w := newWrite("near_edges")
	m := w.Str("model", model)
	for i, c := range page {
		n := strconv.Itoa(i)
		w.Bind("c"+n, ByID(w.I64s("ids"+n, []int64{c.id}),
			helix.PredEq(propVersion, w.I64("ver"+n, c.version)), helix.PredHasKey(propNearQueued)))
		w.DropEdges("old"+n, "c"+n, "c"+n, helixdb.EdgeNear)
		for j, e := range c.edges {
			t := n + "_" + strconv.Itoa(j)
			w.When("t"+t, "c"+n, ByID(w.I64s("tid"+t, []int64{e.to}), nearTarget()))
			w.Edge("e"+t, "t"+t, "c"+n, helixdb.EdgeNear, "t"+t, helix.Props{
				helix.Prop("score", w.F64("score"+t, e.score)), helix.Prop("embedding_model", m)})
		}
		w.Set("done"+n, "c"+n, "c"+n, helix.Props{helix.Prop(propNearModel, m)}, propNearQueued)
	}
	var opts []SendOption
	if !awaited {
		opts = append(opts, Unawaited())
	}
	_, err := r.Send(ctx, w, opts...)
	if err != nil {
		return err
	}
	return r.nearSettle(ctx, page)
}

// nearSettle is the read after a page's write. A target rewritten between a
// source's search and the write gets an edge with the score the search saw,
// and its own write — which makes the concepts pointing to it wait again —
// ran before the edge existed. One read asks the page's targets for their
// versions; a source whose target moved waits again, and the next pass makes
// its edges from what stands. Nothing is sent when no target moved.
func (r *Repo) nearSettle(ctx context.Context, page []nearWrite) error {
	targets := make([]int64, 0, len(page)*nearKeep)
	for i := range page {
		for _, e := range page[i].edges {
			targets = append(targets, e.to)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	q := helix.ReadQuery("near_versions")
	ids := q.ParamArray("ids", targets, helix.ParamTypeI64())
	q.VarAs("now", ByID(ids).ValueMap(propID, propVersion))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("now"), &out); err != nil {
		return err
	}
	rows, err := Rows(out["now"])
	if err != nil || rowErr(rows) != nil {
		return errors.Join(err, rowErr(rows))
	}
	now := make(map[int64]int64, len(rows))
	for i := range rows {
		now[rows[i].ID()] = rows[i].Int64(propVersion)
	}
	moved := make([]int64, 0, len(page))
	for i := range page {
		if slices.ContainsFunc(page[i].edges, func(e nearEdge) bool { return now[e.to] != e.version }) {
			moved = append(moved, page[i].id)
		}
	}
	if len(moved) == 0 {
		return nil
	}
	// Awaited: no awaited write of the pass follows an unawaited page.
	_, err = r.Send(ctx, queueNearWrite(moved))
	return err
}

// queueNear makes concepts wait for the near pass again: `near_queued` set to
// each one's key, unawaited. The adoption's marker, written last and awaited,
// makes it durable: after a model switch every concept's edges are made again.
func (r *Repo) queueNear(ctx context.Context, ids []int64) error {
	_, err := r.Send(ctx, queueNearWrite(ids), Unawaited())
	return err
}

// queueNearWrite is the request that makes concepts wait: each one's
// `near_queued` set to its own key.
func queueNearWrite(ids []int64) *writeBatch {
	w := newWrite("queue_near")
	w.Bind("q", ByID(w.I64s("ids", ids)).SetProperty(propNearQueued, helix.ExprProp(propKey)))
	return w
}

// nearTarget is a target an edge may still reach: a current concept. One that
// became a Task or was deprecated after the search gets no edge.
func nearTarget() helix.Predicate {
	return helix.PredAnd(helix.PredIsIn(propStatus, currentStatuses), helix.PredNeq(propType, okf.TaskType))
}

// NearEdge is one near edge as a read answers it: the neighbour's path and
// title, and its score — the cosine between the concept's mean vector and the
// neighbour's nearest chunk. No text is here.
type NearEdge struct {
	Path  string  `json:"path"`
	Title string  `json:"title"`
	Score float32 `json:"score"`
}

// NearOf reads the near edges of one concept that the identity model made,
// the nearest first and at most limit, and only to targets that are still
// current concepts. pending is true while the concept waits for the pass or
// its edges stand from another identity: what it answers is then not made yet.
func (r *Repo) NearOf(ctx context.Context, conceptID int64, model string, limit int) (edges []NearEdge, pending bool, err error) {
	const op = "near of"
	q := helix.ReadQuery("near_of")
	ids := q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	q.VarAs("cn", ByID(ids).ValueMap(propNearQueued, propNearModel))
	q.VarAs("near", ByID(ids).OutE(helixdb.EdgeNear).ValueMap("$to", "score", "embedding_model"))
	q.VarAs("to", ByID(ids).Out(helixdb.EdgeNear).ValueMap(propID, propPath, propTitle, propStatus, propType))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("cn", "near", "to"), &out); err != nil {
		return nil, false, opErr(op, err)
	}
	cn, err := Rows(out["cn"])
	if err != nil || len(cn) == 0 {
		return nil, false, fmt.Errorf("%s: %w", op, errors.Join(err, rowErr(cn)))
	}
	pending = cn[0].Has(propNearQueued) || cn[0].Str(propNearModel) != model
	near, err := Rows(out["near"])
	if err != nil {
		return nil, pending, fmt.Errorf("%s: %w", op, err)
	}
	to, err := Rows(out["to"])
	if err != nil {
		return nil, pending, fmt.Errorf("%s: %w", op, err)
	}
	targets := make(map[int64]*Row, len(to))
	for i := range to {
		if slices.Contains(currentStatuses, to[i].Str(propStatus)) && to[i].Str(propType) != okf.TaskType {
			targets[to[i].ID()] = &to[i]
		}
	}
	for i := range near {
		t, found := targets[near[i].Int64("$to")]
		if !found || near[i].Str("embedding_model") != model {
			continue
		}
		edges = append(edges, NearEdge{Path: t.Str(propPath), Title: t.Str(propTitle), Score: near[i].Float32("score")})
	}
	slices.SortFunc(edges, func(a, b NearEdge) int { return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Path, b.Path)) })
	if limit > 0 && len(edges) > limit {
		edges = edges[:limit]
	}
	return edges, pending, errors.Join(rowErr(cn), rowErr(near), rowErr(to))
}

// CountNearWaiting returns how many concepts wait for the near pass:
// `near_queued` is set. A count over the label alone in its request, as
// CountChunks: a status read, and nothing is written.
func (r *Repo) CountNearWaiting(ctx context.Context) (int64, error) {
	const op = "count near waiting"
	q := helix.ReadQuery("count_near_waiting")
	q.VarAs("n", helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.PredIsNotNull(propNearQueued)).Count())
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("n"), &out); err != nil {
		return 0, opErr(op, err)
	}
	n, err := countOf(out["n"])
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	return n, nil
}
