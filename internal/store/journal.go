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

// JournalFoldPage is one page of the ledger's fold: the journal's rows a fold sums into the ledger, the oldest
// after the watermark first.
const JournalFoldPage = 1000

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
// holds content: never a query, a body, another argument or a token's value. Bytes is the encoded size of the
// answer the call read — the JSON of a tool's result as it went out, a refusal's text for a refused call — a
// count and never a text; 0 for a row of a route.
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
	Bytes   int       `json:"bytes"`
}

// AnswerRow is one row of the ledger of the answers' bytes: a day in UTC, a tool, a token's id and the slug
// the calls named — empty when they named none — with their count and the sum of their answers' encoded bytes.
// Counts alone, no text. AnswerLedger answers them for the days asked: the ledger's rows, and the journal's
// rows the fold has not taken yet summed the same way, so the two are one snapshot.
type AnswerRow struct {
	Day     time.Time `json:"day"`
	Tool    string    `json:"tool"`
	TokenID string    `json:"token_id"`
	Bundle  string    `json:"bundle"`
	Calls   int64     `json:"calls"`
	Bytes   int64     `json:"bytes"`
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

// The sides a page of a base's reads is grouped by: the callers that read — a token, a session — or the
// documents read.
const (
	ReadsByToken    = "token"
	ReadsByDocument = "document"
)

// JournalReadsLimit is how many rows one page of a base's reads answers at most.
const JournalReadsLimit = 100

// JournalReadsCursor is where a page of a base's readers stopped: the reads and the last read of its last row and
// that row's id — a reader's, or a document's when the page is one reader's documents. The rows come the most
// reads first, then the latest, then the id; At is the zero time where the row was never read.
type JournalReadsCursor struct {
	Reads int64     `json:"reads"`
	At    time.Time `json:"at"`
	ID    string    `json:"id"`
}

// JournalReadsQuery is one page of a base's reads asked of the journal. Slug is the base: a row counts when the
// call named it. By is the side grouped — ReadsByToken: a row a caller that read a document of the base, with the
// count of the documents it read; ReadsByDocument: a row a document, with the count of its readers. TokenID
// narrows a page by callers to the documents one caller read, and Path narrows a page by documents to the
// readers of one document — the page flips, and the rows keep the one order. Under ReadsByDocument with no Path
// the page is Keys': a row a key asked, zero where no row of the journal stands for it — the listing paged the
// documents, and this reads their figure alone. After and Limit page every other page; a limit under one is
// JournalReadsLimit.
type JournalReadsQuery struct {
	By      string
	Slug    string
	TokenID string
	Path    string
	Keys    []string
	After   JournalReadsCursor
	Limit   int
}

// JournalReadsRow is one row of a page of a base's reads: identifiers and numbers alone. A caller's row carries
// its TokenID and Actor — as the journal spells the name — and, under ReadsByToken, the Documents it read; a
// document's row carries its Path and, under ReadsByDocument with no Path, its Readers. Reads is the calls that
// read, and LastReadAt the latest of them, absent where none did.
type JournalReadsRow struct {
	TokenID    string     `json:"token_id,omitempty"`
	Actor      string     `json:"actor,omitempty"`
	Path       string     `json:"path,omitempty"`
	Documents  int64      `json:"documents"`
	Readers    int64      `json:"readers"`
	Reads      int64      `json:"reads"`
	LastReadAt *time.Time `json:"last_read_at,omitempty"`
}

// JournalReadsPage is one page of a base's reads: its rows in the page's order, and Next where the next page
// starts — the zero value on the last page. A page of Keys has no next: it is the keys', a row each.
type JournalReadsPage struct {
	Rows []JournalReadsRow  `json:"rows"`
	Next JournalReadsCursor `json:"next"`
}
