package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token carries the tool groups it is given — trimmed, sorted, each a group's name — and reads back
// with them by the bearer gate's own lookup and in the list; its audit row names them. A token made
// without the field has none of its own, and a name that is no group's is refused before anything is written.
func TestATokenCarriesItsToolGroups(t *testing.T) {
	svc, _ := newService(t, nil)
	plain, tok, err := svc.tokens.CreateTokenWithGroups(t.Context(), "admin", "lean", []string{store.ScopeRead}, nil, []string{" tasks ", fixtureCore, fixtureCore, ""})
	require.NoError(t, err)
	assert.Equal(t, []string{fixtureCore, tasksDir}, tok.ToolGroups, "trimmed, sorted, a duplicate dropped")

	byHash, err := svc.tokens.Authenticate(t.Context(), plain)
	require.NoError(t, err)
	assert.Equal(t, []string{fixtureCore, tasksDir}, byHash.ToolGroups, "the gate's read carries them")
	entries, err := svc.repo.RecentAudit(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "token.create", entries[0].Action)
	assert.JSONEq(t, `{"scopes":["read"],"bundles":[],"tools":["core","tasks"],"prefix":"`+plain[:16]+`"}`, string(entries[0].Detail))

	// Without the field: none of the token's own — the installation's groups.
	asInstalled, _, err := svc.tokens.CreateToken(t.Context(), "admin", "as-the-installation", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, tok2, err := svc.tokens.CreateTokenWithGroups(t.Context(), "admin", "empty-list", []string{store.ScopeRead}, nil, []string{" "})
	require.NoError(t, err)
	assert.Nil(t, tok2.ToolGroups, "an empty list is no list of the token's own")
	listed, err := svc.tokens.ListTokens(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 3)
	for _, lt := range listed {
		switch lt.Name {
		case "lean":
			assert.Equal(t, []string{fixtureCore, tasksDir}, lt.ToolGroups)
		default:
			assert.Nil(t, lt.ToolGroups, "%s", lt.Name)
		}
	}
	byHash, err = svc.tokens.Authenticate(t.Context(), asInstalled)
	require.NoError(t, err)
	assert.Nil(t, byHash.ToolGroups)

	// A name that is no group's is refused, and nothing is written.
	for _, bad := range [][]string{{fixtureCore, "teams"}, {"Memory"}, {fixtureRead}} {
		_, _, err := svc.tokens.CreateTokenWithGroups(t.Context(), "admin", "refused-"+bad[len(bad)-1], []string{store.ScopeRead}, nil, bad)
		require.ErrorIs(t, err, ErrInvalidToolGroup, "%v", bad)
	}
	listed, err = svc.tokens.ListTokens(t.Context())
	require.NoError(t, err)
	assert.Len(t, listed, 3, "a refused token is not minted")
}
