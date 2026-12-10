package postgres

// The leases' reads: one lease, and every lease of a bundle's tasks, each with Live on the server's clock.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// leaseOfTask is a lease as a read answers it: the task, the seven columns, and whether the lease is live now.
const leaseOfTask = `SELECT c.id, ` + leaseColumns + `, c.lease_until > now() FROM concepts c WHERE `

const oneLease = leaseOfTask + `c.id = $1 AND c.lease_token IS NOT NULL`

const bundleLeases = leaseOfTask + `c.bundle_id = $1 AND c.type = 'Task' AND c.lease_token IS NOT NULL ORDER BY c.id`

// GetTaskLease answers the lease of the task and true; false when it has none. A lease that ran out is answered
// too, with Live false: it names its holder until a takeover or the janitor clears it.
func (s *Store) GetTaskLease(ctx context.Context, conceptID int64) (store.TaskLease, bool, error) {
	lease, err := readLease(s.db.QueryRowContext(ctx, oneLease, conceptID).Scan)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return store.TaskLease{}, false, nil
	case err != nil:
		return store.TaskLease{}, false, fmt.Errorf("get task lease: %w", mapErr(err))
	}
	return lease, true, nil
}

// ListTaskLeases answers every lease of a bundle's tasks, live or not, in the order of the tasks' ids. It has no
// bound, as on the graph: a board's read is bounded at the flip, and this is not changed here (docs/postgresql.md §9).
func (s *Store) ListTaskLeases(ctx context.Context, bundleID string) ([]store.TaskLease, error) {
	rows, err := s.db.QueryContext(ctx, bundleLeases, bundleID)
	if err != nil {
		return nil, fmt.Errorf("list task leases: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	leases := []store.TaskLease{}
	for rows.Next() {
		lease, err := readLease(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("list task leases: %w", mapErr(err))
		}
		leases = append(leases, lease)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list task leases: %w", mapErr(err))
	}
	return leases, nil
}
