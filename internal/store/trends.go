package store

import (
	"time"
)

// The trend of Home's numbers: two windows of days back to back, and what one database counted in each.

// TrendWindow is two windows back to back of the same length — the last one [LastFrom, ThisFrom) and this one
// [ThisFrom, ThisUntil) —: the events are counted in each, and a state is read as it stands at each window's end.
type TrendWindow struct {
	LastFrom  time.Time
	ThisFrom  time.Time
	ThisUntil time.Time
}

// TrendsCounts is one database's counts over a window: the events of each window — the documents first written,
// the searches that found nothing — and the states at each window's end — the live concepts and the live bundles. An
// index is 0 for the last window and 1 for this one. The counts are the service's to sum: the home's bundles and
// logs are taken once, and another database adds its concepts and its documents alone.
type TrendsCounts struct {
	Documents [2]int
	Misses    [2]int
	Concepts  [2]int
	Bundles   [2]int
}
