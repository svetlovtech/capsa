package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// signalHits is a known hit list in a search's order: the score falls, and
// the trust tier and the staleness cut across it.
func signalHits() []store.Hit {
	past := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	future := time.Date(2027, 5, 6, 0, 0, 0, 0, time.UTC)
	return []store.Hit{
		{ConceptID: 1, TrustTier: okf.TrustUnverified, Score: 0.60},
		{ConceptID: 2, TrustTier: okf.TrustHumanReviewed, Score: 0.59},
		{ConceptID: 3, TrustTier: okf.TrustUnverified, StaleAfter: &past, Score: 0.58},
		{ConceptID: 4, TrustTier: okf.TrustHumanReviewed, StaleMalformed: true, Score: 0.50},
		{ConceptID: 5, TrustTier: okf.TrustMachineConfirmed, StaleAfter: &future, Score: 0.45},
	}
}

func conceptIDs(hits []store.Hit) []int64 {
	out := make([]int64, len(hits))
	for i := range hits {
		out[i] = hits[i].ConceptID
	}
	return out
}

var rankNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

// The default is off: with no switch the service returns the search's order,
// the same slice, and a search of one hit is never re-ordered.
func TestRankSignalsAreOffByDefault(t *testing.T) {
	s := &Service{}
	hits := signalHits()
	assert.Same(t, &hits[0], &s.rankSignals(t.Context(), hits, rankNow)[0], "off: the slice itself")
	assert.Equal(t, []int64{1, 2, 3, 4, 5}, conceptIDs(hits))
	one := signalHits()[:1]
	assert.Same(t, &one[0], &s.rankSignals(t.Context(), one, rankNow)[0])
	assert.False(t, Config{}.RankTrust || Config{}.RankFresh || Config{}.RankType, "the zero configuration is off")
}

// The trust tier lifts a hit past a less trusted neighbour within the band,
// and never past a far one: 0.59 rises over 0.60 (a gap of 0.01), 0.50 stays
// under 0.58 (0.08); the input is not touched.
func TestRankTrustLiftsWithinTheBand(t *testing.T) {
	s := &Service{cfg: Config{RankTrust: true}}
	hits := signalHits()
	out := s.rankSignals(t.Context(), hits, rankNow)
	assert.Equal(t, []int64{2, 1, 3, 4, 5}, conceptIDs(out), "human-reviewed over unverified within 0.03; the stale one is not moved by this switch")
	assert.Equal(t, []int64{1, 2, 3, 4, 5}, conceptIDs(hits), "the search's own slice keeps its order")

	far := []store.Hit{{ConceptID: 1, TrustTier: okf.TrustUnverified, Score: 0.60}, {ConceptID: 2, TrustTier: okf.TrustHumanReviewed, Score: 0.57}}
	assert.Equal(t, []int64{1, 2}, conceptIDs(s.rankSignals(t.Context(), far, rankNow)), "a gap of 0.03 is the band's edge: not less than it, no lift")
	edge := []store.Hit{{ConceptID: 1, TrustTier: okf.TrustUnverified, Score: 0.60}, {ConceptID: 2, TrustTier: okf.TrustHumanReviewed, Score: 0.571}}
	assert.Equal(t, []int64{2, 1}, conceptIDs(s.rankSignals(t.Context(), edge, rankNow)), "inside the band by a thousandth")

	chain := []store.Hit{
		{ConceptID: 1, TrustTier: okf.TrustUnverified, Score: 0.60},
		{ConceptID: 2, TrustTier: okf.TrustUnverified, Score: 0.59},
		{ConceptID: 3, TrustTier: okf.TrustHumanReviewed, Score: 0.58},
	}
	assert.Equal(t, []int64{3, 1, 2}, conceptIDs(s.rankSignals(t.Context(), chain, rankNow)), "a hit rises past each neighbour less than the band above its own score")
	equal := []store.Hit{
		{ConceptID: 1, TrustTier: okf.TrustHumanReviewed, Score: 0.60},
		{ConceptID: 2, TrustTier: okf.TrustMachineConfirmed, Score: 0.60},
		{ConceptID: 3, TrustTier: okf.TrustMachineConfirmed, Score: 0.60},
	}
	assert.Equal(t, []int64{1, 2, 3}, conceptIDs(s.rankSignals(t.Context(), equal, rankNow)), "stable between equals: machine-confirmed above the rest, and one above the other only by the score")
}

// Freshness is a stable partition: every stale hit — `stale_after` passed or
// malformed — goes below every fresh one, whatever its score; and it is
// applied after the lifts, so a lift cannot carry a stale hit over a fresh one.
func TestRankFreshPutsStaleBelowFresh(t *testing.T) {
	s := &Service{cfg: Config{RankFresh: true}}
	assert.Equal(t, []int64{1, 2, 5, 3, 4}, conceptIDs(s.rankSignals(t.Context(), signalHits(), rankNow)))

	both := &Service{cfg: Config{RankTrust: true, RankFresh: true}}
	near := []store.Hit{
		{ConceptID: 1, TrustTier: okf.TrustUnverified, Score: 0.60},
		{ConceptID: 2, TrustTier: okf.TrustHumanReviewed, StaleMalformed: true, Score: 0.59},
	}
	assert.Equal(t, []int64{1, 2}, conceptIDs(both.rankSignals(t.Context(), near, rankNow)), "trust alone would lift 2 over 1: stale goes below")
	assert.Equal(t, []int64{2, 1}, conceptIDs(signalOrder(near, rankNow, signalConfig{trust: true}, nil)))

	at := []store.Hit{{ConceptID: 1, Score: 0.6, StaleAfter: &rankNow}}
	fresh := signalOrder(at, rankNow.Add(-time.Nanosecond), signalConfig{fresh: true}, nil)
	require.Len(t, fresh, 1)
	stale := signalOrder(at, rankNow, signalConfig{fresh: true}, nil)
	require.Len(t, stale, 1)
	// Before its `stale_after` a hit is fresh — it stays where it is; at it
	// (now >= stale_after) it is stale, and alone it still stays.
	assert.Equal(t, int64(1), fresh[0].ConceptID)
	assert.Equal(t, int64(1), stale[0].ConceptID)
}

// A type's order is its bundle's own: `rank_types` in the settings, the most
// preferred first; a type not listed ranks below every listed one, and a
// bundle without the list — or absent from the resolved input — orders
// nothing. The trust tier is looked at first.
func TestRankTypeOrdersByTheBundleSetting(t *testing.T) {
	order := typeOrderOf([]byte(`{"embedding":{"model":"m"},"rank_types":["Document","fact"]}`))
	require.Len(t, order, 2)
	assert.Equal(t, 2, order.rank("Document"))
	assert.Equal(t, 1, order.rank("fact"))
	assert.Equal(t, 0, order.rank("monitor"), "not listed: below every listed one")
	assert.Empty(t, typeOrderOf([]byte(`{"embedding":{"model":"m"}}`)), "no list: no signal")
	assert.Empty(t, typeOrderOf(nil))
	assert.Empty(t, typeOrderOf([]byte(`{"rank_types":"Document"}`)), "not a list: no order")
	dup := typeOrderOf([]byte(`{"rank_types":["fact","Document","fact"]}`))
	assert.Equal(t, 3, dup.rank("fact"), "a repeated type keeps its first place")

	types := signalConfig{types: true}
	hits := []store.Hit{
		{ConceptID: 1, BundleID: "b", Type: "fact", Score: 0.60},
		{ConceptID: 2, BundleID: "b", Type: "Document", Score: 0.59},
		{ConceptID: 3, BundleID: "b", Type: "monitor", Score: 0.58},
		{ConceptID: 4, BundleID: "c", Type: "fact", Score: 0.57},
	}
	orders := map[string]typeOrder{"b": order}
	assert.Equal(t, []int64{2, 1, 3, 4}, conceptIDs(signalOrder(hits, rankNow, types, orders)), "Document over fact within the band; monitor stays; bundle c has no order")
	assert.Equal(t, []int64{1, 2, 3, 4}, conceptIDs(signalOrder(hits, rankNow, types, nil)), "no bundle with an order: the search's order")

	trustFirst := []store.Hit{
		{ConceptID: 1, BundleID: "b", TrustTier: okf.TrustMachineConfirmed, Type: "fact", Score: 0.60},
		{ConceptID: 2, BundleID: "b", TrustTier: okf.TrustUnverified, Type: "Document", Score: 0.59},
	}
	assert.Equal(t, []int64{1, 2}, conceptIDs(signalOrder(trustFirst, rankNow, signalConfig{trust: true, types: true}, orders)), "the tier decides before the type: 1 is preferred, and stays")
}

// Through the service, the signals run before the cut: a stale hit the word
// search ranked first does not hold a place in the answer.
func TestSearchSignalsRunBeforeTheCut(t *testing.T) {
	hits := []store.Hit{
		{ConceptID: 1, StaleMalformed: true, Score: 9},
		{ConceptID: 2, Score: 8},
		{ConceptID: 3, Score: 7},
	}
	s := &Service{cfg: Config{RankFresh: true}}
	assert.Equal(t, []int64{2, 3}, conceptIDs(diversify(s.rankSignals(t.Context(), hits, rankNow), 2)), "a cut to two keeps the fresh ones")
}
