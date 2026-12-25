package service

// The confidence of the word leg's answer: the base's threshold and the flag it raises.

import (
	"slices"
	"strings"
)

// BM25's figure is each database's own — its statistics are its index's — so the line under which a best score
// is a doubt cannot be one number for every base: it is read from the base's own history in the query log.
const (
	// wordThresholdPercentile is the share of a base's asks, answered by its words, that stand under its
	// threshold: the fifth percentile of their best scores. Through the product on SciFact (2026-12-24) a line
	// there flagged 95 of 100 questions out of the domain and 4 of 100 of the base's own.
	wordThresholdPercentile = 5
	// wordThresholdDays is the window a base's history is read in. Bounded, as the misses' window is: a base's
	// words and its questions move on, and a line read over an old history would be another base's. The query
	// log keeps its rows thirty days at most, so a window of a week is always whole.
	wordThresholdDays = 7
	// wordThresholdMinAsks is how many asks a base's window holds before its threshold stands. A hundred, so the
	// fifth of them is the fifth row from the bottom and not one of the first few: under it a base's opening
	// asks — an import's checks, one question asked twice — would set its line, and a line set by chance flags
	// the true or trusts the foreign. A base under it has no threshold, and its word answers name no doubt.
	wordThresholdMinAsks = 100
)

// wordThreshold is a base's threshold: the wordThresholdPercentile-th percentile of the best scores of the
// asks that answered by its whole terms, by the nearest rank — the score of the first row at or over that
// share of them, counted from the lowest. ok is false under wordThresholdMinAsks scores: the base has no
// threshold. The scores are not changed.
func wordThreshold(best []float32) (threshold float32, ok bool) {
	if len(best) < wordThresholdMinAsks {
		return 0, false
	}
	sorted := slices.Clone(best)
	slices.Sort(sorted)
	rank := (len(sorted)*wordThresholdPercentile + 99) / 100
	return sorted[rank-1], true
}

// wordDoubt says whether a word answer's best score stands under the base's threshold. The hits of the answer
// are never hidden by it: the flag names the doubt, and the agent decides. A base without a threshold (zero)
// doubts nothing. A reranked word answer is judged by the search's own scores, which the state kept in before,
// never by the reranker's.
func wordDoubt(st *searchState) bool {
	if st.threshold <= 0 || len(st.hits) == 0 {
		return false
	}
	best := st.hits[0].Score
	if strings.HasSuffix(st.mode, rerankSuffix) {
		var kept bool
		for i := range st.hits {
			if sc, ok := st.before[keyOf(&st.hits[i])]; ok && (!kept || sc > best) {
				best, kept = sc, true
			}
		}
		if !kept {
			return false
		}
	}
	return best < st.threshold
}

// wordAnswered says whether the word leg is the leg that answered: the answer's mode is the word search's,
// with or without a reranker's order.
func wordAnswered(st *searchState) bool {
	return strings.TrimSuffix(st.mode, rerankSuffix) == modeFTS
}
