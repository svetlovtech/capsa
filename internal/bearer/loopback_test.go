package bearer

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// everyMethod is what a peer sends at a hidden route: the six of the contract, and HEAD, which a GET pattern takes as its own.
var everyMethod = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// answer is what a peer reads of a response: the status, the headers and the body, everything but the date, which the recorder does not write.
type answer struct {
	code   int
	header http.Header
	body   string
}

// ask sends method to h for path, from peer: the request names a loopback host, as one that reaches the console does.
func ask(h http.Handler, method, path, peer string) answer {
	return askAs(h, method, path, peer, hostLoopback)
}

// askAs is ask with the host the request names.
func askAs(h http.Handler, method, path, peer, host string) answer {
	req := httptest.NewRequest(method, path, http.NoBody)
	req.RemoteAddr, req.Host = peer, host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return answer{rec.Code, rec.Header().Clone(), rec.Body.String()}
}

const (
	// hostLoopback is the name a request of the tests gives when it is not the test's subject.
	hostLoopback = "127.0.0.1:4000"
	// hostOther is a site's own name: one that may resolve to loopback and is not loopback's.
	hostOther = "console.example.test:8116"
)

// loopbackHosts are the names the console is answered under from loopback: localhost in any case and a loopback
// address of either family, with a port or without.
var loopbackHosts = []string{
	"localhost:8116", "LOCALHOST:8116", "127.0.0.1:8116", "[::1]:8116", "127.0.0.2:8116", "localhost", "127.0.0.1",
}

// otherHosts are names that are not loopback's: a site's own, an address of another network, no Host at all, a name
// that only starts with localhost's, and a bracketed address with no port, which does not parse.
var otherHosts = []string{hostOther, "192.0.2.1:8116", "", "localhost.example.test", "[::1]", "localhost.:8116"}

// pathsOf is the paths a route covers: its pattern, and under a prefix one of its own, a file of the console. The
// root is `/` alone: another path is an unknown one, not the root's.
func pathsOf(route LoopbackRoute) []string {
	if route.Pattern != "/" && strings.HasSuffix(route.Pattern, "/") {
		return []string{route.Pattern, route.Pattern + "assets/app.js"}
	}
	return []string{route.Pattern}
}

// takes tells whether a route's pattern takes the method: its own, and HEAD for a GET one.
func takes(route LoopbackRoute, method string) bool {
	return method == route.Method || (route.Method == http.MethodGet && method == http.MethodHead)
}

// The gate before the method match: from a peer that is not loopback, every method on every loopback-only route
// answers what an unknown path answers, the status, the headers and the body, and nothing of the route's runs.
func TestLoopbackRoutesAnswerAsAnUnknownPathFromOutside(t *testing.T) {
	mux := http.NewServeMux()
	reached := 0
	spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
	for _, route := range LoopbackRoutes() {
		MountLoopbackOnly(mux, route, spy, nil)
	}
	const outside = "192.0.2.1:1234"
	for _, route := range LoopbackRoutes() {
		for _, method := range everyMethod {
			unknown := ask(mux, method, "/no-such-path", outside)
			require.Equal(t, http.StatusNotFound, unknown.code, method)
			for _, path := range pathsOf(route) {
				assert.Equal(t, unknown, ask(mux, method, path, outside), "%s %s", method, path)
			}
		}
	}
	assert.Zero(t, reached)
}

// From loopback nothing changes: the route's method reaches the handler (HEAD too, behind a GET one), and every
// other method keeps the mux's own 405, the Allow included, read from a mux that holds the route alone — under
// every name that is loopback's.
func TestLoopbackRoutesKeepTheMuxAnswersFromLoopback(t *testing.T) {
	const inside = "127.0.0.1:4000"
	for _, route := range LoopbackRoutes() {
		mux, alone := http.NewServeMux(), http.NewServeMux()
		reached := 0
		spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
		MountLoopbackOnly(mux, route, spy, nil)
		alone.Handle(route.Method+" "+route.Pattern, spy)
		for _, host := range loopbackHosts {
			for _, method := range everyMethod {
				for _, path := range pathsOf(route) {
					before := reached
					got := askAs(mux, method, path, inside, host)
					if takes(route, method) {
						assert.Equal(t, before+1, reached, "%s %s Host=%s", method, path, host)
						continue
					}
					assert.Equal(t, before, reached, "%s %s Host=%s reaches nothing", method, path, host)
					require.Equal(t, http.StatusMethodNotAllowed, got.code, "%s %s Host=%s", method, path, host)
					assert.Equal(t, ask(alone, method, path, inside), got, "%s %s Host=%s", method, path, host)
				}
			}
		}
	}
}

// The host beside the peer: from loopback, a request under another name gets on every route and every method what
// a peer that is not loopback gets — the status, the headers, the body — and nothing of the route's runs.
func TestLoopbackRoutesAnswerAsAnUnknownPathToAnotherHost(t *testing.T) {
	mux := http.NewServeMux()
	reached := 0
	spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
	for _, route := range LoopbackRoutes() {
		MountLoopbackOnly(mux, route, spy, nil)
	}
	const outside, inside = "192.0.2.1:1234", "127.0.0.1:4000"
	for _, host := range otherHosts {
		for _, route := range LoopbackRoutes() {
			for _, method := range everyMethod {
				refused := ask(mux, method, route.Pattern, outside)
				require.Equal(t, http.StatusNotFound, refused.code, method)
				for _, path := range pathsOf(route) {
					assert.Equal(t, refused, askAs(mux, method, path, inside, host), "%s %s Host=%q", method, path, host)
				}
			}
		}
	}
	assert.Zero(t, reached)
}

// What counts as a loopback host: localhost in any case and a loopback address, with a port or without, IPv6 in
// brackets with one. Nothing else does: no Host at all, a name that only starts with localhost's, an address of
// another network, and a user info before a loopback name.
func TestLoopbackHost(t *testing.T) {
	for _, tt := range []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"LOCALHOST:8116", true},
		{"127.0.0.1:8116", true},
		{"127.0.0.1", true},
		{"127.0.0.2:8116", true},
		{"[::1]:8116", true},
		{"::1", true},
		{"[::ffff:127.0.0.1]:8116", true},
		{"console.example.test:8116", false},
		{"192.0.2.1:8116", false},
		{"", false},
		{"localhost.example.test", false},
		{"localhost.:8116", false},
		{"[::1]", false},
		{"localhost@console.example.test", false},
		{"console.example.test@127.0.0.1", false},
	} {
		assert.Equal(t, tt.want, LoopbackHost(&http.Request{Host: tt.host}), "Host=%q", tt.host)
	}
}

// The list is the seven routes that answer loopback alone: the three of the console's login, its two patterns,
// the root and the metrics. Another changes this count and walks with the tests above.
func TestLoopbackRoutesAreTheConsolesSeven(t *testing.T) {
	assert.Equal(t, []LoopbackRoute{
		{http.MethodPost, "/api/admin/login", "the login"},
		{http.MethodPost, "/api/admin/logout", "the logout"},
		{http.MethodGet, "/api/admin/me", "the session"},
		{http.MethodGet, "/admin", "the console"},
		{http.MethodGet, "/admin/", "the console's files"},
		{http.MethodGet, "/", "the root"},
		{http.MethodGet, "/metrics", "the metrics"},
	}, LoopbackRoutes())
}

// lineSink is a slog test handler: it keeps every record as one line, its level, its message and its attributes, ` key=value` each.
type lineSink struct {
	mu   sync.Mutex
	line []string
}

func (h *lineSink) Enabled(context.Context, slog.Level) bool { return true }

func (h *lineSink) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // the slog.Handler signature
	var b strings.Builder
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.line = append(h.line, r.Level.String()+" "+r.Message+b.String())
	return nil
}

func (h *lineSink) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *lineSink) WithGroup(string) slog.Handler      { return h }

// lines is what the handler was given, in their order.
func (h *lineSink) lines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.line...)
}

// The gate tells its observer of every refusal, the peer and the route's name, at the gate of the route and at
// the gate of its twin, and nothing of a request from loopback under a loopback host or of an unknown path. A
// request from loopback under another host is told too, with ByHost: the name asked for is never told.
func TestTheGateTellsItsObserverOfEveryRefusal(t *testing.T) {
	var told []Refusal
	see := func(r Refusal) { told = append(told, r) }
	mux := http.NewServeMux()
	reached := 0
	spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
	for _, route := range LoopbackRoutes() {
		MountLoopbackOnly(mux, route, spy, see)
	}
	const outside, inside = "192.0.2.1:1234", "127.0.0.1:4000"
	const peer = "192.0.2.1" // the peer's address: the host, never the port
	for _, method := range everyMethod {
		assert.Equal(t, http.StatusNotFound, ask(mux, method, "/admin/", outside).code, method)
	}
	require.Len(t, told, len(everyMethod), "every method on the route is a refusal")
	for _, r := range told {
		assert.Equal(t, Refusal{peer, "the console's files", false}, r)
	}
	// From loopback the route's own methods reach the handler and the others keep the 405, and nothing is told.
	for _, method := range everyMethod {
		ask(mux, method, "/admin/", inside)
	}
	assert.Len(t, told, len(everyMethod), "a request from loopback under a loopback host tells nothing")
	assert.Equal(t, 2, reached, "GET and HEAD /admin/ from loopback reach the handler")
	// An unknown path is nobody's refusal, from either peer: the root's method-less pattern takes it and answers the bare 404.
	for _, peer := range []string{outside, inside} {
		assert.Equal(t, http.StatusNotFound, ask(mux, http.MethodGet, "/no-such-path", peer).code, peer)
	}
	assert.Len(t, told, len(everyMethod), "an unknown path tells nothing")
	// The root itself is a route: refused from outside and told as the root.
	assert.Equal(t, http.StatusNotFound, ask(mux, http.MethodGet, "/", outside).code)
	require.Len(t, told, len(everyMethod)+1)
	assert.Equal(t, Refusal{peer, "the root", false}, told[len(everyMethod)])
	// From loopback under another host: refused as from outside, and told so — the peer's address, ByHost, never the name.
	assert.Equal(t, http.StatusNotFound, askAs(mux, http.MethodGet, "/admin/", inside, hostOther).code)
	require.Len(t, told, len(everyMethod)+2)
	assert.Equal(t, Refusal{"127.0.0.1", "the console's files", true}, told[len(everyMethod)+1])
	assert.Equal(t, 2, reached, "nothing more reached the handler")
}

// The log of the refusals: one line a minute for each kind, by the peer and by the name. The first writes the line
// at warn, the peer, the route's name and the hint, and nothing of what the request carried beyond them. A second inside the minute writes nothing and is
// counted: the next line stands for the one passed over and itself, `refusals=2`. A request from loopback under a
// loopback host writes nothing.
func TestRefusalLogWritesOneLineAMinute(t *testing.T) {
	logs := &lineSink{}
	refusals := NewRefusalLog(slog.New(logs))
	now := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	refusals.now = func() time.Time { return now }
	mux := http.NewServeMux()
	MountLoopbackOnly(mux, RouteConsoleTree, http.NotFoundHandler(), refusals.See)
	const outside = "192.0.2.1:1234"
	const needle = "NEEDLE-7f3a"
	refuse := func(method, peer string) {
		req := httptest.NewRequest(method, "/admin/assets/app.js?q="+needle, strings.NewReader("body="+needle))
		req.RemoteAddr = peer
		req.Header.Set("X-Needle", needle)
		mux.ServeHTTP(httptest.NewRecorder(), req)
	}

	refuse(http.MethodGet, outside)
	require.Len(t, logs.lines(), 1, "a refusal writes one line")
	line := logs.lines()[0]
	assert.Contains(t, line, "WARN capsa: a request for the console was refused")
	assert.Contains(t, line, " peer=192.0.2.1")
	assert.Contains(t, line, " route=the console's files")
	assert.Contains(t, line, " hint="+LoopbackHint)
	assert.NotContains(t, line, "refusals=", "one refusal names no count")
	assert.NotContains(t, line, needle, "no path, no query, no header, no body reaches the line")
	assert.NotContains(t, line, "/admin", "the route's name, never its path")

	// Inside the minute: nothing is written, and it is counted.
	now = now.Add(10 * time.Second)
	refuse(http.MethodPost, "192.0.2.9:9")
	assert.Len(t, logs.lines(), 1, "a second refusal inside the minute writes nothing")

	req := httptest.NewRequest(http.MethodGet, "/admin/", http.NoBody)
	req.RemoteAddr, req.Host = "127.0.0.1:4000", hostLoopback
	mux.ServeHTTP(httptest.NewRecorder(), req)
	assert.Len(t, logs.lines(), 1, "a request from loopback under a loopback host writes nothing")

	// The minute past: the line stands for the refusal passed over and itself.
	now = now.Add(refusalMinute)
	refuse(http.MethodPost, "192.0.2.9:9")
	lines := logs.lines()
	require.Len(t, lines, 2)
	assert.Contains(t, lines[1], " peer=192.0.2.9")
	assert.Contains(t, lines[1], " refusals=2")

	// A refusal by the host has a slot of its own: written inside the minute of the peer's line, with no count.
	// The peer is loopback's, and the name asked for is never written.
	req = httptest.NewRequest(http.MethodGet, "/admin/", http.NoBody)
	req.RemoteAddr, req.Host = "127.0.0.1:4000", hostOther
	mux.ServeHTTP(httptest.NewRecorder(), req)
	lines = logs.lines()
	require.Len(t, lines, 3)
	assert.Contains(t, lines[2], "WARN capsa: a request for the console was refused: the Host is not loopback")
	assert.Contains(t, lines[2], " peer=127.0.0.1")
	assert.Contains(t, lines[2], " route=the console's files")
	assert.Contains(t, lines[2], " hint="+LoopbackHostHint)
	assert.NotContains(t, lines[2], hostOther, "no name reaches the line")
	assert.NotContains(t, lines[2], "refusals=", "the host's slot counts none of the peer's")

	// Inside the minute each kind is passed over alone: one more by the host and one more by the peer write nothing.
	mux.ServeHTTP(httptest.NewRecorder(), req)
	refuse(http.MethodGet, outside)
	assert.Len(t, logs.lines(), 3)

	// The minute past: each writes its line, standing for the one passed over and itself.
	now = now.Add(refusalMinute)
	mux.ServeHTTP(httptest.NewRecorder(), req)
	refuse(http.MethodGet, outside)
	lines = logs.lines()
	require.Len(t, lines, 5)
	assert.Contains(t, lines[3], "the Host is not loopback")
	assert.Contains(t, lines[3], " refusals=2")
	assert.Contains(t, lines[4], "the peer is not loopback")
	assert.Contains(t, lines[4], " refusals=2")
}

// LoopbackName is the one definition of a loopback name, and takes the host without its port: no brackets, and no
// port of its own.
func TestLoopbackName(t *testing.T) {
	for _, tt := range []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"LocalHost", true},
		{"127.0.0.2", true},
		{"::1", true},
		{"::ffff:127.0.0.1", true},
		{"localhost:8116", false},
		{"[::1]", false},
		{"localhost.example.test", false},
		{"0.0.0.0", false},
		{"::", false},
		{"192.0.2.1", false},
		{"", false},
	} {
		assert.Equal(t, tt.want, LoopbackName(tt.host), "host=%q", tt.host)
	}
}
