package service

import (
	"fmt"
	"testing"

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
		{"an administrator gives no scope the account does not hold", sess(root), MintRequest{For: "bob", Name: "x", Scopes: readWrite}, ErrForbidden, ""},
		{"an administrator for a member", sess(root), MintRequest{For: "bob", Name: "by-root", Scopes: read}, nil, "bob"},
		{"the command line for a member, by the same rule", nil, MintRequest{For: "bob", Name: "by-cli", Scopes: read}, nil, "bob"},
		{"an administrator for another administrator: an equal", sess(root), MintRequest{For: "root2", Name: "x"}, ErrForbidden, ""},
		{"an administrator for themselves", sess(root), MintRequest{For: "root", Name: "roots-own", Scopes: []string{store.ScopeAdmin, store.ScopeRead}}, nil, "root"},
		{"an account that is no login", sess(root), MintRequest{For: "nobody", Name: "x"}, store.ErrNotFound, ""},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before, err := svc.ListTokens(ctx)
			require.NoError(t, err)
			req := c.req
			req.Name = fmt.Sprintf("t-%d", i) // a name of this case's own: a refusal writes nothing, a mint takes it
			plain, tok, err := svc.MintToken(ctx, c.minter, "test", &req)
			if c.refused != nil {
				require.ErrorIs(t, err, c.refused)
				assert.Empty(t, plain, "nothing is returned on a refusal")
				after, err := svc.ListTokens(ctx)
				require.NoError(t, err)
				assert.Len(t, after, len(before), "nothing is written on a refusal")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.account, tok.UserLogin, "the token names its account by its login")
			got, err := svc.Authenticate(ctx, plain)
			require.NoError(t, err)
			assert.Equal(t, c.account, got.UserLogin)
			if c.account == "" {
				assert.Empty(t, got.UserID, "the installation's token is bound to no account")
				assert.Nil(t, got.Account)
			}
		})
	}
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
		plain, tok, err := svc.MintToken(ctx, minter, "test", &MintRequest{Name: name})
		require.NoError(t, err)
		return tok.ID, plain
	}
	adas, adasPlain := mint(sess(ada), "adas")
	bobs, bobsPlain := mint(sess(bob), "bobs")
	installation, _ := mint(nil, "installation")

	require.NoError(t, svc.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", adas), "an account revokes its own")
	_, err = svc.Authenticate(ctx, adasPlain)
	require.ErrorIs(t, err, ErrForbidden, "revoked: refused as a revoked one is")
	require.ErrorIs(t, svc.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", bobs), ErrForbidden, "another account's")
	require.ErrorIs(t, svc.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", installation), ErrForbidden, "the installation's")
	live, err := svc.Authenticate(ctx, bobsPlain)
	require.NoError(t, err, "a refusal leaves the token standing")
	assert.Equal(t, "bob", live.UserLogin)

	require.NoError(t, svc.RevokeTokenAs(ctx, sess(root), "admin:user:root", bobs), "an administrator revokes another's")
	require.NoError(t, svc.RevokeToken(ctx, "cli:token", installation), "the command line is an administrator's")
	require.ErrorIs(t, svc.RevokeTokenAs(ctx, sess(ada), "admin:user:ada", "no-such-id"), store.ErrNotFound)
}
