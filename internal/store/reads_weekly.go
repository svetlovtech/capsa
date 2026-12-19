package store

// A record of a week: a concept's reads as they stood at the close of a week — the four counters of its row of
// concept_reads — a row a concept a week, the week named by its Monday at midnight UTC. The worker's pass writes
// one snapshot when a week has closed, so a week's reads are the difference of two snapshots. The record is use,
// not knowledge: no audit row, no feed, and no statement of a search names it.

const (
	// ReadsWeeklyPage is how many concepts' counters one page of a snapshot reads: the pass walks the concepts by
	// their id, a page at a time, and each page is one request.
	ReadsWeeklyPage = 500
	// WeeksKept is how many weeks the record keeps, the last closed week among them: the pass prunes the rows of a
	// week older than that. Eight weeks bound the table to a row a concept for each of them, and the growth reads three.
	WeeksKept = 8
)

// WeekSnapshot is a concept's counters at the close of one week as the growth weighs them — Use in thousandths: a
// direct read like one first place (1000) and a show at the weight of its place (shown_w) — and whether a row of
// them stands. A concept with no row in that week answers Stands false and Use 0: three cases the service keeps
// apart — never read by then, a week not recorded, a concept in the trash.
type WeekSnapshot struct {
	Use    int64
	Stands bool
}

// WeekReads is one document as the growth reads it: the document and the three snapshots its two weeks' reads are
// made of — the last closed week, the week before it and the one before that. The store filters and bounds the
// rows; the arithmetic is the service's.
type WeekReads struct {
	BundleID string
	Path     string
	Title    string
	Last     WeekSnapshot
	Before   WeekSnapshot
	Earlier  WeekSnapshot
}

// WeeksStanding says whether any row of each of three weeks stands in a database. A week with no row is not told
// from a week the pass never recorded: the growth answers not ready for the database until two stand.
type WeeksStanding struct {
	Last    bool
	Before  bool
	Earlier bool
}
