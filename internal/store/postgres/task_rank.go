package postgres

// The board's order: a Task's rank. Where nobody arranged the board it is the order of creation: a task written
// with no rank takes its creation time in milliseconds, and FillTaskRanks gives it to the tasks written before
// the rank existed. A reorder is the rank alone: no version, no content, no transition; its audit row carries
// identifiers.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// fillRanks gives every task without a rank its creation time in milliseconds. One statement, and idempotent: a rank
// that stands is never overwritten.
const fillRanks = `UPDATE concepts SET rank = floor(extract(epoch FROM created_at) * 1000)::bigint
	WHERE type = 'Task' AND rank IS NULL`

// taskLane is the lane of a note: the FROM and the WHERE of a statement whose first four parameters are the task's
// id, its bundle's id, its path and the calling token. A Task in that bundle at that path, under the lease rule of a
// put: the holder writes freely; another token's lease, ran out or not, refuses. setRank is the same lane written for
// an UPDATE, where the target needs no name.
const taskLane = ` FROM concepts WHERE concepts.id = $1 AND concepts.type = 'Task' AND concepts.bundle_id = $2 AND concepts.path = $3
	AND concepts.deleted_at IS NULL
	AND (concepts.lease_token IS NULL OR concepts.lease_token = $4)`

// setRank is the reorder.
const setRank = `UPDATE concepts SET rank = $5 WHERE concepts.id = $1 AND concepts.type = 'Task' AND concepts.bundle_id = $2
	AND concepts.path = $3 AND concepts.deleted_at IS NULL AND (concepts.lease_token IS NULL OR concepts.lease_token = $4)`

// renumberOne gives a task the rank it takes while the rank is the one that was read, or while it has none. A move
// that read no rank takes the rank it sends as nothing: a task whose rank is 0 keeps it. The lane is setRank's under
// the lease rule of a put. Its rows were taken by renumberLanes first, so the lease here never refuses what that
// statement let through: it stands as the lane's own shape.
const renumberOne = `UPDATE concepts SET rank = $1 WHERE id = $2 AND type = 'Task' AND deleted_at IS NULL
	AND ((rank IS NULL AND $3) OR (NOT $3 AND rank = $4)) AND (lease_token IS NULL OR lease_token = $5)`

// renumberLanes is the first statement of a renumber's transaction: the rows it would write, each once, in id order,
// held FOR UPDATE to the commit, with the lease each carries. The lease rule is judged on these rows, before the first
// write: judged in another statement, on another snapshot, a lease cleared meanwhile reads as none and its task is
// passed over while the column moves around it. Held here, a claim or a release that lands meanwhile waits for the
// renumber to end, and the lease judged is the one the ranks are written under. The order is the janitor's, so two
// renumbers of one column never wait on each other's rows; a task in the trash is nobody's to write and is left to the
// purge, which takes its rows in its own order.
const renumberLanes = `SELECT id, ` + leaseColumns + ` FROM concepts
	WHERE id = ANY($1::bigint[]) AND type = 'Task' AND deleted_at IS NULL ORDER BY id FOR UPDATE`

// holdRanks takes the lanes of a renumber and answers the lease of another token among them, ran out or not, with the
// task's path from its move: nil when none refuses. The rows stay locked to the commit.
func holdRanks(ctx context.Context, tx *sql.Tx, ranks []store.TaskRank, tokenID string) (*store.LeaseHeldError, error) {
	var (
		ids   = make([]int64, 0, len(ranks))
		paths = make(map[int64]string, len(ranks))
	)
	for _, tr := range ranks {
		ids = append(ids, tr.ID)
		paths[tr.ID] = tr.Path
	}
	rows, err := tx.QueryContext(ctx, renumberLanes, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var (
		id int64
		l  leaseRow
	)
	for rows.Next() {
		if err := rows.Scan(l.scan(&id)...); err != nil {
			return nil, mapErr(err)
		}
		if l.token.Valid && l.token.String != tokenID {
			return &store.LeaseHeldError{Holder: l.holder.String, Until: l.until.Time, Path: paths[id]}, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return nil, nil
}

// laneRefused names what refused the lane: ErrNotFound when no Task of that bundle stands at that path, or its
// lease is the caller's own; another token's lease as *store.LeaseHeldError, naming the holder and the end.
func laneRefused(ctx context.Context, tx *sql.Tx, conceptID int64, bundleID, path, tokenID string) error {
	var (
		isTask, inBundle, at bool
		l                    leaseRow
	)
	err := tx.QueryRowContext(ctx, `SELECT c.type = 'Task', c.bundle_id = $2, c.path = $3, `+leaseColumns+`
		FROM concepts c WHERE c.id = $1 AND c.deleted_at IS NULL`, conceptID, bundleID, path).Scan(l.scan(&isTask, &inBundle, &at)...)
	switch {
	case errors.Is(err, sql.ErrNoRows), err == nil && (!isTask || !inBundle || !at), err == nil && (l.token.String == "" || l.token.String == tokenID):
		return store.ErrNotFound
	case err != nil:
		return mapErr(err)
	}
	return &store.LeaseHeldError{Holder: l.holder.String, Until: l.until.Time}
}

// FillTaskRanks gives every task of the installation that has no rank its creation time, in milliseconds, so the
// board is in creation order where nobody arranged it. A rank set meanwhile is never overwritten. No audit row:
// the board's order is no content. It answers how many were written.
func (s *Store) FillTaskRanks(ctx context.Context) (int, error) {
	res, err := s.db.ExecContext(ctx, fillRanks)
	if err != nil {
		return 0, fmt.Errorf("fill task ranks: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("fill task ranks: %w", mapErr(err))
	}
	return int(n), nil
}

// SetTaskRank moves a task to a place in the board's order: its rank is set, then the audit row task.reorder is
// written last in the same transaction, so a refused reorder writes no row. The lane is under the lease rule of a
// put: the holder reorders freely; a lease of another token, ran out or not, refuses with ErrLeaseHeld and names
// the holder and the end. Anything else (an unknown id, a concept that is not a task, another bundle's or path's)
// is ErrNotFound. The row's detail carries the task's id and the rank, and what the audit row adds.
func (s *Store) SetTaskRank(ctx context.Context, conceptID, rank int64, tokenID string, audit store.AuditRow, b *store.Bundle, path string) error {
	if b == nil || path == "" {
		return fmt.Errorf("set task rank: %w: the audit row names the bundle and the task's path", store.ErrInvalidTaskNote)
	}
	bundleID, err := s.bundleIDBySlug(ctx, b.Slug)
	if err != nil {
		return fmt.Errorf("set task rank: %w", err)
	}
	err = s.transact(ctx, func(tx *sql.Tx) error {
		// The registry's row FOR SHARE to the end: a move of the base takes it first, and a reorder that waited
		// for one answers ErrMoved.
		if err := holdBase(ctx, tx, bundleID); err != nil {
			return fmt.Errorf("set task rank: %w", err)
		}
		res, err := tx.ExecContext(ctx, setRank, conceptID, bundleID, path, tokenID, rank)
		if err != nil {
			return fmt.Errorf("set task rank: %w", mapErr(err))
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("set task rank: %w", mapErr(err))
		} else if n == 0 {
			return fmt.Errorf("set task rank: %w", laneRefused(ctx, tx, conceptID, bundleID, path, tokenID))
		}
		return taskAuditRow(ctx, tx, conceptID, store.ActionTaskReorder, audit, &store.Bundle{ID: bundleID, Slug: b.Slug}, path,
			map[string]any{"rank": rank})
	})
	if err == nil {
		s.wakeFeed()
	}
	return err
}

// RenumberTaskRanks gives each task the rank it takes, as the token: bookkeeping, with no audit row. The rows are
// taken FOR UPDATE first (renumberLanes), and the lease rule of a put, SetTaskRank's, is judged on them before the
// first write: a task another token's lease holds, ran out or not, refuses the renumber whole with
// *store.LeaseHeldError — the holder, the end and the task's path — and nothing of it stands. Each move is then
// guarded by the rank that was read, and a task that has no rank yet is written only while it has none, so a reorder
// that landed meanwhile is never overwritten and is left out of the count. One transaction. It answers how many were
// written.
func (s *Store) RenumberTaskRanks(ctx context.Context, tokenID string, ranks []store.TaskRank) (int, error) {
	if len(ranks) == 0 {
		return 0, nil
	}
	written := 0
	err := s.transact(ctx, func(tx *sql.Tx) error {
		// The column is one base's: its registry's row is held FOR SHARE to the end, as the rank's own write holds
		// it. A task that stands in no base is gone, and its rank is not written below.
		if err := holdConceptBase(ctx, tx, ranks[0].ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("renumber task ranks: %w", err)
		}
		held, err := holdRanks(ctx, tx, ranks, tokenID)
		if err != nil {
			return fmt.Errorf("renumber task ranks: %w", err)
		}
		if held != nil {
			return fmt.Errorf("renumber task ranks: %w", held)
		}
		for _, tr := range ranks {
			var was int64
			if tr.Was != nil {
				was = *tr.Was
			}
			res, err := tx.ExecContext(ctx, renumberOne, tr.Becomes, tr.ID, tr.Was == nil, was, tokenID)
			if err != nil {
				return fmt.Errorf("renumber task ranks: %w", mapErr(err))
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("renumber task ranks: %w", mapErr(err))
			}
			// A move that lands on nothing — the rank moved since it was read, or the task is gone — is not counted.
			written += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return written, nil
}
