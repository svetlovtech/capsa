package store

import (
	"encoding/json"
	"errors"
	"net/http"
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
// fails and nothing is written — no token, no row, not even the counter. A
// taken NAME is the typed answer ErrTokenNameTaken, naming the name: a mint
// under a taken name is a mistake to correct, and the engine's text is not
// the answer. A taken HASH is not typed — no minted token shares one, so it
// is a caller's bug — and the error names the index.
func TestATakenNameIsRefusedByItsIndex(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	_, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	audit := &AuditRow{Actor: ScopeAdmin, Action: "token.create"}

	_, err = r.CreateToken(ctx, "agent-1", "hash-2", "mem_", []string{ScopeRead}, nil, audit)
	require.ErrorIs(t, err, ErrTokenNameTaken)
	assert.Equal(t, "create token: capsa: the token name is taken: agent-1", err.Error())
	var violation *UniqueViolationError
	assert.NotErrorAs(t, err, &violation, "typed: the engine's refusal is not the answer")
	require.NotErrorIs(t, err, ErrNotFound)
	assert.False(t, helixdb.IsConflict(err), "never sent again")

	_, err = r.CreateToken(ctx, "agent-2", "hash-1", "mem_", []string{ScopeRead}, nil, audit)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrTokenNameTaken, "a taken hash is not a taken name")
	require.ErrorAs(t, err, &violation)
	assert.Equal(t, helixdb.IdxTokenHash, violation.Index)
	require.ErrorContains(t, err, "create token: capsa: the index "+helixdb.IdxTokenHash)
	assert.Contains(t, err.Error(), "<hashed secondary value>") // the server's own text: the value is hashed
	require.NotErrorIs(t, err, ErrNotFound)
	assert.False(t, helixdb.IsConflict(err), "never sent again")

	tokens, err := r.ListTokens(ctx)
	require.NoError(t, err)
	assert.Len(t, tokens, 1, "nothing was written")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelAudit), "and no row")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelCounter), "not even the counter")
}

// Only the name's index makes a taken name: a violation of another index, a
// conflict that outlived its sends and a server that did not answer pass as
// they are — none of them is read as "the name is taken".
func TestOnlyTheNamesIndexIsATakenName(t *testing.T) {
	for name, err := range map[string]error{
		"another index": &UniqueViolationError{Index: helixdb.IdxTokenHash, Err: errors.New("refused")},
		"a conflict":    &ConflictError{Attempts: 3, Err: errors.New("transaction_conflict")},
		"a server down": errors.New("connection refused"),
	} {
		t.Run(name, func(t *testing.T) {
			assert.Same(t, err, nameTakenFrom("agent-1", err))
			require.NotErrorIs(t, nameTakenFrom("agent-1", err), ErrTokenNameTaken)
		})
	}
	taken := nameTakenFrom("agent-1", &UniqueViolationError{Index: helixdb.IdxTokenName, Err: errors.New("refused")})
	require.ErrorIs(t, taken, ErrTokenNameTaken)
	require.ErrorContains(t, taken, "agent-1", "the answer names the name")
}

// A server that fails is not a taken name: through the create the answer is
// the engine's failure as it is, under the operation, and the request is not
// sent again.
func TestAFailingServerIsNotATakenName(t *testing.T) {
	c, seen := fakeServer(t, answer{status: http.StatusInternalServerError, code: "storage_unavailable"})
	_, err := New(c).CreateToken(t.Context(), "agent-1", "hash-1", "mem_", []string{ScopeRead}, nil, nil)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrTokenNameTaken)
	require.ErrorContains(t, err, "create token: ")
	require.ErrorContains(t, err, "storage_unavailable")
	assert.Len(t, *seen, 1, "not sent again")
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
	for scope, has := range map[string]bool{ScopeRead: true, ScopeWrite: true, ScopeAdmin: false, "root": false} {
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

// auditTokenIDs is the token each of the audit rows names by its id.
func auditTokenIDs(t *testing.T, r *Repo, entries []AuditEntry) []string {
	t.Helper()
	out := make([]string, len(entries))
	for i := range entries {
		row, found, err := r.One(t.Context(), helixdb.LabelAudit, auditSeqProp, entries[i].ID, "token_id")
		require.NoError(t, err)
		require.True(t, found)
		out[i] = row.Str("token_id")
	}
	return out
}

// A revoke frees the name: the node is renamed to a form no create takes,
// `called` keeps what it was named, and the next token under that name is
// another token. The rows of the two name each its own token by the id.
func TestARevokedTokenFreesItsName(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	row := &AuditRow{Actor: ScopeAdmin, Action: "token.create"}
	first, err := r.CreateToken(ctx, "agent", "hash-1", "mem_", []string{ScopeRead}, nil, row)
	require.NoError(t, err)
	require.NoError(t, r.RevokeToken(ctx, first.ID, &AuditRow{Actor: ScopeAdmin, Action: "token.revoke"}))

	old, err := r.GetToken(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "agent"+RevokedMark+first.ID[:8], old.Name, "the node's name is the form no create accepts")
	assert.Equal(t, "agent", old.Called)
	assert.Equal(t, "agent", old.DisplayName(), "a listing answers the name it was called")
	assert.False(t, old.Active())
	_, err = r.GetTokenByName(ctx, "agent")
	require.ErrorIs(t, err, ErrNotFound, "the name is on no node now")

	second, err := r.CreateToken(ctx, "agent", "hash-2", "mem_", []string{ScopeWrite}, nil, row)
	require.NoError(t, err, "the name is free again")
	assert.NotEqual(t, first.ID, second.ID)
	assert.Empty(t, second.Called, "a live token has no `called`")
	byName, err := r.GetTokenByName(ctx, "agent")
	require.NoError(t, err)
	assert.Equal(t, second.ID, byName.ID)
	stored, found, err := r.One(ctx, helixdb.LabelToken, "id", second.ID, "called")
	require.NoError(t, err)
	require.True(t, found)
	assert.False(t, stored.Has("called"), "an absent property, not an empty string")

	tokens, err := r.ListTokens(ctx)
	require.NoError(t, err)
	require.Len(t, tokens, 2)
	assert.Equal(t, []string{second.ID, first.ID}, tokenIDs(tokens))
	assert.Equal(t, []string{"agent", "agent"}, []string{tokens[0].DisplayName(), tokens[1].DisplayName()},
		"each is listed under the name it was called")

	entries, err := r.RecentAudit(ctx, 10)
	require.NoError(t, err)
	require.Len(t, entries, 3)
	assert.Equal(t, []string{second.ID, first.ID, first.ID}, auditTokenIDs(t, r, entries), "newest first: each row names its own token")
	for _, e := range entries {
		assert.Equal(t, ScopeAdmin, e.Actor)
	}
}

// A token revoked before the revoke freed names keeps its plain name, and
// the name's index refuses the next create under it. ReleaseTokenName is
// the create's second chance: one guarded write renames the node as a
// revoke does, and the create stands. A live token, one renamed already
// and an unknown id answer false and write nothing.
func TestReleaseTokenNameFreesTheNameOfAnOldRevokedToken(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	old, err := r.CreateToken(ctx, "agent", "hash-1", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err)
	// Revoked as a build before the rename did: the time alone, no `called`.
	w := newWrite("old_revoke")
	w.Lookup("_t", helixdb.LabelToken, "id", w.Str("_id", old.ID))
	w.Set("s", "_t", "_t", helix.Props{helix.Prop("revoked_at", helix.ExprTimestamp())})
	mustSend(t, r, w)
	holder, err := r.GetTokenByName(ctx, "agent")
	require.NoError(t, err)
	assert.False(t, holder.Active())
	assert.Empty(t, holder.Called)
	assert.Equal(t, "agent", holder.DisplayName(), "named as it was called")
	_, err = r.CreateToken(ctx, "agent", "hash-2", "mem_", []string{ScopeRead}, nil, nil)
	require.ErrorIs(t, err, ErrTokenNameTaken, "the index still refuses the name")

	freed, err := r.ReleaseTokenName(ctx, holder.ID)
	require.NoError(t, err)
	assert.True(t, freed)
	renamed, err := r.GetToken(ctx, holder.ID)
	require.NoError(t, err)
	assert.Equal(t, "agent"+RevokedMark+holder.ID[:8], renamed.Name)
	assert.Equal(t, "agent", renamed.Called)
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelAudit), "no row: the revoke's row named it already")

	live, err := r.CreateToken(ctx, "agent", "hash-2", "mem_", []string{ScopeRead}, nil, nil)
	require.NoError(t, err, "the name is free now")
	for name, id := range map[string]string{
		"renamed already": holder.ID,
		"a live token":    live.ID,
		"an unknown id":   "00000000-0000-0000-0000-000000000000",
	} {
		freed, err := r.ReleaseTokenName(ctx, id)
		require.NoError(t, err, name)
		assert.False(t, freed, name)
	}
	kept, err := r.GetTokenByName(ctx, "agent")
	require.NoError(t, err)
	assert.Equal(t, live.ID, kept.ID, "a live token keeps its name")
}
