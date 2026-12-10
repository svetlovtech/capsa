package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/svetlovtech/capsa/internal/store"
)

// The audit log as its own writes make it: a row of a transaction of its own, and the log read page by page.
// The change feed over the same rows is in changes.go.

// auditColumns is what a read of the audit log selects, in the order an AuditEntry is answered.
const auditColumns = `seq, COALESCE(data->>'actor', ''), action, COALESCE(path, ''), data->'detail', at`

// Audit records who did what to which concept, as a transaction of its own: the row alone, never inside another
// write's. tokenID and bundleID may be empty; detail may be nil (an empty object then). A bundle that is gone
// keeps its id on the row, its slug taken from the detail's `slug` when the row carries one.
func (s *Store) Audit(ctx context.Context, tokenID, actor, action, bundleID, path string, detail json.RawMessage) error {
	if len(detail) == 0 {
		detail = json.RawMessage(`{}`)
	}
	var extra map[string]any
	if err := json.Unmarshal(detail, &extra); err != nil {
		return fmt.Errorf("audit detail: %w", err) // not a request: what failed is named
	}
	err := s.transact(ctx, func(tx *sql.Tx) error {
		// The slug is read where the row is written: the two are one snapshot.
		var b *store.Bundle
		if bundleID != "" {
			var slug string
			err := tx.QueryRowContext(ctx, `SELECT slug FROM bundles WHERE id = $1`, bundleID).Scan(&slug)
			switch {
			case err == nil:
				b = &store.Bundle{ID: bundleID, Slug: slug}
			case errors.Is(err, sql.ErrNoRows):
				slug, _ = extra["slug"].(string)
				b = &store.Bundle{ID: bundleID, Slug: slug}
			default:
				return fmt.Errorf("audit: %w", mapErr(err))
			}
		}
		row := store.AuditRow{TokenID: tokenID, Actor: actor, Action: action}
		if err := auditRow(ctx, tx, row, b, path, extra); err != nil {
			return fmt.Errorf("audit: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.ping()
	return nil
}

// WriteAudit records a concept write's row as a transaction of its own: the detail is identifiers only —
// created, changed, the version after the write and the content hash — plus what the caller adds. A concept
// write that can carries its row in its own transaction (WriteOptions.Audit); this is for a write that is done
// already and changed nothing. An unknown bundle is ErrNotFound.
func (s *Store) WriteAudit(ctx context.Context, a store.AuditRow, c *store.Concept, res store.UpsertConceptResult) error {
	detail := make(map[string]any, len(a.Extra)+4)
	maps.Copy(detail, a.Extra)
	detail["created"] = res.Created
	detail[detailChanged] = res.Changed
	detail["version"] = res.Version
	detail["hash"] = c.ContentHash
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var slug string
		err := tx.QueryRowContext(ctx, `SELECT slug FROM bundles WHERE id = $1`, c.BundleID).Scan(&slug)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("audit: %w", store.ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("audit: %w", mapErr(err))
		}
		if err := auditRow(ctx, tx, a, &store.Bundle{ID: c.BundleID, Slug: slug}, c.Path, detail); err != nil {
			return fmt.Errorf("audit: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.ping()
	return nil
}

// scanAudit decodes one row of auditColumns: the row as it is stored, its time the server's, in UTC.
func scanAudit(scan func(dest ...any) error) (store.AuditEntry, error) {
	var e store.AuditEntry
	if err := scan(&e.ID, &e.Actor, &e.Action, &e.Path, &e.Detail, &e.CreatedAt); err != nil {
		return store.AuditEntry{}, err
	}
	e.CreatedAt = utc(e.CreatedAt)
	return e, nil
}

// AuditAfter returns up to limit audit rows after the cursor since, oldest first — a page of the log read from
// where the last one stopped, never the newest rows of the whole log again. Every row is shown, with its
// detail, the feed's hidden kinds among them. A limit of zero or less is no rows.
func (s *Store) AuditAfter(ctx context.Context, since int64, limit int) ([]store.AuditEntry, error) {
	if limit <= 0 {
		return []store.AuditEntry{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+auditColumns+` FROM audit_log WHERE seq > $1 ORDER BY seq LIMIT $2`, since, limit)
	if err != nil {
		return nil, fmt.Errorf("audit after: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.AuditEntry{}
	for rows.Next() {
		e, err := scanAudit(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("audit after: %w", mapErr(err))
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audit after: %w", mapErr(err))
	}
	return out, nil
}
