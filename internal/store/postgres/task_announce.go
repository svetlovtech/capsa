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
// no stamp. The third is the one the service passes ($3, a number of seconds — a third of
// CAPSA_TASK_LEASE_SECONDS, the length a claim and a renewal are made under), capped by what the row shows of the
// lease's own length, (lease_until - lease_claimed_at) / 3: the lease is announced inside the least of the two. The
// third is never computed of the row alone: a renewal moves the lease's end and keeps its start, so a third of the
// time since the claim grows with every renewal and would announce a renewed lease as soon as it is renewed,
// burning the stamp. The cap stands for one case — a lease made under a shorter setting, before the process
// restarted with a longer one, and not renewed since: never renewed, its row shows its length exactly, and it is
// not announced before its own last third. A lease renewed under the setting in force shows more than that setting,
// so the cap is above the third and changes nothing. The setting is a process's, read once at its start; a lease
// made under a longer one and not renewed since is judged by the setting in force, inside its own last third. The
// page is ordered by the lease's end, lowest first: the one that runs out first is announced first. A task in the
// trash is not in it.
//
// The page is a read, and its clock is a parameter: $now is the server's clock, read once in the transaction
// before the page (announceClock) and bound beside the third — the leases ending above it and within the third.
// Two parameters make a range the planner asks of the janitor's index on the lease's end (tasks_by_lease_end); the
// server's current clock in their place is read row by row and leaves the index aside. The clock is the server's,
// never the process's: the guarded statement judges on the server's clock, and a process whose clock led it by
// more than the third would read every lease as outside its window and hand the statement nothing. The server's
// current clock decides in the guarded write (announceOne), which runs on what the page answered. A lease that ran
// out between the page's clock and the statement is refused there; the window narrows and does not close — between
// the guard's reading and the commit a lease can still run out.
//
// The page locks the rows it answers (FOR UPDATE OF c SKIP LOCKED): a candidate another transaction holds is
// skipped this pass and taken the next, and the guarded statement that follows, in the same transaction, reads its
// clock on a row it holds — never after a wait for a lock, the one case in which a lease runs out unjudged: a
// statement that waited for a lock held and released without a write goes on with the clock it read before the
// wait. Alongside the lease's end the page reads its start: the two name the lease's generation, which the
// guarded statement compares.
//
// The locks are taken in the repository's order — a base's row before a table, a table before a row (moveBase):
// the bases of the candidates are read without a lock and held FOR SHARE first (holdBase), then the table's own
// lock, then the page's rows, then the guarded statement. A base's move holds the base's row FOR UPDATE and then
// the tables under SHARE, and deletes the base's rows under it; a page that locked a row before the table's lock
// and then asked for it would stand in a cycle with that delete. A base moved since the read, or gone, is left
// out of this pass with its rows; under the table's lock no row is held while the pass waits for a move's SHARE.
const announceColumns = `SELECT c.id, c.path, c.bundle_id, b.slug, COALESCE(c.lease_holder, ''), c.lease_token,
		c.lease_until, c.lease_claimed_at
	FROM concepts c JOIN bundles b ON b.id = c.bundle_id
	WHERE c.type = 'Task' AND c.deleted_at IS NULL AND c.status = 'in_progress'
		AND c.lease_token IS NOT NULL AND c.lease_announced_at IS NULL
		AND c.lease_until > $2::timestamptz AND c.lease_until <= $2::timestamptz + $3::double precision * interval '1 second'
		AND c.lease_until <= $2::timestamptz + (c.lease_until - c.lease_claimed_at) / 3
	ORDER BY c.lease_until, c.id LIMIT $1 FOR UPDATE OF c SKIP LOCKED`

// announceClock is the page's clock: the server's, read once in the transaction before the page and bound to it
// as a parameter — the bounds stay constants for the planner, as the page's plan pins.
const announceClock = `SELECT clock_timestamp()`

// announceBases is the page without its lock and without its rows: the candidates' bases alone, in the page's
// range, order and bound. A plain read takes ACCESS SHARE alone, which a move's SHARE on the tables does not
// refuse, so the bases are known before any is held; the page runs again, under its locks, over those that stand.
const announceBases = `SELECT c.bundle_id FROM concepts c
	WHERE c.type = 'Task' AND c.deleted_at IS NULL AND c.status = 'in_progress'
		AND c.lease_token IS NOT NULL AND c.lease_announced_at IS NULL
		AND c.lease_until > $2::timestamptz AND c.lease_until <= $2::timestamptz + $3::double precision * interval '1 second'
		AND c.lease_until <= $2::timestamptz + (c.lease_until - c.lease_claimed_at) / 3
	ORDER BY c.lease_until, c.id LIMIT $1`

// announceLockTable is the table's lock before any row of the page: the one the guarded statement asks for, taken
// first. Under a move's SHARE on the tables the pass waits here, holding the bases' shares and no row — the
// delete of a move never waits for a row this pass holds. A lock of a table, not an advisory one: its name does
// not end in Lock, the suffix of the advisory keys' rows (lockKeys), which TestAdvisoryLockKeysAreApart holds.
const announceLockTable = `LOCK TABLE concepts IN ROW EXCLUSIVE MODE`

// announceOne is the guarded statement of one lease: the stamp is set while the task still holds the lease the page
// read — the token, and the lease's generation, its end and its start as the page read them: a lease released and
// taken again by the same token is another lease, never announced as the old holder's —, still in progress, not
// announced and still inside its third, the range and the cap, on the server's current clock (clock_timestamp),
// the moment of the write. The row answers what the feed's row carries: the seconds left and the third it
// crossed, integers of the server's clock.
const announceOne = `UPDATE concepts SET lease_announced_at = clock_timestamp()
	WHERE id = $1 AND type = 'Task' AND deleted_at IS NULL AND status = 'in_progress'
		AND lease_token = $2 AND lease_until = $4 AND lease_claimed_at = $5 AND lease_announced_at IS NULL
		AND lease_until > clock_timestamp()
		AND lease_until <= clock_timestamp() + $3::double precision * interval '1 second'
		AND lease_until <= clock_timestamp() + (lease_until - lease_claimed_at) / 3
	RETURNING lease_until, EXTRACT(EPOCH FROM (lease_until - clock_timestamp()))::bigint,
		EXTRACT(EPOCH FROM LEAST($3::double precision * interval '1 second', (lease_until - lease_claimed_at) / 3))::bigint`

// announceCandidate is one lease of the janitor's page: the task and its lease as the page read and locked it.
// until and claimed are the lease's generation, which the guarded statement compares with the row's.
type announceCandidate struct {
	staleTask
	until, claimed time.Time
}

// announcePage reads the janitor's page: at most limit leases ending above now and within the third, lowest end
// first, each locked for the transaction and read with its generation.
func announcePage(ctx context.Context, tx *sql.Tx, limit int, now time.Time, third time.Duration) ([]announceCandidate, error) {
	rows, err := tx.QueryContext(ctx, announceColumns, limit, now, third.Seconds())
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var page []announceCandidate
	for rows.Next() {
		var (
			c             announceCandidate
			holder, token sql.NullString
		)
		if err := rows.Scan(&c.id, &c.path, &c.bundleID, &c.slug, &holder, &token, &c.until, &c.claimed); err != nil {
			return nil, mapErr(err)
		}
		c.holder, c.token = holder.String, token.String
		page = append(page, c)
	}
	return page, mapErr(rows.Err())
}

// announceClockOf reads the page's clock on the server: one statement, in the page's transaction and before it.
func announceClockOf(ctx context.Context, tx *sql.Tx) (time.Time, error) {
	var now time.Time
	if err := tx.QueryRowContext(ctx, announceClock).Scan(&now); err != nil {
		return time.Time{}, mapErr(err)
	}
	return now.UTC(), nil
}

// holdAnnounceBases holds the base of every candidate of the page as each write of a base's rows holds it: the
// registry's row FOR SHARE (holdBase), before the table's lock and before any row. A base moved since the read, or
// gone, is left out of this pass with its rows — the store of the database it names announces them. Answers the
// bases that stand, by id.
func holdAnnounceBases(ctx context.Context, tx *sql.Tx, limit int, now time.Time, third time.Duration) (map[string]bool, error) {
	ids, err := func() ([]string, error) {
		rows, err := tx.QueryContext(ctx, announceBases, limit, now, third.Seconds())
		if err != nil {
			return nil, mapErr(err)
		}
		defer func() { _ = rows.Close() }()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, mapErr(err)
			}
			ids = append(ids, id)
		}
		return ids, mapErr(rows.Err())
	}()
	if err != nil {
		return nil, err
	}
	held := make(map[string]bool, len(ids))
	for _, id := range ids {
		if _, seen := held[id]; seen {
			continue
		}
		err := holdBase(ctx, tx, id)
		stands := err == nil
		if err != nil && !errors.Is(err, store.ErrMoved) && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		held[id] = stands
	}
	return held, nil
}

// AnnounceTaskLeases is the janitor's announcement, at most limit leases a call, each inside the third the service
// passes — a third of the lease's length, the setting's. The page's clock is the server's, read once in the
// transaction before the page: it chooses the candidates, and the server's current clock decides on each. The
// bases of the candidates are held first, then the table, then the rows (announceColumns). The stamp and the row
// are one request: every stamp of the call and every row stand in one transaction, so a row that cannot be written
// leaves every stamp unset and the next pass announces again — never an announcement the feed does not carry. A
// lease renewed, released or taken again since the read is not announced: the page holds its row, and its
// statement writes nothing. A call answers the leases it announced, lowest end first.
func (s *Store) AnnounceTaskLeases(ctx context.Context, limit int, third time.Duration, audit store.AuditRow) ([]store.AnnouncedLease, error) {
	out := []store.AnnouncedLease{}
	if limit <= 0 || third <= 0 {
		return out, nil
	}
	err := s.transact(ctx, func(tx *sql.Tx) error {
		const op = "announce task leases"
		now, err := announceClockOf(ctx, tx)
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		held, err := holdAnnounceBases(ctx, tx, limit, now, third)
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		if len(held) == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, announceLockTable); err != nil {
			return fmt.Errorf("%s: %w", op, mapErr(err))
		}
		page, err := announcePage(ctx, tx, limit, now, third)
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		for i := range page {
			c := &page[i]
			if !held[c.bundleID] {
				continue // a base this pass does not hold: its rows are taken the next pass
			}
			var (
				until       time.Time
				left, bound int64
			)
			err := tx.QueryRowContext(ctx, announceOne, c.id, c.token, third.Seconds(), c.until, c.claimed).Scan(&until, &left, &bound)
			if errors.Is(err, sql.ErrNoRows) {
				continue // ran out between the page's clock and the statement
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
