package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The journal as a session reads it, through the service: an owner sees their own calls and every call on the
// base they own, a member their own alone, an administrator's session every row; `bundle` narrows to a base
// given, and one not given is as unknown.
func TestTheJournalAsASessionReadsIt(t *testing.T) {
	svc, _ := newService(t, nil)
	ctx := t.Context()
	const peer = "127.0.0.1:4000"
	for _, slug := range []string{"ops", "docs"} {
		_, err := svc.CreateBundle(ctx, "cli:user", slug, "", "")
		require.NoError(t, err)
	}
	signIn := func(login, grants string) *store.Session {
		t.Helper()
		_, err := svc.console.AddUserAs(ctx, "cli:user", login, testPassword, RoleUser, []string{grants})
		require.NoError(t, err)
		_, sess, err := svc.console.Login(ctx, login, testPassword, peer)
		require.NoError(t, err)
		return sess
	}
	owner := signIn("owner", "ops:owner")
	reader := signIn("reader", "ops:read")
	other := signIn("other", "docs:write")
	_, err := svc.console.AddUser(ctx, "cli:user", "ada", testPassword)
	require.NoError(t, err)
	_, admin, err := svc.console.Login(ctx, "ada", testPassword, peer)
	require.NoError(t, err)

	at := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	row := func(tokenID, slug string) {
		t.Helper()
		svc.Journal(ctx, &store.JournalEntry{At: at, TokenID: tokenID, Actor: "x", Kind: store.JournalAPI, Name: "GET /api/admin/pulse", Bundle: slug, Status: "200", Ms: 1})
	}
	row(owner.ID, "ops")
	row(reader.ID, "ops")
	row(other.ID, "docs")
	row("stranger", "ops")
	row("stranger", "docs")

	since := int64(0)
	page := func(sess *store.Session, bundle string) []string {
		t.Helper()
		out, err := svc.JournalPageOf(ctx, sess, &since, "", "", bundle, 100)
		require.NoError(t, err)
		names := make([]string, 0, len(out.Journal))
		for _, e := range out.Journal {
			names = append(names, e.TokenID+"/"+e.Bundle)
		}
		return names
	}

	assert.ElementsMatch(t, []string{owner.ID + "/ops", reader.ID + "/ops", "stranger/ops"}, page(owner, ""),
		"the owner's own calls and every call on the base they own; the other base is not theirs")
	assert.ElementsMatch(t, []string{reader.ID + "/ops"}, page(reader, ""), "a member sees their own calls alone")
	assert.ElementsMatch(t, []string{other.ID + "/docs"}, page(other, "docs"), "bundle narrows to a base given")
	_, err = svc.JournalPageOf(ctx, owner, &since, "", "", "docs", 100)
	assert.ErrorIs(t, err, ErrNoBundle, "a base not given is as an unknown one")
	assert.Len(t, page(admin, ""), 5, "an administrator's session reads every row")
	_, err = svc.JournalPageOf(ctx, owner, &since, "other", "", "", 100)
	assert.ErrorIs(t, err, ErrInvalidJournalKind)

	// The baseline: no rows, and the cursor at the head — the same for a session as for an administrator.
	base, err := svc.JournalPageOf(ctx, owner, nil, "", "", "", 0)
	require.NoError(t, err)
	assert.Empty(t, base.Journal)
	assert.Positive(t, base.Next)
}
