package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The console's login over HTTP: the cookie, the origin check, the
// loopback rule and the throttle — the four pins.

const (
	alicePassword = "a password long enough"
	aliceGood     = `{"login":"alice","password":"a password long enough"}`
	aliceBad      = `{"login":"alice","password":"wrong password"}`
)

// from is a request to h from a loopback peer, as the browser sends it: under
// a loopback host and the console's site named. The headers given replace the
// site. httptest's own peer is not loopback, its request names another host and
// names no site: all three are refused.
func from(t *testing.T, method, path, body string, headers ...string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr, req.Host = "127.0.0.1:4000", "127.0.0.1:8116"
	req.Header.Set(headerSecFetchSite, "same-origin")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return req
}

// get answers what h wrote for req, decoded.
func get(t *testing.T, h http.Handler, req *http.Request) resp {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := resp{status: rec.Code, raw: rec.Body.String()}
	_ = json.Unmarshal([]byte(out.raw), &out.body)
	return out
}

func write(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func carrying(req *http.Request, token string) *http.Request {
	req.AddCookie(&http.Cookie{Name: bearer.SessionCookie, Value: token})
	return req
}

// add makes a user through the service, as `capsa user add` does, and makes its stored hash a cheap one.
func add(t *testing.T, svc *service.Service, login string) {
	t.Helper()
	_, err := svc.Console().AddUser(t.Context(), "cli", login, alicePassword)
	require.NoError(t, err)
	cheapUser(t, svc, login, alicePassword)
}

// sessionCookie reads the one cookie a response set.
func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1, "one cookie is set: %v", rec.Header().Values("Set-Cookie"))
	return cookies[0]
}

func TestLoginSetsTheSessionCookie(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)

	// No credential: the gate's own 401.
	assert.Equal(t, http.StatusUnauthorized, get(t, h, from(t, http.MethodGet, "/api/admin/me", "")).status)

	// The login is looked up in lowercase, however it is typed.
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", `{"login":" Alice ","password":"a password long enough"}`))
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Body.String(), "the token rides the cookie alone")
	c := sessionCookie(t, rec)
	token := c.Value
	assert.Equal(t, bearer.SessionCookie, c.Name)
	assert.Equal(t, "/", c.Path)
	assert.Empty(t, c.Domain, "a host-only cookie: no Domain attribute")
	assert.True(t, c.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite)
	assert.Equal(t, 43200, c.MaxAge, "twelve hours, absolute")
	assert.False(t, c.Secure, "nothing said the request came over TLS")
	assert.Len(t, token, 43, "32 random bytes, base64url without padding")
	assert.NotContains(t, token, "=")

	// /me answers the login and the role; the admin API admits the cookie as an admin.
	me := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), token))
	require.Equal(t, http.StatusOK, me.status, me.raw)
	assert.Equal(t, map[string]any{fieldLogin: userAlice, fieldRole: roleAdmin, "plugins": []any{"tasks"}}, me.obj())
	assert.Equal(t, http.StatusOK, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/bundles", ""), token)).status,
		"the rest of the admin API admits the session as an admin")

	// Logout: 204, the cookie cleared, the session gone.
	rec = write(h, carrying(from(t, http.MethodPost, "/api/admin/logout", ""), token))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Negative(t, sessionCookie(t, rec).MaxAge, "dropped")
	assert.Equal(t, http.StatusUnauthorized, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), token)).status)

	// The proxy in front says TLS: Secure.
	add(t, svc, "bob")
	rec = write(h, from(t, http.MethodPost, "/api/admin/login", `{"login":"bob","password":"a password long enough"}`,
		"X-Forwarded-Proto", "https"))
	require.Equal(t, http.StatusNoContent, rec.Code)
	assert.True(t, sessionCookie(t, rec).Secure)
}

// A write made from the console is audited by the door and the login: the
// token a cookie becomes is named by the session's user.
func TestAWriteFromTheConsoleIsAuditedByTheLogin(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))
	token := sessionCookie(t, rec).Value
	created := get(t, h, carrying(from(t, http.MethodPost, "/api/admin/bundles", `{"slug":"ops"}`), token))
	require.Equal(t, http.StatusCreated, created.status, created.raw)

	// The rows through the admin door alone: a sign-in's own name the user.
	rows, err := svc.RecentAudit(t.Context(), 10)
	require.NoError(t, err)
	var actors []string
	for _, row := range rows {
		if strings.HasPrefix(row.Actor, "admin:") {
			actors = append(actors, row.Actor)
		}
	}
	assert.Equal(t, []string{"admin:user:alice"}, actors, "the door, then the token's name: the login of its user")
}

func TestLoginRefused(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)

	tests := []struct {
		name   string
		body   string
		status int
		detail string
	}{
		{"a wrong password", aliceBad, http.StatusUnauthorized, "the login or the password is wrong"},
		{"an unknown login: the same answer", `{"login":"nobody","password":"a password long enough"}`, http.StatusUnauthorized, "the login or the password is wrong"},
		{"a body that is not JSON", "login=alice", http.StatusUnprocessableEntity, "invalid body"},
		{"an empty body", ``, http.StatusUnprocessableEntity, "invalid body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := get(t, h, from(t, http.MethodPost, "/api/admin/login", tt.body))
			assert.Equal(t, tt.status, r.status, r.raw)
			assert.Equal(t, tt.detail, r.obj()["detail"], r.raw)
		})
	}

	// Good credentials from another site, from a sandbox, from no site at all — a script — are
	// refused, and nothing is read: no cookie is set.
	origins := [][]string{
		{headerSecFetchSite, "cross-site"},
		{headerSecFetchSite, "same-site"},
		{headerSecFetchSite, "", headerOrigin, "https://evil.example"},
		{headerSecFetchSite, "", headerOrigin, "null"},
		{headerSecFetchSite, ""},
		// The fetch header and the Origin come together: a site that is named and is not the console's is refused
		// whatever the Origin beside it says — the console's own host included, over the other scheme.
		{headerSecFetchSite, "same-site", headerOrigin, "http://127.0.0.1:8116", "X-Forwarded-Proto", "https"},
		{headerSecFetchSite, "cross-site", headerOrigin, "http://127.0.0.1:8116"},
		// Without the fetch header the Origin's scheme is the request's: https is not a plain request's.
		{headerSecFetchSite, "", headerOrigin, "https://127.0.0.1:8116"},
	}
	for _, headers := range origins {
		req := from(t, http.MethodPost, "/api/admin/login", aliceGood, headers...)
		rec := write(h, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%v", req.Header)
		assert.JSONEq(t, `{"detail":"the login is accepted from the console's own origin only"}`, rec.Body.String())
		assert.Empty(t, rec.Header().Values("Set-Cookie"))
	}
	// The three routes alike: a session's cookie from another site is 403.
	req := from(t, http.MethodGet, "/api/admin/me", "", headerSecFetchSite, "cross-site")
	assert.Equal(t, http.StatusForbidden, write(h, carrying(req, "anything")).Code)

	// Good credentials from a peer outside are 404, and no session is made.
	outside := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(aliceGood))
	outside.Header.Set(headerSecFetchSite, "same-origin") // httptest's peer: 192.0.2.1, not loopback
	rec := write(h, outside)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, rec.Header().Values("Set-Cookie"))

	// Neither refusal counts: the good credentials still open from the console.
	rec = write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestLoginRoutesAnswerLoopbackAlone(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	add(t, svc, userAlice)
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))
	require.Equal(t, http.StatusNoContent, rec.Code)
	token := sessionCookie(t, rec).Value

	// From outside: 404 for the three, with a session, with a bearer, with
	// nothing. The bearer routes answer as they did.
	outside := func(method, path, credential string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, http.NoBody)
		req.Header.Set(headerSecFetchSite, "same-origin")
		switch credential {
		case credentialSession:
			carrying(req, token)
		case credentialBearer:
			req.Header.Set("Authorization", "Bearer "+jwt)
		}
		return write(h, req)
	}
	for _, path := range []string{"/api/admin/login", "/api/admin/logout"} {
		for _, credential := range []string{"", credentialSession, credentialBearer} {
			assert.Equal(t, http.StatusNotFound, outside(http.MethodPost, path, credential).Code, "%s %s", credential, path)
		}
	}
	for _, credential := range []string{"", credentialSession, credentialBearer} {
		assert.Equal(t, http.StatusNotFound, outside(http.MethodGet, "/api/admin/me", credential).Code, credential)
	}
	assert.Equal(t, http.StatusUnauthorized, outside(http.MethodGet, "/api/admin/bundles", "").Code)
	assert.Equal(t, http.StatusOK, outside(http.MethodGet, "/api/admin/bundles", credentialBearer).Code)

	// From loopback under another host: the same 404, and nothing of the login
	// runs — four wrong passwords under that name spend none of the failures.
	for _, host := range []string{"console.example.test:8116", "192.0.2.1:8116"} {
		for range 4 {
			req := from(t, http.MethodPost, "/api/admin/login", aliceBad)
			req.Host = host
			assert.Equal(t, http.StatusNotFound, write(h, req).Code, host)
		}
	}
	assert.Equal(t, http.StatusNoContent, write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood)).Code, "the good login is not throttled")

	// Every other method too: from outside each method reads as an unknown path — the status, the
	// headers, the body — and from loopback a wrong one keeps the mux's 405 with Allow.
	assert.Equal(t, prefix+"/login", bearer.RouteLogin.Pattern)
	assert.Equal(t, prefix+"/logout", bearer.RouteLogout.Pattern)
	assert.Equal(t, prefix+"/me", bearer.RouteMe.Pattern)
	for _, route := range []bearer.LoopbackRoute{bearer.RouteLogin, bearer.RouteLogout, bearer.RouteMe} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
			if method == route.Method || (route.Method == http.MethodGet && method == http.MethodHead) {
				continue
			}
			unknown := write(h, httptest.NewRequest(method, "/api/admin/no-such-route", http.NoBody))
			require.Equal(t, http.StatusNotFound, unknown.Code, method)
			got := write(h, httptest.NewRequest(method, route.Pattern, http.NoBody)) // the peer: 192.0.2.1
			assert.Equal(t, unknown.Code, got.Code, "%s %s", method, route.Pattern)
			assert.Equal(t, unknown.Header(), got.Header(), "%s %s", method, route.Pattern)
			assert.Equal(t, unknown.Body.String(), got.Body.String(), "%s %s", method, route.Pattern)
			refused := write(h, from(t, method, route.Pattern, ""))
			assert.Equal(t, http.StatusMethodNotAllowed, refused.Code, "%s %s", method, route.Pattern)
			// The mux's own Allow: a GET pattern is one a HEAD is allowed too.
			want := route.Method
			if route.Method == http.MethodGet {
				want = "GET, HEAD"
			}
			assert.Equal(t, want, refused.Header().Get("Allow"), "%s %s", method, route.Pattern)
		}
	}

	// A session from outside is admitted nowhere, even on a bearer route.
	req := httptest.NewRequest(http.MethodGet, "/api/admin/bundles", http.NoBody)
	req.Header.Set(headerSecFetchSite, "same-origin") // the site named: the peer is what refuses
	carrying(req, token)
	assert.Equal(t, http.StatusUnauthorized, write(h, req).Code)

	// A bearer on the three: exempt from the origin check; /me is for a
	// session alone, /logout clears what there is and asks nothing.
	req = from(t, http.MethodGet, "/api/admin/me", "", "Authorization", "Bearer "+jwt, headerSecFetchSite, "cross-site")
	assert.Equal(t, http.StatusUnauthorized, write(h, req).Code)
	rec = write(h, from(t, http.MethodPost, "/api/admin/logout", "", "Authorization", "Bearer "+jwt))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Negative(t, sessionCookie(t, rec).MaxAge)
}

// The fifth failed login inside the minute is refused for the rest of it — before its password is
// looked at, so the right password is refused too. The login's key refuses it from every peer; the
// peer's key is what refuses another login that never failed. Every refusal answers the same.
func TestLoginIsThrottled(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)
	for i := 1; i <= 4; i++ {
		r := get(t, h, from(t, http.MethodPost, "/api/admin/login", aliceBad))
		assert.Equal(t, http.StatusUnauthorized, r.status, "failure %d", i)
	}
	bodies := []string{aliceGood, `{"login":"nobody","password":"wrong password"}`, aliceGood, aliceGood, aliceGood}
	for i, body := range bodies {
		req := from(t, http.MethodPost, "/api/admin/login", body)
		rec := write(h, req)
		assert.Equal(t, http.StatusTooManyRequests, rec.Code, "refusal %d: %s", i+1, body)
		assert.Equal(t, "60", rec.Header().Get("Retry-After"))
		assert.JSONEq(t, `{"detail":"too many failed logins; try again in a minute"}`, rec.Body.String())
		assert.Empty(t, rec.Header().Values("Set-Cookie"))
	}
}

// With no user nobody signs in: any two words answer the one 401, the
// failures count as any other's, and no route makes a user — the first comes
// from `capsa user add` alone. Made, the console opens on it.
func TestTheConsoleWithNoUser(t *testing.T) {
	svc, h, _ := adminAPI(t)
	users, err := svc.Console().ListUsers(t.Context())
	require.NoError(t, err)
	require.Empty(t, users)

	const nobody = `{"login":"nobody","password":"a password long enough"}`
	for i := 1; i <= 4; i++ {
		r := get(t, h, from(t, http.MethodPost, "/api/admin/login", nobody))
		assert.Equal(t, http.StatusUnauthorized, r.status, "attempt %d", i)
		assert.Equal(t, "the login or the password is wrong", r.obj()["detail"])
	}
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", nobody))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code, "the failures count while nobody exists")
	assert.Empty(t, rec.Header().Values("Set-Cookie"))

	// The routes of the users make none without a credential, and nothing of the admin API is open: the first
	// user comes from `capsa user add`, or from a bearer an operator made from the command line.
	assert.Equal(t, http.StatusUnauthorized, write(h, from(t, http.MethodPost, "/api/admin/users", `{"login":"alice","password":"a password long enough"}`)).Code)
	assert.Equal(t, http.StatusUnauthorized, write(h, from(t, http.MethodPut, "/api/admin/users/alice/password", `{"password":"a password long enough"}`)).Code)
	for _, path := range []string{"/api/admin/me", "/api/admin/bundles", "/api/admin/status", "/api/admin/tokens"} {
		assert.Equal(t, http.StatusUnauthorized, get(t, h, from(t, http.MethodGet, path, "")).status, path)
	}
	users, err = svc.Console().ListUsers(t.Context())
	require.NoError(t, err)
	require.Empty(t, users, "nothing was made")

	// The first user, as the command line makes it: the console opens on it —
	// from another peer, for this one spent its failures above.
	add(t, svc, userAlice)
	req := from(t, http.MethodPost, "/api/admin/login", aliceGood)
	req.RemoteAddr = "127.0.0.2:4000"
	rec = write(h, req)
	require.Equal(t, http.StatusNoContent, rec.Code)
	token := sessionCookie(t, rec).Value
	me := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), token))
	require.Equal(t, http.StatusOK, me.status)
	assert.Equal(t, map[string]any{fieldLogin: userAlice, fieldRole: roleAdmin, "plugins": []any{"tasks"}}, me.obj())
}

// A page of another site cannot spend a session: with the cookie, a write on the admin API from
// `cross-site`, from a sibling on the same site, with a foreign `Origin`, or with no site named at
// all is 403 before the route: nothing is minted and the session is untouched. SameSite=Strict is
// the browser's half of this, and the gate is capsa's.
func TestASessionIsNotSpentByAnotherSite(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)
	token := sessionCookie(t, write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))).Value
	tokens := func() int {
		r := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/tokens", ""), token))
		require.Equal(t, http.StatusOK, r.status, r.raw)
		return len(r.obj()["tokens"].([]any))
	}
	before := tokens()

	sites := [][]string{
		{headerSecFetchSite, "cross-site"},
		{headerSecFetchSite, "same-site"},
		{headerSecFetchSite, "", headerOrigin, "https://evil.example"},
		{headerSecFetchSite, ""},
		// The fetch header and the Origin come together: a site that is named and is not the console's is refused
		// whatever the Origin beside it says — the console's own host included, over the other scheme.
		{headerSecFetchSite, "same-site", headerOrigin, "http://127.0.0.1:8116", "X-Forwarded-Proto", "https"},
		{headerSecFetchSite, "cross-site", headerOrigin, "http://127.0.0.1:8116"},
		// Without the fetch header the Origin's scheme is the request's: https is not a plain request's.
		{headerSecFetchSite, "", headerOrigin, "https://127.0.0.1:8116"},
	}
	for _, headers := range sites {
		for _, w := range []struct{ path, body string }{
			{"/api/admin/tokens", `{"name":"minted"}`},
			{"/api/admin/logout", ""},
		} {
			rec := write(h, carrying(from(t, http.MethodPost, w.path, w.body, headers...), token))
			assert.Equal(t, http.StatusForbidden, rec.Code, "%v %s", headers, w.path)
			assert.Empty(t, rec.Header().Values("Set-Cookie"), "the session is untouched")
		}
	}
	assert.Equal(t, before, tokens(), "nothing was minted")
	me := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), token))
	require.Equal(t, http.StatusOK, me.status, "the session still opens the admin API")
	assert.Equal(t, map[string]any{fieldLogin: userAlice, fieldRole: roleAdmin, "plugins": []any{"tasks"}}, me.obj())
}

// deadStore is the store of a database whose pool is closed: every question
// of it fails at once, and nothing reopens.
func deadStore(t *testing.T) store.Store {
	t.Helper()
	st, db, _ := teststore.StoreOnDB(t)
	require.NoError(t, db.Close())
	return st
}

// secretStore is a store that records every string its user and session
// questions carry — a login's name, a session's hash, a user's id — and
// whose one read or one delete fails when armed: the gate's read goes
// through, the handler's question after it fails. What reaches the store is
// the statement's arguments.
type secretStore struct {
	store.Store

	mu         sync.Mutex
	saw        []string
	failUser   atomic.Bool
	failLogout atomic.Bool
}

func (r *secretStore) note(vs ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saw = append(r.saw, vs...)
}

func (r *secretStore) strings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.saw...)
}

func (r *secretStore) CreateUser(ctx context.Context, login, passwordHash string, audit *store.AuditRow) (*store.User, error) {
	r.note(login, passwordHash)
	return r.Store.CreateUser(ctx, login, passwordHash, audit)
}

func (r *secretStore) GetUser(ctx context.Context, id string) (*store.User, error) {
	r.note(id)
	if r.failUser.Load() {
		return nil, errors.New("refused: the user")
	}
	return r.Store.GetUser(ctx, id)
}

func (r *secretStore) GetUserByLogin(ctx context.Context, login string) (*store.User, error) {
	r.note(login)
	return r.Store.GetUserByLogin(ctx, login)
}

func (r *secretStore) CreateSession(ctx context.Context, userID, hash string, ttl time.Duration, audit *store.AuditRow) (*store.Session, error) {
	r.note(userID, hash)
	return r.Store.CreateSession(ctx, userID, hash, ttl, audit)
}

func (r *secretStore) GetSession(ctx context.Context, hash string) (*store.Session, error) {
	r.note(hash)
	return r.Store.GetSession(ctx, hash)
}

func (r *secretStore) DeleteSession(ctx context.Context, hash string, audit *store.AuditRow) error {
	r.note(hash)
	if r.failLogout.Load() {
		return errors.New("refused: the session")
	}
	return r.Store.DeleteSession(ctx, hash, audit)
}

// No answer and no log line of the login's routes carries a password or a session's token — on the
// paths that say an error: a store that fails under the login and under the gate, a logout whose
// delete fails, a /me whose read of the user fails, and a body that is not JSON, cut inside the
// password. No password and no token's plaintext reaches the store either: the store's questions
// carry the login's name and the hashes alone.
func TestAFailingStoreCarriesNoSecretToTheLogOrTheAnswer(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	h := NewHandler(service.New(deadStore(t), nil, slog.New(slog.DiscardHandler), service.Config{}))
	mux := http.NewServeMux()
	h.Register(mux)

	const token = "a-session-token-nobody-issued-000000"
	sum := sha256.Sum256([]byte(token))
	secrets := make([]string, 0, 5)
	secrets = append(secrets, alicePassword, token, hex.EncodeToString(sum[:]))
	var answers []string
	ask := func(req *http.Request, status int, name string) {
		rec := write(mux, req)
		require.Equal(t, status, rec.Code, "%s: %s", name, rec.Body.String())
		answers = append(answers, rec.Body.String())
	}
	ask(from(t, http.MethodPost, "/api/admin/login", aliceGood), http.StatusInternalServerError, "the login")
	ask(from(t, http.MethodPost, "/api/admin/login", aliceBad), http.StatusInternalServerError, "the login")
	ask(carrying(from(t, http.MethodPost, "/api/admin/logout", ""), token), http.StatusServiceUnavailable, "the logout")
	ask(carrying(from(t, http.MethodGet, "/api/admin/me", ""), token), http.StatusServiceUnavailable, "/me")
	ask(carrying(from(t, http.MethodGet, "/api/admin/bundles", ""), token), http.StatusServiceUnavailable, "the gate")
	ask(from(t, http.MethodPost, "/api/admin/login", `{"login":"alice","password":"a password long`), http.StatusUnprocessableEntity, "a body cut inside the password")

	assert.Contains(t, logs.String(), "capsa: session store unavailable", "the capture holds the lines")

	// The two lines of the handlers — a logout whose delete fails, a /me
	// whose read of the user fails — need a store that fails after the gate's
	// read: a store of the test's own whose one question fails when armed.
	watched := &secretStore{Store: teststore.Store(t)}
	live := service.New(watched, nil, slog.New(slog.DiscardHandler), service.Config{})
	_, err := live.Console().AddUser(t.Context(), "cli", userAlice, alicePassword)
	require.NoError(t, err)
	issued, _, err := live.Console().Login(t.Context(), userAlice, alicePassword, "127.0.0.1")
	require.NoError(t, err)
	secrets = append(secrets, issued)
	sum = sha256.Sum256([]byte(issued))
	secrets = append(secrets, hex.EncodeToString(sum[:]))
	h = NewHandler(live)
	mux = http.NewServeMux()
	h.Register(mux)

	watched.failLogout.Store(true)
	rec := write(mux, carrying(from(t, http.MethodPost, "/api/admin/logout", ""), issued))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Header().Values("Set-Cookie"), "the cookie stays: the session may live on")
	answers = append(answers, rec.Body.String())

	watched.failUser.Store(true)
	rec = write(mux, carrying(from(t, http.MethodGet, "/api/admin/me", ""), issued))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	answers = append(answers, rec.Body.String())

	watched.failLogout.Store(false)
	watched.failUser.Store(false)
	for _, line := range []string{"capsa: ending a session", "capsa: reading a session"} {
		assert.Contains(t, logs.String(), line, "the capture holds the lines")
	}
	// The store never heard a password or a token's plaintext: its questions
	// carry the login's name and the hashes alone.
	saw := watched.strings()
	assert.NotEmpty(t, saw, "the capture holds the store's questions")
	for _, plain := range []string{alicePassword, token, issued} {
		assert.NotContains(t, saw, plain, "a secret reached the store")
		for _, line := range logs.String() {
			assert.NotContains(t, string(line), plain)
		}
	}
	for _, secret := range secrets {
		assert.NotContains(t, logs.String(), secret)
		for _, answer := range answers {
			assert.NotContains(t, answer, secret)
		}
	}
}

// signIn opens a session for a user from a peer of their own, and answers the cookie's token.
func signIn(t *testing.T, h http.Handler, login, peer string) string {
	t.Helper()
	req := from(t, http.MethodPost, "/api/admin/login", `{"login":"`+login+`","password":"a password long enough"}`)
	req.RemoteAddr = peer
	rec := write(h, req)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	return sessionCookie(t, rec).Value
}

// bodyOfAHowTo is a concept's whole file as the admin API stores it.
const bodyOfAHowTo = `{"content":"---\ntype: How-to\n---\nmade from the console\n"}`

// A console user of role user is a token with read and write over the bundles they are given: the session
// lists those alone, reads and writes there and answers a foreign bundle as an unknown one; every route of
// the whole installation, and a route of a bundle that is the admin's today, is 403. The grants are read
// at each request — one given and one taken are seen by the same session — and /me and /logout are open
// to the session as to an admin's.
func TestAUserSessionIsATokenOfTheirBundles(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	add(t, svc, userAlice)
	tok, err := svc.Tokens().Authenticate(t.Context(), jwt)
	require.NoError(t, err)
	for _, slug := range []string{slugOps, slugBeta} {
		r := get(t, h, from(t, http.MethodPost, "/api/admin/bundles", `{"slug":"`+slug+`"}`, "Authorization", "Bearer "+jwt))
		require.Equal(t, http.StatusCreated, r.status, r.raw)
		_, _, err := svc.PutConcept(t.Context(), tok, slug, "howto/x", "---\ntype: How-to\n---\n"+slug+"\n")
		require.NoError(t, err)
	}
	addAs(t, svc, "worker", []string{slugOps})

	const worker, peerWorker = "worker", "127.0.0.2:4000"
	cookie := signIn(t, h, worker, peerWorker)
	as := func(method, path, body string) resp {
		return get(t, h, carrying(from(t, method, path, body), cookie))
	}
	slugs := func() []string {
		r := as(http.MethodGet, "/api/admin/bundles", "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		list, _ := r.body.([]any)
		out := make([]string, 0, len(list))
		for _, one := range list {
			out = append(out, one.(map[string]any)["slug"].(string))
		}
		return out
	}

	// /me answers the login, the role and the bases with their levels; the bundles are the user's alone.
	me := as(http.MethodGet, "/api/admin/me", "")
	require.Equal(t, http.StatusOK, me.status, me.raw)
	assert.Equal(t, map[string]any{fieldLogin: worker, fieldRole: service.RoleUser,
		"bases": []any{map[string]any{"slug": slugOps, "level": service.LevelWrite}}, "plugins": []any{"tasks"}}, me.obj())
	assert.Equal(t, []string{slugOps}, slugs())

	// Reads and writes in the bundle they are given; another is as unknown, a read and a write alike.
	assert.Equal(t, http.StatusOK, as(http.MethodGet, "/api/admin/bundles/ops/concepts/howto/x", "").status)
	r := as(http.MethodPut, "/api/admin/bundles/ops/concepts/howto/y", bodyOfAHowTo)
	assert.Equal(t, http.StatusCreated, r.status, r.raw)
	for _, path := range []string{"/api/admin/bundles/beta/concepts", "/api/admin/bundles/beta/concepts/howto/x"} {
		assert.Equal(t, http.StatusNotFound, as(http.MethodGet, path, "").status, path)
	}
	assert.Equal(t, http.StatusNotFound, as(http.MethodPut, "/api/admin/bundles/beta/concepts/howto/y", bodyOfAHowTo).status)

	// The whole installation is closed to the session — but the token routes, which are the session's own: it
	// makes a token for itself, within its rights (TestTheTokensRowsOfTheMatrix). The console's own lines answer
	// the member's level (TestTheConsolesRoutesAnswerTheLevels).
	closed := []struct{ method, path, body string }{
		{http.MethodPost, "/api/admin/bundles", `{"slug":"new"}`},
		{http.MethodDelete, "/api/admin/bundles/ops", ""},
		{http.MethodGet, "/api/admin/status", ""},
		{http.MethodGet, "/api/admin/audit", ""},
	}
	for _, c := range closed {
		assert.Equal(t, http.StatusForbidden, as(c.method, c.path, c.body).status, "%s %s", c.method, c.path)
	}
	assert.Equal(t, http.StatusOK, as(http.MethodGet, "/api/admin/tokens", "").status)
	assert.Equal(t, http.StatusCreated, as(http.MethodPost, "/api/admin/tokens", `{"name":"minted"}`).status)

	// A bundle given is seen by the same session at its next request; one taken is not.
	require.NoError(t, svc.Console().SetUserBundles(t.Context(), "cli", worker, []string{slugOps, slugBeta}))
	assert.ElementsMatch(t, []string{slugOps, slugBeta}, slugs())
	assert.Equal(t, http.StatusOK, as(http.MethodGet, "/api/admin/bundles/beta/concepts/howto/x", "").status)
	require.NoError(t, svc.Console().SetUserBundles(t.Context(), "cli", worker, []string{slugBeta}))
	assert.Equal(t, []string{slugBeta}, slugs())
	assert.Equal(t, http.StatusNotFound, as(http.MethodGet, "/api/admin/bundles/ops/concepts", "").status, "the bundle taken reads as not found")

	// Logout is open to the session: 204, the cookie dropped, the session gone.
	rec := write(h, carrying(from(t, http.MethodPost, "/api/admin/logout", ""), cookie))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Negative(t, sessionCookie(t, rec).MaxAge, "dropped")
	assert.Equal(t, http.StatusUnauthorized, as(http.MethodGet, "/api/admin/me", "").status)

	// An admin's session gets what a bearer gets.
	admin := signIn(t, h, userAlice, "127.0.0.3:4000")
	for _, path := range []string{"/api/admin/bundles", "/api/admin/status", "/api/admin/tokens", "/api/admin/bundles/ops/graph"} {
		assert.Equal(t, http.StatusOK, get(t, h, carrying(from(t, http.MethodGet, path, ""), admin)).status, path)
	}
	me = get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), admin))
	assert.Equal(t, map[string]any{fieldLogin: userAlice, fieldRole: roleAdmin, "plugins": []any{"tasks"}}, me.obj())
}

// A password changed from the command line ends the user's sessions: a cookie that was admitted is 401
// with the cookie cleared at its next request, and the console signs in again with the new password. A
// kept change — `--keep-sessions` — and a refused one end none. No route changes a password: the command
// line is the door, and the service is what it calls.
func TestAPasswordChangedEndsTheConsoleSession(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, userAlice)
	const peer = "127.0.0.2:4000"
	cookie := signIn(t, h, userAlice, peer)
	assert.Equal(t, http.StatusOK, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), cookie)).status)

	// Kept, and then refused: the session is admitted still.
	n, err := svc.Console().SetUserPassword(t.Context(), "cli:user", userAlice, "a password rotated once", true)
	require.NoError(t, err)
	require.Zero(t, n)
	_, err = svc.Console().SetUserPassword(t.Context(), "cli:user", userAlice, "short", false)
	require.ErrorIs(t, err, service.ErrBadPassword)
	assert.Equal(t, http.StatusOK, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), cookie)).status)

	// The default: the same cookie is 401 with the cookie cleared, on the console's route and on the API's.
	n, err = svc.Console().SetUserPassword(t.Context(), "cli:user", userAlice, alicePassword, false)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	rec := write(h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), cookie))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Negative(t, sessionCookie(t, rec).MaxAge, "dropped")
	assert.Equal(t, http.StatusUnauthorized, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/bundles", ""), cookie)).status)

	// The console signs in again, with the new password.
	cookie = signIn(t, h, userAlice, peer)
	assert.Equal(t, http.StatusOK, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/bundles", ""), cookie)).status)
}

// A user whose last bundle is deleted — the cascade takes the grant — is closed out: the next request of
// a live session of theirs is answered as a disabled user's is, and the login is refused with the cause.
// The password was right, so the throttle counts nothing: the refusals repeat, and another login from
// the same peer still opens.
func TestAUserWithNoBundleIsClosedOut(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	add(t, svc, userAlice)
	r := get(t, h, from(t, http.MethodPost, "/api/admin/bundles", `{"slug":"ops"}`, "Authorization", "Bearer "+jwt))
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	_, err := svc.Console().AddUserAs(t.Context(), "cli", "worker", alicePassword, service.RoleUser, []string{slugOps})
	require.NoError(t, err)

	const peer = "127.0.0.2:4000"
	cookie := signIn(t, h, "worker", peer)
	assert.Equal(t, http.StatusOK, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/bundles", ""), cookie)).status)

	// The bundle goes, and the grant with it: the live session is closed at its next request.
	r = get(t, h, from(t, http.MethodDelete, "/api/admin/bundles/ops", "", "Authorization", "Bearer "+jwt))
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rec := write(h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), cookie))
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "a live session of theirs is closed")
	assert.Negative(t, sessionCookie(t, rec).MaxAge, "dropped")
	assert.Equal(t, http.StatusUnauthorized, get(t, h, carrying(from(t, http.MethodGet, "/api/admin/bundles", ""), cookie)).status)

	for i := 1; i <= 5; i++ {
		req := from(t, http.MethodPost, "/api/admin/login", `{"login":"worker","password":"a password long enough"}`)
		req.RemoteAddr = peer
		r := get(t, h, req)
		assert.Equal(t, http.StatusForbidden, r.status, "refusal %d", i)
		assert.Contains(t, r.obj()["detail"], "at least one bundle", r.raw)
	}
	req := from(t, http.MethodPost, "/api/admin/login", aliceGood)
	req.RemoteAddr = peer
	assert.Equal(t, http.StatusNoContent, write(h, req).Code, "the refusals counted nothing")
}

// Behind a proxy named in CAPSA_TRUSTED_PROXIES the throttle counts a browser by the address the proxy's
// X-Forwarded-For names: two browsers behind one proxy are throttled apart. A header that is absent, that is
// malformed or that names trusted addresses alone leaves them one caller — the proxy, as they are when no proxy
// is named.
func TestTheThrottleBehindATrustedProxy(t *testing.T) {
	svc, _, _ := adminAPI(t)
	trusted, err := httpx.ParseTrustedProxies("127.0.0.1")
	require.NoError(t, err)
	behind, plain := http.NewServeMux(), http.NewServeMux()
	NewHandler(svc).Trusting(trusted).Register(behind)
	NewHandler(svc).Register(plain)
	for _, login := range []string{"ann", "ben", "cy", "dan", "eve", "fox"} {
		add(t, svc, login)
	}

	// signIn is a login sent to h from the proxy with the header forwarded; "" sends none.
	signIn := func(h http.Handler, forwarded, login, password string) int {
		req := from(t, http.MethodPost, "/api/admin/login", `{"login":"`+login+`","password":"`+password+`"}`)
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		return write(h, req).Code
	}
	const browserA, browserB = "203.0.113.1", "203.0.113.2"

	// Two browsers behind the trusted proxy are throttled apart.
	for i := 1; i <= 4; i++ {
		require.Equal(t, http.StatusUnauthorized, signIn(behind, browserA, "ann", "wrong password"), "failure %d", i)
	}
	assert.Equal(t, http.StatusTooManyRequests, signIn(behind, browserA, "ben", alicePassword), "the browser that failed is held")
	assert.Equal(t, http.StatusNoContent, signIn(behind, browserB, "ben", alicePassword), "the other browser signs in")

	// A header that names nobody outside the list leaves the proxy as the key: the browsers behind it are one caller.
	for i := 1; i <= 4; i++ {
		require.Equal(t, http.StatusUnauthorized, signIn(behind, "", "cy", "wrong password"), "failure %d", i)
	}
	for _, tc := range []struct{ name, forwarded string }{
		{"absent", ""},
		{"malformed", "unknown"},
		{"trusted addresses alone", "127.0.0.1"},
		{"malformed past a trusted address", "203.0.113.1, unknown, 127.0.0.1"},
	} {
		assert.Equal(t, http.StatusTooManyRequests, signIn(behind, tc.forwarded, "dan", alicePassword), tc.name)
	}
	assert.Equal(t, http.StatusNoContent, signIn(behind, browserB, "dan", alicePassword), "a named browser is not the proxy")

	// With no proxy named, the header is never read: every browser behind a proxy is that proxy. Another proxy,
	// whose own key is not spent.
	fromOther := func(forwarded, login, password string) int {
		req := from(t, http.MethodPost, "/api/admin/login", `{"login":"`+login+`","password":"`+password+`"}`)
		req.RemoteAddr, req.Host = "127.0.0.3:4000", "127.0.0.3:8116"
		req.Header.Set("X-Forwarded-For", forwarded)
		return write(plain, req).Code
	}
	for i := 1; i <= 4; i++ {
		require.Equal(t, http.StatusUnauthorized, fromOther(browserA, "eve", "wrong password"), "failure %d", i)
	}
	assert.Equal(t, http.StatusTooManyRequests, fromOther(browserB, "fox", alicePassword))
}
