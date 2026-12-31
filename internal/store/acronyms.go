package store

import "context"

// Acronyms is the pairs of an acronym and its long form, a bundle's: written by the concept that gave them — an
// import in its own sequence, the pass of `capsa index` for a bundle imported before — and read by the arm of the
// acronyms of `capsa eval run`, which grows a query by them. No search reads the table; a row is in no feed and
// grows no counter. Its types: acronyms.go (AcronymPair).
type Acronyms interface {
	// PutAcronyms replaces the pairs the concept at path gave by the ones given now — a concept that no longer
	// holds a pair loses its row — and answers how many stand for it. No pairs: its rows go and 0 is answered.
	// The write lands only while the concept stands live at version, the one the caller read off its text: a
	// concept another write overtook, or took to the trash, since is passed by, its rows left as they stand, and
	// the count answered is what stands — the pairs of a version never land after the version's own write. A
	// concept that does not stand live at the path is ErrNotFound; a bundle that does not stand is refused by the
	// table's own rule.
	PutAcronyms(ctx context.Context, bundleID, path string, version int, pairs []AcronymPair) (int, error)
	// LongForms answers the long forms of each acronym asked, the acronym as the table keys it: a pair of a bundle
	// among bundleIDs alone, nil standing for no restriction — the token's, as on every read. An acronym nobody
	// gave is absent, and so is a pair of a concept in the trash: it answers again once the concept is restored.
	// The forms are in the table's order: by path, then by the long form.
	LongForms(ctx context.Context, bundleIDs, acronyms []string) (map[string][]string, error)
}

// AcronymPair is one pair as a concept's text gave it: the acronym as the table keys it and the long form as
// written.
type AcronymPair struct {
	Acronym  string
	LongForm string
}
