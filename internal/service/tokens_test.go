package service

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// A token under a name another token has is not minted: ErrExists — what the admin API answers 409 —
// with the name in the reason, as the service trimmed it; no value exists, and the first token and
// the list are as they were. The refusals before the write are unchanged, and none is ErrExists.
func TestATokenUnderATakenNameIsErrExists(t *testing.T) {
	svc, _ := newService(t, nil)
	plain, first, err := svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	for name, mint := range map[string]func() (string, *store.Token, error){
		"the same name": func() (string, *store.Token, error) {
			return svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeAdmin}, nil)
		},
		"the name with spaces around it": func() (string, *store.Token, error) {
			return svc.tokens.CreateToken(t.Context(), "admin", " agent ", []string{store.ScopeRead}, nil)
		},
		"with tool groups of its own": func() (string, *store.Token, error) {
			return svc.tokens.CreateTokenWithGroups(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil, []string{fixtureCore})
		},
	} {
		t.Run(name, func(t *testing.T) {
			again, tok, err := mint()
			require.ErrorIs(t, err, ErrExists)
			require.ErrorContains(t, err, `token name "agent"`, "the reason names the name")
			assert.Empty(t, again, "nothing is minted")
			assert.Nil(t, tok)
		})
	}
	byHash, err := svc.tokens.Authenticate(t.Context(), plain)
	require.NoError(t, err)
	assert.Equal(t, first.ID, byHash.ID, "the first token is as it was")
	assert.Equal(t, []string{store.ScopeRead}, byHash.Scopes)
	listed, err := svc.tokens.ListTokens(t.Context())
	require.NoError(t, err)
	assert.Len(t, listed, 1, "and it is the only one")

	// The refusals before the write: as they were, and never ErrExists.
	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{"root"}, nil)
	require.ErrorIs(t, err, ErrInvalidScope)
	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, []string{"ghost"})
	require.ErrorIs(t, err, ErrNoBundle)
}

// A name is free again once the token that held it is revoked: the next create under it mints another
// token, and each is listed under that name. A live holder keeps the name, and the refusal says so.
// The form a revoked token's node takes is refused before anything is minted.
func TestANameIsFreeAgainOnceItsTokenIsRevoked(t *testing.T) {
	svc, _ := newService(t, nil)
	plain, first, err := svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeRead}, nil)
	require.ErrorIs(t, err, ErrExists, "a live holder keeps the name")
	assert.Contains(t, err.Error(), "taken by a live token: revoke it or choose another name")

	require.NoError(t, svc.tokens.RevokeTokenByName(t.Context(), "admin", "agent"))
	require.NoError(t, svc.tokens.RevokeTokenByName(t.Context(), "admin", "agent"), "twice: a success that writes nothing")
	_, err = svc.tokens.Authenticate(t.Context(), plain)
	require.ErrorIs(t, err, ErrForbidden)

	_, second, err := svc.tokens.CreateToken(t.Context(), "admin", "agent", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.NotEqual(t, first.ID, second.ID, "another token under the same name")
	assert.Empty(t, second.Called, "a live token has no `called`")
	listed, err := svc.tokens.ListTokens(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, []string{"agent", "agent"}, []string{listed[0].DisplayName(), listed[1].DisplayName()})
	assert.Equal(t, "agent", listed[1].Called, "newest first: the revoked one keeps what it was called")

	require.ErrorIs(t, svc.tokens.RevokeTokenByName(t.Context(), "admin", "nobody"), store.ErrNotFound, "a name no token ever had")

	_, _, err = svc.tokens.CreateToken(t.Context(), "admin", "x"+store.RevokedMark+"deadbeef", nil, nil)
	require.ErrorIs(t, err, ErrInvalidTokenName, "the form of a revoked token's node")
	require.NotErrorIs(t, err, ErrExists)
}

// A token revoked before the revoke freed names holds its plain name: the
// create under that name renames it and stands, once.
func TestANameHeldByAnOldRevokedTokenIsFreedByTheCreate(t *testing.T) {
	client, db, _ := teststore.StoreOnDB(t)
	svc := New(client, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	ctx := t.Context()
	_, old, err := svc.tokens.CreateToken(ctx, "admin", "agent", nil, nil)
	require.NoError(t, err)
	// Revoked as a build before the rename did: the time alone, no `called`.
	_, err = db.ExecContext(ctx, `UPDATE tokens SET revoked_at = to_timestamp(1700000000000/1000.0) WHERE id = $1`, old.ID)
	require.NoError(t, err)
	require.NoError(t, svc.tokens.RevokeTokenByName(ctx, "admin", "agent"), "revoked under that name: a success that writes nothing")

	_, fresh, err := svc.tokens.CreateToken(ctx, "admin", "agent", nil, nil)
	require.NoError(t, err, "the old holder is renamed and the create stands")
	assert.NotEqual(t, old.ID, fresh.ID)
	listed, err := svc.tokens.ListTokens(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, old.ID, listed[1].ID)
	assert.Equal(t, "agent", listed[1].Called)
	assert.Equal(t, "agent"+store.RevokedMark+old.ID[:8], listed[1].Name)

	_, _, err = svc.tokens.CreateToken(ctx, "admin", "agent", nil, nil)
	require.ErrorIs(t, err, ErrExists, "the name is the new token's now")
}

// What a client reads of a refused token request, as each door answers it: the installation's create, the mint
// for the installation and the mint for an account. A request at fault in every way is answered by the first
// fault the door reads, and one fault mended at a time by the next — the texts stand here whole, and the
// request is read in the order the create reads it: the name, the scopes, the tool groups, the moment, the base.
// The mint for an account reads the account first.
func TestATokenRequestsRefusalsReadAsTheyDo(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	bob, err := repo.CreateUserAs(ctx, "bob", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelRead}}, nil)
	require.NoError(t, err)
	_, _, err = svc.tokens.CreateToken(ctx, "admin", "held", nil, nil)
	require.NoError(t, err)
	admin := &store.Session{UserID: "root", UserLogin: "root", Role: store.RoleAdmin}
	doors := map[string]func(r *MintRequest) error{
		"the installation's create": func(r *MintRequest) error {
			_, _, err := svc.tokens.CreateTokenWithExpiry(ctx, "admin", r.Name, r.Scopes, r.Bundles, r.Tools, r.ExpiresAt)
			return err
		},
		"the mint for the installation": func(r *MintRequest) error {
			_, _, err := svc.tokens.MintToken(ctx, nil, "admin", r)
			return err
		},
		"the mint for an account": func(r *MintRequest) error {
			r.For = bob.Login
			_, _, err := svc.tokens.MintToken(ctx, admin, "admin", r)
			return err
		},
	}
	past := time.Now().Add(-time.Hour)
	every := MintRequest{Name: " ", Scopes: []string{"skills", "root"}, Tools: []string{"nope"}, Bundles: []string{"ghost"}, ExpiresAt: &past}
	chain := []struct {
		mended string
		do     func(r *MintRequest)
		want   string
	}{
		{"nothing", func(*MintRequest) {},
			`invalid token name: token name must be 1..100 characters, got ""`},
		{"the name", func(r *MintRequest) { r.Name = "x" },
			`capsa: unknown scope: "root"`},
		{"the scopes", func(r *MintRequest) { r.Scopes = nil },
			`invalid tool group: "nope" (memory, tasks, lint, core, literal)`},
		{"the tool groups", func(r *MintRequest) { r.Tools = nil },
			`capsa: a time must be RFC 3339 with its offset, as 2026-01-02T15:04:05+03:00, or a full date, as 2026-11-01: a token's expires_at must be a moment still to come`},
		{"the moment", func(r *MintRequest) { r.ExpiresAt = nil },
			`capsa: bundle not found: ghost`},
	}
	alike := []struct {
		name string
		req  MintRequest
		want string
	}{
		{"a name in the form of a revoked token", MintRequest{Name: "x" + store.RevokedMark + "0123abcd"},
			`invalid token name: "x` + store.RevokedMark + `0123abcd" ends in "#revoked-" and eight characters of an id, the form of a revoked token`},
		{"a name past a hundred characters", MintRequest{Name: strings.Repeat("n", 101)},
			`invalid token name: token name must be 1..100 characters, got "` + strings.Repeat("n", 101) + `"`},
		{"the scope that left", MintRequest{Name: "x", Scopes: []string{"skills"}},
			`capsa: unknown scope: "skills" (the skills scope was removed: Skills left capsa)`},
		{"a name a live token has", MintRequest{Name: "held"},
			`capsa: already exists: token name "held" is taken by a live token: revoke it or choose another name`},
	}
	for door, refuse := range doors {
		t.Run(door, func(t *testing.T) {
			for i, c := range chain {
				req := every
				for _, step := range chain[:i+1] {
					step.do(&req)
				}
				require.EqualError(t, refuse(&req), c.want, "at fault in every way, %s mended", c.mended)
			}
			for _, c := range alike {
				req := c.req
				require.EqualError(t, refuse(&req), c.want, c.name)
			}
		})
	}
	_, _, err = svc.tokens.MintToken(ctx, admin, "admin", &MintRequest{For: "nobody", Name: " "})
	require.EqualError(t, err, `mint token: get user by login: capsa: not found`, "the account is read before the request")
	_, _, err = svc.tokens.MintToken(ctx, admin, "admin", &MintRequest{For: "no body", Name: " "})
	require.EqualError(t, err, `mint token: capsa: a login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-': 7 bytes`)
	listed, err := svc.tokens.ListTokens(ctx)
	require.NoError(t, err)
	assert.Len(t, listed, 1, "a refused request writes no token")
}
