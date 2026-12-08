package service

// The options of a write — the audit row, the lease, the bundle, a concept just read — and the expected version of the concept written

import (
	"errors"
	"maps"
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// WriteOption tunes the write of a concept.
type WriteOption func(*writeOptions)

type writeOptions struct {
	// expectedVersion is the version the caller read, when versionChecked:
	// zero then means the concept must not exist yet, any other value must
	// be the stored one.
	expectedVersion int
	versionChecked  bool
	// anyLeaseRefuses is the janitor's rule (store.WriteOptions). It sits
	// beside versionChecked on purpose: the two share one word, and the
	// options travel by value through every write — under gocritic's line.
	anyLeaseRefuses bool
	// action is what the audit row of the write says: "concept.put" unless
	// said otherwise.
	action string
	// exceptLeaseOf is the token a task transition belongs to.
	exceptLeaseOf string
	// detail holds identifiers the audit row adds to its own.
	detail map[string]any
	// derivedFrom is the episodes a write cites (DerivedFrom): distinct ids
	// in id order, behind a pointer — the options travel by value through
	// every write, and stay small (episodes reads them).
	derivedFrom *[]int64
	// resolved is what the caller resolved before the write — the bundle it
	// checked the token against, and what it read of the path — behind a
	// pointer, like derivedFrom: the options stay small. nil: the write
	// resolves both itself.
	resolved *resolved
	// handoff is the note a release leaves with its version (WithHandoff):
	// nil, none. Behind a pointer, like the two above, so the options stay
	// under gocritic's line.
	handoff *string
}

// resolved is a write's knowledge from its caller (inBundle, justRead): the
// write does not look up again what its caller just did.
type resolved struct {
	// bundle is the bundle of the write, resolved and checked against the
	// token, as bundleForWrite does.
	bundle *store.Bundle
	// stored is what the caller read of the path a moment ago — the concept
	// the write overwrites — and read says it was read: nil with read set
	// means the path is free, not unknown. The write's first decision is made
	// on it, not on a read of its own. A retried write reads again, so a
	// pre-read that went stale is answered by the write's own condition,
	// never written over.
	stored *store.Concept
	read   bool
}

// episodes is the ids a write cites, nil for none.
func (o *writeOptions) episodes() []int64 {
	if o.derivedFrom == nil {
		return nil
	}
	return *o.derivedFrom
}

// ExpectVersion makes the write conditional on the concept's version, the
// way an agent read it: n == 0 creates only — a concept that is already
// there is refused — and any other n must be the stored version. Without
// the option nothing is checked. A refused write stores nothing
// (ErrVersionConflict; StoredVersion reads the two versions out of the
// error). The check is made in the transaction of the write itself, under
// the row lock: two writers that read the same version cannot both pass,
// and two creators of one path cannot both create it.
func ExpectVersion(n int) WriteOption {
	return func(o *writeOptions) { o.expectedVersion, o.versionChecked = n, true }
}

// MustNotExist is ExpectVersion(0), spelled out: the write creates the
// concept and is refused when a concept of that path is already there.
func MustNotExist() WriteOption { return ExpectVersion(0) }

// ErrInvalidVersion marks an expected version that makes no sense where it
// was given: negative, or "must not exist" on a write that needs the
// concept.
var ErrInvalidVersion = errors.New("capsa: invalid expected_version")

// auditAs records the write under another action (an edit or a deprecation
// is not a put), with identifiers to add to its detail.
func auditAs(action string, detail map[string]any) WriteOption {
	return func(o *writeOptions) { o.action, o.detail = action, detail }
}

// holdingLease is the write of a task transition by its holder: it is refused
// (store.ErrLeaseHeld) when another token holds the lease of the concept.
func holdingLease(tokenID string) WriteOption {
	return func(o *writeOptions) { o.exceptLeaseOf = tokenID }
}

// WithHandoff is a task's transition that leaves a handoff: the text is a
// note of the task's journal, written in the same request as the write —
// under the write's own guards, the version read and the lease — so the next
// holder reads it in the claim and a refused write leaves no note. An empty
// text is none. The write answers the note in its result.
func WithHandoff(text string) WriteOption {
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

// inBundle is a write whose bundle the caller resolved and checked the token
// against: the write goes into it without a lookup of its own. A draft — no
// request has stored it — still asks the store whether it stands by now.
func inBundle(b *store.Bundle) WriteOption {
	return func(o *writeOptions) { o.handed().bundle = b }
}

// justRead is a write that follows the caller's own read of the path: what
// the caller saw — the concept, or nil when the path is free — is the
// write's pre-read, the first round alone (resolved.stored).
func justRead(c *store.Concept) WriteOption {
	return func(o *writeOptions) {
		r := o.handed()
		r.stored, r.read = c, true
	}
}

// handed is the options' record of what the caller handed the write
// (inBundle, justRead), made on first use.
func (o *writeOptions) handed() *resolved {
	if o.resolved == nil {
		o.resolved = &resolved{}
	}
	return o.resolved
}

func writeOpts(opts []WriteOption) writeOptions {
	o := writeOptions{action: "concept.put"}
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

// storeOptions is the repository's view of the options of a write. The audit
// row's detail carries the episodes a write cites, beside what the write
// itself adds: identifiers, never a text.
func (o *writeOptions) storeOptions(tok *store.Token) store.WriteOptions {
	detail := o.detail
	if o.derivedFrom != nil {
		detail = make(map[string]any, len(o.detail)+1)
		maps.Copy(detail, o.detail)
		detail["episodes"] = *o.derivedFrom
	}
	so := store.WriteOptions{
		ExpectedVersion: o.expectedVersion, MustNotExist: o.versionChecked && o.expectedVersion == 0,
		ExceptLeaseOf: o.exceptLeaseOf, AnyLeaseRefuses: o.anyLeaseRefuses,
		Audit: &store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: o.action, Extra: detail},
	}
	if o.handoff != nil {
		so.Handoff = *o.handoff
	}
	return so
}

// ErrVersionConflict marks a write refused because the concept is at another
// version than the caller expected, or does not exist yet.
var ErrVersionConflict = store.ErrVersionConflict

// StoredVersion returns the stored and the expected version of a version
// conflict, and whether err is one. The stored version is 0 for a concept
// that does not exist.
func StoredVersion(err error) (stored, expected int, ok bool) {
	if conflict, ok := errors.AsType[*store.VersionConflictError](err); ok {
		return conflict.Stored, conflict.Expected, true
	}
	return 0, 0, false
}

// orExpected is the version a read-modify-write makes its write conditional
// on: the caller's, or the version the service itself read when the caller
// gave none — so that a deprecation or an edit never overwrites a change
// that landed between its own read and its write.
func orExpected(opts []WriteOption, read int) []WriteOption {
	if writeOpts(opts).versionChecked {
		return opts
	}
	return append(slices.Clone(opts), ExpectVersion(read))
}
