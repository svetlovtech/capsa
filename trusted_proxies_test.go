package capsa

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// A proxy named in CAPSA_TRUSTED_PROXIES moves the login's throttle's key alone, through the server's own wiring:
// two browsers behind the proxy are throttled apart, a peer outside the list is throttled by its peer whatever
// header it sends, and no other route reads the header — not /mcp, not the gate of the loopback-only routes.
func TestATrustedProxyMovesTheThrottleAlone(t *testing.T) {
	st := teststore.Store(t)
	trusted, err := bearer.ParseTrustedProxies("127.0.0.1, 192.0.2.1")
	require.NoError(t, err)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsModel: providerFake, TrustedProxies: trusted}, embedtest.NewFake(store.VectorDim))
	require.NoError(t, srv.Start(t.Context(), st, quietLogger()))
	const password = "a password long enough"
	for _, login := range []string{"alice", "bob", "carol", "dave"} {
		_, err := srv.svc.Console().AddUser(t.Context(), "cli", login, password)
		require.NoError(t, err)
	}

	// signIn is a login from peer — the proxy's, a browser's own behind it — whose header names forwarded.
	signIn := func(peer, forwarded, login, password string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/admin/login",
			strings.NewReader(fmt.Sprintf(`{"login":%q,"password":%q}`, login, password)))
		req.RemoteAddr, req.Host = peer, "127.0.0.1:8116"
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("X-Forwarded-For", forwarded)
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	const proxy, other = "127.0.0.1:4000", "127.0.0.2:4000"

	// Two browsers behind the proxy: the one that failed is held, and the other signs in.
	for i := 1; i <= 4; i++ {
		assert.Equal(t, http.StatusUnauthorized, signIn(proxy, "203.0.113.1", "alice", "wrong password").Code, "failure %d", i)
	}
	held := signIn(proxy, "203.0.113.1", "bob", password)
	assert.Equal(t, http.StatusTooManyRequests, held.Code, "the browser that failed is held, on a login that never failed")
	assert.Equal(t, "60", held.Header().Get("Retry-After"))
	assert.Empty(t, held.Header().Values("Set-Cookie"))
	signedIn := signIn(proxy, "203.0.113.2", "bob", password)
	require.Equal(t, http.StatusNoContent, signedIn.Code, signedIn.Body.String())
	assert.Len(t, signedIn.Result().Cookies(), 1)

	// A peer outside the list is throttled by its peer, whatever header it sends.
	for i, forwarded := range []string{"203.0.113.11", "203.0.113.12", "203.0.113.13", "203.0.113.14"} {
		assert.Equal(t, http.StatusUnauthorized, signIn(other, forwarded, "carol", "wrong password").Code, "failure %d", i+1)
	}
	assert.Equal(t, http.StatusTooManyRequests, signIn(other, "203.0.113.99", "bob", password).Code,
		"four failures of a peer outside the list are one caller's")

	// /mcp reads no header of the kind: the same answer with the header and without, to a token and to nobody.
	reader, _, err := srv.svc.Tokens().CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	ask := func(path, token, forwarded string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
		req.RemoteAddr, req.Host = proxy, "127.0.0.1:8116"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("X-Forwarded-For", forwarded)
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	bare, saying := ask("/mcp", reader, ""), ask("/mcp", reader, "127.0.0.1")
	require.Equal(t, http.StatusOK, bare.Code, bare.Body.String())
	assert.Equal(t, bare.Body.String(), saying.Body.String(), "the header changes nothing on /mcp")
	// No token: 401, the header or not.
	assert.Equal(t, http.StatusUnauthorized, ask("/mcp", "", "127.0.0.1").Code)

	// The rest reads the TCP peer. A trusted proxy from outside names loopback in its header: every loopback-only
	// route is still an unknown path to it.
	for _, tc := range []struct{ method, path string }{{http.MethodGet, "/admin/"}, {http.MethodGet, "/metrics"}, {http.MethodPost, "/api/admin/login"}} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
		req.RemoteAddr, req.Host = "192.0.2.1:1234", "127.0.0.1:8116"
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		srv.Handler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code, "a trusted proxy from outside: %s %s", tc.method, tc.path)
	}
	// A trusted proxy on the loopback names a browser from outside: it is still loopback to the gate, and the
	// login is reached — the browser it names is one that never failed, so its answer is the password's.
	for _, path := range []string{"/admin/", "/metrics"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		req.RemoteAddr, req.Host = proxy, "127.0.0.1:8116"
		req.Header.Set("X-Forwarded-For", "203.0.113.5")
		srv.Handler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, "the proxy on the loopback: %s", path)
	}
	assert.Equal(t, http.StatusNoContent, signIn(proxy, "203.0.113.5", "dave", password).Code,
		"the login is reached through the proxy, for a browser that never failed")
}
