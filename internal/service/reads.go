package service

import (
	"context"
	"math"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept's reads are counts of use, answered to the one who curates: they rank nothing and judge nothing. The
// store keeps the counts; the two derived figures are computed here when they are answered, so nothing stored has to
// change when a reader would weigh them otherwise.

// readWeight is what one show at the first place counts: a show at a lower place counts less.
const readWeight = 1000

// readDecimals is how many decimals the two derived figures are rounded to.
const readDecimals = 3

// Reads is a concept's reads as they are answered: the four counts the store keeps, the time of the last show and of
// the last opening (each absent until it first happens), and two figures computed from the counts. RankWeight is the
// mean place of the shows: one when the concept was always first, a half at the third place. Use weighs a direct read
// like one first place. Use is a key to sort by and never a verdict: every input of it stands in this object.
type Reads struct {
	ShownVector  int64      `json:"shown_vector"`
	ShownWord    int64      `json:"shown_word"`
	ShownW       int64      `json:"shown_w"`
	Opened       int64      `json:"opened"`
	LastShownAt  *time.Time `json:"last_shown_at,omitempty"`
	LastOpenedAt *time.Time `json:"last_opened_at,omitempty"`
	RankWeight   float64    `json:"rank_weight"`
	Use          float64    `json:"use"`
}

// readsOf computes a concept's reads from what the store keeps. A concept that was never read answers zeros and no
// stamp: there is no row to read, and the zero of the store's Reads is what it has.
func readsOf(r store.Reads) Reads {
	out := Reads{ShownVector: r.ShownVector, ShownWord: r.ShownWord, ShownW: r.ShownW, Opened: r.Opened,
		LastShownAt: r.LastShownAt, LastOpenedAt: r.LastOpenedAt}
	if shown := r.ShownVector + r.ShownWord; shown > 0 {
		out.RankWeight = rounded(float64(r.ShownW) / (readWeight * float64(shown)))
	}
	out.Use = rounded(float64(r.Opened) + float64(r.ShownW)/readWeight)
	return out
}

// shownWeight is what one show adds to a concept's shown_w: the discount of DCG, readWeight / log2(rank + 1) with the
// rank from 1, to the integer. The first place is 1000, the third 500, the tenth 289. A rank before the first counts
// nothing.
func shownWeight(rank int) int64 {
	if rank < 1 {
		return 0
	}
	return int64(math.Round(readWeight / math.Log2(float64(rank+1))))
}

// shownDeltas is what one answer grows its concepts by: a concept once, however many of its chunks are
// in the answer, at its first place, by the leg that placed that hit. st is the answer's hits and res the
// answer as the service makes it, one hit for one.
func shownDeltas(st *searchState, res *Result) []store.ReadDelta {
	out := make([]store.ReadDelta, 0, len(res.Hits))
	seen := make(map[int64]struct{}, len(res.Hits))
	for i := range res.Hits {
		id := st.hits[i].ConceptID
		if _, twice := seen[id]; twice {
			continue
		}
		seen[id] = struct{}{}
		d := store.ReadDelta{ConceptID: id, ShownW: shownWeight(i + 1)}
		if res.Hits[i].Source == ModeVector {
			d.ShownVector = 1
		} else {
			d.ShownWord = 1
		}
		out = append(out, d)
	}
	return out
}

// countReads grows the reads by the deltas, in the lane the query log's row takes: unawaited, its error
// dropped. A failure is one log line of how many deltas were lost — a count, never a text — and never an
// error to the caller: an answer is not lost for a count.
func (s *Service) countReads(ctx context.Context, deltas []store.ReadDelta) {
	if len(deltas) == 0 {
		return
	}
	if err := s.repo.GrowReads(ctx, deltas, store.Unawaited()); err != nil {
		s.logger.Warn("capsa: concept reads not counted", "lost", len(deltas), "error", err)
	}
}

// rounded is a figure to readDecimals: the store keeps integers, and a figure answered with more digits would claim
// a precision the counts do not have.
func rounded(v float64) float64 {
	const ten = 10
	scale := math.Pow(ten, readDecimals)
	return math.Round(v*scale) / scale
}
