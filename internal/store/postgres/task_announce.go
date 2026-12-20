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

// announceColumns reads the janitor's page of the leases to announce: live (not ran out), inside the third and with
// no stamp. The third is the one the service passes ($2, a number of seconds — a third of
// CAPSA_TASK_LEASE_SECONDS, the length a claim and a renewal are made under), capped by what the row shows of the
// lease's own length, (lease_until - lease_claimed_at) / 3: the lease is announced inside the least of the two. The
// third is never computed of the row alone: a renewal moves the lease's end and keeps its start, so a third of the
// time since the claim grows with every renewal and would announce a renewed lease as soon as it is renewed,
// burning the stamp. The cap stands for one case — a lease made under a shorter setting, before the process
// restarted with a longer one, and not renewed since: never renewed, its row shows its length exactly, and it is
// not announced before its own last third. A lease renewed under the setting in force shows more than that setting,
// so the cap is above the third and changes nothing. The setting is a process's, read once at its start; a lease
// made under a longer one and not renewed since is judged by the setting in force, inside its own last third. Of
// the two bounds the first is the range the janitor's index serves — the leases ending above the clock and within
// the third — and the second is the cap on it. The page is ordered by the lease's end, lowest first: the one that
// runs out first is announced first. A task in the trash is not in it.
//
// The clock is the server's current one (clock_timestamp), never the transaction's start: the stamp, the seconds
// left and the guard each read their own moment, and the row describes the moment of the write. A lease that runs
// out while its statement waits for the row is not announced; the window narrows and does not close — between the
// guard's reading and the commit a lease can still run out.
const announceColumns = `SELECT c.id, c.path, c.bundle_id, b.slug, COALESCE(c.lease_holder, ''), c.lease_token
	FROM concepts c JOIN bundles b ON b.id = c.bundle_id
	WHERE c.type = 'Task' AND c.deleted_at IS NULL AND c.status = 'in_progress'
		AND c.lease_token IS NOT NULL AND c.lease_announced_at IS NULL AND c.lease_until > clock_timestamp()
		AND c.lease_until <= clock_timestamp() + $2::double precision * interval '1 second'
		AND c.lease_until <= clock_timestamp() + (c.lease_until - c.lease_claimed_at) / 3
	ORDER BY c.lease_until, c.id LIMIT $1`

// announceOne is the guarded statement of one lease: the stamp is set while the task still holds the lease that was
// read, still in progress, not announced and still inside the third — the range and the cap, as the page reads
// them — and the row answers what the feed's row carries: the seconds left and the third it crossed, integers of
// the server's clock.
const announceOne = `UPDATE concepts SET lease_announced_at = clock_timestamp()
	WHERE id = $1 AND type = 'Task' AND deleted_at IS NULL AND status = 'in_progress'
		AND lease_token = $2 AND lease_announced_at IS NULL AND lease_until > clock_timestamp()
		AND lease_until <= clock_timestamp() + $3::double precision * interval '1 second'
		AND lease_until <= clock_timestamp() + (lease_until - lease_claimed_at) / 3
	RETURNING lease_until, EXTRACT(EPOCH FROM (lease_until - clock_timestamp()))::bigint,
		EXTRACT(EPOCH FROM LEAST($3::double precision * interval '1 second', (lease_until - lease_claimed_at) / 3))::bigint`

// AnnounceTaskLeases is the janitor's announcement, at most limit leases a call, each inside the third the service
// passes — a third of the lease's length, the setting's. The stamp and the row are one request: every stamp of the
// call and every row stand in one transaction, so a row that cannot be written leaves every stamp unset and the
// next pass announces again — never an announcement the feed does not carry. A lease renewed, released or taken
// again since the read is not announced: its statement writes nothing. A call answers the leases it announced,
// lowest end first.
func (s *Store) AnnounceTaskLeases(ctx context.Context, limit int, third time.Duration, audit store.AuditRow) ([]store.AnnouncedLease, error) {
	out := []store.AnnouncedLease{}
	if limit <= 0 || third <= 0 {
		return out, nil
	}
	err := s.transact(ctx, func(tx *sql.Tx) error {
		const op = "announce task leases"
		candidates, err := staleRows(ctx, tx, announceColumns, limit, third.Seconds())
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		for _, c := range candidates {
			var (
				until       time.Time
				left, bound int64
			)
			err := tx.QueryRowContext(ctx, announceOne, c.id, c.token, third.Seconds()).Scan(&until, &left, &bound)
			if errors.Is(err, sql.ErrNoRows) {
				continue // renewed, released or taken again since the read
			}
			if err != nil {
				return fmt.Errorf("%s: %w", op, mapErr(err))
			}
			a := store.AnnouncedLease{ConceptID: c.id, BundleID: c.bundleID, Slug: c.slug, Path: c.path, Holder: c.holder,
				LeaseUntil: utc(until), SecondsLeft: left, Third: bound}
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
