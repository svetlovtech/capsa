package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The tokens of a base, through the service: the live tokens restricted to that base alone, in name order — a
// token of two bases, the installation's and a revoked one are not of it.
func TestTheTokensOfABase(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	for _, slug := range []string{"docs", "ops"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "", "")
		require.NoError(t, err)
	}
	mint := func(name string, slugs ...string) *store.Token {
		t.Helper()
		_, tok, err := svc.tokens.CreateToken(ctx, "cli:test", name, []string{store.ScopeRead}, slugs)
		require.NoError(t, err)
		return tok
	}
	one := mint("one", "ops")
	zero := mint("zero-of-ops", "ops")
	mint("two-bases", "ops", "docs")
	mint("the-installation")
	gone := mint("gone", "ops")
	require.NoError(t, svc.tokens.RevokeToken(ctx, "cli:test", gone.ID))

	tokens, err := svc.BundleTokens(ctx, "ops")
	require.NoError(t, err)
	require.Len(t, tokens, 2)
	assert.Equal(t, []string{one.ID, zero.ID}, []string{tokens[0].ID, tokens[1].ID}, "in name order")
	assert.Equal(t, one.BundleIDs, tokens[0].BundleIDs)
	assert.Nil(t, tokens[0].ExpiresAt, "the listing is of live tokens; a life that ended is not among them")
	_, err = svc.BundleTokens(ctx, "nope")
	assert.ErrorIs(t, err, ErrNoBundle)
}
