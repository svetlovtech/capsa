package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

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
	return countWithin(v)
}

// countWithin reads the one value a count's answer holds through what the
// wire wrapped it in: the first of a list, the one value of an object. An
// empty one is no count; a value of another type is an error.
func countWithin(v any) (int64, error) {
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
