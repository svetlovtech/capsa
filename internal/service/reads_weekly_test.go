package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The weeks of the growth and the list's arithmetic, with no server: the clock is the test's and the rows are given by
// hand, as the store answers them.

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
	last, before := ClosedWeeks(time.Date(2026, 12, 19, 10, 30, 0, 0, time.UTC))
	assert.Equal(t, "2026-12-07", last.Format(growthDay), "the week before to-day's: closed at its Monday")
	assert.Equal(t, "2026-11-30", before.Format(growthDay))
	// To-day is Monday: the week that closed over night is the last closed one.
	last, _ = ClosedWeeks(time.Date(2026, 12, 21, 0, 0, 1, 0, time.UTC))
	assert.Equal(t, "2026-12-14", last.Format(growthDay))
}

func TestGrowthRows(t *testing.T) {
	last, before := ClosedWeeks(time.Date(2026, 12, 19, 10, 30, 0, 0, time.UTC))
	earlier := before.AddDate(0, 0, -7)
	two, ratio, five := 5.0, 2.4, 1.0
	for _, tt := range []struct {
		name  string
		row   store.WeekReads
		stood store.WeeksStanding
		want  GrowthRow
	}{
		{"a ratio of two measured weeks, one decimal at the most", store.WeekReads{Path: "a", Last: 12000, Before: store.WeekBefore{Use: 5000, Stands: true}},
			store.WeeksStanding{Last: true, Before: true, First: earlier}, GrowthRow{Path: "a", ReadsLastWeek: 12, ReadsWeekBefore: &two, Growth: &ratio, Weeks: GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}}},
		{"new: no row the week before — no reads in it —, the count alone, no ratio", store.WeekReads{Path: "b", Last: 8000},
			store.WeeksStanding{Last: true, Before: true, First: before}, GrowthRow{Path: "b", ReadsLastWeek: 8, New: true, Weeks: GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}}},
		{"new: the week before's row stands at nothing", store.WeekReads{Path: "c", Last: 9000, Before: store.WeekBefore{Stands: true}},
			store.WeeksStanding{Last: true, Before: true, First: earlier}, GrowthRow{Path: "c", ReadsLastWeek: 9, New: true, Weeks: GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}}},
		{"not measured: the record's first week is later than the week before", store.WeekReads{Path: "e", Last: 15000},
			store.WeeksStanding{Last: true, Before: true, First: last}, GrowthRow{Path: "e", ReadsLastWeek: 15, Weeks: GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}}},
		{"the record's first week is the week before: measured, and a document with no row then had no reads", store.WeekReads{Path: "d", Last: 7000},
			store.WeeksStanding{Last: true, Before: true, First: before}, GrowthRow{Path: "d", ReadsLastWeek: 7, New: true, Weeks: GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}}},
		{"a show's weight is read to three decimals", store.WeekReads{Path: "f", Last: 5289, Before: store.WeekBefore{Use: 1000, Stands: true}},
			store.WeeksStanding{Last: true, Before: true, First: earlier}, GrowthRow{Path: "f", ReadsLastWeek: 5.289, ReadsWeekBefore: &five, Growth: new(5.3), Weeks: GrowthWeeks{Last: "2026-12-07", Before: "2026-11-30"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := growthRows([]store.WeekReads{tt.row}, last, before, tt.stood, nil)
			require.Len(t, got, 1)
			assert.Equal(t, tt.want, got[0])
		})
	}
	t.Run("a base is named by the registry's slug, or by its id where the registry does not hold it", func(t *testing.T) {
		rows := []store.WeekReads{{BundleID: "b1", Path: "x", Last: 6000}, {BundleID: "b2", Path: "y", Last: 6000}}
		names := map[string]store.Bundle{"b1": {ID: "b1", Slug: "ops"}}
		got := growthRows(rows, last, before, store.WeeksStanding{First: before}, names)
		assert.Equal(t, "ops", got[0].Bundle)
		assert.Equal(t, "b2", got[1].Bundle)
	})
	t.Run("the order is the same over the rows of several databases as over one: the pages merge in it", func(t *testing.T) {
		home := growthRows([]store.WeekReads{{Path: "home-ratio", Last: 7000, Before: store.WeekBefore{Use: 2000, Stands: true}}, {Path: "home-new", Last: 6000}}, last, before, store.WeeksStanding{First: before}, nil)
		base := growthRows([]store.WeekReads{{Path: "base-new", Last: 8000}, {Path: "base-ratio", Last: 9000, Before: store.WeekBefore{Use: 6000, Stands: true}}}, last, before, store.WeeksStanding{First: before}, nil)
		merged := make([]GrowthRow, 0, len(home)+len(base))
		merged = append(merged, home...)
		merged = append(merged, base...)
		sortGrowth(merged)
		paths := make([]string, len(merged))
		for i := range merged {
			paths[i] = merged[i].Path
		}
		// The new by their reads — across the two pages —, then the ratios: 3.5 on 7000 over 1.5 on 9000.
		assert.Equal(t, []string{"base-new", "home-new", "home-ratio", "base-ratio"}, paths)
	})
	t.Run("a tie across two pages is broken by the bundle, then the path — the keys of each page's own cut", func(t *testing.T) {
		names := map[string]store.Bundle{"home": {ID: "home", Slug: "aaa"}, "base": {ID: "base", Slug: "zzz"}}
		home := growthRows([]store.WeekReads{{BundleID: "home", Path: "second", Last: 6000}}, last, before, store.WeeksStanding{First: before}, names)
		base := growthRows([]store.WeekReads{{BundleID: "base", Path: "first", Last: 6000}}, last, before, store.WeeksStanding{First: before}, names)
		merged := append(append([]GrowthRow{}, home...), base...)
		sortGrowth(merged)
		assert.Equal(t, []string{"aaa", "zzz"}, []string{merged[0].Bundle, merged[1].Bundle}, "the home's row stands first: its slug, whatever its path")
	})
}

func TestGrowthOrderIsTheListsOrder(t *testing.T) {
	row := func(path string, reads float64, growth *float64, isNew bool) GrowthRow {
		return GrowthRow{Path: path, ReadsLastWeek: reads, Growth: growth, New: isNew}
	}
	// Given out of order: the new by their reads first, then the ratios, the greatest first, then what is not measured.
	given := []GrowthRow{
		row("ratio-low", 30, new(1.1), false),
		row("new-few", 6, nil, true),
		row("not-measured-many", 40, nil, false),
		row("ratio-high", 7, new(7.0), false),
		row("new-many", 25, nil, true),
	}
	want := []string{"new-many", "new-few", "ratio-high", "ratio-low", "not-measured-many"}
	sortGrowth(given)
	for i, path := range want {
		assert.Equal(t, path, given[i].Path)
	}
	// Among equals the bundle, then the path: two keys in bytes, as the statement orders a database's rows before it
	// cuts them — never the two joined, where a hyphen stands under the slash: ops/z is not after ops-2024/a.
	tied := []GrowthRow{
		{Bundle: "ops-2024", Path: "a", ReadsLastWeek: 5, New: true},
		{Bundle: "ops", Path: "z", ReadsLastWeek: 5, New: true},
		{Bundle: "ops", Path: "a", ReadsLastWeek: 5, New: true},
	}
	sortGrowth(tied)
	for i, want := range []string{"ops/a", "ops/z", "ops-2024/a"} {
		assert.Equal(t, want, tied[i].Bundle+"/"+tied[i].Path)
	}
	// The list names twenty: the rest are cut after the order.
	many := make([]GrowthRow, 0, GrowthRows+5)
	for i := range GrowthRows + 5 {
		many = append(many, row(fmt.Sprintf("doc-%02d", i), float64(i), nil, true))
	}
	sortGrowth(many)
	assert.Equal(t, "doc-24", many[0].Path, "the most read first")
	assert.Equal(t, "doc-05", many[GrowthRows-1].Path)
	assert.Equal(t, whyNotReady, "two closed weeks are needed")
}
