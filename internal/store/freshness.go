package store

// The freshness of the documents: what share of them stand past their `stale_after`, counted from the rows.

// FreshnessCounts is one base's live documents as the freshness counts them. Documents is every one of them — a
// Task is not a document —, Stale those whose `stale_after` has passed at the clock the count was taken against,
// and Malformed those whose `stale_after` could not be read as an instant: counted apart, never in Stale.
type FreshnessCounts struct {
	BundleID  string
	Documents int
	Stale     int
	Malformed int
}

// Freshness (Store declares it) is the count of the documents of the given bundles — none given, every bundle —
// as they stand at one clock: a row a base that holds a document, by the base's id; a base without one is in no
// row. One statement answers every count, under the one predicate of the trash: a concept in the trash is counted
// nowhere. The bundle restriction is the statement's filter.
