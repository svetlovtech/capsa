package postgres

// The queue: the first ready task of a bundle, taken by one statement. The
// candidates are read in the order of the board, and the first that is free and
// whose dependencies are all done is locked and claimed by the same statement, so
// the order holds, and a task behind many of one rank is reached.

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// nextReady is the queue's statement. next is the first task of the bundle under the prefix, in the order of the
// board (the rank, then the path), that is open, free and ready: every concept it depends on is done. FOR UPDATE SKIP
// LOCKED passes over a row another worker holds: it is being claimed. The claim that follows re-judges its rule on
// the row it writes.
//
// A dependency reopened between a read and a claim is seen here, since both are one statement.
const nextReady = `WITH next AS (
	SELECT c.id FROM concepts c
	WHERE c.bundle_id = $1 AND c.type = 'Task' AND c.status IN ('open', 'stable') AND starts_with(c.path, $8)
	  AND c.deleted_at IS NULL
	  AND (c.lease_token IS NULL OR c.lease_until <= now())
	  AND NOT EXISTS (SELECT 1 FROM links l JOIN concepts d ON d.id = l.dst_id
	                   WHERE l.src_id = c.id AND l.kind = 'depends_on' AND d.deleted_at IS NULL AND d.status <> 'done')
	ORDER BY c.rank, c.path LIMIT 1 FOR UPDATE SKIP LOCKED
)
UPDATE concepts SET ` + claimSets + ` FROM next WHERE concepts.id = next.id AND ` + claimable + `
	RETURNING concepts.id, concepts.path, concepts.version, concepts.lease_token, concepts.lease_holder,
		concepts.lease_claimed_at, concepts.lease_until, concepts.lease_session, concepts.lease_harness, concepts.lease_machine`

// ClaimNextReadyTaskIn claims the first ready task of the bundle in the board's order: open, every dependency done,
// no live lease. prefix limits the candidates to a path prefix ("" is the whole bundle). The claim reads the task's
// path, its version and its journal's head back, as ClaimTaskRowBy does. An unknown bundle has nothing ready.
func (s *Store) ClaimNextReadyTaskIn(ctx context.Context, b *store.Bundle, prefix, tokenID string, who store.Claimant, lease time.Duration, _ ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	if err := validClaimant(who); err != nil {
		return store.ClaimedTaskRow{}, false, fmt.Errorf("claim next task: %w", err)
	}
	if b == nil {
		return store.ClaimedTaskRow{}, false, nil
	}
	return s.claim(ctx, "claim next task", nextReady, claimArgs(b.ID, tokenID, who, lease, prefix),
		func(ctx context.Context, tx *sql.Tx) error { return holdBase(ctx, tx, b.ID) })
}
