package service

// A token made for an account is never above it. The account comes with the token from the store's one
// statement of a request, and the token is cut to what the account holds at that request.

import (
	"slices"

	"github.com/svetlovtech/capsa/internal/store"
)

// cutToAccount cuts a token to what its account holds at this request. The account is nil for the
// installation's token; an administrator gives all: nothing is cut for either. Any other account gives
// what its grants give — the scopes of their levels, over their bases, with their tool groups:
//   - the scopes: the token's own among read, and write where every grant in view is at write or at
//     owner. A token's scopes reach each base it names, so the least level in view is the token's: write
//     on one base and read on another leaves a token naming both at read — one that must write names
//     the base alone. admin is never among them.
//   - the bases: the token's own that the account holds, or every base of the account when the token
//     names none.
//   - the tool groups: the token's own met with what the grants in view share (groupsShared).
//
// It answers false when no base is left in view — the account holds none, or none the token names — and
// cuts nothing then: an empty bundle list is every bundle to every reader, so the caller refuses such a
// token and it is never carried as a list. A token cut below every scope with a base in view is a token
// with no scope: each door refuses it by the scope it asks.
func cutToAccount(tok *store.Token) bool {
	acc := tok.Account
	if acc == nil || acc.Role == store.RoleAdmin {
		return true
	}
	inView := acc.Grants
	if tok.BundleIDs != nil {
		inView = slices.DeleteFunc(slices.Clone(acc.Grants), func(g store.Grant) bool {
			return !slices.Contains(tok.BundleIDs, g.ID)
		})
	}
	if len(inView) == 0 {
		return false
	}
	scopes := []string{store.ScopeRead}
	ids := make([]string, 0, len(inView))
	// write stands while every base in view is at write or at owner: the least level in view is the token's.
	write := true
	for _, g := range inView {
		ids = append(ids, g.ID)
		write = write && g.Level != store.LevelRead
	}
	if write {
		scopes = append(scopes, store.ScopeWrite)
	}
	tok.Scopes = slices.DeleteFunc(slices.Clone(tok.Scopes), func(sc string) bool { return !slices.Contains(scopes, sc) })
	tok.BundleIDs, tok.AllBundles = ids, false
	tok.ToolGroups = groupsMet(tok.ToolGroups, groupsShared(inView))
	return true
}

// groupsMet is a token's own tool groups met with what the grants in view share. A list that is nil is
// every group: the token's own or the grants'. Otherwise a name is kept when both hold it, as holdsGroup
// reads them — memory is in every list but the one narrowed to core, and a list that holds memory holds
// core, so both are named where both sides hold them. A meet that keeps memory alone is memory by name,
// sorted like a stored list: an empty list is none but memory at the HTTP door, and every group of the
// installation in the catalog.
func groupsMet(own, shared []string) []string {
	switch {
	case shared == nil:
		return own
	case own == nil:
		if len(shared) == 0 {
			return []string{groupMemory}
		}
		return shared
	}
	var out []string
	for _, name := range TokenGroups() {
		if holdsGroup(own, name) && holdsGroup(shared, name) {
			out = append(out, name)
		}
	}
	if out == nil {
		return []string{groupMemory}
	}
	slices.Sort(out)
	return out
}
