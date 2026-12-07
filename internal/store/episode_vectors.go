package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// SetEpisodeEmbeddings stores the backlog vector of each episode, with the
// model that made it. Every vector is checked before anything is written,
// as the chunk embeddings are: one unusable vector would fail a whole batch
// and look like a queue that never embeds. A vector lands only on an
// episode that still waits and has no vector of this model yet: one embedded
// meanwhile by the same model keeps its vector (a late answer of the provider
// is a no-op), one of another model gets this one — the re-embedding a model
// switch needs — and a marked episode keeps none.
func (r *Repo) SetEpisodeEmbeddings(ctx context.Context, ids []int64, model string, vecs [][]float32) error {
	if len(ids) != len(vecs) {
		return fmt.Errorf("episode embeddings: %d ids for %d vectors", len(ids), len(vecs))
	}
	if model == "" {
		return errors.New("episode embeddings: a vector is stored with the model that made it")
	}
	for i, v := range vecs {
		if !validVector(v, r.dim) {
			return fmt.Errorf("episode embeddings: episode %d has an unusable vector (length %d, NaN, Inf or all zero; the width is %d)", ids[i], len(v), r.dim)
		}
	}
	for len(ids) > 0 {
		n := min(len(ids), episodeVectorChunk)
		if err := r.setEpisodeVectors(ctx, ids[:n], model, vecs[:n]); err != nil {
			return fmt.Errorf("store episode embeddings: %w", err)
		}
		ids, vecs = ids[n:], vecs[n:]
	}
	return nil
}

// setEpisodeVectors stores one chunk: a guarded set per episode, all in one
// request.
func (r *Repo) setEpisodeVectors(ctx context.Context, ids []int64, model string, vecs [][]float32) error {
	w := newWrite("episode_embeddings")
	m := w.Str("model", model)
	for i, id := range ids {
		e, s := "e"+strconv.Itoa(i), "s"+strconv.Itoa(i)
		w.Lookup(e, helixdb.LabelEpisode, "seq", w.I64("_id"+strconv.Itoa(i), id))
		lane := Of(e, helix.PredEq("pending", true),
			helix.PredOr(helix.PredEq("embedded", false), helix.PredNeq("embedding_model", m)))
		w.If(s, helix.VarNotEmpty(e), lane.
			SetProperty("embedding", vecs[i]).
			SetProperty("embedding_model", m).
			SetProperty("embedded", helix.ExprVal(true)))
	}
	if _, err := r.Send(ctx, w); err != nil {
		return err
	}
	return nil
}

// EpisodeNeighbors returns, for each of the ids, its k nearest other waiting
// episodes of the bundle that have a vector, best first, with the cosine
// between their backlog vectors. Waiting episodes only — a consolidated one
// is no sibling, its vector is gone — and of the model of the episode asked
// about: two models' vectors are not comparable. The search ranks the
// bundle's waiting vectors within the candidate set (exact up to
// episodeSearchCap's note), one search per asked episode, because the query
// is that episode's own vector; the asked episode is its own nearest hit and
// is dropped. An asked episode without a vector gets no entry.
func (r *Repo) EpisodeNeighbors(ctx context.Context, bundleID string, ids []int64, k int) (map[int64][]EpisodeRef, error) {
	out := make(map[int64][]EpisodeRef, len(ids))
	if len(ids) == 0 || k <= 0 {
		return out, nil
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelEpisode).Eq("bundle_id", bundleID).
		InInts("seq", ids).Props("seq", "embedding", "embedding_model"))
	if err != nil {
		return nil, opErr("episode neighbors", err)
	}
	q, asked, names, err := neighborQuery(bundleID, rows, k)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return out, nil
	}
	var hits map[string]json.RawMessage
	if err := r.read(ctx, q.Returning(names...), &hits); err != nil {
		return nil, fmt.Errorf("episode neighbors: %w", mapErr(err))
	}
	return neighborRefs(hits, asked, k)
}

// neighborQuery is the neighbors' request: the bundle's waiting episodes
// that have a vector are the candidates, and each asked episode that has a
// vector of its own gets one search entry — named for its row, and kept by
// the episode it was made for. An asked episode without a vector gets none.
func neighborQuery(bundleID string, rows []Row, k int) (q *helix.ReadQueryBuilder, asked map[string]int64, names []string, err error) {
	q = helix.ReadQuery("episode_neighbors")
	candidates := helix.SourceAnd(
		helix.SourceEq("bundle_id", q.ParamString("_bundle", bundleID)),
		helix.SourceEq("pending", true), helix.SourceEq("embedded", true))
	width := q.ParamI64("k", int64(min(k+1, episodeSearchCap)))
	asked = map[string]int64{} // the search entry, by the episode it was made for
	for i := range rows {
		vector := rows[i].Vec("embedding")
		if err := rows[i].Err(); err != nil {
			return nil, nil, nil, fmt.Errorf("episode neighbors: %w", err)
		}
		if vector == nil {
			continue // no vector yet: no direction to compare by
		}
		name := "n" + strconv.Itoa(i)
		q.VarAs(name, helix.G().NWithLabelWhere(helixdb.LabelEpisode, candidates).
			Where(helix.PredEq("embedding_model", q.ParamString("_m"+strconv.Itoa(i), rows[i].Str("embedding_model")))).
			VectorSearchNodesWithin(helixdb.LabelEpisode, "embedding", vector, width).
			ValueMap("seq", "$distance"))
		asked[name], names = rows[i].Int64("seq"), append(names, name)
	}
	return q, asked, names, nil
}

// neighborRefs is the neighbors' answer: for each search entry, the other
// episodes it found — the asked one dropped — best first by the likeness,
// a tie broken by id, k at most.
func neighborRefs(hits map[string]json.RawMessage, asked map[string]int64, k int) (map[int64][]EpisodeRef, error) {
	out := make(map[int64][]EpisodeRef, len(asked))
	for name, id := range asked {
		found, err := Rows(hits[name])
		if err != nil {
			return nil, fmt.Errorf("episode neighbors: %w", err)
		}
		refs := make([]EpisodeRef, 0, k)
		for i := range found {
			if other, dist := found[i].Int64("seq"), found[i].Float64("$distance"); other != id && other > 0 {
				// $distance under cosine is (1 − cos)/2: the likeness is 1 − 2·d.
				refs = append(refs, EpisodeRef{ID: other, Score: float32(1 - 2*dist)})
			}
			if err := found[i].Err(); err != nil {
				return nil, fmt.Errorf("episode neighbors: %w", err)
			}
		}
		slices.SortStableFunc(refs, func(a, b EpisodeRef) int {
			if a.Score != b.Score {
				return cmp.Compare(b.Score, a.Score) // the likeness, greatest first
			}
			return cmp.Compare(a.ID, b.ID) // a tie breaks by id
		})
		out[id] = refs[:min(len(refs), k)]
	}
	return out, nil
}
