package store

import (
	helix "github.com/helixdb/helix-db/sdks/go"
)

// The lease of a task is four properties on the task's own node, absent
// when nobody holds it (internal/helixdb/schema.go). Their predicates have
// this one home: the concept write puts the lease rule's pair on the lane of a
// changed write, the tasks agent the claim's — and nobody writes a lease
// rule of their own.
const (
	leaseToken     = "lease_token"
	leaseHolder    = "lease_holder"
	leaseClaimedAt = "lease_claimed_at"
	leaseUntil     = "lease_until"
	// The three that say who holds a task — a session, a harness and a
	// machine — as the claim's source told them. Absent when no source
	// did: never guessed, never a null (doc.go).
	leaseSession = "lease_session"
	leaseHarness = "lease_harness"
	leaseMachine = "lease_machine"
)

// leaseIdentity are the three properties in a fixed order: what a claim sets
// and what a release, a takeover and the janitor remove beside the four.
var leaseIdentity = []string{leaseSession, leaseHarness, leaseMachine}

// now is the request's clock: milliseconds since the epoch, read once per
// request (doc.go, rule 6) — the same instant a lease's `lease_until` is
// set from and judged against.
func now() helix.Expr { return helix.ExprTimestamp() }

// hasLease: the task holds a lease, ran out or not.
func hasLease() helix.Predicate { return helix.PredHasKey(leaseToken) }

// A CLAIM'S VIEW — is the task free, is a lease live, whose is it.
// (designs/tasks.md §2.) Each is a refusing or an allowing condition of a
// claim, a renewal or the janitor's read, on the server's clock.

// leaseFree: the task has no lease, or its lease ran out — a claim takes the
// task.
func leaseFree() helix.Predicate {
	return helix.PredOr(helix.PredNot(hasLease()), helix.PredLte(leaseUntil, now()))
}

// leaseLive: the task holds a lease that has not run out. The janitor and a
// writer without a token count these.
func leaseLive() helix.Predicate {
	return helix.PredAnd(hasLease(), helix.PredGt(leaseUntil, now()))
}

// leaseOfAnother: the task holds a lease of another token than the one
// given (a ParamRef, or a string), ran out or not.
func leaseOfAnother(token any) helix.Predicate {
	return helix.PredAnd(hasLease(), helix.PredNeq(leaseToken, token))
}

// leaseHeldBy: the task holds a live lease of the token given — what a
// renewal asks: the holder's own, and only while it has not run out.
func leaseHeldBy(token any) helix.Predicate {
	return helix.PredAnd(hasLease(), helix.PredEq(leaseToken, token), helix.PredGt(leaseUntil, now()))
}

// leaseRanOut: the task holds a lease that ran out — what the janitor clears.
func leaseRanOut() helix.Predicate {
	return helix.PredAnd(hasLease(), helix.PredLte(leaseUntil, now()))
}

// A WRITE'S VIEW — the lease rule's pair: the guard on the lane of a CHANGED
// write. The two rules count different things on purpose (TestLeaseGuard-
// CountsRowsForATokenAndLiveLeasesWithoutOne). They are the conditions that
// LET a write through, so a lane carries one as it is, with no `not`.
// An unchanged write is never refused by a lease: the guard sits on the
// changed lane alone.

// exceptLeaseOf is the lane's guard for WriteOptions.ExceptLeaseOf: the task
// has no lease, or its lease is this token's, ran out or not. Another
// token's lease refuses the write — a ran-out one too: that token claims
// the task if it wants it, and nobody steps over the holder's late work.
func exceptLeaseOf(token any) helix.Predicate {
	return helix.PredOr(helix.PredNot(hasLease()), helix.PredEq(leaseToken, token))
}

// anyLeaseRefuses is the lane's guard for WriteOptions.AnyLeaseRefuses: the
// task has no lease, or its lease ran out. A live lease refuses the write,
// whoever holds it — the rule of a writer with no token of its own (an
// import, the CLI's system token), which can claim nothing.
func anyLeaseRefuses() helix.Predicate {
	return helix.PredOr(helix.PredNot(hasLease()), helix.PredLte(leaseUntil, now()))
}

// leaseGuard is the lease rule of a changed write under o: the lease rule's
// pair, and ok is false when the write carries no rule (a Predicate is never
// nil: laneGuard is the form a lane is written with).
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func leaseGuard(o WriteOptions) (pred helix.Predicate, ok bool) {
	switch {
	case o.AnyLeaseRefuses:
		return anyLeaseRefuses(), true
	case o.ExceptLeaseOf != "":
		return exceptLeaseOf(o.ExceptLeaseOf), true
	}
	return helix.Predicate{}, false
}

// laneGuard is the predicates of a changed write's lane: the ones given —
// the version the read saw — and, when the write carries one, its lease
// rule. An unchanged write is never refused by a lease: it takes none.
//
//	w.When("u", "cn", Of("cn", laneGuard(o, helix.PredEq("version", read))...))
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func laneGuard(o WriteOptions, preds ...helix.Predicate) []helix.Predicate {
	if rule, ok := leaseGuard(o); ok {
		return append(preds, rule)
	}
	return preds
}
