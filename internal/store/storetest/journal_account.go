package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// JournalOfAnAccount is the suite of a page narrowed to a session's rows, through the store: the calls of the
// account — of its sessions and of the tokens made for it — and every row of the bases named, the two ORed and
// the page's own filters ANDed over them.
func JournalOfAnAccount(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()
	r := newStore(t)
	ops, _ := seedBundle(t, r, "ops"), seedBundle(t, r, "beta") // the rows name a base by its slug, as a call sends it
	ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelOwner}}, nil)
	require.NoError(t, err)
	bob, err := r.CreateUserAs(ctx, "bob", hashOfBob, store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelRead}}, nil)
	require.NoError(t, err)
	first, second := mustSession(t, r, bob, 71, sessionTTL), mustSession(t, r, bob, 72, sessionTTL)
	tool, err := r.CreateTokenFor(ctx, bob.ID, "bob-tool", "hash-bob", "mem_", []string{store.ScopeRead}, nil, nil, nil, nil)
	require.NoError(t, err)
	own := mustSession(t, r, ada, 74, sessionTTL)
	at := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	row := func(tokenID, bundle string) {
		t.Helper()
		require.NoError(t, r.Journal(ctx, store.JournalEntry{At: at, TokenID: tokenID, Actor: "x", Kind: store.JournalTool, Name: "memory_search", Bundle: bundle, Status: store.JournalAnswered, Ms: 1}))
	}
	row(first.ID, "ops")
	row(first.ID, "beta")
	row(second.ID, "ops")
	row(tool.ID, "")
	row(own.ID, "ops")
	row("stranger", "ops")
	row("stranger", "beta")

	page := func(f store.JournalFilter) []store.JournalEntry {
		t.Helper()
		rows, _, _, err := r.JournalPageIn(ctx, 0, 100, &f)
		require.NoError(t, err)
		return rows
	}

	t.Run("an owner sees their own calls and every call on the base they own, and no other", func(t *testing.T) {
		// Four rows: the owner's own call on the base, the member's two on it and the stranger's.
		rows := page(store.JournalFilter{Account: ada.ID, Bundles: []string{"ops"}})
		require.Len(t, rows, 4)
		var onBeta int
		seen := map[string]bool{}
		for i := range rows {
			if rows[i].Bundle == "beta" {
				onBeta++
			}
			seen[rows[i].TokenID] = true
		}
		assert.Zero(t, onBeta, "a row of another base is not the owner's")
		assert.Equal(t, map[string]bool{own.ID: true, first.ID: true, second.ID: true, "stranger": true}, seen,
			"every call on the base, and no call of a member's token that names no base")
	})

	t.Run("a member sees the calls of their account alone: its sessions and the tokens made for it", func(t *testing.T) {
		rows := page(store.JournalFilter{Account: bob.ID})
		require.Len(t, rows, 4)
		for i := range rows {
			assert.Contains(t, []string{first.ID, second.ID, tool.ID}, rows[i].TokenID)
		}
		narrowed := page(store.JournalFilter{Account: bob.ID, Bundle: "beta"})
		require.Len(t, narrowed, 1)
		assert.Equal(t, first.ID, narrowed[0].TokenID, "the page's own filter stands over the account's")
	})

	t.Run("the bases alone narrow the page, and a filter left empty is every row", func(t *testing.T) {
		rows := page(store.JournalFilter{Bundles: []string{"beta"}})
		assert.Len(t, rows, 2)
		assert.Len(t, page(store.JournalFilter{}), 7)
		none := page(store.JournalFilter{Account: "nobody"})
		assert.NotNil(t, none)
		assert.Empty(t, none, "an empty page is an empty list, never a nil one")
		other := page(store.JournalFilter{Account: ada.ID, Bundles: []string{"ops"}, Bundle: "beta"})
		assert.Empty(t, other, "the owner's own calls name no other base")
	})
}
