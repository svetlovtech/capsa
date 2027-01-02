package service

import (
	"errors"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// WriteOption tunes the write of a concept.
type WriteOption func(*writeOptions)

type writeOptions struct {
	// expectedVersion is the version the caller read, when versionChecked:
	// zero then means the concept must not exist yet, any other value must be the stored one.
	expectedVersion int
	versionChecked  bool
	// anyLeaseRefuses is the janitor's rule (store.WriteOptions). It sits
	// beside versionChecked on purpose: the two share one word, and the
	// options travel by value through every write — under gocritic's line.
	anyLeaseRefuses bool
	// action is what the audit row of the write says: "concept.put" unless said otherwise.
	action string
	// exceptLeaseOf is the token a task transition belongs to.
	exceptLeaseOf string
	// detail holds identifiers the audit row adds to its own.
	detail map[string]any
	// resolved is what the caller resolved before the write — the bundle, and what it read of the path;
	// nil, the write resolves both itself.
	resolved *resolved
	// handoff is the note a release leaves with its version (withHandoff); nil, none.
	handoff *string
	// keepGeneration is the write that changes the frontmatter alone (keepingGeneration): its body is the stored
	// one's, and the generation stands.
	keepGeneration bool
	// noIndex is a write that indexes nothing itself: its pending chunks stay for the worker (leavingChunks).
	noIndex bool
	// taskFields is the write of a task tool that owns a task's fields (owningTaskFields): the addressee's rule on
	// the receipt is not asked of it.
	taskFields bool
}

// resolved is a write's knowledge from its caller (inBundle, justRead): the write does not look up again what its caller just did.
type resolved struct {
	// bundle is the bundle of the write, resolved and checked against the token.
	bundle *store.Bundle
	// stored is what the caller read of the path a moment ago, and read says it was read: nil with read
	// set means the path is free, not unknown. A pre-read that went stale is answered by the write's own condition.
	stored *store.Concept
	read   bool
}

// ExpectVersion makes the write conditional on the concept's version, the way an agent read it:
// n == 0 creates only, and any other n must be the stored version. Without the option nothing is checked.
// A refused write stores nothing (ErrVersionConflict; StoredVersion reads the two versions out of the error).
// A concept in the trash answers as an unknown one: with n above 0, a write that names the version it was deleted
// at is refused as over a concept that does not exist — the same error, ErrNotFound too — and the concept stays in
// the trash; a version that differs is the conflict of a live concept. Without the option, a write of its path
// makes it live again.
func ExpectVersion(n int) WriteOption {
	return func(o *writeOptions) { o.expectedVersion, o.versionChecked = n, true }
}

// MustNotExist is ExpectVersion(0): the write creates the concept and is refused when a concept of that path is already there.
func MustNotExist() WriteOption { return ExpectVersion(0) }

// ErrInvalidVersion marks an expected version that makes no sense where it
// was given: negative, or "must not exist" on a write that needs the concept.
var ErrInvalidVersion = errors.New("capsa: invalid expected_version")

// auditAs records the write under another action (an edit or a deprecation is not a put), with identifiers to add to its detail.
func auditAs(action string, detail map[string]any) WriteOption {
	return func(o *writeOptions) { o.action, o.detail = action, detail }
}

// holdingLease is the write of a task transition by its holder: it is refused (store.ErrLeaseHeld) when another token holds the lease of the concept.
func holdingLease(tokenID string) WriteOption {
	return func(o *writeOptions) { o.exceptLeaseOf = tokenID }
}

// WithHandoff is a task's transition that leaves a handoff: the text is a note of the task's journal,
// written in the same request as the write — under its own guards, the version read and the lease. An
// empty text is none.
func withHandoff(text string) WriteOption {
	return func(o *writeOptions) {
		if text != "" {
			o.handoff = &text
		}
	}
}

// asJanitor is the janitor's write: refused while any lease sits on the task.
func asJanitor() WriteOption {
	return func(o *writeOptions) { o.anyLeaseRefuses = true }
}

// owningTaskFields is the write of a task tool through the whole file, which owns the task's fields: the
// addressee's rule on the receipt (mayWriteReceipt) is not asked of it — an assign clears a receipt by its own
// rule. The lease's rule stands as for every write.
func owningTaskFields() WriteOption {
	return func(o *writeOptions) { o.taskFields = true }
}

// inBundle is a write whose bundle the caller resolved and checked the token against: the write goes
// into it without a lookup of its own. A draft still asks the store whether it stands by now.
func inBundle(b *store.Bundle) WriteOption {
	return func(o *writeOptions) { o.handed().bundle = b }
}

// keepingGeneration is a write that changes the frontmatter alone and keeps the text under the badge as the stored one
// has it: no generation is stamped, and a `verified` event it writes is current. A body that differs from the stored
// one's is stamped as every write's is.
func keepingGeneration() WriteOption {
	return func(o *writeOptions) { o.keepGeneration = true }
}

// justRead is a write that follows the caller's own read of the path: what the caller saw is the
// write's pre-read (resolved.stored).
func justRead(c *store.Concept) WriteOption {
	return func(o *writeOptions) {
		r := o.handed()
		r.stored, r.read = c, true
	}
}

// handed is the options' record of what the caller handed the write (inBundle, justRead), made on first use.
func (o *writeOptions) handed() *resolved {
	if o.resolved == nil {
		o.resolved = &resolved{}
	}
	return o.resolved
}

// leavingChunks is a write that indexes nothing itself: its pending chunks stay for the worker. A
// confirmation is one — its body is the stored one's, and it promises that no model is called.
func leavingChunks() WriteOption {
	return func(o *writeOptions) { o.noIndex = true }
}

func writeOpts(opts []WriteOption) writeOptions {
	o := writeOptions{action: store.ActionConceptPut}
	for _, opt := range opts {
		opt(&o)
	}
	if o.versionChecked {
		if o.detail == nil {
			o.detail = map[string]any{}
		}
		o.detail["expected_version"] = o.expectedVersion
	}
	return o
}

// storeOptions is the repository's view of the options of a write; the audit row's detail carries
// identifiers, never a text.
func (o *writeOptions) storeOptions(tok *store.Token) store.WriteOptions {
	detail := o.detail
	so := store.WriteOptions{
		ExpectedVersion: o.expectedVersion, MustNotExist: o.versionChecked && o.expectedVersion == 0,
		// The caller's own n: a concept put in the trash since it read is not the one it names, and the store
		// refuses the write as over one that is not there. Absent, the write meets the trash as it always did.
		RefusesTrashed: o.versionChecked && o.expectedVersion > 0,
		ExceptLeaseOf:  o.exceptLeaseOf, AnyLeaseRefuses: o.anyLeaseRefuses,
		Audit: &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: o.action, Extra: detail},
	}
	if o.handoff != nil {
		so.Handoff = *o.handoff
	}
	return so
}

// StoredVersion returns the stored and the expected version of a version
// conflict, and whether err is one. The stored version is 0 for a concept that does not exist.
func StoredVersion(err error) (stored, expected int, ok bool) {
	if conflict, ok := errors.AsType[*store.VersionConflictError](err); ok {
		return conflict.Stored, conflict.Expected, true
	}
	return 0, 0, false
}

// orExpected is the version a read-modify-write makes its write conditional on: the caller's, or the
// version the service itself read when the caller gave none, so that an edit never overwrites a change
// that landed between its own read and its write.
func orExpected(opts []WriteOption, read int) []WriteOption {
	if writeOpts(opts).versionChecked {
		return opts
	}
	return append(slices.Clone(opts), ExpectVersion(read))
}
