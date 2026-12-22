package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The audit row of a write. Every write that records itself calls auditRow last, inside its own transaction: a
// refused write is rolled back with its row, and a row that cannot be written takes the write back with it.

// detailChanged is the key of the audit detail that says whether its write changed anything: the feed hides a row
// that says false.
const detailChanged = "changed"

// auditData is what an audit row carries beside its columns: identifiers only.
type auditData struct {
	Token  string          `json:"token,omitempty"`
	Actor  string          `json:"actor,omitempty"`
	Bundle string          `json:"bundle,omitempty"`
	Detail json.RawMessage `json:"detail"`
}

// auditRow writes one row of the change feed, in the caller's transaction. b names the bundle of the write (nil for
// none: a token's), path the concept's path or a bundle's slug; detail is what the row carries beside — identifiers
// only. A detail that does not marshal refuses the write before its row: nothing is written. The row takes its
// number under the audit's lock, which lives to the transaction's end: two writers take their numbers in the order
// they commit, and a reader that passed a number has seen every row below it.
func auditRow(ctx context.Context, tx *sql.Tx, a store.AuditRow, b *store.Bundle, path string, detail map[string]any) error {
	raw, err := json.Marshal(detail) //nolint:errchkjson // identifiers, counts and time values
	if err != nil {
		return fmt.Errorf("the audit detail: %w", err)
	}
	if detail == nil {
		raw = []byte(`{}`)
	}
	d := auditData{Token: a.TokenID, Actor: a.Actor, Detail: raw}
	var bundleID *string
	if b != nil {
		d.Bundle = b.Slug
		bundleID = &b.ID
	}
	data, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("the audit detail: %w", err)
	}
	changed := true
	if c, ok := detail[detailChanged].(bool); ok {
		changed = c
	}
	// The number follows the commits: it is read under the lock, so no row stands above the one this takes.
	seq, err := nextAuditNumber(ctx, tx)
	if err != nil {
		return err
	}
	if err := insertAuditRow(ctx, tx, seq, a.Action, bundleID, path, changed, data); err != nil {
		return err
	}
	// The row is in; a transaction that rolls back after it has counted one that never stood.
	auditWritten.With().Inc()
	return nil
}

// insertAuditRow is the one statement that writes a row of the audit log, in the caller's transaction and under the
// number given: the number is the caller's to take — auditRow reads it under the audit's lock (nextAuditNumber),
// and a move's row and a base's making's (migrateRow) take the number the home's transaction read there. bundleID
// is nil for a row of no bundle; path is a concept's path or a bundle's slug; data is the row's, marshalled. It takes
// no lock and counts nothing: auditRow counts the row it writes.
func insertAuditRow(ctx context.Context, q execer, seq int64, action string, bundleID *string, path string, changed bool, data []byte) error {
	if _, err := q.ExecContext(ctx, `INSERT INTO audit_log (seq, at, action, bundle_id, path, changed, data)
		VALUES ($1, clock_timestamp(), $2, $3, $4, $5, $6::jsonb)`, seq, action, bundleID, path, changed, data); err != nil {
		return mapErr(err)
	}
	return nil
}

// nextAuditNumber takes the audit's lock — it lives to the transaction's end — and answers the number the next row
// of this log takes: one past the greatest standing. No other writer takes a number while the lock stands, so a row
// written elsewhere under this number and the one auditRow writes here share it: a move's row, and a base's making's.
func nextAuditNumber(ctx context.Context, tx *sql.Tx) (int64, error) {
	// The number follows the commits: it is read under the lock, so no row stands above the one this takes.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, auditLock); err != nil {
		return 0, mapErr(err)
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(seq), 0) + 1 FROM audit_log`).Scan(&seq); err != nil {
		return 0, mapErr(err)
	}
	return seq, nil
}

// maxUnwrap is how many wrappers unwrapStore follows: a chain longer than that, and a wrapper that answers itself,
// end as a store that is not the store on PostgreSQL.
const maxUnwrap = 8

// unwrapStore answers the store on PostgreSQL under a store: itself, or the one its wrappers answer (store.Unwrapper),
// at most maxUnwrap down. False when no wrapper leads to it — one that answers itself spends the bound — and when
// the store is nil.
func unwrapStore(s store.Store) (*Store, bool) {
	for range maxUnwrap {
		if st, ok := s.(*Store); ok {
			return st, true
		}
		w, is := s.(store.Unwrapper)
		if !is {
			return nil, false
		}
		s = w.Unwrap()
	}
	st, ok := s.(*Store)
	return st, ok
}

// StartOwnBase makes a base stand in the database of its own and starts its log above the home's head. own is that
// database's store; b is the base's row as the home's registry answered it, naming the database. In the base's
// database, from one commit, stand the base's own row — the registry's, naming no database — and the audit row a
// under the base's slug as the path, with detail; in the home, in the commit that ends the making, the same row.
// Both stand under ONE number, the home's next: the move's way (moveBase) — the home takes the audit's lock and
// reads the number under it, the row is written in the base's database under the number given (migrateRow), and
// auditRow writes it in the home under the same — both by the one statement, insertAuditRow. So no cursor of the
// home's stands above a row of the base's, and the base's next number is one past this one.
//
// The base's row and the making's row appear together: a write that reaches the database while the base is made
// finds both or none, and one that finds them takes a number above the making's. A failure after the base's
// database committed leaves its two rows standing: the caller takes the database back, as a making that failed
// does. A store that is not the store on PostgreSQL is refused before anything is written: a wrapper over it
// (store.Unwrapper) is followed, by unwrapStore.
func (s *Store) StartOwnBase(ctx context.Context, own store.Store, b *store.Bundle, a store.AuditRow, detail map[string]any) error {
	dst, ok := unwrapStore(own)
	if !ok {
		return fmt.Errorf("start the base %s: the database's store is not the store on PostgreSQL", b.Slug)
	}
	row := *b
	row.Database = ""
	raw, err := dataOf(&row).raw()
	if err != nil {
		return fmt.Errorf("start the base %s: %w", b.Slug, err)
	}
	err = s.transact(ctx, func(tx *sql.Tx) error {
		head, err := nextAuditNumber(ctx, tx)
		if err != nil {
			return err
		}
		err = dst.transact(ctx, func(dtx *sql.Tx) error {
			if _, err := insertBundle(ctx, dtx, &row, raw); err != nil {
				return err
			}
			return migrateRow(ctx, dtx, head, a, b, detail)
		})
		if err != nil {
			return fmt.Errorf("the base %s in its own database: %w", b.Slug, err)
		}
		return auditRow(ctx, tx, a, b, b.Slug, detail)
	})
	if err != nil {
		return err
	}
	s.wakeFeed()
	return nil
}
