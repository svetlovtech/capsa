package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// rowHash is the hash a token's row keeps, as the mint makes it.
func rowHash(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// memory_whoami answers the rights as read at the request: a token made for an account comes cut to what
// the account holds and names the account by its login, so a client sees what was cut — on the very next
// request after the account lost a base. The installation's token answers no login. Never the value.
func TestWhoamiAnswersTheRightsAsReadNow(t *testing.T) {
	f := newFixture(t)
	srv := New(f.svc, &Options{Version: baseVersion, Groups: []string{GroupMemory, GroupTasks, GroupLint}})
	ctx := t.Context()
	ops, err := f.svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	docs, err := f.svc.CreateBundle(ctx, "admin", "docs", "", "")
	require.NoError(t, err)
	ada, err := f.repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{
		{ID: ops.ID, Level: store.LevelWrite, Groups: []string{GroupTasks}},
		{ID: docs.ID, Level: store.LevelRead, Groups: []string{GroupLint}},
	}, nil)
	require.NoError(t, err)
	every := []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}
	_, err = f.repo.CreateTokenFor(ctx, ada.ID, "adas", rowHash("adas"), "sk-capsa-", every, nil,
		[]string{GroupLint, GroupTasks}, nil, nil)
	require.NoError(t, err)

	who := f.served(t, srv, "adas").must(toolMemoryWhoami, `{}`)
	assert.Equal(t, "ada", who["user_login"], "the token names its account by its login")
	assert.Equal(t, []any{"read"}, who["scopes"], "admin is never a member's, and write is cut: the least level of the bases in view is the token's")
	assert.Equal(t, false, who["all_bundles"])
	assert.Equal(t, []any{"docs", "ops"}, who["bundles"], "a token naming no base takes the account's")
	assert.Equal(t, []any{GroupMemory}, who["tool_groups"], "the grants share no group: memory alone is left")

	// The member is moved: the base is taken and another is left at read. The very next request sees it.
	require.NoError(t, f.repo.SetUserBundles(ctx, ada.ID, []store.Grant{{ID: docs.ID, Level: store.LevelRead, Groups: []string{GroupLint}}}, nil))
	who = f.served(t, srv, "adas").must(toolMemoryWhoami, `{}`)
	assert.Equal(t, "ada", who["user_login"])
	assert.Equal(t, []any{store.ScopeRead}, who["scopes"], "write is cut: the grant left is at read")
	assert.Equal(t, []any{"docs"}, who["bundles"], "the base the account lost is gone from the answer")
	groups, ok := who["tool_groups"].([]any)
	require.True(t, ok)
	assert.Contains(t, groups, GroupLint, "the grant left names lint, and so did the token")
	assert.NotContains(t, groups, GroupTasks, "tasks went with the base that was taken")

	// The installation's token is cut by none and has no account to name.
	plain := f.plain[tokenAdmin]
	who = f.served(t, srv, plain).must(toolMemoryWhoami, `{}`)
	assert.NotContains(t, who, "user_login")
	assert.Equal(t, []any{"admin", "read", "write"}, who["scopes"], "stored sorted, as the token was made")
	assert.Equal(t, true, who["all_bundles"])
	raw, err := json.Marshal(who)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), plain, "never the value")
}
