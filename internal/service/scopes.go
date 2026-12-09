package service

// The token's scopes and its bundle restriction, checked in the service itself, so that no transport bypasses them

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
// "not found", exactly like an unknown one — the difference would tell that
// it exists.
func visible(tok *store.Token, b *store.Bundle) error {
	if !tok.AllowsBundle(b.ID) {
		return fmt.Errorf("%w: %s", ErrNoBundle, b.Slug)
	}
	return nil
}

// mayWrite is the service's own check of the write scope: refused before
// anything is created. `admin` may write: the admin API stores concepts and
// moves tasks through the service with its token.
func mayWrite(tok *store.Token) error {
	if tok.HasScope(store.ScopeWrite) || tok.HasScope(store.ScopeAdmin) {
		return nil
	}
	return forbiddenByScope("this token (%s) has no %q scope", tok.Name, store.ScopeWrite)
}

// forbiddenByScope is a refusal by scope: ErrForbidden to the layers that map
// an error to a response, and its own words to the caller. ErrForbidden's
// text names the bundle, which is one refusal among several: wrapped with
// it, a token without a scope was answered with the bundle's refusal. The
// scope refusals say the scope and nothing else.
func forbiddenByScope(format string, args ...any) error {
	return &scopeError{reason: fmt.Sprintf(format, args...)}
}

// scopeError is what forbiddenByScope returns.
type scopeError struct{ reason string }

func (e *scopeError) Error() string { return "capsa: " + e.reason }

// Unwrap makes the refusal ErrForbidden to errors.Is.
func (e *scopeError) Unwrap() error { return ErrForbidden }

// ErrReadOnly marks a write refused by its bundle's policy: x-capsa-write is read_only in the
// manifest, and only the import writes the bundle. It is ErrForbidden too, so the admin API
// answers 403.
var ErrReadOnly = fmt.Errorf("%w: bundle is read-only", ErrForbidden)

// readOnlyError is what writable answers: the policy and the way, in its own words. ErrForbidden's
// text blames the token, and this refusal is the bundle's.
type readOnlyError struct{ slug string }

func (e *readOnlyError) Error() string {
	return fmt.Sprintf("capsa: bundle %s is read-only (x-capsa-write: read_only in its manifest): only capsa import writes it; change the bundle's files and import them", e.slug)
}

// Unwrap makes the refusal ErrReadOnly, and through it ErrForbidden.
func (e *readOnlyError) Unwrap() error { return ErrReadOnly }

// writable is the bundle's policy beside mayWrite: a read-only bundle is written by the import
// alone. A draft has no manifest and is writable.
func writable(b *store.Bundle) error {
	if bundleManifest(b).ReadOnly() {
		return &readOnlyError{slug: b.Slug}
	}
	return nil
}

// systemToken stands in for a caller that is the process itself: the CLI,
// which holds the database and may write anything.
func systemToken(name string) *store.Token {
	return &store.Token{Name: name, Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
}
