package service

// The token's scopes and its bundle restriction, checked in the service itself, so that no door bypasses them

import (
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// allowed checks a token's bundle restriction against a bundle for a write.
func allowed(tok *store.Token, b *store.Bundle) error {
	if !tok.AllowsBundle(b.ID) {
		return fmt.Errorf("%w: %s", ErrForbidden, b.Slug)
	}
	return nil
}

// visible is allowed for a read: a bundle the token may not read answers
// "not found", exactly like an unknown one — the difference between the two
// would tell that it exists.
func visible(tok *store.Token, b *store.Bundle) error {
	if !tok.AllowsBundle(b.ID) {
		return fmt.Errorf("%w: %s", ErrNoBundle, b.Slug)
	}
	return nil
}

// mayWrite is the service's own check of the write scope, so that no
// transport can bypass it. The bearer layer and the tool handlers check what
// a route needs; a write through any other door — a new admin route, the
// stdio server — is refused here as well, and refused before anything is
// created. `admin` may write: the admin API stores concepts and moves tasks
// through the service with its token.
func mayWrite(tok *store.Token) error {
	if tok.HasScope(store.ScopeWrite) || tok.HasScope(store.ScopeAdmin) {
		return nil
	}
	return forbiddenByScope("this token (%s) has no %q scope", tok.Name, store.ScopeWrite)
}

// forbiddenByScope is a refusal by scope: ErrForbidden to the layers that map
// an error to a response — 403 on the admin API, the bearer gate — and its own
// words to the caller. ErrForbidden's text names the bundle, which is one
// refusal among several: wrapped with it, a token without a scope was
// answered "token may not access this bundle: this token (x) has no "write"
// scope", and a write token that added a `verified` event likewise
// (2026-12-03). The scope refusals say the scope and nothing else.
func forbiddenByScope(format string, args ...any) error {
	return &scopeError{reason: fmt.Sprintf(format, args...)}
}

// scopeError is what forbiddenByScope returns.
type scopeError struct{ reason string }

func (e *scopeError) Error() string { return "capsa: " + e.reason }

// Unwrap makes the refusal ErrForbidden to errors.Is.
func (e *scopeError) Unwrap() error { return ErrForbidden }

// systemToken stands in for a caller that is the process itself: the CLI,
// which holds the database and may write anything.
func systemToken(name string) *store.Token {
	return &store.Token{Name: name, Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
}
