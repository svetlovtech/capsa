package postgres

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The two reads of the audit log that the lifted tests of every family assert through. They are the core's, in a
// file of their own; the rest of the log — the feed, the pulse, the seek — is the audit family's.

// auditColumns is what a read of the log's rows selects, in scanAuditEntry's order. The actor is in the row's data,
// and a row written without one is read with an empty actor: a NULL never reaches the scan.
const auditColumns = `seq, COALESCE(data->>'actor', ''), action, COALESCE(path, ''), COALESCE(data->'detail', '{}'), at`

// scanAuditEntry decodes one row of auditColumns: who did what to which concept, and when.
func scanAuditEntry(scan func(dest ...any) error) (store.AuditEntry, error) {
	var e store.AuditEntry
	if err := scan(&e.ID, &e.Actor, &e.Action, &e.Path, &e.Detail, &e.CreatedAt); err != nil {
		return e, err
	}
	e.CreatedAt = utc(e.CreatedAt)
	return e, nil
}

// RecentAudit returns the newest rows of the audit log, the end of the sequence read backwards: at most limit, every
// one of them, a row that changed nothing too. limit of zero or less is no rows.
func (s *Store) RecentAudit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	if limit <= 0 {
		return []store.AuditEntry{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+auditColumns+` FROM audit_log WHERE seq > 0 ORDER BY seq DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("recent audit: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.AuditEntry, 0)
	for rows.Next() {
		e, err := scanAuditEntry(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("recent audit: %w", mapErr(err))
		}
		out = append(out, e)
	}
	return out, mapErr(rows.Err())
}

// AuditHead is the newest number of the audit log: where a baseline cursor starts. Every row takes its number under
// a lock held to its commit, so none is still in flight below it. Zero before the first row.
func (s *Store) AuditHead(ctx context.Context) (int64, error) {
	var head int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(max(seq), 0) FROM audit_log`).Scan(&head); err != nil {
		return 0, fmt.Errorf("audit head: %w", mapErr(err))
	}
	return head, nil
}

// BundleAuditHead is the greatest number of the audit log's rows of one bundle: zero before its first row. One
// statement, under an index of the bundle and the number together (audit_of_bundle_by_seq): one entry is read,
// whatever the bundle has written.
func (s *Store) BundleAuditHead(ctx context.Context, bundleID string) (int64, error) {
	var head int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(max(seq), 0) FROM audit_log WHERE bundle_id = $1`, bundleID).Scan(&head); err != nil {
		return 0, fmt.Errorf("bundle audit head: %w", mapErr(err))
	}
	return head, nil
}
