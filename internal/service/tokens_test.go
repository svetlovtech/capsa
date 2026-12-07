package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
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
			require.ErrorContains(t, err, `the token name "agent" is taken`, "the reason names the name")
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
