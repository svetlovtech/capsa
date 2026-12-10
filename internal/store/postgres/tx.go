package postgres

// Shared by every family of the store: a write's transaction, the times a read answers and the database's own
// refusals. Nothing here is one family's to change.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// notFound reports a read that found no row: sql's ErrNoRows is the store's own ErrNotFound; anything else is
// the database's refusal, by its code alone.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return mapErr(err)
}

// transact runs a write in one transaction: what it writes stands whole, or nothing of it does. A write that
// answers an error — the store's own refusal among them — is rolled back with everything it wrote.
func (s *Store) transact(ctx context.Context, write func(tx *sql.Tx) error) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return mapErr(err)
	}
	// A committed transaction is not rolled back: the error is nil once the commit stood.
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = write(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return mapErr(err)
	}
	return nil
}

// utc is a time read from the database: UTC, at the milliseconds the columns keep.
func utc(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }
