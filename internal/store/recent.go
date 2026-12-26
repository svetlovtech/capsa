package store

import "time"

// RecentLimit is how many of the newest documents a store's read of the recent ones answers, at most.
const RecentLimit = 50

// RecentCount is the documents first written in a window, of one bundle: the slug and their number.
type RecentCount struct {
	Bundle   string
	Concepts int
}

// RecentConcept is one of the newest documents of a window: the bundle it lives in, its path, its title and
// when it was first written. Its body is never read.
type RecentConcept struct {
	Bundle    string
	Path      string
	Title     string
	CreatedAt time.Time
}

// RecentConcepts is a store's answer to the read of the recent documents: the count by bundle, and the newest
// of them — at most the limit asked for — the newest first.
type RecentConcepts struct {
	ByBundle []RecentCount
	Newest   []RecentConcept
}
