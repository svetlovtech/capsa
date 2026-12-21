// Package sdk is the contract between capsa's core and its plugins: the types
// that cross the boundary, and nothing of the implementation. A plugin
// implements Extension and consumes Host; every other contribution — tools,
// routes, a pass of the worker, a setting — is an optional interface,
// declared by the door that mounts it and asserted by type
// (docs/plugins-contract.md). The package imports okf and the standard
// library alone, and a test holds it to that: the day it becomes a module of
// its own, no type moves.
package sdk

// Extension is what a plugin implements: one method, and it stays one. Every
// other contribution is an optional interface, declared by the door that
// mounts it (docs/plugins-contract.md §1.3). A required method is a promise
// to every plugin at once — the next contribution kind would break them all.
type Extension interface {
	// Rules are the types the plugin brings, as data. The registry holds them
	// from the start; the search, the listings and the write read them
	// whichever way the plugin is set. Nil from a plugin with no type.
	Rules() []TypeRule
}

// TypeRule is a type's rule in the domain, as data.
type TypeRule struct {
	// Type is the OKF type the plugin brings, as a file names it.
	Type string
	// Statuses are the statuses a concept of the type stands at.
	Statuses []string
	// Current says whether its concepts are current knowledge: false — no
	// search, no default listing.
	Current bool
	// Leased says a concept of the type carries the lease: its write takes
	// the lease rule.
	Leased bool
}
