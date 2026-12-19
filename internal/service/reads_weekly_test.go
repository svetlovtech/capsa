package service

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The weeks of the growth and the record, and the list's arithmetic, with no server: the clock is the test's and
// the rows are given by hand, as the store answers them.

func TestWeekStart(t *testing.T) {
	saturday := time.Date(2026, 12, 19, 10, 30, 0, 0, time.UTC)
	for _, tt := range []struct {
		name string
		at   time.Time
		want string
	}{
		{"a Saturday, at any hour", saturday, "2026-12-14"},
		{"a Monday is its own week's first day", time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), "2026-12-14"},
		{"a Sunday before midnight is still the week's end", time.Date(2026, 12, 20, 23, 59, 0, 0, time.UTC), "2026-12-14"},
		{"a Sunday in a zone ahead of UTC is read in UTC", time.Date(2026, 12, 20, 1, 0, 0, 0, time.FixedZone("east", 3*3600)), "2026-12-14"},
		{"the Monday in a zone behind UTC is read in UTC", time.Date(2026, 12, 13, 20, 0, 0, 0, time.FixedZone("west", -5*3600)), "2026-12-14"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, WeekStart(tt.at).Format(growthDay))
		})
	}
}

func TestClosedWeeks(t *testing.T) {
	last, before, earlier := ClosedWeeks(time.Date(2026, 12, 19, 10, 30, 0, 0, time.UTC))
	assert.Equal(t, "2026-12-07", last.Format(growthDay), "the week before to-day's: closed at its Monday")
	assert.Equal(t, "2026-11-30", before.Format(growthDay))
	assert.Equal(t, "2026-11-23", earlier.Format(growthDay))
	// To-day is Monday: the week that closed over night is the last closed one.
	last, _, _ = ClosedWeeks(time.Date(2026, 12, 21, 0, 0, 1, 0, time.UTC))
	assert.Equal(t, "2026-12-14", last.Format(growthDay))
}

func TestGrowthRows(t *testing.T) {
	weeks := GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}
	snap := func(use int64) store.WeekSnapshot { return store.WeekSnapshot{Use: use, Stands: true} }
	two, ratio := 5.0, 2.4
	for _, tt := range []struct {
		name  string
		row   store.WeekReads
		stood store.WeeksStanding
		want  GrowthRow
	}{
		{"a ratio of two measured weeks, one decimal at the most", store.WeekReads{Path: "a", Last: snap(17000), Before: snap(5000), Earlier: snap(0)},
			store.WeeksStanding{Earlier: true}, GrowthRow{Path: "a", ReadsLastWeek: 12, ReadsWeekBefore: &two, Growth: &ratio, Weeks: weeks}},
		{"new: no snapshot the week before — the count alone, no ratio", store.WeekReads{Path: "b", Last: snap(8000)},
			store.WeeksStanding{}, GrowthRow{Path: "b", ReadsLastWeek: 8, New: true, Weeks: weeks}},
		{"new: the week before was recorded and the document had no reads in it", store.WeekReads{Path: "c", Last: snap(9000), Before: snap(3000), Earlier: snap(3000)},
			store.WeeksStanding{Earlier: true}, GrowthRow{Path: "c", ReadsLastWeek: 6, New: true, Weeks: weeks}},
		{"a document first read the week before: its reads then stand against zero, and are measured", store.WeekReads{Path: "d", Last: snap(7000), Before: snap(2000)},
			store.WeeksStanding{Earlier: true}, GrowthRow{Path: "d", ReadsLastWeek: 5, ReadsWeekBefore: ptr(2.0), Growth: ptr(2.5), Weeks: weeks}},
		{"not measured: the record's second week, the one before it a baseline", store.WeekReads{Path: "e", Last: snap(15000), Before: snap(8000)},
			store.WeeksStanding{Last: true, Before: true}, GrowthRow{Path: "e", ReadsLastWeek: 7, Weeks: weeks}},
		{"a show's weight is read to three decimals", store.WeekReads{Path: "f", Last: snap(6289), Before: snap(1000), Earlier: snap(0)},
			store.WeeksStanding{Earlier: true}, GrowthRow{Path: "f", ReadsLastWeek: 5.289, ReadsWeekBefore: ptr(1.0), Growth: ptr(5.3), Weeks: weeks}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := growthRows([]store.WeekReads{tt.row}, tt.stood, nil, weeks)
			require.Len(t, got, 1)
			assert.Equal(t, tt.want, got[0])
		})
	}
	t.Run("a base is named by the registry's slug, or by its id where the registry does not hold it", func(t *testing.T) {
		rows := []store.WeekReads{{BundleID: "b1", Path: "x", Last: snap(6000)}, {BundleID: "b2", Path: "y", Last: snap(6000)}}
		names := map[string]store.Bundle{"b1": {ID: "b1", Slug: "ops"}}
		got := growthRows(rows, store.WeeksStanding{}, names, weeks)
		assert.Equal(t, "ops", got[0].Bundle)
		assert.Equal(t, "b2", got[1].Bundle)
	})
}

func TestGrowthOrderIsTheListsOrder(t *testing.T) {
	row := func(path string, reads float64, growth *float64, isNew bool) GrowthRow {
		return GrowthRow{Path: path, ReadsLastWeek: reads, Growth: growth, New: isNew}
	}
	// Given out of order: the new by their reads first, then the ratios, the greatest first, then what is not measured.
	given := []GrowthRow{
		row("ratio-low", 30, ptr(1.1), false),
		row("new-few", 6, nil, true),
		row("not-measured-many", 40, nil, false),
		row("ratio-high", 7, ptr(7.0), false),
		row("new-many", 25, nil, true),
	}
	want := []string{"new-many", "new-few", "ratio-high", "ratio-low", "not-measured-many"}
	slices.SortFunc(given, growthOrder)
	for i, path := range want {
		assert.Equal(t, path, given[i].Path)
	}
	// The list names twenty: the rest are cut after the order.
	many := make([]GrowthRow, 0, GrowthRows+5)
	for i := range GrowthRows + 5 {
		many = append(many, row(fmt.Sprintf("doc-%02d", i), float64(i), nil, true))
	}
	slices.SortFunc(many, growthOrder)
	assert.Equal(t, "doc-24", many[0].Path, "the most read first")
	assert.Equal(t, "doc-05", many[GrowthRows-1].Path)
	assert.Equal(t, whyNotReady, "two closed weeks are needed")
}
