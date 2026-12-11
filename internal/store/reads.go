package store

import "time"

// A concept's reads are counts of use: how many times a search's answer showed the concept — by the leg that
// placed the hit — how many times it was opened directly, and when each last happened. They rank nothing: no
// statement of a search names them. Counts and stamps alone, never a text; no audit row and no counter, so the
// change feed never shows them.

// Reads is one concept's reads as the store keeps them: the zero value when it was never read.
type Reads struct {
	ShownVector int64 `json:"shown_vector"`
	ShownWord   int64 `json:"shown_word"`
	// ShownW sums the shows with the discount of DCG: 1000 / log2(rank + 1) a show, the rank its place in the
	// answer from 1.
	ShownW int64 `json:"shown_w"`
	Opened int64 `json:"opened"`
	// LastShownAt and LastOpenedAt are absent until the first show and the first opening.
	LastShownAt  *time.Time `json:"last_shown_at,omitempty"`
	LastOpenedAt *time.Time `json:"last_opened_at,omitempty"`
}

// ReadDelta is what one answer, or one opening, grows a concept's row by. A shown figure stamps last_shown_at and an
// opened one last_opened_at, with the server's clock. It names a concept by its id and carries no text.
type ReadDelta struct {
	ConceptID   int64
	ShownVector int64
	ShownWord   int64
	ShownW      int64
	Opened      int64
}

// ReadSort is the figure a listing by reads is ordered by.
type ReadSort string

const (
	// ReadByPath is the listing's own order, each row with its reads.
	ReadByPath ReadSort = "path"
	// ReadByUse is a direct read weighed like one first place: 1000 × opened + shown_w.
	ReadByUse ReadSort = "use"
	// ReadByOpened is the direct reads.
	ReadByOpened ReadSort = "opened"
	// ReadByShown is the shows of both legs together.
	ReadByShown ReadSort = "shown"
	// ReadByLastRead is the later of the two stamps; a concept never read is the oldest.
	ReadByLastRead ReadSort = "last_read"
)

// ReadQuery is how a listing by reads is asked: the path prefix, the figure ordered by and its way (Desc: the
// greatest first, else the least; by the path: Desc is the end of the bundle first), the two filters — Unopened
// (never read directly) and Unshown (never in an answer) — the not-current concepts and the frontmatter's where.
// An empty Sort is the path. Whatever the order, rows of one figure are in path order.
type ReadQuery struct {
	Prefix            string            `json:"prefix"`
	Sort              ReadSort          `json:"sort"`
	Desc              bool              `json:"desc"`
	Unopened          bool              `json:"unopened"`
	Unshown           bool              `json:"unshown"`
	IncludeNotCurrent bool              `json:"include_not_current"`
	Where             map[string]string `json:"where,omitempty"`
}

// ReadCursor is where a listing by reads stopped: the path of its last row and the figure it was ordered by there —
// N for the three counts, At for the stamp (the zero time: a concept never read). By the path neither is read.
type ReadCursor struct {
	Path string    `json:"path"`
	N    int64     `json:"n"`
	At   time.Time `json:"at"`
}

// ReadCursorOf is the cursor that continues a listing ordered by sort after the row.
func ReadCursorOf(row *ConceptWithReads, sort ReadSort) ReadCursor {
	c := ReadCursor{Path: row.Path}
	r := row.Reads
	switch sort {
	case ReadByUse:
		c.N = 1000*r.Opened + r.ShownW
	case ReadByOpened:
		c.N = r.Opened
	case ReadByShown:
		c.N = r.ShownVector + r.ShownWord
	case ReadByPath:
		// By the path the cursor is the key alone.
	case ReadByLastRead:
		if r.LastShownAt != nil && (r.LastOpenedAt == nil || r.LastShownAt.After(*r.LastOpenedAt)) {
			c.At = *r.LastShownAt
		} else if r.LastOpenedAt != nil {
			c.At = *r.LastOpenedAt
		}
	}
	return c
}

// ConceptWithReads is a row of a listing with the concept's reads.
type ConceptWithReads struct {
	ConceptSummary
	Reads Reads `json:"reads"`
}
