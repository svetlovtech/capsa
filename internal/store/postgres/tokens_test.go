package postgres_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// The suite of the tokens (storetest.Tokens) asserts through the audit's reads. These are what it does not see: the
// two indexes by their names, the rows of an old installation seeded by a statement, the audit rows read back by one.

// A taken name is ErrTokenNameTaken, naming the name; a taken hash is the violation that names its index. Neither
// writes a token or a row, and no error carries the hash.
func TestTokensTakenNameAndHash(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	_, err := s.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
	require.NoError(t, err)
	audit := &store.AuditRow{Actor: store.ScopeAdmin, Action: "token.create"}

	_, err = s.CreateToken(ctx, "agent-1", "hash-2", "mem_", []string{store.ScopeRead}, nil, audit)
	require.ErrorIs(t, err, store.ErrTokenNameTaken)
	assert.Equal(t, "create token: capsa: the token name is taken: agent-1", err.Error())
	var violation *store.UniqueViolationError
	assert.NotErrorAs(t, err, &violation, "typed: the server's refusal is not the answer")

	_, err = s.CreateToken(ctx, "agent-2", "hash-1", "mem_", []string{store.ScopeRead}, nil, audit)
	require.Error(t, err)
	require.NotErrorIs(t, err, store.ErrTokenNameTaken, "a taken hash is not a taken name")
	require.ErrorAs(t, err, &violation)
	assert.Equal(t, "token.hash", violation.Index)
	assert.Contains(t, err.Error(), "create token: capsa: the index token.hash")
	assert.NotContains(t, err.Error(), "hash-1", "the server's text never travels with the error")
	// The chain is walked by hand, since that is what it holds: the typed violation, the store's own error, nothing.
	// The driver's error quotes the refused value in its detail; it is on no link of the chain.
	inner := errors.Unwrap(violation)
	var own *postgres.Error
	require.ErrorAs(t, inner, &own, "the typed violation unwraps to the store's own error alone")
	assert.Nil(t, errors.Unwrap(inner), "and that to nothing")
	var driver *pgconn.PgError
	assert.False(t, errors.As(err, &driver), "the driver's error is not on the chain")
	assert.False(t, errors.As(violation, &driver))
	assert.Equal(t, "23505", own.SQLState)
	for name, form := range map[string]string{
		"printed": fmt.Sprintf("%v %+v %s", err, err, err),
		"typed":   fmt.Sprintf("%v %+v", violation, violation),
	} {
		assert.NotContains(t, form, "hash-1", name)
	}

	tokens, err := s.ListTokens(ctx)
	require.NoError(t, err)
	assert.Len(t, tokens, 1, "nothing was written")
	var rows int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&rows))
	assert.Zero(t, rows, "and no row")
}

// A token is read by its id with all it was made with, its own tool groups included; an id that is not there is
// ErrNotFound. The read is in no interface, so the case is not the suite's.
func TestATokenIsReadByItsID(t *testing.T) {
	s, _ := storeWithItsDatabase(t)
	ctx := t.Context()
	b, err := s.CreateBundle(ctx, "kb", "", "", "0.3.0", nil, nil)
	require.NoError(t, err)
	created, err := s.CreateToken(ctx, "agent-1", "hash-1", "mem_abc", []string{store.ScopeRead, store.ScopeWrite}, []string{b.ID}, nil)
	require.NoError(t, err)
	got, err := s.GetToken(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created.ID, got.ID)
	assert.Equal(t, created.TokenHash, got.TokenHash)
	assert.Equal(t, "mem_abc", got.Prefix)
	assert.Equal(t, []string{store.ScopeRead, store.ScopeWrite}, got.Scopes)
	assert.Equal(t, []string{b.ID}, got.BundleIDs)
	assert.False(t, got.AllBundles)
	assert.True(t, got.Active())
	assert.Equal(t, created.CreatedAt, got.CreatedAt)
	_, err = s.GetToken(ctx, "00000000-0000-0000-0000-000000000000")
	require.ErrorIs(t, err, store.ErrNotFound)

	lean, err := s.CreateTokenWithGroups(ctx, "agent-2", "hash-2", "mem_", []string{store.ScopeRead}, nil, []string{"core"}, nil)
	require.NoError(t, err)
	got, err = s.GetToken(ctx, lean.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"core"}, got.ToolGroups, "a token's own tool groups, read by the id")
}

// The listing is newest first: by the clock at the creation and by the id where two are close. A token revoked
// while its row still held the name has the name freed by one guarded write, and by nothing else.
func TestTokensOfAnOldInstallation(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	seed := func(id, name, createdAt string, revokedAt any) {
		t.Helper()
		_, err := db.ExecContext(ctx, `INSERT INTO tokens (id, name, hash, data, created_at, revoked_at)
			VALUES ($1, $2, 'stored-' || $1, '{"prefix":"mem_","scopes":["read"]}'::jsonb, $3::timestamptz, $4::timestamptz)`, id, name, createdAt, revokedAt)
		require.NoError(t, err)
	}
	seed("old", "old-agent", "2026-01-01 00:00:00.1+00", nil)
	seed("a", "agent-a", "2026-01-02 00:00:00.123456+00", nil)
	seed("b", "agent-b", "2026-01-02 00:00:00.123457+00", nil)
	// Revoked before `called` was kept: the row still holds the name.
	seed("gone", "gone", "2026-01-01 12:00:00+00", "2026-01-01 13:00:00+00")

	tokens, err := s.ListTokens(ctx)
	require.NoError(t, err)
	ids := make([]string, len(tokens))
	for i := range tokens {
		ids[i] = tokens[i].ID
	}
	assert.Equal(t, []string{"b", "a", "gone", "old"}, ids, "newest first, a revoked token among them")

	done, err := s.ReleaseTokenName(ctx, "a")
	require.NoError(t, err)
	assert.False(t, done, "a live token keeps its name")
	done, err = s.ReleaseTokenName(ctx, "00000000-0000-0000-0000-000000000000")
	require.NoError(t, err)
	assert.False(t, done, "an unknown token")

	done, err = s.ReleaseTokenName(ctx, "gone")
	require.NoError(t, err)
	assert.True(t, done, "the name is free")
	freed, err := s.GetTokenByName(ctx, "gone"+store.RevokedMark+"gone")
	require.NoError(t, err)
	assert.Equal(t, "gone", freed.Called)
	assert.False(t, freed.Active())
	_, err = s.GetTokenByName(ctx, "gone")
	require.ErrorIs(t, err, store.ErrNotFound, "the name is on no row now")
	done, err = s.ReleaseTokenName(ctx, "gone")
	require.NoError(t, err)
	assert.False(t, done, "renamed already")

	fresh, err := s.CreateToken(ctx, "gone", "stored-fresh", "mem_", []string{store.ScopeRead}, nil, nil)
	require.NoError(t, err, "the name is free again")
	assert.Empty(t, fresh.Called, "a live token has no `called`")
}

// A touch is a use, and a use is no row: the audit's count is the same before and after, the token touched
// or an id that is not there.
func TestATouchWritesNoRow(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	created, err := s.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil,
		&store.AuditRow{Actor: store.ScopeAdmin, Action: "token.create"})
	require.NoError(t, err)
	count := func() int {
		t.Helper()
		var rows int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM audit_log`).Scan(&rows))
		return rows
	}
	before := count()
	require.Equal(t, 1, before, "the create's row alone")

	require.NoError(t, s.TouchToken(ctx, "00000000-0000-0000-0000-000000000000"))
	require.NoError(t, s.TouchToken(ctx, created.ID))
	assert.Equal(t, before, count(), "a use of a token is no row")
}

// The rows of a token's create and revoke name the token by its id. A create whose row cannot be written takes the
// token back with it, and no row carries the hash.
func TestTokenRowsNameTheToken(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	row := &store.AuditRow{Actor: store.ScopeAdmin, Action: "token.create", Extra: map[string]any{"scopes": []string{store.ScopeRead}}}
	first, err := s.CreateToken(ctx, "agent", "hash-1", "mem_", []string{store.ScopeRead}, nil, row)
	require.NoError(t, err)

	_, err = s.CreateToken(ctx, "other", "hash-2", "mem_", []string{store.ScopeRead}, nil,
		&store.AuditRow{Actor: store.ScopeAdmin, Action: "token.create", Extra: map[string]any{"bad": make(chan int)}})
	require.Error(t, err)
	_, err = s.GetTokenByName(ctx, "other")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing is left behind by a refused row")

	require.NoError(t, s.RevokeToken(ctx, first.ID, &store.AuditRow{Actor: store.ScopeAdmin, Action: "token.revoke"}))
	rows, err := db.QueryContext(ctx, `SELECT action, path, bundle_id, data->>'token', data->'detail' FROM audit_log ORDER BY seq`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	type entry struct{ action, path, bundle, token, detail string }
	var read []entry
	for rows.Next() {
		var e entry
		var bundle *string
		require.NoError(t, rows.Scan(&e.action, &e.path, &bundle, &e.token, &e.detail))
		require.Nil(t, bundle, "a token's row is of no bundle")
		read = append(read, e)
	}
	require.NoError(t, rows.Err())
	require.Len(t, read, 2)
	assert.Equal(t, entry{"token.create", "agent", "", first.ID, `{"scopes": ["read"]}`}, read[0], "the create's row: the name as the path")
	assert.Equal(t, entry{"token.revoke", first.ID, "", first.ID, `{}`}, read[1], "the revoke's row: the id as the path")
	for _, e := range read {
		assert.NotContains(t, e.detail+e.path, "hash-1", "a row carries no hash")
	}
}

// The listing of the tokens refuses past its bound, it never cuts: 10,001 rows seeded by one statement are one
// too many, and one row fewer answers whole.
func TestTokensListingIsBounded(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `INSERT INTO tokens (id, name, hash, data, created_at)
		SELECT 'seeded-' || g, 'seeded-' || g, 'seeded-hash-' || g, '{}'::jsonb, to_timestamp(0)
		FROM generate_series(1, 10001) AS g`)
	require.NoError(t, err)

	_, err = s.ListTokens(ctx)
	require.ErrorIs(t, err, store.ErrListingBounded)
	assert.Contains(t, err.Error(), "10000", "the bound is named")

	_, err = db.ExecContext(ctx, `DELETE FROM tokens WHERE id = 'seeded-10001'`)
	require.NoError(t, err)
	tokens, err := s.ListTokens(ctx)
	require.NoError(t, err)
	assert.Len(t, tokens, 10000, "at the bound the listing answers whole")
}
