package store

import (
	"errors"
	"fmt"
)

// A listing of a whole small label is read in ONE request, which the engine's
// diagnostics name an unbounded scan (`queries.unbounded_scans`). A limit
// that stands FIRST bounds the read; an order before it makes the engine
// read the whole label to sort it, whatever the limit is. A range on `slug`
// or `name` — a unique index alone — is a scan without an index. So a
// listing takes its limit before its order, and asks for one row more than
// it answers: past the bound it refuses (ErrListingBounded), never a cut in
// silence. No page of tokens or bundles is asked for: an installation past
// the bound is a person's to rule on.

// maxListing is how many nodes a listing of a whole label answers.
const maxListing = 10000

// listingLimit is what a listing asks of the engine: one row more than
// maxListing, so a row past the bound is seen and refused.
const listingLimit = maxListing + 1

// ErrListingBounded marks a listing that met more nodes than maxListing:
// nothing is answered, where a cut page would be wrong.
var ErrListingBounded = errors.New("capsa: the listing is bounded")

// bounded refuses the rows a listing read past maxListing.
func bounded(op, label string, rows []Row) ([]Row, error) {
	if len(rows) < listingLimit {
		return rows, nil
	}
	return nil, fmt.Errorf("%s: more than %d %s nodes, and a listing is bounded at %d: %w", op, maxListing, label, maxListing, ErrListingBounded)
}
