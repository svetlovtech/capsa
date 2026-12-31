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

// readyTask is the queue's rule, written once for the claim and for the count: a task of the bundle ($bundle), open,
// under the prefix ($prefix) and free — no live lease —, every concept it depends on done, and addressed to nobody or
// to the caller's account ($account; empty: a token of the installation, which no addressed task is for). The
// parameters are named by the caller: the claim's statement numbers them as its UPDATE does.
func readyTask(bundle, prefix, account string) string {
	return `c.bundle_id = ` + bundle + ` AND c.type = 'Task' AND c.status IN ('open', 'stable') AND starts_with(c.path, ` + prefix + `)
	  AND c.deleted_at IS NULL
	  AND (c.lease_token IS NULL OR c.lease_until <= now())
	  AND NOT EXISTS (SELECT 1 FROM links l JOIN concepts d ON d.id = l.dst_id
	                   WHERE l.src_id = c.id AND l.kind = 'depends_on' AND d.deleted_at IS NULL AND d.status <> 'done')
	  AND (c.assignee IS NULL OR c.assignee = ` + account + `)`
}

// nextReady is the queue's statement. next is the first task of the bundle under the prefix, in the order of the
// board (the rank, then the path), that is ready by readyTask's rule. FOR UPDATE SKIP LOCKED passes over a row
// another worker holds: it is being claimed. The claim that follows re-judges its rule on the row it writes, and
// reads the lease back as every claim does (claimReturning): the row's id is next's under another name, so no
// column of the read-back is ambiguous and the one list serves.
//
// A dependency reopened between a read and a claim is seen here, since both are one statement.
var nextReady = `WITH next AS (
	SELECT c.id AS ready_id FROM concepts c
	WHERE ` + readyTask("$1", "$8", "$9") + `
	ORDER BY c.rank, c.path LIMIT 1 FOR UPDATE SKIP LOCKED
)
UPDATE concepts SET ` + claimSets + ` FROM next WHERE concepts.id = next.ready_id AND ` + claimable + ` ` + claimReturning

// countReady counts the queue: the ready tasks under the prefix, a task just claimed aside — its lease is live.
var countReady = `SELECT count(*) FROM concepts c WHERE ` + readyTask("$1", "$2", "$3")

// ClaimNextReadyTaskIn claims the first ready task of the bundle in the board's order: open, every dependency done,
// no live lease. prefix limits the candidates to a path prefix ("" is the whole bundle). account is the caller's — the
// login a token is made for; empty for a token of the installation — and a task addressed to another account is passed
// over, as a blocked or a busy one is. The claim reads the task's
// path, its version and its journal's head back, as ClaimTaskRowBy does. An unknown bundle has nothing ready.
func (s *Store) ClaimNextReadyTaskIn(ctx context.Context, b *store.Bundle, prefix, account, tokenID string, who store.Claimant, lease time.Duration, _ ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	if err := validClaimant(who); err != nil {
		return store.ClaimedTaskRow{}, false, fmt.Errorf("claim next task: %w", err)
	}
	if b == nil {
		return store.ClaimedTaskRow{}, false, nil
	}
	return s.claim(ctx, "claim next task", nextReady, claimArgs(b.ID, tokenID, who, lease, prefix, account),
		func(ctx context.Context, tx *sql.Tx) error { return holdBase(ctx, tx, b.ID) })
}

// CountReadyTasksIn counts the ready tasks of the bundle under the prefix by the queue's rule: what
// ClaimNextReadyTaskIn would hand out, a task whose lease is live aside — so a claim asks it after its own and
// learns how many are left. A read of its own, in no transaction: a hint of the moment, never a promise. An
// unknown bundle has none.
func (s *Store) CountReadyTasksIn(ctx context.Context, b *store.Bundle, prefix, account string) (int, error) {
	if b == nil {
		return 0, nil
	}
	var n int
	if err := s.db.QueryRowContext(ctx, countReady, b.ID, prefix, account).Scan(&n); err != nil {
		return 0, fmt.Errorf("count ready tasks: %w", mapErr(err))
	}
	return n, nil
}
