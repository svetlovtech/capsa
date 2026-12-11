package store

// The write's options are part of the interface's signatures. On PostgreSQL
// a statement is durable when its call answers and is sent once, so the
// options change nothing there; they stay so a caller's words do not change
// with the store behind it.

// SendOption changes how one write is sent.
type SendOption func(*sendOptions)

// sendOptions is what an option may change. Nothing today: on PostgreSQL
// every statement is awaited.
type sendOptions struct{}

// Unawaited marks a write of a sequence before its last. On PostgreSQL the
// statement behind every call commits before it answers, so this is a word
// the caller keeps, not a question the store asks.
func Unawaited() SendOption {
	return func(*sendOptions) {}
}

// ResendStats is what the write sender saw since the repository was built: a
// counter of the PROCESS, never a property of a request. A resend is invisible
// to the caller, so this is the only place it is counted.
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
