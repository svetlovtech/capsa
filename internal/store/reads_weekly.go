package store

import "time"

// A record of a week: the reads of a concept in that week — the four counters of its row of concept_reads —, a row a
// concept a week, the week named by its Monday at midnight UTC. Each read writes its own week's row, as it grows the
// concept's counters: a week's reads are that row alone. The record is use, not knowledge: no audit row, no feed,
// and no statement of a search names it. The worker's pass prunes it.

// WeeksKept is how many weeks the record keeps: the pass prunes, in every database, the rows of a week older than
// that. Eight weeks bound the table to a row a concept for each of them, and the growth reads two.
const WeeksKept = 8

// WeekStart is the Monday of the week t falls in, at midnight UTC: the week the record names a week by. A week
// closes at its Monday, whatever zone the server keeps. The caller of GrowReads names the week of its reads by it.
func WeekStart(t time.Time) time.Time {
	u := t.UTC()
	day := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// WeekBefore is a document's own row of the week before: its reads as Use weighs them, and whether the row stands —
// one that does not stand had no reads in that week.
type WeekBefore struct {
	Use    int64
	Stands bool
}

// WeekReads is one document as the growth reads it: the document and the reads of the last closed week — its own row
// of that week, Use in thousandths — beside its row of the week before. The store filters, orders and bounds the
// rows; the arithmetic and the list's order over several databases are the service's.
type WeekReads struct {
	BundleID string
	Path     string
	Title    string
	Last     int64
	Before   WeekBefore
}

// WeeksStanding is the record of a database as the growth reads its readiness: whether a row of the record stands
// there, and the record's first week — the least week of its rows, the zero time where none stands. A week with no
// read leaves no row, so the record covers every week from its first on: the growth is ready for a database whose
// first week is at or before the week before the last closed one, both weeks asked being measured there, rows or
// none. A week before the first is not measured: no read of it was ever written.
type WeeksStanding struct {
	First  time.Time
	Stands bool
}
