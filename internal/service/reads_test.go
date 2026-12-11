package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/svetlovtech/capsa/internal/store"
)

// A unit test: the two figures are arithmetic over the store's counts, and nothing else is built.

func TestShownWeightIsTheDiscountOfDCG(t *testing.T) {
	for _, c := range []struct {
		rank int
		want int64
	}{
		{0, 0},
		{-1, 0},
		{1, 1000},
		{2, 631},
		{3, 500},
		{5, 387},
		{10, 289},
	} {
		assert.Equal(t, c.want, shownWeight(c.rank), "rank %d", c.rank)
	}
}

func TestReadsOfComputesTheTwoFigures(t *testing.T) {
	shown, opened := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		in   store.Reads
		want Reads
	}{
		{"never read answers zeros", store.Reads{}, Reads{}},
		{
			"always first: the mean place is one and each show a whole use",
			store.Reads{ShownVector: 3, ShownW: 3000, LastShownAt: &shown},
			Reads{ShownVector: 3, ShownW: 3000, LastShownAt: &shown, RankWeight: 1, Use: 3},
		},
		{
			"the third place: a half",
			store.Reads{ShownWord: 1, ShownW: 500, LastShownAt: &shown},
			Reads{ShownWord: 1, ShownW: 500, LastShownAt: &shown, RankWeight: 0.5, Use: 0.5},
		},
		{
			"two legs, three shows and two openings",
			store.Reads{ShownVector: 1, ShownWord: 2, ShownW: 1000 + 387 + 289, Opened: 2, LastShownAt: &shown, LastOpenedAt: &opened},
			Reads{ShownVector: 1, ShownWord: 2, ShownW: 1676, Opened: 2, LastShownAt: &shown, LastOpenedAt: &opened, RankWeight: 0.559, Use: 3.676},
		},
		{
			"opened and never shown: the mean place is zero and no stamp of a show",
			store.Reads{Opened: 4, LastOpenedAt: &opened},
			Reads{Opened: 4, LastOpenedAt: &opened, Use: 4},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, readsOf(c.in))
		})
	}
}

func TestReadsAreRoundedToThreeDecimals(t *testing.T) {
	one := readsOf(store.Reads{ShownWord: 1, ShownW: 289})
	assert.InDelta(t, 0.289, one.RankWeight, 1e-9)
	assert.InDelta(t, 0.289, one.Use, 1e-9)
	// A million shows of the tenth place: the true mean is 0.289036… and three decimals are answered.
	many := readsOf(store.Reads{ShownVector: 1_000_000, ShownW: 289_036_900})
	assert.InDelta(t, 0.289, many.RankWeight, 1e-9)
	assert.Equal(t, int64(289_036_900), many.ShownW)
}

func TestReadsNeverReadAnswerNoStampAsJSON(t *testing.T) {
	raw, err := json.Marshal(readsOf(store.Reads{}))
	assert.NoError(t, err)
	assert.JSONEq(t, `{"shown_vector":0,"shown_word":0,"shown_w":0,"opened":0,"rank_weight":0,"use":0}`, string(raw))
}
