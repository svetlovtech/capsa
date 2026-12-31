package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// A cursor is opaque and stable: the base64url of a JSON object that says
// which listing stopped and where. It names a position by its key — the last
// path a page returned, or the last row's key of another listing — never an
// offset, so nothing is returned twice and a row added before the position
// is seen from the start; and because it carries the listing's own filters, a
// cursor sent with another bundle or filter is refused rather than
// reinterpreted. It is not signed: it grants nothing a token could not ask
// for itself — the service applies the token's bundle restriction on every
// call.
type cursor struct {
	Bundle string `json:"b"`
	Prefix string `json:"p"`
	Status string `json:"s"`
	All    bool   `json:"a"`
	After  string `json:"after"`
	// Listing names the listing a cursor was made for: a task page's made by the door (listingTasks),
	// and a listing that is neither a concept's nor a task's page (a literal search). Empty for a
	// concept's page and for the built-in task_list's, whose shapes predate it.
	Listing string `json:"l,omitempty"`
	// A literal search's position (memory_grep; Listing is "grep"): the
	// concept After names and the count of its matching lines shown. Of
	// binds the cursor to the search it was made for — the bundle, the
	// needle and its folding, digested — so one sent with another is
	// refused, not reinterpreted. Ord is not the literal search's: a line
	// is placed by its concept alone.
	Ord   int    `json:"n,omitempty"`
	Lines int    `json:"c,omitempty"`
	Of    string `json:"f,omitempty"`
	// Where binds a concept listing's cursor to its `where` (memory_list):
	// the keys and their values, digested by whereOf. Omitted and an empty
	// object are one, and a cursor made before the filter was is its own still.
	Where string `json:"w,omitempty"`
	// A concept listing by reads (memory_list): the four inputs it was asked by — q the sort, o the
	// descending way, u unopened and h unshown — and where it stopped at the row's own figure: v for
	// the three counts and t for the stamp. None of them is the listing by the path, descending or
	// filtered, so a cursor made before them is the listing by the path, ascending — and listAfter
	// reads an absent q as that.
	Sort     string `json:"q,omitempty"`
	Desc     bool   `json:"o,omitempty"`
	Unopened bool   `json:"u,omitempty"`
	Unshown  bool   `json:"h,omitempty"`
	N        int64  `json:"v,omitempty"`
	At       string `json:"t,omitempty"`
	// A review's position (memory_health with review; Listing is "review"): the
	// candidate After names, at the place of its first reason in the order of
	// the reasons — a ranked list is not ordered by the path alone. Review
	// binds the cursor to the reason it was answered for.
	Review string `json:"r,omitempty"`
	Place  int    `json:"pl,omitempty"`
	// Assignee binds a task page's cursor to the addressee it was asked by (task_list's assignee): a login, as
	// the accounts are named. Over every bundle the token reads Bundle is the one the page stopped in.
	Assignee string `json:"to,omitempty"`
	// A page of a concept's links (memory_links; Listing is "links"). Concept names the concept whose
	// links are walked and Direction the way asked for: the cursor is bound to both, so one sent
	// with another is refused, not reinterpreted. Where it stopped: LinkOut the way of the last
	// link, Kind its kind and After the path of the concept it leads to.
	Concept   string `json:"e,omitempty"`
	Direction string `json:"d,omitempty"`
	Kind      string `json:"k,omitempty"`
	LinkOut   bool   `json:"x,omitempty"`
	// A difference's page (memory_diff; Listing is "diff"): Concept names the concept by After, Of binds the
	// cursor to the versions as they were asked, Ord is the count of sections the pages before it answered,
	// and DiffFrom and DiffTo are the two versions the difference was made for, resolved — to: 0 is the
	// version the concept stood at the first page, and a page that goes on answers that pair.
	DiffFrom int `json:"df,omitempty"`
	DiffTo   int `json:"dt,omitempty"`
}

// whereOf digests a listing's where — the keys sorted, as JSON writes a map —
// so a cursor sent with another is refused rather than continued. No where
// given, or an empty one, is "": no binding.
func whereOf(where map[string]string) string {
	if len(where) == 0 {
		return ""
	}
	raw, err := json.Marshal(where) //nolint:errchkjson // strings
	if err != nil {
		return "unreadable"
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

var errBadCursor = errors.New("not a cursor this server issued")

func encodeCursor(c *cursor) string {
	raw, _ := json.Marshal(c) //nolint:errchkjson // strings and a bool
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(s string) (cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, errBadCursor
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil || !json.Valid(bytes.TrimSpace(raw)) {
		return cursor{}, errBadCursor
	}
	return c, nil
}
