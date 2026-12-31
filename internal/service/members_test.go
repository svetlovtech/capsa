package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The members of a base under an owner's hand, through the service: a grant is given, changed and taken off one
// user at a time, within the bounds of the hand; an administrator's hand reaches further; a member keeps at least
// one base; and the audit rows name the actor, the base and the user.
func TestTheMembersOfABaseUnderAnOwnersHand(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	const ownerActor, adminActor = "user:owner", "admin:ada"
	for _, slug := range []string{"docs", "ops"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "", "")
		require.NoError(t, err)
	}
	_, err := svc.console.AddUserAs(ctx, "cli:user", "owner", testPassword, RoleUser, []string{"ops:owner", "docs:write"})
	require.NoError(t, err)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleUser, []string{"docs:read"})
	require.NoError(t, err)
	_, err = svc.console.AddUser(ctx, "cli:user", "ada", testPassword)
	require.NoError(t, err)
	rowsOf := func(action string) (n int, actors []string) {
		for _, row := range recentRows(t, repo, 100) {
			if row.Action == action {
				n++
				actors = append(actors, row.Actor)
			}
		}
		return n, actors
	}

	// An owner gives a member their base at read, with one tool group: the member's other base stands as it was.
	amy, err := svc.SetMemberGrant(ctx, ownerActor, "ops", "Amy ", LevelRead, []string{"tasks"}, Owner)
	require.NoError(t, err)
	assert.Equal(t, "amy", amy.Login, "the login as the service stores it")
	assert.Equal(t, store.Member{UserID: amy.UserID, Login: "amy", Level: LevelRead, Groups: []string{"tasks"}, CreatedAt: amy.CreatedAt}, *amy)
	grants, err := svc.console.UserGrants(ctx, "amy")
	require.NoError(t, err)
	assert.Equal(t, []Grant{{Slug: "docs", Level: LevelRead}, {Slug: "ops", Level: LevelRead, Groups: []string{"tasks"}}}, grants)

	// The bounds of an owner's hand, each before anything is written.
	_, err = svc.SetMemberGrant(ctx, ownerActor, "ops", "amy", LevelOwner, nil, Owner)
	require.ErrorIs(t, err, ErrOwnersHand, "the level owner is an administrator's to give")
	_, err = svc.SetMemberGrant(ctx, ownerActor, "ops", "owner", LevelWrite, nil, Owner)
	require.ErrorIs(t, err, ErrOwnersHand, "an owner does not move their own grant")
	_, err = svc.SetMemberGrant(ctx, "user:amy", "ops", "amy", LevelRead, nil, BelowOwner)
	require.ErrorIs(t, err, ErrBelowOwner, "a member below owner does not manage the base")
	_, err = svc.SetMemberGrant(ctx, ownerActor, "ops", "ada", LevelRead, nil, Owner)
	require.ErrorIs(t, err, ErrMemberIsAdmin, "an administrator's account is not made a member")
	grants, err = svc.console.UserGrants(ctx, "amy")
	require.NoError(t, err)
	assert.Len(t, grants, 2, "a refused write wrote nothing")

	// An administrator's hand gives owner; from there an owner's hand no longer moves the grant.
	_, err = svc.SetMemberGrant(ctx, adminActor, "ops", "amy", LevelOwner, nil, Administrator)
	require.NoError(t, err)
	_, err = svc.SetMemberGrant(ctx, ownerActor, "ops", "amy", LevelRead, nil, Owner)
	require.ErrorIs(t, err, ErrOwnersHand, "another owner's grant is not an owner's to change")
	_, err = svc.SetMemberGrant(ctx, adminActor, "ops", "amy", LevelWrite, nil, Administrator)
	require.NoError(t, err)

	// The same grant again moves nothing: no row.
	before, _ := rowsOf("member.set")
	_, err = svc.SetMemberGrant(ctx, adminActor, "ops", "amy", LevelWrite, nil, Administrator)
	require.NoError(t, err)
	after, _ := rowsOf("member.set")
	assert.Equal(t, before, after, "the same grant again writes no row")

	// The members of a base, in login order, each with the level.
	members, err := svc.BundleMembers(ctx, "ops")
	require.NoError(t, err)
	require.Len(t, members, 2)
	assert.Equal(t, []string{"amy", "owner"}, []string{members[0].Login, members[1].Login})
	assert.Equal(t, []string{LevelWrite, LevelOwner}, []string{members[0].Level, members[1].Level})
	_, err = svc.BundleMembers(ctx, "nope")
	assert.ErrorIs(t, err, ErrNoBundle)

	// Taken off: an owner's hand takes a member off, and a member keeps at least one base.
	require.NoError(t, svc.RemoveMember(ctx, ownerActor, "ops", "amy", Owner))
	assert.ErrorIs(t, svc.RemoveMember(ctx, ownerActor, "docs", "amy", Owner), store.ErrUserNoBundle, "the last base stands")
	assert.ErrorIs(t, svc.RemoveMember(ctx, ownerActor, "ops", "owner", Owner), ErrOwnersHand, "an owner does not take themselves off their base")
	assert.ErrorIs(t, svc.RemoveMember(ctx, ownerActor, "ops", "ada", Owner), ErrMemberIsAdmin)
	assert.ErrorIs(t, svc.RemoveMember(ctx, "user:amy", "ops", "owner", BelowOwner), ErrBelowOwner)
	// An administrator takes the last owner off a base.
	require.NoError(t, svc.RemoveMember(ctx, adminActor, "ops", "owner", Administrator))
	members, err = svc.BundleMembers(ctx, "ops")
	require.NoError(t, err)
	assert.Empty(t, members, "an empty list, never a nil one")
	grants, err = svc.console.UserGrants(ctx, "amy")
	require.NoError(t, err)
	assert.Equal(t, []Grant{{Slug: "docs", Level: LevelRead}}, grants, "the other base stands")

	// An unknown login and an unknown base, the grammar, and a user who is not a member.
	_, err = svc.SetMemberGrant(ctx, ownerActor, "ops", "nobody", LevelRead, nil, Owner)
	assert.ErrorIs(t, err, ErrMemberIsAdmin, "an owner's line tells no account's existence or role")
	_, err = svc.SetMemberGrant(ctx, ownerActor, "nope", "amy", LevelRead, nil, Owner)
	assert.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.SetMemberGrant(ctx, ownerActor, "ops", "amy", "root", nil, Owner)
	assert.ErrorIs(t, err, ErrBadLevel)
	_, err = svc.SetMemberGrant(ctx, ownerActor, "ops", "amy", LevelRead, []string{"nope"}, Owner)
	assert.ErrorIs(t, err, ErrBadToolGroup)
	assert.ErrorIs(t, svc.RemoveMember(ctx, ownerActor, "nope", "amy", Owner), ErrNoBundle)

	// The audit rows name the actor: every row is the caller's own. The detail is identifiers — a slug and a login.
	set, setActors := rowsOf("member.set")
	removed, removedActors := rowsOf("member.remove")
	assert.Equal(t, 3, set, "the gives and the changes that moved a grant, and no refused write")
	assert.Equal(t, 2, removed)
	for _, actor := range append(setActors, removedActors...) {
		assert.Contains(t, []string{ownerActor, adminActor}, actor)
	}
	for _, row := range recentRows(t, repo, 100) {
		if row.Action == "member.set" || row.Action == "member.remove" {
			assert.NotContains(t, string(row.Detail), testPassword)
		}
	}
}

// The record and the deletion of a base by an owner's hand, through the service: the title and the description
// are written as given and the slug never moves; the same record again writes no row; an owner deletes under the
// base's slug typed again, exactly, and an administrator as today; and the audit rows name the actor.
func TestTheRecordAndTheDeletionOfABaseByAnOwner(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	const ownerActor, adminActor = "user:owner", "admin:ada"
	for _, slug := range []string{"docs", "ops", "spare"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "Docs", "what we write")
		require.NoError(t, err)
	}
	rowsOf := func(action string) (n int, actors []string) {
		for _, row := range recentRows(t, repo, 100) {
			if row.Action == action {
				n++
				actors = append(actors, row.Actor)
			}
		}
		return n, actors
	}

	// Below an owner nothing is written.
	_, err := svc.UpdateBundle(ctx, ownerActor, "docs", new("New"), new(""), BelowOwner)
	require.ErrorIs(t, err, ErrBelowOwner)
	require.ErrorIs(t, svc.DeleteBundleAs(ctx, ownerActor, "docs", "docs", BelowOwner), ErrBelowOwner)

	// The record: as given, the slug standing.
	b, err := svc.UpdateBundle(ctx, ownerActor, "docs", new("The docs"), new("How we write"), Owner)
	require.NoError(t, err)
	assert.Equal(t, "docs", b.Slug)
	assert.Equal(t, "The docs", b.Title)
	assert.Equal(t, "How we write", b.Description)
	stored, err := svc.bundle(ctx, "docs")
	require.NoError(t, err)
	assert.Equal(t, "The docs", stored.Title)
	assert.Equal(t, "How we write", stored.Description)

	// An empty title is the slug, as on a creation; an empty description empties it.
	b, err = svc.UpdateBundle(ctx, ownerActor, "ops", new(""), new(""), Owner)
	require.NoError(t, err)
	assert.Equal(t, "ops", b.Title)
	assert.Empty(t, b.Description)

	// The same record again moves nothing: no row.
	before, _ := rowsOf("bundle.update")
	_, err = svc.UpdateBundle(ctx, ownerActor, "ops", new(""), new(""), Owner)
	require.NoError(t, err)
	after, _ := rowsOf("bundle.update")
	assert.Equal(t, before, after, "the same record again writes no row")

	// A change that gives nothing moves nothing: no row.
	before, _ = rowsOf("bundle.update")
	same, err := svc.UpdateBundle(ctx, ownerActor, "ops", nil, nil, Owner)
	require.NoError(t, err)
	assert.Equal(t, "ops", same.Title)
	after, _ = rowsOf("bundle.update")
	assert.Equal(t, before, after, "a change that gives nothing writes no row")

	// An unknown base.
	_, err = svc.UpdateBundle(ctx, ownerActor, "nope", new("New"), new(""), Owner)
	assert.ErrorIs(t, err, ErrNoBundle)
	assert.ErrorIs(t, svc.DeleteBundleAs(ctx, ownerActor, "nope", "nope", Owner), ErrNoBundle)

	// The deletion: an owner's hand wants the slug typed again, exactly; a refused one leaves the base.
	require.ErrorIs(t, svc.DeleteBundleAs(ctx, ownerActor, "docs", "", Owner), ErrConfirmSlug)
	require.ErrorIs(t, svc.DeleteBundleAs(ctx, ownerActor, "docs", "Docs", Owner), ErrConfirmSlug, "exactly: another case is another value")
	_, err = svc.bundle(ctx, "docs")
	require.NoError(t, err, "the base stands")
	require.NoError(t, svc.DeleteBundleAs(ctx, ownerActor, "docs", "docs", Owner))
	_, err = svc.bundle(ctx, "docs")
	assert.ErrorIs(t, err, ErrNoBundle)

	// An administrator deletes as today, confirm or not.
	require.NoError(t, svc.DeleteBundleAs(ctx, adminActor, "ops", "", Administrator))
	require.NoError(t, svc.DeleteBundleAs(ctx, adminActor, "spare", "spare", Administrator))

	// The audit rows name the actor: a row is the caller's own, and a refused call wrote none.
	updated, updatedBy := rowsOf("bundle.update")
	deleted, deletedBy := rowsOf("bundle.delete")
	assert.Equal(t, 2, updated)
	assert.Equal(t, 3, deleted)
	for _, actor := range append(updatedBy, deletedBy...) {
		assert.Contains(t, []string{ownerActor, adminActor}, actor)
	}
}

// What a client reads of a member's refusals, as the service answers them: a request at fault in every way is
// answered by the first fault the door reads, and one fault mended at a time by the next — the texts stand
// here whole. A grant is read in this order: the standing, the level, the tool groups, the login, the base, an
// administrator's account, an owner's hand. A removal reads the standing, the login, the base, an
// administrator's account, then the store's own refusals as they are.
func TestTheMembersRefusalsReadAsTheyDo(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	const owner = "user:owner"
	for _, slug := range []string{"docs", "ops"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "", "")
		require.NoError(t, err)
	}
	_, err := svc.console.AddUserAs(ctx, "cli:user", "owner", testPassword, RoleUser, []string{"ops:owner"})
	require.NoError(t, err)
	_, err = svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleUser, []string{"docs:read"})
	require.NoError(t, err)
	_, err = svc.console.AddUser(ctx, "cli:user", "ada", testPassword)
	require.NoError(t, err)

	_, err = svc.SetMemberGrant(ctx, "user:amy", "ghost", "bad login!", "boss", []string{"nope"}, BelowOwner)
	require.EqualError(t, err, `capsa: the management of a base is an owner's and an administrator's`)
	_, err = svc.SetMemberGrant(ctx, owner, "ghost", "bad login!", "boss", []string{"nope"}, Owner)
	require.EqualError(t, err, `capsa: a level is read, write or owner, not "boss"`)
	_, err = svc.SetMemberGrant(ctx, owner, "ghost", "bad login!", LevelWrite, []string{"nope"}, Owner)
	require.EqualError(t, err, `capsa: a tool group is memory, tasks, lint, core or literal, not "nope"`)
	_, err = svc.SetMemberGrant(ctx, owner, "ghost", "bad login!", LevelWrite, nil, Owner)
	require.EqualError(t, err, `capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 10 bytes`)
	_, err = svc.SetMemberGrant(ctx, owner, "ghost", "amy", LevelWrite, nil, Owner)
	require.EqualError(t, err, `capsa: bundle not found: ghost`)
	_, err = svc.SetMemberGrant(ctx, owner, "", "amy", LevelWrite, nil, Owner)
	require.EqualError(t, err, `capsa: bundle not found`)
	_, err = svc.SetMemberGrant(ctx, owner, "ops", "ada", LevelWrite, nil, Owner)
	require.EqualError(t, err, `capsa: that account is not made a member`, "an owner's line: no account named, unknown and administrator's alike")
	_, err = svc.SetMemberGrant(ctx, owner, "ops", "amy", LevelOwner, nil, Owner)
	require.EqualError(t, err, `capsa: an owner's hand does not reach this grant: the level owner is an administrator's to give`)
	_, err = svc.SetMemberGrant(ctx, owner, "ops", "owner", LevelWrite, nil, Owner)
	require.EqualError(t, err, `capsa: an owner's hand does not reach this grant: the grant of owner on ops stands at owner`)

	require.EqualError(t, svc.RemoveMember(ctx, "user:amy", "ghost", "bad login!", BelowOwner),
		`capsa: the management of a base is an owner's and an administrator's`)
	require.EqualError(t, svc.RemoveMember(ctx, owner, "ghost", "bad login!", Owner),
		`capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 10 bytes`)
	require.EqualError(t, svc.RemoveMember(ctx, owner, "ghost", "amy", Owner), `capsa: bundle not found: ghost`)
	require.EqualError(t, svc.RemoveMember(ctx, owner, "ops", "ada", Owner), `capsa: that account is not made a member`)
	require.EqualError(t, svc.RemoveMember(ctx, owner, "ops", "owner", Owner),
		`capsa: an owner's hand does not reach this grant: the grant stands at owner`)
	// A member's last base: the store's refusal stands as the store words it, unwrapped by the service.
	err = svc.RemoveMember(ctx, owner, "docs", "amy", Owner)
	require.ErrorIs(t, err, store.ErrUserNoBundle)

	_, err = svc.BundleMembers(ctx, "ghost")
	require.EqualError(t, err, `capsa: bundle not found: ghost`)
	_, err = svc.BundleTokens(ctx, "ghost")
	require.EqualError(t, err, `capsa: bundle not found: ghost`)
}

// The rows of a member, key by key: the base, the login as it is stored, and a grant as a command prints it.
func TestTheMembersRowsCarryTheirDetailKeyByKey(t *testing.T) {
	lastOf := func(repo store.Store, action string) map[string]any {
		for _, row := range recentRows(t, repo, 50) {
			if row.Action != action {
				continue
			}
			var detail map[string]any
			require.NoError(t, json.Unmarshal(row.Detail, &detail))
			return detail
		}
		require.FailNow(t, "no row of "+action)
		return nil
	}
	svc, repo := newService(t, nil)
	ctx := t.Context()
	for _, slug := range []string{"docs", "ops"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "", "")
		require.NoError(t, err)
	}
	_, err := svc.console.AddUserAs(ctx, "cli:user", "amy", testPassword, RoleUser, []string{"docs"})
	require.NoError(t, err)
	_, err = svc.console.AddUser(ctx, "cli:user", "ada", testPassword)
	require.NoError(t, err)

	_, err = svc.SetMemberGrant(ctx, "user:ada", "ops", " Amy ", LevelRead, []string{"tasks"}, Administrator)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"slug": "ops", "login": "amy", "bundles": []any{"ops:read:tasks"}}, lastOf(repo, store.ActionMemberSet))
	_, err = svc.SetMemberGrant(ctx, "user:ada", "ops", "amy", LevelOwner, nil, Administrator)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"slug": "ops", "login": "amy", "bundles": []any{"ops:owner"}}, lastOf(repo, store.ActionMemberSet))
	require.NoError(t, svc.RemoveMember(ctx, "user:ada", "docs", "amy", Administrator))
	assert.Equal(t, map[string]any{"slug": "docs", "login": "amy"}, lastOf(repo, store.ActionMemberRemove))
}
