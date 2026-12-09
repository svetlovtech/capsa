// Package feedsignal is the wake of the change feed's reader. The event
// streams (docs/mcp.md §6a) are fed by one reader a process: on a wake or on
// its tick it reads the feed once, from its cursor to the head, and hands the
// rows to every open stream — one read a write, whatever the count of streams.
// A write that commits its audit row pings; a wake says that something changed
// and never what: the rows are read from the feed, under each token's own
// restriction, as on every read.
package feedsignal

// Signal is one process's wake: a latch that holds at most one. Pings that
// come while one waits are one wake, because the reader reads to the head each
// time and finds every row; a ping that comes while the reader reads is kept
// for the read after it, so nothing waits for the next tick.
type Signal struct {
	wake chan struct{}
}

// New returns a Signal nobody has pinged.
func New() *Signal {
	return &Signal{wake: make(chan struct{}, 1)}
}

// Ping wakes the reader, now or as soon as it waits. A nil Signal is nobody's:
// a process without a reader (a command of the CLI) pings it and nothing
// happens.
func (s *Signal) Ping() {
	if s == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default: // one is waiting already: the reader reads to the head
	}
}

// Wake is the channel the reader waits on beside its tick: it yields once a
// ping is pending, and then is empty until the next. A nil Signal's never
// yields: the tick alone wakes that reader.
func (s *Signal) Wake() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.wake
}
