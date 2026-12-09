package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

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
	row, found, err := r.One(ctx, helixdb.LabelMeta, propName, embeddingModelMarker, "model")
	if err != nil {
		return opErr(op, err)
	}
	if found && row.Str("model") == model {
		return row.Err()
	}
	if err := r.flagForeignVectors(ctx, op, model); err != nil {
		return err
	}
	prev := ""
	if found {
		prev = row.Str("model")
	}
	return r.writeAdoption(ctx, op, model, prev)
}

// flagForeignVectors is the adopt pass's walk: a page of concepts on the key
// range at a time, each page's stale chunks read under them and flagged
// adoptFlags at a time, unawaited — a corpus of any size is a sequence of
// bounded requests — and what the last page leaves flagged at the end.
func (r *Repo) flagForeignVectors(ctx context.Context, op, model string) error {
	var after string
	var batch []staleChunk
	for {
		ids, next, err := r.conceptKeyPage(ctx, after)
		if err != nil {
			return opErr(op, err)
		}
		if len(ids) == 0 {
			break
		}
		stale, err := r.staleChunksOf(ctx, ids, model)
		if err != nil {
			return opErr(op, err)
		}
		if err := r.queueNear(ctx, ids); err != nil {
			return opErr(op, err)
		}
		batch = append(batch, stale...)
		if len(batch) >= adoptFlags {
			if err := r.flagBatch(ctx, op, model, batch[:adoptFlags]); err != nil {
				return err
			}
			batch = batch[adoptFlags:]
		}
		after = next
	}
	if len(batch) > 0 {
		if err := r.flagBatch(ctx, op, model, batch); err != nil {
			return err
		}
	}
	return nil
}

// conceptKeyPage reads one page of the concepts on the key range, past a
// key: their ids, and the key the next page starts past (nothing, on a page
// that is empty). A row that did not decode is an error.
func (r *Repo) conceptKeyPage(ctx context.Context, after string) (ids []int64, next string, err error) {
	page, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).After(propKey, after).Asc(propKey).Limit(adoptConcepts).Props(propID, propKey))
	if err != nil {
		return nil, "", err
	}
	if err := rowErr(page); err != nil {
		return nil, "", err
	}
	if len(page) == 0 {
		return nil, "", nil
	}
	ids = make([]int64, len(page))
	for i := range page {
		ids[i] = page[i].ID()
	}
	return ids, page[len(page)-1].Str(propKey), nil
}

// flagBatch flags one batch of stale chunks, as flagStale sends it.
func (r *Repo) flagBatch(ctx context.Context, op, model string, batch []staleChunk) error {
	if err := r.flagStale(ctx, batch, model); err != nil {
		return opErr(op, err)
	}
	return nil
}

// writeAdoption writes the marker, last and awaited: the model, and beside
// it the one this adoption replaced ("" when none was adopted before).
func (r *Repo) writeAdoption(ctx context.Context, op, model, prev string) error {
	w := newWrite("adopt_embedding_model")
	name := w.Str(propName, embeddingModelMarker)
	m := w.Str("model", model)
	// Beside the model, the one this adoption replaced ("" when none was
	// adopted before): the episodes' queue is asked by it after a switch.
	was := w.Str("replaced", prev)
	w.Lookup("mk", helixdb.LabelMeta, propName, embeddingModelMarker)
	w.Unless("new_marker", "mk", helix.G().AddN(helixdb.LabelMeta, helix.Props{
		helix.Prop(propName, name), helix.Prop("model", m), helix.Prop("replaced", was),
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
	q.VarAs("kr", helix.G().N(helix.NodeVar("k")).ValueMap(propID, "ord"))
	q.VarAs("ck", helix.G().N(helix.NodeVar("k")).In(helixdb.EdgeHasChunk).ValueMap(propKey))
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
		stale = append(stale, staleChunk{id: k[i].ID(), queued: queuedOf(ck[i].Str(propKey), k[i].Int("ord"))})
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
