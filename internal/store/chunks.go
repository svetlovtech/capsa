package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The chunks after the write: the vectors the indexer stores, the listing
// it walks, and the counts a status page shows. A chunk is pending for a
// model by an exact rule on its own properties (pendingFor) — never by the
// `pending` flag alone — on every read that starts from a concept. The one
// label-wide read, the indexer's page, walks a cursor of the store's own:
// `queued`, a range-indexed string that stands on a chunk only while it is
// pending (queuedOf) — beside the flag `pending`. The chunk nodes' `$id` is
// no cursor: it has no index, and one built on it lists nothing (the queue's
// step H1e). So the page adopts the model first: when the marker of the
// installation names another model, the stale chunks are flagged — the
// concepts walked on their `key`, `queued` set with the flag — and the marker
// is written last. The two label-wide walks page the concepts, never the
// chunks: nothing here ranges over `Chunk.$id`.

// embeddingModelMarker is the Meta node whose `model` is the one the
// installation's chunks were last adopted to, and whose `replaced` is the
// one that adoption replaced — the model the store was last indexed with.
// The episodes' queue reads the same row: after a switch its stale page is
// asked through the equality index on `embedding_model` by that model
// (lastIndexedModel).
const embeddingModelMarker = "embedding-model"

// adoptFlags is how many stale chunks one request flags, and embedBatch how
// many vectors one request stores: a bounded number of entries a request,
// well under the planner's budget (doc.go, "The size of one request").
const (
	adoptFlags = 500
	// adoptConcepts is how many concepts one page of the adopt pass reads.
	adoptConcepts = 64
	embedBatch    = 200
)

// queuedOf is a pending chunk's place in the indexer's page: the concept's
// key, a space, and the ordinal in six digits — fixed on both sides of the
// last space, so the range orders a concept's chunks by their ordinal and
// the concepts by their key. Two concepts written in one millisecond do not
// tie, as a write time would make them. (An ordinal of a million or more
// would break the width: no concept has so many chunks.)
func queuedOf(key string, ord int) string {
	return fmt.Sprintf("%s %06d", key, ord)
}

// pendingFor is what makes a chunk pending for a model: no vector; or — when
// a model is named (m is its parameter) — a vector another model made, or
// one of no recorded model. With no model named every vector is as good as
// any other's: only a missing one counts.
func pendingFor(model string, m helix.ParamRef) helix.Predicate {
	noVector := helix.PredNot(helix.PredHasKey("embedding"))
	if model == "" {
		return noVector
	}
	return helix.PredOr(noVector, helix.PredOr(helix.PredNot(helix.PredHasKey("embedding_model")),
		helix.PredNeq("embedding_model", m)))
}

// staleFor is what makes a stored vector stale for the model m names: one
// another model made, or one of no recorded model. Both are made again.
func staleFor(m helix.ParamRef) helix.Predicate {
	return helix.PredAnd(helix.PredHasKey("embedding"), helix.PredOr(helix.PredNot(helix.PredHasKey("embedding_model")),
		helix.PredNeq("embedding_model", m)))
}

// F32s declares a float-array parameter: a vector, at the stored width.
func (w *writeBatch) F32s(name string, values []float32) helix.ParamRef {
	return w.q.ParamArray(name, values, helix.ParamTypeF32())
}

// SetChunkEmbeddings stores the vectors of a concept's chunks — ords[i]
// takes vecs[i] — under the concept's version: the vector is stored only
// while that version is still the concept's, so a late answer (the concept
// was rewritten meanwhile) is a no-op. A chunk takes a vector only while it
// is pending for the model: never over the model's own. Every vector is
// validated before anything is sent — the repository's width, finite, not
// all zero; one unusable refuses the call and nothing is written. The count
// is the chunks a request set. A vector of another width, stored under an
// identity of another width, is replaced like another model's.
func (r *Repo) SetChunkEmbeddings(ctx context.Context, conceptID int64, version int, model string, ords []int, vecs [][]float32) (int, error) {
	if len(ords) != len(vecs) {
		return 0, fmt.Errorf("store embeddings: %d ords for %d vectors", len(ords), len(vecs))
	}
	for i, ord := range ords {
		if !validVector(vecs[i], r.dim) {
			return 0, fmt.Errorf("store embeddings: chunk %d has an unusable vector (length %d, NaN, Inf or all zero; the width is %d)", ord, len(vecs[i]), r.dim)
		}
	}
	stored := 0
	for start := 0; start < len(ords); start += embedBatch {
		end := min(start+embedBatch, len(ords))
		n, err := r.setEmbeddings(ctx, conceptID, version, model, ords[start:end], vecs[start:end], end == len(ords))
		stored += n
		if err != nil {
			return stored, err
		}
	}
	return stored, nil
}

// setEmbeddings is one request of SetChunkEmbeddings: the concept at its
// version, then a lane and a set per chunk. All but the last request of a
// call are unawaited — the last awaited one makes them durable (doc.go, "A
// sequence of requests"); a set that did not land leaves its chunk pending,
// and the next pass tries it again.
func (r *Repo) setEmbeddings(ctx context.Context, conceptID int64, version int, model string, ords []int, vecs [][]float32, awaited bool) (int, error) {
	if len(ords) == 0 {
		return 0, nil
	}
	w := newWrite("set_chunk_embeddings")
	w.Bind("cn", ByID(w.I64s("ids", []int64{conceptID}), helix.PredEq("version", w.I64("version", int64(version)))))
	m := w.Str("model", model)
	for i, ord := range ords {
		n := strconv.Itoa(i)
		lane, set := "c"+n, "s"+n
		w.When(lane, "cn", helix.G().N(helix.NodeVar("cn")).Out(helixdb.EdgeHasChunk).
			Where(helix.PredAnd(helix.PredEq("ord", w.I64("ord"+n, int64(ord))), pendingFor(model, m))))
		// The chunk's place in the indexer's page goes with the flag: `queued`
		// stands on a chunk only while it is pending (RemoveProperty works
		// under its range index — measured on v0.0.21).
		w.Set(set, lane, lane, helix.Props{
			helix.Prop("embedding", w.F32s("vec"+n, vecs[i])),
			helix.Prop("embedding_model", m),
			helix.Prop("pending", helix.ExprVal(false)),
		}, "queued")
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
	for i := range ords {
		if ans.Has("s" + strconv.Itoa(i)) {
			set++
		}
	}
	return set, nil
}

// ListPendingChunks returns up to limit chunks that are pending for model —
// the worker's and `capsa index`'s work, which after a model switch is the
// whole corpus again.
func (r *Repo) ListPendingChunks(ctx context.Context, limit int, model string) ([]PendingChunk, error) {
	return r.ListPendingChunksAfter(ctx, limit, model, ChunkKey{})
}

// ListPendingChunksAfter is ListPendingChunks from after key on, in the
// order of `queued` — the concept's key, then the ordinal: every chunk comes
// with its concept's path, version and title. A pass over the chunks resumes
// after the last one it took, so a chunk the provider refused — still
// pending — is left behind the pass and tried again by the next. The key
// names a chunk by its concept and ordinal; one lookup translates it (the
// concept's key), and a concept that is gone (its chunks were replaced) puts
// the cursor back at the beginning.
//
// The page is the label-wide read of the flagged chunks on the range of
// `queued` — one bound, a seek at every depth — and adopts the model first
// (adoptModel). With no model named nothing is adopted, and a flagged chunk
// counts as pending: with nobody to embed for, the flag is what the
// installation marked. A chunk written before `queued` was kept is not
// listed: its concept's next write gives it one.
func (r *Repo) ListPendingChunksAfter(ctx context.Context, limit int, model string, after ChunkKey) ([]PendingChunk, error) {
	if err := r.adoptModel(ctx, model); err != nil {
		return nil, err
	}
	from, err := r.queuedAt(ctx, after)
	if err != nil {
		return nil, err
	}
	q := helix.ReadQuery("pending_chunks")
	q.VarAs("k", helix.G().NWithLabelWhere(helixdb.LabelChunk, helix.SourceAnd(
		helix.SourceEq("pending", q.ParamBool("flagged", true)),
		helix.SourceGt("queued", q.ParamString("after", from)))).
		OrderBy("queued", helix.OrderAsc).Limit(limit))
	// Two projections of the page's nodes: the chunks, and — behind each, in
	// the chunk's order — the one concept a chunk has. (A value_map'd
	// variable is a scalar stream: the nodes are bound once, on their own.)
	q.VarAs("kr", helix.G().N(helix.NodeVar("k")).ValueMap("$id", "ord", "heading", "text"))
	q.VarAs("cn", helix.G().N(helix.NodeVar("k")).In(helixdb.EdgeHasChunk).ValueMap("$id", "path", "version", "title"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("kr", "cn"), &out); err != nil {
		return nil, opErr("list pending chunks", err)
	}
	return pendingOf(out, "kr", "cn", false)
}

// ListPendingChunksOf returns the chunks of one concept that are pending for
// model, in ordinal order: what a write of that concept embeds at once. It
// reads that concept's chunks only, by the exact rule — no adoption, no
// write. A concept that is not there has none.
func (r *Repo) ListPendingChunksOf(ctx context.Context, conceptID int64, model string) ([]PendingChunk, error) {
	q := helix.ReadQuery("pending_chunks_of")
	ids := q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	m := q.ParamString("model", model)
	q.VarAs("cn", helix.G().N(helix.NodeParam(ids.Name)).ValueMap("$id", "path", "version", "title"))
	q.VarAs("k", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasChunk).
		Where(pendingFor(model, m)).OrderBy("ord", helix.OrderAsc).ValueMap("ord", "heading", "text"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("k", "cn"), &out); err != nil {
		return nil, opErr("list pending chunks", err)
	}
	return pendingOf(out, "k", "cn", true)
}

// pendingOf decodes a listing's answer: the chunk rows `chunks` and the
// concept rows `concepts` behind them. one is the listing of a single
// concept — its row is the one concept's, and every chunk is its; otherwise
// a concept row stands behind each chunk, in the chunk's order, and a
// chunk without one is the store's one invariant broken: an error, never a
// page that pairs a chunk with another's concept.
func pendingOf(out map[string]json.RawMessage, chunks, concepts string, one bool) ([]PendingChunk, error) {
	k, err := Rows(out[chunks])
	if err != nil {
		return nil, fmt.Errorf("list pending chunks: %w", err)
	}
	cn, err := Rows(out[concepts])
	if err != nil {
		return nil, fmt.Errorf("list pending chunks: %w", err)
	}
	if one && len(k) > 0 && len(cn) != 1 {
		return nil, fmt.Errorf("list pending chunks: %d concepts under one id", len(cn))
	}
	if !one && len(k) != len(cn) {
		return nil, fmt.Errorf("list pending chunks: %d chunks and %d concepts behind them", len(k), len(cn))
	}
	var errs []error
	for i := range cn {
		errs = append(errs, cn[i].Err())
	}
	list := make([]PendingChunk, len(k))
	for i := range k {
		c := cn[0]
		if !one {
			c = cn[i]
		}
		list[i] = PendingChunk{
			ConceptID: c.ID(), Ord: k[i].Int("ord"), Path: c.Str("path"),
			Heading: k[i].Str("heading"), Text: k[i].Str("text"), Version: c.Int("version"),
			Title: c.Str("title"),
		}
		errs = append(errs, k[i].Err())
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("list pending chunks: %w", err)
	}
	return list, nil
}

// queuedAt is the cursor's place in the order of `queued`: "" for the zero
// key and for a concept that is gone; otherwise the concept's key and the
// ordinal — whether or not a chunk stands there, the place is the same one
// the chunk was written with.
func (r *Repo) queuedAt(ctx context.Context, after ChunkKey) (string, error) {
	if after.ConceptID == 0 {
		return "", nil
	}
	q := helix.ReadQuery("queued_at")
	ids := q.ParamArray("ids", []int64{after.ConceptID}, helix.ParamTypeI64())
	q.VarAs("cn", helix.G().N(helix.NodeParam(ids.Name)).ValueMap("key"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("cn"), &out); err != nil {
		return "", opErr("list pending chunks", err)
	}
	rows, err := Rows(out["cn"])
	if err != nil {
		return "", fmt.Errorf("list pending chunks: %w", err)
	}
	if len(rows) == 0 {
		return "", nil
	}
	return queuedOf(rows[0].Str("key"), after.Ord), rows[0].Err()
}

// adoptModel makes the flag `pending` true for every chunk whose stored
// vector the model did not make, when the installation was last adopted to
// another model — and writes the marker last, awaited: the model, and beside
// it the one this adoption replaced (`replaced`), which the episodes' queue
// is asked by after a switch (lastIndexedModel). The vector is kept
// (never ranked for the model, overwritten when made again), and the chunk
// takes its place in the indexer's page: `queued`, set beside the flag. The
// walk is over the concepts, a page of them on the `key` range at a time,
// each page's stale chunks read under them and flagged adoptFlags at a
// time, unawaited — a corpus of any size is a sequence of bounded requests.
// With no model named nothing is adopted; a marker that already names the
// model is one read.
func (r *Repo) adoptModel(ctx context.Context, model string) error {
	if model == "" {
		return nil
	}
	const op = "adopt embedding model"
	row, found, err := r.One(ctx, helixdb.LabelMeta, "name", embeddingModelMarker, "model")
	if err != nil {
		return opErr(op, err)
	}
	if found && row.Str("model") == model {
		return row.Err()
	}
	var after string
	var batch []staleChunk
	for {
		page, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).After("key", after).Asc("key").Limit(adoptConcepts).Props("$id", "key"))
		if err != nil {
			return opErr(op, err)
		}
		if err := rowErr(page); err != nil {
			return opErr(op, err)
		}
		if len(page) == 0 {
			break
		}
		ids := make([]int64, len(page))
		for i := range page {
			ids[i] = page[i].ID()
		}
		stale, err := r.staleChunksOf(ctx, ids, model)
		if err != nil {
			return opErr(op, err)
		}
		batch = append(batch, stale...)
		if len(batch) >= adoptFlags {
			if err := r.flagStale(ctx, batch[:adoptFlags], model); err != nil {
				return opErr(op, err)
			}
			batch = batch[adoptFlags:]
		}
		after = page[len(page)-1].Str("key")
	}
	if len(batch) > 0 {
		if err := r.flagStale(ctx, batch, model); err != nil {
			return opErr(op, err)
		}
	}
	prev := ""
	if found {
		prev = row.Str("model")
	}
	w := newWrite("adopt_embedding_model")
	name := w.Str("name", embeddingModelMarker)
	m := w.Str("model", model)
	// Beside the model, the one this adoption replaced ("" when none was
	// adopted before): the episodes' queue is asked by it after a switch.
	was := w.Str("replaced", prev)
	w.Lookup("mk", helixdb.LabelMeta, "name", embeddingModelMarker)
	w.Unless("new_marker", "mk", helix.G().AddN(helixdb.LabelMeta, helix.Props{
		helix.Prop("name", name), helix.Prop("model", m), helix.Prop("replaced", was),
	}))
	w.Set("set_marker", "mk", "mk", helix.Props{helix.Prop("model", m), helix.Prop("replaced", was)})
	if _, err := r.Send(ctx, w); err != nil {
		return opErr(op, err)
	}
	return nil
}

// staleChunk is a chunk to flag in the adopt pass: the chunk by its id, and
// the place it takes in the indexer's page.
type staleChunk struct {
	id     int64
	queued string
}

// staleChunksOf reads, under the concepts ids, the chunks whose stored
// vector the model did not make (staleFor), each with its concept's key —
// one request: the concepts by id, their chunks with the rule, and the
// concept behind each of them, in the chunk's order.
func (r *Repo) staleChunksOf(ctx context.Context, ids []int64, model string) ([]staleChunk, error) {
	q := helix.ReadQuery("stale_chunks_of")
	cn := q.ParamArray("ids", ids, helix.ParamTypeI64())
	m := q.ParamString("stale_model", model)
	q.VarAs("k", helix.G().N(helix.NodeParam(cn.Name)).Out(helixdb.EdgeHasChunk).Where(staleFor(m)))
	q.VarAs("kr", helix.G().N(helix.NodeVar("k")).ValueMap("$id", "ord"))
	q.VarAs("ck", helix.G().N(helix.NodeVar("k")).In(helixdb.EdgeHasChunk).ValueMap("key"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("kr", "ck"), &out); err != nil {
		return nil, err
	}
	k, err := Rows(out["kr"])
	if err != nil {
		return nil, fmt.Errorf("stale chunks: %w", err)
	}
	ck, err := Rows(out["ck"])
	if err != nil {
		return nil, fmt.Errorf("stale chunks: %w", err)
	}
	if len(k) != len(ck) {
		return nil, fmt.Errorf("stale chunks: %d chunks and %d concepts behind them", len(k), len(ck))
	}
	stale := make([]staleChunk, 0, len(k))
	for i := range k {
		stale = append(stale, staleChunk{id: k[i].ID(), queued: queuedOf(ck[i].Str("key"), k[i].Int("ord"))})
	}
	return stale, errors.Join(rowErr(k), rowErr(ck))
}

// flagStale flags the chunks in one request, unawaited: each by its id and
// still stale for the model — judged inside the request, on what stands
// when it runs — with `pending` true and its `queued`. The marker of the
// adoption is written after every batch, awaited (adoptModel): one awaited
// write makes the earlier ones durable (doc.go, "A sequence of requests").
func (r *Repo) flagStale(ctx context.Context, batch []staleChunk, model string) error {
	w := newWrite("flag_stale_chunks")
	m := w.Str("stale_model", model)
	for i := range batch {
		n := strconv.Itoa(i)
		w.Bind("c"+n, ByID(w.I64s("ids"+n, []int64{batch[i].id}), staleFor(m)))
		w.Set("s"+n, "c"+n, "c"+n, helix.Props{
			helix.Prop("pending", helix.ExprVal(true)), helix.Prop("queued", w.Str("queued"+n, batch[i].queued)),
		})
	}
	_, err := r.Send(ctx, w, Unawaited())
	return err
}

// CountPendingChunks returns how many chunks of the bundle (of every bundle
// when bundleID is "") are pending for model — no vector, or one another or
// no recorded model made. With no model named only a missing vector counts.
// A status read: the exact rule on the chunks, and nothing is written.
func (r *Repo) CountPendingChunks(ctx context.Context, bundleID, model string) (int, error) {
	return r.countChunksWhere(ctx, "count pending chunks", bundleID, model, false)
}

// CountChunks returns how many chunks the graph holds, over every bundle:
// a count over the label, alone in its request. The status of the whole
// installation pairs it with CountPendingChunks — indexed is the difference
// — where the listing's rows would walk every chunk. Alone on purpose: two
// counts in one request once came back under each other's names, and that
// was not understood (the report of step U1g has the numbers).
func (r *Repo) CountChunks(ctx context.Context) (int64, error) {
	const op = "count chunks"
	q := helix.ReadQuery("count_chunks_total")
	q.VarAs("n", helix.G().NWithLabel(helixdb.LabelChunk).Count())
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

// CountStaleEmbeddings returns how many chunks of the bundle (of every
// bundle when bundleID is "") carry a vector the model did not make: one
// another model made, or one of no recorded model. Zero when no model is
// named.
func (r *Repo) CountStaleEmbeddings(ctx context.Context, bundleID, model string) (int, error) {
	if model == "" {
		return 0, nil
	}
	return r.countChunksWhere(ctx, "count stale embeddings", bundleID, model, true)
}

// countChunksWhere is the one count of the chunks under a bundle — of the
// whole label when bundleID is "" — that are pending for the model, or whose
// vector is stale for it.
func (r *Repo) countChunksWhere(ctx context.Context, op, bundleID, model string, stale bool) (int, error) {
	q := helix.ReadQuery("count_chunks")
	var t *helix.Traversal
	if bundleID == "" {
		t = helix.G().NWithLabel(helixdb.LabelChunk)
	} else {
		t = helix.G().NWithLabelWhere(helixdb.LabelBundle, helix.SourceEq("id", q.ParamString("bundle", bundleID))).
			Out(helixdb.EdgeHasConcept).Out(helixdb.EdgeHasChunk)
	}
	m := q.ParamString("model", model)
	rule := pendingFor(model, m)
	if stale {
		rule = staleFor(m)
	}
	q.VarAs("n", t.Where(rule).Count())
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("n"), &out); err != nil {
		return 0, opErr(op, err)
	}
	n, err := countOf(out["n"])
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	return int(n), nil
}

// countOf reads a count's answer whatever the wire wraps it in: the number
// alone, or alone in a list, or the one value of an object.
func countOf(raw json.RawMessage) (int64, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return 0, fmt.Errorf("a count's answer: %w", err)
	}
	for {
		switch x := v.(type) {
		case json.Number:
			n, err := x.Int64()
			if err != nil {
				return 0, fmt.Errorf("a count's answer: %w", err)
			}
			return n, nil
		case []any:
			if len(x) == 0 {
				return 0, nil
			}
			v = x[0]
		case map[string]any:
			if len(x) == 0 {
				return 0, nil
			}
			for _, item := range x {
				v = item
				break
			}
		default:
			return 0, fmt.Errorf("a count's answer is a %T, not a number", v)
		}
	}
}

// ChunkSummary is one chunk of a concept as a listing shows it: its place,
// its heading, how large its text is and a fingerprint of what it says —
// the heading and the text hashed — and the state of its vector: the model
// that made it, or pending. Never the text, never the vector.
type ChunkSummary struct {
	Ord            int    `json:"ord"`
	Heading        string `json:"heading"`
	Size           int    `json:"size"`
	Hash           string `json:"hash"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	Pending        bool   `json:"pending"`
}

// ListChunksOf lists the chunks of one concept in ordinal order, after the
// ordinal after (−1: from the first) — at most limit, every one when limit
// is 0. One native read with one bound, read twice in the request: the page
// with what it shows, and the ordinals that are pending for model — by the
// exact rule (pendingFor), whatever the `pending` flag says. The texts cross
// to capsa to be measured and hashed; only the size and the hash return.
func (r *Repo) ListChunksOf(ctx context.Context, conceptID int64, after, limit int, model string) ([]ChunkSummary, error) {
	q := helix.ReadQuery("chunks_of")
	ids := q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	bound := helix.PredGt("ord", q.ParamI64("after", int64(after)))
	walk := helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasChunk).Where(bound).
		OrderBy("ord", helix.OrderAsc)
	if limit > 0 {
		walk = walk.Limit(limit)
	}
	q.VarAs("k", walk.ValueMap("ord", "heading", "text", "embedding_model"))
	m := q.ParamString("model", model)
	q.VarAs("p", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasChunk).
		Where(helix.PredAnd(bound, pendingFor(model, m))).ValueMap("ord"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("k", "p"), &out); err != nil {
		return nil, opErr("list chunks", err)
	}
	rows, err := Rows(out["k"])
	if err != nil {
		return nil, fmt.Errorf("list chunks: %w", err)
	}
	pendingRows, err := Rows(out["p"])
	var errs []error
	if err != nil {
		return nil, fmt.Errorf("list chunks: %w", err)
	}
	pending := make(map[int]bool, len(pendingRows))
	for i := range pendingRows {
		pending[pendingRows[i].Int("ord")] = true
		errs = append(errs, pendingRows[i].Err())
	}
	chunks := make([]ChunkSummary, len(rows))
	for i := range rows {
		heading, text := rows[i].Str("heading"), rows[i].Str("text")
		sum := sha256.Sum256([]byte(heading + "\x00" + text))
		chunks[i] = ChunkSummary{
			Ord: rows[i].Int("ord"), Heading: heading, Size: len(text), Hash: hex.EncodeToString(sum[:]),
			EmbeddingModel: rows[i].Str("embedding_model"), Pending: pending[rows[i].Int("ord")],
		}
		errs = append(errs, rows[i].Err())
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("list chunks: %w", err)
	}
	return chunks, nil
}
