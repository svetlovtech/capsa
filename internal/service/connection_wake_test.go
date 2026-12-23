package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/dropbox"
	"github.com/svetlovtech/capsa/internal/source/dropbox/dropboxtest"
	"github.com/svetlovtech/capsa/internal/source/gdrive"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The webhook's door over the fake's signature: a notification signed by a connection's own secret and naming
// its account makes it due at once and writes no row; a wrong signature, another account, a body out of the
// shape, a provider nothing stands under, change nothing. No request goes to the provider.

const boxSecret = `{"client_id":"app-1","client_secret":"app-s","refresh_token":"rt-1","account_id":"dbid:A"}`

func (f *connectionFixture) boxConnection(t *testing.T, title, secret string) *store.Connection {
	t.Helper()
	c, err := f.svc.CreateConnection(t.Context(), f.tok, f.slug,
		&ConnectionInput{Provider: dropbox.Name, Title: title, Root: "/notes", MaxMB: 5, Secret: json.RawMessage(secret)})
	require.NoError(t, err)
	require.NoError(t, f.repo.ConnectionFailed(t.Context(), c.ID, time.Hour), "the next pass an hour away")
	return c
}

func TestWakeConnectionsVerifiesThenNamesTheAccount(t *testing.T) {
	f := newConnectionFixture(t)
	f.svc.sources.Register(dropbox.Name, dropbox.Build)
	box := f.boxConnection(t, "the box", boxSecret)
	f.boxConnection(t, "another box", `{"client_id":"app-2","client_secret":"another","refresh_token":"rt-2","account_id":"dbid:B"}`)
	drive := f.connect(t) // the other provider's connection is no candidate
	before, err := f.repo.GetConnection(t.Context(), box.ID)
	require.NoError(t, err)
	body := []byte(`{"list_folder":{"accounts":["dbid:A","dbid:ZZZ"]}}`)
	right := dropboxtest.Signature("app-s", body)

	for name, in := range map[string]struct{ provider, signature, body string }{
		"the wrong secret":    {dropbox.Name, dropboxtest.Signature("another", body), string(body)},
		"no signature":        {dropbox.Name, "", string(body)},
		"another account":     {dropbox.Name, right, `{"list_folder":{"accounts":["dbid:OTHER"]}}`},
		"a body out of shape": {dropbox.Name, dropboxtest.Signature("app-s", []byte(`{"accounts":[]}`)), `{"accounts":[]}`},
		"over the bound":      {dropbox.Name, dropboxtest.Signature("app-s", []byte("a"+string(make([]byte, dropbox.MaxNotificationBytes)))), "a" + string(make([]byte, dropbox.MaxNotificationBytes))},
		"no provider":         {"no-such-provider", right, string(body)},
		"the other provider":  {"gdrive", right, string(body)},
	} {
		t.Run(name, func(t *testing.T) {
			n, err := f.svc.WakeConnections(t.Context(), in.provider, []byte(in.body), in.signature)
			assert.ErrorIs(t, err, ErrWakeRefused)
			assert.Equal(t, 0, n)
			got, err := f.repo.GetConnection(t.Context(), box.ID)
			require.NoError(t, err)
			assert.WithinDuration(t, before.NextPassAt, got.NextPassAt, time.Second, "nothing changed")
		})
	}

	n, err := f.svc.WakeConnections(t.Context(), dropbox.Name, body, right)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the one connection of the account named")
	got, err := f.repo.GetConnection(t.Context(), box.ID)
	require.NoError(t, err)
	assert.False(t, got.NextPassAt.After(time.Now().Add(time.Minute)), "due at once")
	assert.Equal(t, 1, got.Backoff, "a wake forgives no failure")
	assert.Equal(t, "", got.Cursor, "the pass follows by its cursor: none is written")
	// a wake, a sync now, stamp next_pass_at with the database's now(), kept to the millisecond: read a second later, never a hair before it
	due, err := f.repo.ConnectionsDue(t.Context(), time.Now().Add(time.Second), 10)
	require.NoError(t, err)
	require.Len(t, due, 2, "the pass takes the woken one and the other provider's at its tick")
	assert.Equal(t, []int64{drive.ID, box.ID}, []int64{due[0].ID, due[1].ID}, "by their next pass: the woken one after the earlier one")
	entries, err := f.repo.AuditAfter(t.Context(), 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 4, "the bundle's make and the connections': a wake writes no row")
}

func TestWakeConnectionsNamesNoConnectionOfAProviderWithoutAWebhook(t *testing.T) {
	f := newConnectionFixture(t)
	f.connect(t)
	n, err := f.svc.WakeConnections(t.Context(), gdrive.Name, []byte(`{}`), "sig")
	assert.ErrorIs(t, err, ErrWakeRefused, "no candidate stands an Inbox: nothing verified")
	assert.Equal(t, 0, n)
}

// The setting on — the base in a database of its own: the wake walks the home and then the base's database, and the
// connection the base holds is made due at once there. No row in either log: a wake is not a change.
func TestWakeConnectionsWalksIntoABaseDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	svc := New(home, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn)})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	reg := &source.Registry{}
	reg.Register(dropbox.Name, dropbox.Build)
	svc.SetSources(reg)
	ctx := t.Context()
	b, err := svc.CreateBundle(ctx, "agent", "own", "", "")
	require.NoError(t, err)
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	require.NotEmpty(t, b.Database, "the base lives in a database of its own")
	tok := &store.Token{Name: "admin", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	c, err := svc.CreateConnection(ctx, tok, b.Slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box", Root: "/notes", MaxMB: 5,
		Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	own, err := svc.storeOf(ctx, b)
	require.NoError(t, err)
	require.NoError(t, own.ConnectionFailed(ctx, c.ID, time.Hour), "the next pass an hour away")
	ownHead, err := own.AuditHead(ctx)
	require.NoError(t, err)
	homeHead, err := home.AuditHead(ctx)
	require.NoError(t, err)

	body := []byte(`{"list_folder":{"accounts":["dbid:A"]}}`)
	n, err := svc.WakeConnections(ctx, dropbox.Name, body, dropboxtest.Signature("another", body))
	assert.ErrorIs(t, err, ErrWakeRefused, "a signature no secret of the base's connection made")
	assert.Equal(t, 0, n)

	n, err = svc.WakeConnections(ctx, dropbox.Name, body, dropboxtest.Signature("app-s", body))
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the connection in the base's database")
	own, err = svc.storeOf(ctx, b)
	require.NoError(t, err)
	got, err := own.GetConnection(ctx, c.ID)
	require.NoError(t, err)
	assert.False(t, got.NextPassAt.After(time.Now().Add(time.Minute)), "due at once")
	assert.Equal(t, 1, got.Backoff, "a wake forgives no failure")
	after, err := own.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, ownHead, after, "no row in the base's log")
	after, err = home.AuditHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, homeHead, after, "no row in the home's")
}

// The setting on: a base's database that cannot be opened ends the wake with ErrBaseDatabase — the door answers
// 503, and the provider's next notification asks again — after the wakes that stood. The home is walked first: a
// base there holds one connection and a base in a database of its own another, and that database cannot be opened.
// The home's connection is woken and its wake stands; the base's is not, and the answer is the error with the count
// of the one. A pass skips such a base (walkDatabases); a door does not say yes to a wake that did not stand.
func TestWakeConnectionsEndsWithADatabaseThatCannotBeOpened(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	dark := ""
	opener := teststore.BaseOpener(t, dsn)
	closed := func(ctx context.Context, database string) (store.Store, error) {
		if database == dark {
			return nil, errors.New("the database was dropped by hand")
		}
		return opener(ctx, database)
	}
	logs := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(home, nil, logs, Config{DatabasePerBase: true, OpenDatabase: closed})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	reg := &source.Registry{}
	reg.Register(dropbox.Name, dropbox.Build)
	svc.SetSources(reg)
	ctx := t.Context()
	tok := &store.Token{Name: "admin", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	// A base of the home — made as the setting is off — holds one connection; a base in a database of its own another.
	plain := New(home, nil, logs, Config{})
	plain.SetSources(reg)
	h, err := plain.CreateBundle(ctx, "agent", "home", "", "")
	require.NoError(t, err)
	require.Empty(t, h.Database, "the base lives in the home")
	hc, err := plain.CreateConnection(ctx, tok, h.Slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box at home", Root: "/notes", MaxMB: 5,
		Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	require.NoError(t, home.ConnectionFailed(ctx, hc.ID, time.Hour), "the next pass an hour away: a wake is seen")
	b, err := svc.CreateBundle(ctx, "agent", "own", "", "")
	require.NoError(t, err)
	require.NotEmpty(t, b.Database, "the base lives in a database of its own")
	teststore.DropDatabases(t, db, store.DatabaseName(b.ID, b.Slug))
	c, err := svc.CreateConnection(ctx, tok, b.Slug, &ConnectionInput{Provider: dropbox.Name, Title: "the box", Root: "/notes", MaxMB: 5,
		Secret: json.RawMessage(boxSecret)})
	require.NoError(t, err)
	own, err := svc.storeOf(ctx, b)
	require.NoError(t, err)
	require.NoError(t, own.ConnectionFailed(ctx, c.ID, time.Hour), "the next pass an hour away")
	dark = b.Database
	svc.baseStores.closeNamed(dark) // its store, open from the make, is let go: the walk opens the database again — and cannot

	body := []byte(`{"list_folder":{"accounts":["dbid:A"]}}`)
	n, err := svc.WakeConnections(ctx, dropbox.Name, body, dropboxtest.Signature("app-s", body))
	assert.ErrorIs(t, err, ErrBaseDatabase, "the base's database cannot be opened: the wake is not yes")
	assert.Equal(t, 1, n, "the connection of the home was woken before it, and its wake stands")
	got, err := home.GetConnection(ctx, hc.ID)
	require.NoError(t, err)
	assert.False(t, got.NextPassAt.After(time.Now().Add(time.Minute)), "due at once")
}
