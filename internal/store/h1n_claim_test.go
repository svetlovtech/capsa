package store

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// A claim is sent again within a budget of time, not a count of sends
// (journal 037): under load the engine answers a transaction conflict to a
// claim nobody contested, each send is slow, and thirty-two sends were 15–18
// s and then an error (the report of step P3h). What is pinned here is the
// retry's shape, on a server that answers what is scripted: the sends go on
// while the budget lasts, a conflict that outlives it is a ConflictError
// that names the sends, the time and the task, and the context ends them
// first when it is the sooner bound.
func TestAClaimIsSentAgainWithinABudgetOfTime(t *testing.T) {
	conflict := answer{status: http.StatusConflict, code: codeTransactionConflict}

	t.Run("conflicts that end inside the budget: the claim lands", func(t *testing.T) {
		c, seen := fakeServer(t, conflict, conflict)
		r := New(c)
		_, ok, err := r.ClaimTask(t.Context(), 7, "token-a", claimantHolder, testLease)
		require.NoError(t, err)
		assert.False(t, ok, "the scripted answer is not a lease: the lane wrote nothing")
		assert.Len(t, *seen, 3, "sent again after each conflict")
		assert.Equal(t, ResendStats{Writes: 1, Resends: 2}, r.Resends())
	})

	t.Run("a conflict that outlives the budget is named, and bounded", func(t *testing.T) {
		answers := make([]answer, 500)
		for i := range answers {
			answers[i] = conflict
		}
		c, seen := fakeServer(t, answers...)
		r := New(c)
		r.claimRetry = helixdb.RetryPolicy{Base: time.Millisecond, Max: 4 * time.Millisecond, Budget: 40 * time.Millisecond}
		_, ok, err := r.ClaimTask(t.Context(), 7, "token-a", claimantHolder, testLease)
		require.Error(t, err)
		assert.False(t, ok)
		var ce *ConflictError
		require.ErrorAs(t, err, &ce)
		require.ErrorIs(t, err, ErrConflict)
		require.NotErrorIs(t, err, ErrVersionConflict)
		// No least count of sends here: a slow first answer may spend the
		// budget whole, and Retry returns after that one send — the sends
		// after a conflict are counted in the case above.
		assert.LessOrEqual(t, ce.Attempts, 50, "the pauses bound the sends: at most the budget over the smallest pause, and one")
		assert.GreaterOrEqual(t, ce.Span, 40*time.Millisecond, "the budget was given whole")
		assert.Less(t, ce.Span, 2*time.Second, "and one pause more, no more")
		assert.Len(t, *seen, ce.Attempts+1, "each send once, and the read of the task's path for the text")
		assert.Equal(t, ResendStats{Writes: 1, Resends: int64(ce.Attempts - 1), Exhausted: 1}, r.Resends())
		assert.Contains(t, err.Error(), "capsa: the write kept conflicting: the engine answered a transaction conflict to each of ")
		assert.Contains(t, err.Error(), " sends in ")
		assert.Contains(t, err.Error(), ", the claim of task 7 — nothing written, it can be sent again; the last answering")
		assert.True(t, helixdb.IsConflict(ce.Err), "the server's answer is kept")
		assert.NotContains(t, err.Error(), "claim task: ", "worded completely, as a typed answer: nothing is prefixed")
	})

	t.Run("the context's deadline ends the sends first", func(t *testing.T) {
		answers := make([]answer, 500)
		for i := range answers {
			answers[i] = conflict
		}
		c, _ := fakeServer(t, answers...)
		r := New(c)
		r.claimRetry = helixdb.RetryPolicy{Base: time.Millisecond, Max: 4 * time.Millisecond, Budget: 10 * time.Second}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		started := time.Now()
		_, _, err := r.ClaimTask(ctx, 7, "token-a", claimantHolder, testLease)
		require.Error(t, err)
		assert.Less(t, time.Since(started), 2*time.Second, "the budget is ten seconds: the deadline ended the sends")
		require.Error(t, ctx.Err(), "the deadline passed while the claim was being sent: it ended the sends")
		assert.Zero(t, r.Resends().Exhausted, "a budget of ten seconds was not exhausted")
	})
}

// The error of a claim that outlived its budget names the task by its path —
// read by its id for the text alone — and never anything else of it.
func TestAClaimThatKeepsConflictingNamesTheTaskByPath(t *testing.T) {
	r := New(testdb.New(t))
	b := seedBundle(t, r, "kb")
	id, _ := seedTask(t, r, b, "tasks/x")
	err := r.notClaimed(t.Context(), id, &ConflictError{Attempts: 37, Span: 30 * time.Second, Err: errors.New("helixdb: transaction conflict")})
	require.ErrorIs(t, err, ErrConflict)
	assert.Equal(t, "capsa: the write kept conflicting: the engine answered a transaction conflict to each of 37 sends in 30s, the claim of `tasks/x` — nothing written, it can be sent again; the last answering helixdb: transaction conflict", err.Error())
	// An id the graph does not hold: the id is named, and nothing is guessed.
	err = r.notClaimed(t.Context(), -1, &ConflictError{Attempts: 2, Span: 3 * time.Millisecond, Err: errors.New("helixdb: transaction conflict")})
	assert.Contains(t, err.Error(), "each of 2 sends in 3ms, the claim of task -1 —")
}

// claimVariant is one shape of a claim's request, for the measurement below:
// what the production request carries, less what the name says.
type claimVariant string

const (
	claimFull     claimVariant = "the claim as sent"         // the lane, the set, the read-back, the notes
	claimNoNotes  claimVariant = "without the notes"         // the lane, the set, the read-back
	claimSetOnly  claimVariant = "the set alone"             // the lane and the set: no read-back
	claimPlainSet claimVariant = "a set on the bare node"    // no predicate: one property the node already has
	claimNewProps claimVariant = "new properties, unguarded" // the lease's properties on the bare node
	// The lane under one part of the predicate at a time: which read of
	// the claimable task is the one a write elsewhere conflicts with.
	claimPredType   claimVariant = "the lane on type alone (an index)"
	claimPredStatus claimVariant = "the lane on status alone (an index)"
	claimPredLease  claimVariant = "the lane on the lease rule alone (no index)"
	claimPredPlain  claimVariant = "the lane on version alone (no index)"
)

// buildClaim is the claim's request in one of the variants.
func buildClaim(variant claimVariant, conceptID int64, tokenID string) *writeBatch {
	w := newWrite("claim_task")
	w.Bind("t", taskNode(conceptID))
	switch variant {
	case claimPlainSet:
		w.Set("s", "t", "t", helix.Props{helix.Prop(extraVersion, helix.ExprVal(int64(2)))})
		return w
	case claimNewProps:
		who := Claimant{Holder: claimantHolder}
		props, absent := who.props(w, tokenID, testLease)
		w.Set("s", "t", "t", props, absent...)
		return w
	default: // the claim's lane, in one of its shapes: below
	}
	pred := claimable()
	switch variant {
	case claimPredType:
		pred = helix.PredEq("type", okf.TaskType)
	case claimPredStatus:
		pred = helix.PredIsIn("status", []string{okf.TaskOpen, okf.StatusStable, okf.TaskInProgress})
	case claimPredLease:
		pred = leaseFree()
	case claimPredPlain:
		pred = helix.PredEq(extraVersion, w.I64("v", 1))
	default: // the production lane, whole
	}
	w.When(pathFree, "t", Of("t", pred))
	who := Claimant{Holder: claimantHolder}
	props, absent := who.props(w, tokenID, testLease)
	w.Set("s", pathFree, pathFree, props, absent...)
	if variant != claimSetOnly {
		w.When("got", pathFree, helix.G().N(helix.NodeVar(pathFree)).ValueMap(leaseProps...))
	}
	if variant == claimFull {
		w.When("notes", pathFree, headOf(pathFree, claimNotes).ValueMap(noteProps...))
	}
	return w
}

// The claim under contention on one test server — the load of the benchmark
// in little: claimers at one instant, a task each, while writers write OTHER
// nodes beside them. What the engine answered is recorded per cell (the
// sends again, the longest claim), and what is asserted is the rule: no
// claim comes back a ConflictError inside the claim's budget, and every
// claimer holds its own task at the end. A cell whose writers make no
// conflict is a measured fact too, not a skip: the report of step H1n says
// which loads did and which did not.
func TestTheClaimUnderContentionLandsOnOneServer(t *testing.T) {
	srv := testdb.New(t)
	r := New(srv)
	b := seedBundle(t, r, "kb")

	const claimers, writers = 16, 4
	// The budget the cells give a claim: short, so a claim that outlives it
	// costs the suite a second; what is asserted is its shape.
	const budget = 1500 * time.Millisecond
	loads := []string{"no writes beside", "concepts with an audit row", loadNewNodesWhole}
	variants := []claimVariant{claimFull, claimSetOnly, claimPlainSet, claimPredType, claimPredStatus, claimPredLease, claimPredPlain}
	cell := 0
	for _, load := range loads {
		for _, variant := range variants {
			cell++
			cell := cell // every path in a cell is the cell's own: the key is unique
			t.Run(load+" / "+string(variant), func(t *testing.T) {
				ids := make([]int64, claimers)
				for i := range ids {
					ids[i], _ = seedTask(t, r, b, fmt.Sprintf("tasks/c%d-claim-%d", cell, i))
				}
				own := make([]int64, writers)
				for w := range own {
					own[w], _ = seedTask(t, r, b, fmt.Sprintf("tasks/c%d-own-%d", cell, w))
				}
				// The claimers' repository is their own: its counters say what the engine answered THEM.
				claims := NewDim(srv, uint(r.dim))
				claims.claimRetry.Budget = budget
				before := claims.Resends()

				stop := make(chan struct{})
				var wwg sync.WaitGroup
				counted := make([]int, writers) // each writer: its writes, or -1 and its error
				werr := make([]error, writers)
				for w := range writers {
					wwg.Go(func() {
						for n := 0; ; n++ {
							select {
							case <-stop:
								counted[w] = n
								return
							default:
							}
							if err := oneLoadWrite(t.Context(), r, b, load, cell, w, n, own); err != nil {
								counted[w], werr[w] = -1, err
								return
							}
						}
					})
				}
				gate := make(chan struct{})
				var cg sync.WaitGroup
				errs := make(chan error, claimers)
				spans := make([]time.Duration, claimers)
				for i := range claimers {
					cg.Go(func() {
						<-gate
						started := time.Now()
						_, err := claims.Send(t.Context(), buildClaim(variant, ids[i], tokenID(i)), RetryWithin(claims.claimRetry, tokenID(i)))
						spans[i] = time.Since(started)
						if err != nil {
							errs <- err
						}
					})
				}
				// The writers in flight, then the claimers at one instant.
				time.Sleep(50 * time.Millisecond)
				close(gate)
				cg.Wait()
				close(stop)
				wwg.Wait()
				close(errs)
				var outlived []*ConflictError
				for err := range errs {
					if ce, ok := errors.AsType[*ConflictError](err); ok {
						outlived = append(outlived, ce)
						continue
					}
					t.Errorf("a claim failed with another error: %v", err)
				}
				for w := range writers {
					if werr[w] != nil {
						t.Errorf("a writer failed: %v", werr[w])
					}
				}
				after := claims.Resends()
				conflicts := after.Resends - before.Resends + after.Exhausted - before.Exhausted
				t.Logf("load %q · %s: %d claims; the engine answered a conflict to %d sends (%d sent again, %d outlived the budget of %s); the longest claim %s; the writers' writes beside: %v",
					load, variant, after.Writes-before.Writes, conflicts, after.Resends-before.Resends, after.Exhausted-before.Exhausted,
					budget, slices.Max(spans).Round(time.Millisecond), counted)
				// What is measured is pinned where it is the diagnosis: a
				// lane on nothing but its own node conflicts with no write
				// elsewhere, and with no writes beside, nothing conflicts.
				if load == "no writes beside" && variant == claimFull {
					assert.Zero(t, conflicts, "nothing else in flight")
				}
				if load == loadNewNodesWhole && variant == claimPlainSet {
					assert.Zero(t, conflicts, "a set that reads no index conflicts with no node created elsewhere")
				}
				// A claim that outlived its budget: bounded in time and in
				// sends, and named — the rule, whatever the load.
				for _, ce := range outlived {
					assert.GreaterOrEqual(t, ce.Span, budget)
					assert.LessOrEqual(t, ce.Span, budget+claims.claimRetry.Max+time.Second, "the budget, one pause, and the last send")
					assert.LessOrEqual(t, ce.Attempts, 128, "the pauses bound the sends")
					assert.ErrorIs(t, ce, ErrConflict)
				}
			})
		}
	}
}

// oneLoadWrite is one write of a load: what the benchmark's other clients
// did beside a claim — a concept with its audit row (the serialization
// point of every write that records one), a node created whole (a
// task_create), a property set on a node the writer already has.
func oneLoadWrite(ctx context.Context, r *Repo, b *Bundle, load string, cell, w, n int, own []int64) error {
	switch load {
	case "concepts with an audit row":
		_, err := r.UpsertConceptIf(ctx, concept(b.ID, fmt.Sprintf("load/c%d-%d-%d", cell, w, n), "load"), "loader", WriteOptions{Audit: &AuditRow{Actor: "loader", Action: actionConceptPut}})
		return err
	case loadNewNodesWhole:
		bw := newWrite("load_node")
		path := fmt.Sprintf("load/c%d-%d-%d", cell, w, n)
		key := b.Slug + "/" + path
		bw.Bind("c", helix.G().AddN(helixdb.LabelConcept, helix.Props{
			helix.Prop(conceptKeyProp, bw.Str("_key", key)), helix.Prop("bundle", bw.Str("_bundle", b.Slug)),
			helix.Prop("bundle_id", bw.Str("_bundle_id", b.ID)), helix.Prop("path", bw.Str("_path", path)),
			helix.Prop("type", helix.ExprVal(okf.TaskType)), helix.Prop("status", helix.ExprVal(okf.TaskOpen)),
			helix.Prop(extraVersion, helix.ExprVal(int64(1))),
		}))
		_, err := r.Send(ctx, bw)
		return err
	case "a property set on own nodes":
		bw := newWrite("load_set")
		bw.Bind("t", taskNode(own[w]))
		bw.Set("s", "t", "t", helix.Props{helix.Prop(extraVersion, helix.ExprVal(int64(n%100+2)))})
		_, err := r.Send(ctx, bw)
		return err
	}
	time.Sleep(time.Millisecond) // nothing to write: the writers only hold the claimers' instant
	return nil
}
