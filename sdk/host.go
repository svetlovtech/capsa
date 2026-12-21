package sdk

import (
	"context"

	"github.com/svetlovtech/capsa/okf"
)

// Host is what the core offers a plugin. The service implements it; a plugin
// consumes it and never the store. The composition root hands it to a plugin
// at its construction. Each method names the invariant that stays the core's.
type Host interface {
	// Put is the one write: one transaction, the lease rule by the type's
	// Leased, the expected version, the audit row as the request's last entry.
	// A refused write writes no row. The concept is stored by its file — ID
	// names the path and Content the file as written — through the one write
	// path every door takes.
	Put(ctx context.Context, c Caller, b Bundle, concept okf.Concept, o WriteOptions) (WriteResult, error)
	// BundleFor answers the bundle a slug names under the caller's restriction:
	// an unknown bundle and a foreign one answer alike (ErrNoBundle).
	BundleFor(ctx context.Context, c Caller, slug string) (Bundle, error)
	// FilterFor is the search's filter under the caller's restriction. A plugin
	// narrows it and never widens it: BundleIDs are the token's alone.
	FilterFor(c Caller) Filter
	// Audit writes the one best-effort row: identifiers only, never a text.
	Audit(ctx context.Context, c Caller, action, bundleID, path string, detail Detail)
	// Embed is the configured provider; nil when none is.
	Embed() Embedder
	// Wake tells the change feed's reader that something changed, never what.
	Wake()
	// Fit says whether an answer stands under the byte budget.
	Fit(v any) bool
}

// Hosted is how a plugin takes the Host the composition root hands it: called once for every
// registered extension that has it, before the first request. A plugin may take the Host at its
// construction instead — then it does not implement this, and nothing is called.
type Hosted interface {
	UseHost(h Host)
}
