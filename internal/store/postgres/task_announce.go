package postgres

// The janitor's announcement of a lease about to run out. A live lease of an in_progress task with a third of its
// length or less left, and not announced, gets its stamp, and the feed's row task.lease_soon stands in the same
// transaction: the row is the event a webhook reads, and the stamp is the «once». Nothing of the Task is written.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// announceColumns reads the janitor's page of the leases to announce: live (not ran out), with a third of the
// lease's length or less left — its end and its start one reading of the server's clock — and with no stamp. The
// page is served by the janitor's index on the lease's end, lowest end first: the one that runs out first is
// announced first. A task in the trash is not in it.
const announceColumns = `SELECT c.id, c.path, c.bundle_id, b.slug, COALESCE(c.lease_holder, ''), c.lease_token
	FROM concepts c JOIN bundles b ON b.id = c.bundle_id
	WHERE c.type = 'Task' AND c.deleted_at IS NULL AND c.status = 'in_progress'
		AND c.lease_token IS NOT NULL AND c.lease_announced_at IS NULL AND c.lease_until > now()
		AND c.lease_until <= now() + (c.lease_until - c.lease_claimed_at) / 3
	ORDER BY c.lease_until, c.id LIMIT $1`

// announceOne is the guarded statement of one lease: the stamp is set while the task still holds the lease that was
// read, still in progress, not announced and still inside its last third, and the row answers what the feed's row
// carries — the seconds left and the third's bound, integers of the server's clock.
const announceOne = `UPDATE concepts SET lease_announced_at = now()
	WHERE id = $1 AND type = 'Task' AND deleted_at IS NULL AND status = 'in_progress'
		AND lease_token = $2 AND lease_announced_at IS NULL AND lease_until > now()
		AND lease_until <= now() + (lease_until - lease_claimed_at) / 3
	RETURNING lease_until, EXTRACT(EPOCH FROM (lease_until - now()))::bigint, EXTRACT(EPOCH FROM (lease_until - lease_claimed_at) / 3)::bigint`

// AnnounceTaskLeases is the janitor's announcement, at most limit leases a call. The stamp and the row are one
// request: every stamp of the call and every row stand in one transaction, so a row that cannot be written leaves
// every stamp unset and the next pass announces again — never an announcement the feed does not carry. A lease
// renewed, released or taken again since the read is not announced: its statement writes nothing. A call answers
// the leases it announced, lowest end first.
func (s *Store) AnnounceTaskLeases(ctx context.Context, limit int, audit store.AuditRow) ([]store.AnnouncedLease, error) {
	out := []store.AnnouncedLease{}
	if limit <= 0 {
		return out, nil
	}
	err := s.transact(ctx, func(tx *sql.Tx) error {
		const op = "announce task leases"
		candidates, err := staleRows(ctx, tx, announceColumns, limit)
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		for _, c := range candidates {
			var (
				until       time.Time
				left, third int64
			)
			err := tx.QueryRowContext(ctx, announceOne, c.id, c.token).Scan(&until, &left, &third)
			if errors.Is(err, sql.ErrNoRows) {
				continue // renewed, released or taken again since the read
			}
			if err != nil {
				return fmt.Errorf("%s: %w", op, err)
			}
			a := store.AnnouncedLease{ConceptID: c.id, BundleID: c.bundleID, Slug: c.slug, Path: c.path, Holder: c.holder,
				LeaseUntil: utc(until), SecondsLeft: left, Third: third}
			more := map[string]any{"holder": a.Holder, "lease_until": a.LeaseUntil.Format(time.RFC3339),
				"seconds_left": a.SecondsLeft, "third": a.Third}
			if err := taskAuditRow(ctx, tx, a.ConceptID, store.ActionTaskLeaseSoon, audit,
				&store.Bundle{ID: a.BundleID, Slug: a.Slug}, a.Path, more); err != nil {
				return fmt.Errorf("%s: %w", op, err)
			}
			out = append(out, a)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		s.wakeFeed()
	}
	return out, nil
}
