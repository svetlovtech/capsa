package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token's account is one column of its row. A token made as the migrations before made one — with no column
// for the account — is the installation's: bound to none and cut by none, and the column is absent, not empty.
// No row is written for it.
func TestATokenMadeWithNoAccountRecordedIsTheInstallations(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `INSERT INTO tokens (id, name, hash, data, created_at)
		VALUES ('t1', 'agent', 'hash-1', '{"prefix":"mem_","scopes":["read"]}'::jsonb, now())`) // as the migrations before made one
	require.NoError(t, err)
	var absent *string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT user_id FROM tokens WHERE id = 't1'`).Scan(&absent))
	assert.Nil(t, absent, "the account is absent on the row, not empty")

	made, err := s.CreateTokenWithExpiry(ctx, "brief", "hash-2", "sk-capsa-", []string{store.ScopeRead}, nil, nil, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, made.UserID, "a token of the command line and the admin's names no account")
	for name, get := range map[string]func() (*store.Token, error){
		"made as before":    func() (*store.Token, error) { return s.GetTokenByHash(ctx, "hash-1") },
		"made by the store": func() (*store.Token, error) { return s.GetTokenByHash(ctx, "hash-2") },
	} {
		t.Run(name, func(t *testing.T) {
			got, err := get()
			require.NoError(t, err)
			assert.Empty(t, got.UserID)
			assert.Empty(t, got.UserLogin)
			assert.Nil(t, got.Account, "no account is read beside the installation's token")
			assert.Equal(t, []string{store.ScopeRead}, got.Scopes, "and nothing of its own rights is touched")
		})
	}
	list, err := s.ListTokens(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	for i := range list {
		assert.Empty(t, list[i].UserID)
		assert.Empty(t, list[i].UserLogin, "the listing names no account for the installation's tokens")
	}
}

// A token made for an account names it in the row by id, and the one read of a request answers the account in
// the same statement: the login, the role, whether it is disabled and the grants as they stand at that read. A
// base given to or taken from the account is seen at the very next read, with nothing written to the token,
// whose own rights stand as they were made. A deleted account takes its tokens with it.
func TestATokenForAnAccountIsReadWithItAsItStands(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		VALUES ('b1', 'ops', '{}'::jsonb, now(), now()), ('b2', 'docs', '{}'::jsonb, now(), now())`)
	require.NoError(t, err)
	ada, err := s.CreateUserAs(ctx, "ada", "held", store.RoleUser,
		[]store.Grant{{ID: "b1", Level: store.LevelWrite, Groups: []string{"tasks"}}}, nil)
	require.NoError(t, err)
	made, err := s.CreateTokenFor(ctx, ada.ID, "adas-agent", "hash-2", "sk-capsa-", []string{store.ScopeRead}, []string{"b1"}, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, ada.ID, made.UserID, "the row names the account by its id")
	assert.Empty(t, made.UserLogin, "the making reads no login: a read of the token answers it")

	// The row names an account that is: one that is not is refused, and nothing is written.
	_, err = s.CreateTokenFor(ctx, "nobody", "orphan", "hash-3", "sk-capsa-", []string{store.ScopeRead}, nil, nil, nil, nil)
	require.Error(t, err, "a token is made for an account that stands")
	_, err = s.GetTokenByHash(ctx, "hash-3")
	require.ErrorIs(t, err, store.ErrNotFound, "and the refused making wrote nothing")

	want := []store.Grant{{ID: "b1", Slug: "ops", Level: store.LevelWrite, Groups: []string{"tasks"}}}
	got, err := s.GetTokenByHash(ctx, "hash-2")
	require.NoError(t, err)
	assert.Equal(t, ada.ID, got.UserID)
	assert.Equal(t, "ada", got.UserLogin)
	require.NotNil(t, got.Account)
	assert.Equal(t, store.RoleUser, got.Account.Role)
	assert.False(t, got.Account.Disabled)
	assert.Equal(t, want, got.Account.Grants, "the grants as they stand, with the slug, the level and the groups")

	list, err := s.ListTokens(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, ada.ID, list[0].UserID)
	assert.Equal(t, "ada", list[0].UserLogin, "the listing names the account by its login")

	// A grant moved is seen at the next read: the token's row is not written.
	require.NoError(t, s.SetUserBundles(ctx, ada.ID, []store.Grant{{ID: "b2", Level: store.LevelRead}}, nil))
	moved, err := s.GetTokenByHash(ctx, "hash-2")
	require.NoError(t, err)
	assert.Equal(t, []store.Grant{{ID: "b2", Slug: "docs", Level: store.LevelRead}}, moved.Account.Grants,
		"the base the account lost is gone from the read that follows")
	assert.Equal(t, []string{"b1"}, moved.BundleIDs, "and the token's own rights stand as they were made")

	require.NoError(t, s.SetUserDisabled(ctx, ada.ID, true, nil))
	off, err := s.GetTokenByHash(ctx, "hash-2")
	require.NoError(t, err)
	require.NotNil(t, off.Account)
	assert.True(t, off.Account.Disabled, "a disabled account is answered disabled, in the same read")

	_, err = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, ada.ID)
	require.NoError(t, err)
	_, err = s.GetTokenByHash(ctx, "hash-2")
	require.ErrorIs(t, err, store.ErrNotFound, "a deleted account takes its tokens with it")
}
