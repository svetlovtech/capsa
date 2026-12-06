package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Tasks: concepts of type Task with a lifecycle in the OKF status field
// (open → in_progress → done | failed | cancelled), dependencies in the
// x-capsa-depends-on extension key, and a lease that makes a claim atomic.
// Every write goes through PutConcept: one version per transition is the
// history. The lease itself is the store's (store.ClaimTask); this file is
// the transitions around it and the views over them.

// Task errors. The transports map them: ErrNoBundle and store.ErrNotFound to
// 404, ErrForbidden to 403, the invalid ones and ErrNotATask, ErrTaskNotReady
// to 400, the conflicts (claimed, not claimed, expired) to 409.
var (
	ErrNotATask       = errors.New("capsa: not a task")
	ErrTaskNotReady   = errors.New("capsa: task is not ready")
	ErrTaskClaimed    = errors.New("capsa: task is claimed by another holder")
	ErrTaskNotClaimed = errors.New("capsa: task is not claimed by this token")
	ErrLeaseExpired   = errors.New("capsa: task lease expired")
	ErrInvalidTask    = errors.New("capsa: invalid task request")
)

const (
	// DefaultTaskLease holds a task for this long when none is configured.
	DefaultTaskLease = 15 * time.Minute
	// JanitorActor is the audit actor of the lease janitor (§7: a process).
	JanitorActor = "process:lease-janitor"
	// taskJanitorBatch is how many stale tasks one janitor pass handles.
	taskJanitorBatch = 1000
	// maxHolder bounds the holder name: an identifier, stored unsealed.
	maxHolder = 100
	// Pages of ListTasks.
	defaultTaskPage = 50
	maxTaskPage     = 200

	tasksDir = "tasks"
)

// janitorToken is what the janitor writes through: a token of the whole
// installation, named for the audit log and the version rows.
var janitorToken = &store.Token{Name: JanitorActor, Scopes: []string{store.ScopeWrite}}

// TaskInput is a new task.
type TaskInput struct {
	// Path is the concept id; empty means tasks/<slug of the title>.
	Path string `json:"path"`
	// Title is required.
	Title string `json:"title"`
	// Description is the one-sentence summary.
	Description string `json:"description"`
	// DependsOn are the dependencies: concept ids of existing tasks of the
	// bundle (a leading slash and a ".md" suffix are accepted).
	DependsOn []string `json:"depends_on"`
	// Body is the work, as markdown.
	Body string `json:"body"`
}

// TaskFilter narrows ListTasks.
type TaskFilter struct {
	// Status is one of the task statuses. Empty asks for the open work —
	// what waits, ready or blocked — and "all" for every status: a closed
	// task is history, read when it is asked for.
	Status string `json:"status"`
	// Prefix is a path prefix.
	Prefix string `json:"prefix"`
	// Limit is the page size (0: 50, at most 200).
	Limit int `json:"limit"`
	// Cursor is the path the previous page ended at.
	Cursor string `json:"cursor"`
}

// Unknown is what a view says of an identifier no source named: never
// guessed, and never an empty cell on the board (P3c).
const Unknown = "unknown"

// Caller is what the transport knows of who is calling, for the lease a
// claim takes (P3c): a session, a harness and a machine. The transport puts
// it in the context with WithCaller — the three headers of a remote client,
// the environment a stdio server was given, the entry's own name
// (admin-api, cli) or what the call's parameter passed; the first that is
// not empty wins. An empty one is unknown on the node and in every view.
// It rides a context and is never JSON: every field opts out of the shape
// rule.
type Caller struct {
	Session string `json:"-"`
	Harness string `json:"-"`
	Machine string `json:"-"`
}

type callerKey struct{}

// WithCaller returns ctx carrying c: what the transport knows of its caller.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerOf is the caller the transport named; the zero value when none did.
func CallerOf(ctx context.Context) Caller {
	c, _ := ctx.Value(callerKey{}).(Caller)
	return c
}

// claimant is who takes a lease: the holder, and the three identifiers the
// transport named. A value outside the grammar is dropped here — unknown,
// never a refused claim — because the caller did not choose it: a
// parameter's own value is refused by the transport that read it (P3c's
// report, default 4).
func claimant(ctx context.Context, holder string) store.Claimant {
	c := CallerOf(ctx)
	who := store.Claimant{Holder: holder}
	for _, id := range []struct {
		dst   *string
		value string
	}{{&who.Session, c.Session}, {&who.Harness, c.Harness}, {&who.Machine, c.Machine}} {
		if store.ValidLeaseIdent(id.value) {
			*id.dst = id.value
		}
	}
	return who
}

// known is an identifier for a view: the word when no source named it.
func known(s string) string {
	if s == "" {
		return Unknown
	}
	return s
}

// LeaseView is the live lease of a task: who holds it — the holder's name,
// and the session, the harness and the machine when a source named them —
// and from when until when.
type LeaseView struct {
	Holder    string    `json:"holder"`
	Session   string    `json:"session"`
	Harness   string    `json:"harness"`
	Machine   string    `json:"machine"`
	ClaimedAt time.Time `json:"claimed_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// leaseView is the lease's view.
func leaseView(l *store.TaskLease) LeaseView {
	return LeaseView{Holder: l.Holder, Session: known(l.Session), Harness: known(l.Harness), Machine: known(l.Machine),
		ClaimedAt: l.ClaimedAt, ExpiresAt: l.LeaseUntil}
}

// withLease is d with one entry more: what an audit row says of a lease beside
// its identifiers — when it runs out, why it went.
func withLease(d map[string]any, key string, value any) map[string]any {
	d[key] = value
	return d
}

// leaseDetail is what the audit rows of a claim and a release carry of a
// lease: identifiers only (rule 1), the three when a source named them.
func leaseDetail(l *store.TaskLease) map[string]any {
	d := map[string]any{"holder": l.Holder}
	for _, id := range []struct{ name, value string }{{"session", l.Session}, {"harness", l.Harness}, {"machine", l.Machine}} {
		if id.value != "" {
			d[id.name] = id.value
		}
	}
	return d
}

// TaskView is one task of the listing.
type TaskView struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Version int    `json:"version"`
	// DependsOn are the dependencies' paths; BlockedBy the ones not done yet.
	DependsOn []string `json:"depends_on"`
	BlockedBy []string `json:"blocked_by"`
	// Ready is true of an open task with every dependency done and no live
	// lease: what ClaimNextTask hands out.
	Ready bool       `json:"ready"`
	Lease *LeaseView `json:"lease,omitempty"`
	// Notes is how many notes the task's journal carries — where the
	// workers before stopped. A count, never the notes: task_claim's answer
	// carries the newest, the admin API a page, and the board's card the
	// newest beside it (BoardCard.LastNote).
	Notes int `json:"notes"`
	// Rank is the task's place in the board's order — its `x-capsa-rank`:
	// the lowest ready one is task_claim next's. 0 before a rank was given.
	Rank int64 `json:"rank"`
}

// ReorderInput is a reorder of one task (P3g): the rank it takes, or the
// task of its column it goes before — exactly one of the two.
type ReorderInput struct {
	Rank   *int64
	Before *string
}

// ReorderResult is a reorder's answer: the rank the task has now, and how
// many tasks of its column were renumbered to make room — bookkeeping.
type ReorderResult struct {
	Rank       int64 `json:"rank"`
	Renumbered int   `json:"renumbered"`
}

// rankStep is the step of a renumbered column: 10 000 between neighbours.
const rankStep = 10_000

// ReorderTask moves a task in the board's order (P3g; journal 027): the
// board is the only hand that arranges the queue — agents honour it. A rank
// given is taken as it is. A task named in Before stands for a place: the
// moved task takes a rank between it and the task before it in the column —
// the tasks of the moved task's status in its bundle, in the board's order,
// ties in path order. When no integer is between the neighbours, or a task
// of the column has no rank, the column is renumbered by rankStep in its
// own order first, in the same call: bookkeeping — no row of the feed for a
// renumbered task, and the reorder's own row carries the count (ruling of
// 2026-12-05). The reorder is one guarded set of the property under journal
// 021's rule: the holder's token passes, another token's lease refuses it
// with ErrLeaseHeld. No version, no content.
func (s *Service) ReorderTask(ctx context.Context, tok *store.Token, slug, conceptPath string, in ReorderInput) (*ReorderResult, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	if (in.Rank == nil) == (in.Before == nil) {
		return nil, fmt.Errorf("%w: a reorder names a rank or a task to go before, exactly one of the two", ErrInvalidTask)
	}
	var (
		target     int64
		renumbered int
	)
	extra := map[string]any{}
	if in.Rank != nil {
		target = *in.Rank
	} else {
		before := NormalizePath(*in.Before)
		rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Statuses: []string{c.Status}})
		if err != nil {
			return nil, wrap("list the column", err)
		}
		col := taskColumn(rows)
		i := slices.IndexFunc(col, func(t store.TypedConcept) bool { return t.Path == before })
		if i < 0 {
			return nil, fmt.Errorf("%w: %s is not a task of the column %s belongs to", ErrInvalidTask, before, c.Path)
		}
		var prev *int64
		if i > 0 {
			prev = col[i-1].Rank
		}
		next := col[i].Rank
		extra["before"] = before
		switch {
		case prev == nil && next != nil:
			target = *next - rankStep
		case prev != nil && next != nil && *next-*prev > 1:
			target = *prev + (*next-*prev)/2
		default:
			// Neighbours with no integer between them, or a task without a
			// rank: the column is spread by rankStep in the order it has.
			moves := make([]store.TaskRank, len(col))
			for j := range col {
				moves[j] = store.TaskRank{ID: col[j].ID, Path: col[j].Path, Was: col[j].Rank, Becomes: int64(j+1) * rankStep}
			}
			if renumbered, err = s.repo.RenumberTaskRanks(ctx, moves); err != nil {
				return nil, wrap("renumber the column", err)
			}
			extra["renumbered"] = renumbered
			target = int64(i)*rankStep + rankStep/2
		}
	}
	err = s.repo.SetTaskRank(ctx, c.ID, target, tok.ID, store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Extra: extra}, b, c.Path)
	if err != nil {
		if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
			return nil, fmt.Errorf("%w: %s is held by %s until %s; the holder reorders freely, and the task is free once the lease runs out",
				store.ErrLeaseHeld, c.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
		}
		return nil, wrap("set task rank", err)
	}
	return &ReorderResult{Rank: target, Renumbered: renumbered}, nil
}

// taskColumn is a column of the board in its order: the tasks by rank, a
// tie in path order, and a task without a rank — a defect the next reorder
// or the fill at the start mends — last, in path order.
func taskColumn(rows []store.TypedConcept) []store.TypedConcept {
	col := slices.Clone(rows)
	slices.SortFunc(col, func(a, b store.TypedConcept) int {
		switch {
		case a.Rank == nil && b.Rank != nil:
			return 1
		case a.Rank != nil && b.Rank == nil:
			return -1
		case a.Rank != nil && b.Rank != nil && *a.Rank != *b.Rank:
			if *a.Rank < *b.Rank {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return col
}

// ClaimedTask is a task together with the lease that holds it. The view is
// the concept, content included: that is the work. Renew it before the lease
// runs out; close or release it after.
type ClaimedTask struct {
	*ConceptView
	Holder  string `json:"holder"`
	Session string `json:"session"`
	Harness string `json:"harness"`
	Machine string `json:"machine"`
	// ClaimedAt is when the lease was taken; LeaseExpiresAt when it runs out.
	ClaimedAt      time.Time `json:"claimed_at"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	// Notes is the head of the task's journal as the claim's own request
	// read it back: the newest notes, newest first — where the holders
	// before stopped. Absent when the task has none or when no claim read
	// it (a renewal): an answer with no notes is the answer of before.
	Notes []store.TaskNote `json:"notes,omitempty"`
}

func (s *Service) lease() time.Duration {
	if s.cfg.TaskLease > 0 {
		return s.cfg.TaskLease
	}
	return DefaultTaskLease
}

// bundleForTaskWrite resolves the bundle of a task write without creating
// it, and checks the token against it: a token without the write scope is
// refused before anything is read (mayWrite), a foreign bundle is
// ErrForbidden.
func (s *Service) bundleForTaskWrite(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	return b, allowed(tok, b)
}

// task returns the concept at path, which must be a Task. The bundle is the
// caller's: the concept is read by its key, alone.
func (s *Service) task(ctx context.Context, b *store.Bundle, conceptPath string) (*store.Concept, error) {
	c, err := s.repo.GetConceptOf(ctx, b, NormalizePath(conceptPath))
	if err != nil {
		return nil, wrap("get task", err)
	}
	if c.Type != okf.TaskType {
		return nil, fmt.Errorf("%w: %s", ErrNotATask, c.Path)
	}
	return c, nil
}

// TaskCreate stores a new task: type Task, status open, its dependencies in
// x-capsa-depends-on. The bundle is created on first use, like any write.
// opts are the write's: DerivedFrom cites the episodes the task comes from,
// as on any write.
func (s *Service) TaskCreate(ctx context.Context, tok *store.Token, slug string, in TaskInput, opts ...WriteOption) (*ConceptView, error) { //nolint:gocritic // a request value of 88 bytes; nil is not a state
	// The scope first: a refused task leaves no bundle and no version.
	if err := mayWrite(tok); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, fmt.Errorf("%w: a task needs a title", ErrInvalidTask)
	}
	p := strings.TrimSpace(in.Path)
	if p == "" {
		p = tasksDir + "/" + titleSlug(title)
	}
	if err := ValidatePath(p); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTask, err)
	}
	p = NormalizePath(p)
	// The form of a dependency is checked before anything is resolved: a bad
	// value is a bad request whatever the bundle. Then an existing task is
	// needed, so an existing bundle: the check runs before the bundle would
	// be created, and a refused task leaves no empty bundle behind.
	deps, err := normalizeDependencies(p, in.DependsOn)
	if err != nil {
		return nil, err
	}
	b, err := s.bundle(ctx, slug)
	if errors.Is(err, ErrNoBundle) && len(deps) == 0 {
		b, err = s.bundleForWrite(ctx, tok, slug)
	}
	if err != nil {
		return nil, err
	}
	if err := allowed(tok, b); err != nil {
		return nil, err
	}
	if err := s.dependenciesExist(ctx, b.ID, deps); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetConceptOf(ctx, b, p); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrExists, p)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, wrap("create task", err)
	}
	// The write's own audit row is the transition's: one row, in the write's
	// transaction (as for every task transition). The bundle is resolved
	// and the path was just read as free: the write is told both, and asks
	// neither again — its own condition (MustNotExist) still refuses a path
	// another request made meanwhile.
	v, _, err := s.PutConcept(ctx, tok, slug, p, taskFile(title, in.Description, deps, in.Body),
		append([]WriteOption{auditAs("task.create", map[string]any{"depends_on": deps}), inBundle(b), justRead(nil)}, opts...)...)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// normalizeDependencies turns the dependency values into concept ids and
// refuses a value that is not one, or the task itself: a dependency nothing
// can ever satisfy would block the task forever. Repeats are dropped.
func normalizeDependencies(self string, deps []string) ([]string, error) {
	out := []string{}
	for _, d := range deps {
		id, ok := okf.NormalizeDependency(d)
		switch {
		case !ok:
			return nil, fmt.Errorf("%w: dependency %q is not a concept id", ErrInvalidTask, d)
		case id == self:
			return nil, fmt.Errorf("%w: dependency %s is the task itself", store.ErrNotFound, id)
		case slices.Contains(out, id):
			continue
		}
		out = append(out, id)
	}
	return out, nil
}

// dependenciesExist refuses a dependency that is not an existing task of the
// bundle.
func (s *Service) dependenciesExist(ctx context.Context, bundleID string, deps []string) error {
	for _, id := range deps {
		c, err := s.repo.GetConcept(ctx, bundleID, id)
		switch {
		case errors.Is(err, store.ErrNotFound), err == nil && c.Type != okf.TaskType:
			return fmt.Errorf("%w: dependency %s is not a task of the bundle", store.ErrNotFound, id)
		case err != nil:
			return wrap("check dependency", err)
		}
	}
	return nil
}

// ClaimTask takes the lease of a task for the token: the task must be open
// (or in_progress with a lease that ran out: its holder is gone) and every
// dependency done. The lease is taken atomically, then the status in_progress
// is written as a new version. The holder is the token's name unless given.
func (s *Service) ClaimTask(ctx context.Context, tok *store.Token, slug, conceptPath, holder string) (*ClaimedTask, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, wrap("claim task", err)
	}
	var held *store.TaskLease
	if has {
		held = &lease
	}
	if err := claimable(c, held); err != nil {
		return nil, err
	}
	if err := s.checkReady(ctx, c); err != nil {
		return nil, err
	}
	holder, err = taskHolder(holder, tok.Name)
	if err != nil {
		return nil, err
	}
	// The lease is the first request of a sequence whose awaited write is the
	// status in_progress (claimed), or the release of a claim undone: sent
	// Unawaited, the lease is durable with that write, and the claim waits
	// one flush of the write-ahead log where it waited two. The row — the
	// journal's head — rides the claim's own request (P3b), as the claimant's
	// three do (P3c).
	got, ok, err := s.repo.ClaimTaskRowBy(ctx, c.ID, tok.ID, claimant(ctx, holder), s.lease(), store.Unawaited())
	if err != nil {
		return nil, wrap("claim task", err)
	}
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrTaskClaimed, c.Path)
	}
	return s.claimed(ctx, tok, b, &got, c.Version)
}

// ClaimNextTask is the work queue: it claims one ready task of the bundle,
// the first in path order under the prefix ("" is the whole bundle), where
// ready is open with every dependency done and no live lease. Two workers
// calling it at once get two different tasks. nil (and no error) when
// nothing is ready.
func (s *Service) ClaimNextTask(ctx context.Context, tok *store.Token, slug, prefix, holder string) (*ClaimedTask, error) {
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		if err := ValidatePath(prefix); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidTask, err)
		}
		prefix = NormalizePath(prefix)
	}
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	holder, err = taskHolder(holder, tok.Name)
	if err != nil {
		return nil, err
	}
	got, ok, err := s.repo.ClaimNextReadyTaskIn(ctx, b, prefix, tok.ID, claimant(ctx, holder), s.lease(), store.Unawaited())
	if err != nil {
		return nil, wrap("claim next task", err)
	}
	if !ok {
		return nil, nil
	}
	return s.claimed(ctx, tok, b, &got, got.Version)
}

// claimable reports whether the task can be claimed: open, or in_progress
// with no live lease (its holder died or ran out of time; lease nil is no
// lease row at all). A closed task cannot be, and a live lease belongs to
// someone.
func claimable(c *store.Concept, lease *store.TaskLease) error {
	switch st := okf.TaskStatusOf(c.Status); {
	case st == okf.TaskOpen:
		return nil
	case st == okf.TaskInProgress && (lease == nil || !lease.Live):
		return nil
	case st == okf.TaskInProgress:
		return fmt.Errorf("%w: %s is in progress, held by %s until %s",
			ErrTaskClaimed, c.Path, lease.Holder, lease.LeaseUntil.UTC().Format(time.RFC3339))
	default:
		return fmt.Errorf("%w: %s is %s, not open", ErrTaskNotReady, c.Path, st)
	}
}

// checkReady refuses a task whose dependencies are not all done.
func (s *Service) checkReady(ctx context.Context, c *store.Concept) error {
	deps, err := s.repo.ListDependsOn(ctx, []int64{c.ID})
	if err != nil {
		return wrap("check dependencies", err)
	}
	if blocked := blockedBy(deps); len(blocked) > 0 {
		return fmt.Errorf("%w: %s waits for %s", ErrTaskNotReady, c.Path, strings.Join(blocked, ", "))
	}
	return nil
}

// blockedBy lists, in order, the dependencies of the edges that are not done.
func blockedBy(deps []store.DependencyEdge) []string {
	var out []string
	for _, d := range deps {
		if d.DstStatus != okf.TaskDone {
			out = append(out, d.DstPath)
		}
	}
	return out
}

// claimed finishes a claim whose lease is taken: the status in_progress is
// written as a new version through the ordinary write path. The concept is
// read again first: a task that was closed while the lease was being taken
// — by the holder whose lease ran out, writing its result late — is not
// claimable any more, and the claim is undone. The write is conditional on
// the version the claim read (expected) and on this token holding the
// lease: a change that landed in between refuses it, and the claim is undone
// too. When the read or the write fails the lease is given back, so a claim
// that did not complete leaves nothing behind.
func (s *Service) claimed(ctx context.Context, tok *store.Token, b *store.Bundle, got *store.ClaimedTaskRow, expected int) (*ClaimedTask, error) {
	lease := &got.TaskLease
	c, err := s.task(ctx, b, got.Path)
	if err != nil {
		s.undoClaim(ctx, lease.ConceptID, got.Path, tok)
		return nil, err
	}
	if st := okf.TaskStatusOf(c.Status); st != okf.TaskOpen && st != okf.TaskInProgress {
		s.undoClaim(ctx, c.ID, c.Path, tok)
		return nil, fmt.Errorf("%w: %s is %s, not claimable any more", ErrTaskNotReady, c.Path, st)
	}
	v, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskInProgress, nil, holdingLease(tok.ID), ExpectVersion(expected),
		inBundle(b), justRead(c), auditAs("task.claim", withLease(leaseDetail(lease), "lease_until", lease.LeaseUntil)))
	if err != nil {
		s.undoClaim(ctx, c.ID, c.Path, tok)
		return nil, err
	}
	// The journal's head came back in the claim's own request: the view
	// carries it and no request more is sent for it.
	return &ClaimedTask{ConceptView: v, Holder: lease.Holder, Session: known(lease.Session), Harness: known(lease.Harness),
		Machine: known(lease.Machine), ClaimedAt: lease.ClaimedAt, LeaseExpiresAt: lease.LeaseUntil, Notes: got.Notes}, nil
}

// undoClaim gives a lease back when its claim could not be written, and
// says so when even that failed: the janitor sweeps the lease once it
// expires. The caller's context may be the reason the write failed, so the
// release runs without its cancellation.
func (s *Service) undoClaim(ctx context.Context, conceptID int64, conceptPath string, tok *store.Token) {
	ctx = context.WithoutCancel(ctx)
	if _, err := s.repo.ReleaseTaskLease(ctx, conceptID, tok.ID); err != nil {
		s.logger.Warn("capsa: task claim not written, its lease stays until it expires", "path", conceptPath, "error", err)
	}
}

// RenewTask extends the lease of a task the token holds to now + the lease
// length. No version is written. Only the token that claimed may: another
// token gets ErrForbidden, and a lease that ran out is not extended — claim
// again. The holder argument is accepted for symmetry with the claim and
// ignored: a lease keeps the holder it was taken with.
func (s *Service) RenewTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ClaimedTask, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	lease, ok, err := s.repo.RenewTaskLease(ctx, c.ID, tok.ID, s.lease())
	if err != nil {
		return nil, wrap("renew task", err)
	}
	if !ok {
		return nil, s.leaseLost(ctx, c, tok)
	}
	v, err := s.view(ctx, b, c)
	if err != nil {
		return nil, err
	}
	return &ClaimedTask{ConceptView: v, Holder: lease.Holder, Session: known(lease.Session), Harness: known(lease.Harness),
		Machine: known(lease.Machine), ClaimedAt: lease.ClaimedAt, LeaseExpiresAt: lease.LeaseUntil}, nil
}

// NoteTask appends a note to the journal of a task: where a worker stopped,
// for the next holder. A note is a node behind the task — the owner's choice
// was open, and "a node behind the task" is the default taken (the store's,
// task_notes.go) — never a part of the body, so an export writes none of it.
// The lane is journal 021's lease rule of a put: the holder notes freely,
// and while a lease of ANOTHER token sits on the task — ran out or not — the
// note is refused with store.ErrLeaseHeld, naming the holder and the end. A
// token that holds no lease notes an open task; one whose own lease ran out
// notes still: the note is the record of where it stopped. The text is 1 to
// store.MaxTaskNoteText characters after trimming; the audit row is
// store.ActionTaskNote, with identifiers only — never the text.
func (s *Service) NoteTask(ctx context.Context, tok *store.Token, slug, conceptPath, text string) (store.TaskNote, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > store.MaxTaskNoteText {
		return store.TaskNote{}, fmt.Errorf("%w: a note is 1 to %d characters, after trimming", ErrInvalidTask, store.MaxTaskNoteText)
	}
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return store.TaskNote{}, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return store.TaskNote{}, err
	}
	note, err := s.repo.AddTaskNote(ctx, c.ID, tok.ID, text, store.AuditRow{TokenID: tok.ID, Actor: tok.Name}, b, c.Path)
	if err != nil {
		if held, ok := errors.AsType[*store.LeaseHeldError](err); ok {
			return store.TaskNote{}, fmt.Errorf("%w: %s is held by %s until %s; the holder notes freely, and the task is free to claim once the lease runs out",
				store.ErrLeaseHeld, c.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
		}
		return store.TaskNote{}, wrap("add task note", err)
	}
	return note, nil
}

// TaskNotesInput asks for a page of a task's journal.
type TaskNotesInput struct {
	// Before is the id of the last note the previous page ended at; 0 (or
	// absent) is the head of the journal.
	Before int64 `json:"before"`
	// Limit is the page size (0: store.TaskNotePage).
	Limit int `json:"limit"`
}

// ListTaskNotes reads a page of the task's journal, newest first: where the
// holders before stopped. One native read with one bound, through the
// traversal from the task; the next page starts at the last note's id
// (Before). The token's bundle restriction holds, as on every read.
func (s *Service) ListTaskNotes(ctx context.Context, tok *store.Token, slug, conceptPath string, in TaskNotesInput) ([]store.TaskNote, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	notes, err := s.repo.ListTaskNotes(ctx, c.ID, in.Before, in.Limit)
	if err != nil {
		return nil, wrap("list task notes", err)
	}
	return notes, nil
}

// maxTaskNotePage is the largest page of a journal a caller may ask for.
const maxTaskNotePage = 200

// TaskNotesPage reads a page of the task's journal the way a listing
// answers it: the notes newest first, and the cursor of the page that
// follows — the id of this page's last note — or 0 when the journal is read
// to its first note. The page asks the store for one row more than its
// bound to know which it is: an extra row is dropped, and its presence names
// the cursor.
func (s *Service) TaskNotesPage(ctx context.Context, tok *store.Token, slug, conceptPath string, in TaskNotesInput) ([]store.TaskNote, int64, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = store.TaskNotePage
	}
	limit = min(limit, maxTaskNotePage)
	notes, err := s.ListTaskNotes(ctx, tok, slug, conceptPath, TaskNotesInput{Before: in.Before, Limit: limit + 1})
	if err != nil {
		return nil, 0, err
	}
	if len(notes) > limit {
		return notes[:limit], notes[limit-1].ID, nil
	}
	return notes, 0, nil
}

// CompleteTask writes status done as a new version and releases the lease.
// Only the holder may; the holder argument is ignored, as in RenewTask.
func (s *Service) CompleteTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	return s.closeTask(ctx, tok, slug, conceptPath, okf.TaskDone, "", "task.complete")
}

// FailTask writes status failed as a new version and releases the lease. The
// reason goes into the body under `## Outcome` — content like the rest of
// the concept, sealed with it. Only the holder may; the holder argument is
// ignored, as in RenewTask.
func (s *Service) FailTask(ctx context.Context, tok *store.Token, slug, conceptPath, _, reason string) (*ConceptView, error) {
	return s.closeTask(ctx, tok, slug, conceptPath, okf.TaskFailed, reason, "task.fail")
}

// closeTask is CompleteTask and FailTask: the status and the outcome are one
// version, and the lease goes after it. A crash in between leaves a closed
// task with a lease the janitor sweeps — never an open task nobody holds.
// The write is conditional on the lease being this token's at the moment it
// lands: a holder whose lease ran out and was taken over by another token
// cannot write its result over that token's claim.
func (s *Service) closeTask(ctx context.Context, tok *store.Token, slug, conceptPath, status, outcome, action string) (*ConceptView, error) {
	b, c, lease, err := s.held(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	return s.closeHeld(ctx, tok, b, c, &lease, status, outcome, action)
}

// closeHeld is the write of complete or fail once held() has said the lease
// is the token's. It is a step of its own so that the guard can be tested
// against a claim that lands between the check and the write.
func (s *Service) closeHeld(ctx context.Context, tok *store.Token, b *store.Bundle, c *store.Concept, lease *store.TaskLease, status, outcome, action string) (*ConceptView, error) {
	v, err := s.writeTask(ctx, tok, b.Slug, c, status, &outcome, holdingLease(tok.ID),
		auditAs(action, leaseDetail(lease)))
	if err != nil {
		return nil, err
	}
	s.releaseQuietly(ctx, c, tok)
	return v, nil
}

// ReleaseTask gives an in_progress task back: status open as a new version,
// the lease released. A worker that gives up calls it; the janitor does the
// same, without a holder, for a worker that died. Only the holder may.
func (s *Service) ReleaseTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	_, c, lease, err := s.held(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, err
	}
	v, err := s.writeTask(ctx, tok, slug, c, okf.TaskOpen, nil, holdingLease(tok.ID),
		auditAs("task.release", leaseDetail(&lease)))
	if err != nil {
		return nil, err
	}
	s.releaseQuietly(ctx, c, tok)
	return v, nil
}

// CancelTask writes status cancelled as a new version (journal 027). An open
// task is cancelled by any token with the write scope — no lease is
// involved, and a lease another token left on it refuses the write as every
// put's does. A claimed one (in_progress) is the holder's alone, as complete
// and fail are: cancelled without an outcome, the lease released after the
// write. A task with no lease in_progress — its holder is gone — is free, as
// it is to a claim. The holder argument is ignored, as in RenewTask.
func (s *Service) CancelTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	st := okf.TaskStatusOf(c.Status)
	if st != okf.TaskOpen && st != okf.TaskInProgress {
		return nil, fmt.Errorf("%w: %s is %s, not open or in progress", ErrInvalidTask, c.Path, st)
	}
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, wrap("get task lease", err)
	}
	var detail map[string]any
	switch {
	case !has:
	case lease.TokenID != tok.ID && st == okf.TaskInProgress:
		return nil, fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	case lease.TokenID == tok.ID:
		detail = leaseDetail(&lease)
	}
	v, err := s.writeTask(ctx, tok, b.Slug, c, okf.TaskCancelled, nil, holdingLease(tok.ID), auditAs("task.cancel", detail))
	if err != nil {
		return nil, err
	}
	if has && lease.TokenID == tok.ID {
		s.releaseQuietly(ctx, c, tok)
	}
	return v, nil
}

// ReopenTask writes status open as a new version (journal 027): a done,
// failed or cancelled task is work again, by any token with the write scope.
// A lease left on a closed task is not touched — it is the janitor's
// hygiene, and until the janitor clears it another token's write is refused
// as every put's is (journal 021). The holder argument is ignored.
func (s *Service) ReopenTask(ctx context.Context, tok *store.Token, slug, conceptPath, _ string) (*ConceptView, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, err
	}
	st := okf.TaskStatusOf(c.Status)
	if st != okf.TaskDone && st != okf.TaskFailed && st != okf.TaskCancelled {
		return nil, fmt.Errorf("%w: %s is %s, not a closed task", ErrInvalidTask, c.Path, st)
	}
	return s.writeTask(ctx, tok, b.Slug, c, okf.TaskOpen, nil, auditAs("task.reopen", map[string]any{"from": st}))
}

// held resolves the bundle, the task and the lease the token holds on it:
// complete, fail and release are the holder's alone. A lease that ran out
// still names its holder until another token takes the task or the janitor
// releases it — work that is done can still be recorded.
func (s *Service) held(ctx context.Context, tok *store.Token, slug, conceptPath string) (*store.Bundle, *store.Concept, store.TaskLease, error) {
	b, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, nil, store.TaskLease{}, err
	}
	c, err := s.task(ctx, b, conceptPath)
	if err != nil {
		return nil, nil, store.TaskLease{}, err
	}
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return nil, nil, store.TaskLease{}, wrap("get task lease", err)
	}
	switch {
	case !has:
		return nil, nil, lease, fmt.Errorf("%w: %s", ErrTaskNotClaimed, c.Path)
	case lease.TokenID != tok.ID:
		return nil, nil, lease, fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	}
	return b, c, lease, nil
}

// leaseLost explains why a renewal found no live lease of this token.
func (s *Service) leaseLost(ctx context.Context, c *store.Concept, tok *store.Token) error {
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return wrap("get task lease", err)
	}
	switch {
	case !has:
		return fmt.Errorf("%w: %s", ErrTaskNotClaimed, c.Path)
	case lease.TokenID != tok.ID:
		return fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	default:
		return fmt.Errorf("%w: %s ran out at %s; claim it again", ErrLeaseExpired, c.Path, lease.LeaseUntil.UTC().Format(time.RFC3339))
	}
}

// releaseQuietly deletes the lease once a status write landed, and only says
// so when that failed: the janitor sweeps an expired lease whatever the
// status of its task. The caller's context may be cancelled after the write;
// the release must not depend on it.
func (s *Service) releaseQuietly(ctx context.Context, c *store.Concept, tok *store.Token) {
	if _, err := s.repo.ReleaseTaskLease(context.WithoutCancel(ctx), c.ID, tok.ID); err != nil {
		s.logger.Warn("capsa: task written, its lease stays until it expires", "path", c.Path, "error", err)
	}
}

// writeTask stores the task with the status — and, when outcome is not nil,
// the `## Outcome` section of its body — as a new version, through the path
// every concept write takes. The write is conditional on the version this
// function read unless the caller named one, so two transitions of one task
// cannot both land; a write refused because another token holds the lease
// is answered with who holds it.
func (s *Service) writeTask(ctx context.Context, tok *store.Token, slug string, c *store.Concept, status string, outcome *string, opts ...WriteOption) (*ConceptView, error) {
	content, err := setFrontmatterKeys(c.Content, map[string]string{"status": status})
	if err == nil && outcome != nil && strings.TrimSpace(*outcome) != "" {
		if content, err = setOutcome(content, *outcome); err == nil && content != c.Content {
			// The reason is capsa's own change to the body: a new generation.
			content, err = renewGenerated(content, "capsa/"+tok.Name)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("rewrite %s: %w", c.Path, err)
	}
	v, _, err := s.PutConcept(ctx, tok, slug, c.Path, content, orExpected(opts, c.Version)...)
	if errors.Is(err, store.ErrLeaseHeld) {
		return nil, s.leaseTaken(ctx, c, tok)
	}
	return v, err
}

// leaseTaken explains a task write refused because another token held the
// lease when it ran: the row names the holder — or is gone, and the task is
// free again. Never a success over somebody else's claim.
func (s *Service) leaseTaken(ctx context.Context, c *store.Concept, tok *store.Token) error {
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil {
		return fmt.Errorf("%w: %s; the lease could not be read: %w", ErrLeaseExpired, c.Path, err)
	}
	if has && lease.TokenID != tok.ID {
		return fmt.Errorf("%w: %s is held by another token (%s)", ErrForbidden, c.Path, lease.Holder)
	}
	return fmt.Errorf("%w: %s ran out; claim it again", ErrLeaseExpired, c.Path)
}

// ListTasks lists the tasks of a bundle, in path order, a page at a time:
// the open work by default, another status or all of them when asked, each
// with its dependencies, the ones not done yet, whether it is ready, and the
// lease when one is live. A task is not current knowledge (its status is
// neither draft nor stable), so memory_list never shows it; this is its
// listing.
func (s *Service) ListTasks(ctx context.Context, tok *store.Token, slug string, in TaskFilter) ([]TaskView, string, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	if err := visible(tok, b); err != nil {
		return nil, "", err
	}
	if err := validateTaskFilter(in); err != nil {
		return nil, "", err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultTaskPage
	}
	limit = min(limit, maxTaskPage)
	rows, err := s.repo.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{
		Prefix: NormalizePath(in.Prefix), Statuses: taskStatuses(in.Status), After: in.Cursor, Limit: limit + 1,
	})
	if err != nil {
		return nil, "", wrap("list tasks", err)
	}
	next := ""
	if len(rows) > limit {
		next = rows[limit-1].Path
		rows = rows[:limit]
	}
	views, err := s.taskViews(ctx, b, rows)
	return views, next, err
}

// taskViews is the second half of a task listing and of the board: the
// dependencies of the rows (the ones not done yet), whether each is ready,
// the lease when one is live — the holder and the three identifiers a
// source named (P3c) — and how many notes the journal carries (P3b). Three
// reads, whatever the rows: the rows' ids in one bound each.
func (s *Service) taskViews(ctx context.Context, b *store.Bundle, rows []store.TypedConcept) ([]TaskView, error) {
	views, _, err := s.taskViewsWith(ctx, b, rows, false)
	return views, err
}

// taskViewsWith is taskViews carrying the newest note of each row's journal
// when heads is set: the board's cards show it beside the count
// (service.TaskBoard), a listing shows the count alone. The notes come back
// by the row's id; nil when heads is not set.
func (s *Service) taskViewsWith(ctx context.Context, b *store.Bundle, rows []store.TypedConcept, heads bool) ([]TaskView, map[int64]store.TaskNote, error) {
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
	}
	deps, err := s.repo.ListDependsOn(ctx, ids)
	if err != nil {
		return nil, nil, wrap("list dependencies", err)
	}
	leases, err := s.repo.ListTaskLeases(ctx, b.ID)
	if err != nil {
		return nil, nil, wrap("list task leases", err)
	}
	live := map[int64]store.TaskLease{}
	for i := range leases {
		l := &leases[i]
		if l.Live {
			live[l.ConceptID] = *l
		}
	}
	var counts map[int64]int
	var last map[int64]store.TaskNote
	if heads {
		counts, last, err = s.repo.TaskNoteHeads(ctx, ids)
		if err != nil {
			return nil, nil, wrap("task note heads", err)
		}
	} else if counts, err = s.repo.CountTaskNotes(ctx, ids); err != nil {
		return nil, nil, wrap("count task notes", err)
	}
	views := make([]TaskView, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		v := TaskView{Path: r.Path, Title: r.Title, Status: okf.TaskStatusOf(r.Status), Version: r.Version, DependsOn: []string{}, Notes: counts[r.ID]}
		if r.Rank != nil {
			v.Rank = *r.Rank
		}
		for _, d := range deps {
			if d.SrcPath != r.Path {
				continue
			}
			v.DependsOn = append(v.DependsOn, d.DstPath)
			if d.DstStatus != okf.TaskDone {
				v.BlockedBy = append(v.BlockedBy, d.DstPath)
			}
		}
		_, held := live[r.ID]
		v.Ready = v.Status == okf.TaskOpen && len(v.BlockedBy) == 0 && !held
		if l, ok := live[r.ID]; ok {
			lv := leaseView(&l)
			v.Lease = &lv
		}
		views = append(views, v)
	}
	return views, last, nil
}

// validateTaskFilter refuses a status outside the vocabulary and a prefix or
// cursor that cannot be a path.
func validateTaskFilter(in TaskFilter) error {
	if in.Status != "" && in.Status != taskFilterAll && !okf.IsTaskStatus(in.Status) {
		return fmt.Errorf("%w: unknown status %q", ErrInvalidTask, in.Status)
	}
	for _, p := range []string{in.Prefix, in.Cursor} {
		if p == "" {
			continue
		}
		if err := ValidatePath(p); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidTask, err)
		}
	}
	return nil
}

// taskFilterAll is the TaskFilter.Status that asks for every status.
const taskFilterAll = "all"

// taskStatuses is the status filter as the store compares it: the open work
// by default ("open" is also what a task without a status reads as), every
// status for "all".
func taskStatuses(status string) []string {
	switch status {
	case "", okf.TaskOpen:
		return []string{okf.TaskOpen, okf.StatusStable}
	case taskFilterAll:
		return nil
	default:
		return []string{status}
	}
}

// ReleaseExpiredTasks is the janitor: every in_progress task whose lease ran
// out — or that has no lease at all — goes back to open, as a new version
// written by JanitorActor, and its lease row is gone. A task never stays
// in_progress because a worker died. Returns how many tasks went back.
func (s *Service) ReleaseExpiredTasks(ctx context.Context) (int, error) {
	stale, err := s.repo.ExpireTaskLeases(ctx, taskJanitorBatch)
	if err != nil {
		return 0, wrap("expire task leases", err)
	}
	released := 0
	for _, st := range stale {
		ok, err := s.releaseStale(ctx, st)
		if err != nil {
			return released, err
		}
		if ok {
			released++
		}
	}
	return released, nil
}

// releaseStale is the janitor's write for one task whose lease it released:
// `open`, as a new version of JanitorActor. It is a step of its own so that
// a claim landing between the release and the write can be tested. The
// write is conditional on no lease at all and on the version just read: a
// token that claimed the task after the janitor released it keeps its
// claim, and the janitor does not write `open` over it.
func (s *Service) releaseStale(ctx context.Context, st store.StaleTask) (bool, error) {
	c, err := s.repo.GetConcept(ctx, st.BundleID, st.Path)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil // deleted meanwhile
	}
	if err != nil {
		return false, wrap("get stale task", err)
	}
	if okf.TaskStatusOf(c.Status) != okf.TaskInProgress {
		return false, nil // written back, or closed, by someone else since
	}
	_, err = s.writeTask(ctx, janitorToken, st.Slug, c, okf.TaskOpen, nil, asJanitor(),
		auditAs("task.release", map[string]any{"reason": "lease_expired", "holder": st.Holder}))
	if err != nil {
		if !errors.Is(err, store.ErrLeaseHeld) && !errors.Is(err, ErrVersionConflict) {
			s.logger.Warn("capsa: stale task not written back to open; the next pass tries again", "path", c.Path, "error", err)
		}
		return false, nil // claimed again, or changed, since the lease was released: not the janitor's any more
	}
	return true, nil
}

// FillTaskRanks is the pass at the server's start that gives every task
// written before the rank existed its rank (P3g): `created_at`, so the
// board is in creation order where nobody arranged it — the queue hands out
// the lowest rank first. Idempotent: a second start finds nothing. It
// writes no content and no transition, so — as the relink pass — no row.
func (s *Service) FillTaskRanks(ctx context.Context) (int, error) {
	n, err := s.repo.FillTaskRanks(ctx)
	return n, wrap("fill task ranks", err)
}

// taskHolder is the holder of a lease: the caller's, else the token's name.
// It is an identifier, shown in listings and the audit log, never sealed —
// so it is bounded.
func taskHolder(holder, tokenName string) (string, error) {
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return tokenName, nil
	}
	if len(holder) > maxHolder {
		return "", fmt.Errorf("%w: holder is at most %d characters", ErrInvalidTask, maxHolder)
	}
	return holder, nil
}

// titleSlug makes a path segment of a title: lower-case ASCII letters and
// digits, runs of anything else one hyphen. A title with none of them (in
// another script) falls back to a digest of itself: the same title always
// gives the same path.
func titleSlug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			if b.Len() >= 60 {
				break
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if slug == "" {
		sum := sha256.Sum256([]byte(title))
		slug = "task-" + hex.EncodeToString(sum[:4])
	}
	return slug
}

// taskFile is the concept of a new task. Every value goes through the YAML
// encoder, so a title with a colon, a quote, a newline or the shape of a
// number cannot break the frontmatter.
func taskFile(title, description string, deps []string, body string) string {
	var b strings.Builder
	b.WriteString("---\ntype: " + okf.TaskType + "\n")
	writeYAML(&b, "title", title)
	if strings.TrimSpace(description) != "" {
		writeYAML(&b, "description", description)
	}
	b.WriteString("status: " + okf.TaskOpen + "\n")
	if len(deps) > 0 {
		raw, _ := yaml.Marshal(deps) //nolint:errchkjson // a list of strings
		fmt.Fprintf(&b, "%s:\n%s", okf.DependsOnKey, raw)
	}
	writeBody(&b, "---\n", body)
	return b.String()
}

// writeYAML writes `key: value` with the value as the YAML encoder forms it.
func writeYAML(b *strings.Builder, key, value string) {
	fmt.Fprintf(b, "%s: %s\n", key, yamlValue(value))
}

// yamlValue is a string as the YAML encoder writes it: quoted whenever a
// plain scalar would not read back as the same string — a colon, a quote, a
// newline, or the shape of a number, a boolean or a date.
func yamlValue(value string) string {
	raw, _ := yaml.Marshal(value) //nolint:errchkjson // a string always encodes
	return strings.TrimRight(string(raw), "\n")
}

// writeBody closes the frontmatter and writes the body after a blank line.
func writeBody(b *strings.Builder, closing, body string) {
	b.WriteString(closing)
	if body = strings.TrimSpace(body); body != "" {
		b.WriteString("\n" + body + "\n")
	}
}

// outcomeHeading is the body section a failure writes: its name as an
// editor addresses it, and with its hashes as it is appended.
const (
	outcomeName    = "Outcome"
	outcomeHeading = "## " + outcomeName
)

// setOutcome returns the content with text under the `## Outcome` section of
// its body: the section is replaced when the body has one — with everything
// under it — else it is appended at the end. Sections are what the chunker
// says they are (okf.SplitSections), so a heading inside a fenced block is
// text, and the file keeps its own line endings. A body with two Outcome
// headings is refused: writing the reason under the first would be a guess.
func setOutcome(content, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return content, nil
	}
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	o := okf.SplitSections(body)
	nl := bodyLineBreak(body)
	text = sectionText(text, nl)
	matches := o.FindAll(outcomeName)
	switch len(matches) {
	case 1:
		return front.String() + spliceSection(body, o, matches[0], o.SubtreeEnd(matches[0]), text, nl), nil
	case 0:
		out, err := appendSection(body, o, outcomeHeading, text, nl)
		return front.String() + out, err
	default:
		return "", fmt.Errorf("%w: the body has %d sections named Outcome", ErrInvalidTask, len(matches))
	}
}
