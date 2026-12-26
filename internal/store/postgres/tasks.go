package postgres

// The claim of a task, its renewal and its release: the seven lease columns of the task's row, written by one
// statement and judged on the server's clock, never the caller's. No audit row and no version is written here: a
// task's content is the concept write's. A second caller's statement waits on the row and judges the rule again on
// the row as the first caller left it, so exactly one of them claims.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// claimNotes is how many of the newest notes a claim reads back: what a tool shows is cut by its byte budget.
const claimNotes = 10

// leaseColumns are the seven columns of a lease, in the order every read of one scans them, and an eighth read
// that says whether the janitor announced the lease. The four are empty while nobody holds the task; the holder's
// three are empty when the claim's source named none.
const leaseColumns = `lease_token, lease_holder, lease_claimed_at, lease_until, lease_session, lease_harness, lease_machine,
	lease_announced_at IS NOT NULL`

// claimable lets a claim through: a Task in a status a claim makes sense for (open, stable: a task whose file
// names no status, or in_progress) and free now: no lease, or one that ran out.
const claimable = `type = 'Task' AND status IN ('open', 'stable', 'in_progress') AND (lease_token IS NULL OR lease_until <= now())`

// claimSets is what a claim sets, its parameters from $2: the token, the holder, the lease in milliseconds and the
// holder's three, an empty one absent. The start and the end are one reading of the server's clock, so their
// difference is the lease exactly.
const claimSets = `lease_token = $2, lease_holder = $3, lease_claimed_at = now(), lease_announced_at = NULL,
	lease_until = now() + $4::double precision * interval '1 millisecond',
	lease_session = NULLIF($5, ''), lease_harness = NULLIF($6, ''), lease_machine = NULLIF($7, '')`

// claimReturning is what a claim's statement reads back: the task, its version at the claim and the lease as it stands.
const claimReturning = `RETURNING id, path, version, ` + leaseColumns

// claimOne is the claim of a task by its id.
const claimOne = `UPDATE concepts SET ` + claimSets + ` WHERE id = $1 AND ` + claimable + ` ` + claimReturning

// leaseClear empties the eight columns: a release and the janitor's clear. The announcement's stamp goes with the
// lease it told of.
const leaseClear = `lease_token = NULL, lease_holder = NULL, lease_claimed_at = NULL, lease_until = NULL,
	lease_session = NULL, lease_harness = NULL, lease_machine = NULL, lease_announced_at = NULL`

// renewOne extends the lease of the holder while it is live, and clears the announcement's stamp: a renewed lease
// earns its own third. A ran-out one is not extended, and another token's is never touched: who claims again,
// claims like anybody else.
const renewOne = `UPDATE concepts SET lease_until = now() + $3::double precision * interval '1 millisecond', lease_announced_at = NULL
	WHERE id = $1 AND lease_token = $2 AND lease_until > now() RETURNING id, ` + leaseColumns

// renewNoted is renewOne as a note renews the lease: the same row and the same rule, with the clock read as the
// statement runs — clock_timestamp(), never now(), the transaction's start. A note's transaction takes the
// registry's row and writes the note before it comes here, and the holder's renewal that commits in that time
// stands on a later start: from the note's own, the end moves backwards under it. Read as the statement runs, on
// the row as a renewal that held it left it, the end is never earlier than a renewal of the same length left.
const renewNoted = `UPDATE concepts SET lease_until = clock_timestamp() + $3::double precision * interval '1 millisecond', lease_announced_at = NULL
	WHERE id = $1 AND lease_token = $2 AND lease_until > clock_timestamp() RETURNING id, ` + leaseColumns

// releaseOne is the release by the holder, of a ran-out lease too: it still names its holder.
const releaseOne = `UPDATE concepts SET ` + leaseClear + ` WHERE id = $1 AND lease_token = $2`

// leaseRow is the seven lease columns as a statement returned them, and whether the lease was announced; an
// absent one is not valid.
type leaseRow struct {
	token, holder, session, harness, machine sql.NullString
	claimed, until                           sql.NullTime
	announced                                bool
}

// lease is the lease the row carries. live is the caller's to say: it read the row under a condition that decided it.
func (l *leaseRow) lease(id int64, live bool) store.TaskLease {
	got := store.TaskLease{
		ConceptID: id,
		TokenID:   l.token.String,
		Holder:    l.holder.String,
		Session:   l.session.String,
		Harness:   l.harness.String,
		Machine:   l.machine.String,
		Live:      live,
		Announced: l.announced,
	}
	if l.claimed.Valid {
		got.ClaimedAt = utc(l.claimed.Time)
	}
	if l.until.Valid {
		got.LeaseUntil = utc(l.until.Time)
	}
	return got
}

// scan answers the destinations of the seven columns and the announcement, in the order of leaseColumns, after the
// ones a statement reads before them.
func (l *leaseRow) scan(after ...any) []any {
	return append(after, &l.token, &l.holder, &l.claimed, &l.until, &l.session, &l.harness, &l.machine, &l.announced)
}

// readLease scans one row of leaseOfTask: the task's id, the seven columns and whether the lease is live.
func readLease(scan func(dest ...any) error) (store.TaskLease, error) {
	var (
		id   int64
		l    leaseRow
		live bool
	)
	if err := scan(append(l.scan(&id), &live)...); err != nil {
		return store.TaskLease{}, err
	}
	return l.lease(id, live), nil
}

// validClaimant refuses an identifier of a claim outside its grammar before anything is sent. An empty one is
// absent, not wrong.
func validClaimant(who store.Claimant) error {
	for _, id := range []struct{ name, value string }{{"session", who.Session}, {"harness", who.Harness}, {"machine", who.Machine}} {
		if !store.ValidLeaseIdent(id.value) {
			return fmt.Errorf("%w: %s", store.ErrBadClaimant, id.name)
		}
	}
	return nil
}

// claimArgs are the parameters of every claim's statement, numbered as claimSets numbers them: the first names the
// task (its id, or the bundle for the queue), then the token, the holder, the lease and the holder's three. extra
// follows ($8 on).
func claimArgs(first any, tokenID string, who store.Claimant, lease time.Duration, extra ...any) []any {
	return append([]any{first, tokenID, who.Holder, lease.Milliseconds(), who.Session, who.Harness, who.Machine}, extra...)
}

// claim runs a claim's statement and reads the journal's head behind the task it took, in one transaction. No row
// came back: unknown, not a task or taken, and nothing was written. hold takes the registry's row of the base
// first (holdBase, holdConceptBase): the share stands to the end, and a claim that waited for a move of the base
// answers ErrMoved. A base that no row answers is one that is gone: nothing is ready, as an unknown one.
func (s *Store) claim(ctx context.Context, op, statement string, args []any, hold func(context.Context, *sql.Tx) error) (store.ClaimedTaskRow, bool, error) {
	var (
		got     store.ClaimedTaskRow
		version int64
		claimed bool
	)
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := hold(ctx, tx); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%s: %w", op, err)
		}
		var l leaseRow
		err := tx.QueryRowContext(ctx, statement, args...).Scan(l.scan(&got.ConceptID, &got.Path, &version)...)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("%s: %w", op, mapErr(err))
		}
		claimed = true
		got.TaskLease = l.lease(got.ConceptID, true)
		got.Version = int(version)
		notes, err := journalHead(ctx, tx, got.ConceptID, claimNotes)
		if err != nil {
			return fmt.Errorf("%s: the journal's head: %w", op, err)
		}
		got.Notes = notes
		return nil
	})
	if err != nil || !claimed {
		return store.ClaimedTaskRow{}, false, err
	}
	return got, true, nil
}

// ClaimTaskRowBy gives the lease of the task to the token for lease when nobody holds it, with the claimant whole:
// the holder and the session, the harness and the machine. The task's path, its version at the claim and the head of
// its journal come back from the same transaction. An identifier outside its grammar is refused before anything is
// sent. On PostgreSQL a claim is one awaited transaction, whatever options it carries.
func (s *Store) ClaimTaskRowBy(ctx context.Context, conceptID int64, tokenID string, who store.Claimant, lease time.Duration, _ ...store.SendOption) (store.ClaimedTaskRow, bool, error) {
	if err := validClaimant(who); err != nil {
		return store.ClaimedTaskRow{}, false, fmt.Errorf("claim task: %w", err)
	}
	return s.claim(ctx, "claim task", claimOne, claimArgs(conceptID, tokenID, who, lease),
		func(ctx context.Context, tx *sql.Tx) error { return holdConceptBase(ctx, tx, conceptID) })
}

// RenewTaskLease extends a live lease held by the token to now + lease. Nothing renewed answers false. The base's
// registry row — found by the base's id, as a write finds it, and never through the concept — is held FOR SHARE to
// the end (holdBase): a renewal that waited for a move of the base answers ErrMoved, and so does one whose base
// moved after the caller read the task, when nothing of the concept is left in the home to find the base by. Read
// as a task that is gone, that renewal answered "not claimed" and the caller let a lease go that stands in the
// base's database. A base whose row is gone renews nothing.
func (s *Store) RenewTaskLease(ctx context.Context, baseID string, conceptID int64, tokenID string, lease time.Duration) (store.TaskLease, bool, error) {
	var (
		id      int64
		l       leaseRow
		renewed bool
	)
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := holdBase(ctx, tx, baseID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("renew task lease: %w", err)
		}
		err := tx.QueryRowContext(ctx, renewOne, conceptID, tokenID, lease.Milliseconds()).Scan(l.scan(&id)...)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("renew task lease: %w", mapErr(err))
		}
		renewed = true
		return nil
	})
	if err != nil || !renewed {
		return store.TaskLease{}, false, err
	}
	return l.lease(id, true), true, nil
}

// ReleaseTaskLease removes the lease of the task when it is the token's, a ran-out one too. No lease of that token
// answers false. The base's registry row — found by the base's id, as a renewal finds it, and never through the
// concept — is held FOR SHARE to the end (holdBase): a release that waited for a move of the base answers ErrMoved,
// and so does one whose base moved after the caller read the task, when nothing of the concept is left in the home
// to find the base by. Read as a task that is gone, that release answered "nothing released", and the caller left a
// lease that stood live in the base's database until it ran out.
func (s *Store) ReleaseTaskLease(ctx context.Context, baseID string, conceptID int64, tokenID string) (bool, error) {
	released := false
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := holdBase(ctx, tx, baseID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("release task lease: %w", err)
		}
		res, err := tx.ExecContext(ctx, releaseOne, conceptID, tokenID)
		if err != nil {
			return fmt.Errorf("release task lease: %w", mapErr(err))
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("release task lease: %w", mapErr(err))
		}
		released = n > 0
		return nil
	})
	if err != nil {
		return false, err
	}
	return released, nil
}
