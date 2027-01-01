package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// UserRoles is the suite of a console user's role and the bundles they are given, through the store: the last
// admin who can sign in is neither demoted nor disabled — a disabled one does not count, and two taking one
// away at once leave one —, a user is made only where a bundle is given, a grant goes with its bundle, carries
// its level, and a session is read with the user's grants as they stand.
func UserRoles(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("two admins demoting themselves at once leave one", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ops, beta := seedBundle(t, r, "ops"), seedBundle(t, r, "beta")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleAdmin, grantsOf(ops.ID), nil)
		require.NoError(t, err)
		bob, err := r.CreateUserAs(ctx, "bob", hashOfBob, store.RoleAdmin, grantsOf(beta.ID), nil)
		require.NoError(t, err)
		assert.Equal(t, store.RoleAdmin, ada.Role, "an admin may hold a grant")
		require.Len(t, ada.Bundles, 1)
		assert.Equal(t, store.Grant{ID: ops.ID, Slug: "ops", Level: store.LevelWrite}, ada.Bundles[0], "a grant with no level is at write")

		// Each holds a bundle, so one guard is left: the admins are locked in id order and counted where
		// they stand, and the count must stay above one.
		start := make(chan struct{})
		results := make(chan error, 2)
		var wg sync.WaitGroup
		for _, id := range []string{ada.ID, bob.ID} {
			wg.Go(func() {
				<-start
				results <- r.SetUserRole(ctx, id, store.RoleUser, nil)
			})
		}
		close(start)
		wg.Wait()
		close(results)
		demoted, refused := 0, 0
		for err := range results {
			switch {
			case err == nil:
				demoted++
			case errors.Is(err, store.ErrLastAdmin):
				refused++
			default:
				t.Errorf("a demotion answered %v", err)
			}
		}
		assert.Equal(t, 1, demoted, "one is made a user")
		assert.Equal(t, 1, refused, "the other is refused: the last admin is not demoted")
		admins := 0
		users, err := r.ListUsers(ctx)
		require.NoError(t, err)
		for _, u := range users {
			if u.Role == store.RoleAdmin {
				admins++
				assert.ErrorIs(t, r.SetUserRole(ctx, u.ID, store.RoleUser, nil), store.ErrLastAdmin, "and again the one left")
			}
		}
		assert.Equal(t, 1, admins, "one admin stands")

		// A user given no bundle is not made a user, and an unknown id is not found.
		cy, err := r.CreateUserAs(ctx, "cy", hashOfAda, store.RoleAdmin, nil, nil)
		require.NoError(t, err)
		assert.Empty(t, cy.Bundles)
		assert.ErrorIs(t, r.SetUserRole(ctx, cy.ID, store.RoleUser, nil), store.ErrUserNoBundle)
		assert.ErrorIs(t, r.SetUserRole(ctx, "nobody", store.RoleUser, nil), store.ErrNotFound)
	})

	// The rule is of an administrator who can sign in — an enabled one — and one count guards the two writes that
	// can take such an administrator away, a demotion and a disabling. A disabled admin is not counted: with one
	// enabled and one disabled, the enabled one is refused; with two enabled, the first may go. A write that takes
	// nobody who can sign in away lands — a disabled admin is demoted, a user who is no admin is disabled, a door is
	// opened — and a refusal writes no row.
	t.Run("the last admin who can sign in is neither demoted nor disabled", func(t *testing.T) {
		type write struct {
			action string
			call   func(ctx context.Context, r store.Store, id string, audit *store.AuditRow) error
		}
		type step struct {
			write
			login   string
			refused bool
		}
		disable := write{"user.disable", func(ctx context.Context, r store.Store, id string, audit *store.AuditRow) error {
			return r.SetUserDisabled(ctx, id, true, audit)
		}}
		enable := write{"user.enable", func(ctx context.Context, r store.Store, id string, audit *store.AuditRow) error {
			return r.SetUserDisabled(ctx, id, false, audit)
		}}
		demote := write{"user.role", func(ctx context.Context, r store.Store, id string, audit *store.AuditRow) error {
			return r.SetUserRole(ctx, id, store.RoleUser, audit)
		}}

		cases := []struct {
			name    string
			enabled []string // the admins whose door is open
			closed  []string // the admins whose door is closed already
			members []string // the users of role user
			steps   []step   // in order, each on one user: refused, or it lands
			able    []string // the admins who can sign in at the end, in login order
		}{
			{
				name:    "the only admin is not disabled",
				enabled: []string{"ada"},
				steps:   []step{{disable, "ada", true}},
				able:    []string{"ada"},
			},
			{
				name:    "the only admin is not demoted",
				enabled: []string{"ada"},
				steps:   []step{{demote, "ada", true}},
				able:    []string{"ada"},
			},
			{
				name:    "a disabled admin does not count: the enabled one is not disabled",
				enabled: []string{"ada"}, closed: []string{"cy"},
				steps: []step{{disable, "ada", true}},
				able:  []string{"ada"},
			},
			{
				name:    "a disabled admin does not count: the enabled one is not demoted",
				enabled: []string{"ada"}, closed: []string{"cy"},
				steps: []step{{demote, "ada", true}},
				able:  []string{"ada"},
			},
			{
				name:    "a disabled admin is demoted: nobody who can sign in is taken away",
				enabled: []string{"ada"}, closed: []string{"cy"},
				steps: []step{{demote, "cy", false}},
				able:  []string{"ada"},
			},
			{
				name:    "two enabled: the first is disabled and the second is not",
				enabled: []string{"ada", "bob"},
				steps:   []step{{disable, "ada", false}, {disable, "bob", true}},
				able:    []string{"bob"},
			},
			{
				name:    "two enabled: the first is demoted and the second is not",
				enabled: []string{"ada", "bob"},
				steps:   []step{{demote, "ada", false}, {demote, "bob", true}},
				able:    []string{"bob"},
			},
			{
				name:    "one closes the other's door, then is not demoted",
				enabled: []string{"ada", "bob"},
				steps:   []step{{disable, "bob", false}, {demote, "ada", true}},
				able:    []string{"ada"},
			},
			{
				name:    "one demotes the other, then is not disabled",
				enabled: []string{"ada", "bob"},
				steps:   []step{{demote, "bob", false}, {disable, "ada", true}},
				able:    []string{"ada"},
			},
			{
				name:    "a door is opened again, whoever else can sign in",
				enabled: []string{"ada", "bob"},
				steps:   []step{{disable, "bob", false}, {enable, "bob", false}},
				able:    []string{"ada", "bob"},
			},
			{
				name:    "a user who is no admin is disabled though no admin stands",
				members: []string{"dan"},
				steps:   []step{{disable, "dan", false}},
				able:    []string{},
			}}
		for i := range cases {
			c := &cases[i]
			t.Run(c.name, func(t *testing.T) {
				r := newStore(t)
				ctx := t.Context()
				// Each holds a base, so a demotion is refused by the count and never by an empty grant.
				ops := seedBundle(t, r, "ops")
				users := make(map[string]*store.User)
				for _, g := range []struct {
					logins []string
					role   string
					closed bool
				}{
					{c.enabled, store.RoleAdmin, false},
					{c.closed, store.RoleAdmin, true},
					{c.members, store.RoleUser, false},
				} {
					for _, login := range g.logins {
						u, err := r.CreateUserAs(ctx, login, hashOfAda, g.role, grantsOf(ops.ID), nil)
						require.NoError(t, err)
						if g.closed {
							require.NoError(t, r.SetUserDisabled(ctx, u.ID, true, nil))
						}
						users[login] = u
					}
				}
				rows := func() int {
					all, err := r.RecentAudit(ctx, 100)
					require.NoError(t, err)
					return len(all)
				}

				for i, s := range c.steps {
					before := rows()
					err := s.call(ctx, r, users[s.login].ID, &store.AuditRow{Actor: harnessCLI, Action: s.action})
					at := fmt.Sprintf("step %d, %s %s", i+1, s.action, s.login)
					if s.refused {
						assert.ErrorIs(t, err, store.ErrLastAdmin, at)
						assert.Equal(t, before, rows(), "%s: a refused write writes no row", at)
						continue
					}
					require.NoError(t, err, at)
					assert.Equal(t, before+1, rows(), "%s: a write that lands writes its row", at)
				}

				listed, err := r.ListUsers(ctx)
				require.NoError(t, err)
				able := []string{}
				for _, u := range listed {
					if u.Role == store.RoleAdmin && u.DisabledAt == nil {
						able = append(able, u.Login)
					}
				}
				assert.Equal(t, c.able, able, "the admins who can sign in at the end, in login order")
			})
		}
	})

	t.Run("a disabling and a demotion at once leave one who can sign in", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ops, beta := seedBundle(t, r, "ops"), seedBundle(t, r, "beta")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleAdmin, grantsOf(ops.ID), nil)
		require.NoError(t, err)
		bob, err := r.CreateUserAs(ctx, "bob", hashOfBob, store.RoleAdmin, grantsOf(beta.ID), nil)
		require.NoError(t, err)

		start := make(chan struct{})
		results := make(chan error, 2)
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			results <- r.SetUserDisabled(ctx, ada.ID, true, nil)
		})
		wg.Go(func() {
			<-start
			results <- r.SetUserRole(ctx, bob.ID, store.RoleUser, nil)
		})
		close(start)
		wg.Wait()
		close(results)
		landed, refused := 0, 0
		for err := range results {
			switch {
			case err == nil:
				landed++
			case errors.Is(err, store.ErrLastAdmin):
				refused++
			default:
				t.Errorf("a write answered %v", err)
			}
		}
		assert.Equal(t, 1, landed, "one write lands")
		assert.Equal(t, 1, refused, "the other is refused: the last admin who can sign in stays")
		users, err := r.ListUsers(ctx)
		require.NoError(t, err)
		able := 0
		for _, u := range users {
			if u.Role == store.RoleAdmin && u.DisabledAt == nil {
				able++
			}
		}
		assert.Equal(t, 1, able, "one admin who can sign in stands")
	})

	t.Run("a grant goes with its bundle, and a session is read with the grants as they stand", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ops, beta := seedBundle(t, r, "ops"), seedBundle(t, r, "beta")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser, grantsOf(beta.ID, ops.ID), nil)
		require.NoError(t, err)
		require.Len(t, ada.Bundles, 2)
		live := mustSession(t, r, ada, 43, sessionTTL)
		require.Equal(t, store.RoleUser, live.Role)
		assert.ElementsMatch(t, []string{ops.ID, beta.ID}, idsOf(live.Grants))

		// The audit row rides the request that moved something. A bundle taken is not in the next read of the
		// same session; a user keeps at least one, and the refusal writes no row.
		rows := func() int {
			all, err := r.RecentAudit(ctx, 100)
			require.NoError(t, err)
			return len(all)
		}
		before := rows()
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, grantsOf(beta.ID), &store.AuditRow{Actor: "cli:user", Action: "user.bundles"}))
		assert.Equal(t, before+1, rows(), "one row for the grant that moved")
		sess, err := r.GetSession(ctx, live.Hash)
		require.NoError(t, err)
		assert.Equal(t, []string{beta.ID}, idsOf(sess.Grants))
		assert.ErrorIs(t, r.SetUserBundles(ctx, ada.ID, nil, nil), store.ErrUserNoBundle)
		assert.Equal(t, before+1, rows(), "a refused write writes no row")
		assert.ErrorIs(t, r.SetUserBundles(ctx, "nobody", nil, nil), store.ErrNotFound)

		// The same list again moves nothing: no row.
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, grantsOf(beta.ID, beta.ID), &store.AuditRow{Actor: "cli:user", Action: "user.bundles"}))
		assert.Equal(t, before+1, rows(), "the same list again writes no row")

		// The last bundle deleted: the cascade takes the grant. What is left is no grant — an empty list
		// is every bundle — so the session is refused as a disabled user's is, never read as a grant of all.
		require.NoError(t, r.DeleteBundle(ctx, "beta", nil))
		_, err = r.GetSession(ctx, live.Hash)
		assert.ErrorIs(t, err, store.ErrUserDisabled)
		got, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Empty(t, got.Bundles)
		assert.Equal(t, store.RoleUser, got.Role, "the role stands: it is the grant that went")
	})

	t.Run("a grant carries its level and its groups, and a move of either writes a row", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ops, docs := seedBundle(t, r, "ops"), seedBundle(t, r, "docs")
		ada, err := r.CreateUserAs(ctx, "ada", hashOfAda, store.RoleUser,
			[]store.Grant{{ID: ops.ID, Level: store.LevelOwner, Groups: []string{"tasks"}}, {ID: docs.ID, Level: store.LevelRead}}, nil)
		require.NoError(t, err)
		// In slug order, with the slug, the level and the groups: what /me answers is read from here.
		assert.Equal(t, []store.Grant{{ID: docs.ID, Slug: "docs", Level: store.LevelRead}, {ID: ops.ID, Slug: "ops", Level: store.LevelOwner, Groups: []string{"tasks"}}}, ada.Bundles)

		live := mustSession(t, r, ada, 44, sessionTTL)
		sess, err := r.GetSession(ctx, live.Hash)
		require.NoError(t, err)
		// The session reads the grants under the primary key of the bases, the user's row in slug order: the
		// grants, their levels and their groups are the same, and the order is each read's own.
		assert.ElementsMatch(t, ada.Bundles, sess.Grants, "the session answers the grants of the user's row")

		rows := func() int {
			all, err := r.RecentAudit(ctx, 100)
			require.NoError(t, err)
			return len(all)
		}
		before := rows()
		audit := &store.AuditRow{Actor: "cli:user", Action: "user.bundles"}
		// The same bases at the same levels and the same groups again: nothing moves, no row — and the session reads them still.
		same := []store.Grant{{ID: ops.ID, Level: store.LevelOwner, Groups: []string{"tasks"}}, {ID: docs.ID, Level: store.LevelRead}}
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, same, audit))
		assert.Equal(t, before, rows(), "the same list with the same levels writes no row")

		// A level moved moves one: a row, and the next read of the same session answers the new level.
		moved := []store.Grant{{ID: ops.ID, Level: store.LevelRead, Groups: []string{"tasks"}}, {ID: docs.ID, Level: store.LevelWrite}}
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, moved, audit))
		assert.Equal(t, before+1, rows(), "one row for the level that moved")
		sess, err = r.GetSession(ctx, live.Hash)
		require.NoError(t, err)
		assert.ElementsMatch(t, []store.Grant{{ID: docs.ID, Slug: "docs", Level: store.LevelWrite}, {ID: ops.ID, Slug: "ops", Level: store.LevelRead, Groups: []string{"tasks"}}}, sess.Grants)

		// The groups moved, the levels as they were: one row, and the next read answers the new groups.
		regrouped := []store.Grant{{ID: ops.ID, Level: store.LevelRead, Groups: []string{"lint"}}, {ID: docs.ID, Level: store.LevelWrite}}
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, regrouped, audit))
		assert.Equal(t, before+2, rows(), "one row for the groups that moved")
		sess, err = r.GetSession(ctx, live.Hash)
		require.NoError(t, err)
		assert.ElementsMatch(t, []store.Grant{{ID: docs.ID, Slug: "docs", Level: store.LevelWrite}, {ID: ops.ID, Slug: "ops", Level: store.LevelRead, Groups: []string{"lint"}}}, sess.Grants)
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, regrouped, audit))
		assert.Equal(t, before+2, rows(), "the same groups again write no row")

		// A grant with no level and no group is written at write with every group, the column's defaults.
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, grantsOf(ops.ID), audit))
		sess, err = r.GetSession(ctx, live.Hash)
		require.NoError(t, err)
		assert.Equal(t, []store.Grant{{ID: ops.ID, Slug: "ops", Level: store.LevelWrite}}, sess.Grants)
	})
}

// grantsOf is a list of bundles as grants at write: what a grant gave before levels were recorded.
func grantsOf(ids ...string) []store.Grant {
	out := make([]store.Grant, 0, len(ids))
	for _, id := range ids {
		out = append(out, store.Grant{ID: id, Level: store.LevelWrite})
	}
	return out
}

// idsOf answers the ids of a session's grants.
func idsOf(grants []store.Grant) []string {
	out := make([]string, 0, len(grants))
	for _, g := range grants {
		out = append(out, g.ID)
	}
	return out
}
