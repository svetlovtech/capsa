package bearer

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The list: addresses and ranges apart by commas, an address in IPv6's dress as the IPv4 it carries, and the
// entries that are refused by name.
func TestParseTrustedProxies(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"unset", "", ""},
		{"spaces alone", " , ", ""},
		{"one address", "127.0.0.1", "127.0.0.1"},
		{"spaces around an entry", " 10.0.0.1 , 2001:db8::1 ", "10.0.0.1,2001:db8::1"},
		{"a range is masked, and in the order named", "10.0.0.0/8, 192.0.2.1, 2001:db8::/48", "10.0.0.0/8,192.0.2.1,2001:db8::/48"},
		{"an address in IPv6's dress", "::ffff:127.0.0.1", "127.0.0.1"},
		{"a range in IPv6's dress", "::ffff:10.0.0.0/104", "10.0.0.0/8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTrustedProxies(tc.raw)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.String())
		})
	}
	for _, entry := range []string{"localhost", "proxy.example.test", "10.0.0.0/33", "2001:db8::/129", "fe80::1%eth0",
		"::ffff:10.0.0.0/80", "127.0.0.1:8116", "http://127.0.0.1", "10.0.0.1 10.0.0.2"} {
		got, err := ParseTrustedProxies("127.0.0.1, " + entry)
		require.Error(t, err, entry)
		assert.Equal(t, `CAPSA_TRUSTED_PROXIES: "`+entry+`" is neither an IP address nor a CIDR range`, err.Error(), entry)
		assert.Empty(t, got.String(), "a refused list is nobody's")
	}
}

// The list holds an address by a range, as the address itself, and through IPv6's dress; the zero value trusts
// nobody.
func TestTrustedProxiesTrusted(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.1, 10.0.0.0/8, 2001:db8::/48")
	require.NoError(t, err)
	for _, addr := range []string{"127.0.0.1", "10.1.2.3", "2001:db8::1", "::ffff:127.0.0.1", "::ffff:10.1.2.3"} {
		assert.True(t, trusted.Trusted(addr), addr)
	}
	for _, addr := range []string{"127.0.0.2", "192.0.2.1", "2001:db9::1", "fe80::1%eth0", "", "localhost", "@"} {
		assert.False(t, trusted.Trusted(addr), addr)
		assert.False(t, (TrustedProxies{}).Trusted(addr), "the zero value trusts nobody: %s", addr)
	}
}

// A request from peer with the X-Forwarded-For lines given, as the tests of ClientAddr send it.
func forwarded(peer string, lines ...string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/admin/login", http.NoBody)
	req.RemoteAddr = peer
	for _, line := range lines {
		req.Header.Add(forwardedFor, line)
	}
	return req
}

// The client's address: the peer — its host, as Peer names it —, and for a peer in the list what X-Forwarded-For
// names: read from the right, past the trusted addresses, to the first outside the list.
func TestClientAddr(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.1, 10.0.0.0/8")
	require.NoError(t, err)
	const proxy, other = "127.0.0.1:4000", "192.0.2.9:4000"
	for _, tc := range []struct {
		name  string
		peer  string
		lines []string
		want  string
	}{
		{name: "a peer outside the list: its header is never read", peer: other, lines: []string{"203.0.113.5"}, want: "192.0.2.9"},
		{name: "a trusted peer with no header", peer: proxy, want: "127.0.0.1"},
		{name: "one address", peer: proxy, lines: []string{"203.0.113.5"}, want: "203.0.113.5"},
		{name: "the spaces around an entry are ignored", peer: proxy, lines: []string{" 203.0.113.5 ,  10.1.2.3 "}, want: "203.0.113.5"},
		{name: "a chain: past the trusted addresses to the first outside the list", peer: proxy,
			lines: []string{"192.0.2.1, 203.0.113.5, 10.1.2.3, 127.0.0.1"}, want: "203.0.113.5"},
		{name: "nothing to the left of the client is read", peer: proxy, lines: []string{"nonsense,, 203.0.113.5"}, want: "203.0.113.5"},
		{name: "an address in IPv6's dress", peer: "[::ffff:127.0.0.1]:4000", lines: []string{"2001:db8::1"}, want: "2001:db8::1"},
		{name: "a peer in IPv6's dress with nothing valid: its host as named", peer: "[::ffff:127.0.0.1]:4000",
			lines: []string{"127.0.0.1"}, want: "::ffff:127.0.0.1"},
		{name: "trusted addresses alone: the peer", peer: proxy, lines: []string{"127.0.0.1"}, want: "127.0.0.1"},
		{name: "trusted addresses alone, in a chain: the peer", peer: proxy, lines: []string{"10.1.2.3, 127.0.0.1"}, want: "127.0.0.1"},
		{name: "an entry that is not an address: the peer", peer: proxy, lines: []string{"unknown"}, want: "127.0.0.1"},
		{name: "an entry that is not an address, past a trusted one: the peer", peer: proxy,
			lines: []string{"203.0.113.5, unknown, 127.0.0.1"}, want: "127.0.0.1"},
		{name: "an entry left empty: the peer", peer: proxy, lines: []string{"203.0.113.5,"}, want: "127.0.0.1"},
		{name: "an address with a port: the peer", peer: proxy, lines: []string{"203.0.113.5:8116"}, want: "127.0.0.1"},
		{name: "an empty header: the peer", peer: proxy, lines: []string{""}, want: "127.0.0.1"},
		{name: "a line of the proxy's own beside the browser's: one chain, from the right", peer: proxy,
			lines: []string{"192.0.2.1", "10.1.2.3, 203.0.113.5"}, want: "203.0.113.5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ClientAddr(forwarded(tc.peer, tc.lines...), trusted))
		})
	}
	// No list: the peer, whatever the header says.
	assert.Equal(t, "127.0.0.1", ClientAddr(forwarded(proxy, "203.0.113.5"), TrustedProxies{}))
}

// A trusted proxy's header moves the throttle's key alone, and the rest reads the TCP peer.
//
// A trusted proxy from outside whose header names loopback: ClientAddr says loopback, and the peer is not
// loopback to Loopback, nor to the gate of every loopback-only route, which answers as an unknown path.
func TestATrustedProxysHeaderMakesNoPeerLoopback(t *testing.T) {
	trusted, err := ParseTrustedProxies("192.0.2.1")
	require.NoError(t, err)
	const outside = "192.0.2.1:1234"

	saying := forwarded(outside, "127.0.0.1")
	saying.Host, saying.RemoteAddr = hostLoopback, outside
	assert.Equal(t, "127.0.0.1", ClientAddr(saying, trusted), "the throttle would count the caller by the header's address")
	assert.False(t, Loopback(saying), "the peer is the TCP peer")

	mux := http.NewServeMux()
	reached := 0
	spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
	for _, route := range LoopbackRoutes() {
		MountLoopbackOnly(mux, route, spy, nil)
	}
	for _, route := range LoopbackRoutes() {
		for _, method := range everyMethod {
			for _, path := range pathsOf(route) {
				bare := askAs(mux, method, path, outside, hostLoopback)
				require.Equal(t, http.StatusNotFound, bare.code, "%s %s", method, path)
				req := forwarded(outside, "127.0.0.1")
				req.Host = hostLoopback
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				assert.Equal(t, bare, answer{rec.Code, rec.Header().Clone(), rec.Body.String()}, "the header changes nothing: %s %s", method, path)
			}
		}
	}
	assert.Zero(t, reached, "no handler behind the gate ran")
}

// A trusted proxy on the loopback is still loopback to the gate: the console and the login answer through it,
// whatever address its header names.
func TestATrustedProxyOnLoopbackIsStillLoopback(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.1")
	require.NoError(t, err)
	const proxy = "127.0.0.1:4000"

	req := forwarded(proxy, "203.0.113.5")
	req.Host = hostLoopback
	assert.Equal(t, "203.0.113.5", ClientAddr(req, trusted), "the throttle counts the browser, not the proxy")
	assert.True(t, Loopback(req))
	assert.True(t, LoopbackHost(req))

	reached := 0
	h := LoopbackOnly(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ }))
	for _, path := range pathsOf(RouteConsoleTree) {
		req := forwarded(proxy, "203.0.113.5")
		req.Host = hostLoopback
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, path)
	}
	assert.Equal(t, len(pathsOf(RouteConsoleTree)), reached)
}
