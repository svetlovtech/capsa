package service

import (
	"cmp"
	"math"
	"slices"
)

// RRFK is the k of the reciprocal-rank fusion: a rank's share is 1 / (RRFK + rank).
const RRFK = 60

// FuseRRF fuses the two legs' ranked answers by reciprocal-rank fusion at k = RRFK, keyed by
// the chunk `keyOf` names: a chunk's score is 1 / (RRFK + rank) summed over the legs that
// found it, each rank one-based in its leg; a tie keeps the vector leg's rank, then the word
// leg's, and a full tie keeps the legs' own order. It answers the entries in the fused order,
// best first, with their fused scores beside them. One copy: the benchmark's rrf-60 arm
// (internal/eval) scores its candidates with it too.
func FuseRRF[T any, K comparable](vector, word []T, keyOf func(*T) K) (fused []T, scores []float64) {
	type entry struct {
		item   T
		rv, rf int // the chunk's rank in the leg, one-based; 0 — the leg did not return it
	}
	entries := make([]entry, 0, len(vector)+len(word))
	at := make(map[K]int, len(vector)+len(word))
	for i := range vector {
		k := keyOf(&vector[i])
		at[k] = len(entries)
		entries = append(entries, entry{item: vector[i], rv: i + 1})
	}
	for i := range word {
		k := keyOf(&word[i])
		if p, ok := at[k]; ok {
			entries[p].rf = i + 1
			continue
		}
		at[k] = len(entries)
		entries = append(entries, entry{item: word[i], rf: i + 1})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		if c := cmp.Compare(rrfScore(a.rv, a.rf), rrfScore(b.rv, b.rf)); c != 0 {
			return -c
		}
		if c := cmp.Compare(rrfOrder(a.rv), rrfOrder(b.rv)); c != 0 {
			return c
		}
		return cmp.Compare(rrfOrder(a.rf), rrfOrder(b.rf))
	})
	fused = make([]T, len(entries))
	scores = make([]float64, len(entries))
	for i := range entries {
		fused[i] = entries[i].item
		scores[i] = rrfScore(entries[i].rv, entries[i].rf)
	}

	return fused, scores
}

// rrfScore is the fusion's score: 1 / (k + rank) summed over the legs that found the chunk,
// each rank one-based; a leg that did not return it adds nothing.
func rrfScore(ranks ...int) float64 {
	s := 0.0
	for _, r := range ranks {
		if r > 0 {
			s += 1 / (RRFK + float64(r))
		}
	}
	return s
}

// rrfOrder reads a leg's rank as the fused order compares them: a leg that did not return
// the chunk loses to every rank.
func rrfOrder(rank int) int {
	if rank == 0 {
		return math.MaxInt
	}
	return rank
}
