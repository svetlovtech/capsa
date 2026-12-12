package store

import (
	"context"
	"errors"
)

// ErrMoved: the base names a database of its own already — it was moved, or made there — and a move leaves it as it is.
var ErrMoved = errors.New("capsa: the base is in a database of its own")

// ErrDatabaseTaken: a database of the name a base's move planned stands already and no move of this base made it —
// its comment carries no mark of a move, or another base's. It is never dropped: the move is refused and names it.
var ErrDatabaseTaken = errors.New("capsa: a database of that name stands and no move of this base made it")

// OpenDatabase opens a database of the home's server as a store: the configuration's own, which runs at an open
// what every database runs. MigrateBase takes it for the database a base moves into.
type OpenDatabase func(ctx context.Context, database string) (Store, error)

// BaseMigration is the answer of one base's move out of the home into a database of its own: identifiers and counts,
// never a text.
type BaseMigration struct {
	// Bundle is the base's slug.
	Bundle string `json:"bundle"`
	// Database is the database the base took.
	Database string `json:"database"`
	// Rows is how many rows of the base stood in each table, in the home and — the same — in its database.
	Rows map[string]int64 `json:"rows"`
	// Head is the number of the move's row in both logs, the home's and the base's: every row the base writes
	// after the move stands above it, so a cursor held before the move resumes right after it.
	Head int64 `json:"head"`
	// Stray says that the database of an earlier run stood, registered for no base, and was dropped first.
	Stray bool `json:"stray,omitempty"`
}
