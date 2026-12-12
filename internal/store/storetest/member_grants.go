package storetest

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// MemberGrants is the suite of one grant of one user, through the store: a give, a change and a take-off move one
// row and leave the user's other grants as they were; an owner's hand touches no grant at owner; a member keeps at
// least one base; and the grants of one base are listed in login order.
func MemberGrants(t *testing.T, newStore Factory) {
	t.Helper()
	ctx := t.Context()

	t.Run("a give and a change move one grant and leave the others", func(t *testing.T) {
		r := newStore(t)
		beta, gamma, ops := baseOf(ctx, t, r, "beta"), baseOf(ctx, t, r, "gamma"), baseOf(ctx, t, r, "ops")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser, grantsOf(ops.ID, beta.ID), nil)
		require.NoError(t, err)
		audit := &store.AuditRow{Actor: "user:owner", Action: "member.grant", Extra: map[string]any{"login": "ada"}}
		rows := func() int {
			all, err := r.RecentAudit(ctx, 100)
			require.NoError(t, err)
			return len(all)
		}
		before := rows()

		require.NoError(t, r.SetUserBundleGrant(ctx, ada.ID, store.Grant{ID: gamma.ID, Level: store.LevelRead, Groups: []string{"tasks"}}, store.OwnersHand, audit))
		got, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Grant{
			{ID: beta.ID, Slug: "beta", Level: store.LevelWrite},
			{ID: gamma.ID, Slug: "gamma", Level: store.LevelRead, Groups: []string{"tasks"}},
			{ID: ops.ID, Slug: "ops", Level: store.LevelWrite},
		}, got.Bundles, "in slug order, the two others as they were")
		assert.Equal(t, before+1, rows(), "a grant given writes its row")

		require.NoError(t, r.SetUserBundleGrant(ctx, ada.ID, store.Grant{ID: gamma.ID, Level: store.LevelWrite}, store.OwnersHand, audit))
		got, err = r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Grant{
			{ID: beta.ID, Slug: "beta", Level: store.LevelWrite},
			{ID: gamma.ID, Slug: "gamma", Level: store.LevelWrite},
			{ID: ops.ID, Slug: "ops", Level: store.LevelWrite},
		}, got.Bundles, "the change moved the level and the groups; the others stand")
		assert.Equal(t, before+2, rows(), "a grant changed writes its row")

		// The same grant again moves nothing: no row.
		require.NoError(t, r.SetUserBundleGrant(ctx, ada.ID, store.Grant{ID: gamma.ID, Level: store.LevelWrite}, store.OwnersHand, audit))
		assert.Equal(t, before+2, rows(), "the same grant again writes no row")
	})

	t.Run("an owner's hand touches no grant at owner; an administrator's does", func(t *testing.T) {
		r := newStore(t)
		ops := baseOf(ctx, t, r, "ops")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelOwner}}, nil)
		require.NoError(t, err)
		rows := func() int {
			all, err := r.RecentAudit(ctx, 100)
			require.NoError(t, err)
			return len(all)
		}
		before := rows()

		assert.ErrorIs(t, r.SetUserBundleGrant(ctx, ada.ID, store.Grant{ID: ops.ID, Level: store.LevelWrite}, store.OwnersHand, nil), store.ErrOwnerGrant)
		assert.ErrorIs(t, r.RemoveUserBundle(ctx, ada.ID, ops.ID, store.OwnersHand, nil), store.ErrOwnerGrant)
		assert.Equal(t, before, rows(), "a refused write writes no row")
		got, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Grant{{ID: ops.ID, Slug: "ops", Level: store.LevelOwner}}, got.Bundles)

		require.NoError(t, r.SetUserBundleGrant(ctx, ada.ID, store.Grant{ID: ops.ID, Level: store.LevelWrite}, store.AdministratorsHand, nil))
		got, err = r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Grant{{ID: ops.ID, Slug: "ops", Level: store.LevelWrite}}, got.Bundles)
	})

	t.Run("a member keeps at least one base, and the last grant of an admin goes", func(t *testing.T) {
		r := newStore(t)
		ops := baseOf(ctx, t, r, "ops")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser, grantsOf(ops.ID), nil)
		require.NoError(t, err)
		bob, err := r.CreateUserAs(ctx, "bob", hashOfBob, store.RoleAdmin, grantsOf(ops.ID), nil)
		require.NoError(t, err)

		assert.ErrorIs(t, r.RemoveUserBundle(ctx, ada.ID, ops.ID, store.AdministratorsHand, nil), store.ErrUserNoBundle)
		got, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Len(t, got.Bundles, 1, "the last base stands")

		require.NoError(t, r.RemoveUserBundle(ctx, bob.ID, ops.ID, store.OwnersHand, nil))
		got, err = r.GetUser(ctx, bob.ID)
		require.NoError(t, err)
		assert.Empty(t, got.Bundles, "an admin's list may be emptied")
		// The same call again: the user is no member of the base, nothing is taken off and it is no error.
		require.NoError(t, r.RemoveUserBundle(ctx, bob.ID, ops.ID, store.OwnersHand, nil))
	})

	t.Run("an unknown user is not found, and a base not stored gets no row", func(t *testing.T) {
		r := newStore(t)
		ops := baseOf(ctx, t, r, "ops")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser, grantsOf(ops.ID), nil)
		require.NoError(t, err)
		assert.ErrorIs(t, r.SetUserBundleGrant(ctx, "nobody", store.Grant{ID: ops.ID, Level: store.LevelRead}, store.OwnersHand, nil), store.ErrNotFound)
		assert.ErrorIs(t, r.RemoveUserBundle(ctx, "nobody", ops.ID, store.OwnersHand, nil), store.ErrNotFound)
		assert.ErrorIs(t, r.SetUserBundleGrant(ctx, ada.ID, store.Grant{ID: "no-such-base", Level: store.LevelRead}, store.OwnersHand, nil), store.ErrNotFound)
		got, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Len(t, got.Bundles, 1)
	})

	t.Run("the grants of one base are listed in login order, each with its level and its groups", func(t *testing.T) {
		r := newStore(t)
		ops := baseOf(ctx, t, r, "ops")
		cyr, err := r.CreateUserAs(ctx, "cyr", hashOfBob, store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelRead, Groups: []string{"lint"}}}, nil)
		require.NoError(t, err)
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelOwner}}, nil)
		require.NoError(t, err)
		members, err := r.BundleGrants(ctx, ops.ID)
		require.NoError(t, err)
		require.Len(t, members, 2)
		assert.Equal(t, "ada", members[0].Login)
		assert.Equal(t, ada.ID, members[0].UserID)
		assert.Equal(t, store.LevelOwner, members[0].Level)
		assert.Nil(t, members[0].Groups, "a grant that names none carries nil")
		assert.Equal(t, "cyr", members[1].Login)
		assert.Equal(t, store.LevelRead, members[1].Level)
		assert.Equal(t, []string{"lint"}, members[1].Groups)
		assert.WithinDuration(t, cyr.CreatedAt, members[1].CreatedAt, 0, "a member's time is the account's")

		none, err := r.BundleGrants(ctx, "no-such-base")
		require.NoError(t, err)
		assert.Empty(t, none)
	})
}

// baseOf stores one base for the suite's cases, through the context they hold: each case asks with its own.
func baseOf(ctx context.Context, t *testing.T, r store.Store, slug string) *store.Bundle {
	t.Helper()
	b, err := r.UpsertBundle(ctx, slug, slug, "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	return b
}
