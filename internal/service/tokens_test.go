package service

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// A token under a name another token has is not minted: ErrExists — what the
// admin API answers 409 — with the name in the reason, as the service trimmed
// it; no plaintext exists, and the first token and the list are as they were.
// The refusals before the write are unchanged, and none of them is ErrExists.
func TestATokenUnderATakenNameIsErrExists(t *testing.T) {
	svc, _ := newService(t, nil)
	plain, first, err := svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	for name, mint := range map[string]func() (string, *store.Token, error){
		"the same name": func() (string, *store.Token, error) {
			return svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeAdmin}, nil)
		},
		"the name with spaces around it": func() (string, *store.Token, error) {
			return svc.CreateToken(t.Context(), "admin", " agent ", []string{store.ScopeRead}, nil)
		},
		"with tool groups of its own": func() (string, *store.Token, error) {
			return svc.CreateTokenWithGroups(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil, []string{fixtureCore})
		},
	} {
		t.Run(name, func(t *testing.T) {
			again, tok, err := mint()
			require.ErrorIs(t, err, ErrExists)
			require.ErrorContains(t, err, `token name "agent"`, "the reason names the name")
			assert.Empty(t, again, "nothing is minted")
			assert.Nil(t, tok)
		})
	}
	byHash, err := svc.Authenticate(t.Context(), plain)
	require.NoError(t, err)
	assert.Equal(t, first.ID, byHash.ID, "the first token is as it was")
	assert.Equal(t, []string{store.ScopeRead}, byHash.Scopes)
	listed, err := svc.ListTokens(t.Context())
	require.NoError(t, err)
	assert.Len(t, listed, 1, "and it is the only one")

	// The refusals before the write: as they were, and never ErrExists.
	_, _, err = svc.CreateToken(t.Context(), "admin", "agent", []string{"root"}, nil)
	require.ErrorIs(t, err, ErrInvalidScope)
	_, _, err = svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, []string{"ghost"})
	require.ErrorIs(t, err, ErrNoBundle)
}

// A name is free again once the token that held it is revoked: the next
// create under it mints another token, and each is listed under that name.
// A live holder keeps the name, and the refusal says so. The form a revoked
// token's node takes is refused before anything is minted.
func TestANameIsFreeAgainOnceItsTokenIsRevoked(t *testing.T) {
	svc, _ := newService(t, nil)
	plain, first, err := svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, _, err = svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil)
	require.ErrorIs(t, err, ErrExists, "a live holder keeps the name")
	assert.Contains(t, err.Error(), "taken by a live token: revoke it or choose another name")

	require.NoError(t, svc.RevokeTokenByName(t.Context(), "admin", "agent"))
	require.NoError(t, svc.RevokeTokenByName(t.Context(), "admin", "agent"), "twice: a success that writes nothing")
	_, err = svc.Authenticate(t.Context(), plain)
	require.ErrorIs(t, err, ErrForbidden)

	_, second, err := svc.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.NotEqual(t, first.ID, second.ID, "another token under the same name")
	assert.Empty(t, second.Called, "a live token has no `called`")
	listed, err := svc.ListTokens(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, []string{"agent", "agent"}, []string{listed[0].DisplayName(), listed[1].DisplayName()})
	assert.Equal(t, "agent", listed[1].Called, "newest first: the revoked one keeps what it was called")

	require.ErrorIs(t, svc.RevokeTokenByName(t.Context(), "admin", "nobody"), store.ErrNotFound, "a name no token ever had")

	_, _, err = svc.CreateToken(t.Context(), "admin", "x"+store.RevokedMark+"deadbeef", nil, nil)
	require.ErrorIs(t, err, ErrInvalidTokenName, "the form of a revoked token's node")
	require.NotErrorIs(t, err, ErrExists)
}

// A token revoked before the revoke freed names holds its plain name: the
// create under that name renames it and stands, once.
func TestANameHeldByAnOldRevokedTokenIsFreedByTheCreate(t *testing.T) {
	client := testdb.New(t)
	svc := New(store.New(client), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	ctx := t.Context()
	_, old, err := svc.CreateToken(ctx, "admin", "agent", nil, nil)
	require.NoError(t, err)
	// Revoked as a build before the rename did: the time alone, no `called`.
	_, err = client.Cypher(ctx, "old_revoke", "MATCH (n:Token {id: $id}) SET n.revoked_at = 1700000000000", map[string]any{"id": old.ID})
	require.NoError(t, err)
	require.NoError(t, svc.RevokeTokenByName(ctx, "admin", "agent"), "revoked under that name: a success that writes nothing")

	_, fresh, err := svc.CreateToken(ctx, "admin", "agent", nil, nil)
	require.NoError(t, err, "the old holder is renamed and the create stands")
	assert.NotEqual(t, old.ID, fresh.ID)
	listed, err := svc.ListTokens(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, old.ID, listed[1].ID)
	assert.Equal(t, "agent", listed[1].Called)
	assert.Equal(t, "agent"+store.RevokedMark+old.ID[:8], listed[1].Name)

	_, _, err = svc.CreateToken(ctx, "admin", "agent", nil, nil)
	require.ErrorIs(t, err, ErrExists, "the name is the new token's now")
}
