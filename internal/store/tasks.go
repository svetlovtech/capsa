package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// Tasks: the lease on the task's own node, and what the store does around
// it — the claim, the renewal, the release, the queue and the janitor. A
// task is a concept of type Task (okf); its status and its dependencies are
// in the concept and in the bundle's links. This file writes a lease and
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
var leaseProps = []string{"$id", "path", "version", leaseToken, leaseHolder, leaseClaimedAt, leaseUntil, leaseSession, leaseHarness, leaseMachine}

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
		helix.PredEq("type", okf.TaskType),
		helix.PredIsIn("status", []string{okf.TaskOpen, okf.StatusStable, okf.TaskInProgress}),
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
		Path:       row.Str("path"),
		Version:    row.Int("version"),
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
	if row, found, err := r.OneByID(ctx, conceptID, "path"); err == nil && found {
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

// leaseRead is what one request read of leases answers: the rows that carry
// one, and the rows of those live — both on the server's clock, in one
// snapshot, so a lease is never "all" in one read and gone in the other.
type leaseRead struct {
	all  []Row
	live []Row
}

// readLeases sends a read of two entries: `all` is the nodes of the
// traversal that hold a lease, `live` those whose lease has not run out —
// the same properties asked of each. nodes is given the predicate.
func (r *Repo) readLeases(ctx context.Context, nodes func(pred helix.Predicate) *helix.Traversal, op string) (leaseRead, error) {
	q := helix.ReadQuery("task_leases")
	q.VarAs("all", nodes(hasLease()).ValueMap(leaseProps...))
	q.VarAs("live", nodes(leaseLive()).ValueMap(leaseProps...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("all", "live"), &out); err != nil {
		return leaseRead{}, opErr(op, err)
	}
	all, err := Rows(out["all"])
	if err != nil {
		return leaseRead{}, fmt.Errorf("%s: %w", op, err)
	}
	live, err := Rows(out["live"])
	if err != nil {
		return leaseRead{}, fmt.Errorf("%s: the live leases: %w", op, err)
	}
	return leaseRead{all: all, live: live}, nil
}

// leases assembles the leases of a read: each row of all, with Live from the
// live rows — in the order of all.
func (l leaseRead) leases() ([]TaskLease, error) {
	isLive := map[int64]bool{}
	for i := range l.live {
		if err := l.live[i].Err(); err != nil {
			return nil, err
		}
		isLive[l.live[i].ID()] = true
	}
	out := make([]TaskLease, len(l.all))
	for i := range l.all {
		got, err := leaseOf(&l.all[i], isLive[l.all[i].ID()])
		if err != nil {
			return nil, err
		}
		out[i] = got.TaskLease
	}
	return out, nil
}

// GetTaskLease returns the lease of the task, false when it has none. A
// lease that ran out is returned too, with Live false: it names its holder
// until a takeover or the janitor clears it. Live is the server's judgement,
// read in the same request as the lease.
func (r *Repo) GetTaskLease(ctx context.Context, conceptID int64) (TaskLease, bool, error) {
	read, err := r.readLeases(ctx, func(pred helix.Predicate) *helix.Traversal {
		return taskNode(conceptID).Where(pred)
	}, "get task lease")
	if err != nil || len(read.all) == 0 {
		return TaskLease{}, false, err
	}
	leases, err := read.leases()
	if err != nil || len(leases) == 0 {
		return TaskLease{}, false, fmt.Errorf("get task lease: %w", err)
	}
	return leases[0], true, nil
}

// ListTaskLeases returns every lease of a bundle's tasks, live or not, in
// the order of the tasks' ids — with Live on the server's clock.
func (r *Repo) ListTaskLeases(ctx context.Context, bundleID string) ([]TaskLease, error) {
	read, err := r.readLeases(ctx, func(pred helix.Predicate) *helix.Traversal {
		return All(helixdb.LabelConcept, helix.SourceAnd(
			helix.SourceEq("bundle_id", bundleID), helix.SourceEq("type", okf.TaskType), pred,
		)).OrderBy("$id", helix.OrderAsc)
	}, "list task leases")
	if err != nil {
		return nil, err
	}
	leases, err := read.leases()
	if err != nil {
		return nil, fmt.Errorf("list task leases: %w", err)
	}
	return leases, nil
}

// heldPage is how many held tasks one page of the listing reads.
const heldPage = 100

// ListHeldTasks returns the tasks of the bundle a live lease sits on, in
// path order, with their stored file: what an import reads to leave the
// task alone — its graph is rebuilt from the stored file, not from the
// directory's. A lease that ran out is not listed: the task is free. This
// is a read for the caller's next steps; whether a write lands is decided
// in the write's own request. An unknown bundle is an empty list.
func (r *Repo) ListHeldTasks(ctx context.Context, bundleID string) ([]HeldTask, error) {
	const op = "list held tasks"
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	// The listing of a bundle is a keyset on its prefixed key: one bound, the
	// page cut where the bundle's keys end (doc.go).
	prefix := slug + "/"
	after := prefix
	var out []HeldTask
	for {
		// The equalities are literals here: Page.Eq names every parameter the
		// same, and two of them in one page are refused (page.go, to fix).
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).After("key", after).
			Where(helix.SourceAnd(helix.SourceEq("bundle_id", bundleID), helix.SourceEq("type", okf.TaskType), leaseLive())).
			Asc("key").Limit(heldPage).Props("$id", "key", "path", "content"))
		if err != nil {
			return nil, opErr(op, err)
		}
		for i := range rows {
			if !strings.HasPrefix(rows[i].Str("key"), prefix) {
				return out, rows[i].Err()
			}
			out = append(out, HeldTask{ID: rows[i].ID(), Path: rows[i].Str("path"), Content: rows[i].Str("content")})
			if err := rows[i].Err(); err != nil {
				return nil, fmt.Errorf("%s: %w", op, err)
			}
			after = rows[i].Str("key")
		}
		if len(rows) < heldPage {
			return out, nil
		}
	}
}

// candidatePage is how many open tasks one page of the queue reads.
const candidatePage = 50

// queueStatuses are the statuses the queue hands out: open, and "stable" —
// a task without a status, which the parser reads as stable, is open.
var queueStatuses = []string{okf.TaskOpen, okf.StatusStable}

// taskRank is the property of a Task's place in the board's order — an i64
// under a range index — and the queue's sort key (P3g; journal 027).
const taskRank = "rank"

// taskRankProps is what a concept write sets as a Task's rank (P3g): the
// file's x-capsa-rank when it names an integer, and — at the creation of a
// task whose file names none — the request's clock, the instant of
// `created_at`: where nobody ordered anything, the board is in creation
// order, the oldest ready first. An update whose file names no rank keeps
// the stored one: the order of the board is not a content write's to drop.
// A concept of another type gets nothing.
func taskRankProps(c *Concept, w *writeBatch, creating bool) helix.Props {
	switch {
	case c.Type != okf.TaskType:
		return nil
	case creating && c.Rank != nil:
		// A name a lane: both lanes are built in one request when no
		// expected version is given, and a parameter declared twice is
		// refused whole ("rank: helix: duplicate parameter").
		return helix.Props{helix.Prop(taskRank, w.I64("rank", *c.Rank))}
	case c.Rank != nil:
		return helix.Props{helix.Prop(taskRank, w.I64("rank_u", *c.Rank))}
	case creating:
		return helix.Props{helix.Prop(taskRank, now())}
	}
	return nil
}

// ClaimNextReadyTask claims the first ready task of the bundle in the
// board's order — the lowest rank first (P3g; journal 027: the board's order
// is the agents' queue): open, every dependency done, no live lease. prefix
// limits the candidates to a path prefix ("" is the whole bundle); an
// unknown bundle is nothing ready.
//
// There is no skip-locked here: the queue is a page of candidates and then
// the guarded claims (journal 029). The candidates are the bundle's open
// tasks under the prefix — a native page in the rank index's order — and
// "ready" is judged in Go from the depends_on edges; each candidate in
// order goes through the claim's own request. A claim that lost a race (the
// lane empty) moves to the next candidate. A full page is followed by the
// next one, which reads `rank >= ` its last row's rank — an inclusive bound,
// so a tie on the boundary comes back and is not skipped: the rows shown
// already are dropped here, and inside a page a tie is in path order. Two
// workers pulling at once get two different tasks, never the same one; and
// no two ever hold one task, whoever lost the race. What this is not is one
// statement: a dependency reopened between the page and the claim is not
// seen, and a caller that must be exact checks again after the claim. And a
// page cannot tell apart more tasks than it holds at one rank: when a whole
// page at one rank was shown already, the next page starts past that rank —
// the tasks behind such a page wait for ranks of their own (a reorder). The
// bundle's slug is looked up for the id: a caller that has the bundle calls
// ClaimNextReadyTaskIn.
func (r *Repo) ClaimNextReadyTask(ctx context.Context, bundleID, prefix, tokenID, holder string, lease time.Duration) (ClaimedTaskRow, bool, error) {
	return r.ClaimNextReadyTaskBy(ctx, bundleID, prefix, tokenID, Claimant{Holder: holder}, lease)
}

// ClaimNextReadyTaskBy is ClaimNextReadyTask with the claimant whole, as
// ClaimTaskRowBy is ClaimTaskRow. The claim of the task it takes is sent
// with opts, as ClaimNextReadyTaskIn says.
func (r *Repo) ClaimNextReadyTaskBy(ctx context.Context, bundleID, prefix, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	const op = "claim next task"
	if err := who.validate(); err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", op, err)
	}
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return ClaimedTaskRow{}, false, nil
	}
	if err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", op, err)
	}
	return r.ClaimNextReadyTaskIn(ctx, &Bundle{ID: bundleID, Slug: slug}, prefix, tokenID, who, lease, opts...)
}

// ClaimNextReadyTaskIn is ClaimNextReadyTask for a caller that has the
// bundle — its id and its slug — so no request looks the one up for the
// other. The claim of the task it takes is sent with opts: the service's
// claim is a sequence (doc.go) whose awaited write is the status in_progress
// that follows, so it hands Unawaited; without an option the claim is
// awaited like any request.
func (r *Repo) ClaimNextReadyTaskIn(ctx context.Context, b *Bundle, prefix, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error) {
	const op = "claim next task"
	bundleID, slug := b.ID, b.Slug
	// The page: the bundle's open tasks whose key starts with the prefix —
	// the filters beside the range, as every listing's are — in the rank
	// index's order. The first page has no bound (the lowest rank first);
	// a resume reads from the last row's rank.
	keyPrefix := slug + "/" + prefix
	shown := map[int64]bool{}
	var after int64
	first := true
	for {
		page := NewPage(helixdb.LabelConcept).Where(helix.SourceAnd(
			helix.SourceEq("bundle_id", bundleID),
			helix.SourceEq("type", okf.TaskType),
			helix.SourceIsIn("status", queueStatuses),
			helix.SourceStartsWith("key", keyPrefix),
		)).Asc(taskRank).Limit(candidatePage).Props("$id", "key", taskRank)
		if first {
			first = false
		} else {
			page = page.From(taskRank, after)
		}
		rows, err := r.Rows(ctx, page)
		if err != nil {
			return ClaimedTaskRow{}, false, opErr(op, err)
		}
		type candidate struct {
			id   int64
			key  string
			rank int64
		}
		var candidates []candidate
		for i := range rows {
			if err := rows[i].Err(); err != nil {
				return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", op, err)
			}
			if shown[rows[i].ID()] {
				continue // the inclusive bound brought back a tie that was shown
			}
			shown[rows[i].ID()] = true
			candidates = append(candidates, candidate{id: rows[i].ID(), key: rows[i].Str("key"), rank: rows[i].Int64(taskRank)})
		}
		// The engine's order inside a tie is not promised: a page makes it
		// one — by rank, then by path.
		slices.SortFunc(candidates, func(a, b candidate) int {
			if c := cmp.Compare(a.rank, b.rank); c != 0 {
				return c
			}
			return strings.Compare(a.key, b.key)
		})
		if len(candidates) > 0 {
			ids := make([]int64, len(candidates))
			for i, c := range candidates {
				ids[i] = c.id
			}
			deps, err := r.ListDependsOn(ctx, ids)
			if err != nil {
				return ClaimedTaskRow{}, false, fmt.Errorf("%s: %w", op, err)
			}
			blocked := map[string]bool{}
			for _, d := range deps {
				if d.DstStatus != okf.TaskDone {
					blocked[d.SrcPath] = true
				}
			}
			for _, c := range candidates {
				if blocked[strings.TrimPrefix(c.key, slug+"/")] {
					continue // it waits for a dependency that is not done
				}
				got, ok, err := r.claim(ctx, c.id, tokenID, who, lease, opts...)
				if err != nil || ok {
					return got, ok, err // taken — or a conflict that outlived the retry, an error and never "nothing ready"
				}
			}
		}
		// A short page: the listing is done.
		if len(rows) < candidatePage {
			return ClaimedTaskRow{}, false, nil
		}
		after = rows[len(rows)-1].Int64(taskRank)
		if len(candidates) == 0 {
			after++ // a whole page at one rank, every row of it shown: on past it
		}
	}
}

// rankFillPage is how many tasks without a rank one page of the fill reads.
const rankFillPage = 100

// FillTaskRanks gives every task of the installation that has no rank its
// `created_at`, in milliseconds (P3g) — the tasks written before the rank
// existed, for the concept write gives a new task its own — so the board is
// in creation order where nobody arranged it. By pages, in key order, as
// the relink pass goes; each write is guarded by "no rank yet", so a rank
// set meanwhile — a file's, a reorder's — is never overwritten, and a
// second pass finds nothing. A sequence of requests (doc.go): all but the
// last unawaited. A task without `created_at` is left as it is. No audit
// row: as the relink pass, this writes no content and no transition — it
// gives the board the order it already had. Returns how many were written.
func (r *Repo) FillTaskRanks(ctx context.Context) (filled int, err error) {
	const op = "fill task ranks"
	after := ""
	for {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("type", okf.TaskType).
			After("key", after).Asc("key").Limit(rankFillPage).
			Where(helix.SourceNot(helix.PredHasKey(taskRank))).
			Props("$id", "key", "created_at"))
		if err != nil {
			return filled, opErr(op, err)
		}
		type todo struct {
			id int64
			at time.Time
		}
		var todos []todo
		for i := range rows {
			if err := rows[i].Err(); err != nil {
				return filled, fmt.Errorf("%s: %w", op, err)
			}
			if rows[i].Has("created_at") {
				todos = append(todos, todo{id: rows[i].ID(), at: rows[i].Time("created_at")})
			}
		}
		last := len(rows) < rankFillPage
		for i, td := range todos {
			var opts []SendOption
			if !last || i < len(todos)-1 {
				opts = append(opts, Unawaited())
			}
			w := newWrite("fill_task_rank")
			w.Bind("t", taskNode(td.id))
			w.When("s", "t", Of("t", helix.PredNot(helix.PredHasKey(taskRank))))
			w.Set("r", "s", "s", helix.Props{helix.Prop(taskRank, w.I64("rank", Millis(td.at)))})
			ans, err := r.Send(ctx, w, opts...)
			if err != nil {
				return filled, fmt.Errorf("%s: %w", op, err)
			}
			if ans.Has("s") {
				filled++
			}
		}
		if last {
			return filled, nil
		}
		after = rows[len(rows)-1].Str("key")
	}
}

// ActionTaskReorder is the audit action of a reorder: the board's order
// moved a task — identifiers and numbers only.
const ActionTaskReorder = "task.reorder"

// SetTaskRank is the reorder: a Task's place in the board's order is one
// guarded set of the property — no version, no content, no transition
// (P3g; journal 027). One request: the set, then its audit row — last,
// under the same lane, so a refused reorder writes no row. The lane is the
// task at that bundle and path, under journal 021's rule of a put
// (lease.go, exceptLeaseOf): the holder reorders freely, a lease of
// ANOTHER token — ran out or not — refuses the reorder with an error that
// is ErrLeaseHeld and names the holder and the end (LeaseHeldError).
// Anything else — an unknown id, a concept that is not a task, another
// bundle's or path's — is ErrNotFound. The row's detail carries the task's
// id and the rank, and what audit.Extra adds — a count, a path.
func (r *Repo) SetTaskRank(ctx context.Context, conceptID, rank int64, tokenID string, audit AuditRow, b *Bundle, path string) error {
	const op = "set task rank"
	if b == nil || path == "" {
		return fmt.Errorf("%w: the audit row names the bundle and the task's path", ErrInvalidTaskNote)
	}
	w := newWrite("set_task_rank")
	token := w.Str("token", tokenID)
	w.Bind("t", taskNode(conceptID))
	w.When("ok", "t", Of("t",
		helix.PredEq("type", okf.TaskType),
		helix.PredEq("bundle", w.Str("bundle", b.Slug)),
		helix.PredEq("path", w.Str("path", path)),
		exceptLeaseOf(token),
	))
	w.Set("s", "ok", "ok", helix.Props{helix.Prop(taskRank, w.I64("rank", rank))})
	// The lease that refused the lane, read in the same request, so the
	// refusal names the holder and the end.
	w.Bind("held", taskNode(conceptID).
		Where(helix.PredAnd(helix.PredEq("type", okf.TaskType), leaseOfAnother(token))).
		ValueMap(leaseHolder, leaseUntil))
	audit.Action = ActionTaskReorder
	detail := map[string]any{"task": conceptID, "rank": rank, "changed": true}
	maps.Copy(detail, audit.Extra)
	w.CounterIf("s", helixdb.AuditCounter)
	w.AuditIf("s", audit, b, path, detail)
	ans, err := r.Send(ctx, w)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if ans.Has("ok") {
		return nil
	}
	if held, ok, err := ans.Row("held"); err != nil {
		return fmt.Errorf("%s: the lease that refused it: %w", op, err)
	} else if ok {
		if err := held.Err(); err != nil {
			return fmt.Errorf("%s: the lease that refused it: %w", op, err)
		}
		return &LeaseHeldError{Holder: held.Str(leaseHolder), Until: held.Time(leaseUntil)}
	}
	return fmt.Errorf("%s: no task %d at that bundle and path, or it is the holder's: %w", op, conceptID, ErrNotFound)
}

// TaskRank is one task of a column with the rank it moves to: the id, the
// rank that was read and the one it takes.
type TaskRank struct {
	ID      int64
	Path    string
	Was     *int64 // the rank read; nil when the task had none
	Becomes int64
}

// RenumberTaskRanks gives each task of a column the rank it takes — the
// board's order kept, its numbers spread by 10 000 (P3g): bookkeeping, as
// the fill at the start is, and no audit row: no content, no transition. A
// sequence of requests (doc.go), all but the last unawaited, each guarded
// by the rank that was read — a reorder that landed meanwhile on a task is
// never overwritten, and a task that has no rank yet is written only while
// it has none. Returns how many were written.
func (r *Repo) RenumberTaskRanks(ctx context.Context, ranks []TaskRank) (written int, err error) {
	const op = "renumber task ranks"
	for i, tr := range ranks {
		var opts []SendOption
		if i < len(ranks)-1 {
			opts = append(opts, Unawaited())
		}
		w := newWrite("renumber_task_rank")
		w.Bind("t", taskNode(tr.ID))
		guard := helix.PredNot(helix.PredHasKey(taskRank))
		if tr.Was != nil {
			guard = helix.PredEq(taskRank, w.I64("was", *tr.Was))
		}
		w.When("s", "t", Of("t", helix.PredEq("type", okf.TaskType), guard))
		w.Set("r", "s", "s", helix.Props{helix.Prop(taskRank, w.I64("rank", tr.Becomes))})
		ans, err := r.Send(ctx, w, opts...)
		if err != nil {
			return written, fmt.Errorf("%s: %w", op, err)
		}
		if ans.Has("s") {
			written++
		}
	}
	return written, nil
}

// staleCandidate is one task the janitor read: in_progress with a lease that
// ran out (token named — the one to clear) or with none at all; and, for
// the hygiene, a task of another status with a lease that ran out.
type staleCandidate struct {
	id       int64
	path     string
	bundleID string
	slug     string
	holder   string
	token    string // the lease that is on it, "" for a task without one
}

// staleRead is the janitor's read, one snapshot: ran and none are the
// in_progress tasks — with a lease that ran out, and with none — up to
// limit each, lowest id first; hygiene the ran-out leases on tasks of
// another status.
type staleRead struct {
	ran, none, hygiene []staleCandidate
}

// staleTasks reads the janitor's candidates: through the equality indexes
// of `type` and `status`, the lease rule as a filter after them.
func (r *Repo) staleTasks(ctx context.Context, limit int) (staleRead, error) {
	const op = "expire task leases"
	q := helix.ReadQuery("stale_tasks")
	lim := q.ParamI64("limit", int64(max(limit, 0)))
	task := helix.SourceEq("type", okf.TaskType)
	live := helix.SourceEq("status", okf.TaskInProgress)
	q.VarAs("ran", All(helixdb.LabelConcept, helix.SourceAnd(task, live, leaseRanOut())).
		OrderBy("$id", helix.OrderAsc).Limit(lim).
		ValueMap("$id", "path", "bundle_id", "bundle", leaseHolder, leaseToken))
	q.VarAs("none", All(helixdb.LabelConcept, helix.SourceAnd(task, live, helix.SourceNot(helix.PredHasKey(leaseToken)))).
		OrderBy("$id", helix.OrderAsc).Limit(lim).
		ValueMap("$id", "path", "bundle_id", "bundle"))
	q.VarAs("hygiene", All(helixdb.LabelConcept, helix.SourceAnd(task,
		helix.SourceNeq("status", okf.TaskInProgress), leaseRanOut())).
		OrderBy("$id", helix.OrderAsc).Limit(lim).
		ValueMap("$id", leaseToken))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("ran", "none", "hygiene"), &out); err != nil {
		return staleRead{}, opErr(op, err)
	}
	var read staleRead
	var err error
	if read.ran, err = candidatesOf(out["ran"], true); err != nil {
		return staleRead{}, fmt.Errorf("%s: the ran-out leases: %w", op, err)
	}
	if read.none, err = candidatesOf(out["none"], false); err != nil {
		return staleRead{}, fmt.Errorf("%s: the tasks without a lease: %w", op, err)
	}
	if read.hygiene, err = candidatesOf(out["hygiene"], true); err != nil {
		return staleRead{}, fmt.Errorf("%s: the hygiene: %w", op, err)
	}
	return read, nil
}

// candidatesOf is one entry's rows as candidates; withLease says whether the
// row names a lease (holder and token).
func candidatesOf(raw json.RawMessage, withLease bool) ([]staleCandidate, error) {
	rows, err := Rows(raw)
	if err != nil {
		return nil, err
	}
	out := make([]staleCandidate, len(rows))
	for i := range rows {
		out[i] = staleCandidate{id: rows[i].ID(), path: rows[i].Str("path"),
			bundleID: rows[i].Str("bundle_id"), slug: rows[i].Str("bundle")}
		if withLease {
			out[i].holder, out[i].token = rows[i].Str(leaseHolder), rows[i].Str(leaseToken)
		}
		if err := rows[i].Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ExpireTaskLeases is the janitor's step: up to limit in_progress tasks of
// the installation whose lease ran out — their worker died — or that have no
// lease at all lose the lease and are returned for the status write, lowest
// id first. A lease that became live again between the read and the clear
// (another token claimed the task) is neither cleared nor returned: the
// clear is its own guarded request, and a task with a lease is returned only
// when that request wrote. A task without a lease has nothing to clear and
// is returned by every replica that reads it — the service's expected-version
// write lets one of them land. Ran-out leases on tasks that are not
// in_progress are cleared without being returned (up to limit a call).
func (r *Repo) ExpireTaskLeases(ctx context.Context, limit int) ([]StaleTask, error) {
	read, err := r.staleTasks(ctx, limit)
	if err != nil {
		return nil, err
	}
	// The lowest ids of the union: each list is cut to limit already.
	stale := append(slices.Clone(read.ran), read.none...)
	slices.SortFunc(stale, func(a, b staleCandidate) int { return cmp.Compare(a.id, b.id) })
	stale = stale[:min(len(stale), max(limit, 0))]
	out := make([]StaleTask, 0, len(stale))
	for _, c := range stale {
		if c.token != "" {
			cleared, err := r.clearLease(ctx, &c, okf.TaskInProgress)
			if err != nil {
				return nil, err
			}
			if !cleared {
				continue // claimed again, or written back, since the read
			}
		}
		out = append(out, StaleTask{ConceptID: c.id, BundleID: c.bundleID, Slug: c.slug, Path: c.path, Holder: c.holder})
	}
	for _, c := range read.hygiene {
		if _, err := r.clearLease(ctx, &c, ""); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// clearLease is the janitor's guarded write for one candidate: the task
// still holds the lease that was read, it has run out, and its status is
// the one named — in_progress for a stale task, any other for the hygiene
// (status "" says: not in_progress). The lease goes on the lane whole — the
// four properties and the holder's three; cleared says the lane wrote.
func (r *Repo) clearLease(ctx context.Context, c *staleCandidate, status string) (cleared bool, err error) {
	w := newWrite("clear_task_lease")
	w.Bind("t", taskNode(c.id))
	preds := []helix.Predicate{leaseRanOut(), helix.PredEq(leaseToken, w.Str("token", c.token))}
	if status == okf.TaskInProgress {
		preds = append(preds, helix.PredEq("status", status))
	} else {
		preds = append(preds, helix.PredNeq("status", okf.TaskInProgress))
	}
	w.When("stale", "t", Of("t", preds...))
	w.Set("s", "stale", "stale", nil, append([]string{leaseToken, leaseHolder, leaseClaimedAt, leaseUntil}, leaseIdentity...)...)
	ans, err := r.Send(ctx, w)
	if err != nil {
		return false, fmt.Errorf("expire task leases: %w", err)
	}
	return ans.Has("stale"), nil
}
