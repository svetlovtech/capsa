package store

import (
	"errors"
	"regexp"
)

// Claimant is who takes a lease: the holder — a free name, the token's
// unless the caller passes one — and beside it the session, the harness and
// the machine the board names. Each of the three is an identifier —
// [A-Za-z0-9._@:-], 1 to 100 characters — or the claim is refused
// (ErrBadClaimant); an empty one is absent on the task's node, and unknown
// in a view — never guessed. The `@` is the transport's own form of a
// harness, `clientInfo.name@version`.
//
// It is a claim's input, never JSON: every field opts out of the shape rule.
type Claimant struct {
	Holder  string `json:"-"`
	Session string `json:"-"`
	Harness string `json:"-"`
	Machine string `json:"-"`
}

// ErrBadClaimant refuses an identifier of a claim outside its grammar.
var ErrBadClaimant = errors.New("capsa: a lease identifier is not [A-Za-z0-9._@:-]{1,100}")

// identGrammar is the grammar of the lease's three identifiers: they are
// shown in listings, so they are identifiers, never content (rule 1).
var identGrammar = regexp.MustCompile(`^[A-Za-z0-9._@:-]{1,100}$`)

// ValidLeaseIdent says whether s may be one of the three: empty (absent) or
// inside the grammar. The transports and the service sieve a source's value
// with it before it reaches a claim.
func ValidLeaseIdent(s string) bool { return s == "" || identGrammar.MatchString(s) }
