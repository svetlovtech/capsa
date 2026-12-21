package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/source/dropbox"
	"github.com/svetlovtech/capsa/internal/source/dropbox/dropboxtest"
	"github.com/svetlovtech/capsa/internal/source/gdrive"
	"github.com/svetlovtech/capsa/internal/store"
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
		"no provider":         {"yandex", right, string(body)},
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
	due, err := f.repo.ConnectionsDue(t.Context(), time.Now(), 10)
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
