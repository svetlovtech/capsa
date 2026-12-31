package service

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Who makes a token for whom: anyone for themselves within their rights; an owner for a member of their
// base, on the base and never admin; an administrator for any account but another administrator, and for
// the installation when none is named. A right the account does not hold is refused before anything is
// written, and the value is returned once.
func TestWhoMakesATokenForWhom(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	docs, err := svc.CreateBundle(ctx, "admin", "docs", "", "")
	require.NoError(t, err)
	ada, err := repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{
		{ID: ops.ID, Level: store.LevelWrite, Groups: []string{"tasks", "lint"}}, {ID: docs.ID, Level: store.LevelRead, Groups: []string{"lint"}},
	}, nil)
	require.NoError(t, err)
	bob, err := repo.CreateUserAs(ctx, "bob", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelRead, Groups: []string{"core"}}}, nil)
	require.NoError(t, err)
	oli, err := repo.CreateUserAs(ctx, "oli", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelOwner, Groups: []string{"tasks"}}}, nil)
	require.NoError(t, err)
	kim, err := repo.CreateUserAs(ctx, "kim", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelOwner}}, nil)
	require.NoError(t, err)
	solo, err := svc.CreateBundle(ctx, "admin", "solo", "", "")
	require.NoError(t, err)
	_, err = repo.CreateUserAs(ctx, "nomad", "held", store.RoleUser, []store.Grant{{ID: solo.ID, Level: store.LevelRead}}, nil)
	require.NoError(t, err)
	require.NoError(t, svc.DeleteBundle(ctx, "admin", "solo")) // the cascade takes the account's last base
	root, err := repo.CreateUserAs(ctx, "root", "held", store.RoleAdmin, nil, nil)
	require.NoError(t, err)
	_, err = repo.CreateUserAs(ctx, "root2", "held", store.RoleAdmin, nil, nil)
	require.NoError(t, err)
	sess := func(u *store.User) *store.Session {
		return &store.Session{UserID: u.ID, UserLogin: u.Login, Role: u.Role, Grants: u.Bundles}
	}
	read := []string{store.ScopeRead}
	readWrite := []string{store.ScopeRead, store.ScopeWrite}

	cases := []struct {
		name    string
		minter  *store.Session
		req     MintRequest
		refused error
		account string // the login the token names; "" is the installation's
	}{
		{"a member for themselves, within their rights — over the base that gives each right", sess(ada), MintRequest{Name: "mine", Scopes: readWrite, Bundles: []string{"ops"}, Tools: []string{"tasks"}}, nil, "ada"},
		{"the scopes asked for are stored as sorted", nil, MintRequest{Name: "cli", Scopes: []string{"write", "read"}, Bundles: []string{"ops"}}, nil, ""},
		{"never admin, for oneself", sess(ada), MintRequest{Name: "x", Scopes: []string{store.ScopeAdmin}}, ErrForbidden, ""},
		{"write where the account holds none", sess(bob), MintRequest{Name: "x", Scopes: []string{store.ScopeWrite}}, ErrForbidden, ""},
		{"write over every base, one of them held at read alone: the cut would take it", sess(ada), MintRequest{Name: "x", Scopes: readWrite}, ErrForbidden, ""},
		{"a tool group the account holds on no base", sess(bob), MintRequest{Name: "x", Tools: []string{"lint"}}, ErrForbidden, ""},
		{"a tool group the account holds on another base alone", sess(bob), MintRequest{Name: "x", Bundles: []string{"ops"}, Tools: []string{"lint"}}, ErrForbidden, ""},
		{"a tool group one base in view gives and another does not", sess(ada), MintRequest{Name: "x", Tools: []string{"tasks"}}, ErrForbidden, ""},
		{"a base the account is not given", sess(bob), MintRequest{Name: "x", Bundles: []string{"docs"}}, ErrForbidden, ""},
		{"a base that is no bundle", sess(bob), MintRequest{Name: "x", Bundles: []string{"ghost"}}, ErrNoBundle, ""},
		{"an owner for a member of their base at write", sess(oli), MintRequest{For: "ada", Name: "for-ada", Bundles: []string{"ops"}, Scopes: readWrite, Tools: []string{"tasks"}}, nil, "ada"},
		{"an owner for a member at read", sess(oli), MintRequest{For: "bob", Name: "for-bob", Bundles: []string{"ops"}, Scopes: read}, nil, "bob"},
		{"an owner never makes an admin", sess(oli), MintRequest{For: "bob", Name: "x", Bundles: []string{"ops"}, Scopes: []string{store.ScopeAdmin}}, ErrForbidden, ""},
		{"an owner names no base for a member", sess(oli), MintRequest{For: "bob", Name: "x"}, ErrForbidden, ""},
		{"an owner for a member on a base they are not given", sess(oli), MintRequest{For: "ada", Name: "x", Bundles: []string{"docs"}, Scopes: read}, ErrNoBundle, ""},
		{"a base the minter holds below owner is refused, and is no unknown base to them", sess(ada), MintRequest{For: "bob", Name: "x", Bundles: []string{"ops"}, Scopes: read}, ErrForbidden, ""},
		{"an owner for another owner: an equal", sess(oli), MintRequest{For: kim.Login, Name: "x", Bundles: []string{"ops"}, Scopes: read}, ErrForbidden, ""},
		{"an owner gives no tool group the member holds and the owner does not", sess(oli), MintRequest{For: "ada", Name: "x", Bundles: []string{"ops"}, Scopes: read, Tools: []string{"lint"}}, ErrForbidden, ""},
		{"an owner makes no token for an administrator's account", sess(oli), MintRequest{For: "root", Name: "x", Bundles: []string{"ops"}, Scopes: []string{store.ScopeAdmin}}, ErrForbidden, ""},
		{"a base named twice is named once", sess(ada), MintRequest{Name: "x", Bundles: []string{"ops", "ops"}, Scopes: readWrite, Tools: []string{"tasks"}}, nil, "ada"},
		{"an account that holds no base: a token for it would be refused at every door", sess(root), MintRequest{For: "nomad", Name: "x", Scopes: read}, ErrForbidden, ""},
		{"an administrator gives no scope the account does not hold", sess(root), MintRequest{For: "bob", Name: "x", Scopes: readWrite}, ErrForbidden, ""},
		{"an administrator for a member", sess(root), MintRequest{For: "bob", Name: "by-root", Scopes: read}, nil, "bob"},
		{"the command line for a member, by the same rule", nil, MintRequest{For: "bob", Name: "by-cli", Scopes: read}, nil, "bob"},
		{"an administrator for another administrator: an equal", sess(root), MintRequest{For: "root2", Name: "x"}, ErrForbidden, ""},
		{"an administrator for themselves", sess(root), MintRequest{For: "root", Name: "roots-own", Scopes: []string{store.ScopeAdmin, store.ScopeRead}}, nil, "root"},
		{"an account that is no login", sess(root), MintRequest{For: "nobody", Name: "x"}, store.ErrNotFound, ""},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before, err := svc.tokens.ListTokens(ctx)
			require.NoError(t, err)
			req := c.req
			req.Name = fmt.Sprintf("t-%d", i) // a name of this case's own: a refusal writes nothing, a mint takes it
			plain, tok, err := svc.tokens.MintToken(ctx, c.minter, "test", &req)
			if c.refused != nil {
				require.ErrorIs(t, err, c.refused)
				assert.Empty(t, plain, "nothing is returned on a refusal")
				after, err := svc.tokens.ListTokens(ctx)
				require.NoError(t, err)
				assert.Len(t, after, len(before), "nothing is written on a refusal")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.account, tok.UserLogin, "the token names its account by its login")
			got, err := svc.tokens.Authenticate(ctx, plain)
			require.NoError(t, err)
			assert.Equal(t, c.account, got.UserLogin)
			if c.account == "" {
				assert.Empty(t, got.UserID, "the installation's token is bound to no account")
				assert.Nil(t, got.Account)
			}
		})
	}
}

// A member's mint under a name another account's token holds is a conflict with a neutral reason: the name
// is in no text, for the listing that names every live token is an administrator's alone to read, and a
// reason that echoes the name would tell a member which names are live across the installation. A free
// name mints. An administrator's session keeps the exact reason.
func TestAMemberLearnsNoOtherAccountsTokenNames(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	oli, err := repo.CreateUserAs(ctx, "oli", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelOwner}}, nil)
	require.NoError(t, err)
	sess := &store.Session{UserID: oli.ID, UserLogin: oli.Login, Role: oli.Role, Grants: oli.Bundles}
	// The installation's token holds a name the member's own listing does not show.
	_, _, err = svc.tokens.CreateToken(ctx, "cli:test", "agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	_, _, err = svc.tokens.MintToken(ctx, sess, "test", &MintRequest{Name: "agent"})
	require.ErrorIs(t, err, ErrExists, "a live holder keeps the name")
	assert.NotContains(t, err.Error(), "taken", "the reason is neutral")
	assert.NotContains(t, err.Error(), "agent", "and the name is in no text")

	plain, tok, err := svc.tokens.MintToken(ctx, sess, "test", &MintRequest{Name: "solo"})
	require.NoError(t, err, "a free name mints")
	assert.Equal(t, oli.ID, tok.UserID)
	_, err = svc.tokens.Authenticate(ctx, plain)
	require.NoError(t, err)

	root, err := repo.CreateUserAs(ctx, "root", "held", store.RoleAdmin, nil, nil)
	require.NoError(t, err)
	admin := &store.Session{UserID: root.ID, UserLogin: root.Login, Role: root.Role}
	_, _, err = svc.tokens.MintToken(ctx, admin, "test", &MintRequest{Name: "agent"})
	require.ErrorIs(t, err, ErrExists)
	assert.Contains(t, err.Error(), `token name "agent" is taken by a live token: revoke it or choose another name`,
		"an administrator keeps the exact reason")
}

// An owner's token for a member names no group the owner lacks, named or not. With no group named, its list
// is what the owner holds on the bases named met with what the member holds there: a member who holds a
// group the owner lacks is given what both hold, never that one.
func TestAnOwnersTokenForAMemberIsGivenNoGroupTheOwnerLacks(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	docs, err := svc.CreateBundle(ctx, "admin", "docs", "", "")
	require.NoError(t, err)
	// The owner names lint alone on ops and no group on docs.
	oli, err := repo.CreateUserAs(ctx, "oli", "held", store.RoleUser, []store.Grant{
		{ID: ops.ID, Level: store.LevelOwner, Groups: []string{"lint"}},
		{ID: docs.ID, Level: store.LevelOwner},
	}, nil)
	require.NoError(t, err)
	_, err = repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelWrite, Groups: []string{"tasks", "lint"}}}, nil)
	require.NoError(t, err)
	_, err = repo.CreateUserAs(ctx, "bob", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelWrite, Groups: []string{"tasks"}}}, nil)
	require.NoError(t, err)
	minter := &store.Session{UserID: oli.ID, UserLogin: oli.Login, Role: oli.Role, Grants: oli.Bundles}

	plain, tok, err := svc.tokens.MintToken(ctx, minter, "test", &MintRequest{For: "ada", Name: "for-ada", Bundles: []string{"ops"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"core", "lint", "memory"}, tok.ToolGroups, "the owner's groups on the base, met with the member's")
	got, err := svc.tokens.Authenticate(ctx, plain)
	require.NoError(t, err)
	assert.Equal(t, []string{"core", "lint", "memory"}, got.ToolGroups, "and read as stored at each request")

	_, _, err = svc.tokens.MintToken(ctx, minter, "test", &MintRequest{For: "ada", Name: "named", Bundles: []string{"ops"}, Tools: []string{"tasks"}})
	require.ErrorIs(t, err, ErrForbidden, "named, a group the owner lacks is refused")

	_, tok, err = svc.tokens.MintToken(ctx, minter, "test", &MintRequest{For: "bob", Name: "for-bob", Bundles: []string{"ops"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"core", "memory"}, tok.ToolGroups, "a member who holds what the owner lacks is given what both hold")

	// A grant of the owner's that names no group on a second base takes nothing from what they hold on the
	// first: a token on both bases is not given the member's tasks, a group the owner lacks on the first.
	_, err = repo.CreateUserAs(ctx, "amy", "held", store.RoleUser, []store.Grant{
		{ID: ops.ID, Level: store.LevelWrite, Groups: []string{"tasks", "lint"}},
		{ID: docs.ID, Level: store.LevelWrite, Groups: []string{"tasks"}},
	}, nil)
	require.NoError(t, err)
	plain, tok, err = svc.tokens.MintToken(ctx, minter, "test", &MintRequest{For: "amy", Name: "for-amy", Bundles: []string{"ops", "docs"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"core", "memory"}, tok.ToolGroups, "the owner's lint on one base met with the member's tasks: neither is given")
	got, err = svc.tokens.Authenticate(ctx, plain)
	require.NoError(t, err)
	assert.Equal(t, []string{"core", "memory"}, got.ToolGroups, "and read as stored at each request: tasks is not the member's to give")
}

// Who revokes: an account its own tokens, nobody another's but an administrator, and the installation's an
// administrator's alone. A refusal writes nothing: the token it named stands.
func TestWhoRevokesAToken(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	ada, err := repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelRead}}, nil)
	require.NoError(t, err)
	bob, err := repo.CreateUserAs(ctx, "bob", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelRead}}, nil)
	require.NoError(t, err)
	root, err := repo.CreateUserAs(ctx, "root", "held", store.RoleAdmin, nil, nil)
	require.NoError(t, err)
	sess := func(u *store.User) *store.Session {
		return &store.Session{UserID: u.ID, UserLogin: u.Login, Role: u.Role, Grants: u.Bundles}
	}
	mint := func(minter *store.Session, name string) (id, plain string) {
		plain, tok, err := svc.tokens.MintToken(ctx, minter, "test", &MintRequest{Name: name})
		require.NoError(t, err)
		return tok.ID, plain
	}
	adas, adasPlain := mint(sess(ada), "adas")
	bobs, bobsPlain := mint(sess(bob), "bobs")
	installation, _ := mint(nil, "installation")

	require.NoError(t, svc.tokens.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", adas), "an account revokes its own")
	_, err = svc.tokens.Authenticate(ctx, adasPlain)
	require.ErrorIs(t, err, ErrForbidden, "revoked: refused as a revoked one is")
	require.ErrorIs(t, svc.tokens.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", bobs), ErrForbidden, "another account's")
	require.ErrorIs(t, svc.tokens.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", installation), ErrForbidden, "the installation's")
	live, err := svc.tokens.Authenticate(ctx, bobsPlain)
	require.NoError(t, err, "a refusal leaves the token standing")
	assert.Equal(t, "bob", live.UserLogin)

	require.NoError(t, svc.tokens.RevokeTokenAs(ctx, sess(root), "admin:user:root", bobs), "an administrator revokes another's")
	require.NoError(t, svc.tokens.RevokeToken(ctx, "cli:token", installation), "the command line is an administrator's")
	require.ErrorIs(t, svc.tokens.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", "no-such-id"), store.ErrNotFound)
}

// The row of a mint, key by key: the scopes, the bases, the prefix, the tool groups and the moment — identifiers
// and a moment, never the value — as the installation's create writes it; a token made for an account adds the
// account's id, and one made by another account who made it.
func TestAMintsRowCarriesItsIdentifiersKeyByKey(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	ada, err := repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelWrite, Groups: []string{"tasks", "lint"}}}, nil)
	require.NoError(t, err)
	bob, err := repo.CreateUserAs(ctx, "bob", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelRead}}, nil)
	require.NoError(t, err)
	oli, err := repo.CreateUserAs(ctx, "oli", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelOwner, Groups: []string{"tasks"}}}, nil)
	require.NoError(t, err)
	root, err := repo.CreateUserAs(ctx, "root", "held", store.RoleAdmin, nil, nil)
	require.NoError(t, err)
	sess := func(u *store.User) *store.Session {
		return &store.Session{UserID: u.ID, UserLogin: u.Login, Role: u.Role, Grants: u.Bundles}
	}
	rowOf := func(plain string) map[string]any {
		entries, err := svc.repo.RecentAudit(ctx, 10)
		require.NoError(t, err)
		for _, e := range entries {
			if e.Action != store.ActionTokenCreate {
				continue
			}
			var detail map[string]any
			require.NoError(t, json.Unmarshal(e.Detail, &detail))
			if detail["prefix"] == plain[:mintPrefixLen] {
				return detail
			}
		}
		require.FailNow(t, "the mint wrote no row")
		return nil
	}
	readWrite := []string{store.ScopeRead, store.ScopeWrite}
	at := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)

	plain, _, err := svc.tokens.CreateTokenWithExpiry(ctx, "admin", "brief", []string{store.ScopeWrite, store.ScopeRead}, []string{"ops"}, []string{"tasks", "lint"}, &at)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"scopes": []any{"read", "write"}, "bundles": []any{ops.ID}, "prefix": plain[:mintPrefixLen],
		"tools": []any{"lint", "tasks"}, "expires_at": at.Format(time.RFC3339),
	}, rowOf(plain), "the installation's token")

	plain, _, err = svc.tokens.MintToken(ctx, sess(root), "root", &MintRequest{For: bob.Login, Name: "for-bob", Scopes: []string{store.ScopeRead}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"scopes": []any{"read"}, "bundles": []any{}, "prefix": plain[:mintPrefixLen], "user_id": bob.ID, "by": root.ID,
	}, rowOf(plain), "an administrator's token for a member")

	plain, _, err = svc.tokens.MintToken(ctx, sess(oli), "oli", &MintRequest{For: ada.Login, Name: "for-ada", Bundles: []string{"ops"}, Scopes: readWrite, Tools: []string{"tasks"}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"scopes": []any{"read", "write"}, "bundles": []any{ops.ID}, "prefix": plain[:mintPrefixLen],
		"user_id": ada.ID, "by": oli.ID, "tools": []any{"tasks"},
	}, rowOf(plain), "an owner's token for a member")
}
