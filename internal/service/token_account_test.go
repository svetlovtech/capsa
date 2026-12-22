package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token made for an account is never above it: at each request it is cut to the scopes, the bases and the
// tool groups the account holds there. The installation's token and an administrator's are cut by none.
func TestATokenIsCutToWhatItsAccountHolds(t *testing.T) {
	ops := store.Grant{ID: "b-ops", Slug: "ops", Level: store.LevelWrite, Groups: []string{"tasks"}}
	docs := store.Grant{ID: "b-docs", Slug: "docs", Level: store.LevelRead, Groups: []string{"lint"}}
	member := func(grants ...store.Grant) *store.TokenAccount {
		return &store.TokenAccount{Role: store.RoleUser, Grants: grants}
	}
	admin := &store.TokenAccount{Role: store.RoleAdmin}
	every := []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}
	cases := []struct {
		name       string
		tok        store.Token
		ok         bool
		scopes     []string
		bundles    []string
		allBundles bool
		groups     []string
	}{
		{"the installation's token is cut by none",
			store.Token{Scopes: every, AllBundles: true}, true, every, nil, true, nil},
		{"an administrator's gives all",
			store.Token{Scopes: every, Account: admin}, true, every, nil, true, nil},
		{"a token naming no base takes the account's, and the least level in view: write on one base and read on another leaves it at read",
			store.Token{Scopes: []string{store.ScopeWrite, store.ScopeAdmin}, Account: member(ops, docs)},
			true, []string{}, []string{"b-ops", "b-docs"}, false, []string{"memory"}},
		{"a grant narrowed to core cuts the token to core where the grants share no other name: memory is not given",
			store.Token{Scopes: every, Account: member(store.Grant{ID: "b-ops", Slug: "ops", Level: store.LevelWrite, Groups: []string{"core", "tasks"}}, docs)},
			true, []string{store.ScopeRead}, []string{"b-ops", "b-docs"}, false, []string{groupCore}},
		{"the token's own list is read as the grants read it: what it shares with a grant narrowed to core is named with core",
			store.Token{Scopes: every, Account: member(store.Grant{ID: "b-ops", Slug: "ops", Level: store.LevelWrite, Groups: []string{"core", "tasks"}},
				store.Grant{ID: "b-docs", Slug: "docs", Level: store.LevelWrite, Groups: []string{"tasks", "lint"}}), ToolGroups: []string{"lint"}},
			true, []string{store.ScopeRead, store.ScopeWrite}, []string{"b-ops", "b-docs"}, false, []string{groupCore}},
		{"write stands where every base in view is at write",
			store.Token{Scopes: every, BundleIDs: []string{"b-ops"}, Account: member(ops, docs)},
			true, []string{store.ScopeRead, store.ScopeWrite}, []string{"b-ops"}, false, []string{"tasks"}},
		{"a token cut below every scope keeps its bases and has no scope: each door refuses it",
			store.Token{Scopes: every, BundleIDs: []string{"b-docs", "b-gone"}, ToolGroups: []string{"lint"}, Account: member(ops, docs)},
			true, []string{store.ScopeRead}, []string{"b-docs"}, false, []string{"core", "lint", "memory"}},
		{"a grant that names no group limits nothing",
			store.Token{Scopes: every, BundleIDs: []string{"b-ops"}, Account: member(store.Grant{ID: "b-ops", Level: store.LevelOwner})},
			true, []string{store.ScopeRead, store.ScopeWrite}, []string{"b-ops"}, false, nil},
		{"a grant that names no group is neutral where another is narrowed: no base in view gives the token lint",
			store.Token{Scopes: every, ToolGroups: []string{"lint"},
				Account: member(store.Grant{ID: "b-ops", Slug: "ops", Level: store.LevelWrite, Groups: []string{"core", "tasks"}},
					store.Grant{ID: "b-docs", Slug: "docs", Level: store.LevelRead})},
			true, []string{store.ScopeRead}, []string{"b-ops", "b-docs"}, false, []string{groupCore}},
		{"the token's groups are met with the grant's",
			store.Token{Scopes: every, BundleIDs: []string{"b-ops"}, ToolGroups: []string{"lint", "tasks"}, Account: member(ops, docs)},
			true, []string{store.ScopeRead, store.ScopeWrite}, []string{"b-ops"}, false, []string{"core", "memory", "tasks"}},
		{"no base the token names is left",
			store.Token{Scopes: every, BundleIDs: []string{"b-gone"}, Account: member(ops)},
			false, every, []string{"b-gone"}, false, nil},
		{"the account holds no base any more",
			store.Token{Scopes: every, AllBundles: true, Account: member()},
			false, every, nil, true, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tok := c.tok
			tok.AllBundles = tok.BundleIDs == nil
			ok := cutToAccount(&tok)
			assert.Equal(t, c.ok, ok)
			assert.Equal(t, c.scopes, tok.Scopes)
			assert.Equal(t, c.bundles, tok.BundleIDs)
			assert.Equal(t, c.allBundles, tok.AllBundles)
			assert.Equal(t, c.groups, tok.ToolGroups)
		})
	}
}

// The ruling, at the service's door: a member removed from a base is refused it through the token on the very
// next request, with nothing written to the token. A token naming no base follows the account; one naming the
// base alone is refused, since no base is left in view; a disabled account's is refused as a revoked one's.
// The installation's token stands as it was made.
func TestAMemberRemovedFromABaseLosesItThroughTheToken(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	docs, err := svc.CreateBundle(ctx, "admin", "docs", "", "")
	require.NoError(t, err)
	ada, err := repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelWrite}}, nil)
	require.NoError(t, err)
	both := []string{store.ScopeRead, store.ScopeWrite}
	_, err = repo.CreateTokenFor(ctx, ada.ID, "wide", hashToken("wide"), "sk-capsa-", both, nil, nil, nil, nil)
	require.NoError(t, err)
	_, err = repo.CreateTokenFor(ctx, ada.ID, "narrow", hashToken("narrow"), "sk-capsa-", []string{store.ScopeWrite}, []string{ops.ID}, nil, nil, nil)
	require.NoError(t, err)

	wide, err := svc.tokens.Authenticate(ctx, "wide")
	require.NoError(t, err)
	assert.Equal(t, "ada", wide.UserLogin, "the token names its account by its login")
	assert.Equal(t, []string{ops.ID}, wide.BundleIDs, "a token naming no base takes the account's")
	narrow, err := svc.tokens.Authenticate(ctx, "narrow")
	require.NoError(t, err)
	assert.Equal(t, []string{store.ScopeWrite}, narrow.Scopes)
	assert.True(t, narrow.HasScope(store.ScopeWrite))

	// The member is moved: the base is taken and another is given at read. The very next request sees it.
	require.NoError(t, repo.SetUserBundles(ctx, ada.ID, []store.Grant{{ID: docs.ID, Level: store.LevelRead}}, nil))
	wide, err = svc.tokens.Authenticate(ctx, "wide")
	require.NoError(t, err)
	assert.Equal(t, []string{docs.ID}, wide.BundleIDs, "the base the account lost is gone from the token")
	assert.False(t, wide.AllowsBundle(ops.ID))
	assert.False(t, wide.AllBundles)
	assert.Equal(t, []string{store.ScopeRead}, wide.Scopes, "write is cut: the grant left is at read")
	_, err = svc.tokens.Authenticate(ctx, "narrow")
	require.ErrorIs(t, err, ErrForbidden, "a token naming the base alone: no base is left in view")

	require.NoError(t, repo.SetUserDisabled(ctx, ada.ID, true, nil))
	_, err = svc.tokens.Authenticate(ctx, "wide")
	require.ErrorIs(t, err, ErrForbidden, "a disabled account's token is refused as a revoked one's")

	_, err = repo.CreateTokenFor(ctx, "", "installation", hashToken("installation"), "sk-capsa-", both, nil, nil, nil, nil)
	require.NoError(t, err)
	made, err := svc.tokens.Authenticate(ctx, "installation")
	require.NoError(t, err)
	assert.Equal(t, both, made.Scopes, "the installation's token stands as it was made")
	assert.True(t, made.AllBundles)
}
