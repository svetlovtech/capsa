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

// auditLock is the advisory lock under which a row takes its number. It lives to the transaction's end, so two
// writers take their numbers in the order they commit: a reader that passed a number has seen every row below it.
const auditLock int64 = 5211037701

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
// only. A detail that does not marshal refuses the write before its row: nothing is written.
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
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, auditLock); err != nil {
		return mapErr(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_log (seq, at, action, bundle_id, path, changed, data)
		VALUES ((SELECT COALESCE(max(seq), 0) + 1 FROM audit_log), clock_timestamp(), $1, $2, $3, $4, $5::jsonb)`,
		a.Action, bundleID, path, changed, data)
	if err != nil {
		return mapErr(err)
	}
	// The row is in; a transaction that rolls back after it has counted one that never stood.
	auditWritten.With().Inc()
	return nil
}
