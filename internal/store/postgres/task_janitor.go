package postgres

// The janitor of the leases. An in_progress task whose lease ran out (its worker died) or that has none (a zombie)
// loses the lease and is returned for the status write, lowest id first, at most limit a call. A lease that became
// live again between the read and the clear is neither cleared nor returned. A ran-out lease on a task of another
// status is cleared without being returned. No audit row: nothing here is a transition.

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// staleColumns reads one of the janitor's lists: the task, where it is, the holder of its lease and the lease's token
// (empty for a task without one), lowest id first, at most limit. A task in the trash is in none of the lists: the
// service could do nothing with it, and it would take the place of a live one in the batch.
const staleColumns = `SELECT c.id, c.path, c.bundle_id, b.slug, COALESCE(c.lease_holder, ''), c.lease_token
	FROM concepts c JOIN bundles b ON b.id = c.bundle_id
	WHERE c.type = 'Task' AND c.deleted_at IS NULL AND `

// The three lists: in_progress with a lease that ran out, in_progress with none, and another status with a lease
// that ran out. The first two are read by their indexes: the leases by their end, the others among the in_progress.
const (
	staleRan   = staleColumns + `c.status = 'in_progress' AND c.lease_token IS NOT NULL AND c.lease_until <= now() ORDER BY c.id LIMIT $1`
	staleNone  = staleColumns + `c.status = 'in_progress' AND c.lease_token IS NULL ORDER BY c.id LIMIT $1`
	staleOther = staleColumns + `c.status <> 'in_progress' AND c.lease_token IS NOT NULL AND c.lease_until <= now() ORDER BY c.id LIMIT $1`
)

// clearGuard clears the leases read while each still holds the lease that was read and it has run out. The statement
// names the status the task must still have, and a task trashed since the read is left as it stands.
const clearGuard = ` FROM unnest($1::bigint[], $2::text[]) AS k(id, token)
	WHERE concepts.id = k.id AND concepts.type = 'Task' AND concepts.deleted_at IS NULL AND concepts.lease_token = k.token AND concepts.lease_until <= now() AND `

const (
	clearStale = `UPDATE concepts SET ` + leaseClear + clearGuard + `concepts.status = 'in_progress' RETURNING concepts.id`
	clearOther = `UPDATE concepts SET ` + leaseClear + clearGuard + `concepts.status <> 'in_progress' RETURNING concepts.id`
)

// staleTask is one task the janitor read. token is the lease on it, "" for a task without one.
type staleTask struct {
	id                           int64
	path, bundleID, slug, holder string
	token                        string
}

// staleRows reads one of the janitor's lists; args are the statement's parameters, the limit first.
func staleRows(ctx context.Context, q querier, statement string, args ...any) ([]staleTask, error) {
	rows, err := q.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var stale []staleTask
	for rows.Next() {
		var (
			c             staleTask
			holder, token sql.NullString
		)
		if err := rows.Scan(&c.id, &c.path, &c.bundleID, &c.slug, &holder, &token); err != nil {
			return nil, mapErr(err)
		}
		c.holder, c.token = holder.String, token.String
		stale = append(stale, c)
	}
	return stale, mapErr(rows.Err())
}

// clearLeases is the janitor's guarded clear of the leases it read. It answers the ids cleared.
func clearLeases(ctx context.Context, tx *sql.Tx, statement string, stale []staleTask) (map[int64]bool, error) {
	ids, tokens := make([]int64, 0, len(stale)), make([]string, 0, len(stale))
	for _, c := range stale {
		ids, tokens = append(ids, c.id), append(tokens, c.token)
	}
	rows, err := tx.QueryContext(ctx, statement, ids, tokens)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	cleared := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, mapErr(err)
		}
		cleared[id] = true
	}
	return cleared, mapErr(rows.Err())
}

// ExpireTaskLeases is the janitor's step: up to limit in_progress tasks of the installation whose lease ran out or
// that have none lose the lease and are returned, lowest id first. A task without a lease has nothing to clear and
// is returned by every replica that reads it; the service's expected-version write lets one of them land. A lease
// renewed or taken again since the read keeps its lease and is not returned. Ran-out leases on tasks that are not
// in_progress are cleared without being returned, up to limit a call.
func (s *Store) ExpireTaskLeases(ctx context.Context, limit int) ([]store.StaleTask, error) {
	out := []store.StaleTask{}
	if limit <= 0 {
		return out, nil
	}
	err := s.transact(ctx, func(tx *sql.Tx) error {
		const op = "expire task leases"
		returned, err := returnStale(ctx, tx, limit)
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		out = append(out, returned...)
		if err := clearOtherLeases(ctx, tx, limit); err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// returnStale is the janitor's first step: the lowest ids of the two in_progress lists, their leases cleared where
// each still holds the lease that was read.
func returnStale(ctx context.Context, tx *sql.Tx, limit int) ([]store.StaleTask, error) {
	ran, err := staleRows(ctx, tx, staleRan, limit)
	if err != nil {
		return nil, err
	}
	none, err := staleRows(ctx, tx, staleNone, limit)
	if err != nil {
		return nil, err
	}
	// The lowest ids of the union, each list being cut to limit already.
	stale := slices.Concat(ran, none)
	slices.SortFunc(stale, func(a, b staleTask) int { return cmp.Compare(a.id, b.id) })
	stale = stale[:min(len(stale), limit)]
	leased := make([]staleTask, 0, len(stale))
	for _, c := range stale {
		if c.token != "" {
			leased = append(leased, c)
		}
	}
	cleared := map[int64]bool{}
	if len(leased) > 0 {
		if cleared, err = clearLeases(ctx, tx, clearStale, leased); err != nil {
			return nil, err
		}
	}
	var returned []store.StaleTask
	for _, c := range stale {
		// One that held a lease is returned only when its clear wrote: it was not renewed or taken again since the read.
		if c.token != "" && !cleared[c.id] {
			continue
		}
		returned = append(returned, store.StaleTask{ConceptID: c.id, BundleID: c.bundleID, Slug: c.slug, Path: c.path, Holder: c.holder})
	}
	return returned, nil
}

// clearOtherLeases is the janitor's second step, on the tasks of another status than in_progress: their ran-out
// leases are cleared, and nothing is returned.
func clearOtherLeases(ctx context.Context, tx *sql.Tx, limit int) error {
	other, err := staleRows(ctx, tx, staleOther, limit)
	if err != nil || len(other) == 0 {
		return err
	}
	_, err = clearLeases(ctx, tx, clearOther, other)
	return err
}
