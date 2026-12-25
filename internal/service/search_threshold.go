package service

// The confidence of the word leg's answer: the base's threshold and the flag it raises.

import (
	"context"
	"slices"
	"strings"
	"time"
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
	// wordThresholdSpan is how long the bases' lines stand as read. The history is a window of days and its
	// fifth percentile moves by a row's score at a time, while a read walks the window's rows: read on every
	// search, each would walk it for a line that no answer inside the span could tell from the last.
	wordThresholdSpan = time.Minute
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
	// An answer of the plain index is judged by no line: the base's is the normalised words', and the two BM25
	// indexes are not one measure.
	if st.asWritten || st.threshold <= 0 || len(st.hits) == 0 {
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

// baseThreshold is the line of the base a search names — "" when it names none, the searches of every base being
// a base of their own in the log — and zero when the base has none. The lines of every base are read together
// and stand for wordThresholdSpan: a search inside the span reads the memory alone.
func (s *search) baseThreshold(ctx context.Context, bundleID string) float32 {
	s.thresholdsMu.Lock()
	fresh := s.thresholds != nil && s.now().Sub(s.thresholdsAt) < wordThresholdSpan
	s.thresholdsMu.Unlock()
	if !fresh {
		s.readThresholds(ctx)
	}
	s.thresholdsMu.Lock()
	defer s.thresholdsMu.Unlock()
	return s.thresholds[bundleID]
}

// readThresholds reads the bases' history — the best scores of the word mode's searches over the window, as the
// log keeps them — and keeps the line of each base that has one. A read that fails keeps no line and is one log
// line: no base names a doubt until a read lands, and the span stands all the same, so a store that fails is
// asked once a span and not by every search. Two searches that find the lines stale both read, and the one that
// lands last is kept: nothing is held across the store's call.
func (s *search) readThresholds(ctx context.Context) {
	scores, err := s.repo.BestScores(ctx, s.now().Add(-wordThresholdDays*24*time.Hour), modeFTS)
	lines := make(map[string]float32, len(scores))
	if err != nil {
		s.logger.Warn("capsa: the bases' word thresholds were not read, naming no doubt", "error", err)
	} else {
		for base, best := range scores {
			if line, ok := wordThreshold(best); ok {
				lines[base] = line
			}
		}
	}
	s.thresholdsMu.Lock()
	defer s.thresholdsMu.Unlock()
	s.thresholds, s.thresholdsAt = lines, s.now()
}
