package service

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Who may make a token for whom. A token made for an account is never above it: the mint asks that the
// account holds each scope, base and tool group the token names, before anything is written, and the cut
// of a request (token_account.go) holds it there afterwards.

// MintRequest is a token as asked for. For is the login of the account it is made for: empty is oneself for
// a session, and the installation's — an administrator's alone — for the command line and a bearer.
type MintRequest struct {
	For       string
	Name      string
	Scopes    []string
	Bundles   []string
	Tools     []string
	ExpiresAt *time.Time
}

// MintToken makes a token under the ruling:
//   - anyone for themselves, a session's, within their own rights;
//   - an owner for a member of their base at read or at write: the token is restricted to the bases named,
//     each one the minter owns, and never admin — nor made for an administrator's account; a member who is
//     an owner on one of them is refused, as equal powers are, and no tool group the owner lacks is given,
//     named or not;
//   - an administrator — a session's, the command line (minter nil) or a bearer of the admin scope — for
//     any account but another administrator, and for the installation when none is named.
//
// The minter is the session the request came with; nil is an administrator's. A scope, a base or a tool
// group the account does not hold is ErrForbidden before anything is written; a base that is no bundle is
// ErrNoBundle, and to an owner one they are not given is the same. The value is returned once. The audit
// row carries the account's id and, for a token made for another, who made it — never a value.
func (s *Service) MintToken(ctx context.Context, minter *store.Session, actor string, asked *MintRequest) (string, *store.Token, error) {
	req := *asked
	if req.For == "" {
		if minter == nil || minter.Role == store.RoleAdmin {
			return s.CreateTokenWithExpiry(ctx, actor, req.Name, req.Scopes, req.Bundles, req.Tools, req.ExpiresAt)
		}
		req.For = minter.UserLogin
	}
	acc, err := s.userByLogin(ctx, req.For)
	if err != nil {
		return "", nil, wrap("mint token", err)
	}
	name, err := validTokenName(req.Name)
	if err != nil {
		return "", nil, err
	}
	scopes, err := tokenScopes(req.Scopes)
	if err != nil {
		return "", nil, err
	}
	tools, err := normalizeToolGroups(req.Tools)
	if err != nil {
		return "", nil, err
	}
	expiresAt, err := s.tokenExpiry(req.ExpiresAt)
	if err != nil {
		return "", nil, err
	}
	ids, err := s.tokenBundles(ctx, req.Bundles)
	if err != nil {
		return "", nil, err
	}
	self := minter != nil && acc.ID == minter.UserID
	resolved := false
	if !self {
		// For another, the token's tool groups are settled by who makes it: an owner gives none they lack.
		limit, settled, err := mintForAnother(minter, acc, ids, tools)
		if err != nil {
			return "", nil, err
		}
		tools, resolved = limit, settled
	}
	// An administrator's account gives all, as the installation's token does. Any other is asked to hold
	// each base, scope and tool group the token names — over the bases named, or all its own when none is.
	if acc.Role != store.RoleAdmin {
		view := slices.Clone(acc.Bundles)
		if len(ids) > 0 {
			view = slices.DeleteFunc(view, func(g store.Grant) bool { return !slices.Contains(ids, g.ID) })
		}
		if len(view) < len(ids) {
			return "", nil, fmt.Errorf("%w: the account %s holds no grant on a base the token names", ErrForbidden, acc.Login)
		}
		if len(view) == 0 {
			// No base in view: the cut of a request would refuse the token at every door, so none is made.
			return "", nil, fmt.Errorf("%w: the account %s holds no base", ErrForbidden, acc.Login)
		}
		if resolved && tools != nil {
			// An owner's token for a member that names no group of its own: its list is what the owner holds
			// on the bases named, met with what the member holds there — never above either.
			tools = groupsMet(tools, groupsShared(view))
		}
		if err := rightsHeld(acc.Login, view, scopes, tools); err != nil {
			return "", nil, err
		}
	}
	plaintext, err := mintToken()
	if err != nil {
		return "", nil, err
	}
	extra := map[string]any{"scopes": scopes, auditKeyBundles: ids, "prefix": plaintext[:mintPrefixLen], "user_id": acc.ID}
	if minter != nil && !self {
		extra["by"] = minter.UserID // who made it: an identifier, as the account's; the actor names the command line's
	}
	if len(tools) > 0 {
		extra["tools"] = tools
	}
	if expiresAt != nil {
		extra["expires_at"] = expiresAt.Format(time.RFC3339)
	}
	tok, err := s.mintUnderName(ctx, name, func() (*store.Token, error) {
		return s.repo.CreateTokenFor(ctx, acc.ID, name, hashToken(plaintext), plaintext[:mintPrefixLen], scopes, ids, tools, expiresAt,
			&store.AuditRow{Actor: actor, Action: store.ActionTokenCreate, Extra: extra})
	})
	if err != nil {
		return "", nil, mintRefused(name, err)
	}
	tok.UserLogin = acc.Login
	return plaintext, tok, nil
}

// mintForAnother asks who may make a token for another account: an administrator for any but another
// administrator — equal powers — and an owner for a member of their base, on the bases named and each one
// owned, where the member is at read or at write and not an owner, and no administrator — an owner's token
// is never above what the owner holds. It answers the token's tool groups and whether they were resolved:
// named, they stand as named, each one held by the owner on every base named; named none, what the owner's
// grants on the bases named share — so the token is never given a group the owner lacks — or no list, where
// those grants limit nothing.
func mintForAnother(minter *store.Session, acc *store.User, ids, tools []string) (list []string, resolved bool, err error) {
	if minter == nil || minter.Role == store.RoleAdmin {
		if acc.Role == store.RoleAdmin {
			return nil, false, fmt.Errorf("%w: an administrator makes no token for another administrator", ErrForbidden)
		}
		return tools, false, nil
	}
	if acc.Role == store.RoleAdmin {
		return nil, false, fmt.Errorf("%w: an administrator's account gives all, and no token for it is made by an owner", ErrForbidden)
	}
	if len(ids) == 0 {
		return nil, false, fmt.Errorf("%w: an owner names the base a token for a member is made for", ErrForbidden)
	}
	owned := make([]store.Grant, 0, len(ids))
	for _, id := range ids {
		i := slices.IndexFunc(minter.Grants, func(g store.Grant) bool { return g.ID == id })
		if i < 0 {
			return nil, false, fmt.Errorf("%w: a base the token names", ErrNoBundle) // not given: as an unknown one is
		}
		if minter.Grants[i].Level != store.LevelOwner {
			return nil, false, fmt.Errorf("%w: only an owner of a base makes a token for a member of it", ErrForbidden)
		}
		own := minter.Grants[i]
		if levelOn(acc, id) == store.LevelOwner {
			return nil, false, fmt.Errorf("%w: %s is an owner on a base the token names, and no token is made for an equal", ErrForbidden, acc.Login)
		}
		for _, name := range tools {
			if len(own.Groups) > 0 && !holdsGroup(own.Groups, name) {
				return nil, false, fmt.Errorf("%w: the owner holds no base named with the tool group %q", ErrForbidden, name)
			}
		}
		owned = append(owned, own)
	}
	if len(tools) > 0 {
		return tools, false, nil
	}
	// No tool group named: with no list the token would take the member's groups on each request, and the
	// owner may lack one. The owner's groups on the bases named are the token's list.
	return groupsShared(owned), true, nil
}

// levelOn is the account's level on a base they hold, and "" where they hold none.
func levelOn(acc *store.User, id string) string {
	for _, g := range acc.Bundles {
		if g.ID == id {
			return g.Level
		}
	}
	return ""
}

// rightsHeld asks that the grants in view give each scope and each tool group the token names — as the cut
// of a request (token_account.go) reads them afterwards, so that no token is made with a right it would lose
// at its first use: read is everywhere; write where every base in view is at write or at owner, for a
// token's scopes reach each base it names; admin nowhere — a token made for an account is never an
// administrator's. A tool group is given where the grants in view all name it or name none.
func rightsHeld(login string, view []store.Grant, scopes, tools []string) error {
	for _, sc := range scopes {
		switch sc {
		case store.ScopeAdmin:
			return fmt.Errorf("%w: a token made for an account is never admin", ErrForbidden)
		case store.ScopeWrite:
			if len(view) == 0 {
				return fmt.Errorf("%w: %s holds no base at write", ErrForbidden, login)
			}
			if slices.ContainsFunc(view, func(g store.Grant) bool { return g.Level == store.LevelRead }) {
				return fmt.Errorf("%w: %s holds a base the token names at read alone, and a token's scopes reach every base it names", ErrForbidden, login)
			}
		}
	}
	shared := groupsShared(view)
	for _, name := range tools {
		if shared != nil && !holdsGroup(shared, name) {
			return fmt.Errorf("%w: a base %s holds gives no tool group %q, and a token's groups reach every base it names", ErrForbidden, login, name)
		}
	}
	return nil
}
