package store

import "time"

// The journal: one row a call — of an MCP tool or of a route of /api/v1 or /api/admin — with identifiers
// alone. It is no audit row: it grows no counter and is in no change feed, and a row that could not be written
// is lost, never a reason to refuse the call.

// What a row records a call of.
const (
	JournalTool = "tool"
	JournalAPI  = "api"
)

// A tool call's outcome: the handler answered, answered with an error of the tool's own, or was refused
// by the gate before the tool's work began — a scope, a bound, an unknown tool, or a schema the arguments
// failed. A route's outcome is the three digits of its status.
const (
	JournalAnswered = "answered"
	JournalIsError  = "is_error"
	JournalRefused  = "refused"
)

// JournalPrunePage is one page of the retention's delete: the oldest rows.
const JournalPrunePage = 1000

// JournalEntry is one call. TokenID is the token's row id and Actor its name as the audit log carries
// them; Name is a tool's name, or on the API the method and the route's pattern with a space between.
// Bundle is the slug the call names — what it sent as `bundle`, an argument or a `{slug}` of the path:
// the one argument a row keeps, a refused call's too, and only when it is spelled as a slug — and empty
// when it names none. Target is the key of a concept a call reads — `slug/path`, as the query log's hit keys
// spell it — for a tool or a route that reads one concept alone (memory_get, the GET of one concept's file) and
// empty for every other call: a search is the query log's, a write the change feed's. Targets is every key of
// the concepts a read answered, in the order the documents were answered — Target its first: one key for a read
// of one document, each for a read of several (memory_get with `paths` or `sections`), and none for a call that
// reads no concept. A row with a Target and no Targets — one written before the column, or by a route of the
// API, which reads one concept per route — answers one Targets of a page. An identifier: kept only
// when the slug is a slug and the path is one a concept may have, never a refused path's text. No other field
// holds content: never a query, a body, another argument or a token's value.
type JournalEntry struct {
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	TokenID string    `json:"token_id"`
	Actor   string    `json:"actor"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Bundle  string    `json:"bundle,omitempty"`
	Target  string    `json:"target,omitempty"`
	Targets []string  `json:"targets,omitempty"`
	Status  string    `json:"status"`
	Ms      int       `json:"ms"`
}

// JournalFilter narrows a page of the journal; a field left empty is no filter. Kind, TokenID and Bundle are the
// page's own. Account and Bundles are a session's: Account is a user's id — the rows of the user's own calls, of
// their sessions and of the tokens made for their account —, and Bundles the bases — by their slug, as a row names
// it — whose every row the page keeps: the bases the user owns. Where both are given a row is kept by either, and
// the page's own filters stand over them.
type JournalFilter struct {
	Kind    string
	TokenID string
	Bundle  string
	Account string
	Bundles []string
}
