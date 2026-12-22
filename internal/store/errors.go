package store

import (
	"errors"
	"fmt"
)

// The store's answers that name their case: every one is worded completely,
// and a transport answers it as it is or wraps it once. None carries the
// server's own words.

// ErrNotFound is returned for a missing row.
var ErrNotFound = errors.New("capsa: not found")

// ErrVersionConflict marks a write refused because the concept is not at the
// version the caller had read.
var ErrVersionConflict = errors.New("capsa: version conflict")

// ErrLeaseHeld marks a task write refused because another token held the
// lease when the write ran.
var ErrLeaseHeld = errors.New("capsa: the task is held by another token")

// ErrListingMoved marks an asset's write refused because the connection stood at another listing than the
// write named (AssetInput.UnderListing): a reconciliation's gone-write under a listing begun again. Nothing
// of the write landed.
var ErrListingMoved = errors.New("capsa: the connection's listing moved under the write")

// ErrAssetNamed marks a reconciliation's gone-write refused because the asset's row carries the mark of the
// listing the write names (AssetInput.UnderListing): a live change named the file under the listing since the
// selection, so it is not absent. The listing stands where it did; nothing of the write landed.
var ErrAssetNamed = errors.New("capsa: a change named the asset under the listing since the selection")

// ErrAssetMoved marks a bring-back refused (AssetInput.BringBack) because the asset's row is no longer gone with
// the source hash the write read: another write set it since — a change of the file, another replica's
// bring-back — and the hash read before it is never written over what that write wrote. Nothing of the write
// landed.
var ErrAssetMoved = errors.New("capsa: the asset's row was set again since the write read it")

// ErrConflict marks a write that was sent again, the bounded number of times,
// and kept answering a transaction conflict. Nothing of it committed.
var ErrConflict = errors.New("capsa: the write kept conflicting")

// ErrExists marks a creation refused because another already holds what it would take: a bundle's slug
// that stands. It is the tree's one sentinel of that refusal — the service's ErrExists is this value — so a
// door answers the store's refusal as it answers the service's own.
var ErrExists = errors.New("capsa: already exists")

// TakenSlugError says a bundle's creation was refused because a bundle stands under the slug: nothing was
// written. Slug is the one the caller gave: the text names it alone, and nothing of the bundle that holds
// it. The text is kept as it is because a script may read it.
type TakenSlugError struct {
	Slug string
}

func (e *TakenSlugError) Error() string {
	return fmt.Sprintf("create bundle: slug %s is taken", e.Slug)
}

func (e *TakenSlugError) Unwrap() error { return ErrExists }

// UniqueViolationError: a unique index refused a value. Nothing committed,
// and the same request fails again: an unguarded create, a bug in the
// caller. Index is capsa's name of the index.
type UniqueViolationError struct {
	Index string
	Err   error
}

func (e *UniqueViolationError) Error() string {
	return fmt.Sprintf("capsa: the index %s refused a value that is already there: %v", e.Index, e.Err)
}

func (e *UniqueViolationError) Unwrap() error { return e.Err }

// ErrListingBounded marks a listing that met more nodes than maxListing:
// nothing is answered, where a cut page would be wrong.
var ErrListingBounded = errors.New("capsa: the listing is bounded")

// ErrAnalyzeDenied marks a refresh of the search statistics a role may not run: ANALYZE needs the
// table's owner or a member of pg_maintain. The command that called says on stderr what to run as
// the owner and does not fail for it: what it wrote stands.
var ErrAnalyzeDenied = errors.New("capsa: the role may not run ANALYZE on the store's tables")

// VersionConflictError says which version the concept is at instead of the
// one the caller expected. For a concept that does not exist, Stored is 0
// and the error is also ErrNotFound: a transport may answer either. For a
// concept created while the write was on its way, Stored is 1 and the text
// says so.
type VersionConflictError struct {
	Path     string
	Stored   int
	Expected int
	// MustNotExist says the write was a creation only: the text says the
	// concept exists rather than that the version is another one.
	MustNotExist bool
}

func (e *VersionConflictError) Error() string {
	switch {
	case e.Stored == 0:
		return fmt.Sprintf("%v: %s does not exist; expected version %d", ErrVersionConflict, e.Path, e.Expected)
	case e.MustNotExist:
		return fmt.Sprintf("%v: %s exists, at version %d; it was to be created new", ErrVersionConflict, e.Path, e.Stored)
	}
	return fmt.Sprintf("%v: %s is at version %d, not %d", ErrVersionConflict, e.Path, e.Stored, e.Expected)
}

func (e *VersionConflictError) Unwrap() error { return ErrVersionConflict }

// Is makes a conflict on a missing concept answer to ErrNotFound too.
func (e *VersionConflictError) Is(target error) bool {
	return e.Stored == 0 && target == ErrNotFound
}
