package store

import (
	"errors"
	"fmt"
)

// A listing of a whole small label — every token, every bundle — is read in
// ONE request, and the engine's diagnostics name such a read an unbounded
// scan (`queries.unbounded_scans`: "every Token node: N queries, last seen
// …"; `capsa doctor` repeats it after an ordinary day). Of the three ways
// the engine names — an indexed property, an ID, a limit — the limit is the
// one that is a read's own. Measured 2026-12-07 on v0.0.21: a limit that
// stands FIRST bounds the read — Limit(1) and Limit(5), and listingLimit,
// on Bundle and on Token alike, and the size is nothing (Limit(10001) on a
// label with no order is quiet) — while an order before the limit is named
// whatever the limit is (Limit(5), Limit(10001)): the engine reads the
// whole label to sort it. And a range on `slug` or on `name` — properties
// whose index is a unique one alone — is a scan without an index
// ("Bundle.slug (node range)", `queries.missing_indexes`); an index there
// is a schema's step. So a listing takes its limit before its order: the
// first listingLimit nodes of a label within the bound are the whole label,
// and the order is what it was. The bound is honest: the listing asks for
// one row more than it answers and refuses past the bound
// (ErrListingBounded) — a listing is never cut in silence. No page of
// tokens or of bundles is ever asked for; an installation past the bound is
// not an ordinary one, and is a person's to rule on.

// maxListing is how many nodes a listing of a whole label answers.
const maxListing = 10000

// listingLimit is what such a listing asks of the engine: one row more
// than maxListing, so a row past the bound is seen and refused.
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
