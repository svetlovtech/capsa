package store

import "time"

// PulsePage is one page of the pulse's walks: the fold's page, which costs
// its rows and not the label.
const PulsePage = 1000

// ChangeTick is what the pulse reads of an audit row: when, the kind and
// whose write it was — a token's name, an identifier, never content — the
// feed's row without its path.
type ChangeTick struct {
	At    time.Time
	Kind  string
	Actor string
}

// QueryTick is what the pulse reads of a query-log row: when, the latency,
// the result count, the bundle searched ("" for every bundle) and whose
// search it was — the token's identifier, "" when the row carries none.
// Never the query's text.
type QueryTick struct {
	At        time.Time
	LatencyMs int
	Results   int
	BundleID  string
	TokenID   string
}
