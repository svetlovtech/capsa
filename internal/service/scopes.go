package service

// The token's scopes and its bundle restriction, checked in the service itself, so that no transport bypasses them

import (
	"context"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// visible is the token's bundle restriction against a stored bundle, on a read and on a write
// alike: a bundle the token may not touch answers "not found", exactly like an unknown one — the
// difference would tell that it exists.
func visible(tok *store.Token, b *store.Bundle) error {
	if !tok.AllowsBundle(b.ID) {
		return fmt.Errorf("%w: %s", ErrNoBundle, b.Slug)
	}
	return nil
}

// BundleForRow is the bundle a slug names, for a token: the store's row — the id a write names — read once by
// the slug, never through the listing. An unknown slug and a bundle outside the token's restriction answer
// ErrNoBundle alike (visible). It is a door's one read of a bundle a route names: before a write, at the door of
// an owner's line, and under the sdk's BundleFor, which is this read's face to a plugin. A read whose method
// takes the token asks visible itself, and the door reads nothing before it.
func (s *Service) BundleForRow(ctx context.Context, tok *store.Token, slug string) (*store.Bundle, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	return b, nil
}

// mayWrite is the service's own check of the write scope: refused before
// anything is created. `admin` may write: the admin API stores concepts and
// moves tasks through the service with its token.
func mayWrite(tok *store.Token) error {
	if tok.HasScope(store.ScopeWrite) || tok.HasScope(store.ScopeAdmin) {
		return nil
	}
	return &policyError{
		reason: fmt.Sprintf("this token (%s) has no %q scope", tok.Name, store.ScopeWrite),
		cause:  ErrForbidden,
	}
}

// policyError is a refusal in its own words. ErrForbidden's text names the bundle and blames the
// token; a refusal by scope, or by the bundle's policy, says what was refused and the way, and
// nothing else. cause is what a transport maps to its response: ErrForbidden, or a sentinel
// wrapped with it.
type policyError struct {
	reason string // the sentence a client reads, after "capsa: "
	cause  error
}

func (e *policyError) Error() string { return "capsa: " + e.reason }

// Unwrap makes the refusal its cause to errors.Is.
func (e *policyError) Unwrap() error { return e.cause }

// ErrReadOnly marks a write refused by its bundle's policy: x-capsa-write is read_only in the
// manifest, and only the import writes the bundle. It is ErrForbidden too, so the admin API
// answers 403.
var ErrReadOnly = fmt.Errorf("%w: bundle is read-only", ErrForbidden)

// writable is the bundle's policy beside mayWrite: a read-only bundle is written by the import
// alone. A draft has no manifest and is writable.
func writable(b *store.Bundle) error {
	if bundleManifest(b).ReadOnly() {
		return &policyError{
			reason: fmt.Sprintf("bundle %s is read-only (x-capsa-write: read_only in its manifest): only capsa import writes it; change the bundle's files and import them", b.Slug),
			cause:  ErrReadOnly,
		}
	}
	return nil
}

// systemToken stands in for a caller that is the process itself: the CLI,
// which holds the database and may write anything.
func systemToken(name string) *store.Token {
	return &store.Token{Name: name, Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
}
