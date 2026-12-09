package store

import "sync/atomic"

// ResendStats is what the write sender saw since the repository was built: a
// counter of the PROCESS, never a property of a request or of the graph. A
// resend is invisible in the graph, so this is the only place it is counted.
type ResendStats struct {
	// Writes is the requests Repo.Send took, whatever became of them; a request
	// that could not be built is not here.
	Writes int64 `json:"writes"`
	// Resends is the sends that followed a transaction conflict, which committed
	// nothing. Over Writes it is the share of extra sends.
	Resends int64 `json:"resends"`
	// Exhausted is the writes that kept answering a conflict to their last
	// attempt and came back as ErrConflict: nothing of them committed.
	Exhausted int64 `json:"exhausted"`
}

// resendCounters is the sender's own: three atomics, so a write never waits
// for its count.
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
