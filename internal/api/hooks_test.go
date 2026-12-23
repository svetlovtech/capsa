package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/dropbox"
	"github.com/svetlovtech/capsa/internal/source/dropbox/dropboxtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// Dropbox's webhook on the server's own mux: the two routes are the table's open class — answered to a peer that
// is not loopback and carries no token, and on no door but /api/v1. A notification signed by a connection's own
// secret and naming its account makes it due at once and writes no row; anything else is refused with nothing
// changed. No request goes to the provider.

const hookSecret = `{"client_id":"app-1","client_secret":"app-s","refresh_token":"rt-1","account_id":"dbid:A"}`

// hookFix is the webhook's fixture: the server as the server mounts it, a base, and one connection of Dropbox
// whose next pass stands an hour away — so a wake is seen.
type hookFix struct {
	svc  *service.Service
	h    http.Handler
	st   store.Store
	tok  *store.Token
	slug string
	conn *store.Connection
}

func newHookFix(t *testing.T) *hookFix {
	t.Helper()
	st := teststore.Store(t)
	svc, h, _ := adminOver(t, st)
	reg := &source.Registry{}
	reg.Register(dropbox.Name, dropbox.Build)
	svc.SetSources(reg)
	f := &hookFix{svc: svc, h: h, st: st, slug: "box", tok: &store.Token{Name: "admin", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}}
	_, err := svc.CreateBundle(t.Context(), "cli:test", f.slug, "", "")
	require.NoError(t, err)
	f.conn, err = svc.CreateConnection(t.Context(), f.tok, f.slug,
		&service.ConnectionInput{Provider: dropbox.Name, Title: "the box", Root: "/notes", MaxMB: 5, Secret: json.RawMessage(hookSecret)})
	require.NoError(t, err)
	require.NoError(t, st.ConnectionFailed(t.Context(), f.conn.ID, time.Hour), "the next pass an hour away")
	return f
}

// nextPass is when the connection's next pass stands.
func (f *hookFix) nextPass(t *testing.T) time.Time {
	t.Helper()
	got, err := f.svc.Connection(t.Context(), f.tok, f.slug, f.conn.ID)
	require.NoError(t, err)
	return got.NextPassAt
}

// hook is a call as the provider makes it: a peer that is not loopback, no token, the signature as it came. The
// headers given are set beside the signature.
func hook(t *testing.T, h http.Handler, method, path, signature string, body []byte, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if signature != "" {
		req.Header.Set("X-Dropbox-Signature", signature)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDropboxWebhookVerificationEchoesTheChallenge(t *testing.T) {
	f := newHookFix(t)
	rec := hook(t, f.h, http.MethodGet, V1Prefix+"/hooks/dropbox?challenge=echo-me-7f3a", "", nil)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "echo-me-7f3a", rec.Body.String(), "the challenge alone is the body")
	assert.Equal(t, "text/plain; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))

	empty := hook(t, f.h, http.MethodGet, V1Prefix+"/hooks/dropbox", "", nil)
	assert.Equal(t, http.StatusOK, empty.Code)
	assert.Empty(t, empty.Body.String(), "no challenge: nothing echoed")

	long := strings.Repeat("a", maxChallengeBytes+1)
	assert.Equal(t, http.StatusBadRequest, hook(t, f.h, http.MethodGet, V1Prefix+"/hooks/dropbox?challenge="+long, "", nil).Code, "a challenge over its bound")

	// The webhook is /api/v1's alone, and answers the two methods alone.
	assert.Equal(t, http.StatusNotFound, hook(t, f.h, http.MethodGet, Prefix+"/hooks/dropbox?challenge=x", "", nil).Code, "the admin API has no webhook")
	assert.Equal(t, http.StatusMethodNotAllowed, hook(t, f.h, http.MethodPut, V1Prefix+"/hooks/dropbox", "", nil).Code)
}

func TestDropboxWebhookNotificationWakesTheSignedAccounts(t *testing.T) {
	f := newHookFix(t)
	body := []byte(`{"list_folder":{"accounts":["dbid:A"]}}`)
	right := dropboxtest.Signature("app-s", body)
	before := f.nextPass(t)
	entries, err := f.st.AuditAfter(t.Context(), 0, 100)
	require.NoError(t, err)

	rec := hook(t, f.h, http.MethodPost, V1Prefix+"/hooks/dropbox", right, body, "Content-Type", "application/json")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var view hookWakeView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
	assert.Equal(t, 1, view.Woken, "the one connection of the account named")
	after := f.nextPass(t)
	assert.False(t, after.After(time.Now().Add(time.Minute)), "due at once")
	assert.True(t, before.After(time.Now().Add(time.Minute)), "and it stood an hour away before")
	// a wake, a sync now, stamp next_pass_at with the database's now(), kept to the millisecond: read a second later, never a hair before it
	due, err := f.st.ConnectionsDue(t.Context(), time.Now().Add(time.Second), 10)
	require.NoError(t, err)
	require.Len(t, due, 1, "the pass takes it at its tick")
	assert.Equal(t, f.conn.ID, due[0].ID)
	since, err := f.st.AuditAfter(t.Context(), 0, 100)
	require.NoError(t, err)
	assert.Len(t, since, len(entries), "a wake is no audit row")
	assert.NotContains(t, rec.Body.String(), "app-s")

	// A token carried changes nothing: the route asks for none, and a read-only one is neither refused nor needed.
	plaintext, _, err := f.svc.Tokens().CreateToken(t.Context(), "cli:test", "reader-of-hooks", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	again := hook(t, f.h, http.MethodPost, V1Prefix+"/hooks/dropbox", right, body, "Authorization", "Bearer "+plaintext)
	assert.Equal(t, http.StatusOK, again.Code, again.Body.String())
}

func TestDropboxWebhookRefusesWhatNoSecretSigned(t *testing.T) {
	f := newHookFix(t)
	before := f.nextPass(t)
	body := []byte(`{"list_folder":{"accounts":["dbid:A"]}}`)
	right := dropboxtest.Signature("app-s", body)
	over := append([]byte("a"), make([]byte, dropbox.MaxNotificationBytes)...)

	for name, in := range map[string]struct {
		signature string
		body      []byte
		want      int
	}{
		"the wrong secret":    {dropboxtest.Signature("another", body), body, http.StatusForbidden},
		"no signature":        {"", body, http.StatusForbidden},
		"another account":     {right, []byte(`{"list_folder":{"accounts":["dbid:OTHER"]}}`), http.StatusForbidden},
		"a body out of shape": {dropboxtest.Signature("app-s", []byte(`{"accounts":[]}`)), []byte(`{"accounts":[]}`), http.StatusForbidden},
		"over the bound":      {dropboxtest.Signature("app-s", over), over, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			rec := hook(t, f.h, http.MethodPost, V1Prefix+"/hooks/dropbox", in.signature, in.body)
			assert.Equal(t, in.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), `"detail"`)
			assert.NotContains(t, rec.Body.String(), "dbid:", "the body's accounts are echoed nowhere")
			assert.WithinDuration(t, before, f.nextPass(t), time.Second, "nothing changed")
		})
	}

	assert.Equal(t, http.StatusNotFound, hook(t, f.h, http.MethodPost, Prefix+"/hooks/dropbox", right, body).Code, "the admin API has no webhook")
	assert.Equal(t, http.StatusMethodNotAllowed, hook(t, f.h, http.MethodDelete, V1Prefix+"/hooks/dropbox", right, body).Code)
}

// The setting on (CAPSA_DATABASE_PER_BASE): a base's database that cannot be opened ends the wake where it stood,
// and the door answers 503 — the provider's next notification asks again — after the wake that stood: the
// connection of a base of the home is due at once, and the answer names no account. Once the database answers
// again, the next notification is 200 and repeats the wake that stood beside the base's own.
func TestDropboxWebhookAnswersUnavailableWhenABaseDatabaseCannotBeOpened(t *testing.T) {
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
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(home, nil, logger, service.Config{DatabasePerBase: true, OpenDatabase: closed})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	reg := &source.Registry{}
	reg.Register(dropbox.Name, dropbox.Build)
	svc.SetSources(reg)
	ctx := t.Context()
	tok := &store.Token{Name: "admin", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}
	box := &service.ConnectionInput{Provider: dropbox.Name, Title: "the box", Root: "/notes", MaxMB: 5, Secret: json.RawMessage(hookSecret)}
	// A base of the home — made as the setting is off — holds one connection; a base in a database of its own another.
	plain := service.New(home, nil, logger, service.Config{})
	plain.SetSources(reg)
	_, err := plain.CreateBundle(ctx, "agent", "home", "", "")
	require.NoError(t, err)
	atHome, err := plain.CreateConnection(ctx, tok, "home", box)
	require.NoError(t, err)
	require.NoError(t, home.ConnectionFailed(ctx, atHome.ID, time.Hour), "the next pass an hour away")
	own, err := svc.CreateBundle(ctx, "agent", "own", "", "")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.DatabaseName(own.ID, own.Slug)+`" WITH (FORCE)`)
	})
	inBase, err := svc.CreateConnection(ctx, tok, "own", box)
	require.NoError(t, err)
	require.NoError(t, svc.CloseBaseStores(), "nothing held: the walk opens the base's database again — and cannot")
	dark = own.Database
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)

	body := []byte(`{"list_folder":{"accounts":["dbid:A"]}}`)
	right := dropboxtest.Signature("app-s", body)
	rec := hook(t, mux, http.MethodPost, V1Prefix+"/hooks/dropbox", right, body)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"detail"`)
	assert.NotContains(t, rec.Body.String(), "dbid:", "the body's accounts are echoed nowhere")
	got, err := home.GetConnection(ctx, atHome.ID)
	require.NoError(t, err)
	assert.False(t, got.NextPassAt.After(time.Now().Add(time.Minute)), "the home's connection was woken, and its wake stands")

	// The database answers again: the next notification repeats the wake that stood and wakes the base's own.
	dark = ""
	rec = hook(t, mux, http.MethodPost, V1Prefix+"/hooks/dropbox", right, body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var view hookWakeView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
	assert.Equal(t, 2, view.Woken, "the one at home and the one in the base's database")
	there, err := opener(ctx, own.Database)
	require.NoError(t, err)
	inOwn, err := there.GetConnection(ctx, inBase.ID)
	require.NoError(t, err)
	assert.False(t, inOwn.NextPassAt.After(time.Now().Add(time.Minute)), "the base's connection is due at once after the retry")
}
