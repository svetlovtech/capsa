package postgres

import (
	"context"
	"database/sql"

	"github.com/svetlovtech/capsa/internal/store"
)

// The plugins' state: a row per plugin the console has set, and the audit row of its write in the same
// transaction — the row, then the audit row, last.

// setPluginSQL writes a plugin's row where it stands and brings it in where it does not.
const setPluginSQL = `INSERT INTO plugins (id, enabled, changed_at, changed_by) VALUES ($1, $2, $3, $4)
	ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, changed_at = EXCLUDED.changed_at, changed_by = EXCLUDED.changed_by`

// PluginStates answers every plugin's row, by id.
func (s *Store) PluginStates(ctx context.Context) ([]store.PluginState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, enabled, changed_at, changed_by FROM plugins ORDER BY id`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	out := []store.PluginState{}
	for rows.Next() {
		var p store.PluginState
		if err := rows.Scan(&p.ID, &p.Enabled, &p.ChangedAt, &p.ChangedBy); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// SetPluginState writes a plugin's row and its audit row in one transaction: the row's path in the log is the
// plugin's id, and a row that cannot be written takes the state back with it. The store knows no registry: an
// id is the service's to check.
func (s *Store) SetPluginState(ctx context.Context, state store.PluginState, audit store.AuditRow) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, setPluginSQL, state.ID, state.Enabled, state.ChangedAt, state.ChangedBy); err != nil {
			return mapErr(err)
		}
		return auditRow(ctx, tx, audit, nil, state.ID, audit.Extra)
	})
}
