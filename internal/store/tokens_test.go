package store

import (
	"encoding/json"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

func isUUID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// A token is stored with its hash and never its plaintext, read back by
// hash, id and name, and its row names it. A restricted token carries the
// bundle ids; an unrestricted one carries none — and reads as all bundles.
func TestCreateTokenAndLookItUp(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	before := time.Now()
	created, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_abc", []string{ScopeRead, ScopeWrite}, []string{b.ID},
		&AuditRow{Actor: ScopeAdmin, Action: "token.create", Extra: map[string]any{"scopes": []string{ScopeRead}}})
	require.NoError(t, err)
	assert.True(t, isUUID(created.ID), "a uuid, as every API hands out: %s", created.ID)
	assert.Equal(t, "agent-1", created.Name)
	assert.Equal(t, "hash-1", created.TokenHash)
	assert.Equal(t, "mem_abc", created.Prefix)
	assert.Equal(t, []string{ScopeRead, ScopeWrite}, created.Scopes)
	assert.Equal(t, []string{b.ID}, created.BundleIDs)
	assert.False(t, created.AllBundles)
	assert.True(t, created.Active())
	assert.Nil(t, created.RevokedAt)
	assert.Nil(t, created.LastUsedAt)
	assert.WithinDuration(t, before, created.CreatedAt, time.Second, "the server's clock, read back in the request")

	for name, get := range map[string]func() (*Token, error){
		caseByHash: func() (*Token, error) { return r.GetTokenByHash(ctx, "hash-1") },
		caseByID:   func() (*Token, error) { return r.GetToken(ctx, created.ID) },
		caseByName: func() (*Token, error) { return r.GetTokenByName(ctx, "agent-1") },
		"by list": func() (*Token, error) {
			tokens, err := r.ListTokens(ctx)
			if err != nil {
				return nil, err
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
			assert.Equal(t, []string{ScopeRead, ScopeWrite}, got.Scopes)
			assert.Equal(t, []string{b.ID}, got.BundleIDs)
			assert.False(t, got.AllBundles)
			assert.True(t, got.Active())
			assert.Equal(t, created.CreatedAt, got.CreatedAt)
		})
	}
	for name, get := range map[string]func() (*Token, error){
		caseByHash: func() (*Token, error) { return r.GetTokenByHash(ctx, "nobody") },
		caseByID:   func() (*Token, error) { return r.GetToken(ctx, "00000000-0000-0000-0000-000000000000") },
		caseByName: func() (*Token, error) { return r.GetTokenByName(ctx, "nobody") },
	} {
		_, err := get()
		require.ErrorIs(t, err, ErrNotFound, name)
	}

	// An unrestricted token: no bundle_ids on the node, nil in Go — which
	// is what "all bundles" reads from.
	free, err := r.CreateToken(ctx, "agent-2", "hash-2", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, free.BundleIDs)
	assert.True(t, free.AllBundles)
	assert.True(t, free.AllowsBundle("anything"))
	row, found, err := r.One(ctx, helixdb.LabelToken, "id", free.ID, "bundle_ids", "scopes", "tool_groups")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, row.Has("bundle_ids"), "an absent property, not an empty array")
	assert.Equal(t, []string{ScopeRead}, row.Strs("scopes"))
	// A token made without tool groups has none on its node and nil in Go:
	// the installation's groups. What a token made before the property was
	// recorded reads as, too.
	assert.False(t, row.Has("tool_groups"), "an absent property, not an empty array")
	assert.Nil(t, free.ToolGroups)

	// A token's own tool groups: written as given, read back by every lookup.
	lean, err := r.CreateTokenWithGroups(ctx, "agent-3", "hash-3", "mem_", []string{ScopeRead, ScopeWrite}, nil, []string{groupCore, groupTasks}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{groupCore, groupTasks}, lean.ToolGroups)
	assert.True(t, lean.AllBundles)
	for name, get := range map[string]func() (*Token, error){
		caseByHash: func() (*Token, error) { return r.GetTokenByHash(ctx, "hash-3") },
		caseByID:   func() (*Token, error) { return r.GetToken(ctx, lean.ID) },
		caseByName: func() (*Token, error) { return r.GetTokenByName(ctx, "agent-3") },
		"by list": func() (*Token, error) {
			tokens, err := r.ListTokens(ctx)
			if err != nil {
				return nil, err
			}
			for i := range tokens {
				if tokens[i].ID == lean.ID {
					return &tokens[i], nil
				}
			}
			return nil, ErrNotFound
		},
	} {
		t.Run("tool groups "+name, func(t *testing.T) {
			got, err := get()
			require.NoError(t, err)
			assert.Equal(t, []string{groupCore, groupTasks}, got.ToolGroups)
		})
	}
	// An empty list is no list of the token's own: nothing is written.
	none, err := r.CreateTokenWithGroups(ctx, "agent-4", "hash-4", "mem_", []string{ScopeRead}, nil, []string{}, nil)
	require.NoError(t, err)
	assert.Nil(t, none.ToolGroups)

	// The row names the token it is about: by its id, with its name as the path.
	entries, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "token.create", entries[0].Action)
	assert.Equal(t, ScopeAdmin, entries[0].Actor)
	assert.Equal(t, "agent-1", entries[0].Path)
	assert.JSONEq(t, `{"scopes":["read"]}`, string(entries[0].Detail))
	auditRow, found, err := r.One(ctx, helixdb.LabelAudit, auditSeqProp, entries[0].ID, "token_id", "bundle", "bundle_id")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, created.ID, auditRow.Str("token_id"))
	assert.False(t, auditRow.Has("bundle"), "a token's row is of no bundle")
}

// A name or a hash that is taken is refused by its unique index: the request
// fails, nothing is written, and the error names the index. It is not a
// typed answer — a caller's mistake, as the violation was.
func TestATakenNameIsRefusedByItsIndex(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	_, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		name, hash string
		index      string
	}{
		"the name": {"agent-1", "hash-2", helixdb.IdxTokenName},
		"the hash": {"agent-2", "hash-1", helixdb.IdxTokenHash},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := r.CreateToken(ctx, tc.name, tc.hash, "mem_", []string{ScopeRead}, nil, &AuditRow{Actor: ScopeAdmin, Action: "token.create"})
			require.Error(t, err)
			var violation *UniqueViolationError
			require.ErrorAs(t, err, &violation)
			assert.Equal(t, tc.index, violation.Index)
			require.ErrorContains(t, err, "create token: capsa: the index "+tc.index)
			require.NotErrorIs(t, err, ErrNotFound)
			assert.False(t, helixdb.IsConflict(err), "never sent again")
			// The hashed value is the server's own text: nothing of the token's.
			assert.Contains(t, err.Error(), "<hashed secondary value>")
		})
	}
	tokens, err := r.ListTokens(ctx)
	require.NoError(t, err)
	assert.Len(t, tokens, 1, "nothing was written")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelAudit), "and no row")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelCounter), "not even the counter")
}

// Revoking sets the time, records one row that names the token by its id,
// and is not an error twice — nor a second row. An unknown id is ErrNotFound.
func TestRevokeToken(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	a, err := r.CreateToken(ctx, "agent-a", "hash-a", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	b, err := r.CreateToken(ctx, "agent-b", "hash-b", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	audit := &AuditRow{Actor: ScopeAdmin, Action: "token.revoke"}

	require.NoError(t, r.RevokeToken(ctx, a.ID, audit))
	got, err := r.GetToken(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, got.RevokedAt)
	assert.False(t, got.Active(), "the bearer gate refuses it from here")
	other, err := r.GetToken(ctx, b.ID)
	require.NoError(t, err)
	assert.Nil(t, other.RevokedAt, "and only it")
	entries, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "token.revoke", entries[0].Action)
	assert.Equal(t, a.ID, entries[0].Path, "the row names the token by its id")
	assert.JSONEq(t, `{}`, string(entries[0].Detail))

	require.NoError(t, r.RevokeToken(ctx, a.ID, audit), "twice is not an error")
	entries, err = r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "and no second row")
	still, err := r.GetToken(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, got.RevokedAt, still.RevokedAt, "the first time stands")

	require.ErrorIs(t, r.RevokeToken(ctx, "00000000-0000-0000-0000-000000000000", nil), ErrNotFound)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelAudit), "nothing was written for an unknown id")
}

// A touch records a use on the server's clock; a token that is not there is
// no error.
func TestTouchToken(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	tok, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, tok.LastUsedAt)

	require.NoError(t, r.TouchToken(ctx, "00000000-0000-0000-0000-000000000000"))
	got, err := r.GetToken(ctx, tok.ID)
	require.NoError(t, err)
	assert.Nil(t, got.LastUsedAt, "another token's touch is not its use")

	before := time.Now()
	require.NoError(t, r.TouchToken(ctx, tok.ID))
	got, err = r.GetToken(ctx, tok.ID)
	require.NoError(t, err)
	require.NotNil(t, got.LastUsedAt)
	assert.WithinDuration(t, before, *got.LastUsedAt, time.Second)
	assert.False(t, got.LastUsedAt.Before(got.CreatedAt))
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelAudit), "a use is no row")
}

// The listing is newest first, by the server's clock at the creation and by
// the node's own id where two were made in one millisecond; a revoked token
// is in it.
func TestListTokensIsNewestFirst(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	a, err := r.CreateToken(ctx, "agent-a", "hash-a", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	b, err := r.CreateToken(ctx, "agent-b", "hash-b", "mem_", []string{ScopeAdmin}, nil, nil)
	require.NoError(t, err)
	c, err := r.CreateToken(ctx, "agent-c", "hash-c", "mem_", []string{ScopeWrite}, []string{"x"}, nil)
	require.NoError(t, err)
	require.NoError(t, r.RevokeToken(ctx, c.ID, nil))

	tokens, err := r.ListTokens(ctx)
	require.NoError(t, err)
	require.Len(t, tokens, 3)
	assert.Equal(t, []string{c.ID, b.ID, a.ID}, tokenIDs(tokens), "revoked ones included")
	assert.Equal(t, []string{ScopeAdmin}, tokens[1].Scopes)
	assert.Equal(t, []string{"x"}, tokens[0].BundleIDs)

	// Two made in one millisecond: the node made later is the newer.
	tie := int64(1_700_000_000_000)
	for _, tok := range []*Token{a, b} {
		row, found, err := r.One(ctx, helixdb.LabelToken, "id", tok.ID, "$id")
		require.NoError(t, err)
		require.True(t, found)
		w := newWrite("tie")
		w.Bind("t", ByID(w.I64s("_ids", []int64{row.ID()})))
		w.Set("s", "t", "t", helix.Props{helix.Prop("created_at", helix.ExprVal(tie))})
		mustSend(t, r, w)
	}
	tokens, err = r.ListTokens(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{c.ID, b.ID, a.ID}, tokenIDs(tokens), "a tie is broken by the node's own id, the greater first")
}

func tokenIDs(tokens []Token) []string {
	out := make([]string, len(tokens))
	for i := range tokens {
		out[i] = tokens[i].ID
	}
	return out
}

// The scopes are what the bearer gate checks, and the hash never travels in
// a token's JSON.
func TestScopesAreWhatTheBearerGateChecks(t *testing.T) {
	tok := &Token{Scopes: []string{ScopeRead, ScopeWrite}}
	for scope, has := range map[string]bool{ScopeRead: true, ScopeWrite: true, ScopeAdmin: false, ScopeSkills: false, "root": false} {
		assert.Equal(t, has, tok.HasScope(scope), scope)
	}
	assert.Empty(t, (&Token{}).Scopes, "no scope given: none carried, the gate refuses")
	assert.True(t, (&Token{}).AllowsBundle("anything"), "no restriction")
	restricted := &Token{BundleIDs: []string{"one"}}
	assert.True(t, restricted.AllowsBundle("one"))
	assert.False(t, restricted.AllowsBundle(textTwo))

	raw, err := json.Marshal(&Token{ID: "i", Name: "n", TokenHash: "secret-hash", Prefix: "mem_x", Scopes: []string{ScopeRead}})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "secret-hash", "what an attacker would need is never shown")
	assert.Contains(t, string(raw), `"all_bundles":false`)
}
