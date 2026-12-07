package store

import (
	"context"
	"fmt"
	"strconv"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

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
	w.Bind("cn", ByID(w.I64s("ids", []int64{conceptID}), helix.PredEq(propVersion, w.I64(propVersion, int64(version)))))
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
