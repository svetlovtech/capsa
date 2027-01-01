package store

import "time"

// VersionSummary is one version of a concept as a listing shows it: the
// write's number, who made it, when, and how large — GetVersion opens one.
type VersionSummary struct {
	Version     int       `json:"version"`
	Actor       string    `json:"actor"`
	CreatedAt   time.Time `json:"created_at"`
	Size        int       `json:"size"`
	ContentHash string    `json:"content_hash"`
}

// VersionPrunePage bounds a pass of the versions' retention: one statement in a database deletes at most this
// many versions — a thousand rows, each a concept's whole content as it was written. The next pass goes on.
const VersionPrunePage = 1000

// ImportBase is what a concept's versions say of the imports: whether its
// newest version is one, and the content the newest of them stored.
type ImportBase struct {
	// Versions is how many versions the concept has; zero: none is recorded.
	Versions int
	// NewestImported is true when the newest version was written by an import.
	NewestImported bool
	// ImportHash is the content hash of the newest version an import wrote;
	// "" when none did.
	ImportHash string
}

// StoredConcept is a concept as an import reads the bundle it stores into: what decides the way of its
// file, and the version its write of that file is made conditional on.
type StoredConcept struct {
	ID   int64
	Hash string
	// Version is the version the concept stands at, in the trash as live.
	Version int
	// Trashed says the concept stands in the trash: a write of what it holds makes it live again — an
	// import's write alone leaves it there — and the import sends a file of its path only when the file
	// differs from what it holds.
	Trashed bool
}
