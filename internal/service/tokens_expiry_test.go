package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token may carry a life. It authenticates until its moment and is refused from then on as a revoked one is —
// ErrForbidden, the gate's one answer, naming the token and never its value — on the clock of the process that
// asks. The clock is the test's. A token made without one is good at any moment.
func TestATokenWithALifeRunsOutOnTheClock(t *testing.T) {
	svc, _ := newService(t, nil)
	at := time.Now().Add(time.Hour)
	plain, tok, err := svc.tokens.CreateTokenWithExpiry(t.Context(), "admin", "brief", []string{store.ScopeRead}, nil, nil, &at)
	require.NoError(t, err)
	require.NotNil(t, tok.ExpiresAt)
	assert.True(t, tok.ExpiresAt.Equal(at.Truncate(time.Millisecond)), "the moment is kept at the milliseconds a read keeps")
	assert.Equal(t, time.UTC, tok.ExpiresAt.Location(), "and in UTC")

	_, err = svc.tokens.Authenticate(t.Context(), plain)
	require.NoError(t, err, "before its moment the token is good")

	svc.tokens.now = func() time.Time { return at }
	_, err = svc.tokens.Authenticate(t.Context(), plain)
	require.ErrorIs(t, err, ErrForbidden)
	assert.ErrorContains(t, err, "brief", "the refusal names the token, as the one of a revoked token does")
	assert.NotContains(t, err.Error(), plain, "never the value")

	plain, tok, err = svc.tokens.CreateToken(t.Context(), "admin", "plain", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Nil(t, tok.ExpiresAt, "no expiry asked for, none recorded: the property is absent")
	svc.tokens.now = func() time.Time { return time.Now().Add(100 * 365 * 24 * time.Hour) }
	_, err = svc.tokens.Authenticate(t.Context(), plain)
	require.NoError(t, err, "a token with no life lives until it is revoked")
}

// A moment that has passed is refused before anything is written: ErrInvalidTime, no token, no row. The row of a
// mint carries the moment — never the value — and the listing shows when a token runs out.
func TestATokensLifeIsInTheAuditAndTheListing(t *testing.T) {
	svc, _ := newService(t, nil)
	past := time.Now().Add(-time.Second)
	plain, tok, err := svc.tokens.CreateTokenWithExpiry(t.Context(), "admin", "late", []string{store.ScopeRead}, nil, nil, &past)
	require.ErrorIs(t, err, ErrInvalidTime)
	assert.Empty(t, plain, "nothing is minted")
	assert.Nil(t, tok)
	entries, err := svc.repo.RecentAudit(t.Context(), 10)
	require.NoError(t, err)
	assert.Empty(t, entries, "a refused mint writes no row")

	at := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	plain, _, err = svc.tokens.CreateTokenWithExpiry(t.Context(), "admin", "brief", []string{store.ScopeRead}, nil, nil, &at)
	require.NoError(t, err)

	tokens, err := svc.tokens.ListTokens(t.Context())
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	require.NotNil(t, tokens[0].ExpiresAt)
	assert.True(t, tokens[0].ExpiresAt.Equal(at), "the listing carries the moment")
	assert.True(t, tokens[0].Expired(at.Add(time.Second)), "and says of it that the token has run out")
	assert.False(t, tokens[0].Expired(at.Add(-time.Second)))

	entries, err = svc.repo.RecentAudit(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "token.create", entries[0].Action)
	var detail map[string]any
	require.NoError(t, json.Unmarshal(entries[0].Detail, &detail))
	assert.Equal(t, at.Format(time.RFC3339), detail["expires_at"], "the row names the moment")
	assert.NotContains(t, string(entries[0].Detail), plain, "and never the value")
}

// A token that ran out keeps its name until it is revoked, as a live one does: the create answers ErrExists under
// it, the revoke succeeds and frees the name, and a second revoke is a success that writes nothing.
func TestARanOutTokenKeepsItsNameUntilItIsRevoked(t *testing.T) {
	svc, _ := newService(t, nil)
	at := time.Now().Add(time.Minute)
	_, _, err := svc.tokens.CreateTokenWithExpiry(t.Context(), "admin", "brief", []string{store.ScopeRead}, nil, nil, &at)
	require.NoError(t, err)
	svc.tokens.now = func() time.Time { return at.Add(time.Second) }

	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "brief", []string{store.ScopeRead}, nil)
	require.ErrorIs(t, err, ErrExists, "the name is the ran-out token's until it is revoked")

	require.NoError(t, svc.tokens.RevokeTokenByName(t.Context(), "admin", "brief"))
	_, tok, err := svc.tokens.CreateToken(t.Context(), "admin", "brief", []string{store.ScopeRead}, nil)
	require.NoError(t, err, "the name is free again")
	assert.Nil(t, tok.ExpiresAt)
	require.NoError(t, svc.tokens.RevokeTokenByName(t.Context(), "admin", "brief"), "a revoked token: nothing to write")
}
