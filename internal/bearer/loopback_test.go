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

// everyMethod is what a peer sends at a hidden route: the six of the
// contract, and HEAD — which a GET pattern takes as its own.
var everyMethod = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// answer is what a peer reads of a response: the status, the headers and
// the body — everything but the date, which the recorder does not write.
type answer struct {
	code   int
	header http.Header
	body   string
}

// ask sends method to h for path, from peer, and returns what was answered.
func ask(h http.Handler, method, path, peer string) answer {
	req := httptest.NewRequest(method, path, http.NoBody)
	req.RemoteAddr = peer
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return answer{rec.Code, rec.Header().Clone(), rec.Body.String()}
}

// pathsOf is the paths a route covers: its pattern, and under a prefix one
// of its own — a file of the console. The root is `/` alone: its pattern is
// every path's too, and another path is an unknown one, not the root's.
func pathsOf(route LoopbackRoute) []string {
	if route.Pattern != "/" && strings.HasSuffix(route.Pattern, "/") {
		return []string{route.Pattern, route.Pattern + "assets/app.js"}
	}
	return []string{route.Pattern}
}

// takes tells whether a route's pattern takes the method: its own, and HEAD
// for a GET one.
func takes(route LoopbackRoute, method string) bool {
	return method == route.Method || (route.Method == http.MethodGet && method == http.MethodHead)
}

// The gate before the method match: from
// a peer that is not loopback, every method on every loopback-only route
// answers what an unknown path answers — the status, the headers, the body
// — and nothing of the route's runs. Before the twin, GET /api/admin/login
// was the mux's own 405 with Allow: POST, naming the route.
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

// From loopback nothing changes: the route's method reaches the handler —
// HEAD too, behind a GET one — and every other method keeps the mux's own
// 405, the Allow included, read from a mux that holds the route alone.
func TestLoopbackRoutesKeepTheMuxAnswersFromLoopback(t *testing.T) {
	const inside = "127.0.0.1:4000"
	for _, route := range LoopbackRoutes() {
		mux, alone := http.NewServeMux(), http.NewServeMux()
		reached := 0
		spy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ })
		MountLoopbackOnly(mux, route, spy, nil)
		alone.Handle(route.Method+" "+route.Pattern, spy)
		for _, method := range everyMethod {
			for _, path := range pathsOf(route) {
				before := reached
				got := ask(mux, method, path, inside)
				if takes(route, method) {
					assert.Equal(t, before+1, reached, "%s %s", method, path)
					continue
				}
				assert.Equal(t, before, reached, "%s %s reaches nothing", method, path)
				require.Equal(t, http.StatusMethodNotAllowed, got.code, "%s %s", method, path)
				assert.Equal(t, ask(alone, method, path, inside), got, "%s %s", method, path)
			}
		}
	}
}

// The list is the six routes the console is reached by: the three of its
// login, its two patterns and the root. A seventh changes this count, and
// walks with the tests above.
func TestLoopbackRoutesAreTheConsolesSix(t *testing.T) {
	assert.Equal(t, []LoopbackRoute{
		{http.MethodPost, "/api/admin/login", "the login"},
		{http.MethodPost, "/api/admin/logout", "the logout"},
		{http.MethodGet, "/api/admin/me", "the session"},
		{http.MethodGet, "/admin", "the console"},
		{http.MethodGet, "/admin/", "the console's files"},
		{http.MethodGet, "/", "the root"},
	}, LoopbackRoutes())
}

// lineSink is a slog test handler: it keeps every record it is given, as one
// line — its level, its message and its attributes, ` key=value` each.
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

// The gate tells its observer of every refusal — the peer and the route's
// name, at the gate of the route and at the gate of its twin — and nothing
// of a request from loopback or of an unknown path.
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
		assert.Equal(t, Refusal{peer, "the console's files"}, r)
	}
	// From loopback the route's own methods reach the handler and the others
	// keep the 405 — and nothing is told.
	for _, method := range everyMethod {
		ask(mux, method, "/admin/", inside)
	}
	assert.Len(t, told, len(everyMethod), "a request from loopback tells nothing")
	assert.Equal(t, 2, reached, "GET and HEAD /admin/ from loopback reach the handler")
	// An unknown path is nobody's refusal, from either peer: the root's
	// method-less pattern takes it, and answers the bare 404.
	for _, peer := range []string{outside, inside} {
		assert.Equal(t, http.StatusNotFound, ask(mux, http.MethodGet, "/no-such-path", peer).code, peer)
	}
	assert.Len(t, told, len(everyMethod), "an unknown path tells nothing")
	// The root itself is a route: refused from outside and told as the root.
	assert.Equal(t, http.StatusNotFound, ask(mux, http.MethodGet, "/", outside).code)
	require.Len(t, told, len(everyMethod)+1)
	assert.Equal(t, Refusal{peer, "the root"}, told[len(everyMethod)])
}

// The log of the refusals: one line a minute. The first refusal writes the
// line at warn — the peer, the route's name and the hint — and nothing of
// what the request carried beyond them: no path, no query, no header, no
// body. A second refusal inside the minute writes nothing and is counted:
// the next line stands for the one passed over and itself, `refusals=2`. A
// request from loopback writes nothing.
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
	req.RemoteAddr = "127.0.0.1:4000"
	mux.ServeHTTP(httptest.NewRecorder(), req)
	assert.Len(t, logs.lines(), 1, "a request from loopback writes nothing")

	// The minute past: the line stands for the refusal passed over and itself.
	now = now.Add(refusalMinute)
	refuse(http.MethodPost, "192.0.2.9:9")
	lines := logs.lines()
	require.Len(t, lines, 2)
	assert.Contains(t, lines[1], " peer=192.0.2.9")
	assert.Contains(t, lines[1], " refusals=2")
}
