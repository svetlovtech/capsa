package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
)

// missingTable is the server's code when the ledger's table is not there: no capsa started on this database.
const missingTable = "42P01"

// State is what the ledger of a database says against the migrations a binary carries: versions alone.
type State struct {
	// Applied is every version the ledger holds, ascending — this binary's and another family's alike.
	Applied []int
	// Pending is what this binary carries and the ledger does not hold, ascending: a start applies each.
	// Empty when the ledger refused, whatever else is not applied.
	Pending []int
}

// ReadState reads the ledger of db against the migrations in fsys and changes nothing: no table is made and no
// migration runs. A database without the ledger's table holds nothing applied, so every migration is pending.
// The refusals are Apply's — a ledger a newer capsa wrote (LedgerAheadError), an applied migration whose file
// changed (MigrationChangedError) — and the versions read before the refusal stand in the State. An error of
// the server carries its code alone.
func ReadState(ctx context.Context, db *sql.DB, fsys fs.FS) (State, error) {
	known, err := Load(fsys)
	if err != nil {
		return State{}, err
	}
	// The ledger is read on one connection, as Apply reads it on the one that holds its lock.
	conn, err := db.Conn(ctx)
	if err != nil {
		return State{}, fmt.Errorf("a connection for the ledger: %w", mapErr(err))
	}
	defer func() { _ = conn.Close() }()
	applied, err := appliedRows(ctx, conn)
	if err != nil {
		// appliedRows answers the package's own error by the code alone: the driver's is not kept.
		if refused, ok := errors.AsType[*Error](err); !ok || refused.SQLState != missingTable {
			return State{}, err
		}
		applied = nil
	}
	state := State{Applied: make([]int, 0, len(applied))}
	for _, row := range applied {
		state.Applied = append(state.Applied, row.version)
	}
	pending, err := pendingMigrations(applied, known)
	for _, m := range pending {
		state.Pending = append(state.Pending, m.Version)
	}
	return state, err
}
