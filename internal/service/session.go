package service

// A session of the console: the token a cookie carries, resolved on every request
// to what the admin API admits, and ended when its TTL has passed.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

const (
	// DefaultSessionTTL is a session's length: twelve hours, absolute — the cookie is not renewed by use.
	DefaultSessionTTL = 12 * time.Hour

	sessionJanitor = 256
)

// newSessionToken makes what the cookie carries: 32 random bytes, base64url.
func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SessionToken resolves what a cookie carries into the token the admin API admits: ONE read, on the
// server's clock. The token is named by the session's user as the session carries it — the login. A route
// naming no base, it is the union of the member's grants; SessionOn is the read a route's own base narrows.
// A test's seam: no route reads it — the product's read is SessionOn — and a test of another package does, so
// it stays exported.
func (c *console) SessionToken(ctx context.Context, token string) (*store.Token, error) {
	tok, _, err := c.SessionOn(ctx, token, "")
	return tok, err
}

// SessionToken is the console's method, reached through the service.
func (s *Service) SessionToken(ctx context.Context, token string) (*store.Token, error) {
	return s.console.SessionToken(ctx, token)
}

// SessionOn resolves what a cookie carries for a request: ONE read, on the server's clock — the token the
// admin API admits and the session it was built from. The token is built with the route's base in view. A
// route naming a base (slug, from its path) gets the member's level on that base: the scopes of the level over
// that base alone, and ErrNoBundle when the member is not given it — as an unknown base is, so the token
// learns no slug it was not given. A route naming none gets the union: read always, write when some grant is
// at write or owner, over the granted bases. The token carries the
// caller's tool groups — the grant's on a route naming a base, what the grants share on one naming none, every
// group for an admin — and HoldsGroup is the door that holds them to a route's. An admin's session is the admin scope over every base, whatever
// the route names. Read at every request, so a level or the groups changed are seen at the next one.
func (c *console) SessionOn(ctx context.Context, token, slug string) (*store.Token, *store.Session, error) {
	const op = "session"
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil, store.ErrNotFound
	}
	sess, err := c.svc.repo.GetSession(ctx, hashToken(token))
	if err != nil {
		return nil, nil, wrap(op, err)
	}
	if sess.Role == store.RoleUser && len(sess.Grants) == 0 {
		return nil, nil, wrap(op, store.ErrUserDisabled) // closed out: an empty list is every bundle, and is never one
	}
	tok := sessionToken(sess)
	if slug != "" {
		tok, err = tokenOn(tok, sess, slug)
		if err != nil {
			return nil, nil, err
		}
	}
	return tok, sess, nil
}

// SessionOn is the console's method, reached through the service.
func (s *Service) SessionOn(ctx context.Context, token, slug string) (*store.Token, *store.Session, error) {
	return s.console.SessionOn(ctx, token, slug)
}

// tokenOn narrows a session's token to the base a route names: the member's level and the grant's tool groups
// on it, over that base alone. An admin's token stands as it is: every base is theirs, and every group.
func tokenOn(tok *store.Token, sess *store.Session, slug string) (*store.Token, error) {
	if tok.HasScope(store.ScopeAdmin) {
		return tok, nil
	}
	for _, g := range sess.Grants {
		if g.Slug != slug {
			continue
		}
		tok.Scopes, tok.AllBundles, tok.BundleIDs = scopesOfLevel(g.Level), false, []string{g.ID}
		tok.ToolGroups = nil // every group, where the grant names none
		if len(g.Groups) > 0 {
			tok.ToolGroups = g.Groups
		}
		return tok, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrNoBundle, slug)
}

// scopesOfLevel is what a level lets a member do on a base, in the names of the scopes: read at read; read
// and write at write and at owner.
func scopesOfLevel(level string) []string {
	switch level {
	case store.LevelWrite, store.LevelOwner:
		return []string{store.ScopeRead, store.ScopeWrite}
	default:
		return []string{store.ScopeRead}
	}
}

// groupsShared is what the grants of a session share, for a route that names no base: a group every grant
// gives. A grant that names none gives every group on its base, so it limits nothing and takes nothing
// from the answer; where every grant names none, the answer is nil, every group. One grant narrowed is
// enough: a token that reached every group beside it would reach a group that grant withholds. The grants
// are met as holdsGroup reads them, never by their names alone: a list narrowed to core gives no memory,
// so where one grant in view is, the meet names core and gives no memory; where every grant gives memory
// and they share no other name, the answer is memory by name. It is never an empty list: at the HTTP door
// an empty list is none but memory, and in a catalog every group of the installation.
func groupsShared(grants []store.Grant) []string {
	var out []string
	narrowed := false
	for _, g := range grants {
		if len(g.Groups) == 0 {
			continue
		}
		narrowed = narrowed || !holdsGroup(g.Groups, groupMemory)
		if out == nil {
			out = slices.Clone(g.Groups)
			continue
		}
		out = slices.DeleteFunc(out, func(name string) bool { return !slices.Contains(g.Groups, name) })
	}
	if out == nil {
		if len(grants) == 0 {
			return []string{groupMemory}
		}
		return nil
	}
	if len(out) > 0 && (!narrowed || slices.Contains(out, groupCore)) {
		return out // read as it stands: the names every grant gives, and memory where none is narrowed
	}
	if len(out) == 0 && !narrowed {
		return []string{groupMemory}
	}
	return append([]string{groupCore}, out...)
}

// sessionToken is what a session's cookie becomes — the session is a token, read with the user's grants at
// every request. An admin's: the admin scope alone and no bundle restriction, and every group. A user's: the
// read and write scopes over the user's bundles alone, and no admin — every check that holds for a
// bundle-restricted token holds for it — with the tool groups the grants share. Its id is the session's, so a task a session claims is held by that session. It is named
// `user:<login>` when the session carries its user's login and `user:<uuid>` when it does not: the
// absence of the property is the default.
func sessionToken(sess *store.Session) *store.Token {
	name := "user:" + sess.UserID
	if sess.UserLogin != "" {
		name = "user:" + sess.UserLogin
	}
	tok := &store.Token{
		ID: sess.ID, Name: name, Prefix: "session", CreatedAt: sess.CreatedAt,
		Scopes: []string{store.ScopeAdmin}, AllBundles: true,
	}
	if sess.Role == store.RoleUser {
		ids := make([]string, 0, len(sess.Grants))
		scopes := []string{store.ScopeRead}
		for _, g := range sess.Grants {
			ids = append(ids, g.ID)
			if g.Level != store.LevelRead {
				scopes = []string{store.ScopeRead, store.ScopeWrite}
			}
		}
		tok.Scopes, tok.AllBundles, tok.BundleIDs, tok.ToolGroups = scopes, false, ids, groupsShared(sess.Grants)
	}
	return tok
}

// HoldsGroup is the door of the tool groups on the HTTP API — the one for a bearer token and for a session:
// whether the caller may use a route of the group. memory is never refused: a caller that holds a base reads
// it. Another group is held when the installation's groups and the caller's own — a token's ToolGroups, the
// groups of a session's grant — both name it: a grant may name a group CAPSA_TOOLS leaves out, and at the door
// it is as a token's, which is shown no tool of a group the installation has off. A caller's own list that is
// empty is every group of the installation. A route of no group — the console's own — refuses nobody.
func (c *console) HoldsGroup(tok *store.Token, group string) bool {
	if group == "" || group == groupMemory {
		return true
	}
	if !holdsGroup(c.svc.ToolGroups(), group) {
		return false
	}
	if tok == nil || tok.ToolGroups == nil {
		return true
	}
	return holdsGroup(tok.ToolGroups, group)
}

// HoldsGroup is the console's method, reached through the service.
func (s *Service) HoldsGroup(tok *store.Token, group string) bool {
	return s.console.HoldsGroup(tok, group)
}

// holdsGroup says whether a list of groups names group: a list that holds memory holds core, and memory is in
// every list but the one narrowed to core.
func holdsGroup(list []string, group string) bool {
	memory := slices.Contains(list, groupMemory) || !slices.Contains(list, groupCore)
	switch group {
	case groupMemory:
		return memory
	case groupCore:
		return memory || slices.Contains(list, groupCore)
	}
	return slices.Contains(list, group)
}

// UserOfSession answers the user a session's token belongs to, for `GET /api/admin/me`.
func (c *console) UserOfSession(ctx context.Context, token string) (*store.User, error) {
	sess, err := c.svc.repo.GetSession(ctx, hashToken(strings.TrimSpace(token)))
	if err != nil {
		return nil, wrap("session", err)
	}
	return c.publicUser(ctx, sess.UserID)
}

// UserOfSession is the console's method, reached through the service.
func (s *Service) UserOfSession(ctx context.Context, token string) (*store.User, error) {
	return s.console.UserOfSession(ctx, token)
}

// Logout ends the session a token carries, with its audit row `session.logout` in the request that
// deletes it. A token that is unknown is ErrNotFound; one whose session ran out is removed, with no row.
func (c *console) Logout(ctx context.Context, token string) error {
	const op = "logout"
	hash := hashToken(strings.TrimSpace(token))
	sess, err := c.svc.repo.GetSession(ctx, hash)
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrUserDisabled):
		return wrap(op, c.svc.repo.DeleteSession(ctx, hash, nil))
	case err != nil:
		return wrap(op, err)
	}
	// The row names the user as the login's row does — by its login.
	u, err := c.svc.repo.GetUser(ctx, sess.UserID)
	if err != nil {
		return wrap(op, err)
	}
	return wrap(op, c.svc.repo.DeleteSession(ctx, hash, &store.AuditRow{Actor: userActor(u), Action: store.ActionSessionLogout}))
}

// Logout is the console's method, reached through the service.
func (s *Service) Logout(ctx context.Context, token string) error {
	return s.console.Logout(ctx, token)
}
