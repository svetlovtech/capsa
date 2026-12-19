package store

import (
	"time"
)

// The trend of Home's numbers: two windows of days back to back, and what one database counted in each.

// TrendWindow is two windows back to back — the last one [LastFrom, LastUntil) and this one [ThisFrom, ThisUntil) —
// of the same length: the events are counted in each, and a state is read as it stands at each window's end.
type TrendWindow struct {
	LastFrom  time.Time
	LastUntil time.Time
	ThisFrom  time.Time
	ThisUntil time.Time
}

// TrendsCounts is one database's counts over a window: the events of each window — the documents first written,
// the change feed's rows, the searches that found nothing — and the states at each window's end — the live
// concepts and the live bundles. An index is 0 for the last window and 1 for this one.
type TrendsCounts struct {
	Documents [2]int
	Changes   [2]int
	Misses    [2]int
	Concepts  [2]int
	Bundles   [2]int
}

// Add folds another database's counts into these.
func (c *TrendsCounts) Add(other *TrendsCounts) {
	for i := range c.Documents {
		c.Documents[i] += other.Documents[i]
		c.Changes[i] += other.Changes[i]
		c.Misses[i] += other.Misses[i]
		c.Concepts[i] += other.Concepts[i]
		c.Bundles[i] += other.Bundles[i]
	}
}
