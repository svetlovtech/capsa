package store

import "time"

// What the agents asked and did not find, read off the query log's rows: the same words asked to one tool in
// one mode of one base are a line, and a line is on the list when its newest ask of the window found nothing
// or found weakly — by the search's own signal, never a threshold of a reader's. The list is one aggregate
// over the rows of the window: a fold sums the old rows into counters and deletes none, so a row folded is
// still a row here until the retention takes it.

// QueryMiss is one line of the list. Times is how often the words were asked in the window; Results, TopScore
// and LowConfidence are the newest ask's. LowConfidence is nil on a line whose newest ask was logged before
// the signal was kept: neither weak nor not weak, and on the list only by an empty ask. BundleID is empty
// when every base was searched. Entry is the id of the newest ask: what a keep of the reviewed set sends, and
// where the service reads the question, the base, the tool and the mode from. Nothing else of a logged search
// leaves with it: no token's id, no hit, no latency.
type QueryMiss struct {
	Query         string    `json:"query"`
	BundleID      string    `json:"bundle,omitempty"`
	Tool          string    `json:"tool"`
	Mode          string    `json:"mode"`
	Times         int       `json:"times"`
	Results       int       `json:"results"`
	TopScore      *float32  `json:"top_score"`
	LowConfidence *bool     `json:"low_confidence,omitempty"`
	FirstAt       time.Time `json:"first_at"`
	LastAt        time.Time `json:"last_at"`
	Entry         int64     `json:"entry"`
}

// QueryMissCursor is where a page of the list stopped: the last row's place in the order — whether its newest
// ask was empty, how often it was asked, when it was asked last, and its key. The next page starts after it,
// whatever was asked in between.
type QueryMissCursor struct {
	Empty    bool      `json:"empty"`
	Times    int       `json:"times"`
	LastAt   time.Time `json:"last_at"`
	Query    string    `json:"query"`
	Tool     string    `json:"tool"`
	Mode     string    `json:"mode"`
	BundleID string    `json:"bundle,omitempty"`
}

// Cursor is the cursor that continues the list after the row.
func (m *QueryMiss) Cursor() QueryMissCursor {
	return QueryMissCursor{
		Empty: m.Results == 0, Times: m.Times, LastAt: m.LastAt,
		Query: m.Query, Tool: m.Tool, Mode: m.Mode, BundleID: m.BundleID,
	}
}

// QueryAttempts is the counts by attempt over every search of the window and of the caller's reach: each ask
// of the query log is a search of its own, whatever line its words are a word of — the figure Searches of
// QueryMisses already counts. Searches is the denominator. Empty is the asks that answered no hit. Weak is
// the asks that found something and that the search's own signal marks: a row logged before the signal was
// kept is weak by no signal and is counted in neither. Recovered is the searches with hits whose previous
// attempt in the window — the same words, base, tool and mode, by time — was empty, once a search. The
// window's edge cuts the order: an ask before From is nobody's previous, so one outside it makes no recovery.
type QueryAttempts struct {
	Searches  int
	Empty     int
	Weak      int
	Recovered int
}

// QueryMisses is one read of the list over the window [from, until): the counts of the window and one page of
// its rows, oldest place last. A row at until or later is in neither.
// Searches is every logged search of the window, found or not; Empty and Weak are the searches behind the
// lines of the list — how often each was asked, summed — by their newest ask, so that Empty + Weak is at most
// Searches whatever page is read; Words is the count of the list's lines in the window, a page's or not.
// Attempts is the same window counted by ask, not by line: the list's Empty and Weak change in nothing.
// Since is the oldest row the window holds, nil when it holds none — a retention shorter than the window
// moves it. More is true when rows follow the page.
type QueryMisses struct {
	Searches int
	Empty    int
	Weak     int
	Words    int
	Since    *time.Time
	Attempts QueryAttempts
	Rows     []QueryMiss
	More     bool
}
