package service

import (
	"cmp"
	"context"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// rrfK is the constant of the reciprocal-rank fusion: a chunk at rank r in a
// leg adds 1 / (rrfK + r) to its score, the rank from 1. 60 is what the one
// report that measured a hybrid fused with (docs/eval/rerank.md: the
// vectors' 20 best chunks with the word search's 20, before the graph), and
// the common default since Cormack, Buettcher and Clarke's "Reciprocal Rank
// Fusion outperforms Condorcet and individual rank learning" (2009). It is
// not tuned on the graph: another number is written only after it is
// measured there.
const rrfK = 60

// chunkKey is what a chunk is known by across the two legs of the hybrid:
// its concept and its place in it.
type chunkKey struct {
	concept int64
	ord     int
}

// fuseRRF fuses the two orders of the hybrid — the vector leg and the word
// leg — by reciprocal rank: a chunk's score is the sum of 1 / (rrfK + rank)
// over the legs it is in, so a chunk both legs found ranks above one either
// found alone; among equal scores the vector leg's order stands (a stable
// sort over it, the word leg's own hits after it in their order). A chunk
// known to neither leg is not in the answer. The score is of this mode
// alone — not a cosine, not a BM25 score, not comparable with another
// mode's.
func fuseRRF(vectors, words []store.Hit) []store.Hit {
	fused := make([]store.Hit, 0, len(vectors)+len(words))
	at := make(map[chunkKey]int, len(vectors)+len(words))
	add := func(h *store.Hit, rank int) {
		key := chunkKey{h.ConceptID, h.Ord}
		if i, ok := at[key]; ok {
			fused[i].Score += 1 / float32(rrfK+rank)
			return
		}
		at[key] = len(fused)
		fused = append(fused, *h)
		fused[len(fused)-1].Score = 1 / float32(rrfK+rank)
	}
	for i := range vectors {
		add(&vectors[i], i+1)
	}
	for i := range words {
		add(&words[i], i+1)
	}
	slices.SortStableFunc(fused, func(a, b store.Hit) int { return cmp.Compare(b.Score, a.Score) })
	return fused
}

// searchHybrid is the hybrid's second leg and its fusion (CAPSA_SEARCH_HYBRID
// on, an embeddings provider having answered): the word search under the
// same filter as the vector search — the token's bundle restriction, the
// type, the tags, the current statuses — and as wide, reading no vector (a
// chunk waiting for one, or made by another model, is found by its words),
// then the two orders fused by reciprocal rank. The vector leg carries the
// key-term boost of the vector search (keyBoost) before it is fused: the
// boost was measured on a cosine's scale, where a term is worth a place or
// two, and on an RRF score +0.02 a term would be worth a hundred ranks —
// the leg keeps the order the vector search answers in, and the fusion
// weighs it against the word order. A failing leg fails the search, as a
// failing search does; only the reranker falls back (rule 7).
func (s *Service) searchHybrid(ctx context.Context, text string, f *store.Filter, vectors []store.Hit, width int) (fused, leg []store.Hit, err error) {
	leg = keyBoost(vectors, Terms(text))
	words := *f
	words.EmbeddingModel = ""
	hits, err := s.repo.SearchFTS(ctx, text, &words, width)
	if err != nil {
		return nil, nil, wrap("hybrid word search", err)
	}
	return fuseRRF(leg, hits), leg, nil
}
