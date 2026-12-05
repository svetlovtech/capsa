package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/service"
)

// The console's login over HTTP (P3e): the cookie, the origin check, the
// loopback rule and the throttle — the four pins.

const (
	alicePassword = "a password long enough"
	aliceGood     = `{"login":"alice","password":"a password long enough"}`
	aliceBad      = `{"login":"alice","password":"wrong password"}`
)

// from is a request to h from a loopback peer, as the browser sends it: the
// console's site named. The headers given replace the site. httptest's own
// peer is not loopback and its request names no site: both are refused.
func from(t *testing.T, method, path, body string, headers ...string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:4000"
	req.Header.Set("Sec-Fetch-Site", "same-origin")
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

// add makes a user through the service, as `capsa user add` does.
func add(t *testing.T, svc *service.Service, login string) {
	t.Helper()
	_, err := svc.AddUser(t.Context(), "cli", login, alicePassword)
	require.NoError(t, err)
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
	add(t, svc, "alice")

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
	assert.True(t, c.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite)
	assert.Equal(t, 43200, c.MaxAge, "twelve hours, absolute")
	assert.False(t, c.Secure, "nothing said the request came over TLS")
	assert.Len(t, token, 43, "32 random bytes, base64url without padding")
	assert.NotContains(t, token, "=")

	// /me answers the login; the admin API admits the cookie as an admin.
	me := get(t, h, carrying(from(t, http.MethodGet, "/api/admin/me", ""), token))
	require.Equal(t, http.StatusOK, me.status, me.raw)
	assert.Equal(t, map[string]any{"login": "alice"}, me.obj())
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

func TestLoginRefused(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, "alice")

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

	// The pin of the origin check: good credentials from another site, from
	// a sandbox, from no site at all — a script — are refused, and nothing
	// is read: no cookie is set.
	origins := [][]string{
		{"Sec-Fetch-Site", "cross-site"},
		{"Sec-Fetch-Site", "same-site"},
		{"Sec-Fetch-Site", "", "Origin", "https://evil.example"},
		{"Sec-Fetch-Site", "", "Origin", "null"},
		{"Sec-Fetch-Site", ""},
	}
	for _, headers := range origins {
		req := from(t, http.MethodPost, "/api/admin/login", aliceGood, headers...)
		rec := write(h, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%v", req.Header)
		assert.Equal(t, `{"detail":"the login is accepted from the console's own origin only"}`, strings.TrimSpace(rec.Body.String()))
		assert.Empty(t, rec.Header().Values("Set-Cookie"))
	}
	// The three routes alike: a session's cookie from another site is 403.
	req := from(t, http.MethodGet, "/api/admin/me", "", "Sec-Fetch-Site", "cross-site")
	assert.Equal(t, http.StatusForbidden, write(h, carrying(req, "anything")).Code)

	// The pin of the loopback rule: good credentials from a peer outside are
	// 404, and no session is made.
	outside := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(aliceGood))
	outside.Header.Set("Sec-Fetch-Site", "same-origin") // httptest's peer: 192.0.2.1, not loopback
	rec := write(h, outside)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, rec.Header().Values("Set-Cookie"))

	// Neither refusal counts: the good credentials still open from the console.
	rec = write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestLoginRoutesAnswerLoopbackAlone(t *testing.T) {
	svc, h, jwt := adminAPI(t)
	add(t, svc, "alice")
	rec := write(h, from(t, http.MethodPost, "/api/admin/login", aliceGood))
	require.Equal(t, http.StatusNoContent, rec.Code)
	token := sessionCookie(t, rec).Value

	// From outside: 404 for the three, with a session, with a bearer, with
	// nothing. The bearer routes answer as they did.
	outside := func(method, path, credential string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, http.NoBody)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		switch credential {
		case "session":
			carrying(req, token)
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+jwt)
		}
		return write(h, req)
	}
	for _, path := range []string{"/api/admin/login", "/api/admin/logout"} {
		for _, credential := range []string{"", "session", "bearer"} {
			assert.Equal(t, http.StatusNotFound, outside(http.MethodPost, path, credential).Code, "%s %s", credential, path)
		}
	}
	for _, credential := range []string{"", "session", "bearer"} {
		assert.Equal(t, http.StatusNotFound, outside(http.MethodGet, "/api/admin/me", credential).Code, credential)
	}
	assert.Equal(t, http.StatusUnauthorized, outside(http.MethodGet, "/api/admin/bundles", "").Code)
	assert.Equal(t, http.StatusOK, outside(http.MethodGet, "/api/admin/bundles", "bearer").Code)

	// A session from outside is admitted nowhere, even on a bearer route.
	req := httptest.NewRequest(http.MethodGet, "/api/admin/bundles", http.NoBody)
	req.Header.Set("Sec-Fetch-Site", "same-origin") // the site named: the peer is what refuses
	carrying(req, token)
	assert.Equal(t, http.StatusUnauthorized, write(h, req).Code)

	// A bearer on the three: exempt from the origin check; /me is for a
	// session alone, /logout clears what there is and asks nothing.
	req = from(t, http.MethodGet, "/api/admin/me", "", "Authorization", "Bearer "+jwt, "Sec-Fetch-Site", "cross-site")
	assert.Equal(t, http.StatusUnauthorized, write(h, req).Code)
	rec = write(h, from(t, http.MethodPost, "/api/admin/logout", "", "Authorization", "Bearer "+jwt))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Negative(t, sessionCookie(t, rec).MaxAge)
}

// The pin of the throttle: the fifth failed login inside the minute is
// refused for the rest of it — before its password is looked at, so the
// right password is refused too. The login's key refuses it from every
// peer; the peer's key is what refuses another login that never failed.
func TestLoginIsThrottled(t *testing.T) {
	svc, h, _ := adminAPI(t)
	add(t, svc, "alice")
	for i := 1; i <= 4; i++ {
		r := get(t, h, from(t, http.MethodPost, "/api/admin/login", aliceBad))
		assert.Equal(t, http.StatusUnauthorized, r.status, "failure %d", i)
	}
	for _, body := range []string{aliceGood, `{"login":"nobody","password":"wrong password"}`} {
		req := from(t, http.MethodPost, "/api/admin/login", body)
		rec := write(h, req)
		assert.Equal(t, http.StatusTooManyRequests, rec.Code, body)
		assert.Equal(t, "60", rec.Header().Get("Retry-After"))
		assert.Equal(t, `{"detail":"too many failed logins; try again in a minute"}`, strings.TrimSpace(rec.Body.String()))
		assert.Empty(t, rec.Header().Values("Set-Cookie"))
	}
}
