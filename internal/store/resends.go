package store

import "sync/atomic"

// ResendStats is what the write sender saw, since the repository was built:
// a counter of the PROCESS — never a property of a request, and never of the
// graph. A process begins at zero, and a server's numbers are its own: `capsa
// stats` run as a command reports that command's writes, and the admin API's
// `stats` the server's. A resend is invisible in the graph — the request that
// was sent again whole is the one that committed — so this is the only place
// it is counted (step H1j).
type ResendStats struct {
	// Writes is the requests Repo.Send took: one per call, whatever became
	// of it — committed at the first send or at the ninth, refused, or
	// never sent at all (a request that could not be built is not here).
	Writes int64 `json:"writes"`
	// Resends is the sends that followed a transaction conflict — which
	// committed nothing — a request sent again whole. Resends over Writes is
	// the share of extra sends; zero means no two writers met.
	Resends int64 `json:"resends"`
	// Exhausted is the writes that kept answering a conflict to their last
	// attempt and came back as ErrConflict: nothing of them committed, and
	// the caller may send them again.
	Exhausted int64 `json:"exhausted"`
}

// resendCounters is the sender's own: three atomics, safe from several
// goroutines without a lock — a write never waits for its count.
type resendCounters struct {
	writes    atomic.Int64
	resends   atomic.Int64
	exhausted atomic.Int64
}

// Resends is the sender's counters as they are: a snapshot of the process.
func (r *Repo) Resends() ResendStats {
	return ResendStats{
		Writes:    r.resends.writes.Load(),
		Resends:   r.resends.resends.Load(),
		Exhausted: r.resends.exhausted.Load(),
	}
}
