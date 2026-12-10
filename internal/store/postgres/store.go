package postgres

import (
	"context"
	"database/sql"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/store"
)

// Store is the store on PostgreSQL: one database, brought to the schema this binary carries.
type Store struct {
	db *sql.DB
	// wake is the change feed's signal. A write pings it once it has committed. nil is nobody's.
	wake *feedsignal.Signal
}

// A *Store is a store.Store. A method added to the interface is given its port or its stub with it.
var _ store.Store = (*Store)(nil)

// New brings a database to the schema this binary carries (the ledger) and answers the store on it. The
// extensions the schema needs are the administrator's: capsa verifies them and installs nothing.
func New(ctx context.Context, db *sql.DB) (*Store, error) {
	fsys, err := Schema()
	if err != nil {
		return nil, err
	}
	if err := Apply(ctx, db, fsys); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// SetWake gives the store the change feed's signal: a write pings it after it has committed.
func (s *Store) SetWake(sig *feedsignal.Signal) { s.wake = sig }

// ping wakes the change feed's reader after a write.
func (s *Store) ping() {
	if s.wake != nil {
		s.wake.Ping()
	}
}
