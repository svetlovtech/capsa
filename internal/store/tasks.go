package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// Tasks: the lease on the task's own node, and what the store does around
// it — the claim, the renewal, the release, the queue and the janitor. A
// task is a concept of type Task (okf); its status and its dependencies are
// in the concept and in the bundle's links. The lease is this file's; its
// reads are task_leases.go, the queue task_queue.go, the board's order
// task_rank.go, the janitor task_janitor.go. A file here writes a lease and
// nothing else: a task's content is written by the concept write, under the
// lease rule of lease.go. Every write here is one request (doc.go, rule 3):
// the task is looked up with the lease rule in the lane's predicate, the
// properties are set on the lane's node, and the answer says whether the
// lane wrote. A claim that lost a race has one of two answers: the lane
// empty (the winner's lease is there), or a transaction conflict — which
// committed nothing, is sent again whole, and then sees the winner's lease.
// Nobody is told "claimed" unless its own request set the lease — the four
// properties and the holder's three (Claimant).

// leaseProps are what a read of a task's lease asks of its node: the four
// properties, the three of the holder's identity (absent when no source named
// them), and what identifies the task.
var leaseProps = []string{propID, propPath, propVersion, leaseToken, leaseHolder, leaseClaimedAt, leaseUntil, leaseSession, leaseHarness, leaseMachine}

// Claimant is who takes a lease: the holder — a free name, the token's
// unless the caller passes one — and beside it the session, the harness and
// the machine the board names (P3c). Each of the three is an identifier —
// [A-Za-z0-9._@:-], 1 to 100 characters — or the claim is refused
// (ErrBadClaimant); an empty one is absent on the task's node, and unknown
// in a view — never guessed. The `@` is the transport's own form of a
// harness, `clientInfo.name@version`: the planner's grammar left it out and
// refused the one example the plan gives (P3c's report, Defaults taken).
// It is a claim's input, never JSON: every field opts out of the shape rule.
type Claimant struct {
	Holder  string `json:"-"`
	Session string `json:"-"`
	Harness string `json:"-"`
	Machine string `json:"-"`
}

// ErrBadClaimant refuses an identifier of a claim outside its grammar.
var ErrBadClaimant = errors.New("capsa: a lease identifier is not [A-Za-z0-9._@:-]{1,100}")

// identGrammar is the grammar of the lease's three identifiers: they are
// shown in listings, so they are identifiers, never content (rule 1).
var identGrammar = regexp.MustCompile(`^[A-Za-z0-9._@:-]{1,100}$`)

// ValidLeaseIdent says whether s may be one of the three: empty (absent) or
// inside the grammar. The transports and the service sieve a source's value
// with it before it reaches a claim.
func ValidLeaseIdent(s string) bool { return s == "" || identGrammar.MatchString(s) }

// validate refuses an identifier outside the grammar. An empty one is valid:
// it is absent, not wrong.
func (c Claimant) validate() error {
	for _, id := range []struct{ name, value string }{{"session", c.Session}, {"harness", c.Harness}, {"machine", c.Machine}} {
		if id.value != "" && !identGrammar.MatchString(id.value) {
			return fmt.Errorf("%w: %s", ErrBadClaimant, id.name)
		}
	}
	return nil
}

// props are the lease's properties as the claim sets them: the four, and
// each identifier that is not empty. absent names the ones that are — a
// claim over a lease that ran out leaves nothing of the holder before.
func (c Claimant) props(w *writeBatch, tokenID string, lease time.Duration) (props helix.Props, absent []string) {
	props = helix.Props{
		helix.Prop(leaseToken, w.Str("token", tokenID)),
		helix.Prop(leaseHolder, w.Str("holder", c.Holder)),
		helix.Prop(leaseClaimedAt, now()),
		helix.Prop(leaseUntil, until(w, lease)),
	}
	for i, value := range []string{c.Session, c.Harness, c.Machine} {
		if value == "" {
			absent = append(absent, leaseIdentity[i])
			continue
		}
		props = append(props, helix.Prop(leaseIdentity[i], w.Str("ident_"+leaseIdentity[i], value)))
	}
	return props, absent
}

// until is `lease_until` after a lease's length from the request's clock:
// an i64 parameter, added by the server (it makes an f64; a comparison or a
// read takes it as the number it is).
func until(w *writeBatch, lease time.Duration) helix.Expr {
	return now().Add(w.I64("ms", lease.Milliseconds()).Expr())
}

// claimable is the lane of a claim: a Task in a status a claim makes sense
// for, and free. "stable" is the parser's value for an absent status — such
// a task is open too — and an in_progress task with no live lease is one
// whose holder died or ran out of time (lease.go: leaseFree).
func claimable() helix.Predicate {
	return helix.PredAnd(
		helix.PredEq(propType, okf.TaskType),
		helix.PredIsIn(propStatus, []string{okf.TaskOpen, okf.StatusStable, okf.TaskInProgress}),
		leaseFree(),
	)
}

// taskNode is the task's own node, by its id — a point read. A negative id
// is no node: an empty id list, so every lane over it stays empty.
func taskNode(conceptID int64) *helix.Traversal {
	if conceptID < 0 {
		return helix.G().N(helix.NodeIDs())
	}
	return helix.G().N(helix.NodeID(uint64(conceptID)))
}

// leaseOf is the lease a row of leaseProps carries. live is the caller's to
// say: it read the row under a predicate that decided it (leaseLive).
func leaseOf(row *Row, live bool) (ClaimedTaskRow, error) {
	got := ClaimedTaskRow{
		ConceptID:  row.ID(),
		TokenID:    row.Str(leaseToken),
		Holder:     row.Str(leaseHolder),
		Session:    row.Str(leaseSession),
		Harness:    row.Str(leaseHarness),
		Machine:    row.Str(leaseMachine),
		ClaimedAt:  row.Time(leaseClaimedAt),
		LeaseUntil: row.Time(leaseUntil),
		Live:       live,
		Path:       row.Str(propPath),
		Version:    row.Int(propVersion),
	}
	return got, row.Err()
}

// leaseAnswer reads the answer of a lease write: the request read the lease
// back in its own transaction (`got`), so found says the lane wrote. A lane
// that was refused answers nothing, and nothing was written.
func leaseAnswer(ans *Answer, op string) (ClaimedTaskRow, bool, error) {
	row, found, err := ans.Row("got")
	if err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("%s: the lease did not come back: %w", op, err)
	}
	if !found {
		return ClaimedTaskRow{}, false, nil
	}
	got, err := leaseOf(row, true)
	if err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", op, err)
	}
	return got, true, nil
}

// ClaimTask gives the lease of the task to the token for lease when nobody
// holds it: no lease, or one that has run out — on the server's clock. One
// request decides it: the lane takes the task only if it is a Task in an
// open status (open, stable, in_progress) and free, sets the four properties
// together, and reads them back. Concurrent callers have exactly one winner;
// the others answer claimed=false, and nothing was written for them. An
// unknown id, or a concept that is not a task, is claimed=false too. The
// dependencies are not checked here: that is the caller's read before. The
// claim is awaited like any request unless an option says otherwise: a caller
// that follows it with an awaited write — the status in_progress of a claim,
// or the release of one undone — sends it Unawaited, and that write makes the
// lease durable with it (repo.go, Unawaited).
func (r *Repo) ClaimTask(ctx context.Context, conceptID int64, tokenID, holder string, lease time.Duration, opts ...SendOption) (TaskLease, bool, error) {
	got, ok, err := r.ClaimTaskRowBy(ctx, conceptID, tokenID, Claimant{Holder: holder}, lease, opts...)
	return got.TaskLease, ok, err
}

// ClaimTaskRow is ClaimTask with what a holder needs beside the lease: the
// task's path and version, and the head of its journal (ClaimedTaskRow.Notes)
// — all read by the claim's own request, so a claim sends no request more
// for them.
func (r *Repo) ClaimTaskRow(ctx context.Context, conceptID int64, tokenID, holder string, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	return r.ClaimTaskRowBy(ctx, conceptID, tokenID, Claimant{Holder: holder}, lease, opts...)
}

// ClaimTaskRowBy is ClaimTaskRow with the claimant whole: the holder and the
// session, the harness and the machine, set in the claim's own lane beside the
// four properties — one request, as before. An identifier outside its
// grammar is refused before anything is sent (ErrBadClaimant). The claim is
// sent with opts, as ClaimTask says.
func (r *Repo) ClaimTaskRowBy(ctx context.Context, conceptID int64, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	return r.claim(ctx, conceptID, tokenID, who, lease, opts...)
}

// claimNotes is how many of the newest notes a claim reads back: what
// task_claim shows is cut by the tool's byte budget, not here.
const claimNotes = 10

// claimRetry is how a claim is sent again while the server answers a
// transaction conflict — which committed nothing: within a budget of time,
// never a count of sends (journal 037). A claim is expected to take one
// flush of the write-ahead log, about 100 ms; under 32 clients writing at
// once the engine answered a conflict to each of thirty-two sends of one
// claim, each send about half a second, and the claim came back an error
// after 15–18 s while nothing contested the task (measured 2026-12-05, the
// report of step P3h): the conflicts lasted as long as the other clients'
// writes were in flight, and a count says nothing of that. The sends go on
// while the context allows and 30 s has not run out since the first send —
// three hundred flushes, longer than the 22 s in which every failure of
// that load began — with a pause that doubles from 1 ms to 250 ms: at most
// 128 sends in all, when the engine answers at once (helixdb.Pause). The
// repository's field of the same name holds it: a test shortens it there.
var claimRetry = helixdb.RetryPolicy{Base: time.Millisecond, Max: 250 * time.Millisecond, Budget: 30 * time.Second}

// claim is ClaimTaskRow: the task's path and version, as the claim's own
// request read them, and the journal's head — the newest notes behind the
// task it just took, read in the same request as the lease's read-back.
func (r *Repo) claim(ctx context.Context, conceptID int64, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	if err := who.validate(); err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("claim task: %w", err)
	}
	w := newWrite("claim_task")
	w.Bind("t", taskNode(conceptID))
	w.When("free", "t", Of("t", claimable()))
	props, absent := who.props(w, tokenID, lease)
	w.Set("s", "free", "free", props, absent...)
	w.When("got", "free", helix.G().N(helix.NodeVar("free")).ValueMap(leaseProps...))
	// The journal's head rides the read-back (task_notes.go): under the lane,
	// so a claim that lost answers nothing of it, and in this request, so
	// a claim sends no request more for it. One bound, as a page's.
	w.When("notes", "free", headOf("free", claimNotes).ValueMap(noteProps...))
	// Sent again within the claim's own budget (claimRetry), its jitter
	// derived from the token's id.
	ans, err := r.Send(ctx, w, append(slices.Clone(opts), RetryWithin(r.claimRetry, tokenID))...)
	if err != nil {
		if ce, ok := errors.AsType[*ConflictError](err); ok {
			return ClaimedTaskRow{}, false, r.notClaimed(ctx, conceptID, ce)
		}
		return ClaimedTaskRow{}, false, fmt.Errorf("claim task: %w", err)
	}
	got, ok, err := leaseAnswer(ans, "claim task")
	if err != nil || !ok {
		return ClaimedTaskRow{}, false, err
	}
	if got.Notes, err = ans.Notes("notes"); err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("claim task: the journal's head: %w", err)
	}
	return got, true, nil
}

// notClaimed words the error of a claim the engine kept answering a
// conflict to: how many sends, for how long, and which task — its path,
// read by its id for the text alone; when that read fails, its id. An
// identifier, never content (rule 1). ce is returned.
func (r *Repo) notClaimed(ctx context.Context, conceptID int64, ce *ConflictError) error {
	ce.Object = fmt.Sprintf("the claim of task %d", conceptID)
	if row, found, err := r.OneByID(ctx, conceptID, propPath); err == nil && found {
		ce.Object = "the claim of `" + row.Str("path") + "`"
	}
	return ce
}

// RenewTaskLease extends a live lease held by the token to now + lease. A
// lease that ran out is not extended — its holder claims again like anyone
// else, which is what keeps a renewal from racing a fresh claim — and
// another token's lease is never touched. Returns false when nothing was
// renewed. No version is written: a renewal is not a transition.
func (r *Repo) RenewTaskLease(ctx context.Context, conceptID int64, tokenID string, lease time.Duration) (TaskLease, bool, error) {
	w := newWrite("renew_task_lease")
	w.Bind("t", taskNode(conceptID))
	w.When("mine", "t", Of("t", leaseHeldBy(w.Str("token", tokenID))))
	w.Set("s", "mine", "mine", helix.Props{helix.Prop(leaseUntil, until(w, lease))})
	w.When("got", "mine", helix.G().N(helix.NodeVar("mine")).ValueMap(leaseProps...))
	ans, err := r.Send(ctx, w)
	if err != nil {
		return TaskLease{}, false, fmt.Errorf("renew task lease: %w", err)
	}
	got, ok, err := leaseAnswer(ans, "renew task lease")
	if err != nil || !ok {
		return TaskLease{}, false, err
	}
	return got.TaskLease, true, nil
}

// ReleaseTaskLease removes the lease of the task when it is the token's —
// a ran-out one too, since it still names its holder. Returns false when the
// task had no lease of that token: released already, or taken by another.
func (r *Repo) ReleaseTaskLease(ctx context.Context, conceptID int64, tokenID string) (bool, error) {
	w := newWrite("release_task_lease")
	w.Bind("t", taskNode(conceptID))
	w.When("mine", "t", Of("t", helix.PredEq(leaseToken, w.Str("token", tokenID))))
	// An absent property is a removed one, never a null (doc.go).
	w.Set("s", "mine", "mine", nil, append([]string{leaseToken, leaseHolder, leaseClaimedAt, leaseUntil}, leaseIdentity...)...)
	ans, err := r.Send(ctx, w)
	if err != nil {
		return false, fmt.Errorf("release task lease: %w", err)
	}
	return ans.Has("mine"), nil
}
