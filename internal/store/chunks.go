package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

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
	q.VarAs("kr", helix.G().N(helix.NodeVar("k")).ValueMap(propID, "ord", "heading", propText))
	q.VarAs("cn", helix.G().N(helix.NodeVar("k")).In(helixdb.EdgeHasChunk).ValueMap(propID, propPath, propVersion, propTitle))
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
	q.VarAs("cn", helix.G().N(helix.NodeParam(ids.Name)).ValueMap(propID, propPath, propVersion, propTitle))
	q.VarAs("k", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasChunk).
		Where(pendingFor(model, m)).OrderBy("ord", helix.OrderAsc).ValueMap("ord", "heading", propText))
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
	k, cn, err := pendingRowsOf(out, chunks, concepts, one)
	if err != nil {
		return nil, err
	}
	return pendingListOf(k, cn, one)
}

// pendingRowsOf decodes a listing's answer — the chunk rows and the concept
// rows behind them — and holds the pairing: under the listing of one concept
// there is one concept's row, and under another listing a concept row stands
// behind each chunk, in the chunk's order; the store's one invariant broken
// is an error, never a page that pairs a chunk with another's concept.
func pendingRowsOf(out map[string]json.RawMessage, chunks, concepts string, one bool) (k, cn []Row, err error) {
	k, err = Rows(out[chunks])
	if err != nil {
		return nil, nil, fmt.Errorf("list pending chunks: %w", err)
	}
	cn, err = Rows(out[concepts])
	if err != nil {
		return nil, nil, fmt.Errorf("list pending chunks: %w", err)
	}
	if one && len(k) > 0 && len(cn) != 1 {
		return nil, nil, fmt.Errorf("list pending chunks: %d concepts under one id", len(cn))
	}
	if !one && len(k) != len(cn) {
		return nil, nil, fmt.Errorf("list pending chunks: %d chunks and %d concepts behind them", len(k), len(cn))
	}
	return k, cn, nil
}

// pendingListOf is the page: each chunk with the concept behind it — the one
// concept's row, or the row of its own order — and the fields of both read;
// a row that did not decode is an error.
func pendingListOf(k, cn []Row, one bool) ([]PendingChunk, error) {
	errs := make([]error, 0, len(cn)+len(k))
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
			ConceptID: c.ID(), Ord: k[i].Int("ord"), Path: c.Str(propPath),
			Heading: k[i].Str("heading"), Text: k[i].Str(propText), Version: c.Int(propVersion),
			Title: c.Str(propTitle),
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
	q.VarAs("cn", helix.G().N(helix.NodeParam(ids.Name)).ValueMap(propKey))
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
	return queuedOf(rows[0].Str(propKey), after.Ord), rows[0].Err()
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
	q.VarAs("k", walk.ValueMap("ord", "heading", propText, "embedding_model"))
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
		heading, text := rows[i].Str("heading"), rows[i].Str(propText)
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
