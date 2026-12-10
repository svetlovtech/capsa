package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Tokens is the suite of the tokens: stored, read back, revoked and touched through the store.
func Tokens(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a token is stored with its hash and read back by hash and name", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		before := time.Now()
		created, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_abc", []string{store.ScopeRead, store.ScopeWrite}, []string{b.ID},
			&store.AuditRow{Actor: store.ScopeAdmin, Action: actionTokenCreate, Extra: map[string]any{"scopes": []string{store.ScopeRead}}})
		require.NoError(t, err)
		assert.True(t, isUUID(created.ID), "a uuid, as every API hands out: %s", created.ID)
		assert.Equal(t, "agent-1", created.Name)
		assert.Equal(t, "hash-1", created.TokenHash)
		assert.Equal(t, "mem_abc", created.Prefix)
		assert.Equal(t, []string{store.ScopeRead, store.ScopeWrite}, created.Scopes)
		assert.Equal(t, []string{b.ID}, created.BundleIDs)
		assert.False(t, created.AllBundles)
		assert.True(t, created.Active())
		assert.Nil(t, created.RevokedAt)
		assert.Nil(t, created.LastUsedAt)
		assert.WithinDuration(t, before, created.CreatedAt, time.Second, "the server's clock, read back in the request")

		for name, get := range map[string]func() (*store.Token, error){
			caseByHash: func() (*store.Token, error) { return r.GetTokenByHash(ctx, "hash-1") },
			caseByName: func() (*store.Token, error) { return r.GetTokenByName(ctx, "agent-1") },
			"by list": func() (*store.Token, error) {
				tokens, err := r.ListTokens(ctx)
				if err != nil {
					return nil, fmt.Errorf("list tokens: %w", err)
				}
				return &tokens[0], nil
			},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := get()
				require.NoError(t, err)
				assert.Equal(t, created.ID, got.ID)
				assert.Equal(t, created.TokenHash, got.TokenHash)
				assert.Equal(t, "mem_abc", got.Prefix)
				assert.Equal(t, []string{store.ScopeRead, store.ScopeWrite}, got.Scopes)
				assert.Equal(t, []string{b.ID}, got.BundleIDs)
				assert.False(t, got.AllBundles)
				assert.True(t, got.Active())
				assert.Equal(t, created.CreatedAt, got.CreatedAt)
			})
		}
		for name, get := range map[string]func() (*store.Token, error){
			caseByHash: func() (*store.Token, error) { return r.GetTokenByHash(ctx, "nobody") },
			caseByName: func() (*store.Token, error) { return r.GetTokenByName(ctx, "nobody") },
		} {
			_, err := get()
			require.ErrorIs(t, err, store.ErrNotFound, name)
		}

		// An unrestricted token: no bundle_ids on the node, nil in Go — which
		// is what "all bundles" reads from.
		free, err := r.CreateToken(ctx, "agent-2", "hash-2", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		assert.Nil(t, free.BundleIDs)
		assert.True(t, free.AllBundles)
		assert.True(t, free.AllowsBundle("anything"))

		// A token's own tool groups: written as given, read back by every lookup.
		lean, err := r.CreateTokenWithGroups(ctx, "agent-3", "hash-3", "mem_", []string{store.ScopeRead, store.ScopeWrite}, nil, []string{groupCore, groupTasks}, nil)
		require.NoError(t, err)
		assert.Equal(t, []string{groupCore, groupTasks}, lean.ToolGroups)
		assert.True(t, lean.AllBundles)
		for name, get := range map[string]func() (*store.Token, error){
			caseByHash: func() (*store.Token, error) { return r.GetTokenByHash(ctx, "hash-3") },
			caseByName: func() (*store.Token, error) { return r.GetTokenByName(ctx, "agent-3") },
			"by list": func() (*store.Token, error) {
				tokens, err := r.ListTokens(ctx)
				if err != nil {
					return nil, fmt.Errorf("list tokens: %w", err)
				}
				for i := range tokens {
					if tokens[i].ID == lean.ID {
						return &tokens[i], nil
					}
				}
				return nil, store.ErrNotFound
			},
		} {
			t.Run("tool groups "+name, func(t *testing.T) {
				got, err := get()
				require.NoError(t, err)
				assert.Equal(t, []string{groupCore, groupTasks}, got.ToolGroups)
			})
		}
		// An empty list is no list of the token's own: nothing is written.
		none, err := r.CreateTokenWithGroups(ctx, "agent-4", "hash-4", "mem_", []string{store.ScopeRead}, nil, []string{}, nil)
		require.NoError(t, err)
		assert.Nil(t, none.ToolGroups)

		// The row names the token it is about: with its name as the path.
		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, actionTokenCreate, entries[0].Action)
		assert.Equal(t, store.ScopeAdmin, entries[0].Actor)
		assert.Equal(t, "agent-1", entries[0].Path)
		assert.JSONEq(t, `{"scopes":["read"]}`, string(entries[0].Detail))
	})

	// Revoking sets the time, records one row that names the token by its id,
	// and is not an error twice — nor a second row. An unknown id is ErrNotFound.
	t.Run("a revoke sets the time and records one row", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		a, err := r.CreateToken(ctx, "agent-a", "hash-a", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		_, err = r.CreateToken(ctx, "agent-b", "hash-b", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		audit := &store.AuditRow{Actor: store.ScopeAdmin, Action: actionTokenRevoke}

		require.NoError(t, r.RevokeToken(ctx, a.ID, audit))
		got, err := r.GetTokenByHash(ctx, "hash-a")
		require.NoError(t, err)
		require.NotNil(t, got.RevokedAt)
		assert.False(t, got.Active(), "the bearer gate refuses it from here")
		other, err := r.GetTokenByHash(ctx, "hash-b")
		require.NoError(t, err)
		assert.Nil(t, other.RevokedAt, "and only it")
		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, actionTokenRevoke, entries[0].Action)
		assert.Equal(t, a.ID, entries[0].Path, "the row names the token by its id")
		assert.JSONEq(t, `{}`, string(entries[0].Detail))

		require.NoError(t, r.RevokeToken(ctx, a.ID, audit), "twice is not an error")
		entries, err = r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, entries, 1, "and no second row")
		still, err := r.GetTokenByHash(ctx, "hash-a")
		require.NoError(t, err)
		assert.Equal(t, got.RevokedAt, still.RevokedAt, "the first time stands")

		require.ErrorIs(t, r.RevokeToken(ctx, "00000000-0000-0000-0000-000000000000", nil), store.ErrNotFound)
	})

	// A touch records a use on the server's clock; a token that is not there is
	// no error.
	t.Run("a touch records a use", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		tok, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		assert.Nil(t, tok.LastUsedAt)

		require.NoError(t, r.TouchToken(ctx, "00000000-0000-0000-0000-000000000000"))
		got, err := r.GetTokenByHash(ctx, "hash-1")
		require.NoError(t, err)
		assert.Nil(t, got.LastUsedAt, "another token's touch is not its use")

		entries, err := r.RecentAudit(ctx, 100)
		require.NoError(t, err)
		before := time.Now()
		require.NoError(t, r.TouchToken(ctx, tok.ID))
		got, err = r.GetTokenByHash(ctx, "hash-1")
		require.NoError(t, err)
		require.NotNil(t, got.LastUsedAt)
		assert.WithinDuration(t, before, *got.LastUsedAt, time.Second)
		assert.False(t, got.LastUsedAt.Before(got.CreatedAt))
		after, err := r.RecentAudit(ctx, 100)
		require.NoError(t, err)
		assert.Len(t, after, len(entries), "a use is no row")
	})

	// A revoke frees the name: the next token under that name is another
	// token, and each of the two is listed under the name it was called.
	t.Run("a revoked token frees its name", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		row := &store.AuditRow{Actor: store.ScopeAdmin, Action: actionTokenCreate}
		first, err := r.CreateToken(ctx, "agent", "hash-1", "mem_", []string{store.ScopeRead}, nil, row)
		require.NoError(t, err)
		require.NoError(t, r.RevokeToken(ctx, first.ID, &store.AuditRow{Actor: store.ScopeAdmin, Action: actionTokenRevoke}))

		old, err := r.GetTokenByHash(ctx, "hash-1")
		require.NoError(t, err)
		assert.Equal(t, "agent"+store.RevokedMark+first.ID[:8], old.Name, "the node's name is the form no create accepts")
		assert.Equal(t, "agent", old.Called)
		assert.Equal(t, "agent", old.DisplayName(), "a listing answers the name it was called")
		assert.False(t, old.Active())
		_, err = r.GetTokenByName(ctx, "agent")
		require.ErrorIs(t, err, store.ErrNotFound, "the name is on no node now")

		second, err := r.CreateToken(ctx, "agent", "hash-2", "mem_", []string{store.ScopeWrite}, nil, row)
		require.NoError(t, err, "the name is free again")
		assert.NotEqual(t, first.ID, second.ID)
		assert.Empty(t, second.Called, "a live token has no `called`")
		byName, err := r.GetTokenByName(ctx, "agent")
		require.NoError(t, err)
		assert.Equal(t, second.ID, byName.ID)

		tokens, err := r.ListTokens(ctx)
		require.NoError(t, err)
		require.Len(t, tokens, 2)
		assert.Equal(t, []string{second.ID, first.ID}, tokenIDs(tokens))
		assert.Equal(t, []string{"agent", "agent"}, []string{tokens[0].DisplayName(), tokens[1].DisplayName()},
			"each is listed under the name it was called")

		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 3)
		for _, e := range entries {
			assert.Equal(t, store.ScopeAdmin, e.Actor)
		}
	})
}

// tokenIDs is the ids of the tokens, in their order.
func tokenIDs(tokens []store.Token) []string {
	out := make([]string, len(tokens))
	for i := range tokens {
		out[i] = tokens[i].ID
	}
	return out
}
