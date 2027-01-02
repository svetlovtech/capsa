package bearer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The console's session cookie: admitted by the admin API alone, from the console's own origin, from loopback.
// /mcp keeps Wrap, which reads no cookie.

const (
	testPassword = "a password long enough"

	detailMissingAuth  = "Missing or invalid Authorization header"
	detailInvalidToken = "Invalid or inactive bearer token"

	sameSite       = "Sec-Fetch-Site"
	sameSiteOrigin = "same-origin"
	headerCookie   = "Cookie"
	hostConsole    = "127.0.0.1:8116"
	peerBrowser    = "127.0.0.1:4000"
)

// openSession makes a user and opens a session: the token its cookie carries.
func openSession(t *testing.T, svc *service.Service, login string) string {
	t.Helper()
	_, err := svc.Console().AddUser(t.Context(), "admin", login, testPassword)
	require.NoError(t, err)
	token, _, err := svc.Console().Login(t.Context(), login, testPassword, "127.0.0.1")
	require.NoError(t, err)
	return token
}

// detail decodes the {"detail": ...} body of an error answer.
func detail(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Detail string `json:"detail"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body.Detail
}

// assertRefusal checks the answer of the gate: the status, JSON, and its detail.
func assertRefusal(t *testing.T, rec *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	assert.Equal(t, status, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.Equal(t, want, detail(t, rec))
}

// credential is a token and its plaintext, as CreateToken hands them out: the plaintext exists only there.
type credential struct {
	plaintext string
	token     *store.Token
}

// mint issues a token of the scopes on the service.
func mint(t *testing.T, svc *service.Service, name string, scopes ...string) credential {
	t.Helper()
	plaintext, token, err := svc.Tokens().CreateToken(t.Context(), "admin", name, scopes, nil)
	require.NoError(t, err)
	return credential{plaintext: plaintext, token: token}
}

// newService is the service over the binary's store on PostgreSQL, with a fake embeddings provider.
func newService(t *testing.T) *service.Service {
	t.Helper()
	return service.New(teststore.Store(t), embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
}

// send makes one GET to h for the Host given, from peer, with the headers.
func send(t *testing.T, h http.Handler, host, peer string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/me", http.NoBody)
	req.Host, req.RemoteAddr = host, peer
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// theCookie is the headers of a browser request carrying a session's token.
func theCookie(token string) map[string]string {
	return map[string]string{headerCookie: SessionCookie + "=" + token, sameSite: sameSiteOrigin}
}

func TestWrapAdminAdmitsASession(t *testing.T) {
	svc := newService(t)
	token := openSession(t, svc, "alice")
	var got *store.Token
	h := wrapAdmin(svc.Tokens(), svc.Console(), http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = From(r.Context())
	}))

	tests := []struct {
		name    string
		peer    string
		headers map[string]string
	}{
		{"the browser names the site", peerBrowser, theCookie(token)},
		{"an address typed: no site", peerBrowser, joined(theCookie(token), sameSite, "none")},
		{"no fetch header: the origin is the console's host", peerBrowser, originOnly(token, "http://127.0.0.1:8116")},
		{"no fetch header behind TLS: the origin is the console's, in https", peerBrowser, joined(originOnly(token, "https://127.0.0.1:8116"), "X-Forwarded-Proto", "https")},
		{"another address of the loopback range", "127.9.9.9:1", theCookie(token)},
		{"IPv6 loopback", "[::1]:4000", theCookie(token)},
		{"IPv4 mapped in IPv6", "[::ffff:127.0.0.1]:4000", theCookie(token)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got = nil
			rec := send(t, h, hostConsole, tt.peer, tt.headers)
			require.Equal(t, http.StatusOK, rec.Code, "admitted: %s", rec.Body.String())
			require.NotNil(t, got, "the token is in the context")
			assert.NotEmpty(t, got.ID, "the session's id: a task it claims is held by that session")
			assert.Equal(t, []string{store.ScopeAdmin}, got.Scopes, "the admin scope alone")
			assert.True(t, got.AllBundles, "no bundle restriction")
			assert.Equal(t, "user:alice", got.Name, "named by the login of the session's user, in the one read of the session")
			assert.Empty(t, rec.Header().Values("Set-Cookie"), "a live session is left as it is")
		})
	}

	// The host is compared without regard to case.
	got = nil
	rec := send(t, h, "console.example:8116", peerBrowser, originOnly(token, "http://CONSOLE.example:8116"))
	assert.Equal(t, http.StatusOK, rec.Code)
	require.NotNil(t, got)

	// A session of an admin is held to the admin scope on every route, its own scope included: a route of a bundle,
	// which asks a token for read or write, admits the session unchanged. What an admin's session gets today is
	// what it keeps.
	route := WrapAdminAs(svc.Tokens(), svc.Console(), store.ScopeAdmin, store.ScopeWrite, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = From(r.Context())
	}), nil)
	rec = send(t, route, hostConsole, peerBrowser, theCookie(token))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "alice", strings.TrimPrefix(got.Name, "user:"))
}

// originOnly carries the cookie with an Origin header and no fetch header.
func originOnly(token, origin string) map[string]string {
	return joined(map[string]string{headerCookie: SessionCookie + "=" + token, "Origin": origin})
}

// A line of the console alone: a bearer is held to the line's own scope or to the admin scope — a token of
// that scope reaches the line, an administrator's token keeps it, and one with neither is refused naming the
// line's scope. A session's cookie is held to the line's scope, as on every line that names one.
// A line of the console alone: a bearer is held to the line's own scope or to the admin scope — a token of
// that scope reaches the line, an administrator's token keeps it, and one with neither is refused naming the
// line's scope. A session's cookie is held to the line's scope, as on every line that names one.
func TestWrapAdminEither(t *testing.T) {
	svc := newService(t)
	reached := false
	h := WrapAdminEither(svc.Tokens(), svc.Console(), store.ScopeRead, store.ScopeRead, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }), nil)
	const bearer = "Authorization"

	t.Run("a bearer", func(t *testing.T) {
		for name, tt := range map[string]struct {
			scopes []string
			want   int
		}{
			"own":   {[]string{store.ScopeRead}, http.StatusOK},
			"admin": {[]string{store.ScopeAdmin}, http.StatusOK},
			"both":  {[]string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, http.StatusOK},
			"other": {[]string{store.ScopeWrite}, http.StatusForbidden},
		} {
			c := mint(t, svc, "either-"+name, tt.scopes...)
			reached = false
			rec := send(t, h, hostConsole, "203.0.113.9:4000", map[string]string{bearer: "Bearer " + c.plaintext})
			require.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.Equal(t, tt.want == http.StatusOK, reached, name)
			if tt.want == http.StatusForbidden {
				assertRefusal(t, rec, http.StatusForbidden, `this token (either-`+name+`) has no "read" scope`)
			}
		}
		rec := send(t, h, hostConsole, peerBrowser, nil)
		assertRefusal(t, rec, http.StatusUnauthorized, detailMissingAuth)
	})

	// A session's cookie: an admin's answers the admin scope, and a member's their level — the union of the
	// grants on a route naming no base, where read is always.
	_, err := svc.CreateBundle(t.Context(), "admin", "either", "", "")
	require.NoError(t, err)
	member := func(login string, grants ...string) string {
		_, err := svc.Console().AddUserAs(t.Context(), "admin", login, testPassword, service.RoleUser, grants)
		require.NoError(t, err)
		token, _, err := svc.Console().Login(t.Context(), login, testPassword, "127.0.0.1")
		require.NoError(t, err)
		return token
	}
	for name, cookie := range map[string]string{
		"an admin's session": openSession(t, svc, "either-admin"),
		"a member at write":  member("either-writer", "either:write"),
		"a member at read":   member("either-reader", "either:read"),
	} {
		reached = false
		rec := send(t, h, hostConsole, peerBrowser, theCookie(cookie))
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", name, rec.Body.String())
		assert.True(t, reached, name)
	}
}

func TestWrapAdminRefusesForeignOrigins(t *testing.T) {
	svc := newService(t)
	token := openSession(t, svc, "alice")
	var reached bool
	h := wrapAdmin(svc.Tokens(), svc.Console(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))

	tests := []struct {
		name    string
		host    string
		headers map[string]string
	}{
		{"cross-site", hostConsole, joined(theCookie(token), sameSite, "cross-site")},
		{"a sibling on the same site", "capsa.example.com", joined(theCookie(token), sameSite, "same-site")},
		{"a foreign origin", hostConsole, originOnly(token, "https://evil.example")},
		{"the console's host on another port", hostConsole, originOnly(token, "http://127.0.0.1:9999")},
		{"the host as a prefix of another", "capsa.example.com", originOnly(token, "https://capsa.example.com.evil.example")},
		{"a sandboxed origin: null", hostConsole, originOnly(token, "null")},
		{"not a URL", hostConsole, originOnly(token, "::")},
		{"no origin at all: not a browser", hostConsole, map[string]string{headerCookie: SessionCookie + "=" + token}},
		// The fetch header and the Origin come together, and a site that is named and is not the console's is
		// refused whatever the Origin beside it says: the host alone admitted a page of the same site over
		// another scheme, which SameSite=Strict does not stop.
		{"a sibling on the same site, naming the console's host", "capsa.example.com", joined(originOnly(token, "http://capsa.example.com"), sameSite, "same-site", "X-Forwarded-Proto", "https")},
		{"cross-site, naming the console's host", "capsa.example.com", joined(originOnly(token, "http://capsa.example.com"), sameSite, "cross-site")},
		// Without the fetch header the Origin's scheme is the request's too, read as the cookie's Secure is.
		{"an https origin on a plain request", hostConsole, originOnly(token, "https://127.0.0.1:8116")},
		{"an http origin behind TLS", "capsa.example.com", joined(originOnly(token, "http://capsa.example.com"), "X-Forwarded-Proto", "https")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reached = false
			rec := send(t, h, tt.host, peerBrowser, tt.headers)
			assert.False(t, reached)
			assertRefusal(t, rec, http.StatusForbidden, "a session cookie is accepted from the console's own origin only")
			assert.Empty(t, rec.Header().Values("Set-Cookie"), "the session is untouched")
		})
	}

	// Untouched: the same session is still admitted from the console's origin.
	reached = false
	assert.Equal(t, http.StatusOK, send(t, h, hostConsole, peerBrowser, theCookie(token)).Code)
	assert.True(t, reached)
}

func TestWrapAdminRefusesAPeerThatIsNotLoopback(t *testing.T) {
	svc := newService(t)
	token := openSession(t, svc, "alice")
	var reached bool
	h := wrapAdmin(svc.Tokens(), svc.Console(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	for _, peer := range []string{"192.0.2.1:1234", "[2001:db8::1]:443", "::ffff:192.0.2.1:1", "", "@", "/run/capsa.sock"} {
		rec := send(t, h, hostConsole, peer, theCookie(token))
		assert.False(t, reached, peer)
		assertRefusal(t, rec, http.StatusUnauthorized, "a session cookie is accepted from loopback only")
		assert.Empty(t, rec.Header().Values("Set-Cookie"), "nothing is cleared for a foreign peer", peer)
	}
	// The session is untouched there too.
	assert.Equal(t, http.StatusOK, send(t, h, hostConsole, peerBrowser, theCookie(token)).Code)
}

func TestWrapAdminEndsADeadSession(t *testing.T) {
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	alice := openSession(t, svc, "alice")
	bob := openSession(t, svc, "bob")
	// A session that ran out on the server's clock, made behind the service: its end is before its creation.
	u, err := svc.Console().AddUser(t.Context(), "admin", "carol", testPassword)
	require.NoError(t, err)
	sum := sha256.Sum256([]byte("ran-out"))
	_, err = repo.CreateSession(t.Context(), u.ID, hex.EncodeToString(sum[:]), -time.Second, nil)
	require.NoError(t, err)

	var reached bool
	h := wrapAdmin(svc.Tokens(), svc.Console(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached = true
	}))

	// Each in its order: what one changes, the next does not rely on.
	steps := []struct {
		name string
		cook string
	}{
		{"unknown", "never-issued"},
		{"logged out", alice}, // Logout below ends it first
		{"user disabled", bob},
		{"ran out", "ran-out"},
		{"a bearer token is not a session", mint(t, svc, "not-a-session", store.ScopeAdmin).plaintext},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			if step.name == "logged out" {
				require.NoError(t, svc.Console().Logout(t.Context(), alice))
			}
			if step.name == "user disabled" {
				_, err := svc.Console().SetUserDisabled(t.Context(), "admin", "bob", true)
				require.NoError(t, err)
			}
			reached = false
			rec := send(t, h, hostConsole, peerBrowser, theCookie(step.cook))
			assert.False(t, reached)
			assertRefusal(t, rec, http.StatusUnauthorized, "no session, or the session ran out")
			require.Len(t, rec.Header().Values("Set-Cookie"), 1, "the dead session's cookie is cleared")
			assert.Negative(t, oneCookie(t, rec).MaxAge)
		})
	}

	// An empty cookie is no credential: Wrap's own 401, and nothing written.
	reached = false
	rec := send(t, h, hostConsole, peerBrowser, map[string]string{headerCookie: SessionCookie + "=", sameSite: sameSiteOrigin})
	assertRefusal(t, rec, http.StatusUnauthorized, detailMissingAuth)
	assert.Empty(t, rec.Header().Values("Set-Cookie"))
	assert.False(t, reached)
}

func TestWrapAdminKeepsTheBearer(t *testing.T) {
	svc := newService(t)
	admin := mint(t, svc, "admin", store.ScopeAdmin)
	token := openSession(t, svc, "alice")
	var reached bool
	h := wrapAdmin(svc.Tokens(), svc.Console(), http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached = true
		assert.Equal(t, admin.token.ID, From(r.Context()).ID, "the bearer, never the cookie beside it")
	}))

	// A bearer is exempt from the origin check and from loopback: scripts and agents are not the console.
	headers := joined(map[string]string{
		"Authorization": "Bearer " + admin.plaintext, sameSite: "cross-site",
		"Origin": "https://evil.example",
	}, headerCookie, SessionCookie+"="+token)
	assert.Equal(t, http.StatusOK, send(t, h, hostConsole, "192.0.2.1:1234", headers).Code)
	assert.True(t, reached)

	// A session is not a bearer: Wrap's refusal, and the session lives on.
	reached = false
	rec := send(t, h, hostConsole, peerBrowser, map[string]string{"Authorization": "Bearer " + token, sameSite: sameSiteOrigin})
	assert.False(t, reached)
	assertRefusal(t, rec, http.StatusForbidden, detailInvalidToken)
	cookie := wrapAdmin(svc.Tokens(), svc.Console(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	assert.Equal(t, http.StatusOK, send(t, cookie, hostConsole, peerBrowser, theCookie(token)).Code)
	assert.True(t, reached, "the session lives on")
}

func TestWrapAdminStoreUnavailable(t *testing.T) {
	token := openSession(t, newService(t), "alice")
	// The store of a database that is closed: every question of it fails.
	st, db, _ := teststore.StoreOnDB(t)
	require.NoError(t, db.Close())
	dead := service.New(st, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	h := wrapAdmin(dead.Tokens(), dead.Console(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("an unavailable store admits nothing")
	}))
	rec := send(t, h, hostConsole, peerBrowser, theCookie(token))
	assertRefusal(t, rec, http.StatusServiceUnavailable, "Session storage is unavailable, try again later")
	assert.Empty(t, rec.Header().Values("Set-Cookie"), "a store that failed does not end the session")
}

// /mcp keeps Wrap, and Wrap reads no cookie: a live session's token in the cookie, no bearer, answers the 401 of
// a missing header, and the session lives on.
func TestWrapNeverReadsACookie(t *testing.T) {
	svc := newService(t)
	token := openSession(t, svc, "alice")
	var reached bool
	h := Wrap(svc.Tokens(), "", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }), nil)
	rec := send(t, h, hostConsole, peerBrowser, theCookie(token))
	assert.False(t, reached)
	assertRefusal(t, rec, http.StatusUnauthorized, detailMissingAuth)

	h = wrapAdmin(svc.Tokens(), svc.Console(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	assert.Equal(t, http.StatusOK, send(t, h, hostConsole, peerBrowser, theCookie(token)).Code)
	assert.True(t, reached)
}

func TestLoopbackOnly(t *testing.T) {
	var reached bool
	h := loopbackOnly(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	for _, peer := range []string{peerBrowser, "127.9.9.9:1", "[::1]:1", "[::ffff:127.0.0.1]:1"} {
		reached = false
		assert.Equal(t, http.StatusOK, send(t, h, hostConsole, peer, nil).Code, peer)
		assert.True(t, reached, peer)
	}
	for _, peer := range []string{"192.0.2.1:1234", "[2001:db8::1]:2", "", "@", "/run/capsa.sock"} {
		reached = false
		rec := send(t, h, hostConsole, peer, nil)
		assert.Equal(t, http.StatusNotFound, rec.Code, peer)
		assert.False(t, reached, peer)
	}
}

func TestSessionCookie(t *testing.T) {
	tests := []struct {
		name   string
		proto  string
		secure bool
	}{
		{"nothing said: behind a tunnel the cookie must still be sent", "", false},
		{"http", "http", false},
		{"https", "https", true},
		{"the case does not matter", "HTTPS", true},
		{"a list: the first is the client's", "https, http", true},
		{"a list behind http", "http, https", false},
		{"space after the comma", "https , http", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/admin/login", http.NoBody)
			if tt.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tt.proto)
			}
			rec := httptest.NewRecorder()
			SetSessionCookie(rec, req, "a-token", 12*time.Hour)
			c := oneCookie(t, rec)
			assert.Equal(t, SessionCookie, c.Name)
			assert.Equal(t, "a-token", c.Value)
			assert.Equal(t, "/", c.Path)
			assert.True(t, c.HttpOnly)
			assert.Equal(t, http.SameSiteStrictMode, c.SameSite)
			assert.Equal(t, 43200, c.MaxAge, "twelve hours, absolute")
			assert.Equal(t, tt.secure, c.Secure)
			assert.Empty(t, c.Domain, "a host cookie: only the console's own host")

			rec = httptest.NewRecorder()
			ClearSessionCookie(rec, req)
			c = oneCookie(t, rec)
			assert.Empty(t, c.Value)
			assert.Negative(t, c.MaxAge, "dropped")
			assert.Equal(t, "/", c.Path, "the same name and path: what a browser matches")
			assert.Equal(t, SessionCookie, c.Name)
		})
	}
}

// joined is headers with the pairs added.
func joined(headers map[string]string, pairs ...string) map[string]string {
	out := make(map[string]string, len(headers)+len(pairs)/2)
	maps.Copy(out, headers)
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = pairs[i+1]
	}
	return out
}

// oneCookie reads the one cookie a response sets.
func oneCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1, "one cookie is set")
	return cookies[0]
}
