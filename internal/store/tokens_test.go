package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetTokenByName(t *testing.T) {
	r := testRepo(t)
	ctx := t.Context()
	created, err := r.CreateToken(ctx, "agent-1", "hash1", "mem_abc", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	got, err := r.GetTokenByName(ctx, "agent-1")
	require.NoError(t, err)
	assert.Equal(t, created.ID, got.ID)
	assert.Equal(t, created.TokenHash, got.TokenHash)
	assert.Equal(t, "mem_abc", got.Prefix)
	assert.Equal(t, []string{ScopeRead}, got.Scopes)
	assert.True(t, got.Active())
	assert.True(t, got.AllowsBundle("anything"), "no restriction")
	assert.Equal(t, ScopeRead, got.Scopes[0])

	_, err = r.GetTokenByName(ctx, "nobody")
	assert.ErrorIs(t, err, ErrNotFound)

	// A touch of a token that does not exist changes nothing and is not an error.
	require.NoError(t, r.TouchToken(ctx, bundleIDZero))
	assert.ErrorIs(t, r.RevokeToken(ctx, bundleIDZero, nil), ErrNotFound, "revoking what never existed is")
}

func TestScopesAreWhatTheBearerGateChecks(t *testing.T) {
	tok := &Token{Scopes: []string{ScopeRead, ScopeWrite}}
	for scope, has := range map[string]bool{ScopeRead: true, ScopeWrite: true, ScopeAdmin: false, "root": false} {
		assert.Equal(t, has, tok.HasScope(scope), scope)
	}
	assert.Empty(t, (&Token{}).Scopes, "no scope given: none carried, the gate refuses")
}
